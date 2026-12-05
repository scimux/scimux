package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/tmuxsession"
)

// G6 coverage/characterization: Genie logs stay ordinary session logs. Find
// indexes their turns, Find's existing preview route opens the addressed turn,
// and Activities hides every current or retired Genie node.
func TestGenieHistoryFindsAndOpensAcrossResetConfigChangeAndDeletion(t *testing.T) {
	fake := &fakeTmux{}
	a := newTestApp(t, fake)
	findApp := a
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", Model: "model-a"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("first warm: %v", err)
	}
	appendTestLog(t, a.sessionLogPath(first.ID),
		sessionlog.NewMeta(first.ID, first.Agent, first.Model, first.Effort, first.Dir),
		sessionlog.Event{T: "user", Time: "2026-12-01T10:00:00Z", Text: "prior question silvermarker"},
		sessionlog.Event{T: "assistant", Time: "2026-12-01T10:00:01Z", Text: "prior final answer goldmarker"},
		sessionlog.Event{T: "source", Time: "2026-12-01T10:01:00Z", Source: &sessionlog.SourceEvent{Reason: "clear"}},
		sessionlog.Event{T: "user", Time: "2026-12-01T10:02:00Z", Text: "current question bluemarker"},
		sessionlog.Event{T: "tool", Time: "2026-12-01T10:02:01Z", Tool: &sessionlog.ToolEvent{ID: "step-a", Title: "Read synthetic notes", Kind: "read"}},
		sessionlog.Event{T: "assistant", Time: "2026-12-01T10:02:02Z", Text: "current final answer violetmarker"},
		sessionlog.Event{T: "assistant", Time: "2026-12-01T10:02:03Z", Text: "current alternative indigoanswer"},
	)

	// A changed launch config retires the first warm owner; its ordinary log
	// remains in the source catalogue while the new warm node is created.
	g, err = a.updateGenie(g.ID, genieInput{Name: "Ada", Harness: "codex", Model: "model-b"})
	if err != nil {
		t.Fatalf("update config: %v", err)
	}
	second, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm after config change: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("config change reused node %q", first.ID)
	}
	appendTestLog(t, a.sessionLogPath(second.ID),
		sessionlog.NewMeta(second.ID, second.Agent, second.Model, second.Effort, second.Dir),
		sessionlog.Event{T: "user", Time: "2026-12-02T10:00:00Z", Text: "replacement owner question ambermarker"},
		sessionlog.Event{T: "assistant", Time: "2026-12-02T10:00:01Z", Text: "replacement owner answer tealmarker"},
	)

	ordinary := &Node{ID: "ordinary-find-chat", Title: "Ordinary Find chat", Agent: "codex", CreatedAt: "2026-12-01T00:00:00Z"}
	liveNode(a, ordinary)
	if err := a.appendRecord(storeRecord{Type: "node", Node: ordinary}); err != nil {
		t.Fatalf("persist ordinary node: %v", err)
	}
	appendLog(t, a, "ordinary-find-chat.jsonl", sessionlog.NewMeta(ordinary.ID, "codex", "", "", a.home),
		sessionlog.Event{T: "user", Time: "2026-12-01T10:00:00Z", Text: "ordinary chat peachmarker"})

	assertFindsAndOpens := func(nodeID, marker, expected string) {
		t.Helper()
		out := findGet(t, findApp, "/api/search?q="+url.QueryEscape(marker))
		var hit *findRowResp
		for i := range out.Find.Rows {
			if out.Find.Rows[i].Chat.Node == nodeID {
				hit = &out.Find.Rows[i]
				break
			}
		}
		if hit == nil || hit.Kind != "message" || hit.Chat.Kind != "live" {
			t.Fatalf("Find %q rows = %+v, want a live message from %q", marker, out.Find.Rows, nodeID)
		}
		values := url.Values{"live": {"1"}, "uid": {hit.Chat.UID}, "seg": {strconv.Itoa(hit.Address.Segment)}, "rec": {strconv.Itoa(hit.Address.Record)}}
		code, preview, _ := doPreviewRaw(t, findApp, "/api/preview?"+values.Encode())
		if code != http.StatusOK || preview.Node != nodeID {
			t.Fatalf("Find jump for %q: status=%d node=%q, want %q", marker, code, preview.Node, nodeID)
		}
		found := false
		for _, turn := range preview.Turns {
			if turn.Text == expected {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("Find jump for %q opened turns %+v, missing %q", marker, preview.Turns, expected)
		}
	}

	// Build a fresh index from the same generic ChatSource list used by Find.
	publishFindIndex(t, a)
	assertFindsAndOpens(first.ID, "silvermarker", "prior question silvermarker")
	assertFindsAndOpens(first.ID, "goldmarker", "prior final answer goldmarker")
	assertFindsAndOpens(first.ID, "bluemarker", "current question bluemarker")
	assertFindsAndOpens(first.ID, "violetmarker", "current final answer violetmarker")
	assertFindsAndOpens(first.ID, "indigoanswer", "current alternative indigoanswer")
	assertFindsAndOpens(second.ID, "ambermarker", "replacement owner question ambermarker")
	assertFindsAndOpens(second.ID, "tealmarker", "replacement owner answer tealmarker")
	assertFindsAndOpens(ordinary.ID, "peachmarker", "ordinary chat peachmarker")

	assertActivitiesHidden := func(ids ...string) {
		t.Helper()
		rec := httptest.NewRecorder()
		findApp.handleState(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("state status = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Nodes []struct {
				ID string `json:"id"`
			} `json:"nodes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		visible := map[string]bool{}
		for _, node := range body.Nodes {
			visible[node.ID] = true
		}
		if !visible[ordinary.ID] {
			t.Errorf("Activities lost ordinary node %q", ordinary.ID)
		}
		for _, id := range ids {
			if visible[id] {
				t.Errorf("Activities exposed Genie node %q", id)
			}
		}
	}
	assertActivitiesHidden(first.ID, second.ID)

	// Deleting the Genie retires its node ids but leaves both append-only logs
	// addressable. Reopen the app from its ordinary stores and build a fresh
	// index to exercise the actual startup source catalogue.
	if err := a.deleteGenie(g.ID); err != nil {
		t.Fatalf("delete Genie: %v", err)
	}
	restarted, err := newApp(Config{Home: a.home, DataDir: filepath.Dir(a.storePath)}, appDeps{
		Server: tmuxsession.NewServerWithRunner("testsock-restart", fake.run),
	})
	if err != nil {
		t.Fatalf("reopen app: %v", err)
	}
	restarted.usage = nil
	findApp = restarted
	fresh := findindex.NewRunner(restarted.findSources())
	if _, err := fresh.Tick(time.Now()); err != nil {
		t.Fatalf("fresh Find index after restart: %v", err)
	}
	restarted.setFindRunner(fresh)
	assertFindsAndOpens(first.ID, "goldmarker", "prior final answer goldmarker")
	assertFindsAndOpens(second.ID, "tealmarker", "replacement owner answer tealmarker")
	assertActivitiesHidden(first.ID, second.ID)
}
