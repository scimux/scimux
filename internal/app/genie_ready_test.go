package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionworker"
)

// A warm Claude session refuses a prompt until its SessionStart is acknowledged
// (the chat's own send gate). A Genie question waits for that acknowledgement
// instead of failing with a state conflict, and is refused by name when the
// session never starts within the bound.

func newGenieClaudeStarting(t *testing.T) (*app, http.Handler, *fakeTmux) {
	t.Helper()
	f := &fakeTmux{list: []string{"cl1"}, alive: map[string]bool{"cl1": true}}
	a := newTestApp(t, f)
	// seedPermClaude completes a bundle and acknowledges SessionStart; take the
	// acknowledgement back so the session is starting, as it is after launch.
	n, _ := seedPermClaude(t, a, "cl1", hookSIDOwn)
	a.mu.Lock()
	delete(a.claudeAck, n.ID)
	a.mu.Unlock()
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	// This test binds an existing synthetic Claude node as a Genie warm node.
	// Give it the same server-owned configuration a real Genie warm launch has.
	n.Dir, n.Model, n.Effort = g.ScratchDir, g.Model, g.Effort
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	return a, newTestHandler(t, a), f
}

func TestGenieAskWaitsForTheClaudeStartThenSends(t *testing.T) {
	a, h, f := newGenieClaudeStarting(t)
	a.genieReadyWait = 5 * time.Second
	go func() {
		time.Sleep(100 * time.Millisecond)
		a.markClaudeHookAck("cl1")
	}()
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask while Claude starts = %d %s, want the question sent once the session is ready", rec.Code, rec.Body)
	}
	if !containsSub(f.subcommands(), "send-keys") && !containsSub(f.subcommands(), "paste-buffer") {
		t.Fatalf("the question was not delivered to the pane: %v", f.subcommands())
	}
}

func TestGenieAskIsRefusedByNameWhenTheClaudeStartNeverArrives(t *testing.T) {
	a, h, f := newGenieClaudeStarting(t)
	a.genieReadyWait = 50 * time.Millisecond
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_ready") {
		t.Fatalf("ask before the Claude start = %d %s, want 409 reason not_ready", rec.Code, rec.Body)
	}
	if containsSub(f.subcommands(), "paste-buffer") || containsSub(f.subcommands(), "send-keys") {
		t.Fatal("a question reached a Claude session that had not started")
	}
	g, ok := a.genieNamed("ada")
	if !ok || a.genieIsBusy(g.ID) {
		t.Fatal("a refused question left the Genie locked")
	}
}

func TestGenieAskIsRefusedAtOnceWhenTheClaudeLaunchFailed(t *testing.T) {
	a, h, f := newGenieClaudeStarting(t)
	a.genieReadyWait = time.Minute
	a.claudeLaunchErr["cl1"] = "Claude exited while starting"
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_ready") {
		t.Fatalf("ask after a failed launch = %d %s, want 409 reason not_ready", rec.Code, rec.Body)
	}
	if containsSub(f.subcommands(), "paste-buffer") || containsSub(f.subcommands(), "send-keys") {
		t.Fatal("a question reached a failed Claude launch")
	}
}

func TestGenieEvictionKeepsARealWaitingAskAsExclusiveOwner(t *testing.T) {
	a, h, _ := newGenieClaudeStarting(t)
	a.genieReadyWait = 250 * time.Millisecond
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"pending synthetic question"}`, true)
	}()
	g, ok := a.genieNamed("ada")
	if !ok {
		t.Fatal("seed Genie disappeared")
	}
	deadline := time.Now().Add(time.Second)
	for !a.genieIsBusy(g.ID) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !a.genieIsBusy(g.ID) {
		t.Fatal("the real ask handler did not acquire its turn")
	}
	// Give sendGenieAsk time to enter its actual Claude readiness wait before
	// the third-owner eviction path stops this warm node.
	time.Sleep(30 * time.Millisecond)
	if err := a.genieEvict(g.ID); err != nil {
		t.Fatalf("evict waiting owner: %v", err)
	}
	if !a.genieIsBusy(g.ID) {
		t.Fatal("eviction released a pre-dispatch latch while its ask caller still waits")
	}
	refused := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"new synthetic question"}`, true)
	if refused.Code != http.StatusConflict {
		t.Fatalf("second ask during old caller readiness wait = %d %s, want 409", refused.Code, refused.Body)
	}
	select {
	case rec := <-done:
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_ready") {
			t.Fatalf("original waiting ask = %d %s, want bounded not_ready", rec.Code, rec.Body)
		}
	case <-time.After(time.Second):
		t.Fatal("original ask did not leave its bounded readiness wait")
	}
	if a.genieIsBusy(g.ID) {
		t.Fatal("original caller did not release its own refused turn")
	}
}

// genieWorkerFake attaches a session worker that reports state for nodeID, as a
// managed Claude session's owner does. The muxer then reads supervision and the
// dialog from the worker, never from its own maps.
func genieWorkerFake(t *testing.T, a *app, nodeID string, state sessionworker.State) {
	t.Helper()
	identity := sessionworker.Identity{WorkerID: "synthetic", Agent: "claude", Build: "test"}
	server, err := sessionworker.Listen("", identity, &syntheticSessionHarness{launched: true, state: state})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sessionworker.NewClient(server.Link())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	a.workers = &workerManager{entries: map[string]*workerEntry{nodeID: {client: client, identity: identity}}, dataDir: t.TempDir()}
}

func TestGenieClaudeStateComesFromTheWorkerWhenManaged(t *testing.T) {
	const sid = "wk-session"
	bind := func(t *testing.T, state sessionworker.State) (*app, *Node, genie) {
		a := newTestApp(t, &fakeTmux{})
		n := &Node{ID: "wk1", Agent: "claude", Transport: "tmux", SessionID: sid}
		a.mu.Lock()
		a.byID[n.ID] = n
		a.mu.Unlock()
		g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
			t.Fatal(err)
		}
		genieWorkerFake(t, a, n.ID, state)
		g, _ = a.genieNamed("ada")
		return a, n, g
	}

	t.Run("trust prompt is flagged and not a permission", func(t *testing.T) {
		a, n, g := bind(t, sessionworker.State{Supervision: string(claudeSupStarting),
			Permission: &sessionworker.PendingPermission{RequestID: claudeWorkspaceTrustRequestID(sid), Dialog: true}})
		if !a.genieTrustNeeded(a.genieNode(g)) {
			t.Fatal("the worker's trust dialog must flag trust_needed")
		}
		if perm := a.geniePendingPermission(n); perm != nil {
			t.Fatalf("trust shown as a pending permission: %v", perm)
		}
	})

	t.Run("a started session is ready at once", func(t *testing.T) {
		a, n, _ := bind(t, sessionworker.State{Supervision: string(claudeSupStrict)})
		if !a.genieAwaitReady(n) {
			t.Fatal("a worker-started Claude session must be ready to send to")
		}
	})

	t.Run("a session still starting is not ready within the bound", func(t *testing.T) {
		a, n, _ := bind(t, sessionworker.State{Supervision: string(claudeSupStarting)})
		a.genieReadyWait = 20 * time.Millisecond
		if a.genieAwaitReady(n) {
			t.Fatal("a session still starting must not be ready")
		}
	})

	t.Run("a worker dialog is the pending permission", func(t *testing.T) {
		a, _, g := bind(t, sessionworker.State{Supervision: string(claudeSupStrict),
			Permission: &sessionworker.PendingPermission{RequestID: "epoch-7", Title: "Run ls", ToolKind: "execute", Dialog: true}})
		h := newTestHandler(t, a)
		perm := decodeAnswerPermission(t, routeRequest(h, http.MethodGet, "/api/genies/"+g.Name+"/answers", "", false).Body.Bytes())
		if perm == nil || perm["request_id"] != "epoch-7" || perm["tool_kind"] != "execute" {
			t.Fatalf("pending_permission = %v, want the worker's dialog", perm)
		}
	})
}
