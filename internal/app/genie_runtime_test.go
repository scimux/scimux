package app

import (
	"sync"
	"testing"
)

// genieCountingProc counts launches and prompts the warm path must not send.
// It embeds the shared stub for every other procManager method.
type genieCountingProc struct {
	*stubProc
	pmu      sync.Mutex
	launchN  int
	promptIn []string
}

func (p *genieCountingProc) Launch(string, string, string, string, string) (string, error) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.launchN++
	return "", nil
}

func (p *genieCountingProc) Send(_ string, text string) error {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	p.promptIn = append(p.promptIn, text)
	return nil
}

func (p *genieCountingProc) counts() (launches int, prompts []string) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	return p.launchN, append([]string(nil), p.promptIn...)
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
