package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionworker"
)

type restartAwareGenieProc struct{ *genieCountingProc }

func (p *restartAwareGenieProc) Launch(nodeID, agent, dir, model, effort string) (string, error) {
	sid, err := p.genieCountingProc.Launch(nodeID, agent, dir, model, effort)
	if err == nil {
		p.setLive("quiet")
	}
	return sid, err
}

func (p *restartAwareGenieProc) Send(nodeID, text string) error {
	if p.Live(nodeID) == "exited" {
		return errNoSessionWorker
	}
	return p.genieCountingProc.Send(nodeID, text)
}

func (p *restartAwareGenieProc) Conflict(err error) bool {
	return errors.Is(err, errNoSessionWorker)
}

// genieCountingProc counts launches and prompts the warm path must not send.
// It embeds the shared stub for every other procManager method.
type genieCountingProc struct {
	*stubProc
	pmu      sync.Mutex
	launchN  int
	promptIn []string
	killed   []string
	clears   int
	stops    int
}

func (p *genieCountingProc) Clear(string) error {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.clears++
	return nil
}

func (p *genieCountingProc) Interrupt(string) error {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.stops++
	return nil
}

func (p *genieCountingProc) actions() (clears, stops int) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	return p.clears, p.stops
}

func (p *genieCountingProc) setLive(state string) {
	p.stubProc.mu.Lock()
	defer p.stubProc.mu.Unlock()
	p.stubProc.live = state
}

func (p *genieCountingProc) Live(nodeID string) string {
	p.stubProc.mu.Lock()
	defer p.stubProc.mu.Unlock()
	return p.stubProc.live
}

func (p *genieCountingProc) Launch(string, string, string, string, string) (string, error) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.launchN++
	p.stubProc.mu.Lock()
	p.stubProc.hasSession = true
	p.stubProc.mu.Unlock()
	return "", nil
}

func (p *genieCountingProc) Send(_ string, text string) error {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.promptIn = append(p.promptIn, text)
	return nil
}

func (p *genieCountingProc) Kill(id string) error {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.killed = append(p.killed, id)
	p.stubProc.mu.Lock()
	p.stubProc.hasSession = false
	p.stubProc.live = "exited"
	p.stubProc.mu.Unlock()
	return nil
}

func (p *genieCountingProc) killedIDs() []string {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	return append([]string(nil), p.killed...)
}

func (p *genieCountingProc) counts() (launches int, prompts []string) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	return p.launchN, append([]string(nil), p.promptIn...)
}

type genieConcurrentWarmProc struct {
	*genieCountingProc
	started chan string
	release chan struct{}
	sends   chan [2]string
}

type genieDeleteDuringLaunchProc struct {
	*genieCountingProc
	a         *app
	genieID   string
	deleteErr error
}

func (p *genieDeleteDuringLaunchProc) Launch(nodeID, agent, dir, model, effort string) (string, error) {
	sid, err := p.genieCountingProc.Launch(nodeID, agent, dir, model, effort)
	if err != nil {
		return sid, err
	}
	p.deleteErr = p.a.deleteGenie(p.genieID)
	// The Claude warm launch has completed, but its durable Genie owner
	// disappeared before the node could be bound. No process manager owns this
	// tmux node now, so cleanup must safely skip the kill attempt.
	p.a.testProc = nil
	return sid, nil
}

func (p *genieConcurrentWarmProc) Launch(nodeID, agent, dir, model, effort string) (string, error) {
	p.started <- nodeID
	<-p.release
	return "", nil
}

func (p *genieConcurrentWarmProc) Send(nodeID, text string) error {
	p.sends <- [2]string{nodeID, text}
	return nil
}

func TestGenieWarmAndAskShareOneNodeWhenLaunchesOverlap(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieConcurrentWarmProc{
		genieCountingProc: &genieCountingProc{stubProc: &stubProc{}},
		started:           make(chan string, 4), release: make(chan struct{}), sends: make(chan [2]string, 2),
	}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	warmDone := make(chan error, 1)
	go func() { _, err := a.genieWarmStart(g); warmDone <- err }()
	first := <-proc.started

	h := newTestHandler(t, a)
	askDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		askDone <- routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true)
	}()
	select {
	case duplicate := <-proc.started:
		close(proc.release)
		<-warmDone
		<-askDone
		t.Fatalf("concurrent ask launched %q while warm launch %q was still binding", duplicate, first)
	case <-time.After(60 * time.Millisecond):
	}
	close(proc.release)
	if err := <-warmDone; err != nil {
		t.Fatalf("warm start: %v", err)
	}
	if rec := <-askDone; rec.Code != http.StatusOK {
		t.Fatalf("ask after concurrent warm = %d %s, want 200", rec.Code, rec.Body)
	}
	sent := <-proc.sends
	saved, ok := a.genieNamed("ada")
	if !ok || sent[0] != saved.NodeID || sent[1] != "how many docs?" {
		t.Fatalf("sent=%v bound=%+v found=%t; the explicit question must use the single recorded warm owner", sent, saved, ok)
	}
	if duplicate := len(proc.started); duplicate != 0 {
		t.Fatalf("%d extra warm launch(es) started during the ask", duplicate)
	}
}

func TestGenieWarmAfterConcurrentDeletionDoesNotLaunchAnUnownedNode(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	a.genieRuntimeMu.Lock()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := a.genieWarmStart(g)
		done <- err
	}()
	<-started
	if err := a.deleteGenie(g.ID); err != nil {
		a.genieRuntimeMu.Unlock()
		t.Fatal(err)
	}
	a.genieRuntimeMu.Unlock()
	if err := <-done; !errors.Is(err, errGenieNotFound) {
		t.Fatalf("warm after deletion = %v, want not found", err)
	}
	if launches, prompts := proc.counts(); launches != 0 || len(prompts) != 0 {
		t.Fatalf("deleted Genie launched/sent = %d/%q, want neither", launches, prompts)
	}
}

func TestGenieWarmBindFailureWithoutProcessOwnerSkipsKill(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieDeleteDuringLaunchProc{genieCountingProc: &genieCountingProc{stubProc: &stubProc{}}, a: a}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	proc.genieID = g.ID
	if _, err := a.genieWarmStart(g); !errors.Is(err, errGenieNotFound) {
		t.Fatalf("warm after owner deletion = %v, want not found", err)
	}
	if proc.deleteErr != nil {
		t.Fatalf("synthetic owner deletion failed: %v", proc.deleteErr)
	}
	if got := proc.killedIDs(); len(got) != 0 {
		t.Fatalf("ownerless warm node kill calls = %v, want none", got)
	}
}

func TestGenieWarmStartLaunchesAndSendsNoPrompt(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", Model: "small", Effort: "low"})
	if err != nil {
		t.Fatalf("create Genie: %v", err)
	}

	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm start: %v", err)
	}
	launches, prompts := proc.counts()
	if launches != 1 {
		t.Fatalf("launches = %d, want 1", launches)
	}
	if len(prompts) != 0 {
		t.Fatalf("warm start sent prompts %q; a warm Genie must send nothing until a Genie send", prompts)
	}
	if n.Prompt != "" || n.Dir != g.ScratchDir || n.Agent != "codex" {
		t.Fatalf("warm node = %+v; want no prompt, the Genie scratch folder, agent codex", n)
	}
	saved, err := a.listGenies()
	if err != nil || len(saved) != 1 || saved[0].NodeID != n.ID {
		t.Fatalf("genies.json node id = %+v (err %v), want %q recorded", saved, err, n.ID)
	}

	again, err := a.genieWarmStart(saved[0])
	if err != nil || again.ID != n.ID {
		t.Fatalf("second warm start = %v, %v; want the same warm node %q", again, err, n.ID)
	}
	if launches, _ := proc.counts(); launches != 1 {
		t.Fatalf("second warm start launched again (%d launches); a live warm Genie is reused", launches)
	}
}

func TestGenieNodeMatchesConditionOperandsIndependently(t *testing.T) {
	matched := &Node{Agent: "codex", Model: "small", Effort: "low", Dir: "/scratch/ada"}
	g := genie{Harness: "codex", Model: "small", Effort: "low", ScratchDir: "/scratch/ada"}
	copyNode := func() *Node { n := *matched; return &n }
	cases := []struct {
		name string
		node *Node
		want bool
	}{
		{name: "all operands true", node: copyNode(), want: true},
		{name: "node nil operand false", node: nil, want: false},
		{name: "agent operand false only", node: func() *Node { n := copyNode(); n.Agent = "pi"; return n }()},
		{name: "model operand false only", node: func() *Node { n := copyNode(); n.Model = "large"; return n }()},
		{name: "effort operand false only", node: func() *Node { n := copyNode(); n.Effort = "high"; return n }()},
		{name: "directory operand false only", node: func() *Node { n := copyNode(); n.Dir = "/scratch/other"; return n }()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := genieNodeMatches(tc.node, g); got != tc.want {
				t.Fatalf("genieNodeMatches(%+v, %+v) = %t, want %t", tc.node, g, got, tc.want)
			}
		})
	}
}

func TestGenieAskAfterEffortOnlyEditUsesSavedEffort(t *testing.T) {
	h, a := genieHandler(t)
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", Model: "small", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := a.updateGenie(g.ID, genieInput{Name: "Ada", Harness: "codex", Model: "small", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Harness != g.Harness || updated.Model != g.Model || updated.Effort != "high" {
		t.Fatalf("effort-only saved configuration = %+v, want only Effort changed", updated)
	}
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"question after effort edit"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask after effort-only edit = %d %s, want 200", rec.Code, rec.Body)
	}
	saved, err := a.listGenies()
	if err != nil || len(saved) != 1 || saved[0].NodeID == old.ID || !containsString(saved[0].Nodes, old.ID) {
		t.Fatalf("saved effort-only owner/history = %+v, err=%v; want new node and prior node retained", saved, err)
	}
	next := a.genieNode(saved[0])
	if next == nil || next.Agent != g.Harness || next.Model != g.Model || next.Effort != "high" || next.Dir != g.ScratchDir {
		t.Fatalf("next node after effort-only edit = %+v; want saved harness/model/high effort/stable scratch", next)
	}
	if launches, prompts := proc.counts(); launches != 2 || !reflect.DeepEqual(prompts, []string{"question after effort edit"}) {
		t.Fatalf("launches/prompts = %d/%q, want two launches and only the explicit ask", launches, prompts)
	}
}

func TestGenieSessionExitedUsesTheAvailableOwner(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	if !a.genieSessionExited(nil) {
		t.Fatal("nil node must be treated as exited")
	}
	n := &Node{ID: "genie-node", Agent: "claude", Transport: "tmux"}
	a.testProc = &stubProc{live: "exited"}
	if !a.genieSessionExited(n) {
		t.Fatal("a process manager that reports exited must not be reused")
	}
	a.testProc = &stubProc{live: "unavailable"}
	if a.genieSessionExited(n) {
		t.Fatal("uncertain liveness must not cause a duplicate launch")
	}
	a.testProc = nil
	// An in-process Claude tmux node has no procManager. Its tmux session is
	// still the owner, so a warm Genie must not replace it while it is alive.
	tmuxNode := &Node{ID: "cl1", Agent: "claude", Transport: "tmux", SessionID: "genie-sid"}
	aliveApp := newTestApp(t, &fakeTmux{alive: map[string]bool{"cl1": true}})
	if aliveApp.genieSessionExited(tmuxNode) {
		t.Fatal("an in-process Claude tmux session that is alive must be reused")
	}
	deadApp := newTestApp(t, &fakeTmux{alive: map[string]bool{}})
	if !deadApp.genieSessionExited(tmuxNode) {
		t.Fatal("a missing Claude tmux session must be treated as exited")
	}
	if aliveApp.genieSessionExited(&Node{Agent: "claude", Transport: "tmux"}) {
		t.Fatal("a tmux node without a session id has uncertain liveness")
	}
	noServerApp := newTestApp(t, &fakeTmux{})
	noServerApp.server = nil
	if noServerApp.genieSessionExited(&Node{ID: "orphan", Agent: "claude", Transport: "tmux"}) {
		t.Fatal("without a tmux server, liveness remains uncertain")
	}
	a.workers = &workerManager{entries: map[string]*workerEntry{}, dataDir: t.TempDir()}
	if !a.genieSessionExited(n) {
		t.Fatal("the worker manager must report an absent Claude worker as exited")
	}
	a.workers = nil
	a.testProc = nil
	structured := &Node{ID: "missing-structured", Agent: "codex", Transport: "unsupported"}
	if a.genieSessionExited(structured) {
		t.Fatal("without a process owner, a saved structured node has uncertain liveness")
	}
	unknown := &Node{ID: "unsupported", Agent: "other", Transport: "other"}
	if a.genieSessionExited(unknown) {
		t.Fatal("an unsupported node without an owner has uncertain liveness")
	}
}

func TestGenieTurnStartCursorIsUnstartedUntilDispatched(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	if got := a.genieTurnStartCursor("idle-genie"); got != -1 {
		t.Fatalf("idle Genie cursor = %d, want -1 until a question is dispatched", got)
	}
	if !a.genieBeginTurn("pending-genie") {
		t.Fatal("begin pending turn")
	}
	if got := a.genieTurnStartCursor("pending-genie"); got != -1 {
		t.Fatalf("undispatched Genie cursor = %d, want -1", got)
	}
	a.genieSetTurnStart("pending-genie", "synthetic-node", 7)
	if got := a.genieTurnStartCursor("pending-genie"); got != 7 {
		t.Fatalf("dispatched Genie cursor = %d, want 7", got)
	}
}

func TestGenieWarmAndAskRecoverWhenBoundSessionWorkerExited(t *testing.T) {
	t.Run("warm replaces dead bound node without prompting", func(t *testing.T) {
		a := newTestApp(t, &fakeTmux{})
		proc := &restartAwareGenieProc{genieCountingProc: &genieCountingProc{stubProc: &stubProc{}}}
		a.testProc = proc
		g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		old, err := a.genieWarmStart(g)
		if err != nil {
			t.Fatal(err)
		}
		proc.setLive("exited")
		rec := routeRequest(newTestHandler(t, a), "POST", "/api/genies/ada/warm", "", true)
		if rec.Code != 204 {
			t.Fatalf("warm after worker exit = %d %s, want 204", rec.Code, rec.Body)
		}
		updated, ok := a.genieNamed("ada")
		if !ok || updated.NodeID == old.ID {
			t.Fatalf("warm after worker exit kept node %q: %+v", old.ID, updated)
		}
		if launches, prompts := proc.counts(); launches != 2 || len(prompts) != 0 {
			t.Fatalf("recovery launches=%d prompts=%q, want one fresh warm launch and no prompt", launches, prompts)
		}
	})

	t.Run("ask replaces dead bound node then sends only the question", func(t *testing.T) {
		a := newTestApp(t, &fakeTmux{})
		proc := &restartAwareGenieProc{genieCountingProc: &genieCountingProc{stubProc: &stubProc{}}}
		a.testProc = proc
		g, err := a.createGenie(genieInput{Name: "Ben", Harness: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		old, err := a.genieWarmStart(g)
		if err != nil {
			t.Fatal(err)
		}
		proc.setLive("exited")
		h := newTestHandler(t, a)
		rec := routeRequest(h, "POST", "/api/genies/ben/ask", `{"text":"count files"}`, true)
		if rec.Code != 200 {
			t.Fatalf("ask after worker exit = %d %s, want 200", rec.Code, rec.Body)
		}
		updated, ok := a.genieNamed("ben")
		if !ok || updated.NodeID == old.ID {
			t.Fatalf("ask after worker exit kept node %q: %+v", old.ID, updated)
		}
		if launches, prompts := proc.counts(); launches != 2 || !reflect.DeepEqual(prompts, []string{"count files"}) {
			t.Fatalf("recovery launches=%d prompts=%q, want fresh launch then exactly the entered question", launches, prompts)
		}
	})
}

func TestGenieWarmSetKeepsTheTwoMostRecentlyUsed(t *testing.T) {
	var w genieWarmSet
	if ev := w.touch("ada"); len(ev) != 0 {
		t.Fatalf("first warm evicted %v", ev)
	}
	if ev := w.touch("ben"); len(ev) != 0 {
		t.Fatalf("second warm evicted %v; the cap is two", ev)
	}
	if ev := w.touch("cleo"); !reflect.DeepEqual(ev, []string{"ada"}) {
		t.Fatalf("third warm evicted %v, want the least recently used ada", ev)
	}
	if ev := w.touch("ben"); len(ev) != 0 {
		t.Fatalf("touching a warm Genie evicted %v", ev)
	}
	if ev := w.touch("dan"); !reflect.DeepEqual(ev, []string{"cleo"}) {
		t.Fatalf("after ben was used again, dan evicted %v, want cleo", ev)
	}
	if got := w.warm(); !reflect.DeepEqual(got, []string{"dan", "ben"}) {
		t.Fatalf("warm = %v, want most recently used first [dan ben]", got)
	}
	w.forget("dan")
	if got := w.warm(); !reflect.DeepEqual(got, []string{"ben"}) {
		t.Fatalf("after forget(dan) warm = %v, want [ben]", got)
	}
}

func TestGenieWarmStartEvictsTheLeastRecentlyUsedGenie(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	var nodes = map[string]string{}
	for _, name := range []string{"Ada", "Ben", "Cleo"} {
		g, err := a.createGenie(genieInput{Name: name, Harness: "codex"})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		n, err := a.genieWarmStart(g)
		if err != nil {
			t.Fatalf("warm %s: %v", name, err)
		}
		nodes[name] = n.ID
	}
	if killed := proc.killedIDs(); !reflect.DeepEqual(killed, []string{nodes["Ada"]}) {
		t.Fatalf("killed %v, want only Ada's warm node %q (least recently used)", killed, nodes["Ada"])
	}
	saved, err := a.listGenies()
	if err != nil {
		t.Fatal(err)
	}
	bound := map[string]string{}
	for _, g := range saved {
		bound[g.Name] = g.NodeID
	}
	if bound["Ada"] != "" || bound["Ben"] != nodes["Ben"] || bound["Cleo"] != nodes["Cleo"] {
		t.Fatalf("node bindings = %v; Ada must be unbound (starts on demand) and Ben, Cleo bound", bound)
	}
	if launches, prompts := proc.counts(); launches != 3 || len(prompts) != 0 {
		t.Fatalf("launches=%d prompts=%q, want 3 launches and no prompts", launches, prompts)
	}
}

// GN-18: an evicted Genie's old node stays listed under the Genie, so Find can
// group the Genie's history; Activities keeps hiding every one of them, also
// after the Genie is deleted.
func TestGenieEvictedNodesStayListedUnderTheGenie(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	ada, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.genieWarmStart(ada)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ben", "Cleo"} {
		g, err := a.createGenie(genieInput{Name: name, Harness: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.genieWarmStart(g); err != nil {
			t.Fatal(err)
		}
	}
	ada, _ = a.genieNamed("Ada")
	second, err := a.genieWarmStart(ada)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatalf("Ada warm again reused the evicted node %q", first.ID)
	}
	ada, _ = a.genieNamed("Ada")
	if want := []string{first.ID, second.ID}; !reflect.DeepEqual(ada.Nodes, want) {
		t.Fatalf("Ada's nodes = %v, want every node she used, oldest first: %v", ada.Nodes, want)
	}
	ids := a.genieNodeIDs()
	if !ids[first.ID] || !ids[second.ID] {
		t.Fatalf("Activities hides %v; want both of Ada's nodes", ids)
	}
	if err := a.deleteGenie(ada.ID); err != nil {
		t.Fatal(err)
	}
	ids = a.genieNodeIDs()
	if !ids[first.ID] || !ids[second.ID] {
		t.Fatalf("after delete Activities hides %v; want both of Ada's nodes still hidden", ids)
	}
}

func TestGenieWarmStartRefusesUncapableExistingPrivateWorker(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{live: "quiet", hasSession: true}}
	private := false
	g, err := a.createGenie(genieInput{Name: "Private", Harness: "codex", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "existing-private-node", Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.nodes = append(a.nodes, n)
	a.mu.Unlock()
	a.workers = &workerManager{entries: map[string]*workerEntry{n.ID: {capabilities: map[string]bool{}}}}
	if _, err := a.genieWarmStartForTurn(g, false); err == nil || !strings.Contains(err.Error(), "private history unsupported") {
		t.Fatalf("uncapable existing worker was reused: %v", err)
	}
	a.workers = &workerManager{entries: map[string]*workerEntry{n.ID: {capabilities: map[string]bool{sessionworker.CapabilityPrivateHistoryV1: true}}}}
	if got, err := a.genieWarmStartForTurn(g, false); err != nil || got == nil || got.ID != n.ID {
		t.Fatalf("capable existing private worker was not reused: node=%#v err=%v", got, err)
	}
}

func TestGenieWarmStartReusesUnmanagedLiveNodeWithoutCapabilityProbe(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	p := &genieCountingProc{stubProc: &stubProc{live: "quiet", hasSession: true}}
	a.testProc = p
	private := false
	g, err := a.createGenie(genieInput{Name: "Private", Harness: "codex", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "unmanaged-live-private", Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.nodes = append(a.nodes, n)
	a.mu.Unlock()
	a.workers = &workerManager{entries: map[string]*workerEntry{}}
	got, err := a.genieWarmStartForTurn(g, false)
	if err != nil || got != n {
		t.Fatalf("unmanaged but live existing node was not reused: node=%#v err=%v", got, err)
	}
	if launches, _ := p.counts(); launches != 0 {
		t.Fatalf("existing node policy probe launched a replacement: %d launches", launches)
	}
}
