package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
)

func TestGenieWaitForTurnSettlementHandlesNilAndCanceledOwner(t *testing.T) {
	if !(*app)(nil).genieWaitForTurnSettlement(context.Background(), &Node{ID: "node"}) {
		t.Fatal("nil app retained an unowned turn")
	}
	if !newTestApp(t, &fakeTmux{}).genieWaitForTurnSettlement(context.Background(), nil) {
		t.Fatal("nil node retained an unowned turn")
	}
	if !newTestApp(t, &fakeTmux{}).genieWaitForTurnSettlement(context.Background(), &Node{ID: "native", Agent: "claude"}) {
		t.Fatal("native Claude without a worker manager retained an unowned turn")
	}
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	proc.setLive("active")
	a.testProc = proc
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if a.genieWaitForTurnSettlement(ctx, &Node{ID: "node"}) {
		t.Fatal("canceled settlement wait reported the active turn complete")
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if a.genieWaitForTurnSettlement(ctx, &Node{ID: "node"}) {
		t.Fatal("expired settlement wait reported the active turn complete")
	}
}

func TestGenieWaitForTurnSettlementStopsAtItsDeadline(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	proc.setLive("active")
	a.testProc = proc
	started := time.Now()
	if a.genieWaitForTurnSettlement(context.Background(), &Node{ID: "still-active"}) {
		t.Fatal("an unsettled turn passed the settlement deadline")
	}
	if elapsed := time.Since(started); elapsed < genieInterruptSettleTimeout || elapsed > genieInterruptSettleTimeout+time.Second {
		t.Fatalf("settlement returned after %v; want the configured deadline", elapsed)
	}
}

type completedNativeTurnProc struct {
	*genieCountingProc
	settled bool
}

func (p *completedNativeTurnProc) GenieTurnSettled(string) bool { return p.settled }

func TestGenieSettlementUsesTurnCompletionWhenNativePaneRemainsLive(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	base.setLive("active")
	proc := &completedNativeTurnProc{genieCountingProc: base, settled: true}
	a.testProc = proc
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if !a.genieWaitForTurnSettlement(ctx, &Node{ID: "native-pane-still-open", Agent: "claude"}) {
		t.Fatal("turn completion was ignored while the native Claude pane remained live")
	}
}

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

type delayedSettlementGenieProc struct {
	*genieCountingProc
	settled chan struct{}
}

func (p *delayedSettlementGenieProc) Interrupt(nodeID string) error {
	p.setLive("active")
	go func() {
		time.Sleep(120 * time.Millisecond) // synthetic provider ACK precedes turn/completed
		p.setLive("quiet")
		close(p.settled)
	}()
	return nil
}

func (p *delayedSettlementGenieProc) Clear(nodeID string) error {
	if p.Live(nodeID) == "active" {
		return errStubStale
	}
	return p.genieCountingProc.Clear(nodeID)
}

func TestGenieStopWaitsForTurnSettlementBeforeReset(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	base.stubProc.conflictErrors = []error{errStubStale}
	proc := &delayedSettlementGenieProc{genieCountingProc: base, settled: make(chan struct{})}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"synthetic pending turn"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/stop", "", true); rec.Code/100 != 2 {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/reset", "", true); rec.Code/100 != 2 {
		t.Fatalf("reset after interrupt acknowledgement = %d %s, want stop to wait for turn settlement", rec.Code, rec.Body)
	}
	select {
	case <-proc.settled:
	default:
		t.Fatal("stop returned before the synthetic turn settled")
	}
	if clears, _ := proc.actions(); clears != 1 {
		t.Fatalf("clear calls = %d, want one after settlement", clears)
	}
}

func TestGenieStopKeepsBusyLeaseWhenTurnDoesNotSettle(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	proc.setLive("active")
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin synthetic turn")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/genies/ada/stop", nil).WithContext(ctx)
	req.Header.Set("X-Scimux-CSRF", csrfToken)
	rec := httptest.NewRecorder()
	newTestHandler(t, a).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !a.genieIsBusy(g.ID) {
		t.Fatalf("unsettled stop = %d %s busy=%v; want 409 with lease retained", rec.Code, rec.Body, a.genieIsBusy(g.ID))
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

func TestGenieWarmRoutePreparesOneSessionWithoutSending(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rec := routeRequest(h, http.MethodPost, "/api/genies/ada/warm", "", true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("warm attempt %d = %d %s, want 204", i+1, rec.Code, rec.Body)
		}
	}
	launches, prompts := proc.counts()
	if launches != 1 || len(prompts) != 0 {
		t.Fatalf("warm launched %d sessions and sent prompts %q, want one launch and none", launches, prompts)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/missing/warm", "", true); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown Genie warm = %d, want 404", rec.Code)
	}
}

func TestGenieWarmHandlerOutcomes(t *testing.T) {
	request := func(a *app, name string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/genies/"+name+"/warm", nil)
		req.SetPathValue("name", name)
		rec := httptest.NewRecorder()
		a.handleGenieWarm(rec, req)
		return rec
	}

	t.Run("unknown Genie", func(t *testing.T) {
		a := newTestApp(t, &fakeTmux{})
		if got := request(a, "missing").Code; got != http.StatusNotFound {
			t.Fatalf("warm missing Genie = %d, want 404", got)
		}
	})

	t.Run("launch failure", func(t *testing.T) {
		a := newTestApp(t, &fakeTmux{})
		a.testProc = &countingProc{launchErr: errors.New("synthetic launch failure")}
		if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
			t.Fatal(err)
		}
		if got := request(a, "ada").Code; got != http.StatusInternalServerError {
			t.Fatalf("warm launch failure = %d, want 500", got)
		}
	})

	t.Run("warm success", func(t *testing.T) {
		a := newTestApp(t, &fakeTmux{})
		a.testProc = &countingProc{}
		if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
			t.Fatal(err)
		}
		if got := request(a, "ada").Code; got != http.StatusNoContent {
			t.Fatalf("warm launch = %d, want 204", got)
		}
	})
}
