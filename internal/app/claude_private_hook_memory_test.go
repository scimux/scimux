package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
)

func enablePrivateHookMemoryFixture(t *testing.T, bundle string) {
	t.Helper()
	caps, ok := readClaudeHookCapabilities(bundle)
	if !ok {
		exec, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		caps = claudeHookCapabilities{Permission: 1, Asked: 1, Stop: 1, Notify: 1, Compact: 1, Elicitation: 1, Exec: exec, Interaction: 1}
	}
	caps.PrivateHistory = true
	caps.NodeID = "synthetic-private-node"
	caps.DataDir = t.TempDir()
	raw, err := json.Marshal(caps)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "capabilities.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	claudeHookPayloadRAMs.Delete(bundle)
	claudeHookPayloadRAMFor(bundle, true)
	t.Cleanup(func() { claudeHookPayloadRAMs.Delete(bundle) })
}

func assertTreeOmitsCanary(t *testing.T, root, canary string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(canary)) {
			t.Errorf("private payload canary persisted in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPrivateClaudePermissionRequestAndAnswerUseWorkerRAM(t *testing.T) {
	bundle := permBundle(t)
	if err := os.MkdirAll(filepath.Join(bundle, "perm", claudeAskedDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	enablePrivateHookMemoryFixture(t, bundle)
	lease := "synthetic-lease"
	writeLeaseFile(t, bundle, lease, time.Now().Add(time.Minute))
	const canary = "PRIVATE_PERMISSION_CANARY_67d1"
	stdin := permRequestJSON(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": canary}})
	done := make(chan error, 1)
	var stdout bytes.Buffer
	go func() {
		done <- runClaudePermissionHook(bundle, bytes.NewReader(stdin), &stdout, io.Discard, time.Second, 5*time.Millisecond)
	}()
	var requestPath string
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(filepath.Join(bundle, "perm", "req"))
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".json") {
				requestPath = filepath.Join(bundle, "perm", "req", entry.Name())
				break
			}
		}
		if requestPath != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if requestPath == "" {
		t.Fatal("private permission request envelope did not appear")
	}
	asked, err := os.ReadDir(filepath.Join(bundle, "perm", claudeAskedDirName))
	if err != nil || len(asked) != 1 {
		t.Fatalf("asked control notice entries = %v, %v", asked, err)
	}
	var note claudeAskedNotice
	askedRaw, err := os.ReadFile(filepath.Join(bundle, "perm", claudeAskedDirName, asked[0].Name()))
	if err != nil || json.Unmarshal(askedRaw, &note) != nil || note.Tool != "Bash" || note.Digest == "" {
		t.Fatalf("private asked control projection = %s (%v), want bounded Tool and digest metadata", askedRaw, err)
	}
	assertTreeOmitsCanary(t, bundle, canary)
	id := strings.TrimSuffix(filepath.Base(requestPath), ".json")
	requestRaw, found := privateClaudePayloadReadLocal(bundle, "permission-request", id)
	if !found || !bytes.Contains(requestRaw, []byte(canary)) {
		ram := claudeHookPayloadRAMFor(bundle, false)
		if ram == nil {
			t.Fatalf("private RAM store disappeared for %s", bundle)
		}
		ram.mu.RLock()
		keys := make([]string, 0, len(ram.values))
		for key := range ram.values {
			keys = append(keys, key)
		}
		ram.mu.RUnlock()
		t.Fatalf("worker RAM did not retain the synthetic request: id=%q found=%v payload=%s keys=%v", id, found, requestRaw, keys)
	}
	req, ok := readClaudePermRequestFile(requestPath)
	if !ok || req.Event.ToolName != "Bash" || !bytes.Contains(req.Event.ToolInput, []byte(canary)) {
		t.Fatalf("typed permission reader = %#v, %v", req, ok)
	}
	if err := writeClaudePermFile(filepath.Join(bundle, "perm", "ans", id+".json"), claudePermAnswer{Lease: lease, ID: id, Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil || !bytes.Contains(stdout.Bytes(), []byte(claudePermAllowJSON)) {
			t.Fatalf("permission helper = %v, stdout=%s", err, stdout.String())
		}
	case <-time.After(time.Second):
		t.Fatal("private permission helper did not consume its worker-RAM answer")
	}
}

func TestPrivateAskedNoticeRejectsUntypedConversationPayload(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	asked := filepath.Join(bundle, "perm", claudeAskedDirName)
	if err := os.MkdirAll(asked, 0o700); err != nil {
		t.Fatal(err)
	}
	const canary = "PRIVATE_UNTYPED_ASKED_CANARY"
	err := writeClaudePermFile(claudeAskedPath(filepath.Join(bundle, "perm"), "unexpected"), map[string]string{"question": canary})
	if err == nil {
		t.Fatal("private asked notice accepted an untyped conversation payload")
	}
	assertTreeOmitsCanary(t, bundle, canary)
}

func TestOrdinaryAskedWriterAndUncertainPrivatePolicyBranches(t *testing.T) {
	ordinary := interactionBundle(t)
	asked := filepath.Join(ordinary, "perm", claudeAskedDirName)
	if err := os.MkdirAll(asked, 0o700); err != nil {
		t.Fatal(err)
	}
	ordinaryPath := claudeAskedPath(filepath.Join(ordinary, "perm"), "ordinary")
	if err := writeClaudePermFile(ordinaryPath, map[string]string{"question": "synthetic ordinary notice"}); err != nil {
		t.Fatalf("ordinary writer behavior changed: %v", err)
	}
	if raw, err := os.ReadFile(ordinaryPath); err != nil || !bytes.Contains(raw, []byte("synthetic ordinary notice")) {
		t.Fatalf("ordinary notice = %s, %v", raw, err)
	}

	uncertain := interactionBundle(t)
	uncertainAsked := filepath.Join(uncertain, "perm", claudeAskedDirName)
	if err := os.MkdirAll(uncertainAsked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(uncertain, "private-history"), 0o700); err != nil {
		t.Fatal(err)
	}
	uncertainPath := claudeAskedPath(filepath.Join(uncertain, "perm"), "uncertain")
	if err := writeClaudePermFile(uncertainPath, map[string]string{"question": "synthetic uncertain notice"}); err == nil {
		t.Fatal("uncertain private policy allowed an untyped asked payload")
	}
	if _, err := os.Stat(uncertainPath); !os.IsNotExist(err) {
		t.Fatalf("uncertain policy wrote an asked payload: %v", err)
	}
}

func TestPrivateClaudePermissionWriteFailsClosedWhenWorkerPayloadCapacityIsFull(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	ram := claudeHookPayloadRAMFor(bundle, false)
	ram.mu.Lock()
	ram.values = make(map[string][]byte, claudeHookPayloadMaxItems)
	for i := 0; i < claudeHookPayloadMaxItems; i++ {
		ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("fill-%d", i))] = []byte(`{}`)
	}
	ram.bytes = 2 * claudeHookPayloadMaxItems
	ram.mu.Unlock()
	path := filepath.Join(bundle, "perm", "req", "capacity-full.json")
	err := writeClaudePermFile(path, claudePermRequest{Lease: "synthetic", ID: "capacity-full", Event: claudePermissionEvent{SessionID: hookSIDOwn}})
	if err == nil {
		t.Fatal("private permission payload was accepted after worker memory capacity was reached")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("failed private payload write created a disk fallback: %v", statErr)
	}
}

func TestPrivateClaudeVisibleAndStandingPayloadWritesFailClosedAtCapacity(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	ram := claudeHookPayloadRAMFor(bundle, false)
	ram.mu.Lock()
	ram.values = make(map[string][]byte, claudeHookPayloadMaxItems)
	for i := 0; i < claudeHookPayloadMaxItems; i++ {
		ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("fill-visible-%d", i))] = []byte(`{}`)
	}
	ram.bytes = 0
	ram.mu.Unlock()
	cases := []struct {
		path  string
		value any
	}{
		{filepath.Join(bundle, "perm", "visible.json"), claudeVisibleEpoch{Epoch: "visible-1", Session: hookSIDOwn, Title: "synthetic private title"}},
		{filepath.Join(bundle, "perm", "interact", "standing", "standing-1.json"), claudeStandingQuestion{ID: "standing-1", SessionID: hookSIDOwn, Status: standingOutstanding, Questions: []claudeStandingQuestionItem{{Text: "synthetic private question"}}}},
	}
	for _, tc := range cases {
		if err := writeClaudePermFile(tc.path, tc.value); err == nil {
			t.Fatalf("private payload at %s was accepted beyond worker capacity", tc.path)
		}
		if _, err := os.Stat(tc.path); !os.IsNotExist(err) {
			t.Fatalf("failed private payload at %s fell back to disk: %v", tc.path, err)
		}
	}
}

func TestPrivateClaudeNotificationAndElicitationPayloadsUseWorkerRAM(t *testing.T) {
	notify := t.TempDir()
	if err := os.Mkdir(filepath.Join(notify, "notify"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(notify, "perm"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(notify, "elicitation"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(notify, "elicitation", "active"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Build the exact typed capability document expected by the native helpers.
	exec, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	caps := claudeHookCapabilities{Permission: 1, Asked: 1, Stop: 1, Notify: 1, Compact: 1, Elicitation: 1, Exec: exec, Interaction: 1}
	rawCaps, _ := json.Marshal(caps)
	if err := os.WriteFile(filepath.Join(notify, "capabilities.json"), rawCaps, 0o600); err != nil {
		t.Fatal(err)
	}
	enablePrivateHookMemoryFixture(t, notify)
	ram := claudeHookPayloadRAMFor(notify, false)
	ram.mu.Lock()
	ram.values = make(map[string][]byte, claudeHookPayloadMaxItems)
	for i := 0; i < claudeHookPayloadMaxItems; i++ {
		ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("fill-notify-%d", i))] = []byte(`{}`)
	}
	ram.bytes = 0
	ram.mu.Unlock()
	refusedNotice, _ := json.Marshal(claudeNotifyEvent{HookEventName: "Notification", NotificationType: "permission_prompt", SessionID: hookSIDOwn, Message: "synthetic private refusal"})
	if err := RunClaudeNotifyHook(notify, bytes.NewReader(refusedNotice), io.Discard, io.Discard); err == nil {
		t.Fatal("notification relay succeeded after worker memory capacity was reached")
	}
	if entries, _ := os.ReadDir(filepath.Join(notify, "notify")); len(entries) != 0 {
		t.Fatalf("failed notification relay created a disk fallback: %v", entries)
	}
	ram.mu.Lock()
	ram.values = make(map[string][]byte)
	ram.bytes = 0
	ram.mu.Unlock()
	const notifyCanary = "PRIVATE_NOTIFY_CANARY_a18f"
	notice, _ := json.Marshal(claudeNotifyEvent{HookEventName: "Notification", NotificationType: "permission_prompt", SessionID: hookSIDOwn, Message: notifyCanary, Title: notifyCanary})
	if err := RunClaudeNotifyHook(notify, bytes.NewReader(notice), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertTreeOmitsCanary(t, notify, notifyCanary)
	entries, _ := os.ReadDir(filepath.Join(notify, "notify"))
	if len(entries) != 1 {
		t.Fatalf("notification envelopes = %d, want one", len(entries))
	}
	var envelope claudeNotifyEnvelope
	if raw, err := os.ReadFile(filepath.Join(notify, "notify", entries[0].Name())); err != nil || json.Unmarshal(raw, &envelope) != nil {
		t.Fatalf("notification envelope: %v", err)
	}
	stored, found := privateClaudePayloadReadLocal(notify, "notification", envelope.PayloadID)
	if !found || !bytes.Contains(stored, []byte(notifyCanary)) {
		t.Fatalf("notification payload not in RAM: %s", stored)
	}
	a := newTestApp(t, &fakeTmux{})
	a.claudeHooksRoot = filepath.Dir(notify)
	const nodeID = "private-notify-node"
	a.mu.Lock()
	a.byID[nodeID] = &Node{ID: nodeID, Agent: "claude", SessionID: hookSIDOwn}
	a.claudeHooks = map[string]string{nodeID: filepath.Base(notify)}
	a.mu.Unlock()
	a.drainClaudeNotifyInbox(nodeID, filepath.Base(notify))
	if ep, ok := readClaudeVisibleEpoch(filepath.Join(notify, "perm")); !ok || ep.Title != notifyCanary {
		t.Fatalf("worker-memory notification did not hydrate through the existing inbox reader: %#v %v", ep, ok)
	}
	if _, found := privateClaudePayloadReadLocal(notify, "notification", envelope.PayloadID); found {
		t.Fatal("consumed notification retained its worker-memory payload")
	}
	missingEnvelope, _ := json.Marshal(claudeNotifyEnvelope{PayloadID: "missing-payload"})
	if err := os.WriteFile(filepath.Join(notify, "notify", "missing.json"), missingEnvelope, 0o600); err != nil {
		t.Fatal(err)
	}
	a.drainClaudeNotifyInbox(nodeID, filepath.Base(notify))
	if _, err := os.Stat(filepath.Join(notify, "notify", "missing.json")); err == nil {
		t.Fatal("notification envelope without worker payload was retained as readable")
	}
	for name, content := range map[string][]byte{
		"malformed.json":   []byte("{"),
		"wrong-event.json": []byte(`{"hook_event_name":"Stop","notification_type":"idle_prompt"}`),
	} {
		if err := os.WriteFile(filepath.Join(notify, "notify", name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.drainClaudeNotifyInbox(nodeID, filepath.Base(notify))
	for _, name := range []string{"malformed.json", "wrong-event.json"} {
		if _, err := os.Stat(filepath.Join(notify, "notify", name)); err == nil {
			t.Fatalf("invalid notification %s remained in the inbox", name)
		}
	}

	const elicitationCanary = "PRIVATE_ELICITATION_CANARY_3b2e"
	ev := claudeElicitationEvent{HookEventName: "Elicitation", SessionID: hookSIDOwn, Server: "synthetic-mcp", Message: elicitationCanary, Mode: "url", URL: "https://example.invalid/" + elicitationCanary, ObservedAt: time.Now().UTC()}
	if err := publishClaudeElicitation(notify, ev); err != nil {
		t.Fatal(err)
	}
	assertTreeOmitsCanary(t, notify, elicitationCanary)
	files := readClaudeElicitationFiles(notify, time.Now())
	if len(files) != 1 || files[0].rec.Message != elicitationCanary || !strings.Contains(files[0].rec.URL, elicitationCanary) {
		t.Fatalf("typed elicitation reader = %#v", files)
	}
	privateClaudePayloadDeleteLocal(notify, "elicitation", files[0].rec.Nonce)
	if got := readClaudeElicitationFiles(notify, time.Now()); len(got) != 0 {
		t.Fatalf("content-free elicitation envelope hydrated without worker payload: %#v", got)
	}
	if err := removeClaudeElicitationFile(files[0].path); err != nil {
		t.Fatalf("remove content-free elicitation envelope: %v", err)
	}
	malformedPath := filepath.Join(notify, "elicitation", "active", "malformed.json")
	if err := os.WriteFile(malformedPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeElicitationFiles(notify, time.Now()); len(got) != 0 {
		t.Fatalf("malformed legacy elicitation record was hydrated: %#v", got)
	}
}

func TestPrivateClaudeInteractionAndStandingPayloadsUseWorkerRAM(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	const canary = "PRIVATE_QUESTION_CANARY_58be"
	original := []byte(`{"question":"` + canary + `"}`)
	model := claudeInteractionModel{
		Tool: "AskUserQuestion", Original: original, Digest: "synthetic-digest",
		Questions: []claudeInteractionQuestion{{ID: "question-1", Text: canary, Options: []claudeInteractionOption{{ID: "option-1", Label: "synthetic"}}}},
	}
	rec := claudeInteractionRequest{ID: "interaction-1", SessionID: hookSIDOwn, Tool: model.Tool, BundleID: filepath.Base(bundle), At: time.Now().UTC().Format(time.RFC3339Nano), AnswerUntil: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), HelperUntil: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), Original: model.Original, Digest: model.Digest}
	if err := publishInteractionRequest(bundle, claudePermissionEvent{SessionID: hookSIDOwn, ToolName: model.Tool}, rec.ID, model, time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	assertTreeOmitsCanary(t, bundle, canary)
	loaded, err := readInteractionRequest(bundle, rec.ID)
	if err != nil || !bytes.Contains(loaded.Original, []byte(canary)) {
		t.Fatalf("typed interaction request = %#v, %v", loaded, err)
	}
	standing, ok := readStandingQuestion(bundle, rec.ID)
	if !ok || len(standing.Questions) != 1 || standing.Questions[0].Text != canary {
		t.Fatalf("typed standing question = %#v, %v", standing, ok)
	}
	path := filepath.Join(bundle, "perm", "interact", "req", rec.ID+".json")
	if info, err := os.Stat(path); err != nil || info.Size() > 256 {
		t.Fatalf("persisted interaction request envelope size = %v, %v", info, err)
	}
}

func TestPrivateClaudeInteractionRequestRejectsMalformedAndDuplicateWrites(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	ev := claudePermissionEvent{SessionID: hookSIDOwn, ToolName: "AskUserQuestion"}
	bad := claudeInteractionModel{Tool: "AskUserQuestion", Original: json.RawMessage(`not-json`)}
	if err := publishInteractionRequest(bundle, ev, "bad-request", bad, time.Now(), time.Minute); err == nil {
		t.Fatal("malformed original interaction payload was published")
	}
	good := claudeInteractionModel{Tool: "AskUserQuestion", Original: json.RawMessage(`{"question":"synthetic"}`)}
	if err := publishInteractionRequest(bundle, ev, "duplicate-request", good, time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := publishInteractionRequest(bundle, ev, "duplicate-request", good, time.Now(), time.Minute); err == nil {
		t.Fatal("duplicate request envelope overwrote the current request")
	}
	claudeHookPayloadRAMs.Delete(bundle)
	if err := publishInteractionRequest(bundle, ev, "owner-gone", good, time.Now(), time.Minute); err == nil {
		t.Fatal("private request fell back to disk after owner loss")
	}
}

func TestPrivateClaudeInteractionSubmissionKeepsAnswerAndRecordedBodyInWorkerRAM(t *testing.T) {
	bundle := interactionBundle(t)
	enablePrivateHookMemoryFixture(t, bundle)
	now := time.Now().UTC()
	model := mustClassify(t, "AskUserQuestion", letterQuestionRaw())
	const id = "private-submit-1"
	if err := publishInteractionRequest(bundle, claudePermissionEvent{SessionID: hookSIDOwn, ToolName: "AskUserQuestion"}, id, model, now, time.Minute); err != nil {
		t.Fatal(err)
	}
	var auditEvents []sessionlog.Event
	got, err := submitClaudeInteraction(bundle, sampleCaller(bundle), id, letterReply(), now, recordingAudit(t, &auditEvents))
	if err != nil || got.Status != "accepted" || len(auditEvents) != 1 {
		t.Fatalf("submit = %+v, %v; audits=%d", got, err, len(auditEvents))
	}
	for _, path := range []string{
		filepath.Join(bundle, "perm", "interact", "recorded", id),
		filepath.Join(bundle, "perm", "interact", "ans", id+".json"),
	} {
		b := mustRead(t, path)
		if bytes.Contains(b, []byte("hookSpecificOutput")) || bytes.Contains(b, []byte("answers")) {
			t.Fatalf("private body persisted in %s: %s", path, b)
		}
	}
	if _, found := privateClaudePayloadReadLocal(bundle, "interaction-recorded", id); !found {
		t.Fatal("recorded answer body missing from worker RAM")
	}
	if _, found := privateClaudePayloadReadLocal(bundle, "interaction-answer", id); !found {
		t.Fatal("answer body missing from worker RAM")
	}
}

func TestPrivateClaudeInteractionSubmissionFailsClosedAtRAMCapacityBoundaries(t *testing.T) {
	for _, target := range []struct {
		name string
		fill int
	}{
		{name: "recorded", fill: claudeHookPayloadMaxItems},
		{name: "answer", fill: claudeHookPayloadMaxItems - 1},
	} {
		t.Run(target.name, func(t *testing.T) {
			bundle := interactionBundle(t)
			enablePrivateHookMemoryFixture(t, bundle)
			now := time.Now().UTC()
			model := mustClassify(t, "AskUserQuestion", letterQuestionRaw())
			id := "capacity-" + target.name
			if err := publishInteractionRequest(bundle, claudePermissionEvent{SessionID: hookSIDOwn, ToolName: "AskUserQuestion"}, id, model, now, time.Minute); err != nil {
				t.Fatal(err)
			}
			ram := claudeHookPayloadRAMFor(bundle, false)
			ram.mu.Lock()
			for i := 0; len(ram.values) < target.fill; i++ {
				ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("fill-%s-%d", target.name, i))] = []byte(`{}`)
			}
			ram.bytes = 0
			ram.mu.Unlock()
			var audits []sessionlog.Event
			_, err := submitClaudeInteraction(bundle, sampleCaller(bundle), id, letterReply(), now, func(ev sessionlog.Event) error {
				audits = append(audits, ev)
				return nil
			})
			if !errors.Is(err, errInteractionIO) || len(audits) != 2 {
				t.Fatalf("capacity %s submit err=%v audits=%d", target.name, err, len(audits))
			}
			answerPath := filepath.Join(bundle, "perm", "interact", "ans", id+".json")
			if _, statErr := os.Stat(answerPath); !os.IsNotExist(statErr) {
				t.Fatalf("failed private %s write left an answer on disk: %v", target.name, statErr)
			}
			recordedPath := filepath.Join(bundle, "perm", "interact", "recorded", id)
			if target.name == "recorded" {
				if _, statErr := os.Stat(recordedPath); !os.IsNotExist(statErr) {
					t.Fatalf("failed recorded relay wrote an envelope: %v", statErr)
				}
			} else if b := mustRead(t, recordedPath); !bytes.Equal(b, []byte(`{"recorded":true}`)) {
				t.Fatalf("private recorded disk envelope = %s", b)
			}
		})
	}
}
