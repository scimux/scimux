package team

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Synthetic seats only: Ada, Ben and Chen by fixed fill patterns.
var (
	seatAda  = strings.Repeat("a", 32)
	seatBen  = strings.Repeat("b", 32)
	seatChen = strings.Repeat("c", 32)
)

// encodeCopyLine is the exact bytes the copy writer stores for one record.
func encodeCopyLine(t *testing.T, rec MirrorRecord) []byte {
	t.Helper()
	line, err := marshalCopyLine(copyLine{Seq: rec.Seq, Key: rec.Key, Author: rec.Author, At: rec.At, Body: rec.Body})
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func writeRawCopy(t *testing.T, dir string, id CopyID, log string, raw []byte) {
	t.Helper()
	path, err := copyLogPath(dir, id, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func listedFor(id CopyID) []Subscription {
	return []Subscription{{Server: id.Server, Owner: id.Owner, Chat: id.Chat, Generation: id.Generation}}
}

// drainCursor reads everything the cursor will give and returns the sequence
// numbers, the torn flag and the first error.
func drainCursor(t *testing.T, c *CopyCursor) ([]MirrorRecord, bool, error) {
	t.Helper()
	var got []MirrorRecord
	torn, err := c.Read(func(rec MirrorRecord) error {
		got = append(got, rec)
		return nil
	})
	return got, torn, err
}

func seqsOf(recs []MirrorRecord) []uint64 {
	out := make([]uint64, 0, len(recs))
	for _, rec := range recs {
		out = append(out, rec.Seq)
	}
	return out
}

func TestCopyCursorReadsCompleteLinesAndLeavesATornTailAlone(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, MirrorLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"user","text":"one"}`), copyRec(2, `{"v":1,"t":"user","text":"two"}`)}); err != nil {
		t.Fatal(err)
	}
	complete := readCopyFile(t, dir, id)
	torn := append(append([]byte(nil), complete...), []byte(`{"seq":3,"key":"k-3"`)...)
	writeRawCopy(t, dir, id, MirrorLog, torn)

	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatalf("OpenCopyCursor() error = %v", err)
	}
	got, tornSeen, err := drainCursor(t, c)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if want := []uint64{1, 2}; !equalSeqs(seqsOf(got), want) {
		t.Fatalf("Read() seqs = %v, want %v", seqsOf(got), want)
	}
	if !tornSeen {
		t.Fatal("Read() did not report the torn final line")
	}
	if offset, last := c.Position(); offset != int64(len(complete)) || last != 2 {
		t.Fatalf("Position() = (%d, %d), want (%d, 2)", offset, last, len(complete))
	}
	if !bytes.Equal(readCopyFile(t, dir, id), torn) {
		t.Fatal("a read-only cursor changed the copy file (it must not repair the torn tail)")
	}
}

func TestCopyCursorResumesAfterAnAppend(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, CommentsLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"comment","text":"a","anchor":0}`), copyRec(2, `{"v":1,"t":"comment","text":"b","anchor":0}`)}); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCopyCursor(dir, id, CommentsLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := drainCursor(t, c); !equalSeqs(seqsOf(got), []uint64{1, 2}) {
		t.Fatalf("first read seqs = %v, want [1 2]", seqsOf(got))
	}
	if err := AppendCopy(dir, id, CommentsLog, []MirrorRecord{copyRec(3, `{"v":1,"t":"comment","text":"c","anchor":0}`), copyRec(4, `{"v":1,"t":"comment","text":"d","anchor":0}`)}); err != nil {
		t.Fatal(err)
	}
	got, torn, err := drainCursor(t, c)
	if err != nil || torn {
		t.Fatalf("second read: err = %v, torn = %v", err, torn)
	}
	if !equalSeqs(seqsOf(got), []uint64{3, 4}) {
		t.Fatalf("second read seqs = %v, want [3 4] only", seqsOf(got))
	}
	commentsPath, err := copyLogPath(dir, id, CommentsLog)
	if err != nil {
		t.Fatal(err)
	}
	commentsRaw, err := os.ReadFile(commentsPath)
	if err != nil {
		t.Fatal(err)
	}
	if offset, last := c.Position(); offset != int64(len(commentsRaw)) || last != 4 {
		t.Fatalf("Position() after resume = (%d, %d), want the file end and 4", offset, last)
	}
}

func TestCopyCursorStopsAtARepeatedSeqWithoutRepair(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	var raw []byte
	raw = append(raw, encodeCopyLine(t, copyRec(1, `{"v":1,"t":"user","text":"one"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(2, `{"v":1,"t":"user","text":"two"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(2, `{"v":1,"t":"user","text":"two again"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(3, `{"v":1,"t":"user","text":"three"}`))...)
	writeRawCopy(t, dir, id, MirrorLog, raw)

	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := drainCursor(t, c)
	if !errors.Is(err, ErrCopyDamaged) {
		t.Fatalf("Read() error = %v, want ErrCopyDamaged", err)
	}
	if !equalSeqs(seqsOf(got), []uint64{1, 2}) {
		t.Fatalf("Read() delivered seqs %v before the damage, want [1 2]", seqsOf(got))
	}
	if _, last := c.Position(); last != 2 {
		t.Fatalf("Position() last = %d, want 2 (the damaged line is not accepted)", last)
	}
	if !bytes.Equal(readCopyFile(t, dir, id), raw) {
		t.Fatal("a damaged copy was rewritten by the read-only cursor")
	}
}

func TestCopyCursorAbsentLogIsEmptyAndRefusesUnlistedCopies(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatalf("OpenCopyCursor(absent) error = %v", err)
	}
	if got, torn, err := drainCursor(t, c); len(got) != 0 || torn || err != nil {
		t.Fatalf("absent log read = (%d records, torn %v, err %v), want empty", len(got), torn, err)
	}
	if _, err := os.Stat(copyPathOf(dir, id)); !os.IsNotExist(err) {
		t.Fatal("reading an absent copy created it")
	}

	superseded := []Subscription{{Server: id.Server, Owner: id.Owner, Chat: id.Chat, Generation: strings.Repeat("9", 16)}}
	if _, err := OpenCopyCursor(dir, id, MirrorLog, superseded); !errors.Is(err, ErrCopySuperseded) {
		t.Fatalf("OpenCopyCursor(superseded generation) error = %v, want ErrCopySuperseded", err)
	}
	if _, err := OpenCopyCursor(dir, id, MirrorLog, nil); !errors.Is(err, ErrCopyNotListed) {
		t.Fatalf("OpenCopyCursor(no subscription) error = %v, want ErrCopyNotListed", err)
	}
	if _, err := OpenCopyCursor(dir, id, "unknown", listedFor(id)); !errors.Is(err, ErrCopyPath) {
		t.Fatalf("OpenCopyCursor(unknown log) error = %v, want ErrCopyPath", err)
	}
}

func TestCopyFoldClassifiesMirrorRecords(t *testing.T) {
	cases := []struct {
		name string
		body string
		want CopyEntry
		ok   bool
	}{
		{"typed prompt is the owner's words", `{"v":1,"t":"user","time":"2026-11-14T09:30:00Z","text":"poller timeout"}`, CopyEntry{Kind: CopyUser, Text: "poller timeout"}, true},
		{"forwarded AI text is never a typed prompt", `{"v":1,"t":"user","time":"2026-11-14T09:31:00Z","text":"agent said retry","prov":true}`, CopyEntry{Kind: CopyForwarded, Text: "agent said retry"}, true},
		{"agent output names its agent", `{"v":1,"t":"assistant","time":"2026-11-14T09:32:00Z","text":"Try a longer timeout.","agent":"claude"}`, CopyEntry{Kind: CopyAssistant, Text: "Try a longer timeout.", Agent: "claude"}, true},
		{"start is structure, not speech", `{"v":1,"t":"start","scope":"from_now","time":"2026-11-14T09:00:00Z"}`, CopyEntry{}, false},
		{"source is structure, not speech", `{"v":1,"t":"source","time":"2026-11-14T09:33:00Z","reason":"reset"}`, CopyEntry{}, false},
		{"an omitted turn has no text", `{"v":1,"t":"assistant","time":"2026-11-14T09:34:00Z","omitted":"large","agent":"claude"}`, CopyEntry{}, false},
		{"an unknown kind is skipped", `{"v":1,"t":"tool","text":"ls"}`, CopyEntry{}, false},
		{"a future version is skipped", `{"v":2,"t":"user","text":"later"}`, CopyEntry{}, false},
	}
	f := NewCopyFold()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := copyRec(uint64(i+1), tc.body)
			got, ok := f.Feed(MirrorLog, rec)
			if ok != tc.ok {
				t.Fatalf("Feed() ok = %v, want %v (entry %+v)", ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if got.Kind != tc.want.Kind || got.Text != tc.want.Text || got.Agent != tc.want.Agent || got.Seq != rec.Seq || got.At != rec.At {
				t.Fatalf("Feed() = %+v, want kind %q text %q agent %q", got, tc.want.Kind, tc.want.Text, tc.want.Agent)
			}
		})
	}
}

func TestCopyFoldKeepsOnlyTheCurrentTextOfAnEdit(t *testing.T) {
	ada := seatAda
	records := []MirrorRecord{
		comment(1, ada, `{"v":1,"t":"comment","text":"draft v1","anchor":0}`),
		edit(2, ada, 1, "draft v2"),
		edit(3, seatBen, 1, "Ben rewrites it"), // not the author: ignored
		edit(4, ada, 1, "   "),                 // blank without files: ignored
		reaction(5, seatBen, 1, "👍", true),     // reactions never change text
		edit(6, ada, 1, "draft v3"),
	}
	want := []CopyEntry{
		{Kind: CopyComment, Seq: 1, Author: ada, Text: "draft v1"},
		{Kind: CopyEdit, Seq: 2, Author: ada, Target: 1, Text: "draft v2"},
		{},
		{},
		{},
		{Kind: CopyEdit, Seq: 6, Author: ada, Target: 1, Text: "draft v3"},
	}
	f := NewCopyFold()
	var got []CopyEntry
	for _, rec := range records {
		entry, ok := f.Feed(CommentsLog, rec)
		if !ok {
			entry = CopyEntry{}
		}
		got = append(got, entry)
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Seq != want[i].Seq || got[i].Author != want[i].Author || got[i].Target != want[i].Target || got[i].Text != want[i].Text {
			t.Fatalf("record %d: Feed() = %+v, want %+v", i+1, got[i], want[i])
		}
	}
	// The independent oracle: the team package's own replay agrees on the final text.
	if replay := ReplayEdits(records); replay[1].Text != "draft v3" {
		t.Fatalf("oracle ReplayEdits()[1].Text = %q, want draft v3", replay[1].Text)
	}
}

func TestCopyFoldBlankEditNeedsStoredFiles(t *testing.T) {
	ada := seatAda
	f := NewCopyFold()
	withFiles := comment(1, ada, `{"v":1,"t":"comment","text":"photo","anchor":0,"attachments":[{}],"people_attachments":[{}]}`)
	textOnly := comment(2, ada, `{"v":1,"t":"comment","text":"words","anchor":0}`)
	for _, rec := range []MirrorRecord{withFiles, textOnly} {
		if _, ok := f.Feed(CommentsLog, rec); !ok {
			t.Fatalf("comment %d was not accepted", rec.Seq)
		}
	}
	if entry, ok := f.Feed(CommentsLog, edit(3, ada, 1, "")); !ok || entry.Kind != CopyEdit || entry.Text != "" {
		t.Fatalf("blank edit of a comment with files = %+v, %v; want an accepted blank edit", entry, ok)
	}
	if _, ok := f.Feed(CommentsLog, edit(4, ada, 2, "")); ok {
		t.Fatal("blank edit of a text-only comment was accepted")
	}
}

func equalSeqs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
