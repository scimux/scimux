// genies_api.go — the /api/genies routes (DECISIONS GN-11, GN-13). A Genie is
// saved only through these endpoints: the generic settings PUT refuses the
// genies key. Every mutating method passes the local CSRF guard like any other
// unsafe request.
package app

import (
	"errors"
	"net/http"
)

// handleGenieList returns every Genie, as an array even when there are none.
func (a *app) handleGenieList(w http.ResponseWriter, r *http.Request) {
	list, err := a.listGenies()
	if err != nil {
		genieStoreError(w, err)
		return
	}
	views := make([]genieView, 0, len(list))
	for _, g := range list {
		views = append(views, genieView{genie: g, TrustNeeded: a.genieTrustNeeded(a.genieNode(g))})
	}
	writeJSON(w, map[string]any{"genies": views})
}

// genieView is a Genie as the list shows it: the record, plus whether its
// Claude session is waiting for the folder's workspace trust (GN-2).
type genieView struct {
	genie
	TrustNeeded bool `json:"trust_needed"`
}

// handleGenieTrust answers a Claude Genie's workspace-trust prompt through the
// existing dialog key path: the same "y" a chat's trust dialog takes.
func (a *app) handleGenieTrust(w http.ResponseWriter, r *http.Request) {
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	n := a.genieNode(g)
	if !a.genieTrustNeeded(n) {
		writeJSONStatus(w, http.StatusConflict, map[string]string{"reason": "trust_not_needed"})
		return
	}
	status, body := a.genieKey(r.Context(), n, map[string]string{"key": "y", "dialog_id": a.genieClaudeView(n).DialogID})
	writeRawResponse(w, status, body)
}

func (a *app) handleGenieCreate(w http.ResponseWriter, r *http.Request) {
	var in genieInput
	if err := decodeJSON(w, r, &in); err != nil {
		http.Error(w, "genie must be a JSON object", http.StatusBadRequest)
		return
	}
	g, err := a.createGenie(in)
	if err != nil {
		genieStoreError(w, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, g)
}

func (a *app) handleGenieUpdate(w http.ResponseWriter, r *http.Request) {
	var in genieInput
	if err := decodeJSON(w, r, &in); err != nil {
		http.Error(w, "genie must be a JSON object", http.StatusBadRequest)
		return
	}
	// Serialize the in-flight check with genieBeginTurn. Once the saved config
	// changes, genieWarmStart can retire a mismatched warm node before any next
	// question is delivered.
	a.genieRuntimeMu.Lock()
	defer a.genieRuntimeMu.Unlock()
	a.genieWarmMu.Lock()
	if a.genieBusy[r.PathValue("id")] {
		a.genieWarmMu.Unlock()
		http.Error(w, "Genie is answering; retry the edit when it is done", http.StatusConflict)
		return
	}
	g, err := a.updateGenie(r.PathValue("id"), in)
	a.genieWarmMu.Unlock()
	if err != nil {
		genieStoreError(w, err)
		return
	}
	writeJSON(w, g)
}

func (a *app) handleGenieDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.genieRuntimeMu.Lock()
	defer a.genieRuntimeMu.Unlock()
	if !a.genieBeginTurn(id) {
		http.Error(w, "Genie is answering; retry the delete when it is done", http.StatusConflict)
		return
	}
	defer a.genieEndTurn(id)
	if _, err := a.stopGenieSession(id); err != nil {
		http.Error(w, "cannot stop Genie session: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := a.deleteGenie(id); err != nil {
		genieStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// genieStoreError maps a store error to its status: a refused input is 400 with
// its one reason, a missing Genie is 404, and anything else (a damaged list, a
// failed write) is 500 with the message and nothing overwritten.
func genieStoreError(w http.ResponseWriter, err error) {
	var refusal genieRefusal
	switch {
	case errors.As(err, &refusal):
		writeJSONStatus(w, http.StatusBadRequest, refusal)
	case errors.Is(err, errGenieNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, errGenieBusy):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
