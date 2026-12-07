// genie_runtime.go — the warm Genie session runtime (Genie plan §3; DECISIONS
// GN-1, GN-5). A warm session is an ordinary node launched with no first
// prompt; the Genie's node id is recorded in genies.json (GN-3).
package app

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/scimux/scimux/internal/sessionworker"
)

// handleGenieWarm warms the named Genie without delivering a prompt (GN-23).
func (a *app) handleGenieWarm(w http.ResponseWriter, r *http.Request) {
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	if _, err := a.genieWarmStart(g); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// genieWarmStart returns the Genie's warm node, launching it with no first
// prompt when it is not already live. Nothing is sent to the agent here.
func (a *app) genieWarmStart(g genie) (*Node, error) {
	return a.genieWarmStartForTurn(g, false)
}

// genieWarmStartForTurn allows the one request that owns the turn lock to
// replace an old configuration before sending its explicit question. A
// separate warm request still defers while any question is active.
func (a *app) genieWarmStartForTurn(g genie, ownsTurn bool) (*Node, error) {
	// Keep one owner transition in flight per app. In particular, Enter must
	// not race a /warm request between process launch and recording NodeID.
	a.genieRuntimeMu.Lock()
	defer a.genieRuntimeMu.Unlock()
	// The caller may have read the record before waiting for this lock. Refresh
	// both config and NodeID now so an overlapping warm/ask reuses the owner
	// that the preceding transition just bound.
	latest, err := a.listGenies()
	if err != nil {
		return nil, err
	}
	at := indexGenie(latest, g.ID)
	if at < 0 {
		return nil, errGenieNotFound
	}
	g = latest[at]
	a.genieWarmMu.Lock()
	warmOrder := a.genieWarm.warm()
	a.genieWarmMu.Unlock()
	if !containsString(warmOrder, g.ID) && len(warmOrder) >= genieWarmCap {
		// Stop the LRU owner before changing accounting. If ownership is
		// uncertain, the existing owner stays bound and still counts toward
		// the cap; the new warm start is refused.
		if err := a.genieEvict(warmOrder[len(warmOrder)-1]); err != nil {
			return nil, fmt.Errorf("cannot evict warm Genie: %w", err)
		}
	}
	a.genieWarmMu.Lock()
	a.genieWarm.touch(g.ID)
	a.genieWarmMu.Unlock()
	if n := a.genieNode(g); n != nil {
		if !a.genieSessionExited(n) {
			if !g.savesHistory() && a.workers != nil && a.workers.manages(n.ID) && !a.workers.supports(n.ID, sessionworker.CapabilityPrivateHistoryV1) {
				return nil, errors.New("private history unsupported by the live session worker")
			}
			if genieNodeMatches(n, g) {
				return n, nil
			}
			if !ownsTurn && a.genieIsBusy(g.ID) {
				return nil, errGenieBusy
			}
			pm := a.proc(n)
			if pm == nil {
				return nil, errors.New("cannot safely replace the warm Genie session: its owner is unavailable")
			}
			if err := pm.Kill(n.ID); err != nil {
				return nil, fmt.Errorf("cannot replace the warm Genie session: %w", err)
			}
			if err := a.setGenieNodeID(g.ID, ""); err != nil {
				return nil, err
			}
		}
	}
	n := &Node{Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	saveHistory := g.savesHistory()
	if status, _, err := a.createNodeFor(n, nil, true, &saveHistory); err != nil {
		a.forgetGenieWarm(g.ID)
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

func genieNodeMatches(n *Node, g genie) bool {
	return n != nil && n.Agent == g.Harness && n.Model == g.Model && n.Effort == g.Effort && n.Dir == g.ScratchDir
}

// genieSessionExited checks the existing process manager's liveness before
// reusing a durable Genie binding. A muxer restart can leave genies.json and
// nodes.jsonl intact after the old worker has exited; an unavailable worker is
// not assumed dead, so we never launch a duplicate session on uncertain state.
func (a *app) genieSessionExited(n *Node) bool {
	if n == nil {
		return true
	}
	pm := a.proc(n)
	if pm == nil {
		if a.workers != nil {
			return a.workers.Live(n.ID) == "exited"
		}
		if n.transport() == "tmux" {
			if n.ID != "" && a.server != nil {
				return !a.server.Session(n.ID).Alive()
			}
			a.mu.Lock()
			exited := a.live[n.ID] == "exited"
			a.mu.Unlock()
			return exited
		}
		return false
	}
	return pm.Live(n.ID) == "exited"
}

// forgetGenieWarm drops a Genie from the warm set when its warm start failed.
func (a *app) forgetGenieWarm(id string) {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	a.genieWarm.forget(id)
}

// genieEvict stops a Genie's warm session and unbinds its node, so the next
// question starts a new warm session on demand. The node's log stays.
func (a *app) genieEvict(id string) error {
	stopped, err := a.stopGenieSession(id)
	if err != nil || !stopped {
		return err
	}
	// A dispatched question is over once its owner has been confirmed stopped,
	// even when persisting the empty binding fails. A pre-dispatch latch still
	// belongs to sendGenieAsk while it waits for readiness; leave it held until
	// that caller returns through its own error path.
	if a.genieTurnStartCursor(id) >= 0 {
		a.genieEndTurn(id)
	}
	if err := a.setGenieNodeID(id, ""); err != nil {
		return err
	}
	return nil
}

// stopGenieSession stops a Genie's warm session and drops it from the warm set.
// The record keeps its node id; it reports whether there was a node to stop.
func (a *app) stopGenieSession(id string) (bool, error) {
	list, err := a.listGenies()
	if err != nil {
		return false, err
	}
	at := indexGenie(list, id)
	if at < 0 || list[at].NodeID == "" {
		return false, nil
	}
	a.mu.Lock()
	n := a.byID[list[at].NodeID]
	a.mu.Unlock()
	if n == nil {
		return false, errors.New("warm Genie owner is unavailable")
	}
	if n.Adopted {
		return false, errors.New("warm Genie owner is not scimux-owned")
	}
	if a.genieSessionExited(n) {
		a.forgetGenieWarm(id)
		return true, nil
	}
	if a.proc(n) == nil && n.transport() != "tmux" {
		return false, errors.New("warm Genie owner cannot be verified")
	}
	if err := a.closeOwned(n); err != nil {
		return false, fmt.Errorf("stop warm Genie owner: %w", err)
	}
	a.forgetGenieWarm(id)
	return true, nil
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

// genieWarmSet orders warm Genie ids most recently used first.
type genieWarmSet struct{ order []string }

// touch marks id most recently used and returns the ids that fell past the
// cap, least recently used first. The caller stops those sessions.
func (w *genieWarmSet) touch(id string) []string {
	w.forget(id)
	w.order = append([]string{id}, w.order...)
	var evicted []string
	for len(w.order) > genieWarmCap {
		last := w.order[len(w.order)-1]
		evicted = append(evicted, last)
		w.order = w.order[:len(w.order)-1]
	}
	return evicted
}

// forget removes id from the warm set; a Genie that is stopped or evicted
// is no longer warm.
func (w *genieWarmSet) forget(id string) {
	kept := w.order[:0]
	for _, other := range w.order {
		if other != id {
			kept = append(kept, other)
		}
	}
	w.order = kept
}

// warm returns the warm ids, most recently used first.
func (w *genieWarmSet) warm() []string {
	return append([]string(nil), w.order...)
}
