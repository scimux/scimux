package app

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// GN-6: a Genie without Auto-approve answers read and search tools only; every
// other request stays with the human, inline in the bar. Auto-approve on is
// the existing full lease, primed once per question.

func TestLeaseRefusesKindOnlyWhenReadOnlyAndNotReadOrSearch(t *testing.T) {
	cases := []struct {
		readOnly bool
		kind     string
		want     bool
	}{
		{false, "execute", false},
		{false, "", false},
		{true, "read", false},
		{true, "search", false},
		{true, "execute", true},
		{true, "edit", true},
		{true, "fetch", true},
		{true, "", true},
	}
	for _, tc := range cases {
		if got := leaseRefusesKind(tc.readOnly, tc.kind); got != tc.want {
			t.Errorf("leaseRefusesKind(readOnly=%v, %q) = %v, want %v", tc.readOnly, tc.kind, got, tc.want)
		}
	}
}

func TestGenieReadOnlyLeaseAnswersOnlyReadAndSearchStructured(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	n := seedStructuredNode(t, a, "gen-ro", "opencode", "acp")
	stub := &stubProc{
		live: "active", hasSession: true, boundarySet: true, boundaryIncarn: "inc",
		hasPending: true, clearOnDeliver: true,
	}
	stub.pending = allowPending("inc:1")
	stub.pending.ToolKind = "execute"
	a.enableAutoApproveLease(n.ID, stub, true)

	a.maybeAutoApprove(n, stub)
	if stub.deliverCalls != 0 {
		t.Fatalf("read-only lease answered an execute request (%d deliveries)", stub.deliverCalls)
	}
	stub.pending = allowPending("inc:2")
	stub.pending.ToolKind = "read"
	a.maybeAutoApprove(n, stub)
	if stub.deliverCalls != 1 {
		t.Fatalf("read-only lease did not answer a read request (%d deliveries)", stub.deliverCalls)
	}
}

func TestGenieReadOnlyClaudeHookAnswersOnlyReadAndSearch(t *testing.T) {
	now := time.Now()
	ctx := basePermCtx(now)
	ctx.ReadOnly = true
	read := basePermReq(now)
	read.Event.ToolName = "Read"
	grep := basePermReq(now)
	grep.Event.ToolName = "Grep"
	bash := basePermReq(now)

	if !eligibleClaudePermission(ctx, read) || !eligibleClaudePermission(ctx, grep) {
		t.Fatal("read-only lease refused a Read or Grep request")
	}
	if eligibleClaudePermission(ctx, bash) {
		t.Fatal("read-only lease answered a Bash request")
	}
	ctx.ReadOnly = false
	if !eligibleClaudePermission(ctx, bash) {
		t.Fatal("full lease refused a Bash request (control)")
	}
}

func TestGenieAskArmsReadOnlyUnlessAutoApprove(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	for _, in := range []genieInput{
		{Name: "Ada", Harness: "codex"},
		{Name: "Ben", Harness: "codex", AutoApprove: true},
	} {
		if _, err := a.createGenie(in); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{"ada": true, "ben": false}
	for name, readOnly := range want {
		rec := routeRequest(h, http.MethodPost, "/api/genies/"+name+"/ask", `{"text":"how many docs?"}`, true)
		if rec.Code < 200 || rec.Code > 299 {
			t.Fatalf("ask %s = %d %s", name, rec.Code, rec.Body)
		}
		g, ok := a.genieNamed(name)
		if !ok {
			t.Fatalf("genie %s missing", name)
		}
		a.mu.Lock()
		st := a.autoApprove[g.NodeID]
		a.mu.Unlock()
		if st == nil || st.ReadOnly != readOnly {
			t.Fatalf("%s lease = %+v, want ReadOnly=%v", name, st, readOnly)
		}
	}
}

func TestGenieAnswersShowThePendingPermissionInline(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"clean up"}`, true); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	proc.mu.Lock()
	proc.hasPending = true
	proc.pending = allowPending("inc:9")
	proc.pending.ToolKind = "execute"
	proc.mu.Unlock()

	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false)
	perm := decodeAnswerPermission(t, rec.Body.Bytes())
	if perm == nil || perm["request_id"] != "inc:9" || perm["tool_kind"] != "execute" {
		t.Fatalf("pending_permission = %v, want the execute request for the bar to show", perm)
	}
}

// decodeAnswerPermission returns the answers body's pending_permission, or nil.
func decodeAnswerPermission(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out struct {
		Pending map[string]any `json:"pending_permission"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("answers %s: %v", body, err)
	}
	return out.Pending
}

// A read-only lease covers only the dialogs it may answer. A write dialog under
// it is the human's: attention shows it and no lease error is recorded. A read
// dialog is covered, so it stays off attention; were the covering lease to
// leave it unanswered, the existing inline error reports that.
func TestGenieReadOnlyLeaseLeavesWriteDialogsToTheHuman(t *testing.T) {
	cases := []struct {
		tool, wantAttn string
		wantErr        bool
	}{
		{"Bash", "approval", false},
		{"Read", "", true},
	}
	for _, tc := range cases {
		f := &fakeTmux{list: []string{"n1"}, alive: map[string]bool{"n1": true}, capture: "1. Yes"}
		a := newTestApp(t, f)
		n, bundle := seedPermClaude(t, a, "n1", hookSIDOwn)
		perm := filepath.Join(bundle, "perm")
		note := claudeAskedNotice{At: time.Now().UTC().Format(time.RFC3339Nano), Session: hookSIDOwn, Tool: tc.tool, Digest: "d1"}
		if err := writeClaudePermFile(claudeAskedPath(perm, "req1"), note); err != nil {
			t.Fatal(err)
		}
		if _, err := mintClaudeVisibleEpoch(perm, hookSIDOwn); err != nil {
			t.Fatal(err)
		}
		a.mu.Lock()
		a.live[n.ID] = "active"
		a.mu.Unlock()
		a.enableAutoApproveLease(n.ID, nil, true)
		a.poll()
		if got := a.attn[n.ID]; got != tc.wantAttn {
			t.Errorf("%s under a read-only lease: attention = %q, want %q", tc.tool, got, tc.wantAttn)
		}
		a.mu.Lock()
		st := a.autoApprove[n.ID]
		errText := ""
		if st != nil {
			errText = st.Error
		}
		a.mu.Unlock()
		if (errText != "") != tc.wantErr {
			t.Errorf("%s under a read-only lease: lease error = %q, want an error: %v", tc.tool, errText, tc.wantErr)
		}
	}
}
