package findindex

import (
	"context"
	"reflect"
	"testing"
	"time"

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

// TestR2LeaseRenewsOnUseAndExpiresAfterIdle: a cursor past MaxHeld stays while
// it was used within ten minutes, and is refused once that lease runs out.
// Using it starts the ten minutes again. Exactly ten minutes has expired.
func TestR2LeaseRenewsOnUseAndExpiresAfterIdle(t *testing.T) {
	m := NewMaintainer()
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	cursor, want := r2Cursor(t, m, in, MaxHeld+2)
	q := findquery.Query{Terms: "retry"}
	now = now.Add(leaseTTL - time.Minute)
	kept, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: cursor})
	if err != nil || kept.Status != StatusOK || !reflect.DeepEqual(orderedIDs(kept.Rows), want) {
		t.Fatalf("R2: inside the lease: status %s rows %v err %v, want %v", kept.Status, orderedIDs(kept.Rows), err, want)
	}
	now = now.Add(9 * time.Minute)
	renewed, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: cursor})
	if err != nil || renewed.Status != StatusOK || !reflect.DeepEqual(orderedIDs(renewed.Rows), want) {
		t.Fatalf("R2: a use renews the lease: status %s rows %v err %v", renewed.Status, orderedIDs(renewed.Rows), err)
	}
	now = now.Add(leaseTTL)
	dead, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: cursor})
	if err != nil || dead.Status != StatusRestart || len(dead.Rows) != 0 {
		t.Fatalf("R2: an idle lease: status %s rows %d err %v, want %s", dead.Status, len(dead.Rows), err, StatusRestart)
	}
}

// TestR2NewestGenerationsStayAfterTheLeaseExpires: a generation inside the
// newest MaxHeld is served after its lease expires.
func TestR2NewestGenerationsStayAfterTheLeaseExpires(t *testing.T) {
	m := NewMaintainer()
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil || first.Next == "" {
		t.Fatalf("first page: %+v err %v", first, err)
	}
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(70), "Ben: retry later"))
	mustUpdate(t, m, in)
	now = now.Add(leaseTTL)
	got, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: first.Next})
	if err != nil || got.Status != StatusOK || len(got.Rows) == 0 {
		t.Fatalf("R2: a generation inside MaxHeld after the lease: status %s rows %d err %v", got.Status, len(got.Rows), err)
	}
}

// TestR2HeldPageReportsNewerMatches: a page of a held generation names how many
// matches the current generation has beyond the snapshot, and shows the
// snapshot's rows. The current generation's own page names zero.
func TestR2HeldPageReportsNewerMatches(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil || first.Next == "" || first.Newer != 0 {
		t.Fatalf("first page: %+v err %v", first, err)
	}
	snap := first.Total
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(70), "Ben: nothing here"))
	mustUpdate(t, m, in)
	same, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: first.Next})
	if err != nil || same.Status != StatusOK || same.Newer != 0 {
		t.Fatalf("R2: newer with no new match: status %s newer %d err %v", same.Status, same.Newer, err)
	}
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(71), "Ben: retry later"))
	mustUpdate(t, m, in)
	grown, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: first.Next})
	if err != nil || grown.Status != StatusOK {
		t.Fatalf("held page: status %s err %v", grown.Status, err)
	}
	cur, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	want := cur.Total - snap
	if cur.Newer != 0 || want < 1 || grown.Newer != want {
		t.Fatalf("R2: newer %d, want %d (current %d snapshot %d, current page newer %d)", grown.Newer, want, cur.Total, snap, cur.Newer)
	}
	if reflect.DeepEqual(orderedIDs(grown.Rows), orderedIDs(cur.Rows)) {
		t.Fatal("R2: the held page showed the current generation's rows")
	}
}

// TestR2HeldSectionReportsNewerMatches: a grouped page names the newer count
// on the result and on the section that grew.
func TestR2HeldSectionReportsNewerMatches(t *testing.T) {
	m := NewMaintainer()
	in, _, b := swLogs(t)
	for i := 0; i < 4; i++ {
		appendLog(t, b, turnEv("user", minuteAt(10+i), "Ben: retry extra"))
	}
	mustUpdate(t, m, in)
	q := findquery.Query{Terms: "retry"}
	opt := Options{Limit: 1, Origin: ChatRef{UID: uidA}, HasOrigin: true}
	first, err := m.Search(context.Background(), q, opt)
	if err != nil {
		t.Fatal(err)
	}
	var next string
	var snap int
	for _, s := range first.Sections {
		if s.Name == SectionOtherChats {
			next, snap = s.Next, s.Total
		}
	}
	if next == "" || snap < 2 {
		t.Fatalf("other chats page: next %q total %d sections %+v", next, snap, first.Sections)
	}
	appendLog(t, b, turnEv("user", minuteAt(40), "Ben: retry extra"))
	mustUpdate(t, m, in)
	opt.Cursor = next
	page, err := m.Search(context.Background(), q, opt)
	if err != nil || page.Status != StatusOK || len(page.Sections) != 1 {
		t.Fatalf("held section: status %s sections %d err %v", page.Status, len(page.Sections), err)
	}
	if page.Newer < 1 || page.Sections[0].Newer < 1 || page.Sections[0].Name != SectionOtherChats {
		t.Fatalf("R2: section newer: result %d section %+v, snapshot total %d", page.Newer, page.Sections[0], snap)
	}
	cur, err := m.Search(context.Background(), q, Options{Limit: 1, Origin: opt.Origin, HasOrigin: true})
	if err != nil {
		t.Fatal(err)
	}
	var curOther int
	for _, s := range cur.Sections {
		if s.Name == SectionOtherChats {
			curOther = s.Total
		}
	}
	if page.Sections[0].Newer != curOther-snap {
		t.Fatalf("R2: section newer %d, want %d", page.Sections[0].Newer, curOther-snap)
	}
}

// TestR2MalformedCursorStaysBad: a cursor that does not parse is invalid, including
// a fifth field that is not a number. A foreign epoch is results_changed instead.
func TestR2MalformedCursorStaysBad(t *testing.T) {
	m := NewMaintainer()
	mustUpdate(t, m, retryInput(t, 9))
	q := findquery.Query{Terms: "retry"}
	for _, c := range []string{"bogus", "1..", "1..x.0", "zz.a.0.abcd", "1..4.abcd.zz"} {
		got, err := m.Search(context.Background(), q, Options{Cursor: c})
		if err != nil || got.Status != StatusBadCursor || len(got.Rows) != 0 {
			t.Fatalf("R2: %q status %s rows %d err %v, want %s", c, got.Status, len(got.Rows), err, StatusBadCursor)
		}
	}
}

// errAfter is a context whose Err stays nil until call n, then reports
// canceled. The page search checks once; the recount is the next check.
type errAfter struct{ n, at int }

func (c *errAfter) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *errAfter) Done() <-chan struct{}       { return nil }
func (c *errAfter) Value(any) any               { return nil }
func (c *errAfter) Err() error {
	c.n++
	if c.n >= c.at {
		return context.Canceled
	}
	return nil
}

// TestR2bCancelledRecountLeavesNewerAtZero: the recount of a held page uses
// the request's context. A cancel during that recount leaves newer at zero
// instead of the current generation's growth.
func TestR2bCancelledRecountLeavesNewerAtZero(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 30)
	mustUpdate(t, m, in)
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil || first.Next == "" {
		t.Fatalf("first page: %+v err %v", first, err)
	}
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(71), "Ben: retry later"))
	mustUpdate(t, m, in)
	got, err := m.Search(&errAfter{at: 2}, q, Options{Limit: 4, Cursor: first.Next})
	if err != nil {
		t.Fatalf("R2b: the page itself failed: %v", err)
	}
	if got.Newer != 0 {
		t.Fatalf("R2b: a cancelled recount left newer %d, want 0", got.Newer)
	}
}

func TestR2CancelledSearchReturnsTheError(t *testing.T) {
	m := NewMaintainer()
	mustUpdate(t, m, retryInput(t, 3))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := m.Search(ctx, findquery.Query{Terms: "retry"}, Options{})
	if err == nil {
		t.Fatal("R2: a cancelled search returned no error")
	}
}
