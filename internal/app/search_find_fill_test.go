package app

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/sessionlog"
)

// An archived chat is a group of its own in the legacy shape and a chat head
// of the find rows, named by its meta uid.
func TestFindArchivedChatIsAGroupAndAChatHead(t *testing.T) {
	a := findFixture(t, false)
	appendLog(t, a, "archive/old.jsonl",
		sessionlog.NewMeta("old", "claude", "", "", a.home),
		sessionlog.Event{T: "assistant", Text: "widget archive turn", Time: "2026-06-01T00:00:00Z"})
	publishFindIndex(t, a)
	out := findGet(t, a, "/api/search?q=archive")
	if len(out.Groups) != 1 || out.Groups[0].Kind != "archived" || out.Groups[0].UID == "" {
		t.Fatalf("legacy groups = %+v, want one archived group with its uid", out.Groups)
	}
	if len(out.Find.Rows) != 1 || out.Find.Rows[0].Chat.Kind != "archived" || out.Find.Rows[0].Chat.Title != "old" {
		t.Errorf("find rows = %+v, want one archived row titled old", out.Find.Rows)
	}
}

// Queries of one or two runes are answered by find, and the legacy groups are
// left empty outside 2 to 128 runes, as the legacy search always did.
func TestFindGroupsOnlyForLegacyLengths(t *testing.T) {
	a := findFixture(t, true)
	one := findGet(t, a, "/api/search?q=w")
	if one.Find.Status != "ok" || len(one.Groups) != 0 {
		t.Errorf("one rune: status %q groups %d, want ok and no legacy groups", one.Find.Status, len(one.Groups))
	}
	long := findGet(t, a, "/api/search?q="+strings.Repeat("widget", 40))
	if long.Find.Status != "ok" || len(long.Groups) != 0 {
		t.Errorf("long query: status %q groups %d, want ok and no legacy groups", long.Find.Status, len(long.Groups))
	}
	withOrigin := findGet(t, a, "/api/search?q=widget&origin=node:ghost")
	if withOrigin.Find.Status != "ok" {
		t.Errorf("an origin this server does not hold: status %q, want ok", withOrigin.Find.Status)
	}
}

// findVisitOf reads the clock within 24 h of the server, the zone, the origin
// and the cursor, and uses the server's clock and UTC for anything it refuses.
func TestFindVisitReadsItsParameters(t *testing.T) {
	server := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	visit := func(query string) findVisit {
		return findVisitOf(httptest.NewRequest("GET", "/api/search?"+query, nil), server)
	}
	if v := visit("now=2026-12-01T12:00:00Z"); !v.env.Now.Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("a clock within 24 h: now %s, want the visit's", v.env.Now)
	}
	if v := visit("now=2026-11-20T12:00:00Z"); !v.env.Now.Equal(server) {
		t.Errorf("a clock 12 days off: now %s, want the server's", v.env.Now)
	}
	if v := visit("now=yesterday"); !v.env.Now.Equal(server) {
		t.Errorf("an unparsable clock: now %s, want the server's", v.env.Now)
	}
	if v := visit("tz=Europe/Berlin"); v.zone != "Europe/Berlin" || v.badZone {
		t.Errorf("a valid zone: %q bad %v", v.zone, v.badZone)
	}
	if v := visit("tz=Mars/Nowhere"); v.zone != "UTC" || !v.badZone {
		t.Errorf("an unknown zone: %q bad %v, want UTC and bad", v.zone, v.badZone)
	}
	if v := visit(""); v.zone != "UTC" || v.badZone || v.env.HasOrigin {
		t.Errorf("no parameters: zone %q bad %v origin %v", v.zone, v.badZone, v.env.HasOrigin)
	}
	if v := visit("origin=node:alpha&cursor=c1"); v.opt.Origin.Node != "alpha" || !v.opt.HasOrigin || v.opt.Cursor != "c1" {
		t.Errorf("a node origin and a cursor: %+v", v.opt)
	}
	if v := visit("origin=7f3a"); v.opt.Origin.UID != "7f3a" || v.opt.Origin.Node != "" {
		t.Errorf("a uid origin: %+v", v.opt.Origin)
	}
}

// Every answer status has its name in the find contract.
func TestFindStatusNamesEachAnswer(t *testing.T) {
	cases := []struct {
		s       findindex.Status
		partial bool
		want    string
	}{
		{findindex.StatusOK, false, "ok"},
		{findindex.StatusEmpty, false, "ok"},
		{findindex.StatusOK, true, "partial"},
		{findindex.StatusEmpty, true, "partial"},
		{findindex.StatusBadCursor, false, "invalid"},
		{findindex.StatusAmbiguousChat, false, "ambiguous_chat"},
		{findindex.StatusNoCurrentChat, false, "no_current_chat"},
		{findindex.StatusUnknownChat, false, "unknown_chat"},
		{findindex.StatusRestart, false, "results_changed"},
	}
	for _, c := range cases {
		if got := findStatus(c.s, c.partial); got != c.want {
			t.Errorf("findStatus(%s, %v) = %q, want %q", c.s, c.partial, got, c.want)
		}
	}
}

// A row with no owning chat has an empty chat, and an archived chat says so.
func TestFindChatNamesOnlyAChatThatExists(t *testing.T) {
	if got := findChatOf(findindex.ChatRef{}, nil); got != (findChatJSON{}) {
		t.Errorf("no chat: %+v, want empty", got)
	}
	heads := map[string]searchSource{"u-old": {kind: "archived", uid: "u-old", title: "Old"}}
	if got := findChatOf(findindex.ChatRef{UID: "u-old", Archived: true}, heads); got.Kind != "archived" || got.Title != "Old" || !got.Archived {
		t.Errorf("archived chat: %+v", got)
	}
}

// originLog finds the log of a live chat by node, or by the uid of its chat
// (a live chat's header uid), and of an archived chat by its uid; anything else
// has no log. It reads the generation's chat table, not the disk.
func TestOriginPathFindsTheLogOfEachKindOfOrigin(t *testing.T) {
	live := filepath.Join(t.TempDir(), "live.jsonl")
	chats := []findindex.ChatInfo{
		{Path: "/p/alpha", Ref: findindex.ChatRef{Node: "alpha"}},
		{Path: live, Ref: findindex.ChatRef{Node: "live1", UID: "uid-live"}},
		{Path: "/p/old", Ref: findindex.ChatRef{UID: "uid-old", Archived: true}},
	}
	cases := []struct {
		ref  findindex.ChatRef
		want string
	}{
		{findindex.ChatRef{Node: "alpha"}, "/p/alpha"},
		{findindex.ChatRef{Node: "ghost"}, ""},
		{findindex.ChatRef{UID: "uid-old", Archived: true}, "/p/old"},
		{findindex.ChatRef{UID: "uid-live"}, live},
		{findindex.ChatRef{UID: "nope"}, ""},
		{findindex.ChatRef{}, ""},
	}
	for _, c := range cases {
		if got := originLog(c.ref, chats); got != c.want {
			t.Errorf("originLog(%+v) = %q, want %q", c.ref, got, c.want)
		}
	}
}

// A cold answer's rows are the scan's message, file and bookmark hits, flat,
// capped at the first page, and never null.
func TestColdRowsMapTheScanPage(t *testing.T) {
	if rows := coldRows(nil); rows == nil || len(rows) != 0 {
		t.Errorf("no groups: rows %v, want an empty array", rows)
	}
	groups := []searchGroupJSON{{Kind: "live", ID: "alpha", Title: "Alpha", Hits: []searchHitJSON{
		{Role: "user", Segment: 0, Record: 1, Match: "m"},
		{Role: "asset", Segment: 0, Record: 2, Match: "f"},
		{Role: "bookmark", BookmarkID: "b1", Segment: 0, Record: 3, Match: "k"},
	}}}
	rows := coldRows(groups)
	if len(rows) != 3 || rows[0].Kind != "message" || rows[1].Kind != "file" || rows[1].Field != "filename" ||
		rows[2].Kind != "bookmark" || !rows[2].Bookmarked {
		t.Errorf("rows = %+v, want message, file (by filename), bookmark", rows)
	}
	var many []searchHitJSON
	for i := 0; i < 25; i++ {
		many = append(many, searchHitJSON{Role: "user", Record: i})
	}
	if got := coldRows([]searchGroupJSON{{Kind: "live", ID: "alpha", Hits: many}}); len(got) != findindex.DefaultLimit {
		t.Errorf("25 hits: %d rows, want the first page of %d", len(got), findindex.DefaultLimit)
	}
}

// legacyGroups regroups rows into the pre-find shape: a bookmark of a live chat
// folds into that chat, an unowned or archived bookmark goes to the bookmarks
// bucket, chat and note rows are dropped, roles follow the kind, and the caps hold.
func TestLegacyGroupsRegroupRowsIntoTheOldShape(t *testing.T) {
	heads := map[string]searchSource{
		"node:alpha":     {kind: "live", id: "alpha", title: "Alpha", laneID: "lane-1", agent: "claude", forkable: true},
		"uid-old":        {kind: "archived", uid: "uid-old", title: "Old", forkable: true},
		"legacy:y.jsonl": {kind: "archived", uid: "legacy:y.jsonl", title: "y", forkable: true},
	}
	var rows []findindex.Row
	for i := 0; i < 22; i++ {
		rows = append(rows, findindex.Row{Kind: findindex.KindMessage, Role: "user", Chat: findindex.ChatRef{Node: "alpha"},
			Time: fmt.Sprintf("2026-07-14T00:%02d:00Z", i), Address: findindex.Address{Record: i}, Excerpt: findindex.Excerpt{Match: "m"}})
	}
	rows = append(rows,
		findindex.Row{Kind: findindex.KindFile, Chat: findindex.ChatRef{UID: "uid-old", Archived: true}, Time: "2026-07-13T00:00:00Z",
			File: &findindex.FileInfo{AssetID: "a1"}},
		findindex.Row{Kind: findindex.KindBookmark, ID: "b1", Time: "2026-07-12T00:00:00Z",
			Address: findindex.Address{SourceUID: "u", Segment: 1, Record: 2}},
		findindex.Row{Kind: findindex.KindBookmark, ID: "b2", Chat: findindex.ChatRef{Node: "alpha"}, Time: "2026-07-11T00:00:00Z"},
		findindex.Row{Kind: findindex.KindBookmark, ID: "b3", Chat: findindex.ChatRef{UID: "legacy:y.jsonl", Archived: true}, Time: "2026-07-10T00:00:00Z"},
		findindex.Row{Kind: findindex.KindChat, Chat: findindex.ChatRef{Node: "alpha"}, Title: "Alpha"},
		findindex.Row{Kind: findindex.KindNote, Title: "a note"},
		findindex.Row{Kind: findindex.KindMessage, Role: "assistant", Chat: findindex.ChatRef{UID: "legacy:y.jsonl", Archived: true}, Time: "2026-07-09T00:00:00Z"},
	)
	groups, capped := legacyGroups(rows, heads)
	if !capped {
		t.Error("the 22 alpha hits must trip the per-group cap")
	}
	byID := map[string]searchGroupJSON{}
	for _, g := range groups {
		byID[g.Kind+"|"+g.ID+"|"+g.UID] = g
	}
	alpha, ok := byID["live|alpha|"]
	if !ok || len(alpha.Hits) != legacyHitsPerGroup || alpha.Title != "Alpha" || alpha.LaneID != "lane-1" || !alpha.Forkable {
		t.Fatalf("alpha group = %+v (present %v), want the header and %d hits", alpha, ok, legacyHitsPerGroup)
	}
	old, ok := byID["archived||uid-old"]
	if !ok || len(old.Hits) != 1 || old.Hits[0].Role != "asset" || old.Title != "Old" {
		t.Errorf("archived group = %+v (present %v), want one asset hit", old, ok)
	}
	bucket, ok := byID["bookmarks||"]
	if !ok || len(bucket.Hits) != 2 || bucket.Hits[0].Role != "bookmark" || bucket.Title != "Bookmarks" {
		t.Errorf("bookmarks bucket = %+v (present %v), want the unowned and the archived bookmark", bucket, ok)
	}
	yg, ok := byID["archived||legacy:y.jsonl"]
	if !ok || len(yg.Hits) != 1 || yg.Forkable {
		t.Errorf("legacy archived group = %+v (present %v), want one message hit that is not forkable", yg, ok)
	}
	for _, g := range groups {
		for _, h := range g.Hits {
			if h.Role == "chat" || h.Role == "note" {
				t.Errorf("a %s row reached the legacy groups", h.Role)
			}
		}
	}
}

// Legacy groups stop at fifty, and say the answer is partial.
func TestLegacyGroupsCapAtFiftyGroups(t *testing.T) {
	var rows []findindex.Row
	for i := 0; i < 51; i++ {
		rows = append(rows, findindex.Row{Kind: findindex.KindMessage, Role: "user",
			Chat: findindex.ChatRef{UID: fmt.Sprintf("u%02d", i), Archived: true}, Time: "2026-07-14T00:00:00Z"})
	}
	groups, capped := legacyGroups(rows, map[string]searchSource{})
	if len(groups) != legacyMaxGroups || !capped {
		t.Errorf("51 groups: %d kept (capped %v), want %d and capped", len(groups), capped, legacyMaxGroups)
	}
}
