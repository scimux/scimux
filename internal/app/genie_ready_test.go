package app

import (
	"net/http"
	"strings"
	"testing"
	"time"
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
