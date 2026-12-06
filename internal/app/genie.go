// genie.go — Genies: named agent configurations that the search bar talks to by
// name (Genie plan §2; DECISIONS GN-3, GN-7, GN-10, GN-11, GN-13). A Genie is
// one word (its name), one harness, a model, an effort, Auto-approve, and an
// optional default for `ask:`. The records live in a sibling server-owned file,
// genies.json, never in browser storage.
package app

import (
	"errors"
	"strings"

	"github.com/scimux/scimux/internal/findquery"
)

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
	SaveHistory *bool  `json:"save_history,omitempty"`
	Default     bool   `json:"default"`
	ScratchDir  string `json:"scratch_dir"`
	NodeID      string `json:"node_id"`
	// Nodes is every warm node this Genie has ever been bound to, oldest first
	// (GN-18). Find groups them under the Genie; Activities hides them all.
	Nodes []string `json:"nodes,omitempty"`
}

func (g genie) savesHistory() bool { return g.SaveHistory == nil || *g.SaveHistory }

// Reason codes a rejected Genie returns. Each names one rule, in the same
// words the browser uses for its live hint.
const (
	genieReasonReserved       = "reserved"
	genieReasonTooShort       = "too_short"
	genieReasonNotOneWord     = "not_one_word"
	genieReasonTooLong        = "too_long"
	genieReasonDuplicate      = "duplicate"
	genieReasonUnknownHarness = "unknown_harness"
	genieReasonImmutable      = "immutable"
)

const (
	genieNameMin  = 2
	genieNameMax  = 16
	genieFieldMax = 64
)

// genieExcludedHarnesses are harnesses no Genie may use yet (DECISIONS GN-7).
var genieExcludedHarnesses = map[string]bool{"muse": true}

// genieNameReason returns "" when name may name a Genie, else the one reason it
// may not. A reserved word is refused whatever its length; the order is fixed
// so a name always gets the same reason. selfID exempts the Genie being edited
// from the duplicate check.
func genieNameReason(name string, others []genie, selfID string) string {
	if findquery.ReservedWord(name) {
		return genieReasonReserved
	}
	if len(name) < genieNameMin {
		return genieReasonTooShort
	}
	if !oneWordName(name) {
		return genieReasonNotOneWord
	}
	if len(name) > genieNameMax {
		return genieReasonTooLong
	}
	for _, g := range others {
		if g.ID != selfID && strings.EqualFold(g.Name, name) {
			return genieReasonDuplicate
		}
	}
	return ""
}

// oneWordName reports whether name is ASCII letters and digits, starting with a
// letter, so it can be typed as a key (`peter:`) and never reads as a number.
func oneWordName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !letter && (!digit || i == 0) {
			return false
		}
	}
	return true
}

// genieHarnessKnown reports whether harness is one of the agent harnesses a
// Genie may run, matched by the name the harness is published under.
func genieHarnessKnown(harness string) bool {
	if genieExcludedHarnesses[harness] {
		return false
	}
	for _, h := range harnesses {
		if h.agentName() == harness {
			return true
		}
	}
	return false
}

// genieFieldReason bounds the model and effort, which are the harness's own
// identifiers: an empty value is the harness default, and only the length is
// the record's business.
func genieFieldReason(value string) string {
	if len(value) > genieFieldMax {
		return genieReasonTooLong
	}
	return ""
}

// genieInput is what a create or update request carries. ID and the scratch
// folder are the server's, never the request's.
type genieInput struct {
	Name        string `json:"name"`
	Harness     string `json:"harness"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	AutoApprove bool   `json:"auto_approve"`
	SaveHistory *bool  `json:"save_history"`
	Default     bool   `json:"default"`
}

// genieRefusal is a rejected input: one reason code and the field it names.
type genieRefusal struct {
	Reason string `json:"reason"`
	Field  string `json:"field,omitempty"`
}

func (r genieRefusal) Error() string { return "genie refused: " + r.Reason }

var (
	errGenieNotFound = errors.New("genie not found")
	errGenieBusy     = errors.New("Genie is answering; retry when it is done")
	// errGeniesDamaged is returned for a genies.json that cannot be read. Such a
	// file is never overwritten, so a write cannot silently lose the Genies.
	errGeniesDamaged = errors.New("genies.json is damaged and is not overwritten")
)

// genieFileMax bounds genies.json; a larger file is damaged, not parsed.
const genieFileMax = 1 << 18
