package app

import (
	"net/http"
	"testing"
)

// Stop interrupts the running turn through the existing interrupt path and
// releases the bar. Reset is the chat's /clear page turn: it is refused while
// a turn runs and releases the bar when it lands.
func TestGenieStopInterruptsAndReleasesTheBar(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"long question"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/stop", "", true); rec.Code/100 != 2 {
		t.Fatalf("stop = %d %s, want accepted", rec.Code, rec.Body)
	}
	if _, stops := proc.actions(); stops != 1 {
		t.Fatalf("interrupts = %d, want 1 through the existing interrupt path", stops)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"next"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask after stop = %d %s, want the bar released", rec.Code, rec.Body)
	}
}

func TestGenieResetClearsOnlyWhenNoTurnRuns(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"q"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	proc.setLive("active")
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/reset", "", true); rec.Code != http.StatusConflict {
		t.Fatalf("reset during a turn = %d, want 409", rec.Code)
	}
	if clears, _ := proc.actions(); clears != 0 {
		t.Fatalf("clears during a turn = %d, want 0", clears)
	}
	proc.setLive("quiet")
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/reset", "", true); rec.Code/100 != 2 {
		t.Fatalf("reset = %d %s, want accepted", rec.Code, rec.Body)
	}
	if clears, _ := proc.actions(); clears != 1 {
		t.Fatalf("clears = %d, want 1 (the /clear page turn)", clears)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"fresh"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask after reset = %d %s, want accepted", rec.Code, rec.Body)
	}
}
