package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/agentperm"
	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/sessionlog"
)

func TestManagerMemoryLogOwnsEveryHistoryProjection(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	m.SetAssetHook(func(string, string, []asset.Candidate) {})
	memory := sessionlog.NewMemory()
	m.SetMemoryLog(memory)
	for _, event := range []sessionlog.Event{
		{T: "meta", Meta: &sessionlog.MetaEvent{Agent: "codex"}},
		{T: "user", Text: "synthetic private question"},
		{T: "assistant", Text: "synthetic private answer"},
		{T: "usage", Usage: &sessionlog.UsageEvent{Used: 7, Size: 99}},
	} {
		if err := m.newLogWriter("node").Append(event); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Turns("node"); len(got) != 2 || got[1].Agent != "codex" {
		t.Fatalf("turns = %+v", got)
	}
	if got := m.Peek("node"); !strings.Contains(got, "synthetic private answer") {
		t.Fatalf("peek = %q", got)
	}
	if used, size := m.Usage("node"); used != 7 || size != 99 {
		t.Fatalf("usage = %d/%d", used, size)
	}
	if err := m.RecordStartFailure("node", errors.New("synthetic failure")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "node.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("private writer created disk log: %v", err)
	}
	if m.assetHook != nil {
		t.Fatal("private mode retained automatic asset capture")
	}
	m.SetMemoryLog(nil)
	if writer := m.newLogWriter("node"); writer.Path != filepath.Join(dir, "node.jsonl") || writer.Memory != nil {
		t.Fatalf("durable writer after reset = %#v", writer)
	}
}

// newManagerWithMock builds a Manager whose SpawnFunc returns an in-process
// pipe-backed transport, so the whole launch/turn/approval path is exercised
// without the codex CLI and without tokens.
func newManagerWithMock(t *testing.T) (*Manager, *mockTransport, *mockServer) {
	t.Helper()
	mt, ms := newMockTransport()
	m := NewManagerWithSpawn(t.TempDir(), func(nodeID, dir string) (Transport, error) {
		return mt, nil
	})
	return m, mt, ms
}

// launch drives the initialize + thread/start handshake for a node, asserting
// the request order, and returns the session id Launch produced.
func launch(t *testing.T, m *Manager, ms *mockServer, nodeID, model, effort string) string {
	t.Helper()
	type res struct {
		sid string
		err error
	}
	rc := make(chan res, 1)
	go func() {
		sid, err := m.Launch(nodeID, "codex", "/w", model, effort)
		rc <- res{sid, err}
	}()
	if r := ms.nextReq(t); r.Method != "initialize" {
		t.Fatalf("first req = %q", r.Method)
	} else {
		ms.reply(t, r.ID, `{}`)
	}
	r := ms.nextReq(t)
	if r.Method != "thread/start" {
		t.Fatalf("second req = %q", r.Method)
	}
	if effort != "" && !strings.Contains(string(r.Params), `"model_reasoning_effort":"`+effort+`"`) {
		t.Fatalf("effort not forwarded to thread/start: %s", r.Params)
	}
	ms.reply(t, r.ID, threadStartResult)
	got := <-rc
	if got.err != nil {
		t.Fatalf("launch: %v", got.err)
	}
	if got.sid != "THREAD-1" {
		t.Fatalf("session id = %q, want thread id", got.sid)
	}
	return got.sid
}

// A launch that fails after the meta header was written must remove the
// meta-only log it just created, or the slug reads as taken-by-dead-history
// forever (R20.3).
func TestManagerLaunchFailureRemovesMetaOnlyLog(t *testing.T) {
	mt, ms := newMockTransport()
	dir := t.TempDir()
	m := NewManagerWithSpawn(dir, func(nodeID, d string) (Transport, error) { return mt, nil })
	errc := make(chan error, 1)
	go func() {
		_, err := m.Launch("n1", "codex", "/w", "", "")
		errc <- err
	}()
	r := ms.nextReq(t)
	if r.Method != "initialize" {
		t.Fatalf("first req = %q", r.Method)
	}
	idb, _ := json.Marshal(r.ID)
	ms.writeRaw(t, `{"id":`+string(idb)+`,"error":{"code":-1,"message":"broken binary"}}`)
	if err := <-errc; err == nil {
		t.Fatal("launch should have failed")
	}
	if _, err := os.Stat(filepath.Join(dir, "n1.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("meta-only log left behind by a failed launch: stat err = %v", err)
	}
}

// RecordStartFailure must not recreate a session log that no longer exists
// (node deleted, history archived, while the first prompt was in flight) —
// that would resurrect the dead slug as an orphan (R20.2).
func TestManagerRecordStartFailureSkipsMissingLog(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithSpawn(dir, func(nodeID, d string) (Transport, error) {
		t.Fatal("spawn must not run")
		return nil, nil
	})
	if err := m.RecordStartFailure("gone", errors.New("subprocess killed by delete")); err != nil {
		t.Fatalf("RecordStartFailure on a deleted node: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("RecordStartFailure recreated a deleted node's log: stat err = %v", err)
	}
}

func TestManagerLaunchAndTurn(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "gpt-5.5", "high")

	if got := m.Live("n1"); got != "quiet" {
		t.Fatalf("post-launch live = %q, want quiet", got)
	}
	if err := m.Send("n1", "ping"); err != nil {
		t.Fatalf("send: %v", err)
	}
	r := ms.nextReq(t)
	if r.Method != "turn/start" || !strings.Contains(string(r.Params), `"text":"ping"`) {
		t.Fatalf("turn/start = %q %s", r.Method, r.Params)
	}
	ms.reply(t, r.ID, `{"turn":{}}`)
	ms.note(t, "item/completed", `{"item":{"type":"agentMessage","text":"pong"}}`)
	ms.note(t, "thread/tokenUsage/updated", `{"tokenUsage":{"last":{"totalTokens":42},"modelContextWindow":1000}}`)
	ms.note(t, "turn/completed", `{"turn":{}}`)

	waitFor(t, func() bool { return m.Live("n1") == "quiet" && len(m.Turns("n1")) == 2 })

	turns := m.Turns("n1")
	if turns[0].Role != "user" || turns[0].Text != "ping" {
		t.Fatalf("turn[0] = %+v", turns[0])
	}
	if turns[1].Role != "assistant" || turns[1].Text != "pong" {
		t.Fatalf("turn[1] = %+v", turns[1])
	}
	if used, window := m.Usage("n1"); used != 42 || window != 1000 {
		t.Fatalf("usage = %d/%d", used, window)
	}
	if m.LastError("n1") != "" {
		t.Fatalf("unexpected last error: %q", m.LastError("n1"))
	}
}

func TestManagerInterruptCancelsActiveTurn(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "long"); err != nil {
		t.Fatalf("send: %v", err)
	}
	r := ms.nextReq(t)
	if r.Method != "turn/start" {
		t.Fatalf("turn/start = %q", r.Method)
	}
	ms.reply(t, r.ID, `{"turn":{"id":"turn-1"}}`)
	waitFor(t, func() bool { return m.Live("n1") == "active" })
	if err := m.Interrupt("n1"); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	// The interrupt must reach the server as turn/interrupt for the live
	// turn — cancelling only the local wait would leave codex running the
	// turn server-side while scimux reports it as over.
	ir := ms.nextReq(t)
	if ir.Method != "turn/interrupt" {
		t.Fatalf("interrupt request = %q, want turn/interrupt", ir.Method)
	}
	if !strings.Contains(string(ir.Params), `"turnId":"turn-1"`) {
		t.Fatalf("turn/interrupt params = %s", ir.Params)
	}
	ms.reply(t, ir.ID, `{}`)
	ms.note(t, "turn/completed", `{"turn":{"id":"turn-1","status":"interrupted"}}`)
	waitFor(t, func() bool { return m.Live("n1") == "quiet" && m.LastError("n1") != "" })
	if got := m.LastError("n1"); !strings.Contains(got, "interrupted") {
		t.Fatalf("last error = %q, want interrupt notice", got)
	}
}

func TestManagerInterruptUnblocksPendingApproval(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "risky"); err != nil {
		t.Fatalf("send: %v", err)
	}
	r := ms.nextReq(t)
	ms.reply(t, r.ID, `{"turn":{"id":"turn-1"}}`)
	ms.serverRequest(t, 7, "item/commandExecution/requestApproval", syntheticApproval)
	waitFor(t, func() bool { return m.Attention("n1") == "approval" })

	if err := m.Interrupt("n1"); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	ir := ms.nextReq(t)
	if ir.Method != "turn/interrupt" {
		t.Fatalf("interrupt request = %q", ir.Method)
	}
	ms.reply(t, ir.ID, `{}`)
	ms.note(t, "turn/completed", `{"turn":{"id":"turn-1","status":"interrupted"}}`)

	// The dead approval is failed closed (client answers with an error
	// response) and attention clears instead of sticking to a moot question.
	dec := ms.nextResp(t)
	if len(dec.Error) == 0 {
		t.Fatalf("stale approval should be rejected, got result %s", dec.Result)
	}
	waitFor(t, func() bool { return m.Attention("n1") == "" && m.Live("n1") == "quiet" })
}

func TestManagerRejectsSecondTurn(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "first"); err != nil {
		t.Fatalf("send: %v", err)
	}
	r := ms.nextReq(t)
	ms.reply(t, r.ID, `{"turn":{}}`) // accepted, never completed
	if err := m.Send("n1", "second"); err != ErrTurnActive {
		t.Fatalf("want ErrTurnActive, got %v", err)
	}
}

func TestManagerApprovalResolve(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "fetch"); err != nil {
		t.Fatalf("send: %v", err)
	}
	ms.reply(t, ms.nextReq(t).ID, `{"turn":{}}`) // turn/start
	ms.serverRequest(t, 0, "item/commandExecution/requestApproval", syntheticApproval)

	// The approval becomes visible as pending attention with rendered options.
	waitFor(t, func() bool { return m.Attention("n1") == "approval" })
	pending, ok := m.Pending("n1")
	if !ok || len(pending.Options) != 3 || pending.Title == "" {
		t.Fatalf("pending = %+v %v", pending, ok)
	}

	// Answer "1" → the first decision ("accept"): map, then deliver.
	optID, evidence, err := m.PrepareResolve("n1", pending.RequestID, "1")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !strings.HasPrefix(evidence, "permission: ") {
		t.Fatalf("evidence = %q", evidence)
	}
	if err := m.Deliver("n1", optID); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	dec := ms.nextResp(t)
	if !strings.Contains(string(dec.Result), `"decision":"accept"`) {
		t.Fatalf("decision result = %s", dec.Result)
	}
	ms.note(t, "turn/completed", `{"turn":{}}`)
	waitFor(t, func() bool { return m.Attention("n1") == "" && m.Live("n1") == "quiet" })
}

func TestManagerFileChangeApprovalResolve(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "edit"); err != nil {
		t.Fatalf("send: %v", err)
	}
	ms.reply(t, ms.nextReq(t).ID, `{"turn":{}}`) // turn/start
	ms.serverRequest(t, 0, "item/fileChange/requestApproval", `{"threadId":"THREAD-1","turnId":"turn-1","itemId":"patch-1","startedAtMs":1,"reason":"write file","grantRoot":"/w"}`)

	waitFor(t, func() bool { return m.Attention("n1") == "approval" })
	pending, ok := m.Pending("n1")
	// G1c: title names the grant root, not the JSON-RPC method.
	if !ok || pending.Title == "" || pending.Title == "item/fileChange/requestApproval" {
		t.Fatalf("pending = %+v %v", pending, ok)
	}
	if !strings.Contains(pending.Title, "/w") {
		t.Fatalf("pending title %q must name grantRoot /w", pending.Title)
	}
	if pending.ToolKind != "edit" {
		t.Fatalf("file-change ToolKind = %q, want edit", pending.ToolKind)
	}
	if got := optionNames(pending.Options); strings.Join(got, ",") != "Approve once,Approve for session,Reject and continue,Reject and stop" {
		t.Fatalf("file-change options = %v", got)
	}

	optID, _, err := m.PrepareResolve("n1", pending.RequestID, "2")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := m.Deliver("n1", optID); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	dec := ms.nextResp(t)
	if !strings.Contains(string(dec.Result), `"decision":"acceptForSession"`) {
		t.Fatalf("decision result = %s", dec.Result)
	}
}

func TestManagerQueuesConcurrentApprovals(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "two approvals"); err != nil {
		t.Fatalf("send: %v", err)
	}
	ms.reply(t, ms.nextReq(t).ID, `{"turn":{}}`) // turn/start
	ms.serverRequest(t, 1, "item/commandExecution/requestApproval", syntheticApproval)

	waitFor(t, func() bool {
		p, ok := m.Pending("n1")
		return ok && len(p.Options) == 3
	})
	ms.serverRequest(t, 2, "item/fileChange/requestApproval", `{"threadId":"THREAD-1","turnId":"turn-1","itemId":"patch-1","startedAtMs":1}`)

	p1, _ := m.Pending("n1")
	optID, _, err := m.PrepareResolve("n1", p1.RequestID, "1")
	if err != nil {
		t.Fatalf("prepare first: %v", err)
	}
	if err := m.Deliver("n1", optID); err != nil {
		t.Fatalf("deliver first: %v", err)
	}
	first := ms.nextResp(t)
	if !strings.Contains(string(first.Result), `"decision":"accept"`) {
		t.Fatalf("first decision = %s", first.Result)
	}

	waitFor(t, func() bool {
		p, ok := m.Pending("n1")
		// P5b: no grantRoot → human "File changes", never the method path.
		return ok && p.Title == "File changes" && len(p.Options) == 4
	})
	p2, _ := m.Pending("n1")
	optID, _, err = m.PrepareResolve("n1", p2.RequestID, "4")
	if err != nil {
		t.Fatalf("prepare second: %v", err)
	}
	if err := m.Deliver("n1", optID); err != nil {
		t.Fatalf("deliver second: %v", err)
	}
	second := ms.nextResp(t)
	if !strings.Contains(string(second.Result), `"decision":"cancel"`) {
		t.Fatalf("second decision = %s", second.Result)
	}
}

func TestManagerNoPendingResolve(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if _, _, err := m.PrepareResolve("n1", "1", "1"); err != ErrNoPending {
		t.Fatalf("want ErrNoPending, got %v", err)
	}
	if _, _, err := m.PrepareResolve("missing", "1", "1"); err != ErrNoSession {
		t.Fatalf("want ErrNoSession, got %v", err)
	}
}

// Pending must expose distinct human labels and role kinds while retaining the
// numbered decision tokens used to answer the original codex request.
func TestPendingMapsDecisionAndToolKind(t *testing.T) {
	s := &Session{nodeID: "n1", logw: &logWriter{Path: filepath.Join(t.TempDir(), "n1.jsonl")}}

	// Command approval: tool kind "execute", mixed allow/reject decisions.
	s.pending = []*pendingPermission{{
		seq: 1,
		approval: Approval{
			Method:  "item/commandExecution/requestApproval",
			Command: "/bin/bash -lc curl",
			AvailableDecisions: []Decision{
				{Key: "accept"},
				{Key: "acceptForSession"},
				{Key: "acceptWithExecpolicyAmendment"},
				{Key: "cancel"},
				{Key: "decline"},
			},
		},
		ch: make(chan chosen, 1),
	}}
	p, ok := s.pendingInfo()
	if !ok {
		t.Fatal("expected pending")
	}
	if p.ToolKind != "execute" {
		t.Errorf("ToolKind = %q, want execute when Command is set", p.ToolKind)
	}
	want := []PermOption{
		{Key: "1", Name: "Approve once", Kind: "allow"},
		{Key: "2", Name: "Approve for session", Kind: "allow_always"},
		{Key: "3", Name: "Approve and allow matching commands", Kind: "allow_always"},
		{Key: "4", Name: "Reject and stop", Kind: "reject"},
		{Key: "5", Name: "Reject and continue", Kind: "reject"},
	}
	if len(p.Options) != len(want) {
		t.Fatalf("options = %d, want %d", len(p.Options), len(want))
	}
	for i := range want {
		if p.Options[i] != want[i] {
			t.Errorf("option[%d] = %+v, want %+v", i, p.Options[i], want[i])
		}
	}

	// File-change: tool kind is "edit" from the method, not from Command.
	s.pending = []*pendingPermission{{
		seq: 2,
		approval: Approval{
			Method:             "item/fileChange/requestApproval",
			AvailableDecisions: []Decision{{Key: "accept"}, {Key: "decline"}},
		},
		ch: make(chan chosen, 1),
	}}
	p, ok = s.pendingInfo()
	if !ok {
		t.Fatal("expected pending without command")
	}
	if p.ToolKind != "edit" {
		t.Errorf("ToolKind = %q, want edit for fileChange", p.ToolKind)
	}
	if p.Options[0].Kind != "allow" || p.Options[1].Kind != "reject" {
		t.Errorf("file-change kinds = %q/%q, want allow/reject", p.Options[0].Kind, p.Options[1].Kind)
	}
}

func TestDecisionPresentationAndToolKind(t *testing.T) {
	tests := []struct {
		decision Decision
		name     string
		kind     string
	}{
		{Decision{Key: "approved_for_session"}, "Approve for session", "allow_always"},
		{Decision{Key: "allowForTurn"}, "Allow for turn", "allow"},
		{Decision{Key: "allowForSession"}, "Allow for session", "allow_always"},
		{Decision{Key: "declinePermissions"}, "Reject", "reject"},
		{Decision{Key: "applyNetworkPolicyAmendment", Payload: json.RawMessage(`{"network_policy_amendment":{"action":"allow","host":"example.com"}}`)}, "Always allow network access to example.com", "allow_always"},
		{Decision{Key: "applyNetworkPolicyAmendment", Payload: json.RawMessage(`{"network_policy_amendment":{"action":"deny","host":"example.com"}}`)}, "Always deny network access to example.com", "reject_always"},
		{Decision{Key: "applyNetworkPolicyAmendment", Payload: json.RawMessage(`{"network_policy_amendment":{"action":"allow"}}`)}, "Apply network policy rule", ""},
		// Unknown keys present under their raw token with no semantic kind —
		// see TestUnknownDecisionKeyIsNotAllow for why "" and not "allow".
		{Decision{Key: "futureDecision"}, "futureDecision", ""},
	}
	for _, tt := range tests {
		name, kind := decisionPresentation(tt.decision)
		if name != tt.name || kind != tt.kind {
			t.Errorf("decisionPresentation(%q) = %q/%q, want %q/%q", tt.decision.Key, name, kind, tt.name, tt.kind)
		}
	}
	if got := mapApprovalToolKind(Approval{Command: "ls"}); got != "execute" {
		t.Errorf("mapApprovalToolKind(command) = %q, want execute", got)
	}
	if got := mapApprovalToolKind(Approval{}); got != "" {
		t.Errorf("mapApprovalToolKind(empty) = %q, want \"\"", got)
	}
}

func TestManagerExitedOnTransportClose(t *testing.T) {
	m, mt, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	// The subprocess dies: closing the transport ends the client read loop.
	_ = mt.Close()
	waitFor(t, func() bool { return m.Live("n1") == "exited" })
	if err := m.Send("n1", "x"); err != ErrNotAlive {
		t.Fatalf("want ErrNotAlive after exit, got %v", err)
	}
}

func TestManagerEmptyTurnFlagged(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "ping"); err != nil {
		t.Fatalf("send: %v", err)
	}
	ms.reply(t, ms.nextReq(t).ID, `{"turn":{}}`) // turn/start
	ms.note(t, "turn/completed", `{"turn":{}}`)  // completes with no assistant/tool output

	waitFor(t, func() bool { return m.Live("n1") == "quiet" && m.LastError("n1") != "" })
	if got := m.LastError("n1"); got != "agent produced no output this turn" {
		t.Fatalf("empty-turn error = %q", got)
	}
	if !strings.Contains(m.Peek("n1"), "error") {
		t.Fatalf("peek should surface the empty-turn error: %s", m.Peek("n1"))
	}
}

func TestManagerTurnFailed(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.Send("n1", "ping"); err != nil {
		t.Fatalf("send: %v", err)
	}
	ms.reply(t, ms.nextReq(t).ID, `{"turn":{}}`)
	ms.note(t, "turn/failed", `{"message":"boom"}`)

	waitFor(t, func() bool { return m.Live("n1") == "quiet" && strings.Contains(m.LastError("n1"), "turn failed") })
}

func TestManagerKillForgetsSession(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if !m.HasSession("n1") {
		t.Fatal("expected a live session after launch")
	}
	if err := m.Kill("n1"); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if m.HasSession("n1") {
		t.Fatal("session should be forgotten after Kill")
	}
	if m.Live("n1") != "exited" {
		t.Fatal("killed node should read exited")
	}
	// Kill of an unknown node is a no-op, and Shutdown is safe to call.
	if err := m.Kill("ghost"); err != nil {
		t.Fatalf("kill ghost: %v", err)
	}
	m.Shutdown()
}

func TestManagerRecordStartFailure(t *testing.T) {
	m, _, ms := newManagerWithMock(t)
	launch(t, m, ms, "n1", "", "")
	if err := m.RecordStartFailure("n1", context.DeadlineExceeded); err != nil {
		t.Fatalf("record start failure: %v", err)
	}
	if got := m.LastError("n1"); !strings.Contains(got, "first prompt not delivered") {
		t.Fatalf("last error = %q", got)
	}
	if !strings.Contains(m.Peek("n1"), "first prompt not delivered") {
		t.Fatalf("peek missing start failure: %s", m.Peek("n1"))
	}
}

func TestManagerSendNoSession(t *testing.T) {
	m := NewManagerWithSpawn(t.TempDir(), nil)
	if err := m.Send("ghost", "x"); err != ErrNoSession {
		t.Fatalf("want ErrNoSession, got %v", err)
	}
	if m.HasSession("ghost") {
		t.Fatal("ghost should have no session")
	}
	if m.Live("ghost") != "exited" {
		t.Fatal("no-session node should read exited")
	}
}

func optionNames(opts []PermOption) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Name
	}
	return out
}

func TestPendingPermissionAliasesAgentpermPending(t *testing.T) {
	src := agentperm.Pending{
		RequestID: "inc:3",
		Title:     "edit README",
		ToolKind:  "edit",
		Reason:    "write file",
		Options: []agentperm.Option{
			{Key: "1", Name: "Allow once", Kind: "allow"},
		},
	}
	var dst PendingPermission = src
	var back agentperm.Pending = dst
	if dst.RequestID != src.RequestID || dst.Title != src.Title || dst.ToolKind != src.ToolKind || dst.Reason != src.Reason {
		t.Fatalf("pending alias = %+v, want %+v", dst, src)
	}
	if len(dst.Options) != 1 || dst.Options[0] != src.Options[0] || back.RequestID != src.RequestID {
		t.Fatalf("round-trip pending = %+v", back)
	}
}

func TestPermOptionAliasesAgentpermOption(t *testing.T) {
	src := agentperm.Option{Key: "2", Name: "Always", Kind: "allow_always"}
	var dst PermOption = src
	var back agentperm.Option = dst
	if dst != src || back != src {
		t.Fatalf("option alias = %+v, round-trip %+v, want %+v", dst, back, src)
	}
	var shared []agentperm.Option
	var local []PermOption
	shared = local
	local = shared
	_ = shared
	_ = local
}

func TestRemovePendingPreservesOtherPermissions(t *testing.T) {
	first, middle, last := &pendingPermission{seq: 1}, &pendingPermission{seq: 2}, &pendingPermission{seq: 3}
	s := &Session{pending: []*pendingPermission{first, middle, last}}
	s.removePending(middle)
	if len(s.pending) != 2 || s.pending[0] != first || s.pending[1] != last {
		t.Fatal("removing a permission changed another pending permission")
	}
	s.removePending(middle)
	if len(s.pending) != 2 {
		t.Fatal("repeated removal changed the queue")
	}
}
