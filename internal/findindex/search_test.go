package findindex

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"
	"unicode"

	"github.com/scimux/scimux/internal/findquery"
)

// Search fixtures are synthetic: people Ada, Ben and Chen; chats "poller
// timeout" and "harbor sync"; fixed ids; UTC stamps; /work/demo paths. Items
// are built directly, so the tests isolate the index from the projection.

var (
	chatA   = ChatRef{Node: "chat-000", UID: "aaaaaaaaaaaaaaaa"}
	chatB   = ChatRef{UID: "bbbbbbbbbbbbbbbb"}
	chatC   = ChatRef{Node: "chat-002", UID: "cccccccccccccccc"}
	nowhere = ChatRef{UID: "dddddddddddddddd"} // a chat no item names
)

var fxNow = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func fxChat(c ChatRef, title, at string) Item {
	return Item{Kind: KindChat, ID: "chat|" + c.Key(), Chat: c, Time: at, Title: title}
}

func fxMsg(c ChatRef, seg, rec int, role, text, at string) Item {
	return Item{Kind: KindMessage, ID: fmt.Sprintf("message|%s|%d|%d", c.Key(), seg, rec), Chat: c,
		Role: role, Body: text, Time: at, Address: Address{Segment: seg, Record: rec}}
}

func fxFile(c ChatRef, seg, rec int, name, ctx, at, assetID, version string) Item {
	return Item{Kind: KindFile, ID: fmt.Sprintf("file|%s|%d|%d", c.Key(), seg, rec), Chat: c,
		Title: name, Context: ctx, Time: at, Address: Address{Segment: seg, Record: rec},
		File: &FileInfo{AssetID: assetID, Version: version, Availability: AvailPresent}}
}

func fxSection(noteID, secID, title, heading, body, at string, rel ...ChatRef) Item {
	return Item{Kind: KindNote, ID: "note|" + noteID + "|" + secID, Title: title, Heading: heading,
		Body: body, Time: at, Relations: rel, Address: Address{NoteID: noteID, SectionID: secID}}
}

func fxLooseNote(noteID, title, at string) Item {
	return Item{Kind: KindNote, ID: "note|" + noteID + "|", Title: title, Time: at,
		Address: Address{NoteID: noteID}}
}

func fxBookmark(t, text string, owner ChatRef, uid string, seg, rec int) Item {
	return Item{Kind: KindBookmark, ID: fmt.Sprintf("bookmark|%s|%s|%d|%d", t, uid, seg, rec), Chat: owner,
		Time: t, Body: text, Address: Address{Segment: seg, Record: rec, SourceUID: uid}}
}

// fxItems is the shared fixture. Chat A is the live "poller timeout", chat B an
// archived chat with the same title in other case, chat C "harbor sync".
func fxItems() []Item {
	return []Item{
		fxChat(chatA, "poller timeout", "2026-09-20T12:00:00Z"),
		fxChat(chatB, "Poller Timeout", "2026-09-01T00:00:00Z"),
		fxChat(chatC, "harbor sync", "2026-08-15T09:00:00Z"),
		fxMsg(chatA, 0, 2, "user", "Ada: retry the poller now", "2026-11-01T08:00:00Z"),
		fxMsg(chatA, 0, 3, "assistant", "Agent: Retry queued for the lane", "2026-11-01T08:05:00Z"),
		fxMsg(chatA, 0, 5, "user", "Ben: <b>retry</b> tags stay raw", "2026-11-06T09:00:00Z"),
		fxMsg(chatA, 0, 7, "user", "Ada: Ärger über Re", "2026-11-07T10:00:00Z"),
		fxMsg(chatB, 0, 2, "user", "Ben: poller stall, retry", "2026-10-01T00:00:00Z"),
		fxMsg(chatB, 0, 3, "user", "Ada: poller timeout again", "2026-10-02T00:00:00Z"),
		fxMsg(chatC, 0, 2, "user", "Chen: harbor checkpoint", "2026-11-02T10:00:00Z"),
		fxMsg(chatC, 0, 3, "user", "Chen: retry without a time", ""),
		fxFile(chatA, 0, 4, "figwhistle-plan.md", "Ada: retry the poller now", "2026-11-01T08:01:00Z", "as000001", "aaaa"),
		fxFile(chatB, 0, 4, "notes.csv", "Ada: poller timeout again", "2026-10-03T00:00:00Z", "as000004", "dddd"),
		fxFile(chatB, 0, 5, "figwhistle-plan.md", "", "2026-10-04T00:00:00Z", "as000005", "eeee"),
		fxFile(chatC, 0, 4, "trace.pdf", "", "2026-11-03T11:00:00Z", "as000002", "bbbb"),
		fxFile(chatC, 0, 5, "diagram.PNG", "", "2026-11-04T11:00:00Z", "as000003", "cccc"),
		fxSection("20260905T090000-aaaaaaaa", "20260905T090100-s1", "Outline 00", "Section 1",
			"retry plan for the lane", "2026-09-05T09:00:00Z", chatA),
		fxSection("20260905T090000-aaaaaaaa", "20260905T090200-s2", "Outline 00", "Section 2",
			"unrelated words", "2026-09-05T09:00:00Z"),
		fxLooseNote("20261015T000000-bbbbbbbb", "Loose ideas", "2026-10-15T00:00:00Z"),
		fxBookmark("2026-11-01T09:00:00Z", "Ada: retry the poller now", chatA, chatA.UID, 0, 2),
		fxBookmark("2026-11-05T09:00:00Z", "Ada: quillfish source removed", ChatRef{}, "0000000000000000", 0, 999999),
	}
}

// fxParse reads input the way the product does, with the origin state given.
func fxParse(input string, origin bool) findquery.Query {
	return findquery.Parse(input, findquery.Env{Now: fxNow, Loc: time.UTC, HasOrigin: origin})
}

// lowerRunes lowers each rune on its own, as the legacy scanner does.
func lowerRunes(s string) []rune {
	out := []rune(s)
	for i, r := range out {
		out[i] = unicode.ToLower(r)
	}
	return out
}

// containsRunes reports whether the lowered needle occurs in the lowered hay.
func containsRunes(hay, needle string) bool {
	h, n := lowerRunes(hay), lowerRunes(needle)
	for i := 0; i+len(n) <= len(h); i++ {
		ok := true
		for j := range n {
			if h[i+j] != n[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// plainOracle is the expected identity set of a plain query over items: every
// item whose searchable field contains the query, case-insensitively, with a
// bookmark dropped when the message it marks is also in the set (one merged
// row, unscoped only). It shares no code with the index.
func plainOracle(items []Item, query string) []string {
	var hits []Item
	for _, it := range items {
		for _, field := range []string{it.Title, it.Heading, it.Body, it.Context} {
			if field != "" && containsRunes(field, query) {
				hits = append(hits, it)
				break
			}
		}
	}
	out := []string{}
	for _, it := range hits {
		if it.Kind == KindBookmark && it.Address.SourceUID != "" {
			if msg, ok := msgAt(hits, it.Address.SourceUID, it.Address.Segment, it.Address.Record); ok && msg.Kind == KindMessage {
				continue
			}
		}
		out = append(out, it.ID)
	}
	sort.Strings(out)
	return out
}

// msgAt finds the message item of a chat at an address among hits.
func msgAt(hits []Item, uid string, seg, rec int) (Item, bool) {
	for _, it := range hits {
		if it.Kind == KindMessage && it.Chat.UID == uid && it.Address.Segment == seg && it.Address.Record == rec {
			return it, true
		}
	}
	return Item{}, false
}

// sortedIDs returns the row identities, sorted.
func sortedIDs(rows []Row) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	sort.Strings(out)
	return out
}

// orderedIDs returns the row identities in the order given.
func orderedIDs(rows []Row) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func sorted(ids ...string) []string {
	sort.Strings(ids)
	return ids
}

func TestSearchPlainQueryMatchesTheOracle(t *testing.T) {
	items := fxItems()
	ix := Build(items)
	for _, text := range []string{"retry", "RETRY", "re", "Re", "ä", "ärg", "ärger ü", "harbor",
		"figwhistle", "zzq", "poller timeout", "quillfish", "poll", "tags", "lane", "outline", "loose"} {
		want := plainOracle(items, text)
		search := func(o Options) (Result, error) {
			return ix.SearchCtx(context.Background(), findquery.Query{Terms: text}, o)
		}
		got := sortedIDs(pageAll(t, search, Options{}))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("query %q: got %d identities %v, want %d %v", text, len(got), got, len(want), want)
		}
	}
}

func TestSearchPlainQueryTotalCountsEveryMatch(t *testing.T) {
	ix := Build(fxItems())
	res := ix.Search(findquery.Query{Terms: "retry"}, Options{})
	if res.Status != StatusOK || res.Total != 7 {
		t.Fatalf("retry: status %q total %d, want ok and 7 (unpaged)", res.Status, res.Total)
	}
}

func TestSearchKindAndFormatFilters(t *testing.T) {
	ix := Build(fxItems())
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{"type file lists every file", "type:file", []string{
			"file|cccccccccccccccc|0|5", "file|cccccccccccccccc|0|4", "file|aaaaaaaaaaaaaaaa|0|4",
			"file|bbbbbbbbbbbbbbbb|0|5", "file|bbbbbbbbbbbbbbbb|0|4"}},
		{"files colon is the same", "files:", []string{
			"file|cccccccccccccccc|0|5", "file|cccccccccccccccc|0|4", "file|aaaaaaaaaaaaaaaa|0|4",
			"file|bbbbbbbbbbbbbbbb|0|5", "file|bbbbbbbbbbbbbbbb|0|4"}},
		{"pdf subset", "type:pdf", []string{"file|cccccccccccccccc|0|4"}},
		{"image subset matches the name case-insensitively", "type:image", []string{"file|cccccccccccccccc|0|5"}},
		{"csv subset", "type:csv", []string{"file|bbbbbbbbbbbbbbbb|0|4"}},
		{"md subset by name", "type:md", []string{"file|aaaaaaaaaaaaaaaa|0|4", "file|bbbbbbbbbbbbbbbb|0|5"}},
		{"markdown alias", "type:markdown", []string{"file|aaaaaaaaaaaaaaaa|0|4", "file|bbbbbbbbbbbbbbbb|0|5"}},
		{"message kind with terms", "type:message retry", []string{
			"message|aaaaaaaaaaaaaaaa|0|2", "message|aaaaaaaaaaaaaaaa|0|3", "message|aaaaaaaaaaaaaaaa|0|5",
			"message|bbbbbbbbbbbbbbbb|0|2", "message|cccccccccccccccc|0|3"}},
		{"kind colon note", "kind:note retry", []string{"note|20260905T090000-aaaaaaaa|20260905T090100-s1"}},
		{"bookmark with no message in the set is not merged", "type:bookmark retry", []string{
			"bookmark|2026-11-01T09:00:00Z|aaaaaaaaaaaaaaaa|0|2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := ix.Search(fxParse(c.input, false), Options{})
			if res.Status != StatusOK {
				t.Fatalf("status %q, want ok", res.Status)
			}
			// Order is checked by the ranking tests; this table compares sets.
			if got, want := sortedIDs(res.Rows), sorted(c.want...); !reflect.DeepEqual(got, want) {
				t.Errorf("rows\n got %v\nwant %v", got, want)
			}
		})
	}
}

func TestSearchEmptyInputHasNothingToBrowse(t *testing.T) {
	res := Build(fxItems()).Search(fxParse("", false), Options{})
	if res.Status != StatusEmpty || res.Total != 0 || len(res.Rows) != 0 {
		t.Errorf("empty input: status %q total %d rows %d, want empty and none", res.Status, res.Total, len(res.Rows))
	}
}

func TestSearchChatScopeHereAndTitle(t *testing.T) {
	ix := Build(fxItems())
	origin := chatA

	here := ix.Search(fxParse("in:here retry", true), Options{Origin: origin, HasOrigin: true})
	wantHere := sorted(
		"message|aaaaaaaaaaaaaaaa|0|2", "message|aaaaaaaaaaaaaaaa|0|3", "message|aaaaaaaaaaaaaaaa|0|5",
		"file|aaaaaaaaaaaaaaaa|0|4",
		"bookmark|2026-11-01T09:00:00Z|aaaaaaaaaaaaaaaa|0|2",
		"note|20260905T090000-aaaaaaaa|20260905T090100-s1")
	if here.Status != StatusOK || !reflect.DeepEqual(sortedIDs(here.Rows), wantHere) {
		t.Errorf("in:here: status %q rows %v, want ok %v", here.Status, sortedIDs(here.Rows), wantHere)
	}

	noOrigin := ix.Search(findquery.Query{Terms: "retry", Scope: findquery.Scope{Kind: findquery.ScopeHere}}, Options{})
	if noOrigin.Status != StatusNoCurrentChat {
		t.Errorf("in:here without an origin: status %q, want no_current_chat", noOrigin.Status)
	}

	gone := ix.Search(findquery.Query{Terms: "retry", Scope: findquery.Scope{Kind: findquery.ScopeHere}},
		Options{Origin: nowhere, HasOrigin: true})
	if gone.Status != StatusUnknownChat {
		t.Errorf("in:here with an origin no item names: status %q, want unknown_chat", gone.Status)
	}

	amb := ix.Search(fxParse(`in:"poller timeout" retry`, true), Options{Origin: origin, HasOrigin: true})
	if amb.Status != StatusAmbiguousChat || amb.Total != 0 {
		t.Fatalf("duplicate title: status %q total %d, want ambiguous_chat and no rows", amb.Status, amb.Total)
	}
	var keys []string
	for _, c := range amb.Candidates {
		keys = append(keys, c.Key)
	}
	if !reflect.DeepEqual(keys, []string{"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"}) {
		t.Errorf("candidates %v, want both poller timeout chats by key", keys)
	}

	unique := ix.Search(fxParse("in:“Harbor Sync” retry", true), Options{Origin: origin, HasOrigin: true})
	if unique.Status != StatusOK || !reflect.DeepEqual(sortedIDs(unique.Rows), []string{"message|cccccccccccccccc|0|3"}) {
		t.Errorf("curly-quoted title: status %q rows %v", unique.Status, sortedIDs(unique.Rows))
	}

	unknown := ix.Search(fxParse(`in:"nobody here" retry`, true), Options{Origin: origin, HasOrigin: true})
	if unknown.Status != StatusUnknownChat || unknown.Total != 0 {
		t.Errorf("unknown title: status %q total %d, want unknown_chat", unknown.Status, unknown.Total)
	}
}

func TestSearchFromAndUntilUseEachItemsTimestamp(t *testing.T) {
	ix := Build(fxItems())
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name string
		q    findquery.Query
		want []string
	}{
		{"both bounds, start inclusive", findquery.Query{Terms: "retry",
			From:  findquery.Bound{Set: true, Time: at("2026-11-01T08:00:00Z")},
			Until: findquery.Bound{Set: true, Time: at("2026-11-02T00:00:00Z")}},
			sorted("message|aaaaaaaaaaaaaaaa|0|2", "message|aaaaaaaaaaaaaaaa|0|3", "file|aaaaaaaaaaaaaaaa|0|4")},
		{"end exclusive at a stamp", findquery.Query{Terms: "retry",
			From:  findquery.Bound{Set: true, Time: at("2026-11-01T08:00:00Z")},
			Until: findquery.Bound{Set: true, Time: at("2026-11-01T08:05:00Z")}},
			sorted("message|aaaaaaaaaaaaaaaa|0|2", "file|aaaaaaaaaaaaaaaa|0|4")},
		{"until only", findquery.Query{Terms: "retry",
			Until: findquery.Bound{Set: true, Time: at("2026-10-02T00:00:00Z")}},
			sorted("message|bbbbbbbbbbbbbbbb|0|2", "note|20260905T090000-aaaaaaaa|20260905T090100-s1")},
		{"from only; a missing stamp never satisfies a bound", findquery.Query{Terms: "retry",
			From: findquery.Bound{Set: true, Time: at("2026-11-06T00:00:00Z")}},
			sorted("message|aaaaaaaaaaaaaaaa|0|5")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := ix.Search(c.q, Options{})
			if got := sortedIDs(res.Rows); !reflect.DeepEqual(got, c.want) {
				t.Errorf("rows\n got %v\nwant %v", got, c.want)
			}
		})
	}
}

func TestSearchBareFilesBrowseNewestFirst(t *testing.T) {
	ix := Build(fxItems())
	res := ix.Search(fxParse("files:", false), Options{})
	want := []string{
		"file|cccccccccccccccc|0|5", "file|cccccccccccccccc|0|4", "file|aaaaaaaaaaaaaaaa|0|4",
		"file|bbbbbbbbbbbbbbbb|0|5", "file|bbbbbbbbbbbbbbbb|0|4"}
	if res.Status != StatusOK || !reflect.DeepEqual(orderedIDs(res.Rows), want) {
		t.Errorf("bare files: status %q rows %v, want newest first %v", res.Status, orderedIDs(res.Rows), want)
	}
}

// G10F-2: chat=<candidate key> scopes the answer to that chat's identity, as in:here does
// for the origin, and overrides any title scope in the query.
func TestSearchChatKeyScopesToThatChatOnly(t *testing.T) {
	ix := Build(fxItems())
	byHere := ix.Search(fxParse("in:here retry", true), Options{Origin: chatA, HasOrigin: true})
	byKey := ix.Search(fxParse("retry", false), Options{Chat: chatA.Key()})
	if byKey.Status != StatusOK {
		t.Fatalf("chat key: status %q, want ok", byKey.Status)
	}
	// An unscoped query merges a bookmark into its message (the merge rule); in:here does
	// not merge (its scope skips the rule, as before). The rows of the chat are compared
	// without bookmark rows.
	if !reflect.DeepEqual(sortedIDsNotBookmarks(byKey.Rows), sortedIDsNotBookmarks(byHere.Rows)) {
		t.Errorf("chat key rows %v, want the in:here rows %v", sortedIDsNotBookmarks(byKey.Rows), sortedIDsNotBookmarks(byHere.Rows))
	}
	if len(byKey.Sections) != 0 {
		t.Errorf("a scoped answer is flat: got %d sections", len(byKey.Sections))
	}

	overridden := ix.Search(fxParse(`in:"poller timeout" retry`, false), Options{Chat: chatB.Key()})
	if overridden.Status != StatusOK || !reflect.DeepEqual(sortedIDs(overridden.Rows), []string{"message|bbbbbbbbbbbbbbbb|0|2"}) {
		t.Errorf("chat key over a duplicate title: status %q rows %v, want the second chat's message", overridden.Status, sortedIDs(overridden.Rows))
	}

	gone := ix.Search(fxParse("retry", false), Options{Chat: nowhere.Key()})
	if gone.Status != StatusUnknownChat || gone.Total != 0 {
		t.Errorf("chat key no item names: status %q total %d, want unknown_chat", gone.Status, gone.Total)
	}
}

// G10F-2: each candidate carries its chat's last activity (RFC 3339 UTC) when the
// generation has one, and "" when the chat has no message.
func TestSearchCandidatesCarryLastActivity(t *testing.T) {
	ix := Build(fxItems())
	act := map[string]time.Time{chatA.Key(): time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)}
	res, err := searchSegments(context.Background(), 0, false, []*Index{ix}, act, fxParse(`in:"poller timeout" retry`, false), Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range res.Candidates {
		got[c.Key] = c.LastActivity
	}
	want := map[string]string{chatA.Key(): "2026-11-07T10:00:00Z", chatB.Key(): ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidate last activity %v, want %v", got, want)
	}
}

// G10F-2: a cursor names its chat scope; an unscoped query cannot follow a scoped page.
func TestSearchCursorNamesTheChatScope(t *testing.T) {
	ix := Build(fxItems())
	page := ix.Search(fxParse("retry", false), Options{Chat: chatA.Key(), Limit: 1})
	if page.Next == "" {
		t.Fatal("chat A has more than one retry row: a first page must name a next cursor")
	}
	again := ix.Search(fxParse("retry", false), Options{Cursor: page.Next, Limit: 1})
	if again.Status != StatusBadCursor {
		t.Errorf("unscoped query with a scoped cursor: status %q, want bad_cursor", again.Status)
	}
	same := ix.Search(fxParse("retry", false), Options{Chat: chatA.Key(), Cursor: page.Next, Limit: 1})
	if same.Status != StatusOK {
		t.Errorf("the same scope follows its own cursor: status %q, want ok", same.Status)
	}
}

// sortedIDsNotBookmarks is sortedIDs without the bookmark rows.
func sortedIDsNotBookmarks(rows []Row) []string {
	var keep []Row
	for _, r := range rows {
		if r.Kind != KindBookmark {
			keep = append(keep, r)
		}
	}
	return sortedIDs(keep)
}
