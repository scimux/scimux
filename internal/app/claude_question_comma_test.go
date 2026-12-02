package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// commaNoteRaw is a synthetic single-select question with one comma label.
const commaNoteRaw = `{"questions":[{"question":"Pick a note?","header":"Note","options":[{"label":"Alpha, beta","description":"joined"},{"label":"Gamma","description":"plain"}],"multiSelect":false}]}`

// commaNotePane is a synthetic AX menu for commaNoteRaw. It is not a copy of
// any live session.
const commaNotePane = "Pick a note?\n\n  1. Alpha, beta\n  2. Gamma\n  3. Other\n\nEnter selection [1-3], or Escape to cancel:"

// awaitPublishedAsk polls active.json until the helper publishes a request and
// returns its id once the standing record is also readable. The hook writes
// active.json before the standing record, so active.json alone is not enough.
// The helper returning first means it did not publish: on the base commit a
// comma label makes the ask native and the helper returns at once. The deadline
// is generous so slow CI is not mistaken for the native fallback.
func awaitPublishedAsk(t *testing.T, bundle string, done <-chan error, stdout *bytes.Buffer) string {
	t.Helper()
	active := filepath.Join(bundle, "perm", "interact", "active.json")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("helper returned before publishing: err=%v stdout=%q", err, stdout.String())
		default:
		}
		if b, err := os.ReadFile(active); err == nil {
			var doc struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(b, &doc) == nil && doc.ID != "" {
				if _, ok := readStandingQuestion(bundle, doc.ID); ok {
					return doc.ID
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("interaction request was not published")
	return ""
}

// TestCommaLabelHelperPublishesStructuredAsk: a single-select comma label on a
// capable bundle publishes the request, its standing record and active.json,
// and the helper keeps waiting instead of returning to the native path.
func TestCommaLabelHelperPublishesStructuredAsk(t *testing.T) {
	dir := interactionBundle(t)
	var stdout bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runClaudePermissionHook(dir, bytes.NewReader(permRequestJSON(map[string]any{
			"tool_name":  "AskUserQuestion",
			"tool_input": json.RawMessage(commaQuestionsRaw),
		})), &stdout, io.Discard, 2*time.Second, 5*time.Millisecond)
	}()
	id := awaitPublishedAsk(t, dir, done, &stdout)
	if _, err := os.Stat(filepath.Join(dir, "perm", "interact", "req", id+".json")); err != nil {
		t.Fatalf("request not written: %v", err)
	}
	st, ok := readStandingQuestion(dir, id)
	if !ok || st.Status != standingOutstanding || st.Tool != "AskUserQuestion" || len(st.Questions) != 3 {
		t.Fatalf("standing = %+v ok=%v", st, ok)
	}
	if last := st.Questions[2].Options[0].Label; last != "Keep, but mark stale (Recommended)" {
		t.Fatalf("standing label = %q", last)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("helper did not finish its budget")
	}
}

// TestCommaLabelReplyKeepsLabelsByteEqual: answering the three-question comma
// ask through the reply builder writes each chosen label byte-equal, comma
// included, and keeps the original questions in updatedInput.
func TestCommaLabelReplyKeepsLabelsByteEqual(t *testing.T) {
	model := mustClassify(t, "AskUserQuestion", []byte(commaQuestionsRaw))
	env := mustReply(t, model, claudeInteractionReply{Action: "answer", Answers: []claudeInteractionAnswer{
		{QuestionID: "q1", OptionIDs: []string{"q1o2"}},
		{QuestionID: "q2", OptionIDs: []string{"q2o1"}},
		{QuestionID: "q3", OptionIDs: []string{"q3o1"}},
	}})
	decoded := decodeReply(t, env.Stdout)
	updated := decoded.HookSpecificOutput.Decision.UpdatedInput
	assertAnswers(t, updated, map[string]string{
		"Pick a shade?":  "Dark",
		"Pick a digit?":  "One",
		"Pick a status?": "Keep, but mark stale (Recommended)",
	})
	var doc struct {
		Questions []json.RawMessage `json:"questions"`
	}
	if err := json.Unmarshal(updated, &doc); err != nil || len(doc.Questions) != 3 {
		t.Fatalf("original questions not kept: %s err=%v", updated, err)
	}
	if len(env.Audit.Selections) != 3 || env.Audit.Selections[2].Labels[0] != "Keep, but mark stale (Recommended)" {
		t.Fatalf("audit %+v", env.Audit.Selections)
	}
	forbiddenReplyKeys(t, env.Stdout)
}

// TestCommaLabelCardAnswerReachesHelperStdout: the card lists all three
// questions, a POST with three answers is accepted, and the helper's stdout
// carries all three chosen labels. The helper exits as soon as it emits, so the
// production answer budget costs no wall time.
func TestCommaLabelCardAnswerReachesHelperStdout(t *testing.T) {
	f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: axPermissionPane}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)

	var stdout bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runClaudePermissionHook(bundle, bytes.NewReader(permRequestJSON(map[string]any{
			"tool_name":  "AskUserQuestion",
			"tool_input": json.RawMessage(commaQuestionsRaw),
		})), &stdout, io.Discard, permHookDeadline, 5*time.Millisecond)
	}()
	id := awaitPublishedAsk(t, bundle, done, &stdout)
	// Attach only after publication: the worker harness snapshots state at attach.
	attachInteractionWorker(t, a, n)
	handler := newTestHandler(t, a)

	card, _ := chatJSON(t, handler, n.ID)["claude_interaction"].(map[string]any)
	questions, _ := card["questions"].([]any)
	if card["request_id"] != id || len(questions) != 3 {
		t.Fatalf("card = %#v", card)
	}
	last, _ := questions[2].(map[string]any)
	options, _ := last["options"].([]any)
	if first, _ := options[0].(map[string]any); first["label"] != "Keep, but mark stale (Recommended)" {
		t.Fatalf("card label = %#v", first)
	}

	answer := `{"request_id":"` + id + `","action":"answer","answers":[{"question_id":"q1","option_ids":["q1o1"]},{"question_id":"q2","option_ids":["q2o2"]},{"question_id":"q3","option_ids":["q3o1"]}]}`
	if rec := postInteraction(handler, n.ID, answer, true); rec.Code != http.StatusAccepted {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("helper did not emit an answer")
	}
	env := decodeReply(t, stdout.Bytes())
	assertAnswers(t, env.HookSpecificOutput.Decision.UpdatedInput, map[string]string{
		"Pick a shade?":  "Light",
		"Pick a digit?":  "Two",
		"Pick a status?": "Keep, but mark stale (Recommended)",
	})
}

// TestCommaLabelNativeBridgeAfterHelperExpiry guards the native bridge for a
// single-select comma label after helper expiry: it matches the visible AX
// menu and sends the key once. The standing question comes from
// setupStandingQuestion, which classifies the raw bytes, so this test is red
// on the base commit and green once the comma label is accepted.
func TestCommaLabelNativeBridgeAfterHelperExpiry(t *testing.T) {
	a, f, n, bundle, epoch := setupStandingQuestion(t, "q-comma-native", commaNotePane, []byte(commaNoteRaw))
	retireQuestionPayload(t, bundle, "req-letter")
	attachInteractionWorker(t, a, n)
	handler := newTestHandler(t, a)

	first := postInteraction(handler, n.ID, nativeBody(epoch, "q1", "q1o1"), true)
	if first.Code != http.StatusAccepted {
		t.Fatalf("native = %d %s", first.Code, first.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil || result["delivery"] != "sent" {
		t.Fatalf("result = %#v err=%v", result, err)
	}
	if tails := keyTails(f); len(tails) != 1 || len(tails[0]) != 2 || tails[0][0] != "1" || tails[0][1] != "Enter" {
		t.Fatalf("keys = %#v", tails)
	}
	second := postInteraction(handler, n.ID, nativeBody(epoch, "q1", "q1o2"), true)
	if second.Code != http.StatusConflict || len(keyTails(f)) != 1 {
		t.Fatalf("second = %d keys=%#v %s", second.Code, keyTails(f), second.Body.String())
	}
}
