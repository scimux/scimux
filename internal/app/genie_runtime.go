// genie_runtime.go — the warm Genie session runtime (Genie plan §3; DECISIONS
// GN-1, GN-5). A warm session is an ordinary node launched with no first
// prompt; the Genie's node id is recorded in genies.json (GN-3).
package app

import (
	"fmt"

	"github.com/scimux/scimux/internal/sessionworker"
)

// genieWarmStart returns the Genie's warm node, launching it with no first
// prompt when it is not already live. Nothing is sent to the agent here.
func (a *app) genieWarmStart(g genie) (*Node, error) {
	if n := a.genieNode(g); n != nil {
		return n, nil
	}
	n := &Node{Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	if status, _, err := a.createNodeFor(n, nil, true); err != nil {
		return nil, fmt.Errorf("genie warm start (%d): %w", status, err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		if pm := a.proc(n); pm != nil {
			_ = pm.Kill(n.ID)
		}
		return nil, err
	}
	return n, nil
}

// genieNode returns the Genie's bound node while the muxer still knows it.
func (a *app) genieNode(g genie) *Node {
	if g.NodeID == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.byID[g.NodeID]
}

// claudeLaunchEmptyPromptAllowed reports whether a Claude launch may carry no
// first prompt: only a Genie warm launch (GN-1).
func claudeLaunchEmptyPromptAllowed(req sessionworker.LaunchRequest) bool {
	return req.Warm
}

// claudeLaunchDeliversFirstPrompt reports whether the launch pastes its first
// prompt, latches the send gate and starts initial delivery. A warm launch does
// none of these, so the first Genie send is the first paste.
func claudeLaunchDeliversFirstPrompt(req sessionworker.LaunchRequest) bool {
	return !req.Warm
}

// genieWarmCap is how many Genies stay warm at once (DECISIONS GN-5).
const genieWarmCap = 2

// genieWarmSet orders warm Genie ids most recently used first. G2 red stub.
type genieWarmSet struct{ order []string }

func (w *genieWarmSet) touch(id string) []string { return nil }
func (w *genieWarmSet) forget(id string)         {}
func (w *genieWarmSet) warm() []string           { return nil }
