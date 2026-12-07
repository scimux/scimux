package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
	"github.com/scimux/scimux/internal/transcript"
)

func TestProductionSessionHarnessUsesOnlyCurrentStructuredTransports(t *testing.T) {
	dataDir := t.TempDir()
	for _, agent := range []string{"pi", "opencode", "grok", "cursor", "dsh", "vibe", "copilot", "codex", "muse"} {
		t.Run(agent, func(t *testing.T) {
			config := sessionWorkerConfig{
				DataDir:  dataDir,
				NodeID:   "node-" + agent,
				Identity: sessionworker.Identity{WorkerID: "worker-" + agent, Agent: agent, Build: "test"},
			}
			harness, err := newProductionSessionHarness(config)
			if err != nil {
				t.Fatal(err)
			}
			one, ok := harness.(*oneSessionHarness)
			if !ok || one.nodeID != config.NodeID || one.manager == nil {
				t.Fatalf("harness = %#v", harness)
			}
			if agent == "pi" && (one.afterLaunch == nil || one.beforeState == nil) {
				t.Fatal("pi worker does not own native-fare projection")
			}
			if agent != "pi" && (one.afterLaunch != nil || one.beforeState != nil) {
				t.Fatal("non-pi worker acquired pi native-fare projection")
			}
		})
	}

	config := sessionWorkerConfig{
		DataDir: dataDir, Home: dataDir, Socket: "worker-claude-test", NodeID: "node-claude",
		Identity: sessionworker.Identity{WorkerID: "worker-claude", Agent: "claude", Build: "test"},
	}
	harness, err := newProductionSessionHarness(config)
	if err != nil {
		t.Fatal(err)
	}
	claude, ok := harness.(*claudeSessionHarness)
	if !ok || claude.nodeID != config.NodeID || claude.app == nil {
		t.Fatalf("Claude harness = %#v", harness)
	}
	t.Cleanup(func() { _ = claude.Stop(context.Background(), true) })
	if _, err := newProductionSessionHarness(sessionWorkerConfig{}); err == nil {
		t.Fatal("structured worker factory accepted invalid configuration")
	}
	if _, err := newProductionSessionHarness(sessionWorkerConfig{
		DataDir: dataDir, NodeID: "node-unknown",
		Identity: sessionworker.Identity{WorkerID: "worker-unknown", Agent: "unknown"},
	}); err == nil {
		t.Fatal("structured worker factory accepted an unsupported agent")
	}
	if matches, err := filepath.Glob(filepath.Join(dataDir, "sessions", "*.jsonl")); err != nil || len(matches) != 0 {
		t.Fatalf("construction wrote session logs: %v, %v", matches, err)
	}
}

func TestClaudeHarnessStopWithoutLaunchReturnsPromptly(t *testing.T) {
	dataDir := t.TempDir()
	harness, err := newProductionSessionHarness(sessionWorkerConfig{
		DataDir: dataDir, Home: dataDir, Socket: "worker-claude-stop-before-launch", NodeID: "node-claude-stop-before-launch",
		Identity: sessionworker.Identity{WorkerID: "worker-claude-stop-before-launch", Agent: "claude", Build: "test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- harness.Stop(context.Background(), false) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("Stop waited for a supervision lane that was never started")
	}
}

func TestClaudeHarnessDoesNotStartLanesAfterStop(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	h := testClaudeSessionHarness(a, "never-launched")
	if err := h.Stop(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(context.Background(), false); err != nil {
		t.Fatalf("idempotent stop after releasing the binding: %v", err)
	}
	h.startLanes()
	h.pollMu.Lock()
	started := h.laneStarted
	h.pollMu.Unlock()
	if started {
		t.Fatal("stopped Claude worker started recovery/poll lanes")
	}
}

func TestClaudeHarnessOwnsPrivateHookMemoryRelay(t *testing.T) {
	dataDir := t.TempDir()
	harness, err := newProductionSessionHarness(sessionWorkerConfig{
		DataDir: dataDir, Home: dataDir, Socket: "worker-claude-hook-memory", NodeID: "node-claude-hook-memory",
		Identity: sessionworker.Identity{WorkerID: "worker-claude-hook-memory", Agent: "claude", Build: "test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	h, ok := harness.(*claudeSessionHarness)
	if !ok {
		t.Fatal("Claude worker does not own the authenticated hook-payload memory relay")
	}
	h.memoryLog = sessionlog.NewMemory()
	h.app.mu.Lock()
	h.app.byID[h.nodeID] = &Node{ID: h.nodeID, Agent: "claude"}
	h.app.claudeHooks = map[string]string{h.nodeID: "hook-memory"}
	h.app.mu.Unlock()
	server, err := sessionworker.Listen(dataDir, sessionworker.Identity{WorkerID: "worker-claude-hook-memory", Agent: "claude"}, harness)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := sessionworker.NewClient(server.Link())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	hello, err := client.Hello(context.Background())
	if err != nil || !containsString(hello.Capabilities, sessionworker.CapabilityClaudeHookMemoryV1) {
		t.Fatalf("Claude hook-memory capability = %v, %v", hello.Capabilities, err)
	}
	want := json.RawMessage(`{"text":"synthetic private canary"}`)
	if err := client.PutClaudeHookPayload(context.Background(), "notification", "notice-1", want); err != nil {
		t.Fatal(err)
	}
	got, found, err := client.ClaudeHookPayload(context.Background(), "notification", "notice-1")
	if err != nil || !found || string(got) != string(want) {
		t.Fatalf("relayed payload = %s, %v, %v", got, found, err)
	}
	if _, _, err := client.ClaudeHookPayload(context.Background(), "notification", "missing"); err != nil {
		t.Fatalf("missing payload read = %v", err)
	}
	if err := harness.Stop(context.Background(), false); err != nil {
		t.Fatal(err)
	}
}

type contractProc struct {
	stubProc
	launchArgs []string
	killed     string
	recorded   error
	peek       string
}

type sessionIDProc struct{ *contractProc }

func (*sessionIDProc) SessionID(string) string { return "provider-session" }

type museMismatchProc struct{ *contractProc }

func (*museMismatchProc) FingerprintMismatch(string) bool { return true }

func (p *contractProc) Launch(nodeID, agent, dir, model, effort string) (string, error) {
	p.launchArgs = []string{nodeID, agent, dir, model, effort}
	p.hasSession = true
	return "session-x", nil
}

func (p *contractProc) Clear(string) error     { return p.sendErr }
func (p *contractProc) Interrupt(string) error { return p.deliverErr }
func (p *contractProc) Peek(string) string     { return p.peek }
func (p *contractProc) Kill(id string) error   { p.killed = id; return nil }
func (p *contractProc) RecordStartFailure(_ string, err error) error {
	p.recorded = err
	return nil
}
func (p *contractProc) Turns(string) []transcript.Turn { return nil }

func TestOneSessionHarnessAdaptsEveryCurrentManagerOperation(t *testing.T) {
	p := &contractProc{peek: "raw events"}
	p.conflictErrors = []error{errStubStale}
	p.live = "active"
	p.lastError = "agent error"
	p.hasPending = true
	p.pending = allowPending("inc:4")
	p.boundarySet, p.boundaryIncarn, p.boundaryMaxSeq = true, "inc", 4
	h := newOneSessionHarness("node-a", p)
	ctx := context.Background()

	sid, err := h.Launch(ctx, sessionworker.LaunchRequest{NodeID: "node-a", Agent: "opencode", Dir: "/work", Model: "m", Effort: "low"})
	if err != nil || sid != "session-x" || !reflect.DeepEqual(p.launchArgs, []string{"node-a", "opencode", "/work", "m", "low"}) {
		t.Fatalf("Launch = %q, %v args=%v", sid, err, p.launchArgs)
	}
	if delivery, err := h.Send(ctx, "hello"); err != nil || delivery.Status != sessionworker.DeliveryAcknowledged || p.sendCalls != 1 {
		t.Fatalf("Send = %#v, %v calls=%d", delivery, err, p.sendCalls)
	}
	if delivery, err := h.Clear(ctx); err != nil || delivery.Status != sessionworker.DeliveryAcknowledged {
		t.Fatalf("Clear = %#v, %v", delivery, err)
	}
	if err := h.ResolveDelivery(ctx); err != nil {
		t.Fatal(err)
	}
	if evidence, err := h.Interrupt(ctx); err != nil || len(evidence.Keys) != 0 {
		t.Fatal(err)
	}
	prepared, err := h.PreparePermission(ctx, sessionworker.PermissionDecision{RequestID: "inc:4", Key: "1"})
	if err != nil || prepared.Token != "tok-1" || prepared.Evidence != "permission: go test ./..." {
		t.Fatalf("PreparePermission = %#v, %v", prepared, err)
	}
	if err := h.DeliverPermission(ctx, prepared.Token); err != nil || p.lastDeliver != "tok-1" {
		t.Fatalf("DeliverPermission = %v token=%q", err, p.lastDeliver)
	}
	state := h.State(ctx)
	if !state.HasSession || state.Live != "active" || state.Attention != "approval" || state.LastError != "agent error" ||
		state.Permission == nil || state.Permission.RequestID != "inc:4" || state.PermissionBoundary == nil || state.PermissionBoundary.MaxSequence != 4 {
		t.Fatalf("State = %#v", state)
	}
	if got := h.Peek(ctx, "visible"); got != "raw events" {
		t.Fatalf("Peek = %q", got)
	}
	if got, err := h.SetAutoApprove(ctx, true); err != nil || got.Supported {
		t.Fatalf("SetAutoApprove = %#v, %v", got, err)
	}
	if err := h.RecordStartFailure(ctx, "not delivered"); err != nil || p.recorded == nil || p.recorded.Error() != "not delivered" {
		t.Fatalf("RecordStartFailure = %v recorded=%v", err, p.recorded)
	}
	if err := h.Stop(ctx, true); err != nil || p.killed != "node-a" {
		t.Fatalf("Stop = %v killed=%q", err, p.killed)
	}
	if !h.Conflict(errStubStale) || h.Conflict(errors.New("other")) {
		t.Fatal("Conflict did not preserve manager classification")
	}
}

func TestOneSessionHarnessEmptyStateHasNoInventedPermission(t *testing.T) {
	h := newOneSessionHarness("node", &contractProc{})
	state := h.State(context.Background())
	if state.Permission != nil || state.PermissionBoundary != nil || state.HasSession {
		t.Fatalf("empty state = %#v", state)
	}
}

func TestOneSessionHarnessUsesManagerSessionIdentityWhenAvailable(t *testing.T) {
	h := newOneSessionHarness("node", &sessionIDProc{contractProc: &contractProc{}})
	if got := h.State(context.Background()).SessionID; got != "provider-session" {
		t.Fatalf("SessionID = %q", got)
	}
}

func TestOneSessionHarnessProjectsMuseSchemaMismatch(t *testing.T) {
	h := newOneSessionHarness("node", &museMismatchProc{contractProc: &contractProc{}})
	if state := h.State(context.Background()); !state.MuseSchemaMismatch {
		t.Fatalf("Muse schema mismatch was lost at worker boundary: %#v", state)
	}
}

func TestOneSessionHarnessOwnsTurnCompletionAcrossMuxerClients(t *testing.T) {
	p := &contractProc{}
	p.live = "quiet"
	h := newOneSessionHarness("node", p)
	ctx := context.Background()
	if _, err := h.Launch(ctx, sessionworker.LaunchRequest{NodeID: "node", Agent: "opencode", Dir: "/work"}); err != nil {
		t.Fatal(err)
	}
	p.sendHook = func(p *stubProc) { p.live = "active" }
	if _, err := h.Send(ctx, "ping"); err != nil {
		t.Fatal(err)
	}
	if state := h.State(ctx); state.Live != "active" || state.TurnDone {
		t.Fatalf("active state = %#v", state)
	}

	p.live = "quiet"
	if state := h.State(ctx); !state.TurnDone {
		t.Fatalf("first quiet state = %#v", state)
	}
	// State is the complete reconnect contract. A replacement muxer has no
	// local active→quiet history, so the worker must retain the bounded latch.
	if state := h.State(ctx); !state.TurnDone {
		t.Fatalf("reattached quiet state = %#v", state)
	}
	if _, err := h.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if state := h.State(ctx); state.TurnDone {
		t.Fatalf("state after clear = %#v", state)
	}
}

func TestOneSessionHarnessOwnsLaunchAndStateSideEffects(t *testing.T) {
	p := &contractProc{}
	h := newOneSessionHarness("node", p)
	var launched sessionworker.LaunchRequest
	var launchedID string
	states := 0
	h.afterLaunch = func(req sessionworker.LaunchRequest, sid string) { launched, launchedID = req, sid }
	h.beforeState = func() { states++ }
	req := sessionworker.LaunchRequest{NodeID: "node", Agent: "pi", Dir: "/work", Model: "cheap", Effort: "low"}
	if _, err := h.Launch(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	_ = h.State(context.Background())
	if !reflect.DeepEqual(launched, req) || launchedID != "session-x" || states != 1 {
		t.Fatalf("launch hook = %#v %q, state calls=%d", launched, launchedID, states)
	}
}

func TestOneSessionHarnessIsSoleTypedSessionEventWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	h := newOneSessionHarness("node", &contractProc{})
	event := sessionlog.NewAttentionEdge("approval", "start")
	if err := h.AppendSessionEvent(context.Background(), event); err == nil {
		t.Fatal("append succeeded without worker-owned writer")
	}
	h.logw = &sessionlog.Writer{Path: path}
	if err := h.AppendSessionEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	events := sessionlog.ReadEvents(path)
	if len(events) != 1 || !reflect.DeepEqual(events[0].Attention, event.Attention) {
		t.Fatalf("events = %#v", events)
	}
}

func TestOneSessionHarnessPrivateHistoryStaysInWorkerMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	p := &privateMemoryProc{contractProc: &contractProc{}, assetHook: func(string, string, []asset.Candidate) {}}
	h := newOneSessionHarness("node", p)
	h.sessionLogPath = path
	h.logw = &sessionlog.Writer{Path: path}
	private := false
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "node", Agent: "opencode", Dir: "/synthetic", SaveHistory: &private}); err != nil {
		t.Fatal(err)
	}
	if p.assetHook != nil {
		t.Fatal("private structured worker retained automatic asset capture")
	}
	want := sessionlog.Event{T: "assistant", Text: "synthetic private canary"}
	if err := h.AppendSessionEvent(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if err := h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "assistant", Text: "second private canary"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private event reached durable history: stat err = %v", err)
	}
	got, next, epoch, end, done, err := h.ReadPrivateEvents(context.Background(), 0, 1, 0, 0)
	if err != nil || len(got) != 1 || got[0].Text != want.Text || next != 1 || epoch == 0 || end != 2 || done {
		t.Fatalf("private read = %#v next=%d done=%v err=%v", got, next, done, err)
	}
	got, next, epoch, end, done, err = h.ReadPrivateEvents(context.Background(), next, 1, epoch, end)
	if err != nil || len(got) != 1 || got[0].Text != "second private canary" || next != 2 || !done {
		t.Fatalf("second private read = %#v next=%d done=%v err=%v", got, next, done, err)
	}
	if _, _, _, _, _, err := h.ReadPrivateEvents(context.Background(), 3, 1, epoch, end); err == nil {
		t.Fatal("private read accepted an out-of-range cursor")
	}
	if err := h.Stop(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if sessionlog.BoundMemoryWriter(path) != nil {
		t.Fatal("worker stop left the private path binding active")
	}
}

func TestOneSessionOmittedRetryKeepsPrivatePolicyAndBuffer(t *testing.T) {
	p := &privateMemoryProc{contractProc: &contractProc{}}
	h := newOneSessionHarness("node", p)
	private := false
	request := sessionworker.LaunchRequest{NodeID: "node", Agent: "opencode", Dir: "/synthetic", SaveHistory: &private}
	if _, err := h.Launch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if err := h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "assistant", Text: "synthetic private retry canary"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Launch(context.Background(), request); err != nil {
		t.Fatalf("same explicit private policy retry = %v", err)
	}
	if h.memoryLog == nil || p.memory != h.memoryLog {
		t.Fatal("same-value retry replaced the selected worker memory owner")
	}
	request.SaveHistory = nil // an older reconnecting caller omits the immutable field
	if _, err := h.Launch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if h.memoryLog == nil || p.memory != h.memoryLog {
		t.Fatal("omitted retry dropped the selected worker memory owner")
	}
	if _, _, _, _, _, err := h.ReadPrivateEvents(context.Background(), 0, 1, 0, 0); err != nil {
		t.Fatalf("private memory after retry: %v", err)
	}
	saved := true
	request.SaveHistory = &saved
	if _, err := h.Launch(context.Background(), request); err == nil {
		t.Fatal("same worker changed its immutable history policy")
	}
	if h.memoryLog == nil || p.memory != h.memoryLog {
		t.Fatal("rejected policy change replaced the live private buffer")
	}
}

func TestOneSessionSavedHistoryKeepsTheDurableWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saved.jsonl")
	h := newOneSessionHarness("saved-node", &contractProc{})
	h.sessionLogPath = path
	h.logw = &sessionlog.Writer{Path: path}
	saved := true
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "saved-node", Agent: "opencode", SaveHistory: &saved}); err != nil {
		t.Fatal(err)
	}
	want := sessionlog.Event{T: "assistant", Text: "synthetic saved answer"}
	if err := h.AppendSessionEvent(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if h.memoryLog != nil {
		t.Fatal("saved policy created a private memory buffer")
	}
	got := sessionlog.ReadEvents(path)
	if len(got) != 1 || got[0].Text != want.Text {
		t.Fatalf("saved policy events = %+v", got)
	}
}

func TestOneSessionHarnessRefusesPrivateHistoryWithoutMemoryManager(t *testing.T) {
	h := newOneSessionHarness("node", &contractProc{})
	if _, _, _, _, _, err := h.ReadPrivateEvents(context.Background(), 0, 1, 0, 0); err == nil {
		t.Fatal("private read succeeded before private launch")
	}
	private := false
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "node", Agent: "muse", Dir: "/synthetic", SaveHistory: &private}); err == nil || !strings.Contains(err.Error(), "refusing disk logging") {
		t.Fatalf("unsupported private launch error = %v", err)
	}
}

type failingSessionWorkerKill struct {
	*stubProc
	err error
}

func (p *failingSessionWorkerKill) Kill(string) error { return p.err }

func TestOneSessionStopRetainsPrivateBindingWhenOwnerDoesNotExit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.jsonl")
	memory := sessionlog.NewMemory()
	unbind, err := sessionlog.BindMemoryWriter(path, memory)
	if err != nil {
		t.Fatal(err)
	}
	h := &oneSessionHarness{
		nodeID: "synthetic-private-node", sessionLogPath: path,
		manager:   &failingSessionWorkerKill{stubProc: &stubProc{}, err: errors.New("synthetic kill refusal")},
		memoryLog: memory, memoryUnbind: unbind, logw: &sessionlog.Writer{Path: path, Memory: memory},
	}
	if err := h.Stop(context.Background(), false); err == nil {
		t.Fatal("stop ignored owner refusal")
	}
	if sessionlog.BoundMemoryWriter(path) != memory {
		t.Fatal("failed stop released the live private event owner")
	}
	if err := h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "assistant", Text: "synthetic live after failed stop"}); err != nil {
		t.Fatal(err)
	}
	if len(memory.Events()) != 1 {
		t.Fatalf("failed stop lost live private event: %+v", memory.Events())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed stop redirected private event to disk: %v", err)
	}
	unbind()
}

func TestOneSessionPrivateMemoryAppendRejectsInvalidProvenance(t *testing.T) {
	h := &oneSessionHarness{nodeID: "private", memoryLog: sessionlog.NewMemory()}
	h.logw = &sessionlog.Writer{Memory: h.memoryLog}
	if err := h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "assistant", Prov: json.RawMessage(`{`)}); err == nil {
		t.Fatal("private memory append accepted malformed provenance JSON")
	}
}

func TestOneSessionPrivatePermissionEvidenceStaysInWorker(t *testing.T) {
	h := &oneSessionHarness{
		nodeID:    "private-evidence",
		manager:   &stubProc{pending: allowPending("req-1"), hasPending: true, prepareTok: "allow-once"},
		memoryLog: sessionlog.NewMemory(),
	}
	prepared, err := h.PreparePermission(context.Background(), sessionworker.PermissionDecision{RequestID: "req-1", Key: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Token != "allow-once" {
		t.Fatalf("prepared control token = %q", prepared.Token)
	}
	if prepared.Evidence != "" {
		t.Fatalf("private permission evidence escaped worker: %q", prepared.Evidence)
	}
}

type privateMemoryProc struct {
	*contractProc
	memory    *sessionlog.Memory
	assetHook asset.IngestFunc
}

type privateMemoryWithoutAssetProc struct {
	*contractProc
	memory *sessionlog.Memory
}

func TestOneSessionPrivateRetryReusesCanonicalMemoryBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic-private.jsonl")
	memory := sessionlog.NewMemory()
	unbind, err := sessionlog.BindMemoryWriter(path, memory)
	if err != nil {
		t.Fatal(err)
	}
	defer unbind()
	p := &privateMemoryProc{contractProc: &contractProc{}, memory: memory}
	h := &oneSessionHarness{nodeID: "retry-node", sessionLogPath: path, manager: p, memoryLog: memory, memoryUnbind: func() {}}
	private := false
	req := sessionworker.LaunchRequest{NodeID: "retry-node", Agent: "opencode", Dir: "/synthetic", SaveHistory: &private}
	if _, err := h.Launch(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if sessionlog.BoundMemoryWriter(path) != memory || h.memoryLog != memory || h.memoryUnbind == nil {
		t.Fatal("private retry replaced or released the canonical memory owner")
	}
	if err := h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "assistant", Text: "synthetic private retry"}); err != nil {
		t.Fatal(err)
	}
	if got := memory.Events(); len(got) != 1 || got[0].Text != "synthetic private retry" {
		t.Fatalf("retry event did not reach the bound memory: %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("private retry created a log file: %v", err)
	}
}

func (p *privateMemoryWithoutAssetProc) SetMemoryLog(memory *sessionlog.Memory) { p.memory = memory }

func TestOneSessionPrivateHistorySupportsManagersWithoutAssetCaptureHook(t *testing.T) {
	p := &privateMemoryWithoutAssetProc{contractProc: &contractProc{}}
	h := newOneSessionHarness("node", p)
	private := false
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "node", Agent: "opencode", Dir: "/synthetic", SaveHistory: &private}); err != nil {
		t.Fatalf("private launch without an asset hook = %v", err)
	}
	if p.memory == nil || h.memoryLog != p.memory {
		t.Fatal("private worker did not keep its memory writer")
	}
}

func TestOneSessionPrivateHistoryBindingConflictFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	p := &privateMemoryProc{contractProc: &contractProc{}}
	h := newOneSessionHarness("node", p)
	h.sessionLogPath = path
	release, err := sessionlog.BindMemoryWriter(path, sessionlog.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	private := false
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "node", Agent: "opencode", Dir: "/synthetic", SaveHistory: &private}); err == nil {
		t.Fatal("private launch replaced another worker's path binding")
	}
}

func (p *privateMemoryProc) SetMemoryLog(memory *sessionlog.Memory) { p.memory = memory }
func (p *privateMemoryProc) SetAssetHook(hook asset.IngestFunc)     { p.assetHook = hook }

func TestOneSessionHarnessRejectsWrongLaunchIdentity(t *testing.T) {
	p := &contractProc{}
	h := newOneSessionHarness("node-a", p)
	if _, err := h.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: "node-b", Agent: "pi"}); err == nil {
		t.Fatal("Launch accepted another node")
	}
}
