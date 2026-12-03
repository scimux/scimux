package app

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// An Activities-archived chat is a live node. Once the index holds it, its row
// names it and flags it archived, from the index, even when its log is gone
// from disk when the query arrives (U-5).
func TestFindWarmAnswerNamesArchivedChatsFromTheIndex(t *testing.T) {
	a := findFixture(t, false)
	liveNode(a, &Node{ID: "old", Title: "Old chat", Agent: "claude", Dir: a.home, CreatedAt: "2026-06-01T00:00:00Z"})
	appendLog(t, a, "old.jsonl",
		sessionlog.NewMeta("old", "claude", "", "", a.home),
		sessionlog.Event{T: "user", Text: "the widget was archived", Time: "2026-06-01T01:00:00Z"},
	)
	writeUIState(t, a, `{"archived":["old"]}`)
	publishFindIndex(t, a)
	if err := os.Remove(filepath.Join(a.sessionsDir, "old.jsonl")); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range findGet(t, a, "/api/search?q=archived").Find.Rows {
		if r.Chat.Archived && r.Chat.Node == "old" && r.Chat.Title == "Old chat" {
			found = true
		}
	}
	if !found {
		t.Errorf("no archived row titled %q in the warm answer", "Old chat")
	}
}

// Each applied from: and until: token carries the resolved instant and its
// precision; the instant is the bound the index evaluates (From inclusive,
// Until exclusive), in UTC. Other tokens carry no resolution.
func TestFindTokensCarryTheResolvedInterval(t *testing.T) {
	a := findFixture(t, true)
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape("type:file from:2026-11-01 until:2026-11-12"), nil))
	var out struct {
		Find struct {
			Tokens []struct {
				Key      string `json:"key"`
				Resolved *struct {
					Time      string `json:"time"`
					Precision string `json:"precision"`
				} `json:"resolved"`
			} `json:"tokens"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	want := map[string][2]string{"from": {"2026-11-01T00:00:00Z", "day"}, "until": {"2026-11-13T00:00:00Z", "day"}}
	seen := 0
	for _, tok := range out.Find.Tokens {
		w, bounded := want[tok.Key]
		if !bounded {
			if tok.Resolved != nil {
				t.Errorf("token %q carries a resolution %+v; only from: and until: resolve", tok.Key, *tok.Resolved)
			}
			continue
		}
		seen++
		if tok.Resolved == nil || tok.Resolved.Time != w[0] || tok.Resolved.Precision != w[1] {
			t.Errorf("%s token resolved %+v, want time %s precision %s", tok.Key, tok.Resolved, w[0], w[1])
		}
	}
	if seen != 2 {
		t.Errorf("saw %d bounded tokens in %s, want from and until", seen, rec.Body.String())
	}
}

// An invalid from: token carries no resolution: only an applied bound does, and
// a bound that is not set has no resolved form.
func TestFindInvalidBoundTokensCarryNoResolution(t *testing.T) {
	a := findFixture(t, true)
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape("from:soon until:2026-11-12"), nil))
	var out struct {
		Find struct {
			Tokens []struct {
				Key      string `json:"key"`
				Status   string `json:"status"`
				Resolved *struct {
					Time string `json:"time"`
				} `json:"resolved"`
			} `json:"tokens"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Find.Tokens) != 2 {
		t.Fatalf("tokens: %v (%s)", err, rec.Body.String())
	}
	if from := out.Find.Tokens[0]; from.Status != "invalid" || from.Resolved != nil {
		t.Errorf("invalid from: %+v, want invalid and unresolved", from)
	}
	if until := out.Find.Tokens[1]; until.Status != "ok" || until.Resolved == nil || until.Resolved.Time != "2026-11-13T00:00:00Z" {
		t.Errorf("until: %+v, want the named day's exclusive end", until)
	}
}

// boundOf has a resolved form only for a set bound.
func TestBoundOfIsNilUnlessTheBoundIsSet(t *testing.T) {
	if got := boundOf(findquery.Bound{}); got != nil {
		t.Errorf("unset bound resolved to %+v, want nil", got)
	}
	got := boundOf(findquery.Bound{Set: true, Time: time.Date(2026, 11, 1, 10, 0, 0, 0, time.FixedZone("", 3600)), Precision: findquery.PrecisionMinute})
	if got == nil || got.Time != "2026-11-01T09:00:00Z" || got.Precision != "minute" {
		t.Errorf("set bound resolved to %+v, want the UTC instant and its precision", got)
	}
}
