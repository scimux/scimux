package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
)

// g7fRows decodes the find rows of GET url generically, so the fix-up tests
// name the JSON keys the browser reads (G7-1, G7-3, G7-10) without new Go types.
func g7fRows(t *testing.T, a *app, url string) []map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if rec.Code != 200 {
		t.Fatalf("GET %s code = %d, body %s", url, rec.Code, rec.Body.String())
	}
	var out struct {
		Find struct {
			Rows []map[string]any `json:"rows"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out.Find.Rows
}

// The excerpt keeps the space that faces the match: the browser joins the
// pieces as they are, so "how do WIDGETS work" reads with its spaces (G7-1).
func TestG7fExcerptKeepsTheSpacesFacingTheMatch(t *testing.T) {
	a := findFixture(t, true)
	rows := g7fRows(t, a, "/api/search?q=widgets")
	var beta map[string]any
	for _, r := range rows {
		if r["kind"] == "message" && r["id"] != nil && r["field"] == "text" {
			if ex := r["excerpt"].(map[string]any); ex["match"] == "WIDGETS" {
				beta = r
			}
		}
	}
	if beta == nil {
		t.Fatalf("no message row for the WIDGETS turn: %v", rows)
	}
	ex := beta["excerpt"].(map[string]any)
	if ex["before"] != "how do " || ex["after"] != " work" {
		t.Errorf("excerpt before %q after %q, want %q and %q", ex["before"], ex["after"], "how do ", " work")
	}
}

// A chat row carries its title, so the chat reads at a glance, and its last
// activity: the newest message time of that chat (G7-3, G7-10).
func TestG7fChatRowCarriesItsTitleAndLastActivity(t *testing.T) {
	a := findFixture(t, true)
	rows := g7fRows(t, a, "/api/search?q=alpha")
	var chat map[string]any
	for _, r := range rows {
		if r["kind"] == "chat" {
			chat = r
		}
	}
	if chat == nil {
		t.Fatalf("no chat row for the title Alpha: %v", rows)
	}
	if chat["title"] != "Alpha" {
		t.Errorf("chat row title = %v, want Alpha", chat["title"])
	}
	if chat["activity"] != "2026-07-14T02:00:00Z" {
		t.Errorf("chat row activity = %v, want the newest message 2026-07-14T02:00:00Z", chat["activity"])
	}
}

// A bare messages: list shows each turn's text, not an empty row (G7-3).
func TestG7fBareMessagesListShowsTheTurnText(t *testing.T) {
	a := findFixture(t, true)
	rows := g7fRows(t, a, "/api/search?q=messages:")
	if len(rows) == 0 {
		t.Fatal("bare messages: answered no rows")
	}
	for _, r := range rows {
		ex := r["excerpt"].(map[string]any)
		if ex["before"] == "" && ex["match"] == "" {
			t.Errorf("bare messages: row %v shows no text", r["id"])
		}
	}
}

// A chat row with no entry in the activity table (a chat with no dated message)
// carries no activity; a non-chat row never does (G7-10).
func TestG7fActivityOfChatWithoutAMessageIsEmpty(t *testing.T) {
	chat := findindex.Row{Kind: findindex.KindChat, Chat: findindex.ChatRef{Node: "quiet", UID: "eeeeeeeeeeeeeeee"}}
	if got := activityOf(chat, map[string]time.Time{}); got != "" {
		t.Errorf("activity of a chat with no message = %q, want none", got)
	}
	msg := findindex.Row{Kind: findindex.KindMessage, Chat: chat.Chat}
	if got := activityOf(msg, map[string]time.Time{chat.Chat.Key(): time.Now()}); got != "" {
		t.Errorf("activity of a message row = %q, want none", got)
	}
}
