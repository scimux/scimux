package findindex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// countLogOpens counts the logs an update opens until the test ends.
func countLogOpens(t *testing.T) *int {
	t.Helper()
	n := new(int)
	prev := openLog
	openLog = func(p string) (*os.File, error) {
		*n++
		return prev(p)
	}
	t.Cleanup(func() { openLog = prev })
	return n
}

// TestUnchangedLogIsNotOpened: a log the same size as its frontier costs one
// stat, not an open, on an update that finds it unchanged (the stat gate, G0-2).
// A grown log is still opened.
func TestUnchangedLogIsNotOpened(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	mustUpdate(t, m, in)
	opens := countLogOpens(t)
	if rep := mustUpdate(t, m, in); rep.Published || rep.BytesRead != 0 {
		t.Fatalf("an idle update published %v and read %d bytes", rep.Published, rep.BytesRead)
	}
	if *opens != 0 {
		t.Errorf("an idle update opened %d unchanged logs, want none", *opens)
	}
	*opens = 0
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(90), "Ben: retry one more"))
	mustUpdate(t, m, in)
	if *opens != 1 {
		t.Errorf("an update after one append opened %d logs, want the grown one", *opens)
	}
}

// noteDoc is a one-section note whose body names the text a query finds.
func noteDoc(id, body string) notestore.Note {
	return notestore.Note{ID: id, Title: "Outline", Created: at0, Edited: at1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: body}}}
}

// TestUntouchedNoteIsNotReread: an update reads a note file only when its size
// or modification time changed (the stat gate, G0-2). The check replaces an
// untouched note's file with unparseable text of the same size and time: a
// stat-gated update keeps the note it read, a re-read would drop it. An edit
// with a new size is picked up at once.
func TestUntouchedNoteIsNotReread(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	writeNoteDoc(t, dir, noteDoc(noteA, "retry the lane"))
	writeNoteDoc(t, dir, noteDoc(noteB, "quiet harbor"))
	m := NewMaintainer()
	in := Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)

	path := filepath.Join(dir, noteB, "note.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", int(fi.Size()))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "harbor"}); len(got) != 1 {
		t.Errorf("an untouched note was re-read: %v, want the note it read before", got)
	}

	writeNoteDoc(t, dir, noteDoc(noteA, "quiet now"))
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); len(got) != 0 {
		t.Errorf("an edited note still answers its old text: %v", got)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "quiet"}); len(got) != 2 {
		t.Errorf("an edited note answers %v for its new text, want two (edited and cached)", got)
	}
}

// TestLargeTurnsAreChunkedByTheirText: a log of large turns is split into
// segments by text, not only by item count, so an append rebuilds the segment it
// reaches and the central segment, and leaves every earlier segment as it was.
func TestLargeTurnsAreChunkedByTheirText(t *testing.T) {
	body := strings.Repeat("retry lane ", 400)
	evs := []sessionlog.Event{metaEv("poller-timeout", uidA), seamEv()}
	for i := 0; i < 40; i++ {
		evs = append(evs, turnEv("user", minuteAt(i+1), fmt.Sprintf("Ada: %03d %s", i, body)))
	}
	path := writeLog(t, evs...)
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	m := NewMaintainer()
	mustUpdate(t, m, in)
	if n := len(m.logs[path].segs); n < 4 {
		t.Fatalf("40 turns of 4 KiB made %d segments, want the text split into at least 4", n)
	}
	before := m.Current().segs
	appendLog(t, path, turnEv("user", minuteAt(41), "Ben: retry one more"))
	mustUpdate(t, m, in)
	after := m.Current().segs
	for i := 0; i < len(before)-2; i++ {
		if after[i] != before[i] {
			t.Fatalf("an append rebuilt segment %d of the log's %d, want only the last", i, len(before)-1)
		}
	}
}

// TestRetitledChatIsUpdatedWithoutReadingItsLog: a chat whose title changed,
// with its log the same size, takes the new title without a read of the log.
func TestRetitledChatIsUpdatedWithoutReadingItsLog(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 2)
	mustUpdate(t, m, in)
	opens := countLogOpens(t)
	in.Chats[0].Title = "poller timeout, renamed"
	mustUpdate(t, m, in)
	if *opens != 0 {
		t.Errorf("a retitled chat opened its log %d times, want none", *opens)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "renamed"}); len(got) != 1 {
		t.Errorf("the new title answers %v, want the chat", got)
	}
	requireSameAnswer(t, m, in, "after a retitle")
}

// TestNotesStoreEdgesAreNoNotesOrSkipped: a notes directory that does not exist
// holds no notes; a stray file, the archive directory, a note directory without
// a note file and one with a note file that does not parse are all skipped.
func TestNotesStoreEdgesAreNoNotesOrSkipped(t *testing.T) {
	m := NewMaintainer()
	in := Input{Notes: notestore.New(filepath.Join(t.TempDir(), "absent"))}
	mustUpdate(t, m, in)
	if len(m.central) != 0 {
		t.Errorf("a missing notes directory gave %d items, want none", len(m.central))
	}

	dir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(filepath.Join(dir, noteC), 0o700); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "20260904T120000-d0000000")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "note.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeNoteDoc(t, dir, noteDoc(noteA, "retry the lane"))
	if err := os.WriteFile(filepath.Join(dir, "stray.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeNoteDoc(t, filepath.Join(dir, "archive"), noteDoc(noteB, "quiet harbor"))
	in = Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "harbor"}); len(got) != 0 {
		t.Errorf("the archive directory answers %v, want none", got)
	}
	if got := answerIDs(t, m, findquery.Query{Terms: "retry"}); len(got) != 1 {
		t.Errorf("the note beside an empty note directory answers %v, want one", got)
	}
	requireSameAnswer(t, m, in, "beside a note directory without a note file or a broken one")
}

// TestMaintainerKeepsTheNotesListOrder: the notes come in the order the store
// lists them, by stored order and then by ID.
func TestMaintainerKeepsTheNotesListOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	first := noteDoc(noteB, "quiet harbor")
	first.Order = 1
	second := noteDoc(noteA, "retry the lane")
	second.Order = 2
	writeNoteDoc(t, dir, second)
	writeNoteDoc(t, dir, first)
	m := NewMaintainer()
	in := Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)
	if len(m.central) < 2 || m.central[0].ID != "note|"+noteB+"|s1" || m.central[1].ID != "note|"+noteA+"|s1" {
		t.Errorf("the notes come as %v, want the stored order", []string{m.central[0].ID, m.central[1].ID})
	}
}

// TestSameSizeNoteEditWithANewTimeIsPickedUp: a note file that keeps its size
// but gets a new modification time is read again (the stat gate compares both).
func TestSameSizeNoteEditWithANewTimeIsPickedUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	writeNoteDoc(t, dir, noteDoc(noteA, "retry the lane"))
	m := NewMaintainer()
	in := Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)

	writeNoteDoc(t, dir, noteDoc(noteA, "retry the lamp"))
	path := filepath.Join(dir, noteA, "note.json")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "lamp"}); len(got) != 1 {
		t.Errorf("a same-size edit with a new time answers %v for its new text, want one", got)
	}
}
