package findindex

import (
	"context"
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
