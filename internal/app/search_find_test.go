package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Find answers and their previews and bytes are history, so no browser or
// shared cache may keep them (R-cache, G0-8). Each surface says so itself.
func TestCacheControlNoStoreOnFindSurfaces(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	surfaces := map[string]http.HandlerFunc{
		"search":  a.handleSearch,
		"preview": a.handlePreview,
		"asset":   a.handleAsset,
	}
	for name, h := range surfaces {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest("GET", "/", nil))
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", name, got)
		}
	}
}

// findRowResp is one find row as the tests read it.
type findRowResp struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Field   string `json:"field"`
	Excerpt struct {
		Before string `json:"before"`
		Match  string `json:"match"`
		After  string `json:"after"`
	} `json:"excerpt"`
	Chat struct {
		Kind     string `json:"kind"`
		Node     string `json:"node"`
		UID      string `json:"uid"`
		Title    string `json:"title"`
		Archived bool   `json:"archived"`
	} `json:"chat"`
	Address struct {
		Segment int    `json:"segment"`
		Record  int    `json:"record"`
		NoteID  string `json:"note_id"`
	} `json:"address"`
	Time       string `json:"time"`
	Bookmarked bool   `json:"bookmarked"`
}

// findAnswer is the part of GET /api/search these tests read: the legacy groups
// and the additive find object.
type findAnswer struct {
	Groups []struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		UID   string `json:"uid"`
		Title string `json:"title"`
		Hits  []struct {
			Role  string `json:"role"`
			Match string `json:"match"`
		} `json:"hits"`
	} `json:"groups"`
	Find *struct {
		Status      string           `json:"status"`
		Generation  uint64           `json:"generation"`
		Zone        string           `json:"zone"`
		ZoneInvalid bool             `json:"zone_invalid"`
		Tokens      []map[string]any `json:"tokens"`
		Corrections []struct {
			Code string `json:"code"`
		} `json:"corrections"`
		Candidates []map[string]any `json:"candidates"`
		Sections   []struct {
			Name  string        `json:"name"`
			Total int           `json:"total"`
			More  int           `json:"more"`
			Rows  []findRowResp `json:"rows"`
		} `json:"sections"`
		Rows    []findRowResp `json:"rows"`
		Next    string        `json:"next"`
		Partial bool          `json:"partial"`
	} `json:"find"`
}

// findGet asks handleSearch for url and decodes the answer.
func findGet(t *testing.T, a *app, url string) findAnswer {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", url, nil))
	if rec.Code != 200 {
		t.Fatalf("GET %s code = %d, body %s", url, rec.Code, rec.Body.String())
	}
	var out findAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", url, err, rec.Body.String())
	}
	if out.Find == nil {
		t.Fatalf("GET %s has no find object: %s", url, rec.Body.String())
	}
	return out
}

// findFixture is two live chats with a widget in each, the one the origin
// names first. The index is published once, as the runner's first pass does.
func findFixture(t *testing.T, withIndex bool) *app {
	t.Helper()
	a := newTestApp(t, &fakeTmux{})
	liveNode(a, &Node{ID: "alpha", Title: "Alpha", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	liveNode(a, &Node{ID: "beta", Title: "Beta", Agent: "codex", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "alpha.jsonl",
		sessionlog.NewMeta("alpha", "claude", "", "", a.home),
		sessionlog.Event{T: "user", Text: "how do WIDGETS work", Time: "2026-07-14T01:00:00Z"},
		sessionlog.Event{T: "assistant", Text: "widgets are simple", Time: "2026-07-14T02:00:00Z"},
	)
	appendLog(t, a, "beta.jsonl",
		sessionlog.NewMeta("beta", "codex", "", "", a.home),
		sessionlog.Event{T: "user", Text: "no widget here at all", Time: "2026-07-15T09:00:00Z"},
	)
	if withIndex {
		publishFindIndex(t, a)
	}
	return a
}

// publishFindIndex runs the first pass of a runner over the app's chats and
// makes it the app's runner, as the split runtime does at start-up.
func publishFindIndex(t *testing.T, a *app) *findindex.Runner {
	t.Helper()
	r := findindex.NewRunner(a.findSources())
	if _, err := r.Tick(time.Now()); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	a.setFindRunner(r)
	return r
}

// Before the first generation a find answer says so, and its rows come from the
// same scan that the legacy groups come from; there is no cursor to continue.
func TestFindAnswerIsIndexingUntilTheFirstGeneration(t *testing.T) {
	a := findFixture(t, false)
	out := findGet(t, a, "/api/search?q=widget")
	if out.Find.Status != "indexing" {
		t.Fatalf("status = %q, want indexing", out.Find.Status)
	}
	if len(out.Groups) == 0 {
		t.Fatal("the legacy groups must come from the scan while indexing")
	}
	if len(out.Find.Rows) == 0 || out.Find.Rows[0].Kind != "message" || out.Find.Rows[0].Chat.Node == "" {
		t.Fatalf("rows while indexing = %+v, want message rows with their chat", out.Find.Rows)
	}
	if out.Find.Next != "" {
		t.Fatalf("next = %q while indexing, want none", out.Find.Next)
	}
}

// Once published, a find answer carries the generation, structured rows with
// their evidence, owning chat and address, and the legacy groups regrouped
// from the same rows.
func TestFindAnswerRowsComeFromThePublishedIndex(t *testing.T) {
	a := findFixture(t, true)
	out := findGet(t, a, "/api/search?q=widget")
	if out.Find.Status != "ok" || out.Find.Generation == 0 {
		t.Fatalf("status %q generation %d, want ok with a generation", out.Find.Status, out.Find.Generation)
	}
	if len(out.Find.Rows) != 3 {
		t.Fatalf("rows = %d, want 3 (two in alpha, one in beta)", len(out.Find.Rows))
	}
	row := out.Find.Rows[0]
	if row.Kind != "message" || row.Field != "text" || !strings.EqualFold(row.Excerpt.Match, "widget") {
		t.Errorf("first row = %+v, want a text message whose match is the query", row)
	}
	if !hasFindMatch(out.Find.Rows, "WIDGET") {
		t.Errorf("no row carries the match in the turn's own casing: %+v", out.Find.Rows)
	}
	// Rows are newest first: beta's turn (07-15) is newer than alpha's (07-14).
	if row.Chat.Node != "beta" || row.Chat.Title != "Beta" || row.Chat.Kind != "live" {
		t.Errorf("first row chat = %+v, want live beta", row.Chat)
	}
	if row.ID == "" || row.Time == "" {
		t.Errorf("row lacks a stable id or time: %+v", row)
	}
	if len(out.Groups) != 2 || out.Groups[0].Kind != "live" {
		t.Fatalf("legacy groups = %+v, want two live groups regrouped from the rows", out.Groups)
	}
}

// With a frozen origin, This chat comes first (at most three rows, the rest
// counted as more) and Other chats after it.
func TestFindOriginSplitsThisChatFromOtherChats(t *testing.T) {
	a := findFixture(t, true)
	out := findGet(t, a, "/api/search?q=widget&origin="+alphaOrigin(t, a))
	if len(out.Find.Sections) != 2 || out.Find.Sections[0].Name != "this_chat" || out.Find.Sections[1].Name != "other_chats" {
		t.Fatalf("sections = %+v, want this_chat then other_chats", out.Find.Sections)
	}
	for _, r := range out.Find.Sections[0].Rows {
		if r.Chat.Node != "alpha" {
			t.Errorf("this_chat row from %q, want alpha", r.Chat.Node)
		}
	}
	if got := out.Find.Sections[1].Rows; len(got) != 1 || got[0].Chat.Node != "beta" {
		t.Errorf("other_chats rows = %+v, want the beta row", got)
	}
}

// The origin is read at query time: a turn that was written after the last
// pass is findable at once, with no tick in between.
func TestFindOriginTopUpFindsTheNewestTurnWithoutATick(t *testing.T) {
	a := findFixture(t, true)
	appendLog(t, a, "alpha.jsonl", sessionlog.Event{T: "assistant", Text: "freshly widgeted", Time: "2026-07-14T03:00:00Z"})
	out := findGet(t, a, "/api/search?q=widgeted&origin="+alphaOrigin(t, a))
	if len(out.Find.Sections) == 0 || out.Find.Sections[0].Name != "this_chat" || len(out.Find.Sections[0].Rows) != 1 {
		t.Fatalf("the newest turn is not in This chat: %+v", out.Find.Sections)
	}
}

// A scope that names the origin with no origin is an explicit answer, not zero
// results; a title that two chats share lists them as candidates.
func TestFindScopeAnswersAreExplicit(t *testing.T) {
	a := findFixture(t, true)
	noChat := findGet(t, a, "/api/search?q="+url.QueryEscape("in:here widget"))
	if len(noChat.Find.Corrections) != 1 || noChat.Find.Corrections[0].Code != "no_current_chat" {
		t.Errorf("in:here without an origin: corrections %+v, want no_current_chat", noChat.Find.Corrections)
	}
	liveNode(a, &Node{ID: "gamma", Title: "Alpha", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "gamma.jsonl", sessionlog.NewMeta("gamma", "claude", "", "", a.home))
	publishFindIndex(t, a)
	out := findGet(t, a, "/api/search?q="+url.QueryEscape(`in:"Alpha" widget`))
	if out.Find.Status != "ambiguous_chat" || len(out.Find.Candidates) != 2 {
		t.Errorf("ambiguous title: status %q candidates %d, want ambiguous_chat with 2", out.Find.Status, len(out.Find.Candidates))
	}
}

// A cursor that does not belong to this query is an invalid answer, and a bad
// time zone falls back to UTC and says so.
func TestFindCursorAndZoneAreReported(t *testing.T) {
	a := findFixture(t, true)
	if out := findGet(t, a, "/api/search?q=widget&cursor=not-a-cursor"); out.Find.Status != "invalid" {
		t.Errorf("foreign cursor: status %q, want invalid", out.Find.Status)
	}
	bad := findGet(t, a, "/api/search?q=widget&tz=Mars/Nowhere")
	if bad.Find.Zone != "UTC" || !bad.Find.ZoneInvalid {
		t.Errorf("invalid zone: zone %q invalid %v, want UTC and invalid", bad.Find.Zone, bad.Find.ZoneInvalid)
	}
	if ok := findGet(t, a, "/api/search?q=widget&tz=Europe/Berlin"); ok.Find.Zone != "Europe/Berlin" || ok.Find.ZoneInvalid {
		t.Errorf("valid zone: zone %q invalid %v", ok.Find.Zone, ok.Find.ZoneInvalid)
	}
}

// A client that goes away mid-query publishes no find answer. Indexed, nothing
// is written. Cold, the scan answer is written as before (its partial flag is
// pinned by TestHandleSearchAbortStopsScan) and carries no find rows.
func TestFindCancelledRequestPublishesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := findFixture(t, true)
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q=widget", nil).WithContext(ctx))
	if rec.Body.Len() != 0 {
		t.Errorf("indexed: a cancelled request wrote %q", rec.Body.String())
	}
	cold := findFixture(t, false)
	rec = httptest.NewRecorder()
	cold.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q=widget", nil).WithContext(ctx))
	var out findAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Find == nil || out.Find.Status != "indexing" || !out.Find.Partial {
		t.Errorf("cold: cancelled answer %q, want the indexing answer with partial true (err %v)", rec.Body.String(), err)
	}
}

// alphaOrigin is the origin a client sends for chat alpha: the chat's uid as
// its own rows name it, else its node.
func alphaOrigin(t *testing.T, a *app) string {
	t.Helper()
	for _, r := range findGet(t, a, "/api/search?q=widget").Find.Rows {
		if r.Chat.Node == "alpha" {
			if r.Chat.UID != "" {
				return r.Chat.UID
			}
			return "node:alpha"
		}
	}
	t.Fatal("no row of chat alpha")
	return ""
}

// Legacy groups keep the pre-find kinds and roles only: a chat-title hit and a
// note are not in them, while the message hits are.
func TestFindLegacyGroupsKeepOnlyTheKindsAnOldPageRenders(t *testing.T) {
	a := findFixture(t, true)
	out := findGet(t, a, "/api/search?q=Alpha")
	for _, g := range out.Groups {
		if g.Kind != "live" && g.Kind != "archived" && g.Kind != "bookmarks" {
			t.Errorf("legacy group kind %q is not one an old page renders", g.Kind)
		}
		for _, h := range g.Hits {
			if h.Role != "user" && h.Role != "assistant" && h.Role != "asset" && h.Role != "bookmark" {
				t.Errorf("legacy hit role %q is not one an old page renders", h.Role)
			}
		}
	}
	chatRows := 0
	for _, r := range out.Find.Rows {
		if r.Kind == "chat" {
			chatRows++
		}
	}
	if chatRows == 0 {
		t.Error("the chat-title match is not a find row")
	}
}

// hasFindMatch reports whether one row's excerpt carries match exactly.
func hasFindMatch(rows []findRowResp, match string) bool {
	for _, r := range rows {
		if r.Excerpt.Match == match {
			return true
		}
	}
	return false
}

// G10F-2: a candidate's key, sent as chat=, scopes the answer to that chat; each
// candidate says its last activity; a key no chat has is unknown_chat.
func TestFindChatKeyScopesToTheCandidate(t *testing.T) {
	a := findFixture(t, true)
	liveNode(a, &Node{ID: "gamma", Title: "Alpha", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "gamma.jsonl", sessionlog.NewMeta("gamma", "claude", "", "", a.home))
	publishFindIndex(t, a)
	q := url.QueryEscape(`in:"Alpha" widget`)
	amb := findGet(t, a, "/api/search?q="+q)
	if amb.Find.Status != "ambiguous_chat" || len(amb.Find.Candidates) != 2 {
		t.Fatalf("status %q candidates %d, want ambiguous_chat with 2", amb.Find.Status, len(amb.Find.Candidates))
	}
	var alphaKey, gammaKey string
	for _, c := range amb.Find.Candidates {
		if c["last_activity"] != "" {
			alphaKey = c["key"].(string)
		} else {
			gammaKey = c["key"].(string)
		}
	}
	if alphaKey == "" || gammaKey == "" {
		t.Fatalf("candidates %+v: want one with a last activity (Alpha has turns) and one without (gamma has none)", amb.Find.Candidates)
	}
	scoped := findGet(t, a, "/api/search?q="+q+"&chat="+url.QueryEscape(alphaKey))
	if scoped.Find.Status != "ok" || len(scoped.Find.Rows) == 0 {
		t.Fatalf("chat=alpha: status %q rows %d, want ok with rows", scoped.Find.Status, len(scoped.Find.Rows))
	}
	for _, r := range scoped.Find.Rows {
		if r.Chat.Node != "alpha" {
			t.Errorf("chat=alpha row from %q, want alpha only", r.Chat.Node)
		}
	}
	other := findGet(t, a, "/api/search?q="+q+"&chat="+url.QueryEscape(gammaKey))
	if other.Find.Status != "ok" || len(other.Find.Rows) != 0 {
		t.Errorf("chat=gamma: status %q rows %d, want ok with none (gamma has no turns)", other.Find.Status, len(other.Find.Rows))
	}
	gone := findGet(t, a, "/api/search?q="+q+"&chat=dddddddddddddddd")
	if gone.Find.Status != "unknown_chat" {
		t.Errorf("chat key no chat has: status %q, want unknown_chat", gone.Find.Status)
	}
}
