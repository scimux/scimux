package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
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
	legacy := t.TempDir()
	if client, private, err := privateClaudeHookClient(legacy); err != nil || private || client != nil {
		t.Fatalf("legacy hook client = %v %v %v", client, private, err)
	}
	if private, err := privateClaudeHookDelete(legacy, "notification", "id"); err != nil || private {
		t.Fatalf("legacy hook delete = %v %v", private, err)
	}
	fileBundle := filepath.Join(t.TempDir(), "bundle-file")
	if err := os.WriteFile(fileBundle, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, private, err := privateClaudeHookPolicy(fileBundle); err == nil || !private {
		t.Fatalf("non-directory hook bundle did not fail closed: private=%v err=%v", private, err)
	}
}

func TestPrivateClaudeHookPolicyRejectsPermissiveNonemptyAndIncompleteOwners(t *testing.T) {
	for _, tc := range []struct {
		name       string
		markerMode os.FileMode
		marker     string
		nodeID     string
		dataDir    string
	}{
		{name: "permissive marker", markerMode: 0o644, nodeID: "synthetic-node", dataDir: t.TempDir()},
		{name: "nonempty marker", markerMode: 0o600, marker: "synthetic marker text", nodeID: "synthetic-node", dataDir: t.TempDir()},
		{name: "missing node", markerMode: 0o600, dataDir: t.TempDir()},
		{name: "missing data directory", markerMode: 0o600, nodeID: "synthetic-node"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := t.TempDir()
			if err := os.WriteFile(filepath.Join(bundle, "private-history"), []byte(tc.marker), tc.markerMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(bundle, "private-history"), tc.markerMode); err != nil {
				t.Fatal(err)
			}
			writePrivateHookCaps(t, bundle, claudeHookCapabilities{
				PrivateHistory: true, Exec: "/synthetic/hook", NodeID: tc.nodeID, DataDir: tc.dataDir,
			})
			if _, private, err := privateClaudeHookPolicy(bundle); err == nil || !private {
				t.Fatalf("invalid marker/owner accepted: private=%v err=%v", private, err)
			}
		})
	}
	bundle := t.TempDir()
	if err := os.Mkdir(filepath.Join(bundle, "private-history"), 0o700); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic/hook", NodeID: "synthetic-node", DataDir: t.TempDir()})
	if _, private, err := privateClaudeHookPolicy(bundle); err == nil || !private {
		t.Fatalf("nonregular private marker accepted: private=%v err=%v", private, err)
	}
}

func TestConfigurePrivateClaudeHistoryRequiresHookExecutableCapability(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.geniesPath = filepath.Join(t.TempDir(), "genies.json")
	a.claudeHooksRoot = t.TempDir()
	private := false
	g, err := a.createGenie(genieInput{Name: "Quiet", Harness: "claude", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	const nodeID, hookID = "synthetic-private-node", "synthetic-hook"
	if err := a.setGenieNodeID(g.ID, nodeID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	if a.claudeHooks == nil {
		a.claudeHooks = make(map[string]string)
	}
	a.claudeHooks[nodeID] = hookID
	a.mu.Unlock()
	bundle := filepath.Join(a.claudeHooksDir(), hookID)
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{Permission: 1, PrivateHistory: false})
	if err := a.configureClaudeHookHistoryPolicy(nodeID, hookID); err == nil {
		t.Fatal("private hook policy accepted a capability record without an executable")
	}
}

func TestPrivateClaudeHookClientAndPayloadHelpersFailClosedWithoutOwner(t *testing.T) {
	data := t.TempDir()
	bundle := filepath.Join(data, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic/hook", NodeID: "missing-worker", DataDir: data})
	client, private, err := privateClaudeHookClient(bundle)
	if client != nil {
		_ = client.Close()
	}
	if err == nil || !private {
		t.Fatalf("unavailable owner client = %v %v %v", client != nil, private, err)
	}
	canary := []byte(`{"message":"synthetic private refusal"}`)
	if gotPrivate, err := privateClaudeHookPut(bundle, "notification", "request-1", canary); !gotPrivate || err == nil {
		t.Fatalf("unavailable owner accepted private put: private=%v err=%v", gotPrivate, err)
	}
	if gotPrivate, payload, found, err := privateClaudeHookRead(bundle, "notification", "request-1"); !gotPrivate || found || err == nil || len(payload) != 0 {
		t.Fatalf("unavailable owner read = private=%v payload=%s found=%v err=%v", gotPrivate, payload, found, err)
	}
	if gotPrivate, err := privateClaudeHookDelete(bundle, "notification", "request-1"); !gotPrivate || err == nil {
		t.Fatalf("unavailable owner delete: private=%v err=%v", gotPrivate, err)
	}
	assertTreeOmitsCanary(t, bundle, "synthetic private refusal")
}

func TestClaudeHookPayloadHarnessRequiresLiveMemoryAndOwnedBundle(t *testing.T) {
	var nilHarness *claudeSessionHarness
	if got := nilHarness.hookBundlePath(); got != "" {
		t.Fatalf("nil harness bundle = %q", got)
	}
	appWithoutNode := newTestApp(t, &fakeTmux{})
	h := &claudeSessionHarness{app: appWithoutNode}
	if got := h.hookBundlePath(); got != "" {
		t.Fatalf("empty node bundle = %q", got)
	}
	h.nodeID = "synthetic-node"
	if got := h.hookBundlePath(); got != "" {
		t.Fatalf("unowned node bundle = %q", got)
	}
	for _, operation := range []struct {
		name string
		call func() error
	}{
		{"put", func() error {
			return h.PutClaudeHookPayload(context.Background(), "notification", "request-1", json.RawMessage(`{}`))
		}},
		{"delete", func() error { return h.DeleteClaudeHookPayload(context.Background(), "notification", "request-1") }},
	} {
		if err := operation.call(); err == nil {
			t.Fatalf("%s succeeded without a live memory owner", operation.name)
		}
	}
	h.memoryLog = sessionlog.NewMemory()
	if err := h.PutClaudeHookPayload(context.Background(), "notification", "request-1", json.RawMessage(`{}`)); err == nil {
		t.Fatal("put succeeded without an owned hook bundle")
	}
	if _, _, err := h.ReadClaudeHookPayload(context.Background(), "notification", "request-1"); err == nil {
		t.Fatal("read succeeded without an owned hook bundle")
	}
	if err := h.DeleteClaudeHookPayload(context.Background(), "notification", "request-1"); err == nil {
		t.Fatal("delete succeeded without an owned hook bundle")
	}
}

func TestPrivateClaudeHookClientRejectsWorkerIdentityMismatch(t *testing.T) {
	data := t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	const nodeID = "identity-fence"
	bundle := filepath.Join(data, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, NodeID: nodeID, DataDir: data})
	serverIdentity := sessionworker.Identity{WorkerID: "actual-worker", Agent: "claude", Build: "test"}
	harness := &claudeSessionHarness{nodeID: nodeID, memoryLog: sessionlog.NewMemory()}
	serverDir, err := os.MkdirTemp("/tmp", "ghid-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(serverDir) })
	server, err := sessionworker.Listen(serverDir, serverIdentity, harness)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	registration, err := sessionworker.Claim(data, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	defer registration.Close()
	locator := sessionworker.Locator{
		Identity: sessionworker.Identity{WorkerID: "different-worker", Agent: "claude", Build: "test"},
		NodeID:   nodeID, PID: os.Getpid(), Link: server.Link(),
	}
	if err := registration.Publish(locator); err != nil {
		t.Fatal(err)
	}
	client, private, err := privateClaudeHookClient(bundle)
	if client != nil {
		_ = client.Close()
	}
	if err == nil || !private || !strings.Contains(err.Error(), "worker hello does not match locator identity") {
		t.Fatalf("mismatched worker identity accepted: client=%v private=%v err=%v", client != nil, private, err)
	}
}

type legacyClaudeHookHarness struct{ sessionworker.Harness }

func TestPrivateClaudeHookClientRefusesWorkerWithoutMemoryCapability(t *testing.T) {
	data := t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	const nodeID = "unsupported-hook-relay"
	bundle := filepath.Join(data, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, NodeID: nodeID, DataDir: data})
	serverDir, err := os.MkdirTemp("/tmp", "ghcap-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(serverDir) })
	identity := sessionworker.Identity{WorkerID: "unsupported-owner", Agent: "claude", Build: "test"}
	server, err := sessionworker.Listen(serverDir, identity, &legacyClaudeHookHarness{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	registration, err := sessionworker.Claim(data, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	defer registration.Close()
	if err := registration.Publish(sessionworker.Locator{Identity: identity, NodeID: nodeID, PID: os.Getpid(), Link: server.Link()}); err != nil {
		t.Fatal(err)
	}
	client, private, err := privateClaudeHookClient(bundle)
	if client != nil {
		_ = client.Close()
	}
	if err == nil || !private || !strings.Contains(err.Error(), "private Claude hook relay unsupported") {
		t.Fatalf("unsupported private hook relay = client %v private %v err %v", client != nil, private, err)
	}
}

func TestPrivateClaudeHookRelayCapabilityRequiresBothOptionalFeatures(t *testing.T) {
	for _, tc := range []struct {
		name string
		have map[string]bool
		want bool
	}{
		{name: "legacy compatible worker omits private history", have: map[string]bool{sessionworker.CapabilityClaudeHookMemoryV1: true}},
		{name: "worker omits hook memory", have: map[string]bool{sessionworker.CapabilityPrivateHistoryV1: true}},
		{name: "worker advertises both", have: map[string]bool{sessionworker.CapabilityPrivateHistoryV1: true, sessionworker.CapabilityClaudeHookMemoryV1: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := privateClaudeHookRelaySupported(tc.have); got != tc.want {
				t.Fatalf("relay support = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPrivateClaudeHookClientRejectsCompatibleHelloWithoutPrivateHistory(t *testing.T) {
	data := t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	const nodeID = "legacy-compatible-owner"
	bundle := filepath.Join(data, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, NodeID: nodeID, DataDir: data})

	identity := sessionworker.Identity{WorkerID: "compatible-legacy-worker", Agent: "claude", Build: "synthetic"}
	parent := t.TempDir()
	socket := filepath.Join(parent, "worker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	token := "synthetic-capability-token"
	capabilities := sessionworker.CurrentCapabilities()
	legacy := capabilities[:0]
	for _, capability := range capabilities {
		if capability != sessionworker.CapabilityPrivateHistoryV1 {
			legacy = append(legacy, capability)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/hello", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Scimux-Worker-Token") != token {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(sessionworker.Hello{
			Identity: identity, Major: sessionworker.ProtocolMajor, Minor: sessionworker.ProtocolMinor, Capabilities: legacy,
		})
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	registration, err := sessionworker.Claim(data, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	defer registration.Close()
	if err := registration.Publish(sessionworker.Locator{
		Identity: identity, NodeID: nodeID, PID: os.Getpid(),
		Link: sessionworker.Link{Socket: socket, Token: token},
	}); err != nil {
		t.Fatal(err)
	}
	client, private, err := privateClaudeHookClient(bundle)
	if client != nil {
		_ = client.Close()
	}
	if err == nil || !private || !strings.Contains(err.Error(), "private Claude hook relay unsupported") {
		t.Fatalf("compatible worker without optional private capability = client %v private %v err %v", client != nil, private, err)
	}
}

func TestPrivateClaudePayloadPutRejectsMissingBundleBeforeAllocatingMemory(t *testing.T) {
	if err := privateClaudePayloadPutLocal("", "notification", "request-1", []byte(`{"synthetic":true}`)); err == nil {
		t.Fatal("private hook payload accepted without a bundle owner")
	}
}

func TestPrivateClaudePayloadMemoryEnforcesValidationAndLifecycleCaps(t *testing.T) {
	bundle := t.TempDir()
	if claudeHookPayloadRAMFor("", true) != nil {
		t.Fatal("empty bundle allocated RAM")
	}
	for _, tc := range []struct {
		kind, id string
		payload  []byte
	}{
		{"unknown", "id", []byte(`{}`)}, {"notification", "../id", []byte(`{}`)}, {"notification", "id", nil}, {"notification", "id", []byte(`not-json`)},
		{"notification", "large", []byte(`"` + strings.Repeat("x", 1<<20) + `"`)},
	} {
		if err := privateClaudePayloadPutLocal(bundle, tc.kind, tc.id, tc.payload); err == nil {
			t.Fatalf("invalid payload accepted: kind=%q id=%q bytes=%d", tc.kind, tc.id, len(tc.payload))
		}
	}
	if _, found := privateClaudePayloadReadLocal(bundle, "notification", "missing"); found {
		t.Fatal("read from absent RAM found a payload")
	}
	privateClaudePayloadDeleteLocal(bundle, "notification", "missing")
	privateClaudePayloadDeleteLocal(bundle, "bad", "../bad")
	ram := claudeHookPayloadRAMFor(bundle, true)
	ram.mu.Lock()
	ram.values = make(map[string][]byte, claudeHookPayloadMaxItems)
	for i := 0; i < claudeHookPayloadMaxItems; i++ {
		ram.values[claudeHookPayloadKey("notification", fmt.Sprintf("id-%d", i))] = []byte(`{}`)
	}
	ram.mu.Unlock()
	if err := privateClaudePayloadPutLocal(bundle, "notification", "overflow", []byte(`{}`)); err == nil {
		t.Fatal("payload item cap was not enforced")
	}
	ram.mu.Lock()
	ram.values = map[string][]byte{claudeHookPayloadKey("notification", "existing"): []byte(`{}`)}
	ram.bytes = claudeHookPayloadMaxBytes
	ram.mu.Unlock()
	if err := privateClaudePayloadPutLocal(bundle, "notification", "existing", []byte(`{"larger":true}`)); err == nil {
		t.Fatal("payload byte cap was not enforced")
	}
	if err := privateClaudePayloadPutLocal(bundle, "notification", "existing", []byte(`{"ok":true}`)); err == nil {
		t.Fatal("inconsistent byte accounting was accepted")
	}
	ram.mu.Lock()
	ram.values = map[string][]byte{claudeHookPayloadKey("notification", "existing"): []byte(`{}`)}
	ram.bytes = 2
	ram.mu.Unlock()
	if err := privateClaudePayloadPutLocal(bundle, "notification", "existing", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("same-key replacement below cap failed: %v", err)
	}
	got, found := privateClaudePayloadReadLocal(bundle, "notification", "existing")
	if !found || string(got) != `{"ok":true}` {
		t.Fatalf("local payload read = %s found=%v", got, found)
	}
	got[0] = 'x'
	if copy, _ := privateClaudePayloadReadLocal(bundle, "notification", "existing"); string(copy) != `{"ok":true}` {
		t.Fatal("local payload reader returned a mutable alias")
	}
	clearPrivateClaudePayloads(bundle)
	if count := len(claudeHookPayloadRAMFor(bundle, false).values); count != 0 {
		t.Fatalf("clear retained %d private payloads", count)
	}
	privateClaudePayloadDeleteLocal(bundle, "notification", "existing")
	clearPrivateClaudePayloads(filepath.Join(bundle, "missing"))
	if _, found := privateClaudePayloadReadLocal(bundle, "bad", "id"); found {
		t.Fatal("invalid kind read succeeded")
	}
}

func TestPrivateClaudeHookDeleteFailsWhenWorkerOwnerIsUnavailable(t *testing.T) {
	bundle := t.TempDir()
	writePrivateHookCaps(t, bundle, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic", NodeID: "owner-gone", DataDir: t.TempDir()})
	if err := os.WriteFile(filepath.Join(bundle, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	claudeHookPayloadRAMs.Delete(bundle)
	private, err := privateClaudeHookDelete(bundle, "notification", "request-id")
	if err == nil || !private {
		t.Fatalf("delete without a live owner = private %v, err %v", private, err)
	}
}

func TestClaudePrivateTypedPermissionReadersRejectUnidentifiedPaths(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		filepath.Join(root, "not-an-answer.json"),
		filepath.Join(root, "perm", "ans", "not-json.txt"),
		filepath.Join(root, "other", "req", "not-perm.json"),
	} {
		if _, ok := readClaudePermAnswer(path); ok {
			t.Fatalf("answer reader accepted an unidentified path %q", path)
		}
		if _, ok := readClaudePermRequestFile(path); ok {
			t.Fatalf("request reader accepted an unidentified path %q", path)
		}
	}
}

func TestClaudeHarnessTypedPayloadAPIRequiresMemoryAndHookOwner(t *testing.T) {
	var nilHarness *claudeSessionHarness
	if nilHarness.hookBundlePath() != "" {
		t.Fatal("nil harness returned a hook bundle")
	}
	emptyHarness := &claudeSessionHarness{}
	if emptyHarness.hookBundlePath() != "" {
		t.Fatal("harness without a node returned a hook bundle")
	}
	if err := emptyHarness.PutClaudeHookPayload(context.Background(), "notification", "id", json.RawMessage(`{}`)); err == nil {
		t.Fatal("harness without private memory accepted a payload")
	}
	if _, _, err := emptyHarness.ReadClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without private memory read a payload")
	}
	if err := emptyHarness.DeleteClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without private memory deleted a payload")
	}
	if err := nilHarness.PutClaudeHookPayload(context.Background(), "notification", "id", json.RawMessage(`{}`)); err == nil {
		t.Fatal("nil harness accepted a private payload")
	}
	if _, _, err := nilHarness.ReadClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("nil harness read a private payload")
	}
	if err := nilHarness.DeleteClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("nil harness deleted a private payload")
	}
	if _, _, _, _, _, err := nilHarness.ReadPrivateEvents(context.Background(), 0, 1, 0, 0); err == nil {
		t.Fatal("nil harness read private events")
	}
	h := &claudeSessionHarness{memoryLog: sessionlog.NewMemory()}
	if err := h.PutClaudeHookPayload(context.Background(), "notification", "id", json.RawMessage(`{}`)); err == nil {
		t.Fatal("harness without a node accepted a private payload")
	}
	if _, _, err := h.ReadClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without a node read a private payload")
	}
	if err := h.DeleteClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without a node deleted a private payload")
	}
	a := newTestApp(t, &fakeTmux{})
	h = &claudeSessionHarness{app: a, nodeID: "node-1", memoryLog: sessionlog.NewMemory()}
	if err := h.PutClaudeHookPayload(context.Background(), "notification", "id", json.RawMessage(`{}`)); err == nil {
		t.Fatal("harness without a hook identity accepted a private payload")
	}
	if _, _, err := h.ReadClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without a hook identity read a private payload")
	}
	if err := h.DeleteClaudeHookPayload(context.Background(), "notification", "id"); err == nil {
		t.Fatal("harness without a hook identity deleted a private payload")
	}
	a.mu.Lock()
	a.claudeHooks = map[string]string{h.nodeID: "hook-payload-api"}
	a.mu.Unlock()
	if _, _, err := h.ReadClaudeHookPayload(context.Background(), "invalid", "id"); err == nil {
		t.Fatal("invalid hook payload kind accepted")
	}
	if _, _, err := h.ReadClaudeHookPayload(context.Background(), "notification", "../id"); err == nil {
		t.Fatal("invalid hook payload id accepted")
	}
	if err := h.PutClaudeHookPayload(context.Background(), "notification", "id", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.DeleteClaudeHookPayload(context.Background(), "notification", "id"); err != nil {
		t.Fatal(err)
	}
	bundle := h.hookBundlePath()
	if _, found := privateClaudePayloadReadLocal(bundle, "notification", "../unsafe"); found {
		t.Fatal("local RAM reader accepted an unsafe payload identity")
	}
	privateClaudePayloadDeleteLocal(bundle, "notification", "../unsafe")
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
	empty := filepath.Join(parent, "empty.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateSessionLogIdentity(empty, node); err != nil {
		t.Fatalf("empty canonical path rejected: %v", err)
	}
	if err := ensurePrivateSessionLogIdentity(canonical, node); err != nil {
		t.Fatal(err)
	}
	if events := sessionlog.ReadEvents(canonical); len(events) != 1 || events[0].T != "meta" || events[0].Text != "" {
		t.Fatalf("canonical identity = %#v", events)
	}
	if err := ensurePrivateSessionLogIdentity(canonical, node); err != nil {
		t.Fatalf("valid existing canonical header rejected: %v", err)
	}
	identityEvent := sessionlog.NewMeta(node.ID, node.Agent, node.Model, node.Effort, node.Dir)
	for _, tc := range []struct {
		name   string
		mutate func(*sessionlog.Event)
	}{
		{"missing-time", func(e *sessionlog.Event) { e.Time = "" }},
		{"text", func(e *sessionlog.Event) { e.Text = "synthetic body" }},
		{"tool", func(e *sessionlog.Event) { e.Tool = &sessionlog.ToolEvent{Title: "synthetic tool"} }},
		{"usage", func(e *sessionlog.Event) { e.Usage = &sessionlog.UsageEvent{Used: 1} }},
		{"missing-meta", func(e *sessionlog.Event) { e.Meta = nil }},
		{"foreign-node", func(e *sessionlog.Event) { e.Meta.Node = "other-node" }},
		{"foreign-agent", func(e *sessionlog.Event) { e.Meta.Agent = "other-agent" }},
		{"foreign-model", func(e *sessionlog.Event) { e.Meta.Model = "other-model" }},
		{"foreign-effort", func(e *sessionlog.Event) { e.Meta.Effort = "other-effort" }},
		{"foreign-dir", func(e *sessionlog.Event) { e.Meta.Dir = "/other" }},
		{"missing-uid", func(e *sessionlog.Event) { e.Meta.UID = "" }},
		{"missing-created", func(e *sessionlog.Event) { e.Meta.Created = "" }},
		{"source", func(e *sessionlog.Event) { e.Source = &sessionlog.SourceEvent{SessionID: "synthetic"} }},
		{"mark", func(e *sessionlog.Event) { e.Mark = &sessionlog.MarkEvent{Off: 1} }},
		{"asset", func(e *sessionlog.Event) { e.Asset = &sessionlog.AssetEvent{ID: "synthetic"} }},
		{"asset-import", func(e *sessionlog.Event) { e.AssetImport = &sessionlog.AssetImportEvent{Ref: "synthetic"} }},
		{"station", func(e *sessionlog.Event) { e.Station = &sessionlog.StationEvent{Title: "synthetic"} }},
		{"attention", func(e *sessionlog.Event) { e.Attention = &sessionlog.AttentionEvent{Status: "start"} }},
		{"decision", func(e *sessionlog.Event) { e.Decision = &sessionlog.DecisionEvent{Title: "synthetic"} }},
		{"stop-reason", func(e *sessionlog.Event) { e.StopReason = "synthetic" }},
		{"error", func(e *sessionlog.Event) { e.Error = "synthetic" }},
		{"provenance", func(e *sessionlog.Event) { e.Prov = json.RawMessage(`{"synthetic":true}`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := identityEvent
			meta := *identityEvent.Meta
			event.Meta = &meta
			tc.mutate(&event)
			path := filepath.Join(t.TempDir(), "candidate.jsonl")
			raw, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := ensurePrivateSessionLogIdentity(path, node); err == nil {
				t.Fatalf("noncanonical %s record was accepted", tc.name)
			}
		})
	}
	denied := filepath.Join(parent, "denied")
	if err := os.Mkdir(denied, 0o700); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(denied, "log.jsonl")
	if err := os.Symlink(filepath.Base(loop), loop); err != nil {
		t.Fatal(err)
	}
	statErr := ensurePrivateSessionLogIdentity(loop, node)
	if statErr == nil {
		t.Fatal("unresolvable canonical path did not fail closed")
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
	if err := a.configureClaudeHookHistoryPolicy("uncertain-node", "safe-hook"); err == nil {
		t.Fatal("damaged Genie store selected durable Claude hook policy")
	}
	if err := a.configureClaudeHookHistoryPolicy("", "hook"); err == nil {
		t.Fatal("empty owner accepted")
	}
	if err := a.configureClaudeHookHistoryPolicy("node", "../hook"); err == nil {
		t.Fatal("unsafe hook identity accepted")
	}
}

func TestClaudeHarnessExistingPaneSelectsPrivateHistoryBeforeRecovery(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	n := &Node{ID: "existing-private", Agent: "claude", Title: "Existing", SessionID: "session-1", Dir: "/synthetic"}
	a.mu.Lock()
	a.nodes = append(a.nodes, n)
	a.byID[n.ID] = n
	a.mu.Unlock()
	if err := os.WriteFile(a.geniesPath, []byte(`{"private_history_nodes":["existing-private"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := testClaudeSessionHarness(a, n.ID)
	req := sessionworker.LaunchRequest{NodeID: n.ID, Agent: "claude", Dir: n.Dir, Title: n.Title, Existing: true, SessionID: n.SessionID}
	if _, err := h.Launch(context.Background(), req); err != nil {
		t.Fatalf("legacy omitted choice recovery: %v", err)
	}
	if h.memoryLog == nil {
		t.Fatal("private worker recovery started without a RAM history sink")
	}
	if events := sessionlog.ReadEvents(a.sessionLogPath(n.ID)); len(events) != 1 || events[0].T != "meta" {
		t.Fatalf("private recovery log contains more than identity metadata: %#v", events)
	}
	if err := h.Stop(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	badApp := newTestApp(t, &fakeTmux{})
	badNode := &Node{ID: "bad-existing", Agent: "claude", Title: "Existing", SessionID: "session-2", Dir: "/synthetic"}
	badApp.mu.Lock()
	badApp.nodes = append(badApp.nodes, badNode)
	badApp.byID[badNode.ID] = badNode
	badApp.mu.Unlock()
	if err := os.WriteFile(badApp.geniesPath, []byte(`not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	badHarness := testClaudeSessionHarness(badApp, badNode.ID)
	if _, err := badHarness.Launch(context.Background(), sessionworker.LaunchRequest{NodeID: badNode.ID, Agent: "claude", Dir: badNode.Dir, Title: badNode.Title, Existing: true, SessionID: badNode.SessionID}); err == nil {
		t.Fatal("recovery proceeded without a readable history policy")
	}
}

func TestClaudeHarnessExistingPrivateRecoveryRefusesConversationLog(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	n := &Node{ID: "private-log-refusal", Agent: "claude", Title: "Existing", SessionID: "session-1", Dir: "/synthetic"}
	a.mu.Lock()
	a.nodes = append(a.nodes, n)
	a.byID[n.ID] = n
	a.mu.Unlock()
	logPath := a.sessionLogPath(n.ID)
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := (&sessionlog.Writer{Path: logPath}).Append(sessionlog.Event{T: "assistant", Text: "synthetic old history"}); err != nil {
		t.Fatal(err)
	}
	private := false
	h := testClaudeSessionHarness(a, n.ID)
	req := sessionworker.LaunchRequest{NodeID: n.ID, Agent: "claude", Dir: n.Dir, Title: n.Title, Existing: true, SessionID: n.SessionID, SaveHistory: &private}
	if _, err := h.Launch(context.Background(), req); err == nil {
		t.Fatal("private recovery rebound an existing conversation log")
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
	memory := sessionlog.NewMemory()
	unbind, err := sessionlog.BindMemoryWriter(a.sessionLogPath("node-1"), memory)
	if err != nil {
		t.Fatal(err)
	}
	defer unbind()
	if err := privateClaudePayloadPutLocal(bundle, "notification", "clear-test", []byte(`{"synthetic":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-1"); err != nil {
		t.Fatalf("policy refresh with bound worker memory: %v", err)
	}
	if err := memory.Append(sessionlog.NewClearSource("synthetic")); err != nil {
		t.Fatal(err)
	}
	if _, found := privateClaudePayloadReadLocal(bundle, "notification", "clear-test"); found {
		t.Fatal("validated private clear retained its paired Claude notification payload")
	}
	if _, private, err := privateClaudeHookPolicy(bundle); err != nil || !private {
		t.Fatalf("published private policy = %v %v", private, err)
	}
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-1"); err != nil {
		t.Fatalf("valid existing marker/capability rejected: %v", err)
	}
	marker := filepath.Join(bundle, "private-history")
	if err := os.WriteFile(marker, []byte("not-empty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-1"); err == nil {
		t.Fatal("non-empty private marker accepted")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	badBundle := filepath.Join(a.claudeHooksDir(), "hook-is-file")
	if err := os.WriteFile(badBundle, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-is-file"); err == nil {
		t.Fatal("non-directory hook bundle path did not fail closed")
	}
	missingTarget := filepath.Join(t.TempDir(), "not-created")
	a.claudeHooksRoot = filepath.Dir(missingTarget)
	if err := os.Symlink(missingTarget, filepath.Join(a.claudeHooksRoot, "hook-broken")); err != nil {
		t.Fatal(err)
	}
	if err := a.configureClaudeHookHistoryPolicy("node-1", "hook-broken"); err == nil {
		t.Fatal("missing symlink target did not make marker creation fail closed")
	}
}

func TestPrivateClaudeTypedReadersFailClosedWithoutLiveOwner(t *testing.T) {
	bundle := interactionBundle(t)
	if err := os.MkdirAll(filepath.Join(bundle, "perm", "req"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "perm", "ans"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "perm", "interact", "req"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "perm", "interact", "ans"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "perm", "interact", "standing"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "perm"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "elicitation", "active"), 0o700); err != nil {
		t.Fatal(err)
	}
	enablePrivateHookMemoryFixture(t, bundle)
	const id = "request-1"
	if err := writeClaudePermFile(filepath.Join(bundle, "perm", "req", id+".json"), claudePermRequest{Lease: "lease", ID: id}); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudePermFile(filepath.Join(bundle, "perm", "ans", id+".json"), claudePermAnswer{Lease: "lease", ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readClaudePermRequestFile(filepath.Join(bundle, "perm", "req", id+".json")); !ok {
		t.Fatal("private request did not hydrate while worker was live")
	}
	if _, ok := readClaudePermAnswer(filepath.Join(bundle, "perm", "ans", id+".json")); !ok {
		t.Fatal("private answer did not hydrate while worker was live")
	}
	for _, kind := range []string{"permission-request", "permission-answer"} {
		privateClaudePayloadDeleteLocal(bundle, kind, "missing-"+kind)
		path := filepath.Join(bundle, "perm", map[string]string{"permission-request": "req", "permission-answer": "ans"}[kind], "missing-"+kind+".json")
		if err := writeClaudePermFileBytes(path, []byte(`{"id":"missing-`+kind+`"}`)); err != nil {
			t.Fatal(err)
		}
		if kind == "permission-request" {
			if _, ok := readClaudePermRequestFile(path); ok {
				t.Fatal("request without worker RAM payload was accepted")
			}
		} else if _, ok := readClaudePermAnswer(path); ok {
			t.Fatal("answer without worker RAM payload was accepted")
		}
	}
	for _, tc := range []struct {
		kind string
		path string
		read func(string) bool
	}{
		{"permission-request", filepath.Join(bundle, "perm", "req", id+".json"), func(path string) bool { _, ok := readClaudePermRequestFile(path); return ok }},
		{"permission-answer", filepath.Join(bundle, "perm", "ans", id+".json"), func(path string) bool { _, ok := readClaudePermAnswer(path); return ok }},
	} {
		for _, payload := range []string{"[]", `{"id":"foreign-request"}`} {
			if err := privateClaudePayloadPutLocal(bundle, tc.kind, id, []byte(payload)); err != nil {
				t.Fatal(err)
			}
			if tc.read(tc.path) {
				t.Fatalf("private %s accepted malformed or foreign-owner RAM payload %s", tc.kind, payload)
			}
		}
	}
	standing := claudeStandingQuestion{ID: id, SessionID: hookSIDOwn, BundleID: filepath.Base(bundle), Tool: "AskUserQuestion", Digest: "synthetic-digest", Status: standingOutstanding}
	if err := writeClaudePermFile(filepath.Join(bundle, "perm", "interact", "standing", id+".json"), standing); err != nil {
		t.Fatal(err)
	}
	if _, ok := readStandingQuestion(bundle, id); !ok {
		t.Fatal("private standing question did not hydrate while worker was live")
	}
	for _, tc := range []struct {
		id, raw string
	}{
		{"foreign-standing", `{"id":"another-id","status":"outstanding"}`},
		{"empty-standing-status", `{"id":"empty-standing-status","status":""}`},
	} {
		path := filepath.Join(bundle, "perm", "interact", "standing", tc.id+".json")
		if err := writeClaudePermFileBytes(path, []byte(tc.raw)); err != nil {
			t.Fatal(err)
		}
		if _, ok := readStandingQuestion(bundle, tc.id); ok {
			t.Fatalf("standing envelope with invalid identity/status %q was accepted", tc.id)
		}
	}
	missingStanding := claudeStandingQuestion{ID: "missing-standing", SessionID: hookSIDOwn, BundleID: filepath.Base(bundle), Tool: "AskUserQuestion", Digest: "synthetic", Status: standingOutstanding}
	missingStandingPath := filepath.Join(bundle, "perm", "interact", "standing", missingStanding.ID+".json")
	if err := writeClaudePermFile(missingStandingPath, missingStanding); err != nil {
		t.Fatal(err)
	}
	privateClaudePayloadDeleteLocal(bundle, "standing-question", missingStanding.ID)
	if _, ok := readStandingQuestion(bundle, missingStanding.ID); ok {
		t.Fatal("content-free standing envelope hydrated without its RAM payload")
	}
	malformedStandingPath := filepath.Join(bundle, "perm", "interact", "standing", "malformed-standing.json")
	if err := writeClaudePermFileBytes(malformedStandingPath, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if _, ok := readStandingQuestion(bundle, "malformed-standing"); ok {
		t.Fatal("malformed standing envelope was accepted as an ordinary record")
	}
	if err := publishInteractionRequest(bundle, claudePermissionEvent{SessionID: hookSIDOwn, ToolName: "AskUserQuestion"}, id, claudeInteractionModel{Tool: "AskUserQuestion", Original: json.RawMessage(`{"question":"synthetic"}`)}, time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := readInteractionRequest(bundle, id); err != nil {
		t.Fatal(err)
	}
	privateClaudePayloadDeleteLocal(bundle, "interaction-request", id)
	if _, err := readInteractionRequest(bundle, id); !errors.Is(err, errInteractionConflict) {
		t.Fatalf("interaction request without worker payload error = %v", err)
	}
	if err := privateClaudePayloadPutLocal(bundle, "interaction-request", id, []byte(`{"id":"`+id+`"}`)); err != nil {
		t.Fatal(err)
	}
	if err := privateClaudePayloadPutLocal(bundle, "interaction-request", id, []byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	if _, err := readInteractionRequest(bundle, id); !errors.Is(err, errInteractionBadRequest) {
		t.Fatalf("wrong-shaped private request error = %v", err)
	}
	if err := privateClaudePayloadPutLocal(bundle, "interaction-request", id, []byte(`{"id":"`+id+`"}`)); err != nil {
		t.Fatal(err)
	}
	if err := privateClaudePayloadPutLocal(bundle, "interaction-request", "mismatch", []byte(`{"id":"other"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := readInteractionRequest(bundle, "mismatch"); err == nil {
		t.Fatal("interaction request with mismatched owner id was accepted")
	}
	if err := privateClaudePayloadPutLocal(bundle, "interaction-answer", id, []byte(`{"answer":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := readInteractionAns(bundle, id); err != nil {
		t.Fatal(err)
	}
	privateClaudePayloadDeleteLocal(bundle, "interaction-answer", id)
	if _, err := readInteractionAns(bundle, id); !errors.Is(err, errInteractionConflict) {
		t.Fatalf("interaction answer without worker payload error = %v", err)
	}
	const title = "synthetic title"
	if err := writeClaudePermFile(filepath.Join(bundle, "perm", "visible.json"), claudeVisibleEpoch{Epoch: "epoch-1", Session: hookSIDOwn, Title: title}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readClaudeVisibleEpoch(filepath.Join(bundle, "perm")); !ok {
		t.Fatal("private visible epoch did not hydrate while worker was live")
	}
	if err := privateClaudePayloadPutLocal(bundle, "permission-answer", "wrong-answer", []byte(`{"id":"other"}`)); err != nil {
		t.Fatal(err)
	}
	wrongAnswerPath := filepath.Join(bundle, "perm", "ans", "wrong-answer.json")
	if err := writeClaudePermFileBytes(wrongAnswerPath, []byte(`{"id":"wrong-answer"}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := readClaudePermAnswer(wrongAnswerPath); ok {
		t.Fatal("permission answer with a mismatched request id was accepted")
	}
	if err := privateClaudePayloadPutLocal(bundle, "permission-request", "wrong-request", []byte(`{"id":"other"}`)); err != nil {
		t.Fatal(err)
	}
	wrongRequestPath := filepath.Join(bundle, "perm", "req", "wrong-request.json")
	if err := writeClaudePermFileBytes(wrongRequestPath, []byte(`{"id":"wrong-request"}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := readClaudePermRequestFile(wrongRequestPath); ok {
		t.Fatal("permission request with a mismatched owner id was accepted")
	}
	e := claudeElicitationEvent{HookEventName: "Elicitation", SessionID: hookSIDOwn, Server: "synthetic", Message: "synthetic message", Mode: "form", ObservedAt: time.Now().UTC()}
	if err := publishClaudeElicitation(bundle, e); err != nil {
		t.Fatal(err)
	}
	if len(readClaudeElicitationFiles(bundle, time.Now())) != 1 {
		t.Fatal("private elicitation did not hydrate while worker was live")
	}
	claudeHookPayloadRAMs.Delete(bundle) // model worker death: there is no disk fallback.
	clearPrivateClaudePayloads(bundle)
	if _, ok := readClaudePermRequestFile(filepath.Join(bundle, "perm", "req", id+".json")); ok {
		t.Fatal("request was read from its content-free envelope after owner loss")
	}
	if _, ok := readClaudePermAnswer(filepath.Join(bundle, "perm", "ans", id+".json")); ok {
		t.Fatal("answer was read from its content-free envelope after owner loss")
	}
	if _, ok := readStandingQuestion(bundle, id); ok {
		t.Fatal("standing question was read after owner loss")
	}
	if _, err := readInteractionRequest(bundle, id); err == nil {
		t.Fatal("interaction request read succeeded after owner loss")
	}
	if _, err := readInteractionAns(bundle, id); err == nil {
		t.Fatal("interaction answer read succeeded after owner loss")
	}
	if _, ok := readClaudeVisibleEpoch(filepath.Join(bundle, "perm")); ok {
		t.Fatal("visible title was read from envelope after owner loss")
	}
	if got := readClaudeElicitationFiles(bundle, time.Now()); len(got) != 0 {
		t.Fatalf("elicitation payload survived worker loss: %#v", got)
	}
}

func TestClaudePermissionPayloadIdentityAndTypeStayBoundToCanonicalPaths(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "synthetic-hook")
	requestPath := filepath.Join(bundle, "perm", "req", "request-1.json")
	answerPath := filepath.Join(bundle, "perm", "ans", "answer-1.json")
	for _, tc := range []struct {
		path, dir, wantID string
		valid             bool
	}{
		{requestPath, "req", "request-1", true},
		{answerPath, "ans", "answer-1", true},
		{filepath.Join(bundle, "perm", "other", "request-1.json"), "req", "", false},
		{filepath.Join(bundle, "perm", "req", "bad..id.json"), "req", "", false},
		{filepath.Join(bundle, "perm", "req", "request-1.txt"), "req", "", false},
	} {
		gotBundle, gotID, ok := permissionPayloadIdentity(tc.path, tc.dir)
		if ok != tc.valid || (ok && (gotBundle != bundle || gotID != tc.wantID)) {
			t.Fatalf("permission identity(%q, %q) = %q %q %v", tc.path, tc.dir, gotBundle, gotID, ok)
		}
	}
	for _, tc := range []struct {
		path string
		v    any
		kind string
		ok   bool
	}{
		{requestPath, claudePermRequest{ID: "request-1"}, "permission-request", true},
		{answerPath, claudePermAnswer{ID: "answer-1"}, "permission-answer", true},
		{requestPath, claudeVisibleEpoch{Epoch: "epoch-1"}, "", false},
	} {
		_, _, kind, ok := permissionPayloadKind(tc.path, tc.v)
		if kind != tc.kind || ok != tc.ok {
			t.Fatalf("permission payload kind(%q, %T) = %q %v", tc.path, tc.v, kind, ok)
		}
	}
}

func TestClaudeContentProjectionRequiresCanonicalPermissionPath(t *testing.T) {
	bundle := t.TempDir()
	visible := claudeVisibleEpoch{Epoch: "synthetic-epoch", Session: "synthetic-session", Title: "synthetic title"}
	standing := claudeStandingQuestion{ID: "synthetic-question", SessionID: "synthetic-session", Status: standingOutstanding, Questions: []claudeStandingQuestionItem{{Text: "synthetic question"}}}
	for _, tc := range []struct {
		name string
		path string
		v    any
	}{
		{"visible wrong filename", filepath.Join(bundle, "perm", "epoch.json"), visible},
		{"visible wrong directory", filepath.Join(bundle, "other", "visible.json"), visible},
		{"standing wrong leaf directory", filepath.Join(bundle, "perm", "interact", "other", "question.json"), standing},
		{"standing wrong parent directory", filepath.Join(bundle, "perm", "other", "standing", "question.json"), standing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(filepath.Dir(tc.path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := writeClaudePermFile(tc.path, tc.v); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(raw) || len(raw) == 0 {
				t.Fatalf("ordinary typed record was not written as valid JSON: %q", raw)
			}
		})
	}
}

func TestClaudeHookPayloadHelpersFailClosedOnPolicyErrorsAndKeepLegacyMode(t *testing.T) {
	legacy := t.TempDir()
	if client, private, err := privateClaudeHookClient(legacy); err != nil || private || client != nil {
		t.Fatalf("legacy client = %v %v %v", client != nil, private, err)
	}
	if private, err := privateClaudeHookPut(legacy, "notification", "synthetic-id", []byte(`{"message":"synthetic"}`)); err != nil || private {
		t.Fatalf("legacy put = %v %v", private, err)
	}
	if private, payload, found, err := privateClaudeHookRead(legacy, "notification", "synthetic-id"); err != nil || private || found || len(payload) != 0 {
		t.Fatalf("legacy read = %v %q %v %v", private, payload, found, err)
	}
	if private, err := privateClaudeHookDelete(legacy, "notification", "synthetic-id"); err != nil || private {
		t.Fatalf("legacy delete = %v %v", private, err)
	}
	assertTreeOmitsCanary(t, legacy, `"message":"synthetic"`)

	uncertain := t.TempDir()
	if err := os.WriteFile(filepath.Join(uncertain, "private-history"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePrivateHookCaps(t, uncertain, claudeHookCapabilities{PrivateHistory: true, Exec: "/synthetic/hook"})
	for _, call := range []struct {
		name string
		run  func() (bool, error)
	}{
		{"client", func() (bool, error) {
			c, p, e := privateClaudeHookClient(uncertain)
			if c != nil {
				_ = c.Close()
			}
			return p, e
		}},
		{"put", func() (bool, error) {
			return privateClaudeHookPut(uncertain, "notification", "synthetic-id", []byte(`{"message":"private-canary"}`))
		}},
		{"delete", func() (bool, error) { return privateClaudeHookDelete(uncertain, "notification", "synthetic-id") }},
	} {
		t.Run(call.name, func(t *testing.T) {
			if private, err := call.run(); !private || err == nil {
				t.Fatalf("uncertain owner was not refused: private=%v err=%v", private, err)
			}
		})
	}
	if private, payload, found, err := privateClaudeHookRead(uncertain, "notification", "synthetic-id"); !private || err == nil || found || len(payload) != 0 {
		t.Fatalf("uncertain read fell back: private=%v payload=%q found=%v err=%v", private, payload, found, err)
	}
	assertTreeOmitsCanary(t, uncertain, "private-canary")
}

func TestConfigureClaudeHookHistoryPolicyRejectsInitializerMarkerShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(string) error
	}{
		{"directory marker", func(path string) error { return os.Mkdir(path, 0o700) }},
		{"permissive marker", func(path string) error {
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				return err
			}
			return os.Chmod(path, 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t, &fakeTmux{})
			a.claudeHooksRoot = t.TempDir()
			hookID, nodeID := "synthetic-hook", "synthetic-node"
			bundle := filepath.Join(a.claudeHooksDir(), hookID)
			if err := os.MkdirAll(bundle, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := tc.make(filepath.Join(bundle, "private-history")); err != nil {
				t.Fatal(err)
			}
			end := beginPrivateClaudeLaunch(a, nodeID)
			defer end()
			if err := a.configureClaudeHookHistoryPolicy(nodeID, hookID); err == nil {
				t.Fatal("initializer accepted a non-regular or permissive private marker")
			}
			if _, err := os.Stat(filepath.Join(bundle, "capabilities.json")); !os.IsNotExist(err) {
				t.Fatalf("failed marker validation published capabilities: %v", err)
			}
		})
	}
}

func TestClaudeEnvelopeWritersHandleExistingTempAndRenameTargets(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "record.json")
	if err := writeClaudePermFileBytes(target, []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target+".tmp", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudePermFileBytes(target, []byte(`{"second":true}`)); err == nil {
		t.Fatal("existing temporary file was overwritten")
	}
	if err := os.Remove(target + ".tmp"); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "directory")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudePermFileBytes(dest, []byte(`{"rename":"fails"}`)); err == nil {
		t.Fatal("rename over a directory unexpectedly succeeded")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("failed rename temp cleanup: %v", err)
	}
	if err := writeClaudePermFileBytes(filepath.Join(t.TempDir(), "missing", "envelope.json"), []byte(`{}`)); err == nil {
		t.Fatal("missing parent accepted")
	}
	if err := writeClaudePermFile(filepath.Join(t.TempDir(), "private", "perm", "req", "request-1.json"), make(chan int)); err == nil {
		t.Fatal("unmarshalable permission value accepted")
	}
}
