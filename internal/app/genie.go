// genie.go — Genies: named agent configurations that the search bar talks to by
// name (Genie plan §2; DECISIONS GN-3, GN-7, GN-10, GN-11, GN-13). A Genie is
// one word (its name), one harness, a model, an effort, Auto-approve, and an
// optional default for `ask:`. The records live in a sibling server-owned file,
// genies.json, never in browser storage.
package app

// genie is one saved Genie. The scratch folder is its private working directory
// and is created with the record; NodeID stays empty until the runtime (G2)
// binds the warm session.
type genie struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Harness     string `json:"harness"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	AutoApprove bool   `json:"auto_approve"`
	Default     bool   `json:"default"`
	ScratchDir  string `json:"scratch_dir"`
	NodeID      string `json:"node_id"`
}

// genieNameReason is the red stub: it accepts every name until G1's green
// commit implements the rules.
func genieNameReason(name string, others []genie, selfID string) string {
	return ""
}

// genieHarnessKnown is the red stub: it accepts every harness.
func genieHarnessKnown(harness string) bool {
	return true
}

// genieFieldReason is the red stub for the model and effort bound.
func genieFieldReason(value string) string {
	return ""
}
