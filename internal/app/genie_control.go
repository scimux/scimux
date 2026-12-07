// genie_control.go — stop and reset for a Genie (Genie plan §3; DECISIONS GN-5).
// Stop is the chat's interrupt and reset is its /clear page turn: both run the
// existing handlers, so the rules (refusals, audit, auto-approve disarm) are
// the chat's own.
package app

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

const genieInterruptSettleTimeout = 5 * time.Second

// handleGenieStop interrupts the Genie's running turn and releases the bar.
func (a *app) handleGenieStop(w http.ResponseWriter, r *http.Request) {
	a.genieRuntimeMu.Lock()
	defer a.genieRuntimeMu.Unlock()
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	n := a.genieNode(g)
	if n == nil {
		a.genieEndTurn(g.ID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	status, body := a.genieInterrupt(r.Context(), n)
	if status >= 200 && status < 300 {
		if !a.genieWaitForTurnSettlement(r.Context(), n) {
			writeRawResponse(w, http.StatusConflict, []byte(`{"error":"turn is still settling"}`))
			return
		}
		a.genieEndTurn(g.ID)
	}
	writeRawResponse(w, status, body)
}

// genieWaitForTurnSettlement keeps the turn lease until the existing manager
// reports that an acknowledged interrupt has actually ended the active turn.
// Reset therefore remains subject to its ordinary busy refusal until the
// transport's completion edge is observed.
func (a *app) genieWaitForTurnSettlement(ctx context.Context, n *Node) bool {
	if a == nil || n == nil {
		return true
	}
	manager := a.proc(n)
	if manager == nil {
		return true
	}
	settled := func() bool {
		if state, ok := manager.(interface{ GenieTurnSettled(string) bool }); ok {
			return state.GenieTurnSettled(n.ID)
		}
		return manager.Live(n.ID) != "active"
	}
	if settled() {
		return true
	}
	timer := time.NewTimer(genieInterruptSettleTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return false
		case <-ticker.C:
			if settled() {
				return true
			}
		}
	}
}

// handleGenieReset starts the Genie's next answer on a fresh page: the chat's
// /clear. It is refused while a turn runs, exactly as a chat /clear is.
func (a *app) handleGenieReset(w http.ResponseWriter, r *http.Request) {
	a.genieRuntimeMu.Lock()
	defer a.genieRuntimeMu.Unlock()
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	n := a.genieNode(g)
	if n == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	status, body := a.genieSend(r.Context(), n, "/clear")
	if status >= 200 && status < 300 {
		a.genieEndTurn(g.ID)
	}
	writeRawResponse(w, status, body)
}

// genieClaudeView is a Claude Genie's session as its owner sees it: the
// supervision state and the visible permission dialog. The owner is the session
// worker for a managed session (the muxer's own maps never see its start or its
// dialog), and the muxer otherwise.
type genieClaudeView struct {
	Sup      claudeSupervision
	DialogID string
	Title    string
	Kind     string
	Options  any
}

func (a *app) genieClaudeView(n *Node) genieClaudeView {
	if !n.Adopted && a.workers != nil && a.workers.manages(n.ID) {
		st := a.workers.State(n.ID)
		v := genieClaudeView{Sup: claudeSupervision(st.Supervision)}
		if p := st.Permission; p != nil && p.Dialog {
			v.DialogID, v.Title, v.Kind, v.Options = p.RequestID, p.Title, p.ToolKind, p.Options
		}
		return v
	}
	a.mu.Lock()
	sup := a.claudeSupervisionOf(n)
	a.mu.Unlock()
	v := genieClaudeView{Sup: sup}
	if dlg := a.claudeVisibleDialog(n); dlg.DialogID != "" {
		v.DialogID, v.Title, v.Kind = dlg.DialogID, dlg.Title, claudePermToolKind(dlg.Tool)
		if !isClaudeWorkspaceTrustRequestID(dlg.DialogID) {
			v.Options = a.claudeDialogOptions(n, dlg)
		}
	}
	return v
}

// genieTrustNeeded reports whether a Claude Genie's session is waiting for its
// folder's workspace trust. Only the owned Claude dialog identity says so; the
// trust file is never read or written (GN-2).
func (a *app) genieTrustNeeded(n *Node) bool {
	if n == nil || n.Agent != "claude" {
		return false
	}
	return isClaudeWorkspaceTrustRequestID(a.genieClaudeView(n).DialogID)
}

// genieKey runs the existing key handler for the Genie's node with body.
func (a *app) genieKey(ctx context.Context, n *Node, body map[string]string) (int, []byte) {
	payload, _ := json.Marshal(body)
	req := genieRequest(ctx, http.MethodPost, "/api/nodes/"+n.ID+"/key", payload, n.ID)
	out := newGenieCapture()
	a.handleKey(out, req)
	return out.status(), out.body.Bytes()
}

// genieInterrupt runs the existing interrupt handler for the Genie's node.
func (a *app) genieInterrupt(ctx context.Context, n *Node) (int, []byte) {
	req := genieRequest(ctx, http.MethodPost, "/api/nodes/"+n.ID+"/send/interrupt", nil, n.ID)
	out := newGenieCapture()
	a.handleSendInterrupt(out, req)
	return out.status(), out.body.Bytes()
}

// writeRawResponse writes a captured status and body.
func writeRawResponse(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
