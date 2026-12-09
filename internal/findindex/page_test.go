package findindex

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// minuteAt is a synthetic UTC stamp n minutes after at0.
func minuteAt(n int) string {
	t, _ := time.Parse(time.RFC3339, at0)
	return t.Add(time.Duration(n) * time.Minute).Format(time.RFC3339)
}

// bulkItems are n messages in chat A, each matching "retry", one minute apart,
// so every row has its own stamp and rank.
func bulkItems(n int) []Item {
	items := []Item{fxChat(chatA, "poller timeout", at0)}
	for i := 0; i < n; i++ {
		items = append(items, fxMsg(chatA, 0, i+2, "user", fmt.Sprintf("Ada: retry round %03d", i), minuteAt(i+1)))
	}
	return items
}

// pageAll follows every continuation of one answer and returns the rows of
// every page, flat or per section, in the order the pages give them.
func pageAll(t *testing.T, search func(Options) (Result, error), opt Options) []Row {
	t.Helper()
	res, err := search(opt)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(res.Sections) == 0 {
		rows := append([]Row(nil), res.Rows...)
		return append(rows, followCursor(t, search, opt, res.Next, false)...)
	}
	var rows []Row
	for _, s := range res.Sections {
		rows = append(rows, s.Rows...)
		rows = append(rows, followCursor(t, search, opt, s.Next, true)...)
	}
	return rows
}

// followCursor returns the rows of every page after cursor next, up to a bound
// that stops a runaway continuation.
func followCursor(t *testing.T, search func(Options) (Result, error), opt Options, next string, grouped bool) []Row {
	t.Helper()
	var rows []Row
	for i := 0; next != "" && i < 10000; i++ {
		o := opt
		o.Cursor = next
		res, err := search(o)
		if err != nil {
			t.Fatalf("page %q: %v", next, err)
		}
		if grouped {
			if len(res.Sections) != 1 {
				t.Fatalf("cursor %q returned %d sections, want one", next, len(res.Sections))
			}
			rows = append(rows, res.Sections[0].Rows...)
			next = res.Sections[0].Next
			continue
		}
		rows = append(rows, res.Rows...)
		next = res.Next
	}
	return rows
}

// mustSearch answers q from a generation, failing the test on an error.
func mustSearch(t *testing.T, g *Generation, q findquery.Query, opt Options) Result {
	t.Helper()
	res, err := g.Search(context.Background(), q, opt)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	return res
}

// retryInput is one log of n "retry" turns, one minute apart, in chat A.
func retryInput(t *testing.T, n int) Input {
	evs := []sessionlog.Event{metaEv("poller-timeout", uidA), seamEv()}
	for i := 0; i < n; i++ {
		evs = append(evs, turnEv("user", minuteAt(i+1), fmt.Sprintf("Ada: retry round %03d", i)))
	}
	path := writeLog(t, evs...)
	return Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
}

func TestPageSizeIsBoundedAndZeroMeansTheDefault(t *testing.T) {
	ix := Build(bulkItems(60))
	q := findquery.Query{Terms: "retry"}
	cases := map[string]struct {
		limit int
		want  int
	}{
		"zero is the default page": {0, DefaultLimit},
		"negative is the default":  {-3, DefaultLimit},
		"a small page is honoured": {7, 7},
		"a large page is capped":   {1000, MaxLimit},
	}
	for name, c := range cases {
		res := ix.Search(q, Options{Limit: c.limit})
		if len(res.Rows) != c.want {
			t.Errorf("%s: %d rows, want %d", name, len(res.Rows), c.want)
		}
		if res.Total != 60 {
			t.Errorf("%s: total %d, want every match counted (60)", name, res.Total)
		}
	}
}

func TestPagesGiveEveryMatchOnceInRankOrder(t *testing.T) {
	ix := Build(bulkItems(45))
	q := findquery.Query{Terms: "retry"}
	search := func(opt Options) (Result, error) { return ix.SearchCtx(context.Background(), q, opt) }
	small := pageAll(t, search, Options{Limit: 7})
	large := pageAll(t, search, Options{Limit: MaxLimit})
	if len(small) != 45 {
		t.Fatalf("pages of 7 give %d rows, want the 45 matches", len(small))
	}
	if !reflect.DeepEqual(orderedIDs(small), orderedIDs(large)) {
		t.Errorf("page size changed the order:\n%v\n%v", orderedIDs(small), orderedIDs(large))
	}
	seen := map[string]bool{}
	for _, id := range orderedIDs(small) {
		if seen[id] {
			t.Errorf("match %s repeats across pages", id)
		}
		seen[id] = true
	}
}

func TestCursorNamesTheGenerationAndThePosition(t *testing.T) {
	m := NewMaintainer()
	rep, err := m.Update(retryInput(t, 9))
	if err != nil || !rep.Published || rep.Gen == 0 {
		t.Fatalf("Update: %+v err %v, want a published generation", rep, err)
	}
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if first.Gen != rep.Gen || len(first.Rows) != 4 || first.Next == "" {
		t.Fatalf("first page: gen %d rows %d next %q, want gen %d, 4 rows and a cursor",
			first.Gen, len(first.Rows), first.Next, rep.Gen)
	}
	second, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	all := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), q, o)
	}, Options{Limit: 4})
	if len(all) != 9 {
		t.Fatalf("union of pages has %d rows, want 9", len(all))
	}
	if !reflect.DeepEqual(orderedIDs(second.Rows), orderedIDs(all[4:8])) {
		t.Errorf("second page = %v, want the rows at positions 4..7 of the answer", orderedIDs(second.Rows))
	}
}

func TestCursorOfAHeldGenerationIsServedFromThatGeneration(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 9)
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	q := findquery.Query{Terms: "retry"}
	ctx := context.Background()
	first, err := m.Search(ctx, q, Options{Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	old := m.Current()
	wantSecond := mustSearch(t, old, q, Options{Limit: 4, Cursor: first.Next})

	in.Chats[0].Title = "poller timeout, renamed"
	logPath := in.Chats[0].Path
	appendLog(t, logPath, turnEv("user", minuteAt(50), "Ben: retry the newest turn"))
	if rep, err := m.Update(in); err != nil || !rep.Published {
		t.Fatalf("Update after an append: %+v err %v, want a new generation", rep, err)
	}

	got, err := m.Search(ctx, q, Options{Limit: 4, Cursor: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusOK || !reflect.DeepEqual(orderedIDs(got.Rows), orderedIDs(wantSecond.Rows)) {
		t.Errorf("held generation page = status %s %v, want the old generation's page %v",
			got.Status, orderedIDs(got.Rows), orderedIDs(wantSecond.Rows))
	}
	if got.Gen != old.ID {
		t.Errorf("held page names generation %d, want %d", got.Gen, old.ID)
	}
	fresh, err := m.Search(ctx, q, Options{Limit: 1})
	if err != nil || fresh.Total != 10 || len(fresh.Rows) != 1 {
		t.Errorf("fresh query after the append: total %d rows %v err %v, want the new turn", fresh.Total, fresh.Rows, err)
	}
}

func TestCursorOfAnEvictedGenerationRestarts(t *testing.T) {
	m := NewMaintainer()
	// The cursor's generation is leased, so MaxHeld alone no longer drops it.
	// Push it past MaxHeld, then let the lease expire. Exactly leaseTTL is gone.
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	in := retryInput(t, 9)
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	q := findquery.Query{Terms: "retry"}
	first, err := m.Search(context.Background(), q, Options{Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxHeld+2; i++ {
		appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(60+i), "Ben: retry later"))
		if _, err := m.Update(in); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(leaseTTL)
	res, err := m.Search(context.Background(), q, Options{Limit: 4, Cursor: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusRestart || len(res.Rows) != 0 {
		t.Errorf("evicted cursor: status %s rows %d, want %s and no rows", res.Status, len(res.Rows), StatusRestart)
	}
}

func TestMalformedOrForeignCursorIsRefused(t *testing.T) {
	ix := Build(bulkItems(9))
	first := ix.Search(findquery.Query{Terms: "retry"}, Options{Limit: 4})
	for name, c := range map[string]string{
		"not a cursor":     "bogus",
		"missing position": "1..",
		"bad position":     "1..x.0",
	} {
		res := ix.Search(findquery.Query{Terms: "retry"}, Options{Limit: 4, Cursor: c})
		if res.Status != StatusBadCursor || len(res.Rows) != 0 {
			t.Errorf("%s: status %s rows %d, want %s", name, res.Status, len(res.Rows), StatusBadCursor)
		}
	}
	foreign := ix.Search(findquery.Query{Terms: "harbor"}, Options{Limit: 4, Cursor: first.Next})
	if foreign.Status != StatusBadCursor {
		t.Errorf("a cursor of another query: status %s, want %s", foreign.Status, StatusBadCursor)
	}
}

// tickCtx reports cancellation from its (after+1)-th call to Err on, and
// counts every call.
type tickCtx struct {
	context.Context
	calls *int
	after int
}

func (c tickCtx) Err() error {
	*c.calls++
	if *c.calls > c.after {
		return context.Canceled
	}
	return nil
}

func TestCancelledQueryReturnsPromptlyAndPublishesNothing(t *testing.T) {
	m := NewMaintainer()
	if _, err := m.Update(retryInput(t, 9)); err != nil {
		t.Fatal(err)
	}
	before := m.Current().ID
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := m.Search(ctx, findquery.Query{Terms: "retry"}, Options{})
	if err != context.Canceled || len(res.Rows) != 0 || res.Total != 0 {
		t.Errorf("cancelled query: err %v rows %d total %d, want context.Canceled and nothing", err, len(res.Rows), res.Total)
	}
	if m.Current().ID != before {
		t.Errorf("a cancelled query changed the generation to %d", m.Current().ID)
	}
}

func TestCancellationIsCheckedWithinEachPageOfEntries(t *testing.T) {
	ix := Build(bulkItems(5000))
	calls := 0
	ctx := tickCtx{Context: context.Background(), calls: &calls, after: 2}
	res, err := ix.SearchCtx(ctx, findquery.Query{Terms: "retry"}, Options{})
	if err != context.Canceled || len(res.Rows) != 0 {
		t.Fatalf("err %v rows %d, want context.Canceled and no rows", err, len(res.Rows))
	}
	if calls > 4 {
		t.Errorf("%d cancellation checks over 5000 entries, want a check every bounded interval (≤ 4)", calls)
	}
}

func TestQueryReadsOneImmutableGeneration(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 9)
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	q := findquery.Query{Terms: "retry"}
	g1 := m.Current()
	before := mustSearch(t, g1, q, Options{Limit: MaxLimit})
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(70), "Ben: retry after the publish"))
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	after := mustSearch(t, g1, q, Options{Limit: MaxLimit})
	if after.Total != before.Total || !reflect.DeepEqual(orderedIDs(after.Rows), orderedIDs(before.Rows)) {
		t.Errorf("held generation %d answers %d rows after a publish, first answered %d", g1.ID, after.Total, before.Total)
	}
	if m.Current().ID <= g1.ID {
		t.Errorf("current generation %d did not move past %d", m.Current().ID, g1.ID)
	}
}

func TestUnchangedUpdatePublishesNothing(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	first, err := m.Update(in)
	if err != nil || !first.Published {
		t.Fatalf("first update: %+v err %v, want published", first, err)
	}
	again, err := m.Update(in)
	if err != nil {
		t.Fatal(err)
	}
	if again.Published || again.Gen != first.Gen || m.Current().ID != first.Gen {
		t.Errorf("duplicate notification: %+v, current %d; want no new generation after %d", again, m.Current().ID, first.Gen)
	}
}

func TestThisChatMoreExpandsTheSection(t *testing.T) {
	items := bulkItems(6)
	for i := 0; i < 30; i++ {
		items = append(items, fxMsg(chatC, 0, i+2, "user", fmt.Sprintf("Chen: retry harbor %d", i), minuteAt(i+1)))
	}
	ix := Build(items)
	opt := Options{Origin: chatA, HasOrigin: true}
	res := ix.Search(findquery.Query{Terms: "retry"}, opt)
	this := res.Sections[0]
	if this.Name != SectionThisChat || len(this.Rows) != thisChatShown || this.Total != 6 || this.Next == "" {
		t.Fatalf("this chat first page: %+v, want %d rows of 6 and a cursor", this, thisChatShown)
	}
	more, err := ix.SearchCtx(context.Background(), findquery.Query{Terms: "retry"},
		Options{Origin: chatA, HasOrigin: true, Cursor: this.Next})
	if err != nil {
		t.Fatal(err)
	}
	if len(more.Sections) != 1 || len(more.Sections[0].Rows) != 3 || more.Sections[0].Next != "" {
		t.Fatalf("more: sections %+v, want the last three of This chat and no cursor", more.Sections)
	}
	got := append(orderedIDs(this.Rows), orderedIDs(more.Sections[0].Rows)...)
	if !reflect.DeepEqual(got, orderedIDs(pageAll(t, func(o Options) (Result, error) {
		return ix.SearchCtx(context.Background(), findquery.Query{Terms: "retry"}, o)
	}, Options{Origin: chatA, HasOrigin: true})[:6])) {
		t.Errorf("This chat over its pages = %v", got)
	}
}

func TestThisChatHoldsNotesRelatedToTheOriginAndItsBookmarks(t *testing.T) {
	items := []Item{
		fxChat(chatA, "poller timeout", "2026-09-20T12:00:00Z"),
		fxChat(chatC, "harbor sync", "2026-08-15T09:00:00Z"),
		fxSection("20260905T090000-aaaaaaaa", "20260905T090100-s1", "Plan", "Steps",
			"retry the lane", "2026-09-05T09:00:00Z", chatA),
		fxSection("20260905T090000-bbbbbbbb", "20260905T090100-s2", "Plan", "Other",
			"retry elsewhere", "2026-09-05T09:00:00Z", chatC),
		fxBookmark("2026-11-05T09:00:00Z", "retry kept in chat A", chatA, chatA.UID, 0, 9),
	}
	res := Build(items).Search(findquery.Query{Terms: "retry"}, Options{Origin: chatA, HasOrigin: true})
	here := sectionNamed(res.Sections, SectionThisChat)
	there := sectionNamed(res.Sections, SectionOtherChats)
	if !reflect.DeepEqual(sortedIDs(here.Rows), sorted("bookmark|2026-11-05T09:00:00Z|"+chatA.UID+"|0|9",
		"note|20260905T090000-aaaaaaaa|20260905T090100-s1")) {
		t.Errorf("This chat = %v, want the origin's note section and its bookmark", sortedIDs(here.Rows))
	}
	if !reflect.DeepEqual(sortedIDs(there.Rows), sorted("note|20260905T090000-bbbbbbbb|20260905T090100-s2")) {
		t.Errorf("Other chats = %v, want the note section related to chat C only", sortedIDs(there.Rows))
	}
}

func TestEqualTierEvidenceIsTheFirstFieldInPriorityOrder(t *testing.T) {
	// A note title and a section heading both start a word with "retry": both
	// are tier 1, so the reported evidence is the title, the first field.
	ix := Build([]Item{
		{Kind: KindNote, ID: "note|n1|s1", Title: "Retry plan", Heading: "Retry steps", Body: "lane",
			Time: at1, Address: Address{NoteID: "n1", SectionID: "s1"}},
	})
	res := ix.Search(findquery.Query{Terms: "retry"}, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Field != FieldTitle || res.Rows[0].Tier != 1 {
		t.Fatalf("row %+v, want evidence %q at tier 1", res.Rows, FieldTitle)
	}
}

func sectionNamed(secs []Section, name string) Section {
	for _, s := range secs {
		if s.Name == name {
			return s
		}
	}
	return Section{}
}
