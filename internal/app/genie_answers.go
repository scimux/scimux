// genie_answers.go — the Genie answer read (DECISIONS GN-12). The answer is the
// final assistant text after the last question; tool steps are a count plus an
// opt-in list. Read from the Genie's ordinary session log, no new format.
package app

import (
	"net/http"
	"strconv"

	"github.com/scimux/scimux/internal/sessionlog"
)

// genieAnswer is one final answer row of the current turn.
type genieAnswer struct {
	Seq  int    `json:"seq"`
	Text string `json:"text"`
}

// genieStep is one tool step, shown only when the caller opts in.
type genieStep struct {
	Seq   int    `json:"seq"`
	Title string `json:"title"`
	Kind  string `json:"kind,omitempty"`
}

// genieTurnStart is the index of the last question, or -1 when there is none.
// Everything after it belongs to the current turn.
func genieTurnStart(events []sessionlog.Event) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].T == "user" {
			return i
		}
	}
	return -1
}

// genieAnswerRows returns the final assistant rows of the current turn with
// seq >= after, the number of tool steps in the turn, and the next cursor.
func genieAnswerRows(events []sessionlog.Event, after int) ([]genieAnswer, int, int) {
	rows := []genieAnswer{}
	steps := 0
	for i := genieTurnStart(events) + 1; i < len(events); i++ {
		switch events[i].T {
		case "tool":
			steps++
		case "assistant":
			if i >= after && events[i].Text != "" {
				rows = append(rows, genieAnswer{Seq: i, Text: events[i].Text})
			}
		}
	}
	return rows, steps, len(events)
}

// genieSteps lists the tool steps of the current turn with seq >= after. It is
// returned only when the caller opts in; the collapsed count is the default.
func genieSteps(events []sessionlog.Event, after int) []genieStep {
	steps := []genieStep{}
	for i := genieTurnStart(events) + 1; i < len(events); i++ {
		if events[i].T == "tool" && events[i].Tool != nil && i >= after {
			steps = append(steps, genieStep{Seq: i, Title: events[i].Tool.Title, Kind: events[i].Tool.Kind})
		}
	}
	return steps
}

// genieTurnDone reports whether the current turn has finished: an answer
// follows the last question, and the agent is not active.
func genieTurnDone(events []sessionlog.Event, live string) bool {
	start := genieTurnStart(events)
	if start < 0 || live == "active" {
		return false
	}
	for i := start + 1; i < len(events); i++ {
		if events[i].T == "assistant" && events[i].Text != "" {
			return true
		}
	}
	return false
}

// genieTurnDoneAfter ignores completed answers already in the log when a new
// Genie question has acquired the lock but has not written its own events yet.
func genieTurnDoneAfter(events []sessionlog.Event, live string, after int) bool {
	if after < 0 || live == "active" {
		return false
	}
	for i := after; i < len(events); i++ {
		if events[i].T == "assistant" && events[i].Text != "" {
			return true
		}
	}
	return false
}

// handleGenieAnswers reads the Genie's current turn: final answer rows from
// the cursor on, a collapsed step count (and the steps themselves when
// steps=1), the busy flag, and the next cursor. A finished turn releases the
// bar's lock.
func (a *app) handleGenieAnswers(w http.ResponseWriter, r *http.Request) {
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	after := 0
	if v := r.URL.Query().Get("after"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 {
			http.Error(w, "after must be a non-negative cursor", http.StatusBadRequest)
			return
		}
		after = parsed
	}
	var events []sessionlog.Event
	live := "quiet"
	a.mu.Lock()
	n := a.byID[g.NodeID]
	a.mu.Unlock()
	if n != nil {
		events = sessionlog.ReadEvents(a.sessionLogPath(n.ID))
		if pm := a.proc(n); pm != nil {
			live = pm.Live(n.ID)
		}
	}
	rows, steps, next := genieAnswerRows(events, after)
	busy := a.genieIsBusy(g.ID)
	if busy && genieTurnDoneAfter(events, live, a.genieTurnStartCursor(g.ID)) {
		a.genieEndTurn(g.ID)
		busy = false
	}
	resp := map[string]any{"answers": rows, "steps": steps, "busy": busy, "next": next, "trust_needed": a.genieTrustNeeded(n)}
	// Resolve through the existing lease and permission policy before exposing
	// a human prompt. Ineligible, read-only, unknown, and failed requests remain
	// pending and are still returned below for the inline decision UI.
	if n != nil {
		a.maybeAutoApprove(n, a.proc(n))
	}
	if perm := a.geniePendingPermission(n); perm != nil {
		resp["pending_permission"] = perm
	}
	if r.URL.Query().Get("steps") == "1" {
		resp["step_list"] = genieSteps(events, after)
	}
	writeJSON(w, resp)
}

// geniePendingPermission is the Genie's permission request the bar must show
// inline (GN-6), in the same shape the chat's permission state uses: the answer
// goes through the existing key route with this request id. A workspace-trust
// prompt is reported by trust_needed, not here. nil when nothing waits.
func (a *app) geniePendingPermission(n *Node) map[string]any {
	if n == nil {
		return nil
	}
	if n.Agent == "claude" {
		v := a.genieClaudeView(n)
		if v.DialogID == "" || isClaudeWorkspaceTrustRequestID(v.DialogID) {
			return nil
		}
		return map[string]any{
			"request_id": v.DialogID, "title": v.Title, "tool_kind": v.Kind, "options": v.Options,
		}
	}
	pm := a.proc(n)
	if pm == nil {
		return nil
	}
	p, ok := pm.Pending(n.ID)
	if !ok || p.RequestID == "" {
		return nil
	}
	return map[string]any{
		"request_id": p.RequestID, "title": p.Title, "tool_kind": p.ToolKind,
		"reason": p.Reason, "options": p.Options,
	}
}

// genieIsBusy reports whether a question is still running for the Genie.
func (a *app) genieIsBusy(id string) bool {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	return a.genieBusy[id]
}
