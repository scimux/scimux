package app

import (
	"context"
	"errors"
	"fmt"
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
	state  sessionworker.State
}

func (h *privateHistoryHarness) State(context.Context) sessionworker.State { return h.state }

func (h *privateHistoryHarness) ReadPrivateEvents(_ context.Context, after, limit int, epoch uint64, snapshotEnd int) ([]sessionlog.Event, int, uint64, int, bool, error) {
	h.reads++
	if h.mode == "error-second" && h.reads > 1 {
		return nil, after, epoch, snapshotEnd, false, errors.New("synthetic late private owner failure")
	}
	switch h.mode {
	case "error":
		return nil, after, epoch, snapshotEnd, false, errors.New("synthetic private owner failure")
	case "stalled":
		return nil, after, 1, len(h.events), false, nil
	case "backward":
		return nil, after - 1, 1, len(h.events), false, nil
	case "oversized":
		return make([]sessionlog.Event, 33), after + 33, 1, len(h.events) + 33, false, nil
	case "zero-epoch":
		return []sessionlog.Event{{T: "assistant"}}, 1, 0, 1, true, nil
	case "end-before-next":
		return []sessionlog.Event{{T: "assistant"}}, 1, 1, 0, false, nil
	case "page-count-mismatch":
		return []sessionlog.Event{{T: "assistant"}}, 2, 1, 2, false, nil
	case "done-short":
		return []sessionlog.Event{{T: "assistant", Text: "synthetic"}}, 1, 1, 2, true, nil
	case "epoch-change":
		if after > 0 {
			end := len(h.events)
			next := after + limit
			if next > end {
				next = end
			}
			return append([]sessionlog.Event(nil), h.events[after:next]...), next, 2, end, next == end, nil
		}
	case "end-change":
		if after > 0 {
			end := len(h.events) + 1
			next := after + limit
			if next > len(h.events) {
				next = len(h.events)
			}
			return append([]sessionlog.Event(nil), h.events[after:next]...), next, 1, end, false, nil
		}
	}
	if epoch == 0 {
		epoch, snapshotEnd = 1, len(h.events)
	}
	if epoch != 1 || after < 0 || after > snapshotEnd || snapshotEnd > len(h.events) {
		return nil, after, epoch, snapshotEnd, false, errors.New("cursor out of bounds")
	}
	next := after + limit
	if next > snapshotEnd {
		next = snapshotEnd
	}
	return append([]sessionlog.Event(nil), h.events[after:next]...), next, epoch, snapshotEnd, next == snapshotEnd, nil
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
	a.workers = &workerManager{}
	if _, err := a.genieSessionEvents(g, "node-private"); !errors.Is(err, errGenieHistoryUnavailable) {
		t.Fatalf("unmanaged private node = %v", err)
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
	for _, mode := range []string{"stalled", "backward", "oversized", "zero-epoch", "end-before-next", "page-count-mismatch", "done-short"} {
		t.Run(mode, func(t *testing.T) {
			m, cleanup := privateHistoryWorker(t, &privateHistoryHarness{mode: mode}, true)
			defer cleanup()
			if _, err := m.PrivateEvents("node-private"); err == nil {
				t.Fatalf("%s page was accepted", mode)
			}
		})
	}
	for _, mode := range []string{"epoch-change", "end-change"} {
		t.Run(mode, func(t *testing.T) {
			events := make([]sessionlog.Event, 40)
			for i := range events {
				events[i] = sessionlog.Event{T: "assistant", Text: "synthetic private page"}
			}
			m, cleanup := privateHistoryWorker(t, &privateHistoryHarness{mode: mode, events: events}, true)
			defer cleanup()
			_, err := m.PrivateEvents("node-private")
			if mode == "end-change" {
				if err == nil || err.Error() != "private history snapshot changed" {
					t.Fatalf("changed-end snapshot error = %v, want private history snapshot changed", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("%s snapshot was accepted", mode)
			}
		})
	}
	events := make([]sessionlog.Event, 40)
	for i := range events {
		events[i] = sessionlog.Event{T: "assistant", Text: fmt.Sprintf("synthetic page %02d", i)}
	}
	h := &privateHistoryHarness{events: events}
	m, cleanup := privateHistoryWorker(t, h, true)
	defer cleanup()
	got, err := m.PrivateEvents("node-private")
	if err != nil || len(got) != len(events) || h.reads != 2 {
		t.Fatalf("two-page events = %d reads=%d err=%v, want 40 events over two reads", len(got), h.reads, err)
	}
	if got[0].Text != "synthetic page 00" || got[39].Text != "synthetic page 39" {
		t.Fatalf("two-page event order = first %q last %q", got[0].Text, got[39].Text)
	}
}

func TestWorkerManagerPrivateEventsDiscardsPartialSnapshotOnLateOwnerFailure(t *testing.T) {
	events := make([]sessionlog.Event, 40)
	for i := range events {
		events[i] = sessionlog.Event{T: "assistant", Text: "synthetic private page"}
	}
	m, cleanup := privateHistoryWorker(t, &privateHistoryHarness{mode: "error-second", events: events}, true)
	defer cleanup()
	if got, err := m.PrivateEvents("node-private"); err == nil || got != nil {
		t.Fatalf("late owner failure returned partial history: %d events, %v", len(got), err)
	}
}

func TestCollectPrivateEventsTerminatesAtItsPageBound(t *testing.T) {
	calls := 0
	got, err := collectPrivateEvents(1, func(after int, epoch uint64, end int) (sessionworker.PrivateEventsPage, error) {
		calls++
		if after != 0 || epoch != 0 || end != 0 {
			t.Fatalf("first page request = %d/%d/%d", after, epoch, end)
		}
		return sessionworker.PrivateEventsPage{Events: []sessionlog.Event{{T: "assistant", Text: "synthetic page"}}, Next: 1, Epoch: 1, End: 2}, nil
	})
	if err == nil || got != nil || calls != 1 {
		t.Fatalf("bounded snapshot = %#v, %v, page calls=%d", got, err, calls)
	}
}

func TestWorkerManagerGenieTurnSettlementUsesTransportCompletionState(t *testing.T) {
	cases := []struct {
		name  string
		state sessionworker.State
		want  bool
	}{
		{"native pane remains live after turn completion", sessionworker.State{Launch: &sessionworker.LaunchRequest{Agent: "claude"}, Live: "active", TurnInFlight: false}, true},
		{"native Claude turn remains in flight", sessionworker.State{Launch: &sessionworker.LaunchRequest{Agent: "claude"}, Live: "active", TurnInFlight: true}, false},
		{"non-active worker is settled", sessionworker.State{Launch: &sessionworker.LaunchRequest{Agent: "claude"}, Live: "quiet", TurnInFlight: true}, true},
		{"structured turn completion edge", sessionworker.State{Launch: &sessionworker.LaunchRequest{Agent: "codex"}, Live: "active", TurnDone: true}, true},
		{"structured turn remains active", sessionworker.State{Launch: &sessionworker.LaunchRequest{Agent: "codex"}, Live: "active", TurnDone: false}, false},
		{"missing launch metadata uses completion latch", sessionworker.State{Live: "active", TurnDone: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &privateHistoryHarness{state: tc.state}
			manager, cleanup := privateHistoryWorker(t, h, true)
			defer cleanup()
			if got := manager.GenieTurnSettled("node-private"); got != tc.want {
				t.Fatalf("GenieTurnSettled = %v, want %v", got, tc.want)
			}
		})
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
