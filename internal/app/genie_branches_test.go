package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
)

// Error and edge arms of the Genie runtime that the behaviour tests above do
// not reach: each test names the arm it closes.

// genieLaunchProc is a counting proc whose launch can fail, or can damage
// genies.json first, so the warm start's own error paths run.
type genieLaunchProc struct {
	*genieCountingProc
	fail   bool
	damage string
}

type genieCorruptOnKillProc struct {
	*genieCountingProc
	path string
}

func (p *genieCorruptOnKillProc) Kill(id string) error {
	if err := os.WriteFile(p.path, []byte("{not json"), 0o600); err != nil {
		return err
	}
	return p.genieCountingProc.Kill(id)
}

func (p *genieLaunchProc) Launch(a, b, c, d, e string) (string, error) {
	if p.damage != "" {
		_ = os.WriteFile(p.damage, []byte("{not json"), 0o600)
	}
	if p.fail {
		return "", errors.New("synthetic launch failure")
	}
	return p.genieCountingProc.Launch(a, b, c, d, e)
}

func TestGenieAnswerStepsAndRowsOnEveryKind(t *testing.T) {
	events := []sessionlog.Event{
		{T: "user", Text: "q"},
		{T: "tool", Tool: nil},
		{T: "tool", Tool: &sessionlog.ToolEvent{ID: "t1", Title: "Glob docs", Kind: "search"}},
		{T: "assistant", Text: ""},
	}
	if steps := genieSteps(events, 0); len(steps) != 1 || steps[0].Title != "Glob docs" {
		t.Fatalf("steps = %v, want only the tool with a title", steps)
	}
	if steps := genieSteps(events, 3); len(steps) != 0 {
		t.Fatalf("steps after the cursor = %v, want none", steps)
	}
	if genieTurnDone([]sessionlog.Event{{T: "user", Text: "q"}, {T: "assistant", Text: ""}}, "quiet") {
		t.Fatal("an empty assistant row is not an answer")
	}
}

func TestGenieAnswersRouteArgumentsAndSteps(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"?after=abc", "?after=-1"} {
		if rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers"+q, "", false); rec.Code != http.StatusBadRequest {
			t.Fatalf("answers%s = %d, want 400", q, rec.Code)
		}
	}
	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?steps=1", "", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"step_list"`) {
		t.Fatalf("answers steps=1 = %d %s, want the step list", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"pending_permission"`) {
		t.Fatalf("a Genie with no node shows a permission: %s", rec.Body)
	}
}

func TestGenieAnswersWithoutNodeOrProcHaveNoPermission(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pending_permission") {
		t.Fatalf("no-node answers = %d %s", rec.Code, rec.Body)
	}
	// A bound node whose transport has no manager: no proc, so no permission.
	g, _ := a.genieNamed("ada")
	n := &Node{ID: "tmux-codex", Agent: "codex", Transport: "tmux"}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.mu.Unlock()
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pending_permission") {
		t.Fatalf("no-proc answers = %d %s", rec.Code, rec.Body)
	}
}

func TestGenieAnswersShowAClaudeDialogButNotTrust(t *testing.T) {
	f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: "1. Yes"}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false); strings.Contains(rec.Body.String(), "pending_permission") {
		t.Fatalf("no dialog yet, answers show %s", rec.Body)
	}
	perm := filepath.Join(bundle, "perm")
	note := claudeAskedNotice{At: time.Now().UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: "Bash", Digest: "d1"}
	if err := writeClaudePermFile(claudeAskedPath(perm, "req1"), note); err != nil {
		t.Fatal(err)
	}
	ep, err := mintClaudeVisibleEpoch(perm, hookSIDOwn)
	if err != nil {
		t.Fatal(err)
	}
	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false)
	perm2 := decodeAnswerPermission(t, rec.Body.Bytes())
	if perm2 == nil || perm2["request_id"] != ep.Epoch {
		t.Fatalf("pending_permission = %v, want the live dialog epoch %s", perm2, ep.Epoch)
	}

	// The workspace-trust prompt is trust_needed, never a pending permission.
	a.mu.Lock()
	a.attn[n.ID] = "dialog"
	delete(a.claudeAck, n.ID)
	a.mu.Unlock()
	f.mu.Lock()
	f.capture = workspaceTrustPane
	f.mu.Unlock()
	if perm3 := decodeAnswerPermission(t, routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false).Body.Bytes()); perm3 != nil {
		t.Fatalf("trust prompt shown as a permission: %v", perm3)
	}
}

func TestGenieAskRejectsMalformedBodyAndDamagedListAsNotFound(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", "{not json", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed ask = %d, want 400", rec.Code)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"q"}`, true); rec.Code != http.StatusNotFound {
		t.Fatalf("ask with a damaged list = %d, want 404 (the Genie is not named)", rec.Code)
	}
}

func TestGenieWarmLaunchFailureIsReportedAndUnlocks(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieLaunchProc{genieCountingProc: &genieCountingProc{stubProc: &stubProc{}}, fail: true}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"q"}`, true)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("ask %d with a failing launch = %d %s, want 500 and no lock left behind", i, rec.Code, rec.Body)
		}
	}
}

func TestGenieWarmBindFailureKillsTheSessionAndReports(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieLaunchProc{genieCountingProc: &genieCountingProc{stubProc: &stubProc{}}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	// The launch succeeds, but it damages the list, so the node id cannot be
	// recorded: the warm start must stop the session it just launched.
	proc.damage = a.geniesPath
	if _, err := a.genieWarmStart(g); err == nil {
		t.Fatal("warm start with a damaged list should fail")
	}
	if killed := proc.killedIDs(); len(killed) != 1 {
		t.Fatalf("killed %v, want the unbound session stopped", killed)
	}
}

func TestGenieEvictionWithoutABoundSessionIsANoOp(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	a.genieEvict(g.ID)
	if killed := proc.killedIDs(); len(killed) != 0 {
		t.Fatalf("evicting an unbound Genie killed %v", killed)
	}
	if stopped, err := a.stopGenieSession("genie-missing"); stopped || err != nil {
		t.Fatal("stopping an unknown Genie reported a session")
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stopped, err := a.stopGenieSession(g.ID); stopped || err == nil {
		t.Fatal("stopping with a damaged list reported a session")
	}
}

func TestGenieEvictionOfATmuxSessionUnbindsWithoutAProc(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "tmux-claude", Agent: "claude"}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.mu.Unlock()
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	bound, _ := a.genieNamed("ada")
	if got := a.genieNode(bound); got != n {
		t.Fatalf("genieNode = %v, want the bound tmux node", got)
	}
	a.genieEvict(g.ID)
	after, _ := a.genieNamed("ada")
	if after.NodeID != "" {
		t.Fatalf("node id after eviction = %q, want unbound", after.NodeID)
	}
	a.mu.Lock()
	kept := a.byID[n.ID] == n
	a.mu.Unlock()
	if !kept {
		t.Fatal("eviction dropped the node from the muxer; only the binding is cleared")
	}
	if got := a.genieNode(genie{NodeID: "gone"}); got != nil {
		t.Fatalf("genieNode for a node the muxer lost = %v, want nil", got)
	}
}

func TestGenieBranchCoverageForRefusedSendAndCaptureDefaults(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"q"}`, true); rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("setup ask = %d %s", rec.Code, rec.Body)
	}
	g, _ := a.genieNamed("ada")
	n := a.genieNode(g)
	if n == nil {
		t.Fatal("setup: the Genie has no warm node")
	}
	a.genieEndTurn(g.ID)
	proc.setLive("active")
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"second"}`, true); rec.Code != http.StatusConflict {
		t.Fatalf("ask refused by active transport = %d %s, want 409", rec.Code, rec.Body)
	}
	if a.genieIsBusy(g.ID) {
		t.Fatal("a refused send left the turn lock held")
	}

	capture := newGenieCapture()
	if got := capture.status(); got != http.StatusOK {
		t.Fatalf("default capture status = %d, want 200", got)
	}
	capture.WriteHeader(http.StatusAccepted)
	capture.WriteHeader(http.StatusTeapot)
	if got := capture.status(); got != http.StatusAccepted {
		t.Fatalf("capture status after duplicate WriteHeader = %d, want first status 202", got)
	}
}

func TestGenieBranchCoverageForAbsentRuntimeNodeAndStoreOutcomes(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	delete(a.byID, n.ID)
	a.mu.Unlock()
	if stopped, err := a.stopGenieSession(g.ID); stopped || err == nil {
		t.Fatal("an unavailable saved owner must remain bound until ownership is known")
	}

	// setGenieNodeID's unknown-id arm is distinct from a damaged-file refusal.
	if err := a.setGenieNodeID("genie-absent", "node-x"); !errors.Is(err, errGenieNotFound) {
		t.Fatalf("set node on an absent Genie = %v, want not found", err)
	}
	if err := a.writeGenies([]genie{{ID: g.ID, Name: "Ada"}}); err != nil {
		t.Fatal(err)
	}
	withTempSeam(t, func(dir, pattern string) (*os.File, error) {
		return nil, errors.New("synthetic disk full")
	})
	if err := a.deleteGenie(g.ID); err == nil {
		t.Fatal("delete succeeded through a failed owner-only write")
	}
	if list, err := a.listGenies(); err != nil || len(list) != 1 || list[0].ID != g.ID {
		t.Fatalf("failed delete changed the saved list: %+v, %v", list, err)
	}
}

func TestPrivateGenieRetiredNodeOwnershipIsRecordedOnce(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	private := false
	g, err := a.createGenie(genieInput{Name: "Quiet", Harness: "codex", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, "synthetic-private-node"); err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, "synthetic-private-node"); err != nil {
		t.Fatal(err)
	}
	f, err := a.readGenieFile()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, id := range f.PrivateNodes {
		if id == "synthetic-private-node" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("private ownership history contains the node %d times: %v", count, f.PrivateNodes)
	}
}

func TestGenieAskFreshConfigurationRejectsDamagedAndMissingRecords(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("setup: the Genie should be unlocked")
	}
	rec := httptest.NewRecorder()
	a.genieAskFreshConfiguration(rec, g, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("fresh configuration from damaged file = status:%d, want 500", rec.Code)
	}
	a.genieEndTurn(g.ID)
	if err := os.Remove(a.geniesPath); err != nil {
		t.Fatal(err)
	}
	if err := a.writeGenies(nil); err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("setup: the Genie should be unlocked after refusal")
	}
	rec = httptest.NewRecorder()
	a.genieAskFreshConfiguration(rec, g, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("fresh configuration after deletion = status:%d, want 404", rec.Code)
	}
	if a.genieIsBusy(g.ID) {
		t.Fatal("not-found refusal left the turn locked")
	}
}

type genieKillErrorProc struct {
	*genieCountingProc
	err    error
	damage string
}

func (p *genieKillErrorProc) Kill(id string) error {
	if p.damage != "" {
		_ = os.WriteFile(p.damage, []byte("{not json"), 0o600)
	}
	if p.err != nil {
		return p.err
	}
	return p.genieCountingProc.Kill(id)
}

func TestGenieWarmReplacementRefusesBusyOrUnknownOwnership(t *testing.T) {
	for _, mode := range []string{"busy", "owner unavailable", "kill failed", "binding failed"} {
		t.Run(mode, func(t *testing.T) {
			f := &fakeTmux{}
			a := newTestApp(t, f)
			baseProc := &genieCountingProc{stubProc: &stubProc{}}
			a.testProc = baseProc
			g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			n, err := a.genieWarmStart(g)
			if err != nil {
				t.Fatal(err)
			}
			updated, err := a.updateGenie(g.ID, genieInput{Name: "Ada", Harness: "claude", Model: "claude-sonnet"})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "busy" {
				if !a.genieBeginTurn(g.ID) {
					t.Fatal("setup: turn did not acquire lock")
				}
				defer a.genieEndTurn(g.ID)
			} else if mode == "owner unavailable" {
				a.testProc = nil
				n.Agent = "claude"
				n.Transport = "tmux"
				f.mu.Lock()
				if f.alive == nil {
					f.alive = map[string]bool{}
				}
				f.list = append(f.list, n.ID)
				f.alive[n.ID] = true
				f.mu.Unlock()
				a.mu.Lock()
				a.live[n.ID] = "active"
				a.mu.Unlock()
			} else if mode == "kill failed" {
				a.testProc = &genieKillErrorProc{genieCountingProc: baseProc, err: errors.New("synthetic kill failure")}
			} else {
				a.testProc = &genieKillErrorProc{genieCountingProc: baseProc, damage: a.geniesPath}
			}
			_, warmErr := a.genieWarmStart(updated)
			if warmErr == nil {
				t.Fatalf("%s replacement unexpectedly succeeded", mode)
			}
			if mode == "busy" && !errors.Is(warmErr, errGenieBusy) {
				t.Fatalf("busy replacement error = %v, want errGenieBusy", warmErr)
			}
			if mode == "busy" || mode == "owner unavailable" || mode == "kill failed" {
				current, readErr := a.listGenies()
				if readErr != nil || len(current) != 1 || current[0].Harness != "claude" {
					t.Fatalf("saved configuration changed on %s refusal: %+v, %v", mode, current, readErr)
				}
			}
		})
	}
}

func TestGenieEvictionAndDeleteRetainOwnedStateWhenKillFails(t *testing.T) {
	for _, operation := range []string{"evict", "delete"} {
		t.Run(operation, func(t *testing.T) {
			a := newTestApp(t, &fakeTmux{})
			baseProc := &genieCountingProc{stubProc: &stubProc{}}
			a.testProc = baseProc
			g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			n, err := a.genieWarmStart(g)
			if err != nil {
				t.Fatal(err)
			}
			baseProc.setLive("active")
			baseProc.stubProc.mu.Lock()
			baseProc.stubProc.hasSession = true
			baseProc.stubProc.mu.Unlock()
			if err := os.MkdirAll(g.ScratchDir, 0o700); err != nil {
				t.Fatal(err)
			}
			a.testProc = &genieKillErrorProc{genieCountingProc: baseProc, err: errors.New("synthetic kill failure")}
			if operation == "evict" {
				a.genieEvict(g.ID)
			} else {
				rec := routeRequest(newTestHandler(t, a), http.MethodDelete, "/api/genies/"+g.ID, "", true)
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("DELETE with uncertain owner = %d, want 500", rec.Code)
				}
			}
			saved, err := a.listGenies()
			if err != nil || len(saved) != 1 || saved[0].NodeID != n.ID {
				t.Fatalf("Genie binding lost after %s failure: %+v, %v", operation, saved, err)
			}
			if _, ok := a.byID[n.ID]; !ok {
				t.Fatalf("owned node %s removed after %s failure", n.ID, operation)
			}
			if _, err := os.Stat(g.ScratchDir); err != nil {
				t.Fatalf("scratch removed after %s failure: %v", operation, err)
			}
			warm := a.genieWarm.warm()
			if len(warm) != 1 || warm[0] != g.ID {
				t.Fatalf("warm owner accounting after %s failure = %v", operation, warm)
			}
		})
	}
}

func TestGenieFailedCapEvictionRetainsTheWarmSlotAndRefusesTheThirdOwner(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	baseProc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = baseProc
	var created []genie
	for _, name := range []string{"Ada", "Ben", "Cleo"} {
		g, err := a.createGenie(genieInput{Name: name, Harness: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, g)
		if name != "Cleo" {
			if _, err := a.genieWarmStart(g); err != nil {
				t.Fatalf("warm %s: %v", name, err)
			}
		}
	}
	ada, _ := a.genieNamed("Ada")
	baseProc.setLive("active")
	a.testProc = &genieKillErrorProc{genieCountingProc: baseProc, err: errors.New("synthetic kill failure")}
	if _, err := a.genieWarmStart(created[2]); err == nil {
		t.Fatal("third warm succeeded while the least-recently-used owner could not be stopped")
	}
	saved, err := a.listGenies()
	if err != nil || len(saved) != 3 || saved[0].NodeID == "" {
		t.Fatalf("Genie records after refused cap transition = %+v, %v", saved, err)
	}
	if adaNow, _ := a.genieNamed("Ada"); adaNow.NodeID != ada.NodeID {
		t.Fatalf("least-recently-used owner binding = %q, want %q", adaNow.NodeID, ada.NodeID)
	}
	if warm := a.genieWarm.warm(); !reflect.DeepEqual(warm, []string{created[1].ID, created[0].ID}) {
		t.Fatalf("warm accounting after refused cap transition = %v", warm)
	}
}

func TestGenieStopRefusesAdoptedOrUnverifiableOwners(t *testing.T) {
	for _, tc := range []struct {
		name    string
		adopted bool
	}{
		{name: "adopted", adopted: true},
		{name: "unknown process owner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t, &fakeTmux{})
			g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			n := &Node{ID: "genie-owner", Agent: "other", Transport: "other", Adopted: tc.adopted}
			a.mu.Lock()
			a.byID[n.ID] = n
			a.mu.Unlock()
			if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
				t.Fatal(err)
			}
			a.genieWarm.touch(g.ID)
			if tc.name == "unknown process owner" {
				a.testProc = nil
				a.workers = nil
			}
			stopped, err := a.stopGenieSession(g.ID)
			if stopped || err == nil {
				t.Fatalf("stopGenieSession = (%v, %v), want an ownership refusal", stopped, err)
			}
			saved, ok := a.genieNamed(g.Name)
			if !ok || saved.NodeID != n.ID {
				t.Fatalf("owner binding after refusal = %+v, found=%v", saved, ok)
			}
			if warm := a.genieWarm.warm(); len(warm) != 1 || warm[0] != g.ID {
				t.Fatalf("warm accounting after refusal = %v", warm)
			}
		})
	}
}

func TestGenieEvictionReportsAStorageFailureAfterStoppingOwner(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	baseProc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = baseProc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	baseProc.setLive("active")
	baseProc.stubProc.mu.Lock()
	baseProc.stubProc.hasSession = true
	baseProc.stubProc.mu.Unlock()
	a.testProc = &genieCorruptOnKillProc{genieCountingProc: baseProc, path: a.geniesPath}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin dispatched synthetic question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	if err := a.genieEvict(g.ID); err == nil {
		t.Fatal("eviction with failed unbind persistence reported success")
	}
	if a.genieIsBusy(g.ID) {
		t.Fatal("confirmed process stop retained a dispatched turn latch after unbind failed")
	}
	if raw, readErr := os.ReadFile(a.geniesPath); readErr != nil || string(raw) != "{not json" {
		t.Fatalf("failed persistence overwrote damaged Genie storage: bytes=%q err=%v", raw, readErr)
	}
}

func TestGenieEvictionStopsTheWarmOwnerWithoutPrompt(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.genieWarmStart(g); err != nil {
		t.Fatal(err)
	}
	proc.setLive("active")
	proc.stubProc.mu.Lock()
	proc.stubProc.hasSession = true
	proc.stubProc.mu.Unlock()
	if err := a.genieEvict(g.ID); err != nil {
		t.Fatalf("evict preparation owner: %v", err)
	}
	if got := a.genieWarm.warm(); len(got) != 0 {
		t.Fatalf("warm owners after eviction = %v, want none", got)
	}
	if _, prompts := proc.counts(); len(prompts) != 0 {
		t.Fatalf("eviction sent prompts during preparation: %v", prompts)
	}
}

func TestGenieDeleteWhileTurnIsBusyRetainsTheRecord(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin synthetic active turn")
	}
	rec := routeRequest(newTestHandler(t, a), http.MethodDelete, "/api/genies/"+g.ID, "", true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE during active turn = %d, want 409", rec.Code)
	}
	if _, ok := a.genieNamed(g.Name); !ok {
		t.Fatal("DELETE during active turn removed the Genie record")
	}
}

func TestGenieBranchCoverageForDamagedIndexAndWriteReads(t *testing.T) {
	a := genieApp(t)
	if err := os.MkdirAll(filepath.Dir(a.geniesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ids := a.genieNodeIDs(); len(ids) != 0 {
		t.Fatalf("node ids from a damaged Genie file = %v, want empty", ids)
	}
	if err := a.writeGenies(nil); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("writeGenies over a damaged file = %v, want damaged", err)
	}
}

func TestGenieBranchCoverageWarmBindFailureWithoutProc(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.genieWarmStart(g); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("Claude warm bind failure = %v, want damaged Genie list", err)
	}
}

func TestGenieStopAndResetWithoutAWarmNode(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/genies/ada/stop", "/api/genies/ada/reset"} {
		if rec := routeRequest(h, http.MethodPost, route, "", true); rec.Code != http.StatusNoContent {
			t.Fatalf("%s with no warm node = %d, want 204", route, rec.Code)
		}
	}
	if _, err := a.createGenie(genieInput{Name: "Ben", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	g, _ := a.genieNamed("ben")
	if err := a.setGenieNodeID(g.ID, "node-gone"); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ben/stop", "", true); rec.Code != http.StatusNoContent {
		t.Fatalf("stop with a node the muxer lost = %d, want 204", rec.Code)
	}
}

func TestGenieStopRefusedByAnEndedNodeKeepsTheBarLocked(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "ended-codex", Agent: "codex", Transport: "codex", EndedAt: "2026-12-03T00:00:00Z"}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.mu.Unlock()
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("setup: the Genie should start unlocked")
	}
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/stop", "", true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stop on a closed node = %d %s, want the chat's refusal", rec.Code, rec.Body)
	}
	if !a.genieIsBusy(g.ID) {
		t.Fatal("a refused stop released the bar")
	}
}

func TestClaudeWarmLaunchPastesNothingAndLatchesNoSend(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	h := testClaudeSessionHarness(a, "gen-warm")
	_, err := h.Launch(context.Background(), sessionworker.LaunchRequest{
		NodeID: "gen-warm", Agent: "claude", Dir: t.TempDir(), Title: "Ada", Warm: true,
	})
	if err != nil {
		t.Fatalf("warm launch: %v", err)
	}
	a.mu.Lock()
	st := a.sendState["gen-warm"]
	a.mu.Unlock()
	if st == sendSubmitting {
		t.Fatal("a warm launch latched the submit gate")
	}
	for _, call := range f.subcommands() {
		if strings.Contains(call, "paste-buffer") || strings.Contains(call, "load-buffer") {
			t.Fatalf("a warm launch pasted: %v", f.subcommands())
		}
	}
}
