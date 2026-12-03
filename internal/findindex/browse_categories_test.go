package findindex

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
)

// U-4 (bare categories): a category key with nothing else typed lists that
// category at once. The orders and groupings are the table in DECISIONS U-4:
//   chats:     last activity (newest message, else creation), flat
//   messages:  This chat (all rows), then Other chats, newest first
//   files:     This chat (all rows), then Other chats, newest first
//   bookmarks: stored t, flat
//   notes:     one row per note, by Edited, flat
// The fixtures are synthetic: people Ada, Ben and Chen; chats "poller timeout"
// and "harbor sync"; fixed fill ids; UTC stamps.

// rowIDs is the identity of each row in order, for the order assertions.
func rowIDs(rows []Row) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

// browseAll follows every page of a bare query, flat or grouped, and returns
// the rows in the order the pages give them, and the section names seen.
func browseAll(t *testing.T, search func(Options) (Result, error), opt Options) ([]Row, []string) {
	t.Helper()
	res, err := search(opt)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(res.Sections) == 0 {
		rows := append([]Row(nil), res.Rows...)
		return append(rows, followCursor(t, search, opt, res.Next, false)...), nil
	}
	var rows []Row
	var names []string
	for _, s := range res.Sections {
		names = append(names, s.Name)
		rows = append(rows, s.Rows...)
		rows = append(rows, followCursor(t, search, opt, s.Next, true)...)
	}
	return rows, names
}

// TestBareChatsOrderByLastActivityThenCreation: the chat whose newest message is
// latest comes first, even when it was created earlier; a chat with no message
// is ordered by its creation stamp. Paging through the list keeps that order.
func TestBareChatsOrderByLastActivityThenCreation(t *testing.T) {
	m := NewMaintainer()
	a := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", minuteAt(1), "Ada: first"), turnEv("assistant", minuteAt(3), "Agent: last"))
	b := writeLog(t, metaEv("harbor-sync", uidB), seamEv(),
		turnEv("user", minuteAt(2), "Ben: only"))
	c := writeLog(t, metaEv("lane-tidy", "cccccccccccccccc"), seamEv())
	in := Input{Chats: []ChatSource{
		{Path: a, Node: "poller-timeout", Title: "poller timeout", Created: at0},
		{Path: b, Node: "harbor-sync", Title: "harbor sync", Created: minuteAt(10)},
		{Path: c, Node: "lane-tidy", Title: "lane tidy", Created: minuteAt(4)},
	}}
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	g := m.Current()
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindChat}}
	search := func(opt Options) (Result, error) { return g.Search(context.Background(), q, opt) }
	want := []string{"chat|cccccccccccccccc", "chat|" + uidA, "chat|" + uidB}
	for _, limit := range []int{1, 2, MaxLimit} {
		rows, names := browseAll(t, search, Options{Limit: limit})
		if names != nil {
			t.Fatalf("limit %d: chats are flat, got sections %v", limit, names)
		}
		if got := rowIDs(rows); !reflect.DeepEqual(got, want) {
			t.Errorf("limit %d: chat order %v, want last activity then creation %v", limit, got, want)
		}
	}
}

// TestBareMessagesGroupThisChatThenOthersAndPageEveryRow: with an origin, bare
// messages list all of the origin's rows first, then the other chats, each
// newest first, and every row of both sections is reached by its cursors.
func TestBareMessagesGroupThisChatThenOthersAndPageEveryRow(t *testing.T) {
	var items []Item
	for i := 0; i < 7; i++ {
		items = append(items, fxMsg(chatA, 0, i+2, "user", fmt.Sprintf("line a %d", i), minuteAt(i+1)))
	}
	for i := 0; i < 5; i++ {
		items = append(items, fxMsg(chatC, 0, i+2, "user", fmt.Sprintf("line c %d", i), minuteAt(i+1)))
	}
	ix := Build(items)
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindMessage}}
	search := func(opt Options) (Result, error) { return ix.SearchCtx(context.Background(), q, opt) }
	rows, names := browseAll(t, search, Options{Origin: chatA, HasOrigin: true, Limit: 2})
	if !reflect.DeepEqual(names, []string{SectionThisChat, SectionOtherChats}) {
		t.Fatalf("sections %v, want This chat then Other chats", names)
	}
	if len(rows) != 12 {
		t.Fatalf("paged %d rows, want all 12 messages", len(rows))
	}
	for i, r := range rows {
		wantChat := chatA
		if i >= 7 {
			wantChat = chatC
		}
		if r.Chat != wantChat {
			t.Fatalf("row %d owned by %+v, want %+v: sections must not interleave", i, r.Chat, wantChat)
		}
	}
	for _, span := range [][2]int{{0, 7}, {7, 12}} {
		for i := span[0] + 1; i < span[1]; i++ {
			if rows[i].Time > rows[i-1].Time {
				t.Errorf("row %d (%s) is newer than row %d within its section", i, rows[i].Time, i-1)
			}
		}
	}
}

// TestBareFilesGroupThisChatThenOthersNewestFirst: bare files: all files of the
// origin first (no three-row limit), then the other chats' files, newest first.
func TestBareFilesGroupThisChatThenOthersNewestFirst(t *testing.T) {
	items := []Item{
		fxFile(chatA, 0, 2, "plan.md", "ctx", minuteAt(1), "a1", "v1"),
		fxFile(chatA, 0, 4, "data.csv", "ctx", minuteAt(5), "a2", "v1"),
		fxFile(chatA, 0, 6, "shot.png", "ctx", minuteAt(3), "a3", "v1"),
		fxFile(chatA, 0, 8, "log.txt", "ctx", minuteAt(4), "a4", "v1"),
		fxFile(chatC, 0, 2, "notes.pdf", "ctx", minuteAt(6), "c1", "v1"),
		fxFile(chatC, 0, 4, "map.md", "ctx", minuteAt(2), "c2", "v1"),
	}
	ix := Build(items)
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindFile}}
	search := func(opt Options) (Result, error) { return ix.SearchCtx(context.Background(), q, opt) }
	rows, names := browseAll(t, search, Options{Origin: chatA, HasOrigin: true, Limit: 1})
	if !reflect.DeepEqual(names, []string{SectionThisChat, SectionOtherChats}) {
		t.Fatalf("sections %v, want This chat then Other chats", names)
	}
	want := []string{"file|aaaaaaaaaaaaaaaa|0|4", "file|aaaaaaaaaaaaaaaa|0|8", "file|aaaaaaaaaaaaaaaa|0|6",
		"file|aaaaaaaaaaaaaaaa|0|2", "file|cccccccccccccccc|0|2", "file|cccccccccccccccc|0|4"}
	if got := rowIDs(rows); !reflect.DeepEqual(got, want) {
		t.Errorf("file order %v, want this chat newest first then the others newest first %v", got, want)
	}
}

// TestBareBookmarksAreFlatByStoredTime: bookmarks: lists every bookmark flat, by
// its stored t, even with an origin (no This chat grouping).
func TestBareBookmarksAreFlatByStoredTime(t *testing.T) {
	items := []Item{
		fxBookmark(minuteAt(2), "Ada: keep this", chatA, uidA, 0, 2),
		fxBookmark(minuteAt(5), "Chen: and this", chatC, uidB, 0, 4),
		fxBookmark(minuteAt(1), "Ben: older", nowhere, "dddddddddddddddd", 0, 6),
	}
	ix := Build(items)
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindBookmark}}
	search := func(opt Options) (Result, error) { return ix.SearchCtx(context.Background(), q, opt) }
	rows, names := browseAll(t, search, Options{Origin: chatA, HasOrigin: true, Limit: 1})
	if names != nil {
		t.Fatalf("bookmarks are flat, got sections %v", names)
	}
	want := []string{
		"bookmark|" + minuteAt(5) + "|" + uidB + "|0|4",
		"bookmark|" + minuteAt(2) + "|" + uidA + "|0|2",
		"bookmark|" + minuteAt(1) + "|dddddddddddddddd|0|6",
	}
	if got := rowIDs(rows); !reflect.DeepEqual(got, want) {
		t.Errorf("bookmark order %v, want stored t newest first %v", got, want)
	}
}

// TestBareNotesAreOneRowPerNoteByEdited: notes: lists each note once (its
// sections do not multiply the rows), flat, by Edited, paged through in full.
func TestBareNotesAreOneRowPerNoteByEdited(t *testing.T) {
	items := []Item{
		fxSection("n-outline", "s1", "Outline", "One", "first body", minuteAt(4)),
		fxSection("n-outline", "s2", "Outline", "Two", "second body", minuteAt(4)),
		fxSection("n-outline", "s3", "Outline", "Three", "third body", minuteAt(4)),
		fxLooseNote("n-empty", "Empty outline", minuteAt(6)),
		fxSection("n-plan", "s1", "Plan", "Goals", "goal body", minuteAt(1)),
		fxSection("n-plan", "s2", "Plan", "Risks", "risk body", minuteAt(1)),
	}
	ix := Build(items)
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindNote}}
	search := func(opt Options) (Result, error) { return ix.SearchCtx(context.Background(), q, opt) }
	rows, names := browseAll(t, search, Options{Limit: 1})
	if names != nil {
		t.Fatalf("notes are flat, got sections %v", names)
	}
	want := []string{"note|n-empty|", "note|n-outline|s1", "note|n-plan|s1"}
	if got := rowIDs(rows); !reflect.DeepEqual(got, want) {
		t.Errorf("note rows %v, want one row per note by Edited %v", got, want)
	}
	if res, _ := search(Options{Limit: 1}); res.Total != 3 {
		t.Errorf("total %d, want 3 notes, not one per section", res.Total)
	}
}

// TestBareNotesStillRowPerSectionWhenTyped: notes:outline keeps the matching
// section, so a typed note search still returns the section rows.
func TestBareNotesStillRowPerSectionWhenTyped(t *testing.T) {
	items := []Item{
		fxSection("n-outline", "s1", "Outline", "One", "outline first", minuteAt(4)),
		fxSection("n-outline", "s2", "Outline", "Two", "outline second", minuteAt(4)),
	}
	ix := Build(items)
	q := findquery.Query{Terms: "outline", Kinds: []findquery.Kind{findquery.KindNote}}
	res := ix.Search(q, Options{})
	if got := rowIDs(res.Rows); len(got) != 2 {
		t.Errorf("typed note rows %v, want one row per matching section", got)
	}
}

// TestBareKindKeyEqualsTypeKind: type:<kind> with nothing else is the same query
// as the shortcut key (U-4), so it lists the same rows in the same way.
func TestBareKindKeyEqualsTypeKind(t *testing.T) {
	env := findquery.Env{Now: fxNow, Loc: time.UTC}
	for short, kind := range map[string]string{"chats": "chat", "messages": "message", "notes": "note",
		"bookmarks": "bookmark", "files": "file"} {
		a := findquery.Parse(short+":", env)
		b := findquery.Parse("type:"+kind, env)
		if a.Canonical() != b.Canonical() || !reflect.DeepEqual(a.Kinds, b.Kinds) || a.Terms != b.Terms {
			t.Errorf("%s: canonical %q, want the type:%s form %q", short, a.Canonical(), kind, b.Canonical())
		}
	}
}

// A chat's activity is its newest message: a later file or note does not move it,
// an older message does not move it back, and a message with no readable stamp
// does not count.
func TestChatActivityIsTheNewestMessageOnly(t *testing.T) {
	st := newLogState(ChatSource{Path: "x", Node: "poller-timeout", Created: at0}, Frontier{})
	st.apply([]Item{fxFile(chatA, 0, 2, "plan.md", "ctx", minuteAt(9), "a1", "v1")}, true)
	if !st.last.IsZero() {
		t.Fatalf("a file moved the activity to %v; only messages count", st.last)
	}
	st.apply([]Item{fxMsg(chatA, 0, 3, "user", "Ada: later", minuteAt(5))}, false)
	st.apply([]Item{fxMsg(chatA, 0, 4, "user", "Ada: older", minuteAt(2))}, false)
	st.apply([]Item{fxMsg(chatA, 0, 5, "user", "Ada: no stamp", "not a time")}, false)
	if got := st.last.Format(time.RFC3339); got != minuteAt(5) {
		t.Errorf("activity %s, want the newest message %s", got, minuteAt(5))
	}
}
