package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

func writePrivateHookCaps(t *testing.T, bundle string, caps claudeHookCapabilities) {
	t.Helper()
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(caps)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "capabilities.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateClaudeHookPolicyRequiresAnOwnerAndValidMarker(t *testing.T) {
	bundle := t.TempDir()
	if caps, private, err := privateClaudeHookPolicy(bundle); err != nil || private || caps.Exec != "" {
		t.Fatalf("legacy policy = %#v %v %v", caps, private, err)
	}
	if err := os.Mkdir(filepath.Join(bundle, "private-history"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, private, err := privateClaudeHookPolicy(bundle); err == nil || !private {
		t.Fatalf("directory marker did not fail closed: private=%v err=%v", private, err)
	}
	if err := os.Remove(filepath.Join(bundle, "private-history")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, private, err := privateClaudeHookPolicy(bundle); err == nil || !private {
		t.Fatalf("missing private capability record did not fail closed: private=%v err=%v", private, err)
	}
	if err := os.Remove(filepath.Join(bundle, "private-history")); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic", NodeID: "node-1", DataDir: t.TempDir()})
	if caps, private, err := privateClaudeHookPolicy(bundle); err != nil || !private || caps.NodeID != "node-1" {
		t.Fatalf("valid private policy = %#v %v %v", caps, private, err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic", NodeID: "../bad", DataDir: t.TempDir()})
	if _, private, err := privateClaudeHookPolicy(bundle); err == nil || !private {
		t.Fatalf("invalid owner did not fail closed: private=%v err=%v", private, err)
	}
}

func TestEnsurePrivateSessionLogIdentityRejectsUncertainAndContentLogs(t *testing.T) {
	if err := ensurePrivateSessionLogIdentity("", &Node{ID: "node-1"}); err == nil {
		t.Fatal("empty path accepted")
	}
	if err := ensurePrivateSessionLogIdentity(filepath.Join(t.TempDir(), "log"), nil); err == nil {
		t.Fatal("nil node accepted")
	}
	parent := t.TempDir()
	blocker := filepath.Join(parent, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateSessionLogIdentity(filepath.Join(blocker, "log"), &Node{ID: "node-1"}); err == nil {
		t.Fatal("mkdir through regular file succeeded")
	}
	directory := filepath.Join(parent, "directory")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateSessionLogIdentity(directory, &Node{ID: "node-1"}); err == nil {
		t.Fatal("directory accepted as canonical log")
	}
	content := filepath.Join(parent, "content.jsonl")
	if err := (&sessionlog.Writer{Path: content}).Append(sessionlog.Event{T: "assistant", Text: "synthetic private canary"}); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateSessionLogIdentity(content, &Node{ID: "node-1", Agent: "claude"}); err == nil {
		t.Fatal("conversation log accepted as private identity header")
	}
	canonical := filepath.Join(parent, "canonical.jsonl")
	node := &Node{ID: "node-2", Agent: "claude", Model: "synthetic", Dir: "/synthetic"}
	if err := ensurePrivateSessionLogIdentity(canonical, node); err != nil {
		t.Fatal(err)
	}
	if events := sessionlog.ReadEvents(canonical); len(events) != 1 || events[0].T != "meta" || events[0].Text != "" {
		t.Fatalf("canonical identity = %#v", events)
	}
	if err := ensurePrivateSessionLogIdentity(canonical, node); err != nil {
		t.Fatalf("valid existing canonical header rejected: %v", err)
	}
}

func TestClaudeHookHistoryPolicySelectionFailsClosedOnStoreErrors(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	if _, err := a.privateHistoryNode(""); err != nil {
		t.Fatal(err)
	}
	if private, err := a.privateHistoryNode("legacy-node"); err != nil || private {
		t.Fatalf("legacy absent choice = %v %v", private, err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.privateHistoryNode("uncertain-node"); err == nil {
		t.Fatal("damaged Genie store selected disk history")
	}
	if err := a.configureClaudeHookHistoryPolicy("", "hook"); err == nil {
		t.Fatal("empty owner accepted")
	}
	if err := a.configureClaudeHookHistoryPolicy("node", "../hook"); err == nil {
		t.Fatal("unsafe hook identity accepted")
	}
}

func TestClaudeHookHistoryPolicyConfigurationNeedsCapabilityProof(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	bundle := filepath.Join(a.claudeHooksDir(), "hook-1")
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	end := beginPrivateClaudeLaunch(a, "node-1")
	defer end()
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-1"); err == nil {
		t.Fatal("private policy configured without capabilities")
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{Exec: "/synthetic", NodeID: "node-1", DataDir: filepath.Dir(a.storePath)})
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-1"); err != nil {
		t.Fatalf("valid capability proof rejected: %v", err)
	}
	if _, private, err := privateClaudeHookPolicy(bundle); err != nil || !private {
		t.Fatalf("published private policy = %v %v", private, err)
	}
}
