package sessionlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// recordsFixture is a synthetic log with every record shape the reader must
// handle: a header, an 8 MiB-plus record (skipped by ReadEvents too), a CRLF
// record, blank and whitespace lines, a malformed line, a seam, and a torn
// tail with no newline.
func recordsFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	put := func(ev Event) {
		t.Helper()
		data, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	put(Event{T: "meta", Time: "2026-11-01T08:00:00Z", Meta: &MetaEvent{Node: "poller-timeout", UID: "aaaaaaaaaaaaaaaa", Agent: "claude"}})
	put(Event{T: "user", Time: "2026-11-01T08:01:00Z", Text: "Ada: first"})
	b.WriteString(`{"t":"user","time":"2026-11-01T08:02:00Z","text":"Ben: crlf"}` + "\r\n")
	b.WriteString("\n")
	b.WriteString("   \n")
	b.WriteString(`{"t":"assistant","text":` + "\n")
	// Well past the 8 MiB cap: forEachRecord checks the cap on every full
	// buffer but not on the final chunk, so a record only a few KiB over the
	// cap would still be accepted.
	put(Event{T: "user", Time: "2026-11-01T08:03:00Z", Text: strings.Repeat("x", 8<<20+256<<10)})
	put(Event{T: "assistant", Time: "2026-11-01T08:04:00Z", Text: "Agent: after the long record"})
	put(Event{T: "source", Time: "2026-11-01T08:05:00Z", Source: &SourceEvent{Path: "/work/demo/poller-timeout/session.jsonl", SessionID: "00000001"}})
	put(Event{T: "user", Time: "2026-11-01T08:06:00Z", Text: "Chen: after the seam", Prov: []byte(`{"model":"demo"}`)})
	b.WriteString(`{"t":"user","time":"2026-11-01T08:07:00Z","text":"torn`)
	return b.Bytes()
}

// describeEvents names each event by type and text length, so a failure never
// prints a large record.
func describeEvents(evs []Event) string {
	parts := make([]string, 0, len(evs))
	for _, ev := range evs {
		parts = append(parts, fmt.Sprintf("%s/%d", ev.T, len(ev.Text)))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// sameEvents is DeepEqual for event slices, where nil and empty are the same.
func sameEvents(a, b []Event) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

// readFrom runs ReadEventsFrom over data[off:] and returns the events and
// their end offsets, in order.
func readFrom(t *testing.T, data []byte, off int64) ([]Event, []int64, int64) {
	t.Helper()
	var evs []Event
	var ends []int64
	consumed, err := ReadEventsFrom(bytes.NewReader(data[off:]), off, func(ev Event, end int64) bool {
		evs = append(evs, ev)
		ends = append(ends, end)
		return true
	})
	if err != nil {
		t.Fatalf("ReadEventsFrom(%d): %v", off, err)
	}
	return evs, ends, consumed
}

// TestReadEventsFromYieldsWhatReadEventsYields pins the new reader to the
// reference: the same events in the same order, from the start of the file.
func TestReadEventsFromYieldsWhatReadEventsYields(t *testing.T) {
	data := recordsFixture(t)
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	want := ReadEvents(path)
	got, ends, _ := readFrom(t, data, 0)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadEventsFrom events differ from ReadEvents: got %s, want %s", describeEvents(got), describeEvents(want))
	}
	if len(ends) != len(got) {
		t.Fatalf("got %d end offsets for %d events", len(ends), len(got))
	}
	if n := len(got); n != 6 {
		t.Fatalf("fixture yields %d records, want 6 (header, two turns including the CRLF one, the turn after the long record, the seam, the turn after the seam): %s", n, describeEvents(got))
	}
	// Each end is the offset just past the record's newline.
	for i, end := range ends {
		if data[end-1] != '\n' {
			t.Errorf("record %d ends at %d, which is not a line end", i, end)
		}
	}
}

// TestReadEventsFromResumesAtEveryReturnedOffset resumes at each end offset
// and checks that the remaining sequence is the same suffix, with the same
// ends. It also checks that the torn tail is never consumed.
func TestReadEventsFromResumesAtEveryReturnedOffset(t *testing.T) {
	data := recordsFixture(t)
	all, ends, consumed := readFrom(t, data, 0)
	if want := int64(bytes.LastIndexByte(data, '\n') + 1); consumed != want {
		t.Errorf("consumed = %d, want %d (the torn tail must not be consumed)", consumed, want)
	}
	for i, end := range ends {
		got, gotEnds, got2 := readFrom(t, data, end)
		if !sameEvents(got, all[i+1:]) {
			t.Fatalf("resuming after record %d (offset %d): got %s, want %s", i, end, describeEvents(got), describeEvents(all[i+1:]))
		}
		if len(gotEnds) != len(ends[i+1:]) || (len(gotEnds) > 0 && !reflect.DeepEqual(gotEnds, ends[i+1:])) {
			t.Errorf("resuming after record %d: ends %v, want %v", i, gotEnds, ends[i+1:])
		}
		if got2 != consumed {
			t.Errorf("resuming after record %d: consumed %d, want %d", i, got2, consumed)
		}
	}
}

// TestReadEventsFromStopsWhenTheCallbackStops checks the early-exit contract:
// a false return stops the read and the callback is not called again.
func TestReadEventsFromStopsWhenTheCallbackStops(t *testing.T) {
	data := recordsFixture(t)
	calls := 0
	_, err := ReadEventsFrom(bytes.NewReader(data), 0, func(ev Event, end int64) bool {
		calls++
		return calls < 2
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("callback called %d times, want 2", calls)
	}
}

// TestNoteHeaderUIDKeepsTheFirstNonEmptyHeader is the identity ScanLog reports:
// the first meta record with a UID wins; later headers, other records and
// empty UIDs do not change it.
func TestNoteHeaderUIDKeepsTheFirstNonEmptyHeader(t *testing.T) {
	meta := func(uid string) Event { return Event{T: "meta", Meta: &MetaEvent{UID: uid}} }
	uid := ""
	steps := []struct {
		ev   Event
		want string
	}{
		{Event{T: "user", Text: "Ada: no header yet"}, ""},
		{Event{T: "meta"}, ""},
		{meta(""), ""},
		{meta("aaaaaaaaaaaaaaaa"), "aaaaaaaaaaaaaaaa"},
		{meta("bbbbbbbbbbbbbbbb"), "aaaaaaaaaaaaaaaa"},
		{Event{T: "source"}, "aaaaaaaaaaaaaaaa"},
	}
	for i, s := range steps {
		uid = NoteHeaderUID(uid, s.ev)
		if uid != s.want {
			t.Fatalf("step %d: uid = %q, want %q", i, uid, s.want)
		}
	}
}

// TestOwnerRuleOwnsEachRecordLikeReadTurnWindow walks one segment and the
// seam after it: a turn owns itself, a record after a turn is owned by the
// turn before it, a record before any turn waits for the next turn of its
// segment (every waiting record at once), and a seam drops the waiting ones.
func TestOwnerRuleOwnsEachRecordLikeReadTurnWindow(t *testing.T) {
	user := func(text string) Event { return Event{T: "user", Text: text} }
	asset := Event{T: "asset", Asset: &AssetEvent{ID: "a1", Name: "notes.md"}}
	var r OwnerRule

	if res, drop := r.Step(asset, []int{1}); len(res) != 0 || len(drop) != 0 {
		t.Fatalf("asset before any turn: resolved %v dropped %v, want both empty", res, drop)
	}
	if res, _ := r.Step(asset, []int{2}); len(res) != 0 {
		t.Fatalf("second asset before any turn resolved early: %v", res)
	}
	res, drop := r.Step(user("Ada: attach the notes"), nil)
	want := []Resolved{{Key: 1, Owner: Owner{Turn: 0, Text: "Ada: attach the notes"}}, {Key: 2, Owner: Owner{Turn: 0, Text: "Ada: attach the notes"}}}
	if !reflect.DeepEqual(res, want) || len(drop) != 0 {
		t.Fatalf("next turn resolved %v dropped %v, want %v and none", res, drop, want)
	}
	if res, _ := r.Step(asset, []int{3}); !reflect.DeepEqual(res, []Resolved{{Key: 3, Owner: Owner{Turn: 0, Text: "Ada: attach the notes"}}}) {
		t.Fatalf("asset after a turn resolved to %v, want the preceding turn", res)
	}
	if res, _ := r.Step(user("Ben: got it"), []int{4}); !reflect.DeepEqual(res, []Resolved{{Key: 4, Owner: Owner{Turn: 1, Text: "Ben: got it"}}}) {
		t.Fatalf("a turn that is itself a target resolved to %v, want itself", res)
	}
	if res, drop := r.Step(Event{T: "meta", Meta: &MetaEvent{UID: "aaaaaaaaaaaaaaaa"}}, nil); len(res) != 0 || len(drop) != 0 {
		t.Fatalf("an untargeted meta record resolved %v dropped %v", res, drop)
	}
	if res, _ := r.Step(Event{T: "assistant", Text: "Agent: sure"}, nil); len(res) != 0 {
		t.Fatalf("an untargeted assistant turn resolved %v", res)
	}
	// Whitespace-only text is not a turn: the record is owned by the turn before it.
	if res, _ := r.Step(user("   "), []int{7}); !reflect.DeepEqual(res, []Resolved{{Key: 7, Owner: Owner{Turn: 2, Text: "Agent: sure"}}}) {
		t.Fatalf("a blank user record resolved %v, want the preceding assistant turn", res)
	}

	// A new segment: a waiting record is dropped at the seam, unresolved.
	r.Step(Event{T: "source", Source: &SourceEvent{}}, nil)
	if res, _ := r.Step(asset, []int{5}); len(res) != 0 {
		t.Fatalf("asset in the new segment resolved to %v, want waiting", res)
	}
	if _, drop := r.Step(Event{T: "source", Source: &SourceEvent{}}, nil); !reflect.DeepEqual(drop, []int{5}) {
		t.Fatalf("seam dropped %v, want [5]", drop)
	}
	if res, _ := r.Step(user("Chen: after the seam"), nil); len(res) != 0 {
		t.Fatalf("a turn after the seam resolved the dropped record: %v", res)
	}
}

// TestOwnerRuleAtNamesTheOwnerAddressOfTheNextStep: At names the record the
// next Step takes. A turn carries the address it was named with, a waiting
// record is owned by the turn that ends its wait (that turn's address, not the
// waiting record's), and a record owned by a turn keeps the turn's address.
func TestOwnerRuleAtNamesTheOwnerAddressOfTheNextStep(t *testing.T) {
	var r OwnerRule
	r.At(1, 1)
	if res, _ := r.Step(Event{T: "tool"}, []int{5}); len(res) != 0 {
		t.Fatalf("a record before any turn resolved early: %v", res)
	}
	r.At(2, 7)
	res, _ := r.Step(Event{T: "user", Text: "Ada: first"}, []int{1})
	turn0 := Owner{Turn: 0, Text: "Ada: first", Segment: 2, Record: 7}
	if want := []Resolved{{Key: 5, Owner: turn0}, {Key: 1, Owner: turn0}}; !reflect.DeepEqual(res, want) {
		t.Fatalf("turn resolved %v, want %v: the waiting record and the turn itself take the turn's address", res, want)
	}
	r.At(3, 9)
	if res, _ := r.Step(Event{T: "tool"}, []int{2}); !reflect.DeepEqual(res, []Resolved{{Key: 2, Owner: turn0}}) {
		t.Fatalf("record after the turn resolved %v, want the turn's address 2/7", res)
	}
	r.At(3, 10)
	res, _ = r.Step(Event{T: "assistant", Text: "Agent: second"}, []int{3})
	turn1 := Owner{Turn: 1, Text: "Agent: second", Segment: 3, Record: 10}
	if !reflect.DeepEqual(res, []Resolved{{Key: 3, Owner: turn1}}) {
		t.Fatalf("second turn resolved %v, want %v", res, turn1)
	}
}

// TestReadTurnWindowMissingLogAndNegativeBoundsAreSafe: a log that cannot be
// opened has no window, and negative context bounds read as zero.
func TestReadTurnWindowMissingLogAndNegativeBoundsAreSafe(t *testing.T) {
	if _, _, _, _, ok := ReadTurnWindow(filepath.Join(t.TempDir(), "absent.jsonl"), 0, 0, 0, 0); ok {
		t.Error("missing log resolved a turn")
	}
	path := filepath.Join(t.TempDir(), "log.jsonl")
	body := `{"t":"user","time":"2026-11-01T08:00:00Z","text":"Ada: one"}` + "\n" +
		`{"t":"assistant","time":"2026-11-01T08:01:00Z","text":"Agent: two"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	win, anchor, beforeTrunc, afterTrunc, ok := ReadTurnWindow(path, 0, 1, -1, -1)
	// With no context kept, the earlier turn is cut from the front and says so.
	if !ok || len(win) != 1 || win[anchor].Text != "Agent: two" || !beforeTrunc || afterTrunc {
		t.Errorf("negative bounds: window %d anchor %d truncated %v/%v ok=%v, want the anchor alone with the front cut", len(win), anchor, beforeTrunc, afterTrunc, ok)
	}
}

// TestAgentlessHeaderGivesNoAgentToItsTurns: a header that names no agent
// leaves the turns' agent empty, in ScanLog and in ReadTurnWindow alike.
func TestAgentlessHeaderGivesNoAgentToItsTurns(t *testing.T) {
	path := writeLines(t,
		`{"t":"meta","time":"2026-07-01T09:59:00Z"}`, // a meta record with no meta body
		`{"t":"meta","time":"2026-07-01T10:00:00Z","meta":{"node":"n","uid":"U9"}}`,
		`{"t":"assistant","time":"2026-07-01T10:01:00Z","text":"Agent: an agentless reply"}`)
	res := ScanLog(path, "agentless", wideOpt)
	if res.UID != "U9" || len(res.Hits) != 1 || res.Hits[0].Agent != "" || res.Hits[0].Record != 2 {
		t.Fatalf("scan: uid %q hits %+v, want uid U9 and one hit with no agent", res.UID, res.Hits)
	}
	win, anchor, _, _, ok := ReadTurnWindow(path, 0, 2, 0, 0)
	if !ok || win[anchor].Agent != "" {
		t.Errorf("window: ok=%v agent %q, want the turn with no agent", ok, win[anchor].Agent)
	}
}
