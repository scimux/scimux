package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Synthetic question-card fixtures. Invented colours, sizes and fruit only.

const q1Pane = `Questions: Colour, Size
> Which colour should the sample box use for the
> first test run?
1. Teal (Recommended) — Matches the header bar.
2. Amber — Stands out on a white page.
3. Other
4. Chat about this
Select with numbers [1-4]. Then Enter to submit or Escape to cancel:`

const q2Pane = `Questions: Colour (answered), Size
> Which size should the sample box use for the
> second test run?
1. Small (Recommended) — Fits the narrow column.
2. Large — Easier to read on a phone.
3. Other
4. Chat about this
Select with numbers [1-4]. Then Enter to submit or Escape to cancel:`

func visibleCaptures(f *fakeTmux) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if len(call) < 3 || call[2] != "capture-pane" {
			continue
		}
		scroll := false
		for _, arg := range call {
			if arg == "-S" {
				scroll = true
				break
			}
		}
		if !scroll {
			n++
		}
	}
	return n
}

func optionKeys(t *testing.T, body map[string]any) []string {
	t.Helper()
	raw, ok := body["perm_options"].([]any)
	if !ok {
		t.Fatalf("perm_options = %#v", body["perm_options"])
	}
	keys := make([]string, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		key, _ := m["key"].(string)
		keys = append(keys, key)
	}
	return keys
}

func TestPermQuestionInConversation(t *testing.T) {
	questionEpoch := func(t *testing.T, pane string) (*fakeTmux, *app, *Node) {
		t.Helper()
		f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: pane}
		a := newTestApp(t, f)
		n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
		perm := filepath.Join(bundle, "perm")
		note := claudeAskedNotice{At: time.Now().UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: "AskUserQuestion", Digest: "q-card"}
		if err := writeClaudePermFile(claudeAskedPath(perm, "q-card"), note); err != nil {
			t.Fatal(err)
		}
		if _, err := mintClaudeVisibleEpoch(perm, hookSIDOwn); err != nil {
			t.Fatal(err)
		}
		return f, a, n
	}

	t.Run("question epoch", func(t *testing.T) {
		f, a, n := questionEpoch(t, q2Pane)
		before := visibleCaptures(f)
		body := chatBody(t, a, n.ID)
		if got := visibleCaptures(f) - before; got != 1 {
			t.Fatalf("CaptureVisible calls = %d, want exactly one shared with the option read", got)
		}
		raw, ok := body["perm_question"].(map[string]any)
		if !ok {
			t.Fatalf("perm_question = %#v, want the parsed question for this epoch", body["perm_question"])
		}
		if raw["text"] != "Which size should the sample box use for the second test run?" {
			t.Fatalf("perm_question.text = %#v, want Q2", raw["text"])
		}
		headers, _ := raw["headers"].([]any)
		if len(headers) != 2 {
			t.Fatalf("headers = %#v, want Colour answered and Size open", raw["headers"])
		}
		first, _ := headers[0].(map[string]any)
		second, _ := headers[1].(map[string]any)
		if first["name"] != "Colour" || first["answered"] != true || second["name"] != "Size" || second["answered"] != false {
			t.Fatalf("headers = %#v", raw["headers"])
		}
		qKeys := make([]string, 0)
		opts, _ := raw["options"].([]any)
		for _, item := range opts {
			m, _ := item.(map[string]any)
			key, _ := m["key"].(string)
			qKeys = append(qKeys, key)
		}
		if strings.Join(qKeys, ",") != strings.Join(optionKeys(t, body), ",") {
			t.Fatalf("perm_question keys %v, perm_options keys %v", qKeys, optionKeys(t, body))
		}
	})

	t.Run("permission dialog", func(t *testing.T) {
		f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: axPermissionPane}
		a := newTestApp(t, f)
		n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
		perm := filepath.Join(bundle, "perm")
		note := claudeAskedNotice{At: time.Now().UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: "Bash", Digest: "bash-card"}
		if err := writeClaudePermFile(claudeAskedPath(perm, "bash-card"), note); err != nil {
			t.Fatal(err)
		}
		if _, err := mintClaudeVisibleEpoch(perm, hookSIDOwn); err != nil {
			t.Fatal(err)
		}
		before := visibleCaptures(f)
		body := chatBody(t, a, n.ID)
		if got := visibleCaptures(f) - before; got != 1 {
			t.Fatalf("CaptureVisible calls = %d, want 1", got)
		}
		if _, ok := body["perm_question"]; ok {
			t.Fatalf("perm_question = %#v, want it absent for a permission dialog", body["perm_question"])
		}
	})

	// A Bash epoch is not a question even when the pane has the AX question
	// shape. The dlg.Question gate is what keeps perm_question off.
	t.Run("bash dialog with a question-shaped pane", func(t *testing.T) {
		pane := "> rm -rf build\n1. Yes\n2. No\nEscape to cancel"
		f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: pane}
		a := newTestApp(t, f)
		n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
		perm := filepath.Join(bundle, "perm")
		note := claudeAskedNotice{At: time.Now().UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: "Bash", Digest: "bash-shaped"}
		if err := writeClaudePermFile(claudeAskedPath(perm, "bash-shaped"), note); err != nil {
			t.Fatal(err)
		}
		if _, err := mintClaudeVisibleEpoch(perm, hookSIDOwn); err != nil {
			t.Fatal(err)
		}
		body := chatBody(t, a, n.ID)
		if _, ok := body["perm_question"]; ok {
			t.Fatalf("perm_question = %#v, want it absent for a Bash dialog", body["perm_question"])
		}
		names := contOptionNames(t, body)
		if !contNamesEqual(names, []string{"Yes", "No"}) {
			t.Fatalf("perm_options = %v, want Yes and No", names)
		}
	})

	t.Run("no epoch", func(t *testing.T) {
		f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: q2Pane}
		a := newTestApp(t, f)
		n, _ := seedPermClaude(t, a, "n1", hookSIDOwn)
		before := visibleCaptures(f)
		body := chatBody(t, a, n.ID)
		if got := visibleCaptures(f) - before; got != 0 {
			t.Fatalf("CaptureVisible calls = %d, want 0 without an epoch", got)
		}
		if _, ok := body["perm_question"]; ok {
			t.Fatalf("perm_question = %#v, want it absent when no Notification epoch exists", body["perm_question"])
		}
	})
}

func askedNoticeMap(t *testing.T, bundle string) map[string]any {
	t.Helper()
	names := standingNotices(t, bundle)
	if len(names) != 1 {
		t.Fatalf("standing notices = %v, want one", names)
	}
	b, err := os.ReadFile(filepath.Join(askedDir(bundle), names[0]))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAskedNoticeNativeReason(t *testing.T) {
	run := func(t *testing.T, raw []byte) map[string]any {
		t.Helper()
		bundle := interactionBundle(t)
		if err := os.MkdirAll(filepath.Join(bundle, "perm", "asked"), 0o700); err != nil {
			t.Fatal(err)
		}
		// A structured ask waits out the helper budget. Native and Bash return at once.
		_ = runClaudePermissionHook(bundle, strings.NewReader(string(raw)), nil, nil, 200*time.Millisecond, 5*time.Millisecond)
		return askedNoticeMap(t, bundle)
	}
	ambiguous := permRequestJSON(map[string]any{
		"tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{map[string]any{
			"question": "Which colours should the sample use?", "header": "Colour", "multiSelect": true,
			"options": []any{
				map[string]any{"label": "Red", "description": "warm"},
				map[string]any{"label": "Blue", "description": "cool"},
				map[string]any{"label": "Red, Blue", "description": "both"},
			},
		}}},
	})
	fruit := permRequestJSON(map[string]any{
		"tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{map[string]any{
			"question": "Which fruit should the sample bowl hold?", "header": "Fruit", "multiSelect": false,
			"options": []any{
				map[string]any{"label": "Pear", "description": "sweet"},
				map[string]any{"label": "Fig", "description": "small"},
			},
		}}},
	})

	t.Run("ambiguous labels", func(t *testing.T) {
		note := run(t, ambiguous)
		if note["native_reason"] != "ambiguous labels" {
			t.Fatalf("native_reason = %#v, want \"ambiguous labels\" on the asked notice", note["native_reason"])
		}
	})
	t.Run("structured ask", func(t *testing.T) {
		note := run(t, fruit)
		if _, ok := note["native_reason"]; ok {
			t.Fatalf("native_reason = %#v, want it absent for a structured ask", note["native_reason"])
		}
	})
	t.Run("bash permission", func(t *testing.T) {
		note := run(t, permRequestJSON(nil))
		if _, ok := note["native_reason"]; ok {
			t.Fatalf("native_reason = %#v, want it absent for a Bash permission", note["native_reason"])
		}
	})
}

func TestOptionPreviewClassifiesStructured(t *testing.T) {
	swatch := []byte(`{"questions":[{"question":"Which colour should the sample box use?","header":"Colour","options":[{"label":"Teal","description":"Matches the header bar.","preview":"a cool swatch"},{"label":"Amber","description":"Stands out on a white page."}],"multiSelect":false}]}`)

	t.Run("string preview", func(t *testing.T) {
		model, err := classifyClaudeInteraction("AskUserQuestion", swatch)
		if err != nil {
			t.Fatal(err)
		}
		if model.Native || len(model.Questions) != 1 || len(model.Questions[0].Options) != 2 ||
			model.Questions[0].Options[0].Preview != "a cool swatch" {
			t.Fatalf("native=%v reason=%q preview=%q, want a structured option preview",
				model.Native, model.NativeReason, previewOf(model))
		}
		stood := standingFromModel(claudeInteractionRequest{ID: "req-swatch"}, model)
		if len(stood.Questions) != 1 || len(stood.Questions[0].Options) != 2 ||
			stood.Questions[0].Options[0].Preview != "a cool swatch" {
			t.Fatalf("standing preview = %q, want the option preview on the standing record", stoodPreview(stood))
		}
	})

	t.Run("null preview stays structured", func(t *testing.T) {
		raw := []byte(`{"questions":[{"question":"Which fruit?","header":"Fruit","options":[{"label":"Pear","description":"sweet","preview":null},{"label":"Fig","description":"small"}],"multiSelect":false}]}`)
		model, err := classifyClaudeInteraction("AskUserQuestion", raw)
		if err != nil || model.Native || model.Questions[0].Options[0].Preview != "" {
			t.Fatalf("null preview: native=%v reason=%q err=%v", model.Native, model.NativeReason, err)
		}
	})

	t.Run("empty preview stays structured", func(t *testing.T) {
		raw := []byte(`{"questions":[{"question":"Which fruit?","header":"Fruit","options":[{"label":"Pear","description":"sweet","preview":""},{"label":"Fig","description":"small"}],"multiSelect":false}]}`)
		model, err := classifyClaudeInteraction("AskUserQuestion", raw)
		if err != nil || model.Native {
			t.Fatalf("empty preview: native=%v reason=%q err=%v", model.Native, model.NativeReason, err)
		}
	})

	t.Run("preview length", func(t *testing.T) {
		raw := previewAsk(t, strings.Repeat("p", interactionPreviewMax+1), 1, 1, 1, 2)
		model, err := classifyClaudeInteraction("AskUserQuestion", raw)
		if err != nil || !model.Native || model.NativeReason != "preview length" {
			t.Fatalf("native=%v reason=%q, want preview length", model.Native, model.NativeReason)
		}
	})

	t.Run("rendered length", func(t *testing.T) {
		raw := previewAsk(t, strings.Repeat("p", interactionPreviewMax), interactionQuestionTextMax, interactionOptionDescMax, 4, 4)
		model, err := classifyClaudeInteraction("AskUserQuestion", raw)
		if err != nil || !model.Native || model.NativeReason != "rendered length" {
			t.Fatalf("native=%v reason=%q, want rendered length (option preview counts)", model.Native, model.NativeReason)
		}
	})

	t.Run("other unknown member", func(t *testing.T) {
		raw := []byte(`{"questions":[{"question":"Which fruit?","header":"Fruit","options":[{"label":"Pear","description":"sweet","hint":"extra"},{"label":"Fig","description":"small"}],"multiSelect":false}]}`)
		model, err := classifyClaudeInteraction("AskUserQuestion", raw)
		if err != nil || !model.Native || model.NativeReason != "unknown member" {
			t.Fatalf("native=%v reason=%q, want unknown member", model.Native, model.NativeReason)
		}
	})
}

func TestNativeReasonGuardAndMissingPermDir(t *testing.T) {
	perm := t.TempDir()
	if err := os.MkdirAll(filepath.Join(perm, claudeAskedDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	path := claudeAskedPath(perm, "ask-guard")
	note := []byte(`{"tool":"AskUserQuestion","digest":"abcd"}`)
	if err := os.WriteFile(path, note, 0o600); err != nil {
		t.Fatal(err)
	}
	noteClaudeAskedNativeReason("", "ask-guard", "ambiguous labels")
	noteClaudeAskedNativeReason(perm, "", "ambiguous labels")
	noteClaudeAskedNativeReason(perm, "ask-guard", "")
	noteClaudeAskedNativeReason(perm, "..", "ambiguous labels")
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(note) {
		t.Fatalf("notice = %q, want the guard to leave it untouched", got)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	noteClaudeAskedNativeReason(perm, "ask-guard", "ambiguous labels")
	got, err = os.ReadFile(path)
	if err != nil || string(got) != "{" {
		t.Fatalf("corrupt notice = %q, want it left unread", got)
	}

	bundle := interactionBundle(t)
	if err := os.RemoveAll(filepath.Join(bundle, "perm", "req")); err != nil {
		t.Fatal(err)
	}
	asked := claudeAskedPath(filepath.Join(bundle, "perm"), "ask-native")
	if err := os.MkdirAll(filepath.Dir(asked), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(asked, note, 0o600); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"questions":[{"question":"Which colours?","header":"Colour","multiSelect":true,"options":[{"label":"Red","description":"warm"},{"label":"Blue","description":"cool"},{"label":"Red, Blue","description":"both"}]}]}`)
	ev := claudePermissionEvent{SessionID: hookSIDOwn, ToolName: "AskUserQuestion", ToolInput: raw}
	handled, serr := serveClaudeInteraction(bundle, ev, "ask-native", io.Discard, time.Second, time.Millisecond, time.Now, time.Sleep)
	if handled || serr != nil {
		t.Fatalf("native ask with no perm dir: handled=%v err=%v", handled, serr)
	}
	got, err = os.ReadFile(asked)
	if err != nil || strings.Contains(string(got), "native_reason") {
		t.Fatalf("notice = %s, want no stamp when the perm dir cannot be read", got)
	}
}

func previewOf(model claudeInteractionModel) string {
	if len(model.Questions) == 0 || len(model.Questions[0].Options) == 0 {
		return ""
	}
	return model.Questions[0].Options[0].Preview
}

func stoodPreview(stood claudeStandingQuestion) string {
	if len(stood.Questions) == 0 || len(stood.Questions[0].Options) == 0 {
		return ""
	}
	return stood.Questions[0].Options[0].Preview
}

func previewAsk(t *testing.T, preview string, textN, descN, nQ, nOpt int) []byte {
	t.Helper()
	questions := make([]any, nQ)
	for i := 0; i < nQ; i++ {
		opts := make([]any, nOpt)
		for j := 0; j < nOpt; j++ {
			opts[j] = map[string]any{
				"label":       string(rune('A' + j)),
				"description": strings.Repeat("d", descN),
				"preview":     preview,
			}
		}
		text := strings.Repeat("q", textN)
		if nQ > 1 && textN > 0 {
			mark := strconv.Itoa(i + 1)
			if len(mark) >= textN {
				text = mark
			} else {
				text = mark + strings.Repeat("q", textN-len(mark))
			}
		}
		questions[i] = map[string]any{
			"question":    text,
			"header":      "H",
			"options":     opts,
			"multiSelect": false,
		}
	}
	b, err := json.Marshal(map[string]any{"questions": questions})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestQuestionCardQ2AfterKey(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, q1Pane, q2Pane)
	ep := contMintQuestion(t, perm)
	a.poll()
	if got := a.attn[n.ID]; got != "question" {
		t.Fatalf("attention before the key = %q, want question for Q1", got)
	}
	rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch)
	if rec.Code != 200 {
		t.Fatalf("key on Q1: %d %s", rec.Code, rec.Body.String())
	}
	a.poll()
	if got := a.attn[n.ID]; got != "question" {
		t.Fatalf("attention = %q, want question; after a key answer to Q1 the next poll must raise question for Q2", got)
	}
	body := chatBody(t, a, n.ID)
	if body["perm_dialog_id"] == ep.Epoch || body["perm_dialog_id"] == "" || body["perm_dialog_id"] == nil {
		t.Fatalf("perm_dialog_id = %v, want a new dialog id for Q2", body["perm_dialog_id"])
	}
	raw, ok := body["perm_options"].([]any)
	if !ok || len(raw) != 4 {
		t.Fatalf("perm_options = %#v, want Q2's four options", body["perm_options"])
	}
	names := make([]string, 0, 4)
	for i, item := range raw {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		names = append(names, name)
		if m["key"] != []string{"1", "2", "3", "4"}[i] {
			t.Errorf("key = %v, want %d", m["key"], i+1)
		}
	}
	if strings.Contains(names[0], "Teal") || !strings.Contains(names[0], "Small") || !strings.Contains(names[1], "Large") {
		t.Fatalf("perm_options = %v, want Q2's Small and Large, not Q1", names)
	}
	q, ok := body["perm_question"].(map[string]any)
	if !ok || q["text"] != "Which size should the sample box use for the second test run?" {
		t.Fatalf("perm_question = %#v, want Q2", body["perm_question"])
	}
	headers, _ := q["headers"].([]any)
	if len(headers) != 2 {
		t.Fatalf("headers = %#v, want Colour answered", q["headers"])
	}
	colour, _ := headers[0].(map[string]any)
	if colour["name"] != "Colour" || colour["answered"] != true {
		t.Fatalf("first header = %#v, want Colour answered", colour)
	}
}
