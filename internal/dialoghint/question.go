package dialoghint

import (
	"strconv"
	"strings"
)

// AXQuestionHeader is one name from Claude's "Questions:" line.
// Answered is true when that name carries the "(answered)" marker.
type AXQuestionHeader struct {
	Name     string `json:"name"`
	Answered bool   `json:"answered"`
}

// AXQuestionOption is one numbered choice in an AX question menu.
// Key is the digit the prompt accepts. Label and Description split on the
// first " — " (space, em dash, space). The label keeps a trailing
// "(Recommended)" marker; display strips it later.
type AXQuestionOption struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AXQuestionView describes one AX question dialog. It is description-only:
// pane text never creates attention.
type AXQuestionView struct {
	Headers []AXQuestionHeader `json:"headers"`
	Text    string             `json:"text"`
	Options []AXQuestionOption `json:"options"`
}

// AXQuestion parses the question dialog whose numbered run
// extractNumberedOptions anchors on the cancel line. The question text is
// the contiguous "> " run directly above that run's "1." line, and an
// optional "Questions:" line is the line directly above that "> " run.
// Nothing outside the block counts. A numbered line between the run and the
// cancel anchor rejects the layout. Pane text only describes; it never
// creates attention.
func AXQuestion(pane string) (AXQuestionView, bool) {
	s := stripANSI(pane)
	lines := strings.Split(s, "\n")
	numbered, start, cancel, ok := anchoredNumberedRun(lines)
	if !ok || !axRunComplete(lines, start, cancel, len(numbered)) {
		return AXQuestionView{}, false
	}
	text, headers, ok := axQuestionText(lines, start)
	if !ok {
		return AXQuestionView{}, false
	}
	view := AXQuestionView{Headers: headers, Text: text}
	const split = " \u2014 "
	for _, opt := range numbered {
		label, desc := opt.Label, ""
		if i := strings.Index(label, split); i >= 0 {
			desc, label = label[i+len(split):], label[:i]
		}
		view.Options = append(view.Options, AXQuestionOption{strconv.Itoa(opt.N), label, desc})
	}
	return view, true
}

// axQuestionText reads the contiguous "> " lines directly above the dialog's
// "1." line and joins them with one space. The line directly above that run
// is the optional "Questions:" header. Any other line ends the block.
func axQuestionText(lines []string, start int) (string, []AXQuestionHeader, bool) {
	parts := []string{}
	i := start - 1
	for i >= 0 {
		trim := strings.TrimSpace(lines[i])
		rest, isQuestion := strings.CutPrefix(trim, "> ")
		if !isQuestion {
			break
		}
		parts = append(parts, strings.TrimSpace(rest))
		i--
	}
	if len(parts) == 0 {
		return "", nil, false
	}
	for a, b := 0, len(parts)-1; a < b; a, b = a+1, b-1 {
		parts[a], parts[b] = parts[b], parts[a]
	}
	headers := []AXQuestionHeader{}
	if i >= 0 {
		trim := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trim, "Questions:") {
			headers = axHeaders(trim)
		}
	}
	return strings.Join(parts, " "), headers, true
}

// axHeaders splits a "Questions:" line into names. A trailing " (answered)"
// marks that name answered. Names outside the dialog block are not passed here.
func axHeaders(line string) []AXQuestionHeader {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "Questions:"))
	out := []AXQuestionHeader{}
	if rest == "" {
		return out
	}
	for _, chunk := range strings.Split(rest, ",") {
		name := strings.TrimSpace(chunk)
		answered := strings.HasSuffix(name, " (answered)")
		if answered {
			name = strings.TrimSpace(strings.TrimSuffix(name, " (answered)"))
		}
		if name != "" {
			out = append(out, AXQuestionHeader{Name: name, Answered: answered})
		}
	}
	return out
}

// axRunComplete reports whether every numbered line from the dialog's "1."
// through its cancel anchor belongs to the accepted run. A skipped number
// inside that span rejects the layout. Numbered lines outside the span,
// including earlier agent output, do not count.
func axRunComplete(lines []string, start, cancel, n int) bool {
	count := 0
	for i := start; i <= cancel && i < len(lines); i++ {
		if _, _, ok := optionNumberAndLabel(lines[i]); ok {
			count++
		}
	}
	return count == n
}

// LetteredOption is one lettered choice from a y/n style menu such as
// "y. Submit answers". Key is the lowercase letter the prompt accepts and
// Label is the text after the letter.
type LetteredOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// LetteredOptions returns the lettered menu that the "Enter y/n:" prompt
// closes, when the prompt's letters equal the menu's letters. It is
// description-only: pane text never creates attention.
func LetteredOptions(pane string) ([]LetteredOption, bool) {
	return nil, false
}

// AXReview parses Claude's review step after several questions are answered:
// an optional "Questions:" line, "Review your answers", then one "> question"
// line followed by one "→ answer" line per pair, closed by a lettered y/n
// menu. Text is "Review your answers" followed by one "question → answer"
// line per pair, joined with newlines. Options are the lettered menu.
func AXReview(pane string) (AXQuestionView, bool) {
	return AXQuestionView{}, false
}
