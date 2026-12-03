package app

import (
	"net/http"
	"os"
	"reflect"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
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

// Deleting a Genie stops its warm session, removes its scratch folder and keeps
// its session log (DECISIONS GN-15).
func TestGenieDeleteStopsTheSessionRemovesScratchKeepsLog(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm: %v", err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "kept"})

	rec := routeRequest(h, http.MethodDelete, "/api/genies/"+g.ID, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s, want 204", rec.Code, rec.Body)
	}
	if killed := proc.killedIDs(); !reflect.DeepEqual(killed, []string{n.ID}) {
		t.Fatalf("killed %v, want the Genie's session %q stopped", killed, n.ID)
	}
	if _, err := os.Stat(g.ScratchDir); !os.IsNotExist(err) {
		t.Fatalf("scratch folder after delete: stat err %v, want removed", err)
	}
	if _, err := os.Stat(a.sessionLogPath(n.ID)); err != nil {
		t.Fatalf("session log after delete: %v; the log must stay", err)
	}
}
