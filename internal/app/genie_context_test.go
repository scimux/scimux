package app

import (
	"net/http"
	"strings"
	"testing"
)

func TestGenieAskFramesBoundedNoteContextServerSide(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	body := `{"text":"Summarize this","context":{"kind":"selection","note":"Plan","section":"Next","text":"Prior words"}}`
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", body, true)
	if rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	_, prompts := proc.counts()
	if len(prompts) != 1 || prompts[0] != "Context (selection from note 'Plan', section 'Next'): Prior words\n\nRequest: Summarize this" {
		t.Fatalf("prompt = %q", prompts)
	}
}

func TestBoundGenieContextUsesCharactersAndSupportsOtherSources(t *testing.T) {
	got := frameGenieContext("ask", genieContextInput{Kind: "message", Chat: "Ada", Text: strings.Repeat("é", genieContextLimit+1)})
	if !strings.HasPrefix(got, "Context (message from chat 'Ada'): ") || strings.Contains(got, strings.Repeat("é", genieContextLimit+1)) {
		t.Fatal("message context was not framed and bounded")
	}
	if n := strings.Count(got, "é"); n != genieContextLimit {
		t.Fatalf("bounded characters = %d, want %d", n, genieContextLimit)
	}
	if got := frameGenieContext("ask", genieContextInput{}); got != "ask" {
		t.Fatalf("empty context frame = %q", got)
	}
	for _, tc := range []struct{ kind, want string }{
		{"section", "Context (section from note 'Plan', section 'Next'): body\n\nRequest: ask"},
		{"draft", "Context (composer draft): body\n\nRequest: ask"},
		{"unknown", "Context (provided text): body\n\nRequest: ask"},
	} {
		if got := frameGenieContext("ask", genieContextInput{Kind: tc.kind, Note: "Plan", Section: "Next", Text: "body"}); got != tc.want {
			t.Errorf("frame kind %q = %q, want %q", tc.kind, got, tc.want)
		}
	}
}
