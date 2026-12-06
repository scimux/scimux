package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
)

type privateHistoryHarness struct {
	sessionworker.Harness
	events []sessionlog.Event
	mode   string
	reads  int
}

func (h *privateHistoryHarness) ReadPrivateEvents(_ context.Context, after, limit int) ([]sessionlog.Event, int, bool, error) {
	h.reads++
	if h.mode == "error-second" && h.reads > 1 {
		return nil, after, false, errors.New("synthetic late private owner failure")
	}
	switch h.mode {
	case "error":
		return nil, after, false, errors.New("synthetic private owner failure")
	case "stalled":
		return nil, after, false, nil
	case "backward":
		return nil, after - 1, false, nil
	case "oversized":
		return []sessionlog.Event{{T: "user"}, {T: "assistant"}}, after + 2, false, nil
	}
	if after < 0 || after > len(h.events) {
		return nil, after, false, errors.New("cursor out of bounds")
	}
	end := len(h.events)
	if limit > 0 && end-after > limit {
		end = after + limit
	}
	return append([]sessionlog.Event(nil), h.events[after:end]...), end, end == len(h.events), nil
}

func privateHistoryWorker(t *testing.T, h *privateHistoryHarness, capability bool) (*workerManager, func()) {
	t.Helper()
	parent, err := os.MkdirTemp("/tmp", "ghw-")
	if err != nil {
		t.Fatal(err)
	}
	server, err := sessionworker.Listen(parent, sessionworker.Identity{WorkerID: "worker-private", Agent: "codex"}, h)
	if err != nil {
		_ = os.RemoveAll(parent)
		t.Fatal(err)
	}
	client, err := sessionworker.NewClient(server.Link())
	if err != nil {
		_ = server.Close()
		_ = os.RemoveAll(parent)
		t.Fatal(err)
	}
	caps := map[string]bool{}
	if capability {
		caps[sessionworker.CapabilityPrivateHistoryV1] = true
	}
	manager := &workerManager{entries: map[string]*workerEntry{"node-private": {client: client, capabilities: caps}}}
	cleanup := func() { _ = client.Close(); _ = server.Close(); _ = os.RemoveAll(parent) }
	return manager, cleanup
}

func TestGenieSessionEventsUsesSavedLogOrFencedWorkerMemory(t *testing.T) {
	dir := t.TempDir()
	a := &app{sessionsDir: dir}
	path := a.sessionLogPath("node-private")
	if err := (&sessionlog.Writer{Path: path}).Append(sessionlog.Event{T: "assistant", Text: "old saved answer"}); err != nil {
		t.Fatal(err)
	}
	saved, err := a.genieSessionEvents(genie{}, "node-private")
	if err != nil || len(saved) != 1 || saved[0].Text != "old saved answer" {
		t.Fatalf("saved history = %+v, %v", saved, err)
	}
	private := false
	g := genie{SaveHistory: &private}
	if _, err := a.genieSessionEvents(g, "node-private"); !errors.Is(err, errGenieHistoryUnavailable) {
		t.Fatalf("missing worker = %v", err)
	}
	a.workers = &workerManager{entries: map[string]*workerEntry{"node-private": {capabilities: map[string]bool{}}}}
	if _, err := a.genieSessionEvents(g, "node-private"); !errors.Is(err, errGenieHistoryUnavailable) {
		t.Fatalf("missing capability = %v", err)
	}
	h := &privateHistoryHarness{mode: "error"}
	m, cleanup := privateHistoryWorker(t, h, true)
	defer cleanup()
	a.workers = m
	if _, err := a.genieSessionEvents(g, "node-private"); err == nil || !strings.Contains(err.Error(), "private history unavailable") {
		t.Fatalf("worker read failure = %v", err)
	}
	h.mode = ""
	h.events = []sessionlog.Event{{T: "user", Text: "synthetic private turn"}}
	got, err := a.genieSessionEvents(g, "node-private")
	if err != nil || len(got) != 1 || got[0].Text != h.events[0].Text {
		t.Fatalf("private history = %+v, %v", got, err)
	}
}

func TestWorkerManagerPrivateEventsRejectsBrokenPages(t *testing.T) {
	unsupported := &workerManager{entries: map[string]*workerEntry{"node": {capabilities: map[string]bool{}}}}
	if _, err := unsupported.PrivateEvents("node"); err == nil {
		t.Fatal("unsupported worker served private history")
	}
	for _, mode := range []string{"stalled", "backward", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			m, cleanup := privateHistoryWorker(t, &privateHistoryHarness{mode: mode}, true)
			defer cleanup()
			if _, err := m.PrivateEvents("node-private"); err == nil {
				t.Fatalf("%s page was accepted", mode)
			}
		})
	}
	m, cleanup := privateHistoryWorker(t, &privateHistoryHarness{events: []sessionlog.Event{{T: "user"}, {T: "assistant"}}}, true)
	defer cleanup()
	got, err := m.PrivateEvents("node-private")
	if err != nil || len(got) != 2 {
		t.Fatalf("paged events = %+v, %v", got, err)
	}
}

func TestGenieSessionEventsDoesNotCreateDiskWhenPrivateWorkerIsUnavailable(t *testing.T) {
	a := &app{sessionsDir: t.TempDir()}
	private := false
	_, err := a.genieSessionEvents(genie{SaveHistory: &private}, "missing")
	if !errors.Is(err, errGenieHistoryUnavailable) {
		t.Fatalf("history result = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(a.sessionsDir, "missing.jsonl")); !os.IsNotExist(statErr) {
		t.Fatalf("unavailable private history created file: %v", statErr)
	}
}
