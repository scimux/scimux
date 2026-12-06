package app

import (
	"bytes"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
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

func TestClaudePrivateEnvelopeWritersRejectCollisionsAndRenameFailures(t *testing.T) {
	for name, write := range map[string]func(string, []byte) error{
		"notification": writeClaudeNotifyEnvelope,
		"elicitation":  writeClaudeElicitationEnvelope,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "envelope.json")
			if err := os.WriteFile(path+".tmp", []byte("owned temp"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := write(path, []byte(`{"synthetic":true}`)); err == nil {
				t.Fatal("existing temporary file was overwritten")
			}
			if err := os.Remove(path + ".tmp"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := write(path, []byte(`{"synthetic":true}`)); err == nil {
				t.Fatal("rename over a directory unexpectedly succeeded")
			}
			if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
				t.Fatalf("failed rename retained its temporary file: %v", err)
			}
		})
	}
}
