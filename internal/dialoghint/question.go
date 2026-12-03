package dialoghint

// AXQuestionHeader is one name from Claude's "Questions:" line.
// Answered is true when that name carries the "(answered)" marker.
type AXQuestionHeader struct {
	Name     string
	Answered bool
}

// AXQuestionOption is one numbered choice from an AX question menu.
// Key is the digit Claude's prompt accepts. Label and Description split on
// the first " — " (space, em dash, space). The label keeps a trailing
// "(Recommended)" marker; display strips it later.
type AXQuestionOption struct {
	Key         string
	Label       string
	Description string
}

// AXQuestionView describes Claude's screen-reader question layout.
// It is description-only and never creates attention.
type AXQuestionView struct {
	Headers []AXQuestionHeader
	Text    string
	Options []AXQuestionOption
}

// AXQuestion parses Claude's AX question layout from a visible pane.
// It reuses the numbered-menu rules (consecutive keys from 1, cancel
// anchor). Question lines start with "> " and join with one space.
// A "Questions:" line is optional. An unknown layout returns false.
// Description-only: never an attention source.
func AXQuestion(pane string) (AXQuestionView, bool) {
	return AXQuestionView{}, false
}
