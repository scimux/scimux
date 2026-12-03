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
	if list == nil {
		list = []genie{}
	}
	writeJSON(w, map[string]any{"genies": list})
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
	g, err := a.updateGenie(r.PathValue("id"), in)
	if err != nil {
		genieStoreError(w, err)
		return
	}
	writeJSON(w, g)
}

func (a *app) handleGenieDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.stopGenieSession(id)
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
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
