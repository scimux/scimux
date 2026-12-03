package dialoghint

import (
	"strconv"
	"strings"
)

type AXQuestionHeader struct {
	Name     string `json:"name"`
	Answered bool   `json:"answered"`
}

type AXQuestionOption struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type AXQuestionView struct {
	Headers []AXQuestionHeader `json:"headers"`
	Text    string             `json:"text"`
	Options []AXQuestionOption `json:"options"`
}

func AXQuestion(pane string) (AXQuestionView, bool) {
	s := stripANSI(pane)
	lines := strings.Split(s, "\n")
	headers, parts, saw := []AXQuestionHeader{}, []string{}, false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !saw && strings.HasPrefix(trim, "Questions:") {
			headers, saw = axHeaders(trim), true
			continue
		}
		if rest, ok := strings.CutPrefix(trim, "> "); ok {
			parts = append(parts, strings.TrimSpace(rest))
		}
	}
	numbered, ok := extractNumberedOptions(s)
	if len(parts) == 0 || !ok || !axRunComplete(lines, len(numbered)) {
		return AXQuestionView{}, false
	}
	view := AXQuestionView{Headers: headers, Text: strings.Join(parts, " ")}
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

func axHeaders(line string) []AXQuestionHeader {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "Questions:"))
	out := []AXQuestionHeader{}
	for _, chunk := range strings.Split(rest, ",") {
		name := strings.TrimSpace(chunk)
		answered := strings.HasSuffix(name, " (answered)")
		if answered {
			name = strings.TrimSpace(strings.TrimSuffix(name, " (answered)"))
		}
		if name != "" {
			out = append(out, AXQuestionHeader{name, answered})
		}
	}
	return out
}

func axRunComplete(lines []string, n int) bool {
	count := 0
	for _, line := range lines {
		if _, _, ok := optionNumberAndLabel(line); ok {
			count++
		}
	}
	return count == n
}
