package findindex

import (
	"context"
	"reflect"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
)

// TestF1DeferredBookmarkRebuildKeepsTheChatAndOwnsOnTheNextPass: a new bookmark
// forces a rebuild from byte zero. When that read is over the sweep bound the
// pass defers it. The chat's messages must still be found, and a later pass
// that can afford the read must make the bookmark own its record.
func TestF1DeferredBookmarkRebuildKeepsTheChatAndOwnsOnTheNextPass(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 6)
	mustUpdate(t, m, in)
	if !swHas(t, m, "round 000") {
		t.Fatal("the chat's messages are not found before the bookmark")
	}
	// Records: meta 0, seam 1, then the turns. "round 001" is the second turn.
	in.Bookmarks = []Bookmark{{
		T: at3, Text: "Ada: retry round 001", UID: uidA, Segment: 1, Record: 3,
	}}
	rep, err := m.Sweep(in, Sweep{Bound: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Deferred) != 1 || rep.Deferred[0] != in.Chats[0].Path {
		t.Fatalf("F1: deferred %q, want the bookmarked log", rep.Deferred)
	}
	if !swHas(t, m, "round 000") {
		t.Fatal("F1: a deferred bookmark rebuild wiped the chat's messages")
	}
	if len(rep.Rebuilt) != 0 || len(rep.Changed) != 0 {
		t.Fatalf("F1: a deferred rebuild reports rebuilt %q changed %q, want neither", rep.Rebuilt, rep.Changed)
	}
	mustUpdate(t, m, in)
	rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Terms: "round 001"}, o)
	}, Options{})
	if len(rows) != 1 || !rows[0].Bookmarked || rows[0].Chat.UID != uidA {
		t.Fatalf("F1: after a pass that can afford the read the bookmark does not own its record: %+v", rows)
	}
}

// TestF2BookmarkKeepsItsOwnerWhenAnotherChatIsToppedUp: a bookmark added while
// a sweep examines only a different chat must still own its record once a pass
// examines its own log. Marking it before that pass never rebuilds the log.
func TestF2BookmarkKeepsItsOwnerWhenAnotherChatIsToppedUp(t *testing.T) {
	m := NewMaintainer()
	in, _, b := swLogs(t)
	mustUpdate(t, m, in)
	// The bookmark's own text is not the turn's, so the row is the bookmark and
	// its chat is the owner the log's rebuild resolved. A merge with the turn
	// would show the turn's chat even when the bookmark was never owned.
	in.Bookmarks = []Bookmark{{
		T: at3, Text: "saved mark alpha", UID: uidA, Segment: 1, Record: 2,
	}}
	if _, err := m.Sweep(in, Sweep{Due: func(p string) bool { return p == b }}); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	rows := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Terms: "saved mark"}, o)
	}, Options{})
	if len(rows) != 1 || rows[0].Kind != KindBookmark || rows[0].Chat.UID != uidA {
		t.Fatalf("F2: the bookmark does not show its chat: %+v", rows)
	}
}

// r2Cursor is the second page of a 30-turn log, then n publishes that would
// evict a generation held only by MaxHeld.
func r2Cursor(t *testing.T, m *Maintainer, in Input, n int) (string, []string) {
	t.Helper()
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil || first.Next == "" {
		t.Fatalf("first page: %+v err %v", first, err)
	}
	held := mustSearch(t, m.Current(), q, Options{Limit: 4, Cursor: first.Next})
	for i := 0; i < n; i++ {
		appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(60+i), "Ben: retry later"))
		mustUpdate(t, m, in)
	}
	return first.Next, orderedIDs(held.Rows)
}

func TestR2CursorStaysValidAcrossSixPublishes(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	cursor, want := r2Cursor(t, m, in, 6)
	got, err := m.Search(context.Background(), findquery.Query{Terms: "retry"}, Options{Limit: 4, Cursor: cursor})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusOK || !reflect.DeepEqual(orderedIDs(got.Rows), want) {
		t.Fatalf("R2: cursor across 6 publishes: status %s rows %v, want the snapshot page %v",
			got.Status, orderedIDs(got.Rows), want)
	}
}

func TestR2AtMostSixteenLeasedGenerationsAreHeld(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	q := findquery.Query{Terms: "retry"}
	var cursors []string
	for i := 0; i < 18; i++ {
		res, err := m.Search(context.Background(), q, Options{Limit: 4})
		if err != nil || res.Next == "" {
			t.Fatalf("generation %d: %+v err %v", i, res, err)
		}
		cursors = append(cursors, res.Next)
		if i == 17 {
			break
		}
		appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(80+i), "Ben: retry later"))
		mustUpdate(t, m, in)
	}
	oldest, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: cursors[0]})
	if err != nil {
		t.Fatal(err)
	}
	if oldest.Status != StatusRestart {
		t.Fatalf("R2: the generation past the cap of 16: status %s, want %s", oldest.Status, StatusRestart)
	}
	kept, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: cursors[1]})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Status != StatusOK || len(kept.Rows) == 0 {
		t.Fatalf("R2: a generation inside the cap of 16: status %s rows %d, want the snapshot", kept.Status, len(kept.Rows))
	}
}

func TestR2PreRestartCursorIsRefused(t *testing.T) {
	in := retryInput(t, 30)
	first := NewMaintainer()
	mustUpdate(t, first, in)
	q := findquery.Query{Terms: "retry"}
	page, err := first.Search(context.Background(), q, Options{Limit: 4})
	if err != nil || page.Next == "" {
		t.Fatalf("first page: %+v err %v", page, err)
	}
	restarted := NewMaintainer()
	mustUpdate(t, restarted, in)
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(90), "Ben: retry after the restart"))
	mustUpdate(t, restarted, in)
	got, err := restarted.Search(context.Background(), q, Options{Limit: 4, Cursor: page.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusRestart || len(got.Rows) != 0 {
		t.Fatalf("R2: a pre-restart cursor was served from the new snapshot: status %s rows %d", got.Status, len(got.Rows))
	}
}

// TestR2LegacyCursorIsRefused: a cursor without this index's epoch (the shape
// written before a restart) must not page the generation number it names.
func TestR2LegacyCursorIsRefused(t *testing.T) {
	m := NewMaintainer()
	mustUpdate(t, m, retryInput(t, 9))
	q := findquery.Query{Terms: "retry"}
	c := encodeCursor(1, "", 4, queryHash(q, Options{}))
	got, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: c})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusRestart || len(got.Rows) != 0 {
		t.Fatalf("R2: a cursor from before this index was served: status %s rows %d", got.Status, len(got.Rows))
	}
}
