// genie_answers.go — the Genie answer read (DECISIONS GN-12). The answer is the
// final assistant text after the last question; tool steps are a count plus an
// opt-in list. Read from the Genie's ordinary session log, no new format.
package app

import "github.com/scimux/scimux/internal/sessionlog"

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

// genieAnswerRows returns the final assistant rows of the current turn with
// seq >= after, the number of tool steps in the turn, and the next cursor.
// G2 red stub.
func genieAnswerRows(events []sessionlog.Event, after int) ([]genieAnswer, int, int) {
	return nil, 0, 0
}

// genieTurnDone reports whether the current turn has finished: the last record
// is an answer after the last question, and the agent is not active.
// G2 red stub.
func genieTurnDone(events []sessionlog.Event, live string) bool {
	return false
}
