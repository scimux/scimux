package app

import (
	"net/http"
	"testing"
)

// The ask route sends one user turn to the Genie's warm session through the
// existing send path (DECISIONS GN-5/GN-14 are not involved; this is the G2
// runtime). While a turn is running the bar is locked, so a second question is
// refused with 409 and reaches no agent.
func TestGenieAskSendsOneTurnAndRefusesWhileBusy(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("create Genie: %v", err)
	}

	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	if rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("ask = %d %s, want a 2xx accepted send", rec.Code, rec.Body)
	}
	if _, prompts := proc.counts(); len(prompts) != 1 || prompts[0] != "how many docs?" {
		t.Fatalf("prompts = %q, want exactly the one Genie question", prompts)
	}

	rec = routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"and another?"}`, true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second ask while busy = %d %s, want 409", rec.Code, rec.Body)
	}
	if _, prompts := proc.counts(); len(prompts) != 1 {
		t.Fatalf("a busy Genie received %q; the refused question must reach no agent", prompts)
	}
}

func TestGenieAskRefusesUnknownGenieAndEmptyText(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ben/ask", `{"text":"hi"}`, true); rec.Code != http.StatusNotFound {
		t.Fatalf("ask of an unknown Genie = %d, want 404", rec.Code)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"   "}`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty ask = %d, want 400", rec.Code)
	}
	if _, prompts := proc.counts(); len(prompts) != 0 {
		t.Fatalf("refused asks reached an agent: %q", prompts)
	}
}

func TestGenieAskRefusesPrivateHistoryWithoutItsWorker(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{live: "quiet", hasSession: true}}
	a.testProc = proc
	private := false
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "private-answer-owner", Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.nodes = append(a.nodes, n)
	a.mu.Unlock()
	h := newTestHandler(t, a)
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"synthetic private question"}`, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ask without private owner = %d %s", rec.Code, rec.Body)
	}
	if _, prompts := proc.counts(); len(prompts) != 0 {
		t.Fatalf("refused private ask reached the agent: %q", prompts)
	}
}
