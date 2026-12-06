package app

import (
	"bytes"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type failingClaudeRandom struct{}

func (failingClaudeRandom) Read([]byte) (int, error) {
	return 0, errors.New("synthetic random source failure")
}

type fixedClaudeRandom struct{}

func (fixedClaudeRandom) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0x42
	}
	return len(p), nil
}

func TestClearClaudeVisibleEpochDeletesMalformedControlEnvelope(t *testing.T) {
	perm := t.TempDir()
	path := claudeVisibleEpochPath(perm)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	clearClaudeVisibleEpoch(perm)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("malformed visible epoch remains: %v", err)
	}
}

func TestRunClaudeNotifyHookWritesPermissionPrompt(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notify"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(claudeNotifyEvent{
		HookEventName:    "Notification",
		NotificationType: "permission_prompt",
		SessionID:        hookSIDOwn,
		Message:          "Claude needs your permission",
	})
	var out, errBuf bytes.Buffer
	if err := RunClaudeNotifyHook(dir, bytes.NewReader(payload), &out, &errBuf); err != nil {
		t.Fatalf("notify hook: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("notify hook must write no stdout, got %q", out.String())
	}
	ents, err := os.ReadDir(filepath.Join(dir, "notify"))
	if err != nil {
		t.Fatal(err)
	}
	var ready int
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			ready++
		}
	}
	if ready != 1 {
		t.Fatalf("ready notify files = %d, want 1", ready)
	}
}

func TestRunClaudeNotifyHookRejectsIdlePrompt(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notify"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(claudeNotifyEvent{
		HookEventName:    "Notification",
		NotificationType: "idle_prompt",
		SessionID:        hookSIDOwn,
	})
	if err := RunClaudeNotifyHook(dir, bytes.NewReader(payload), nil, nil); err == nil {
		t.Fatal("idle_prompt must be rejected")
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "notify"))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("idle_prompt wrote %s", e.Name())
		}
	}
}

func TestRunClaudeNotifyHookRejectsRequestIDGenerationFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notify"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(claudeNotifyEvent{HookEventName: "Notification", NotificationType: "permission_prompt", SessionID: hookSIDOwn})
	previous := cryptorand.Reader
	cryptorand.Reader = failingClaudeRandom{}
	t.Cleanup(func() { cryptorand.Reader = previous })
	if err := RunClaudeNotifyHook(dir, bytes.NewReader(payload), io.Discard, io.Discard); err == nil {
		t.Fatal("notification hook accepted a request ID after the random source failed")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "notify"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed notification ID left files: %v, %v", entries, err)
	}
}

func TestPublishClaudeElicitationRejectsNonceGenerationFailure(t *testing.T) {
	bundle := elicitationHookBundle(t)
	previous := cryptorand.Reader
	cryptorand.Reader = failingClaudeRandom{}
	t.Cleanup(func() { cryptorand.Reader = previous })
	err := publishClaudeElicitation(bundle, claudeElicitationEvent{SessionID: hookSIDOwn, Server: "synthetic-server", Message: "synthetic message", Mode: "form"})
	if err == nil {
		t.Fatal("elicitation was published after the random source failed")
	}
	if files := readClaudeElicitationFiles(bundle, time.Now()); len(files) != 0 {
		t.Fatalf("failed nonce generation published records: %+v", files)
	}
}

func TestPublishPrivateClaudeElicitationFailsClosedOnRelayAndEnvelopeErrors(t *testing.T) {
	newBundle := func(t *testing.T) string {
		t.Helper()
		bundle := elicitationHookBundle(t)
		exec, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(claudeHookCapabilities{Exec: exec})
		if err := os.WriteFile(filepath.Join(bundle, "capabilities.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		claudeHookPayloadRAMs.Delete(bundle)
		claudeHookPayloadRAMFor(bundle, true)
		t.Cleanup(func() { claudeHookPayloadRAMs.Delete(bundle) })
		return bundle
	}
	t.Run("relay capacity", func(t *testing.T) {
		bundle := newBundle(t)
		ram := claudeHookPayloadRAMFor(bundle, false)
		ram.mu.Lock()
		ram.values = make(map[string][]byte, claudeHookPayloadMaxItems)
		for i := 0; i < claudeHookPayloadMaxItems; i++ {
			ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("fill-%d", i))] = []byte(`{}`)
		}
		ram.bytes = 0
		ram.mu.Unlock()
		if err := publishClaudeElicitation(bundle, claudeElicitationEvent{SessionID: hookSIDOwn, Server: "synthetic", Message: "synthetic private message", Mode: "form"}); err == nil {
			t.Fatal("private elicitation succeeded after its worker memory capacity was reached")
		}
		if files := readClaudeElicitationFiles(bundle, time.Now()); len(files) != 0 {
			t.Fatalf("failed private relay created disk fallback: %+v", files)
		}
	})
	t.Run("envelope collision", func(t *testing.T) {
		bundle := newBundle(t)
		active := filepath.Join(bundle, "elicitation", "active")
		id := strings.Repeat("42", 16)
		if err := os.WriteFile(filepath.Join(active, id+".json.tmp"), []byte("owned temp"), 0o600); err != nil {
			t.Fatal(err)
		}
		previous := cryptorand.Reader
		cryptorand.Reader = fixedClaudeRandom{}
		t.Cleanup(func() { cryptorand.Reader = previous })
		if err := publishClaudeElicitation(bundle, claudeElicitationEvent{SessionID: hookSIDOwn, Server: "synthetic", Message: "synthetic private message", Mode: "form"}); err == nil {
			t.Fatal("private elicitation overwrote an owned temporary envelope")
		}
		if _, err := os.Stat(filepath.Join(active, id+".json")); !os.IsNotExist(err) {
			t.Fatalf("envelope collision published a final file: %v", err)
		}
	})
}

func TestClaudeContentFreeEnvelopeWriterRejectsCollisionsAndRenameFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envelope.json")
	if err := os.WriteFile(path+".tmp", []byte("owned temp"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudePermFileBytes(path, []byte(`{"synthetic":true}`)); err == nil {
		t.Fatal("existing temporary file was overwritten")
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudePermFileBytes(path, []byte(`{"synthetic":true}`)); err == nil {
		t.Fatal("rename over a directory unexpectedly succeeded")
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("failed rename retained its temporary file: %v", err)
	}
}
