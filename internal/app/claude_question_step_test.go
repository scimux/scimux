package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
)

// Synthetic review step after two answers. Invented sizes and colours only.
const reviewPane = `Questions: Size (answered), Colour (answered)
Review your answers
> Which size should the sample box use?
→ Small (Recommended)
> Which colours may the sample box use?
→ Red
y. Submit answers
n. Cancel
Enter y/n:`

// TestQuestionReviewStepCard: a question epoch whose pane is the review step
// shows the lettered y/n options and the review text as the question.
func TestQuestionReviewStepCard(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, reviewPane, reviewPane)
	contMintQuestion(t, perm)
	a.poll()
	body := chatBody(t, a, n.ID)
	if got := optionKeys(t, body); !contNamesEqual(got, []string{"y", "n"}) {
		t.Fatalf("perm_options keys = %v, want y and n", got)
	}
	if got := contOptionNames(t, body); !contNamesEqual(got, []string{"Submit answers", "Cancel"}) {
		t.Fatalf("perm_options names = %v", got)
	}
	q, ok := body["perm_question"].(map[string]any)
	if !ok {
		t.Fatalf("perm_question = %#v, want the review", body["perm_question"])
	}
	want := "Review your answers\nWhich size should the sample box use? → Small (Recommended)\nWhich colours may the sample box use? → Red"
	if q["text"] != want {
		t.Fatalf("perm_question.text = %q, want %q", q["text"], want)
	}
	headers, _ := q["headers"].([]any)
	if len(headers) != 2 {
		t.Fatalf("headers = %#v, want Size and Colour", q["headers"])
	}
	if first, _ := headers[0].(map[string]any); first["name"] != "Size" || first["answered"] != true {
		t.Fatalf("first header = %#v, want Size answered", first)
	}
}

// TestQuestionReviewStepContinues: after Q2's key the review step is still a
// question. The continued epoch is corroborated by the lettered y/n menu, and
// the y key clears it because the pane then shows no menu.
func TestQuestionReviewStepContinues(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, q2Pane, reviewPane)
	ep := contMintQuestion(t, perm)
	a.poll()
	if got := a.attn[n.ID]; got != "question" {
		t.Fatalf("attention before the key = %q, want question for Q2", got)
	}
	if rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch); rec.Code != 200 {
		t.Fatalf("key on Q2: %d %s", rec.Code, rec.Body.String())
	}
	a.poll()
	if got := a.attn[n.ID]; got != "question" {
		t.Fatalf("attention = %q, want question on the review step", got)
	}
	body := chatBody(t, a, n.ID)
	dialog, _ := body["perm_dialog_id"].(string)
	if dialog == "" || dialog == ep.Epoch {
		t.Fatalf("perm_dialog_id = %v, want a continued dialog id", body["perm_dialog_id"])
	}
	if got := contOptionNames(t, body); !contNamesEqual(got, []string{"Submit answers", "Cancel"}) {
		t.Fatalf("perm_options names = %v", got)
	}
	// The fake returns captureAfterEnter for every capture once Enter was sent,
	// so the y step clears that state and gets a fresh enter signal first.
	contPane(f, reviewPane, contWorking)
	f.mu.Lock()
	f.enterSent, f.enterCh = false, nil
	f.mu.Unlock()
	if rec := httptestPostKey(t, a, n.ID, "y", dialog); rec.Code != 200 {
		t.Fatalf("key y on the review: %d %s", rec.Code, rec.Body.String())
	}
	a.poll()
	if got := a.attn[n.ID]; got != "" {
		t.Fatalf("attention = %q, want cleared after y; the pane shows no menu", got)
	}
}

// TestQuestionCardHarnessQ2AfterPreparedKey: a worker-owned native answer to
// Q1 goes through DeliverPermission. The next state must raise question for
// Q2 with a new dialog id, as the handleKey path does.
func TestQuestionCardHarnessQ2AfterPreparedKey(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, q1Pane, q2Pane)
	ep := contMintQuestion(t, perm)
	a.poll()
	h := testClaudeSessionHarness(a, n.ID)
	prepared, err := h.PreparePermission(context.Background(), sessionworker.PermissionDecision{RequestID: ep.Epoch, Key: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.DeliverPermission(context.Background(), prepared.Token); err != nil {
		t.Fatal(err)
	}
	a.poll()
	if got := a.attn[n.ID]; got != "question" {
		t.Fatalf("attention = %q, want question for Q2 after the harness key", got)
	}
	body := chatBody(t, a, n.ID)
	if id, _ := body["perm_dialog_id"].(string); id == "" || id == ep.Epoch {
		t.Fatalf("perm_dialog_id = %v, want a new id for Q2", body["perm_dialog_id"])
	}
}

// TestQuestionCardWorkerStateCarriesQuestion: the worker state built from the
// visible question dialog keeps perm_question through the chat response.
func TestQuestionCardWorkerStateCarriesQuestion(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, q2Pane, q2Pane)
	contMintQuestion(t, perm)
	a.poll()
	h := testClaudeSessionHarness(a, n.ID)
	state := h.State(context.Background())
	if state.Permission == nil || state.Permission.Question == nil {
		t.Fatalf("worker state permission = %#v, want the question", state.Permission)
	}
	resp := map[string]any{}
	a.claudeWorkerChatInto(resp, n, state, sessionlog.Segment{})
	raw, err := json.Marshal(resp["perm_question"])
	if err != nil {
		t.Fatal(err)
	}
	var q map[string]any
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatalf("perm_question = %s: %v", raw, err)
	}
	if q["text"] != "Which size should the sample box use for the second test run?" {
		t.Fatalf("perm_question = %s, want Q2", raw)
	}
	if opts, _ := q["options"].([]any); len(opts) != 4 {
		t.Fatalf("perm_question options = %v, want Q2's four", q["options"])
	}
}

// TestQuestionLetteredMenuWithoutReview: a question epoch whose lettered y/n
// menu is not a review step still gets the y/n options, with no question view.
func TestQuestionLetteredMenuWithoutReview(t *testing.T) {
	f, a, n, _ := contClaude(t)
	contPane(f, "Do you trust the sample folder?\ny. Yes, trust it\nn. No, exit\nEnter y/n:", "")
	opts, question := a.claudeDialogSurface(n, claudeVisibleDialog{DialogID: "epoch-lettered", Question: true})
	if len(opts) != 2 || opts[0].Key != "y" || opts[0].Name != "Yes, trust it" || opts[1].Key != "n" || opts[1].Name != "No, exit" {
		t.Fatalf("options = %#v, want y and n with their labels", opts)
	}
	if question != nil {
		t.Fatalf("question = %#v, want none outside a review step", question)
	}
}

// TestLetteredMenuStaysOffPermissionDialogs: a permission (non-question) epoch
// whose pane shows a lettered y/n menu closed by its Enter prompt gets no
// lettered perm_options and no question view. Lettered options are a question
// epoch's surface only.
func TestLetteredMenuStaysOffPermissionDialogs(t *testing.T) {
	f, a, n, _ := contClaude(t)
	contPane(f, "Allow the sample command to run?\ny. Yes, allow it\nn. No, deny it\nEnter y/n:", "")
	opts, question := a.claudeDialogSurface(n, claudeVisibleDialog{DialogID: "epoch-permission", Tool: "Bash"})
	if len(opts) != 0 {
		t.Fatalf("permission options = %#v, want none from a lettered menu", opts)
	}
	if question != nil {
		t.Fatalf("permission question = %#v, want none", question)
	}
}
