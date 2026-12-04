package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// GN-2: a Claude Genie whose folder awaits Claude's workspace trust says so in
// the list, refuses a question until it is answered, and is answered through
// the existing dialog key path, never by writing Claude's trust file.
func TestGenieTrustPromptSurfacesAndAnswersThroughTheKeyPath(t *testing.T) {
	f := &fakeTmux{
		list: []string{"cl1"}, alive: map[string]bool{"cl1": true},
		capture: workspaceTrustPane,
	}
	a := newTestApp(t, f)
	n := &Node{ID: "cl1", Agent: "claude", SessionID: hookSIDOwn, AXScreenReader: true}
	a.nodes = []*Node{n}
	a.byID[n.ID] = n
	a.claudeHooks[n.ID] = "hook-cl1"
	a.claudeStrictCap["hook-cl1"] = true
	a.prevCap[n.ID] = workspaceTrustPane
	a.lastChg[n.ID] = time.Now().Add(-paneQuietAfter - time.Second)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	// Bind a synthetic Genie session with the same server-owned settings that
	// createNodeFor records for a real warm launch.
	n.Dir, n.Model, n.Effort = g.ScratchDir, g.Model, g.Effort
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, a)
	a.poll()

	if got := genieTrustFlags(t, h); len(got) != 1 || !got[0] {
		t.Fatalf("trust_needed = %v, want the Genie flagged while Claude awaits trust", got)
	}
	answerRec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var answerBody struct {
		TrustNeeded bool `json:"trust_needed"`
	}
	if err := json.Unmarshal(answerRec.Body.Bytes(), &answerBody); err != nil || !answerBody.TrustNeeded {
		t.Fatalf("answers trust_needed = %v, err=%v body=%s; want true", answerBody.TrustNeeded, err, answerRec.Body)
	}
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "trust_needed") {
		t.Fatalf("ask before trust = %d %s, want 409 reason trust_needed", rec.Code, rec.Body)
	}
	if containsSub(f.subcommands(), "send-keys") {
		t.Fatal("a question was sent to Claude while its trust prompt was up")
	}

	rec = routeRequest(h, http.MethodPost, "/api/genies/ada/trust", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("trust = %d %s, want 200", rec.Code, rec.Body)
	}
	if calls := sendKeysCalls(f); len(calls) != 1 || strings.Join(calls[0][2:], " ") != "send-keys -t =cl1: y Enter" {
		t.Fatalf("trust keys = %v, want one y Enter through the dialog key path", calls)
	}
	if got := genieTrustFlags(t, h); len(got) != 1 || got[0] {
		t.Fatalf("trust_needed after answering = %v, want cleared", got)
	}
	rec = routeRequest(h, http.MethodPost, "/api/genies/ada/trust", "", true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "trust_not_needed") {
		t.Fatalf("trust when none is asked = %d %s, want 409 trust_not_needed", rec.Code, rec.Body)
	}
}

// genieTrustFlags reads trust_needed for every Genie in the list, in order.
func genieTrustFlags(t *testing.T, h http.Handler) []bool {
	t.Helper()
	rec := routeRequest(h, http.MethodGet, "/api/genies", "", false)
	var body struct {
		Genies []struct {
			TrustNeeded bool `json:"trust_needed"`
		} `json:"genies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("list %s: %v", rec.Body, err)
	}
	var flags []bool
	for _, g := range body.Genies {
		flags = append(flags, g.TrustNeeded)
	}
	return flags
}
