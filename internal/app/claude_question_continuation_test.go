package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionworker"
)

// Synthetic panes for Q2 continuation. Invented question text only.

const (
	contFirstPart = `Questions: Colour, Size
What colour?

  1. Teal
  2. Amber
  3. Other
  4. Chat about this

Escape to cancel`

	contSecondPart = `Questions: Colour (answered), Size
What size?

  1. Small
  2. Large
  3. Other
  4. Chat about this

Escape to cancel`

	contFreeText = `Type a colour in your own words.

Escape to cancel`

	contWorking = `Working on the palette.
esc to interrupt`

	contProse = `Notes mention esc to cancel before any menu.
1. first idea
2. second idea
esc to interrupt`
)

func contClaude(t *testing.T) (*fakeTmux, *app, *Node, string) {
	t.Helper()
	f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
	n.AXScreenReader = true
	return f, a, n, filepath.Join(bundle, "perm")
}

func contPane(f *fakeTmux, capture, after string) {
	f.mu.Lock()
	f.capture, f.captureAfterEnter, f.captureErr = capture, after, false
	f.mu.Unlock()
}

func contAsk(t *testing.T, perm, id, tool, session string) {
	t.Helper()
	contAskAt(t, perm, id, tool, session, time.Now())
}

func contAskAt(t *testing.T, perm, id, tool, session string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(perm, claudeAskedDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	note := claudeAskedNotice{At: at.UTC().Format(time.RFC3339Nano), Session: session, Tool: tool, Digest: "cont-" + id}
	if err := writeClaudePermFile(claudeAskedPath(perm, id), note); err != nil {
		t.Fatal(err)
	}
}

func contEpochMap(t *testing.T, perm string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(claudeVisibleEpochPath(perm))
	if err != nil {
		t.Fatalf("visible.json missing; Q2 must keep a continued epoch while the asked notice stands: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["continued"] != true {
		t.Fatalf("visible.json epoch %v is not continued", raw["epoch"])
	}
	return raw
}

func contOptionNames(t *testing.T, body map[string]any) []string {
	t.Helper()
	raw, ok := body["perm_options"].([]any)
	if !ok {
		t.Fatalf("perm_options = %#v", body["perm_options"])
	}
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		names = append(names, name)
	}
	return names
}

func contNamesEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

var contPartTwo = []string{"Small", "Large", "Other", "Chat about this"}

func contMintQuestion(t *testing.T, perm string) claudeVisibleEpoch {
	t.Helper()
	contAsk(t, perm, "ask-colour", "AskUserQuestion", hookSIDOwn)
	ep, err := mintClaudeVisibleEpochLabeled(perm, hookSIDOwn, "Colour", "")
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

func epochGone(t *testing.T, perm string) {
	t.Helper()
	if _, err := os.Stat(claudeVisibleEpochPath(perm)); !os.IsNotExist(err) {
		t.Fatalf("visible.json = %v, want gone", err)
	}
}

func TestQuestionCardQ2AnswerHidesContinuedEpoch(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, contSecondPart, contWorking)
	ep := contMintQuestion(t, perm)
	rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch)
	if rec.Code != 200 {
		t.Fatalf("key on Q2: %d %s", rec.Code, rec.Body.String())
	}
	raw := contEpochMap(t, perm)
	a.poll()
	if got := a.attn[n.ID]; got != "" {
		t.Fatalf("attention = %q, want none while Q2's pane has no menu", got)
	}
	if id, ok := chatBody(t, a, n.ID)["perm_dialog_id"]; ok {
		t.Fatalf("perm_dialog_id = %v, want the continued epoch hidden", id)
	}
	if err := os.Remove(claudeAskedPath(perm, "ask-colour")); err != nil {
		t.Fatal(err)
	}
	a.poll()
	if got := a.attn[n.ID]; got != "" {
		t.Fatalf("attention after the ask ended = %q, want none", got)
	}
	epochGone(t, perm)
	if id, ok := chatBody(t, a, n.ID)["perm_dialog_id"]; ok {
		t.Fatalf("perm_dialog_id = %v after the asked notice was retired", id)
	}
	if raw["epoch"] == ep.Epoch {
		t.Fatal("continued epoch reused the answered id")
	}
}

func TestQuestionCardDoesNotContinue(t *testing.T) {
	if (&app{}).retireClaudeVisibleDialog(nil, "epoch") {
		t.Fatal("nil node retired an epoch")
	}
	bare := &app{}
	node := &Node{ID: "x", Agent: "claude"}
	if bare.retireClaudeVisibleDialog(node, "epoch-x") {
		t.Fatal("non-strict node retired an epoch")
	}
	if bare.retireClaudeVisibleDialog(node, "") {
		t.Fatal("empty epoch retired")
	}

	f, a, n, perm := contClaude(t)
	contPane(f, contFirstPart, "")
	contAsk(t, perm, "ask-live", "AskUserQuestion", hookSIDOwn)
	ep, err := mintClaudeVisibleEpochLabeled(perm, hookSIDOwn, "Colour", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.retireClaudeVisibleDialog(n, "not-the-epoch") {
		t.Fatal("mismatched epoch retired the current dialog")
	}
	if _, err := os.Stat(claudeVisibleEpochPath(perm)); err != nil {
		t.Fatalf("visible.json after a mismatched epoch: %v", err)
	}
	stale := httptestPostKey(t, a, n.ID, "1", "not-the-epoch")
	if stale.Code != http.StatusConflict {
		t.Fatalf("key for an epoch that is not current = %d, want 409", stale.Code)
	}
	if _, err := os.Stat(claudeVisibleEpochPath(perm)); err != nil {
		t.Fatalf("visible.json after a stale key: %v", err)
	}
	clearClaudeVisibleEpoch(perm)
	if a.retireClaudeVisibleDialog(n, ep.Epoch) {
		t.Fatal("missing epoch file retired")
	}

	cases := []struct {
		name, epoch, hint, askID, askTool string
	}{
		{"exit plan", "epoch-exitplan", "ExitPlanMode", "ask-plan", "ExitPlanMode"},
		{"bash only", "epoch-askbash", "AskUserQuestion", "ask-bash", "Bash"},
		{"edit", "epoch-edit", "Edit", "ask-edit", "Edit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, a, n, perm := contClaude(t)
			contPane(f, contFirstPart, "")
			contAsk(t, perm, tc.askID, tc.askTool, hookSIDOwn)
			if err := writeClaudePermFile(claudeVisibleEpochPath(perm), map[string]any{
				"epoch": tc.epoch, "session": hookSIDOwn, "hint_tool": tc.hint,
			}); err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			a.attn[n.ID] = "question"
			a.mu.Unlock()
			rec := httptestPostKey(t, a, n.ID, "1", tc.epoch)
			if rec.Code != 200 {
				t.Fatalf("key: %d %s", rec.Code, rec.Body.String())
			}
			epochGone(t, perm)
			if got := a.attn[n.ID]; got != "" {
				t.Fatalf("attention = %q, want cleared", got)
			}
		})
	}

	t.Run("no ask", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contFirstPart, "")
		if err := writeClaudePermFile(claudeVisibleEpochPath(perm), map[string]any{
			"epoch": "epoch-noask", "session": hookSIDOwn, "hint_tool": "AskUserQuestion",
		}); err != nil {
			t.Fatal(err)
		}
		rec := httptestPostKey(t, a, n.ID, "1", "epoch-noask")
		if rec.Code != http.StatusConflict {
			t.Fatalf("key with no standing ask = %d, want 409", rec.Code)
		}
		epochGone(t, perm)
	})

	t.Run("structured interaction", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contFirstPart, "")
		ep := contMintQuestion(t, perm)
		publishSyntheticInteraction(t, filepath.Dir(perm), "req-fruit", "AskUserQuestion", letterQuestionRaw(), hookSIDOwn)
		rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch)
		if rec.Code != http.StatusConflict {
			t.Fatalf("key while a structured interaction owns the ask = %d %s, want 409", rec.Code, rec.Body.String())
		}
		got, readErr := os.ReadFile(claudeVisibleEpochPath(perm))
		if readErr != nil || !jsonContainsEpoch(got, ep.Epoch) {
			t.Fatalf("visible.json = %s err=%v, want the original epoch left in place", got, readErr)
		}
	})

	t.Run("standing question", func(t *testing.T) {
		a, _, n, bundle, epoch := setupStandingQuestion(t, "q-stand", "", nil)
		retireQuestionPayload(t, bundle, "req-letter")
		rec := httptestPostKey(t, a, n.ID, "1", epoch)
		if rec.Code != 200 {
			t.Fatalf("key while a standing question exists: %d %s", rec.Code, rec.Body.String())
		}
		epochGone(t, filepath.Join(bundle, "perm"))
	})

	t.Run("successor id error", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contFirstPart, "")
		ep := contMintQuestion(t, perm)
		prev := claudeContinuedEpochID
		claudeContinuedEpochID = func() (string, error) { return "", errors.New("forced id error") }
		t.Cleanup(func() { claudeContinuedEpochID = prev })
		rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch)
		if rec.Code != 200 {
			t.Fatalf("key: %d %s", rec.Code, rec.Body.String())
		}
		epochGone(t, perm)
	})

	t.Run("write error", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contFirstPart, "")
		ep := contMintQuestion(t, perm)
		if err := os.Mkdir(claudeVisibleEpochPath(perm)+".tmp", 0o700); err != nil {
			t.Fatal(err)
		}
		rec := httptestPostKey(t, a, n.ID, "1", ep.Epoch)
		if rec.Code != 200 {
			t.Fatalf("key: %d %s", rec.Code, rec.Body.String())
		}
		epochGone(t, perm)
	})
}

func jsonContainsEpoch(raw []byte, epoch string) bool {
	var doc map[string]any
	return json.Unmarshal(raw, &doc) == nil && doc["epoch"] == epoch
}

func TestContinueClaudeQuestionOnKeyBlockedByStructuredInteraction(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contPane(f, contFirstPart, "")
	ep := contMintQuestion(t, perm)
	if a.continueClaudeQuestionOnKey(nil, ep.Epoch) {
		t.Fatal("nil node continued an epoch")
	}
	if a.continueClaudeQuestionOnKey(n, "") {
		t.Fatal("empty epoch continued")
	}
	before, err := os.ReadFile(claudeVisibleEpochPath(perm))
	if err != nil {
		t.Fatal(err)
	}
	if !jsonContainsEpoch(before, ep.Epoch) {
		t.Fatalf("visible.json = %s, want the minted epoch", before)
	}
	publishSyntheticInteraction(t, filepath.Dir(perm), "req-fruit", "AskUserQuestion", letterQuestionRaw(), hookSIDOwn)
	standing, err := interactionChild(filepath.Dir(perm), "standing")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(standing); err != nil {
		t.Fatal(err)
	}
	outstanding, explicit := standingQuestionsForSession(filepath.Dir(perm), hookSIDOwn)
	if len(outstanding) != 0 || len(explicit) != 0 {
		t.Fatalf("standing = %d outstanding %d explicit, want none so only the interaction block can refuse", len(outstanding), len(explicit))
	}
	if a.continueClaudeQuestionOnKey(n, ep.Epoch) {
		t.Fatal("structured interaction continued the epoch")
	}
	after, err := os.ReadFile(claudeVisibleEpochPath(perm))
	if err != nil || string(after) != string(before) {
		t.Fatalf("visible.json = %s, want the original epoch untouched", after)
	}
}

func TestQuestionCardOtherRetireCallersClear(t *testing.T) {
	t.Run("worker harness continues", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contFirstPart, contSecondPart)
		ep := contMintQuestion(t, perm)
		h := testClaudeSessionHarness(a, n.ID)
		prepared, err := h.PreparePermission(context.Background(), sessionworker.PermissionDecision{RequestID: ep.Epoch, Key: "1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.DeliverPermission(context.Background(), prepared.Token); err != nil {
			t.Fatal(err)
		}
		// The plain native key continues the ask exactly like handleKey: Q2 is
		// still shown, so the epoch is a successor, not a clear.
		contEpochMap(t, perm)
	})

	t.Run("structured native bridge", func(t *testing.T) {
		a, _, n, bundle, epoch := setupStandingQuestion(t, "q-bridge", "", nil)
		retireQuestionPayload(t, bundle, "req-letter")
		attachInteractionWorker(t, a, n)
		rec := postInteraction(newTestHandler(t, a), n.ID, nativeBody(epoch, "q1", "q1o1"), true)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("native = %d %s", rec.Code, rec.Body.String())
		}
		epochGone(t, filepath.Join(bundle, "perm"))
	})
}

func TestQuestionCardContinuedEpochNeedsPane(t *testing.T) {
	f, a, n, perm := contClaude(t)
	contAsk(t, perm, "ask-size", "AskUserQuestion", hookSIDOwn)
	if err := writeClaudePermFile(claudeVisibleEpochPath(perm), map[string]any{
		"epoch": "cont-epoch-1", "session": hookSIDOwn, "hint_tool": "AskUserQuestion", "continued": true,
	}); err != nil {
		t.Fatal(err)
	}
	partTwo := func(t *testing.T) {
		t.Helper()
		a.poll()
		if got := a.attn[n.ID]; got != "question" {
			t.Fatalf("attention = %q, want question", got)
		}
		body := chatBody(t, a, n.ID)
		if got := contOptionNames(t, body); !contNamesEqual(got, contPartTwo) {
			t.Fatalf("options = %v, want %v", got, contPartTwo)
		}
	}
	quiet := func(t *testing.T) {
		t.Helper()
		a.poll()
		if got := a.attn[n.ID]; got != "" {
			t.Fatalf("attention = %q, want none; a continued epoch over a working pane must stay hidden", got)
		}
		if id, ok := chatBody(t, a, n.ID)["perm_dialog_id"]; ok {
			t.Fatalf("perm_dialog_id = %v, want the continued epoch hidden", id)
		}
		if _, err := os.Stat(claudeVisibleEpochPath(perm)); err != nil {
			t.Fatalf("visible.json = %v; a continued epoch stays until its ask ends", err)
		}
	}
	t.Run("numbered", func(t *testing.T) {
		contPane(f, contSecondPart, "")
		partTwo(t)
	})
	t.Run("free text", func(t *testing.T) {
		contPane(f, contFreeText, "")
		a.poll()
		if got := a.attn[n.ID]; got != "question" {
			t.Fatalf("attention = %q, want question for a cancel anchor without the working footer", got)
		}
		body := chatBody(t, a, n.ID)
		if body["perm_manual"] != true {
			t.Fatalf("perm_manual = %v, want true", body["perm_manual"])
		}
		if _, ok := body["perm_options"]; ok {
			t.Fatalf("free-text dialog published options %#v", body["perm_options"])
		}
	})
	t.Run("working", func(t *testing.T) {
		contPane(f, contWorking, "")
		quiet(t)
	})
	t.Run("prose", func(t *testing.T) {
		contPane(f, contProse, "")
		quiet(t)
	})
	t.Run("capture error", func(t *testing.T) {
		f.mu.Lock()
		f.captureErr = true
		f.mu.Unlock()
		if got := a.claudeVisibleDialog(n).DialogID; got != "" {
			t.Fatalf("continued epoch stayed visible as %q after capture failed", got)
		}
		if _, err := os.Stat(claudeVisibleEpochPath(perm)); err != nil {
			t.Fatalf("visible.json = %v after a failed capture", err)
		}
	})
	t.Run("notification replaces", func(t *testing.T) {
		_, a, n, perm := contClaude(t)
		contAsk(t, perm, "ask-size", "AskUserQuestion", hookSIDOwn)
		if err := writeClaudePermFile(claudeVisibleEpochPath(perm), map[string]any{
			"epoch": "cont-epoch-9", "session": hookSIDOwn, "hint_tool": "AskUserQuestion", "continued": true,
		}); err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(claudeNotifyEvent{
			HookEventName: "Notification", NotificationType: "permission_prompt", SessionID: hookSIDOwn,
		})
		bundle := filepath.Dir(perm)
		if err := writeClaudeHookInboxFile(filepath.Join(bundle, "notify"), payload); err != nil {
			t.Fatal(err)
		}
		a.drainClaudeNotifyInbox(n.ID, filepath.Base(bundle))
		b, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatal(err)
		}
		if raw["epoch"] == "cont-epoch-9" || raw["continued"] == true {
			t.Fatalf("epoch after a later notification = %#v, want a fresh epoch that is not continued", raw)
		}
	})
	t.Run("original epoch ignores the pane", func(t *testing.T) {
		f, a, n, perm := contClaude(t)
		contPane(f, contWorking, "")
		ep := contMintQuestion(t, perm)
		body := chatBody(t, a, n.ID)
		if body["perm_dialog_id"] != ep.Epoch {
			t.Fatalf("perm_dialog_id = %v, want the original epoch %s even over a working pane", body["perm_dialog_id"], ep.Epoch)
		}
		if body["perm_manual"] != true {
			t.Fatalf("perm_manual = %v, want true", body["perm_manual"])
		}
	})
}

func TestStandingClaudeAskFor(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	match := func(t *testing.T, perm, session string) {
		t.Helper()
		if !standingClaudeAskFor(perm, session, "AskUserQuestion", now) {
			t.Fatal("a standing AskUserQuestion notice must match")
		}
	}
	t.Run("same session", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", hookSIDOwn, now)
		match(t, perm, hookSIDOwn)
	})
	t.Run("notice without session", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", "", now)
		match(t, perm, hookSIDOwn)
	})
	t.Run("empty session argument", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", hookSIDOwn, now)
		match(t, perm, "")
	})
	falseRow := func(t *testing.T, perm, session string) {
		t.Helper()
		if standingClaudeAskFor(perm, session, "AskUserQuestion", now) {
			t.Fatal("standingClaudeAskFor matched a notice it must ignore")
		}
	}
	t.Run("other tool", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "Bash", hookSIDOwn, now)
		falseRow(t, perm, hookSIDOwn)
	})
	t.Run("other session", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", hookSIDSuccessor, now)
		falseRow(t, perm, hookSIDOwn)
	})
	t.Run("answered", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", hookSIDOwn, now)
		markClaudeRequestAnswered(perm, "ask-1")
		falseRow(t, perm, hookSIDOwn)
	})
	t.Run("older than ttl", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "ask-1", "AskUserQuestion", hookSIDOwn, now.Add(-claudeAskedTTL-time.Minute))
		falseRow(t, perm, hookSIDOwn)
	})
	t.Run("missing asked dir", func(t *testing.T) {
		falseRow(t, filepath.Join(t.TempDir(), "perm"), hookSIDOwn)
	})
	t.Run("unsafe names", func(t *testing.T) {
		perm := filepath.Join(t.TempDir(), "perm")
		contAskAt(t, perm, "archive", "AskUserQuestion", hookSIDOwn, now)
		if err := os.WriteFile(filepath.Join(perm, claudeAskedDirName, "has..dot.json"), []byte(`{"tool":"AskUserQuestion","at":"2026-03-01T12:00:00Z","session":"`+hookSIDOwn+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		falseRow(t, perm, hookSIDOwn)
	})
}

func TestContinueClaudeVisibleEpoch(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 123, time.UTC)
	cur := claudeVisibleEpoch{Epoch: "epoch-old", Session: hookSIDOwn, Title: "Colour", HintTool: "AskUserQuestion", At: "old"}
	fresh := func(t *testing.T) string {
		t.Helper()
		perm := filepath.Join(t.TempDir(), "perm")
		if err := os.MkdirAll(perm, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := writeClaudePermFile(claudeVisibleEpochPath(perm), cur); err != nil {
			t.Fatal(err)
		}
		return perm
	}
	t.Run("writes a successor", func(t *testing.T) {
		perm := fresh(t)
		next, ok := continueClaudeVisibleEpoch(perm, cur, now)
		if !ok {
			t.Fatal("continueClaudeVisibleEpoch must write a successor epoch")
		}
		if next.Epoch == "" || next.Epoch == cur.Epoch || !next.Continued {
			t.Fatalf("successor = %#v, want a fresh continued id", next)
		}
		if next.Session != cur.Session || next.Title != cur.Title || next.HintTool != cur.HintTool {
			t.Fatalf("successor = %#v, want Session, Title and HintTool copied", next)
		}
		if next.At != now.UTC().Format(time.RFC3339Nano) {
			t.Fatalf("At = %q, want %q", next.At, now.UTC().Format(time.RFC3339Nano))
		}
		want, err := json.Marshal(next)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil || string(got) != string(want) {
			t.Fatalf("visible.json = %s, want %s", got, want)
		}
	})
	t.Run("id error leaves the file", func(t *testing.T) {
		perm := fresh(t)
		kept, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil {
			t.Fatal(err)
		}
		prev := claudeContinuedEpochID
		claudeContinuedEpochID = func() (string, error) { return "", errors.New("forced id error") }
		t.Cleanup(func() { claudeContinuedEpochID = prev })
		if _, ok := continueClaudeVisibleEpoch(perm, cur, now); ok {
			t.Fatal("id error wrote a successor")
		}
		after, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil || string(after) != string(kept) {
			t.Fatalf("visible.json changed on id error: %s", after)
		}
	})
	t.Run("write error leaves the file", func(t *testing.T) {
		perm := fresh(t)
		kept, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(claudeVisibleEpochPath(perm)+".tmp", 0o700); err != nil {
			t.Fatal(err)
		}
		if _, ok := continueClaudeVisibleEpoch(perm, cur, now); ok {
			t.Fatal("write error reported a successor")
		}
		after, err := os.ReadFile(claudeVisibleEpochPath(perm))
		if err != nil || string(after) != string(kept) {
			t.Fatalf("visible.json changed on write error: %s", after)
		}
	})
}

func TestClaudeContinuedDialogCorroborated(t *testing.T) {
	cases := []struct {
		name, pane string
		want       bool
	}{
		{"part 1", contFirstPart, true},
		{"part 2", contSecondPart, true},
		{"free text", contFreeText, true},
		{"working", contWorking, false},
		{"prose", contProse, false},
		{"empty", "", false},
		{"ax ask", axAskUserQuestionPane, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := claudeContinuedDialogCorroborated(tc.pane)
			if got == tc.want {
				return
			}
			if tc.want {
				t.Fatalf("claudeContinuedDialogCorroborated(%s) = false, want true", tc.name)
			}
			t.Fatalf("claudeContinuedDialogCorroborated(%s) = true, want false", tc.name)
		})
	}
}

func TestClaudeContinuedDialogVisibleNeedsServer(t *testing.T) {
	t.Run("missing server", func(t *testing.T) {
		n := &Node{ID: "n1", Agent: "claude"}
		if (&app{}).claudeContinuedDialogVisible(n) {
			t.Fatal("missing server corroborated a continued dialog")
		}
	})
	t.Run("numbered pane", func(t *testing.T) {
		f := &fakeTmux{capture: contSecondPart}
		a := newTestApp(t, f)
		n := &Node{ID: "n1", Agent: "claude"}
		a.byID[n.ID] = n
		if !a.claudeContinuedDialogVisible(n) {
			t.Fatal("a visible numbered dialog must corroborate a continued epoch")
		}
	})
}
