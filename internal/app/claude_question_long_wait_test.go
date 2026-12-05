package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
)

// Long-wait schedule expectations. The green commit must produce exactly these
// values from the helper loop; they are named here so the red commit compiles
// without the new production names.
const (
	longWaitPollFast    = permHookPollEvery
	longWaitPollSlow    = 250 * time.Millisecond
	longWaitFastFor     = 10 * time.Second
	longWaitPace        = time.Millisecond
	longWaitForceExpire = 100 * 365 * 24 * time.Hour
)

// longWait runs serveClaudeInteraction on a real goroutine with an injected
// clock and sleep. Each slept interval advances the fake clock, and deadlines
// come only from that clock, so a request with a 23-day budget costs no fake
// time. Each poll also pauses about a millisecond of real time so the test can
// act between polls; without the pause the helper would outrun the test.
type longWait struct {
	t      *testing.T
	bundle string
	id     string
	done   chan struct{}

	mu     sync.Mutex
	start  time.Time
	clock  time.Time
	sleeps []longWaitSleep

	stdout  bytes.Buffer
	handled bool
	err     error
}

type longWaitSleep struct {
	elapsed time.Duration // fake time since the helper started, before this sleep
	d       time.Duration
}

func startLongWait(t *testing.T, bundle, id, sid string, budget time.Duration) *longWait {
	t.Helper()
	now := time.Now().UTC()
	w := &longWait{t: t, bundle: bundle, id: id, done: make(chan struct{}), start: now, clock: now}
	ev := claudePermissionEvent{
		HookEventName: "PermissionRequest", SessionID: sid, ToolName: "AskUserQuestion",
		ToolInput: letterQuestionRaw(), PromptID: "prompt-1", PermissionMode: "default",
	}
	go func() {
		defer close(w.done)
		w.handled, w.err = serveClaudeInteraction(bundle, ev, id, &w.stdout, budget, longWaitPollFast, w.now, w.sleep)
	}()
	t.Cleanup(w.release)
	return w
}

func (w *longWait) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clock
}

func (w *longWait) sleep(d time.Duration) {
	w.mu.Lock()
	w.sleeps = append(w.sleeps, longWaitSleep{elapsed: w.clock.Sub(w.start), d: d})
	w.clock = w.clock.Add(d)
	w.mu.Unlock()
	time.Sleep(longWaitPace)
}

func (w *longWait) jump(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = w.clock.Add(d)
}

func (w *longWait) pollCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.sleeps)
}

func (w *longWait) snapshot() []longWaitSleep {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]longWaitSleep(nil), w.sleeps...)
}

// writeNotice writes the transcript notice that a settlement will retire.
func (w *longWait) writeNotice(session, digest string, at time.Time) {
	w.t.Helper()
	perm := filepath.Join(w.bundle, "perm")
	if err := os.MkdirAll(filepath.Join(perm, claudeAskedDirName), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := writeClaudePermFile(claudeAskedPath(perm, w.id), claudeAskedNotice{
		At: at.UTC().Format(time.RFC3339Nano), Session: session, Tool: "AskUserQuestion", Digest: digest,
	}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *longWait) waitPublished() {
	w.t.Helper()
	if got := awaitPublishedAsk(w.t, w.bundle, nil, new(bytes.Buffer)); got != w.id {
		w.t.Fatalf("published request %q, want %q", got, w.id)
	}
}

// waitMorePolls waits until the helper has polled n more times since the call.
func (w *longWait) waitMorePolls(n int) {
	w.t.Helper()
	target := w.pollCount() + n
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if w.pollCount() >= target {
			return
		}
		time.Sleep(time.Millisecond)
	}
	w.t.Fatalf("helper made fewer than %d polls after the settlement", n)
}

// stillRunning fails if the helper has already returned.
func (w *longWait) stillRunning() {
	w.t.Helper()
	select {
	case <-w.done:
		w.t.Fatal("helper returned although the settlement belonged to another session or digest")
	default:
	}
}

// finish waits up to 3 s of real time for the helper to return by its own
// accord. A helper still polling after that outlived the settlement it should
// have ended, and the fake clock cannot be what ends it.
func (w *longWait) finish() {
	w.t.Helper()
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		w.t.Fatalf("helper still polling 3 s after the settlement (%d fake polls)", w.pollCount())
	}
}

// assertSettled checks the outcome of a settlement that should end the helper:
// it returns handled with no stdout, and the expired marker exists.
func (w *longWait) assertSettled() {
	w.t.Helper()
	w.finish()
	if !w.handled || w.err != nil || w.stdout.Len() != 0 {
		w.t.Fatalf("settled helper handled=%v err=%v stdout=%q", w.handled, w.err, w.stdout.String())
	}
	if !interactionFileExists(w.bundle, "expired", w.id) {
		w.t.Fatal("settlement did not expire the active request")
	}
}

// release ends a helper the test left running by moving its clock past every
// deadline. It runs in cleanup, so no goroutine outlives the test.
func (w *longWait) release() {
	w.jump(longWaitForceExpire)
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
	}
}

// T1: the registration is 2,000,000 s and the helper budget and answer window
// follow from it. The settings file carries the same value as a field.
func TestLongWaitRegistrationAndDeadlines(t *testing.T) {
	if interactionHookTimeoutSec != 2000000 {
		t.Fatalf("registration = %d s, want 2000000", interactionHookTimeoutSec)
	}
	if int64(interactionHookTimeoutSec)*1000 >= 1<<31 {
		t.Fatal("registration in milliseconds reaches the 2^31 hook limit")
	}
	if interactionHelperDeadline != time.Duration(interactionHookTimeoutSec-30)*time.Second {
		t.Fatalf("helper deadline = %s, want registration minus 30 s", interactionHelperDeadline)
	}
	if interactionRejectMargin != 15*time.Second || interactionAnswerWindow != interactionHelperDeadline-interactionRejectMargin {
		t.Fatalf("margin=%s window=%s helper=%s", interactionRejectMargin, interactionAnswerWindow, interactionHelperDeadline)
	}
	a := newTestApp(t, &fakeTmux{})
	n := seedOwnedClaude(t, a, "n-long", hookSIDOwn, "")
	_, settingsPath, err := a.prepareClaudeHookBundle(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Timeout int `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(mustRead(t, settingsPath), &doc) != nil {
		t.Fatal("settings are not JSON")
	}
	perm := doc.Hooks["PermissionRequest"]
	if len(perm) != 1 || len(perm[0].Hooks) != 1 || perm[0].Hooks[0].Timeout != interactionHookTimeoutSec {
		t.Fatalf("PermissionRequest timeout = %+v, want %d", perm, interactionHookTimeoutSec)
	}
}

// T6: the helper polls every 25 ms for the first 10 s of fake time, then every
// 250 ms, and the schedule comes from the injected clock and sleep.
func TestLongWaitPollBackoff(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-long", hookSIDOwn, 12*time.Second)
	w.finish()
	if !w.handled || w.err != nil || w.stdout.Len() != 0 {
		t.Fatalf("deadline return handled=%v err=%v stdout=%q", w.handled, w.err, w.stdout.String())
	}
	slow := 0
	for i, s := range w.snapshot() {
		want := longWaitPollFast
		if s.elapsed >= longWaitFastFor {
			want = longWaitPollSlow
			slow++
		}
		if s.d != want {
			t.Fatalf("poll %d at elapsed %s slept %s, want %s", i, s.elapsed, s.d, want)
		}
	}
	if slow == 0 {
		t.Fatal("no slow polls after 10 s of waiting")
	}
}

// T5: a card answer at At + 1 h is accepted and the helper emits it.
func TestLongWaitCardAnswerAfterAnHourIsServed(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	w.jump(time.Hour)
	var events []sessionlog.Event
	receipt, err := submitClaudeInteraction(dir, sampleCaller(dir), "req-letter", letterReply(), w.now(), recordingAudit(t, &events))
	if err != nil || receipt.Status != "accepted" {
		t.Fatalf("card answer at +1 h: receipt=%+v err=%v", receipt, err)
	}
	w.finish()
	env, err := buildClaudeInteractionReply(mustClassify(t, "AskUserQuestion", letterQuestionRaw()), letterReply())
	if err != nil {
		t.Fatal(err)
	}
	if !w.handled || w.err != nil || w.stdout.String() != string(env.Stdout) {
		t.Fatalf("helper handled=%v err=%v stdout=%q", w.handled, w.err, w.stdout.String())
	}
}

// T7: a transcript that retires the asked notice ends the helper. Both real
// retire paths call noteStandingExternal; each must expire the active request.
func TestLongWaitOldestNoticeRetireExpiresActiveRequest(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	now := time.Now()
	w.writeNotice(hookSIDOwn, mustClassify(t, "AskUserQuestion", letterQuestionRaw()).Digest[:16], now.Add(-time.Second))
	if !retireOldestAskedNotice(filepath.Join(dir, "perm"), now, now) {
		t.Fatal("transcript did not retire the notice")
	}
	w.assertSettled()
	if st, ok := readStandingQuestion(dir, "req-letter"); !ok || st.Status != standingExternal {
		t.Fatalf("standing status = %+v ok=%v, want external", st, ok)
	}
}

func TestLongWaitDigestMatchedRetireExpiresActiveRequest(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	now := time.Now()
	digest := mustClassify(t, "AskUserQuestion", letterQuestionRaw()).Digest[:16]
	w.writeNotice(hookSIDOwn, digest, now.Add(-time.Second))
	seen := []toolEvidence{{ID: "tool-letter", Tool: "AskUserQuestion", Digest: digest, At: now.Add(time.Second)}}
	if n := retireAskedByToolEvidence(filepath.Join(dir, "perm"), seen, now); n != 1 {
		t.Fatalf("digest-matched retire = %d, want 1", n)
	}
	w.assertSettled()
}

// Guard: a settlement for another session or a non-matching digest must leave
// the helper running. The helper's own request is untouched.
func TestLongWaitForeignSettlementLeavesHelperRunning(t *testing.T) {
	letter := mustClassify(t, "AskUserQuestion", letterQuestionRaw()).Digest[:16]
	cases := []struct {
		name   string
		settle func(w *longWait, now time.Time)
	}{
		{"other session notice", func(w *longWait, now time.Time) {
			w.writeNotice("other-session", letter, now.Add(-time.Second))
			retireOldestAskedNotice(filepath.Join(w.bundle, "perm"), now, now)
		}},
		{"non-matching digest", func(w *longWait, now time.Time) {
			w.writeNotice(hookSIDOwn, "0000000000000000", now.Add(-time.Second))
			retireOldestAskedNotice(filepath.Join(w.bundle, "perm"), now, now)
		}},
		{"other session invalidation", func(w *longWait, _ time.Time) {
			invalidateStandingSession(filepath.Join(w.bundle, "perm"), "other-session", "session")
		}},
		{"older standing record of the same session", func(w *longWait, now time.Time) {
			older := claudeStandingQuestion{ID: "req-older", SessionID: hookSIDOwn, Tool: "AskUserQuestion", Digest: strings.Repeat("a", 64), Status: standingOutstanding}
			if err := writeClaudePermFile(filepath.Join(w.bundle, "perm", "interact", "standing", "req-older.json"), older); err != nil {
				w.t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(w.bundle, "perm", claudeAskedDirName), 0o700); err != nil {
				w.t.Fatal(err)
			}
			notice := claudeAskedNotice{At: now.Add(-time.Second).UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: "AskUserQuestion", Digest: strings.Repeat("a", 16)}
			if err := writeClaudePermFile(claudeAskedPath(filepath.Join(w.bundle, "perm"), "req-older"), notice); err != nil {
				w.t.Fatal(err)
			}
			retireOldestAskedNotice(filepath.Join(w.bundle, "perm"), now, now)
			if st, _ := readStandingQuestion(w.bundle, "req-older"); st.Status != standingExternal {
				w.t.Fatalf("req-older status = %q, want external", st.Status)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := interactionBundle(t)
			w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
			w.waitPublished()
			// active.json and the standing record become readable before
			// publishInteractionRequest returns. Its first injected sleep occurs
			// only after writeStandingQuestion has invalidated prior records, so
			// wait through that existing poll seam before adding a foreign one.
			w.waitMorePolls(1)
			tc.settle(w, time.Now())
			w.waitMorePolls(20)
			w.stillRunning()
			if interactionFileExists(dir, "expired", "req-letter") {
				t.Fatal("foreign settlement expired the helper's request")
			}
		})
	}
}

// T8: session invalidation (the SessionStart and interrupt-reset path) expires
// the active request.
func TestLongWaitSessionInvalidationExpiresActiveRequest(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	invalidateStandingSession(filepath.Join(dir, "perm"), hookSIDOwn, "session")
	w.assertSettled()
}

// T9: the real interrupt path (Escape, then the turn reset) ends the helper.
func TestLongWaitInterruptSettlementEndsHelper(t *testing.T) {
	a, _, n, bundle, _ := setupStandingQuestion(t, "n-long-int", "", nil)
	w := startLongWait(t, bundle, "req-letter", n.SessionID, interactionHelperDeadline)
	w.waitPublished()
	if _, err := testClaudeSessionHarness(a, n.ID).Interrupt(context.Background()); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	w.assertSettled()
}

// Guard for T9: a card cancel still makes the helper emit its own deny with
// interrupt, unchanged by the new settlement.
func TestLongWaitCardCancelStillEmitsInterruptFromHelper(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	var events []sessionlog.Event
	if _, err := submitClaudeInteraction(dir, sampleCaller(dir), "req-letter", claudeInteractionReply{Action: "cancel"}, w.now(), recordingAudit(t, &events)); err != nil {
		t.Fatal(err)
	}
	w.finish()
	out := w.stdout.String()
	if !w.handled || w.err != nil || !strings.Contains(out, `"behavior":"deny"`) || !strings.Contains(out, `"interrupt":true`) {
		t.Fatalf("cancel handled=%v err=%v stdout=%q", w.handled, w.err, out)
	}
}

// T10: once a settlement expired the request, a card answer is refused before
// any audit record, nothing is recorded, and the helper prints nothing.
func TestLongWaitSettledRequestRefusesCardAnswer(t *testing.T) {
	dir := interactionBundle(t)
	w := startLongWait(t, dir, "req-letter", hookSIDOwn, interactionHelperDeadline)
	w.waitPublished()
	invalidateStandingSession(filepath.Join(dir, "perm"), hookSIDOwn, "session")
	var events []sessionlog.Event
	_, err := submitClaudeInteraction(dir, sampleCaller(dir), "req-letter", letterReply(), w.now(), recordingAudit(t, &events))
	if !errors.Is(err, errInteractionConflict) || len(events) != 0 {
		t.Fatalf("card answer after settlement: err=%v audited=%d", err, len(events))
	}
	if interactionFileExists(dir, "recorded", "req-letter") || fileExists(filepath.Join(dir, "perm", "interact", "ans", "req-letter.json")) {
		t.Fatal("refused card answer was recorded")
	}
	w.assertSettled()
}

// Session invalidation expires nothing when no request is active or its record is
// unreadable; an empty session or a session-less request matches any session.
func TestLongWaitSettlementMatchTable(t *testing.T) {
	model := mustClassify(t, "AskUserQuestion", letterQuestionRaw())
	cases := []struct {
		name, reqSID, session, damage string
		none, want                    bool
	}{
		{name: "no active request", none: true},
		{name: "empty session expires any request", reqSID: "s-owner", want: true},
		{name: "session-less request expires for any session", session: "s1", want: true},
		{name: "missing request record", reqSID: "s-owner", damage: "missing"},
		{name: "corrupt request record", reqSID: "s-owner", damage: "corrupt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := interactionBundle(t)
			perm := filepath.Join(dir, "perm")
			req := filepath.Join(perm, "interact", "req", "req-table.json")
			if !c.none {
				if err := publishInteractionRequest(dir, claudePermissionEvent{SessionID: c.reqSID, ToolName: "AskUserQuestion"}, "req-table", model, time.Now(), time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			switch c.damage {
			case "missing":
				if err := os.Remove(req); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(req, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			invalidateStandingSession(perm, c.session, "session")
			expireClaudeInteractionSession(dir, "s1")
			wantMarkers := map[bool]int{false: 0, true: 1}[c.want]
			if n, _ := os.ReadDir(filepath.Join(perm, "interact", "expired")); len(n) != wantMarkers {
				t.Fatalf("expired markers = %d, want %d", len(n), wantMarkers)
			}
			if _, active := readInteractionActive(dir); !c.none && active == c.want {
				t.Fatalf("active request present=%v, want expired=%v", active, c.want)
			}
		})
	}
}

// With the request still active, a standing record marked external or
// invalidated projects directly. Settlement never writes this state, so the
// record is written straight to disk.
func TestLongWaitActiveStandingProjectsWithoutSettlement(t *testing.T) {
	a, _, n, bundle, _ := setupStandingQuestion(t, "q-direct-standing", "", nil)
	stood, _ := readStandingQuestion(bundle, "req-letter")
	path := filepath.Join(bundle, "perm", "interact", "standing", "req-letter.json")
	for _, status := range []string{standingExternal, standingInvalidated} {
		stood.Status = status
		if err := writeClaudePermFile(path, stood); err != nil {
			t.Fatal(err)
		}
		if view, ok := a.claudeInteractionView(n); !ok || view.Phase != status {
			t.Fatalf("%s standing with active request = %+v ok=%v", status, view, ok)
		}
	}
}
