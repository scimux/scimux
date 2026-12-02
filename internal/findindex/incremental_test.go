package findindex

import (
	"context"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// failOpen makes the projection's open of path fail as an access loss, for the
// rest of the test.
func failOpen(t *testing.T, path string, err error) {
	t.Helper()
	prev := openLog
	openLog = func(p string) (*os.File, error) {
		if p == path {
			return nil, err
		}
		return prev(p)
	}
	t.Cleanup(func() { openLog = prev })
}

// propertyQueries are the fixed queries the incremental and fresh answers must
// agree on: plain terms, a kind filter and a chat scope.
func propertyQueries() []findquery.Query {
	return []findquery.Query{
		{Terms: "retry"}, {Terms: "re"}, {Terms: "lab"}, {Terms: "poller"}, {Terms: "quiet"},
		{Terms: "harbor"}, {Kinds: []findquery.Kind{findquery.KindNote}},
		{Terms: "retry", Kinds: []findquery.Kind{findquery.KindMessage}},
	}
}

// requireSameAnswer fails unless every fixed query answers from m's current
// generation exactly as a fresh projection and build of in answers, row for row
// and page for page, in both flat and grouped views.
func requireSameAnswer(t *testing.T, m *Maintainer, in Input, label string) {
	t.Helper()
	// The fresh side is a maintainer built from scratch, the same path the
	// product takes. A bare Index has no chat activity, so it ranks chats
	// differently from a generation (U-4) and is not a valid oracle here.
	fresh := NewMaintainer()
	mustUpdate(t, fresh, in)
	ctx := context.Background()
	origin := ChatRef{UID: uidA}
	for _, q := range propertyQueries() {
		for _, opt := range []Options{{Limit: MaxLimit}, {Limit: MaxLimit, Origin: origin, HasOrigin: true}} {
			want := pageAll(t, func(o Options) (Result, error) { return fresh.Search(ctx, q, o) }, opt)
			got := pageAll(t, func(o Options) (Result, error) { return m.Search(ctx, q, o) }, opt)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: query %q origin %v: incremental %d rows %v, fresh %d rows %v",
					label, q.Terms, opt.HasOrigin, len(got), orderedIDs(got), len(want), orderedIDs(want))
			}
		}
	}
}

// answerIDs is every row ID of the flat answer to q from m.
func answerIDs(t *testing.T, m *Maintainer, q findquery.Query) []string {
	t.Helper()
	rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), q, o)
	}, Options{Limit: MaxLimit})
	return sortedIDs(rows)
}

// mustUpdate applies in and fails the test on an error or a failed rebuild.
func mustUpdate(t *testing.T, m *Maintainer, in Input) Report {
	t.Helper()
	rep, err := m.Update(in)
	if err != nil {
		t.Fatalf("Update: %v (report %+v)", err, rep)
	}
	return rep
}

func TestAppendedTurnIsFoundOnTheNextUpdateAndTornLineWaits(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	mustUpdate(t, m, in)
	path := in.Chats[0].Path
	appendRaw(t, path, `{"t":"user","time":"`+minuteAt(20)+`","text":"Ben: retry torn`)
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "torn"}); len(got) != 0 {
		t.Fatalf("a torn last line is indexed: %v", got)
	}
	appendRaw(t, path, ` tail"}`+"\n")
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "torn"}); len(got) != 1 {
		t.Fatalf("completed line: %v, want one match", got)
	}
	requireSameAnswer(t, m, in, "after the torn line completes")
}

func TestVanishedLogRemovesItsItems(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	mustUpdate(t, m, in)
	if err := os.Remove(in.Chats[0].Path); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); len(got) != 0 {
		t.Errorf("a vanished log still answers: %v", got)
	}
	requireSameAnswer(t, m, in, "after the log vanished")
}

func TestArchiveMoveKeepsIdentityAndMarksArchived(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	mustUpdate(t, m, in)
	before := answerIDs(t, m, findquery.Query{Terms: "retry"})

	archived := filepath.Join(t.TempDir(), "archive", "log.jsonl")
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(in.Chats[0].Path, archived); err != nil {
		t.Fatal(err)
	}
	in.Chats[0] = ChatSource{Path: archived, Title: "poller timeout", Created: at0, Archived: true}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); !reflect.DeepEqual(got, before) {
		t.Fatalf("archived answer %v, want the live identities %v", got, before)
	}
	rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Terms: "retry"}, o)
	}, Options{})
	for _, r := range rows {
		if !r.Archived {
			t.Errorf("row %s is not marked archived", r.ID)
		}
	}
	requireSameAnswer(t, m, in, "after the archive move")
}

func TestNoteEditReplacesItsSectionsAndDeletionRemovesThem(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	note := func(body string) notestore.Note {
		return notestore.Note{ID: noteA, Title: "Outline", Created: at0, Edited: at1,
			Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: body}}}
	}
	writeNoteDoc(t, dir, note("retry the lane"))
	m := NewMaintainer()
	in := Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)
	if len(answerIDs(t, m, findquery.Query{Terms: "retry"})) != 1 {
		t.Fatal("the note section is not findable")
	}

	writeNoteDoc(t, dir, note("quiet now"))
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); len(got) != 0 {
		t.Errorf("an edited section still answers its old text: %v", got)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "quiet"}); len(got) != 1 {
		t.Errorf("an edited section answers %v for its new text, want one", got)
	}

	if err := notestore.New(dir).Delete(noteA); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "quiet"}); len(got) != 0 {
		t.Errorf("a deleted note still answers: %v", got)
	}
	requireSameAnswer(t, m, in, "after the note was deleted")
}

func TestBookmarkAddReprojectsItsLogAndRemovalDropsItsItem(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 6)
	mustUpdate(t, m, in)
	// Records: meta 0, seam 1 (segment 1 starts), then the turns at 2, 3, ...
	bm := Bookmark{T: at3, Text: "Ada: retry round 001", UID: uidA, Segment: 1, Record: 3}
	in.Bookmarks = []Bookmark{bm}
	rep := mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Rebuilt, []string{in.Chats[0].Path}) {
		t.Errorf("bookmark added: rebuilt %v, want only its own log", rep.Rebuilt)
	}
	// The owned bookmark merges into its source turn (§3): one row, bookmarked,
	// owned by the chat with the bookmark's UID.
	rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Terms: "round 001"}, o)
	}, Options{})
	if len(rows) != 1 || !rows[0].Bookmarked || rows[0].Chat.UID != uidA {
		t.Errorf("bookmarked turn answers %+v, want one merged, bookmarked row of the chat", rows)
	}
	requireSameAnswer(t, m, in, "after a bookmark was added")

	in.Bookmarks = nil
	rep = mustUpdate(t, m, in)
	if len(rep.Rebuilt) != 0 {
		t.Errorf("bookmark removed: rebuilt %v, want no log", rep.Rebuilt)
	}
	if rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Terms: "round 001"}, o)
	}, Options{}); len(rows) != 1 || rows[0].Bookmarked {
		t.Errorf("after removal the turn answers %+v, want one unbookmarked row", rows)
	}
	requireSameAnswer(t, m, in, "after a bookmark was removed")
}

func TestTruncationAndRewriteRebuildTheSource(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 4)
	mustUpdate(t, m, in)
	path := in.Chats[0].Path

	// Same length, different first record, then an append: the prefix no longer
	// matches the frontier, so the source is rebuilt before it resumes.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.Replace(string(data), "Ada: retry round 000", "Ben: retry round 000", 1)
	if err := os.WriteFile(path, []byte(rewritten), 0o600); err != nil {
		t.Fatal(err)
	}
	appendLog(t, path, turnEv("user", minuteAt(30), "Chen: retry after the rewrite"))
	rep := mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Rebuilt, []string{path}) {
		t.Errorf("rewritten prefix: rebuilt %v, want the source", rep.Rebuilt)
	}
	requireSameAnswer(t, m, in, "after a rewrite and an append")

	// A truncation to fewer records is a rebuild from zero.
	short := strings.SplitAfter(rewritten, "\n")[:2]
	if err := os.WriteFile(path, []byte(strings.Join(short, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	rep = mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Rebuilt, []string{path}) {
		t.Errorf("truncation: rebuilt %v, want the source", rep.Rebuilt)
	}
	requireSameAnswer(t, m, in, "after a truncation")
}

func TestIdentityChangeRebuildsTheSource(t *testing.T) {
	path := writeLog(t, seamEv(), turnEv("user", at1, "Ada: retry before the header"))
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	m := NewMaintainer()
	mustUpdate(t, m, in)
	appendLog(t, path, metaEv("poller-timeout", uidA))
	rep := mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Rebuilt, []string{path}) {
		t.Errorf("late header: rebuilt %v, want the source", rep.Rebuilt)
	}
	requireSameAnswer(t, m, in, "after the header arrived")
}

func TestRebuildFailureKeepsThePreviousGeneration(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 4)
	mustUpdate(t, m, in)
	before := m.Current()
	answer := answerIDs(t, m, findquery.Query{Terms: "retry"})

	path := in.Chats[0].Path
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil { // truncation forces a rebuild
		t.Fatal(err)
	}
	failOpen(t, path, fs.ErrPermission)
	rep, err := m.Update(in)
	if err == nil || rep.Failed != path || rep.Published {
		t.Fatalf("failed rebuild: report %+v err %v, want a failure for %s and nothing published", rep, err, path)
	}
	if m.Current() != before {
		t.Errorf("a failed rebuild replaced generation %d", before.ID)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); !reflect.DeepEqual(got, answer) {
		t.Errorf("answers after the failed rebuild %v, want %v", got, answer)
	}
}

func TestAccessLossSkipsTheSourceAndMarksTheAnswerPartial(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	other := writeLog(t, metaEv("harbor-sync", uidB), seamEv(), turnEv("user", at1, "Chen: harbor retry"))
	in.Chats = append(in.Chats, ChatSource{Path: other, Node: "harbor-sync", Title: "harbor sync", Created: at0})
	mustUpdate(t, m, in)

	path := in.Chats[0].Path
	appendLog(t, path, turnEv("user", minuteAt(40), "Ben: retry while unreadable"))
	failOpen(t, path, fs.ErrPermission)
	rep := mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Skipped, []string{path}) || !rep.Published {
		t.Fatalf("access loss: report %+v, want the source skipped and a partial generation published", rep)
	}
	res, err := m.Search(context.Background(), findquery.Query{Terms: "retry"}, Options{})
	if err != nil || !res.Partial {
		t.Fatalf("answer over a skipped source: partial %v err %v, want partial", res.Partial, err)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "unreadable"}); len(got) != 0 {
		t.Errorf("the skipped source answered its unread turn: %v", got)
	}
	// "harbor" matches the other chat's title and its turn: two answers.
	if got := answerIDs(t, m, findquery.Query{Terms: "harbor"}); len(got) != 2 {
		t.Errorf("other sources answer %v, want the harbor chat and its turn", got)
	}

	openLog = os.Open
	rep = mustUpdate(t, m, in)
	if len(rep.Skipped) != 0 {
		t.Errorf("access restored: still skipped %v", rep.Skipped)
	}
	if res, _ := m.Search(context.Background(), findquery.Query{Terms: "unreadable"}, Options{}); res.Total != 1 || res.Partial {
		t.Errorf("after access returns: total %d partial %v, want the turn and a complete answer", res.Total, res.Partial)
	}
	requireSameAnswer(t, m, in, "after access returned")
}

func TestFrontierHoldsNoInlineBytes(t *testing.T) {
	payload := "c2VjcmV0LXBheWxvYWQ=" // base64 of "secret-payload"
	path := writeLog(t, metaEv("poller-timeout", uidA),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as1", Name: "notes.txt", Storage: "inline", Bytes: payload}))
	pass, err := ProjectFrom(ChatSource{Path: path, Node: "poller-timeout"}, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if held := reflectStrings(reflect.ValueOf(pass.Next)); strings.Contains(strings.Join(held, "\n"), payload) {
		t.Fatal("the frontier holds an inline payload")
	}
}

// reflectStrings returns every string reachable from v through structs, maps,
// slices and pointers.
func reflectStrings(v reflect.Value) []string {
	switch v.Kind() {
	case reflect.String:
		return []string{v.String()}
	case reflect.Struct:
		var out []string
		for i := 0; i < v.NumField(); i++ {
			out = append(out, reflectStrings(v.Field(i))...)
		}
		return out
	case reflect.Map:
		var out []string
		for _, k := range v.MapKeys() {
			out = append(out, reflectStrings(k)...)
			out = append(out, reflectStrings(v.MapIndex(k))...)
		}
		return out
	case reflect.Slice:
		var out []string
		for i := 0; i < v.Len(); i++ {
			out = append(out, reflectStrings(v.Index(i))...)
		}
		return out
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			return reflectStrings(v.Elem())
		}
	}
	return nil
}

func TestMissingLogIsMissingAndAnAccessErrorIsAnError(t *testing.T) {
	pass, err := ProjectFrom(ChatSource{Path: filepath.Join(t.TempDir(), "absent.jsonl")}, Frontier{}, nil)
	if err != nil || !pass.Missing {
		t.Errorf("absent log: missing %v err %v, want missing and no error", pass.Missing, err)
	}
	path := writeLog(t, metaEv("poller-timeout", uidA))
	failOpen(t, path, fs.ErrPermission)
	if _, err := ProjectFrom(ChatSource{Path: path}, Frontier{}, nil); err == nil {
		t.Error("a log that cannot be opened projected without an error")
	}
}

// TestUpdateReadsOnlyTheAppendedBytes: an append to one log is the only read of
// an update; the logs that did not grow are not read at all.
func TestUpdateReadsOnlyTheAppendedBytes(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 5)
	other := writeLog(t, metaEv("harbor-sync", uidB), seamEv(), turnEv("user", at1, "Chen: harbor retry"))
	in.Chats = append(in.Chats, ChatSource{Path: other, Node: "harbor-sync", Title: "harbor sync", Created: at0})
	mustUpdate(t, m, in)

	line := []byte(`{"t":"user","time":"` + minuteAt(90) + `","text":"Ben: retry one more"}` + "\n")
	appendFile(t, in.Chats[0].Path, line)
	rep := mustUpdate(t, m, in)
	if rep.BytesRead != int64(len(line)) {
		t.Errorf("an append of %d bytes read %d bytes", len(line), rep.BytesRead)
	}
	if rep2 := mustUpdate(t, m, in); rep2.BytesRead != 0 || rep2.Published {
		t.Errorf("an idle update read %d bytes and published %v, want none", rep2.BytesRead, rep2.Published)
	}
}

// sortedKeys returns the keys of m in order, so a seeded run picks the same
// note every time (a map's range order is random).
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestIncrementalUpdatesAnswerLikeAFreshBuild applies a seeded random sequence
// of appends (whole and torn), note edits and deletions, bookmark adds and
// removals and an archive move, updating after each step. At every step and at
// the end, the incremental answers equal those of a fresh build of the same
// state.
func TestIncrementalUpdatesAnswerLikeAFreshBuild(t *testing.T) {
	rng := rand.New(rand.NewSource(20261202))
	root := t.TempDir()
	notesDir := filepath.Join(root, "notes")
	if err := os.MkdirAll(notesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	type live struct {
		path, node, title, uid string
		records                int
		torn                   string
	}
	logs := []*live{
		{path: filepath.Join(root, "poller.jsonl"), node: "poller-timeout", title: "poller timeout", uid: uidA},
		{path: filepath.Join(root, "harbor.jsonl"), node: "harbor-sync", title: "harbor sync", uid: uidB},
	}
	for _, l := range logs {
		appendLog(t, l.path, metaEv(l.node, l.uid), seamEv())
		l.records = 2
	}
	words := []string{"retry", "lab", "poller", "harbor", "quiet", "retry the lane", "re-run"}
	in := Input{Notes: notestore.New(notesDir)}
	m := NewMaintainer()
	var marks []Bookmark
	noteIDs := map[string]bool{}
	turnAt := 0
	for step := 0; step < 80; step++ {
		l := logs[rng.Intn(len(logs))]
		switch op := rng.Intn(8); op {
		case 0, 1, 2:
			turnAt++
			appendLog(t, l.path, turnEv("user", minuteAt(turnAt), fmt.Sprintf("Ada: %s step %d", words[rng.Intn(len(words))], step)))
			l.records++
		case 3:
			if l.torn == "" {
				full := fmt.Sprintf(`{"t":"assistant","time":"%s","text":"Agent: %s torn %d"}`+"\n", minuteAt(500+step), words[rng.Intn(len(words))], step)
				cut := 1 + rng.Intn(len(full)-2)
				appendRaw(t, l.path, full[:cut])
				l.torn = full[cut:]
			} else {
				appendRaw(t, l.path, l.torn)
				l.torn = ""
				l.records++
			}
		case 4:
			id := fmt.Sprintf("2026110%dT120000-%08x", 1+rng.Intn(3), step)
			writeNoteDoc(t, notesDir, notestore.Note{ID: id, Title: "Outline " + words[rng.Intn(len(words))],
				Created: at0, Edited: minuteAt(step), Sections: []notestore.Section{{ID: "s1", Title: "Plan",
					Body: words[rng.Intn(len(words))] + " step " + fmt.Sprint(step)}}})
			noteIDs[id] = true
		case 5:
			if ids := sortedKeys(noteIDs); len(ids) > 0 {
				_ = notestore.New(notesDir).Delete(ids[0])
				delete(noteIDs, ids[0])
			}
		case 6:
			if l.records > 2 {
				rec := 2 + rng.Intn(l.records-2)
				marks = append(marks, Bookmark{T: minuteAt(600 + step), Text: "bookmark " + fmt.Sprint(step),
					UID: l.uid, Segment: 0, Record: rec})
			}
		case 7:
			if len(marks) > 0 {
				i := rng.Intn(len(marks))
				marks = append(marks[:i], marks[i+1:]...)
			}
		}
		in.Chats = in.Chats[:0]
		for _, c := range logs {
			in.Chats = append(in.Chats, ChatSource{Path: c.path, Node: c.node, Title: c.title, Created: at0})
		}
		in.Bookmarks = append([]Bookmark(nil), marks...)
		mustUpdate(t, m, in)
		if step%10 == 9 {
			requireSameAnswer(t, m, in, fmt.Sprintf("step %d", step))
		}
	}
	requireSameAnswer(t, m, in, "final state")
}

// TestActivityKeepsTheNewestMessageAcrossAppends: a pass that appends an older
// message to a log whose newest message is already applied must keep that
// newest time as the chat's activity, as a fresh build does. (Found by
// TestIncrementalUpdatesAnswerLikeAFreshBuild: the state copy dropped the
// newest time, so the chat's rank moved on some appends.)
func TestActivityKeepsTheNewestMessageAcrossAppends(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(), turnEv("user", minuteAt(50), "Ada: poller retry"))
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	m := NewMaintainer()
	mustUpdate(t, m, in)
	appendLog(t, path, turnEv("user", minuteAt(10), "Ben: poller again"))
	mustUpdate(t, m, in)

	fresh := NewMaintainer()
	mustUpdate(t, fresh, in)
	got, want := m.Current().activity, fresh.Current().activity
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("incremental activity %v, fresh build %v: an older append moved the chat's newest message time", got, want)
	}
}
