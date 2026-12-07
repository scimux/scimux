// genie_answers.go — the Genie answer read (DECISIONS GN-12). The answer is the
// final assistant text after the last question; tool steps are a count plus an
// opt-in list. Read from the Genie's ordinary session log, no new format.
package app

import (
	"net/http"
	"strconv"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/transcript"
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

// genieTurnStart is the last question in the current page. A /clear seam is
// the page start when no new question has been asked.
func genieTurnStart(events []sessionlog.Event) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].T == "user" {
			return i
		}
		if events[i].T == "source" && events[i].Source != nil && events[i].Source.Reason == "clear" {
			return i
		}
	}
	return -1
}

// genieAnswerRows returns the final assistant rows of the current turn with
// seq >= after, the number of tool steps in the turn, and the next cursor.
func genieAnswerRows(events []sessionlog.Event, after int) ([]genieAnswer, int, int) {
	return genieAnswerRowsForAgent(events, after, "")
}

func genieAnswerRowsForAgent(events []sessionlog.Event, after int, agent string) ([]genieAnswer, int, int) {
	rows := []genieAnswer{}
	steps := 0
	for i := genieTurnStart(events) + 1; i < len(events); i++ {
		switch events[i].T {
		case "tool":
			if events[i].Tool != nil && events[i].Tool.Kind == "application_snapshot" {
				continue
			}
			steps++
			// Structured provider projections preserve event order: an
			// assistant message before a tool belongs to progress, while the
			// completed messages after the last tool are the answer set. Claude
			// transcript mirroring records tool stamps after its turns, so its
			// canonical tool timestamp filters the corresponding assistant row.
			if agent != "claude" {
				rows = rows[:0]
			}
		case "assistant":
			if i >= after && events[i].Text != "" && !(agent == "claude" && genieClaudeProgressBeforeTool(events, i)) {
				rows = append(rows, genieAnswer{Seq: i, Text: events[i].Text})
			}
		}
	}
	return rows, steps, len(events)
}

// genieClaudeProgressBeforeTool uses the canonical transcript projection's
// shared timestamp for a Claude assistant tool-use record and its ToolStamp.
// The mirror appends tool stamps after turns, so timestamps preserve the only
// source-owned ordering evidence available in the unchanged session-log shape.
// Restrict correlation to the current question; timestamps may repeat across
// turns and record order owns the question boundary.
func genieClaudeProgressBeforeTool(events []sessionlog.Event, assistant int) bool {
	stamp := events[assistant].Time
	if stamp == "" {
		return false
	}
	for i := genieTurnStart(events) + 1; i < len(events); i++ {
		if events[i].T == "tool" && events[i].Tool != nil && events[i].Tool.Kind != "application_snapshot" && events[i].Time == stamp {
			return true
		}
	}
	return false
}

// genieTerminalErrorEvent resolves the canonical transcript timestamp to its
// mirrored assistant row. This remains useful after the turn lock is released:
// the row is always history, never a successful answer action.
func genieTerminalErrorEvent(events []sessionlog.Event, timestamp string) int {
	if timestamp == "" {
		return -1
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].T == "assistant" && events[i].Time == timestamp {
			return i
		}
	}
	return -1
}

// genieTerminalErrorBelongsToTurn requires both the captured pre-send cursor
// and the matching assistant event to follow the current user question.
func genieTerminalErrorBelongsToTurn(events []sessionlog.Event, after, errorEvent int) bool {
	if after < 0 || errorEvent < 0 {
		return false
	}
	question := genieTurnStart(events)
	return question >= after && errorEvent > question
}

// genieSteps lists the tool steps of the current turn with seq >= after. It is
// returned only when the caller opts in; the collapsed count is the default.
func genieSteps(events []sessionlog.Event, after int) []genieStep {
	steps := []genieStep{}
	for i := genieTurnStart(events) + 1; i < len(events); i++ {
		if events[i].T == "tool" && events[i].Tool != nil && events[i].Tool.Kind != "application_snapshot" && i >= after {
			steps = append(steps, genieStep{Seq: i, Title: events[i].Tool.Title, Kind: events[i].Tool.Kind})
		}
	}
	return steps
}

// genieTurnDone reports whether the current turn has a completed answer and
// the structured provider is quiet.
func genieTurnDone(events []sessionlog.Event, live string) bool {
	if live == "active" {
		return false
	}
	rows, _, _ := genieAnswerRows(events, 0)
	return len(rows) > 0
}

// genieTurnDoneAfter ignores completed answers already in the log when a new
// Genie question has acquired the lock but has not written its own events yet.
func genieTurnDoneAfter(events []sessionlog.Event, providerComplete bool, after int, agent string) bool {
	if after < 0 || !providerComplete {
		return false
	}
	rows, _, _ := genieAnswerRowsForAgent(events, after, agent)
	return len(rows) > 0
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
	if !g.savesHistory() {
		w.Header().Set("Cache-Control", "no-store")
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
	// Capture the accepted question's existing owner/cursor lease before
	// resolving its node or reading its log. If an owner rebind races this
	// projection, the final lease check below discards the old page.
	busy, turnNodeID, turnStart := a.genieTurnState(g.ID)
	var events []sessionlog.Event
	live := "quiet"
	a.mu.Lock()
	n := a.byID[g.NodeID]
	a.mu.Unlock()
	if n != nil {
		var historyErr error
		events, historyErr = a.genieSessionEvents(g, n.ID)
		if historyErr != nil {
			http.Error(w, "private history owner is unavailable", http.StatusServiceUnavailable)
			return
		}
		if pm := a.proc(n); pm != nil {
			live = pm.Live(n.ID)
		}
	}
	agent := ""
	if n != nil {
		agent = n.Agent
	}
	rows, steps, next := genieAnswerRowsForAgent(events, after, agent)
	providerComplete := live != "active"
	terminalError := ""
	terminalTimestamp := ""
	terminalEvent := -1
	terminalForTurn := false
	projectionMatchesLease := turnNodeID == "" || (n != nil && n.ID == turnNodeID)
	if !projectionMatchesLease || (busy && turnStart < 0) {
		// A different node owns the observed turn, or Enter has acquired the
		// lock but has not yet established its log cursor. Neither state can
		// safely publish rows from the currently bound node.
		rows = nil
		providerComplete = false
		next = after
	}
	if n != nil && n.Agent == "claude" {
		// Ask Claude's existing owner projection. Worker-managed sessions
		// publish ReplyReady from the same chat projection; legacy sessions
		// refresh that projection from their transcript tailer.
		providerComplete = a.genieClaudeReplyReady(n)
		terminalError, terminalTimestamp = a.genieClaudeTerminalError(n)
		terminalEvent = genieTerminalErrorEvent(events, terminalTimestamp)
		// Keep the completed failure current after releasing its lock. Its
		// question remains in the ordinary log. While a new question is busy
		// but not dispatched, never infer ownership from that older question.
		if !busy && turnStart < 0 {
			turnStart = genieTurnStart(events)
		}
		terminalForTurn = genieTerminalErrorBelongsToTurn(events, turnStart, terminalEvent)
		if terminalEvent >= 0 {
			rows = nil
		}
		providerComplete = providerComplete || terminalForTurn
	}
	if !projectionMatchesLease || (busy && turnStart < 0) {
		terminalForTurn = false
	}
	if !providerComplete {
		rows = nil
		// The cursor acknowledges answer rows as well as ordinary progress.
		// Keep it at the caller's position while the provider still owns this
		// turn so the next poll can receive every completed row.
		next = after
	}
	if busy && projectionMatchesLease && turnStart >= 0 && (genieTurnDoneAfter(events, providerComplete, turnStart, agent) || (providerComplete && terminalForTurn)) {
		if a.genieEndTurnIfCurrent(g.ID, turnNodeID, turnStart) {
			busy = false
		} else {
			// Another reader may have finished this turn and the user may have
			// accepted the next one while this projection was in flight. Honor
			// the newer lease and do not report the old question's failure.
			currentBusy, currentNodeID, currentAfter := a.genieTurnState(g.ID)
			busy = currentBusy
			if currentNodeID != turnNodeID || currentAfter != turnStart {
				terminalForTurn = false
				providerComplete = false
				next = after
			}
		}
	}
	// An ask may be accepted while this read was projecting the prior page.
	// Recheck the existing lease and, for terminal status, the same ordinary
	// log once more before serializing so a late GET cannot publish stale state.
	currentBusy, currentNodeID, currentAfter := a.genieTurnState(g.ID)
	leaseChanged := currentNodeID != turnNodeID || currentAfter != turnStart
	if leaseChanged {
		if currentBusy {
			busy = true
			providerComplete = false
			next = after
		}
		// A completed lease retains both owner and cursor; a full end removes
		// both. BeginTurn's unbound cursor is -1, and SetTurnStart writes the
		// owner/cursor pair only while busy, so an unbound idle lease cannot have
		// a nonnegative cursor.
		if currentBusy || currentNodeID != "" {
			terminalForTurn = false
			rows = nil
		}
	}
	if terminalForTurn {
		logNodeID := turnNodeID
		if logNodeID == "" {
			logNodeID = g.NodeID
		}
		latestEvents, historyErr := a.genieSessionEvents(g, logNodeID)
		if historyErr != nil {
			http.Error(w, "private history owner is unavailable", http.StatusServiceUnavailable)
			return
		}
		latestQuestion := genieTurnStart(latestEvents)
		latestError := genieTerminalErrorEvent(latestEvents, terminalTimestamp)
		terminalForTurn = genieTerminalErrorBelongsToTurn(latestEvents, latestQuestion, latestError)
	}
	resp := map[string]any{"answers": rows, "steps": steps, "busy": busy, "next": next, "trust_needed": a.genieTrustNeeded(n)}
	if terminalForTurn {
		resp["terminal_error"] = terminalError
	}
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

func (a *app) genieClaudeTerminalError(n *Node) (string, string) {
	path := n.Transcript
	if !n.Adopted && a.workers != nil && a.workers.manages(n.ID) {
		if workerPath := a.workers.State(n.ID).Transcript; workerPath != "" {
			path = workerPath
		}
	}
	if path == "" {
		return "", ""
	}
	code, timestamp, ok := transcript.LatestTerminalAPIError(path)
	if !ok {
		return "", ""
	}
	return code, timestamp
}

func (a *app) genieClaudeReplyReady(n *Node) bool {
	if !n.Adopted && a.workers != nil && a.workers.manages(n.ID) {
		return a.workers.State(n.ID).ReplyReady
	}
	projection := map[string]any{}
	a.tmuxChatInto(projection, n, a.segment(n))
	return boolValue(projection["reply_ready"])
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

// genieTurnState snapshots the existing lock and dispatch cursor together so
// an answer read cannot pair a new question's lock with the prior cursor.
func (a *app) genieTurnState(id string) (bool, string, int) {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	after, ok := a.genieBusyAfter[id]
	if !ok {
		after = -1
	}
	return a.genieBusy[id], a.genieBusyNode[id], after
}
