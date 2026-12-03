package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

// A Genie's warm node is hidden from Activities (/api/state) but stays known to
// the muxer, so Find can index its log (DECISIONS GN-3).
func TestGenieNodesAreHiddenFromActivitiesButStayKnown(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	chat := &Node{ID: "work", Title: "work", Agent: "codex", Transport: "codex"}
	a.mu.Lock()
	a.nodes = append(a.nodes, chat)
	a.byID[chat.ID] = chat
	a.mu.Unlock()

	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	genieNode, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm: %v", err)
	}

	rec := routeRequest(h, http.MethodGet, "/api/state", "", false)
	var state struct {
		Nodes []struct {
			ID string `json:"id"`
		} `json:"nodes"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &state) != nil {
		t.Fatalf("state = %d %s", rec.Code, rec.Body)
	}
	ids := map[string]bool{}
	for _, n := range state.Nodes {
		ids[n.ID] = true
	}
	if !ids["work"] || ids[genieNode.ID] {
		t.Fatalf("activities ids = %v; want the ordinary chat and no Genie node %q", ids, genieNode.ID)
	}
	a.mu.Lock()
	_, known := a.byID[genieNode.ID]
	a.mu.Unlock()
	if !known {
		t.Fatalf("the Genie node left the muxer's catalogue; Find must still index it")
	}
}
