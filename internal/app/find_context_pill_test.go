package app

import (
	"regexp"
	"strings"
	"testing"
)

// ruleBody returns the declaration block of a rule whose selector is exactly
// selector. A longer selector that merely contains that text is left alone.
func ruleBody(css, selector string) string {
	lines := strings.Split(css, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, selector+" {") && !strings.HasPrefix(trimmed, selector+"{") {
			continue
		}
		chunk := strings.Join(lines[i:], "\n")
		open := strings.Index(chunk, "{")
		if open < 0 {
			return ""
		}
		depth := 0
		for j := open; j < len(chunk); j++ {
			switch chunk[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					return chunk[open+1 : j]
				}
			}
		}
		return ""
	}
	return ""
}

func TestR4ContextPillDrawsTheChrome(t *testing.T) {
	layout := readWebFile(t, "web/css/layout.css")
	pill := ruleBody(layout, "#searchcontext .findtoken")
	if !strings.Contains(pill, "max-width: 46%") {
		t.Fatalf("R4: the context pill must cap the chip, got %q", pill)
	}
	token := ruleBody(layout, ".findtoken")
	if !strings.Contains(token, "background:") {
		t.Fatal("R4: .findtoken no longer draws the chip background")
	}
	if strings.Contains(token, "max-width") {
		t.Fatal("R4: filter chips must not take the context pill's width cap")
	}
	for _, sel := range []string{".geniecontext-expand", ".geniecontext-static", ".geniecontext-preview"} {
		body := ruleBody(layout, sel)
		if regexp.MustCompile(`border\s*:\s*1px`).MatchString(body) {
			t.Fatalf("R4: %s draws the border; the pill should", sel)
		}
	}
	preview := ruleBody(layout, ".geniecontext-preview")
	if strings.Contains(preview, "background:") {
		t.Fatal("R4: .geniecontext-preview draws a background; the pill should")
	}
	if strings.Contains(layout, ".geniecontext-remove") {
		t.Fatal("R4: .geniecontext-remove draws a separate circle instead of the pill's remove control")
	}
}
