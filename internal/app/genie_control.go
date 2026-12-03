// genie_control.go — stop and reset for a Genie (Genie plan §3; DECISIONS GN-5).
// Stop is the chat's interrupt and reset is its /clear page turn: both run the
// existing handlers, so the rules (refusals, audit, auto-approve disarm) are
// the chat's own.
package app

import (
	"context"
	"net/http"
)

// handleGenieStop interrupts the Genie's running turn and releases the bar.
func (a *app) handleGenieStop(w http.ResponseWriter, r *http.Request) {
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
		a.genieEndTurn(g.ID)
	}
	writeRawResponse(w, status, body)
}

// handleGenieReset starts the Genie's next answer on a fresh page: the chat's
// /clear. It is refused while a turn runs, exactly as a chat /clear is.
func (a *app) handleGenieReset(w http.ResponseWriter, r *http.Request) {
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

// genieInterrupt runs the existing interrupt handler for the Genie's node.
func (a *app) genieInterrupt(ctx context.Context, n *Node) (int, []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/nodes/"+n.ID+"/send/interrupt", nil)
	if err != nil {
		return http.StatusInternalServerError, []byte(err.Error())
	}
	req.SetPathValue("id", n.ID)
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
