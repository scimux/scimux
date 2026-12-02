package app

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/remote"
	"github.com/scimux/scimux/internal/sessionlog"
)

// findRuntimeOptions are the split runtime options of the find tests: a
// synthetic web child, as the composition tests use.
func findRuntimeOptions(t *testing.T) splitRuntimeOptions {
	return splitRuntimeOptions{
		configureWeb: func(s *webSupervisor) {
			s.readyTimeout, s.drainTimeout = 10*time.Second, 10*time.Second
			s.childArgs = []string{"-test.run=^TestWebChildHelperProcess$"}
			s.extraEnv = []string{"SCIMUX_WEB_CHILD_TEST=1"}
		},
		report: func(err error) { t.Errorf("unexpected recovery error: %v", err) },
	}
}

// findRuntimeFixture starts the split runtime of a fresh app over a temporary
// data directory, as the muxer does at start.
func findRuntimeFixture(t *testing.T) (*app, *Command, *splitRuntime) {
	t.Helper()
	a := newTestApp(t, &fakeTmux{})
	data := filepath.Dir(a.storePath)
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cmd := &Command{Stdout: io.Discard, Stderr: io.Discard, listener: ln, listenAddr: ln.Addr().String(), Config: remote.Config{DataDir: data}}
	claimCommandOwnership(t, cmd)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := startSplitRuntime(context.Background(), a, cmd, exe, findRuntimeOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	return a, cmd, rt
}

// writeFindChatLog writes a chat log whose header is meta and whose one turn
// is a synthetic line.
func writeFindChatLog(t *testing.T, path string, meta sessionlog.MetaEvent) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	w := &sessionlog.Writer{Path: path}
	for _, ev := range []sessionlog.Event{
		{T: "meta", Time: meta.Created, Meta: &meta},
		{T: "user", Time: meta.Created, Text: "Ada: retry the poller"},
	} {
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindRuntimeIndexesBehindTheListenerAndStopsWithIt(t *testing.T) {
	_, _, rt := findRuntimeFixture(t)
	if rt.find == nil {
		t.Fatal("the split runtime does not own a find index")
	}
	if !rt.find.Running() {
		t.Fatal("the find index is not running after start")
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if rt.find.Running() {
		t.Fatal("the find index still runs after Close")
	}
	if got := rt.find.Status(); got != findindex.StatusOK {
		t.Fatalf("the first generation was not published before shutdown: status %q", got)
	}
}

func TestFindRuntimeExecFailureLeavesOneScheduleAfterRecovery(t *testing.T) {
	a, cmd, rt := findRuntimeFixture(t)
	first := rt.find
	if first == nil {
		t.Fatal("the split runtime does not own a find index")
	}
	base := findindex.ActiveTickers()
	files, err := rt.PrepareExec()
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	if err := rt.QuiesceForExec(); err != nil {
		t.Fatal(err)
	}
	if first.Running() {
		t.Fatal("the replaced muxer's index still runs after the exec quiesce")
	}
	if n := findindex.ActiveTickers(); n != base-1 {
		t.Fatalf("after the exec quiesce: %d schedules, want %d", n, base-1)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := startSplitRuntime(context.Background(), a, cmd, exe, findRuntimeOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if recovered.find == first || !recovered.find.Running() {
		t.Fatal("the recovered muxer did not start its own index")
	}
	if n := findindex.ActiveTickers(); n != base {
		t.Fatalf("after the recovery: %d schedules, want exactly one more than before the exec", n-base+1)
	}
	if err := recovered.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFindSourcesReadTheSameLogsAsSearch(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	live := a.sessionLogPath("poller-timeout")
	writeFindChatLog(t, live, sessionlog.MetaEvent{Node: "poller-timeout", UID: "aaaaaaaaaaaaaaaa", Agent: "claude", Created: "2026-11-01T08:00:00Z"})
	a.nodes = append(a.nodes, &Node{ID: "poller-timeout", Title: "poller timeout", CreatedAt: "2026-11-01T08:00:00Z", Agent: "claude"})
	archived := filepath.Join(a.sessionsDir, "archive", "old-chat.jsonl")
	writeFindChatLog(t, archived, sessionlog.MetaEvent{Node: "old chat", UID: "bbbbbbbbbbbbbbbb", Agent: "claude", Created: "2026-10-01T08:00:00Z"})
	// Entries that are not archived logs are not chats.
	if err := os.MkdirAll(filepath.Join(a.sessionsDir, "archive", "subdir.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.sessionsDir, "archive", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := a.findSources()
	if src.Live == nil || src.Archived == nil {
		t.Fatal("the find sources name no live or archived chats")
	}
	wantLive := []findindex.ChatSource{{Path: live, Node: "poller-timeout", Title: "poller timeout",
		Created: "2026-11-01T08:00:00Z", AssetsRoot: a.assetsDir}}
	if got := src.Live(); !reflect.DeepEqual(got, wantLive) {
		t.Fatalf("live chats = %+v, want %+v", got, wantLive)
	}
	wantArchived := []findindex.ChatSource{{Path: archived, Title: "old chat", Archived: true,
		LegacyRef: "old-chat.jsonl", Created: "2026-10-01T08:00:00Z", Agent: "claude"}}
	if got := src.Archived(); !reflect.DeepEqual(got, wantArchived) {
		t.Fatalf("archived chats = %+v, want %+v", got, wantArchived)
	}
	if src.Notes == nil || src.Notes.Dir != a.notes.Dir || src.UI != a.uiPath {
		t.Fatalf("notes or ui.json are not the app's: notes %+v ui %q", src.Notes, src.UI)
	}
	catalogue := map[string]bool{}
	for _, s := range a.searchCatalog() {
		catalogue[s.path] = true
	}
	if len(catalogue) != 2 || !catalogue[live] || !catalogue[archived] {
		t.Fatalf("search reads %v, want the live and archived logs", catalogue)
	}
}

// A runtime composed without an index (a partial test composition) stops nothing.
func TestFindRuntimeStopsNothingWhenNoIndexWasStarted(t *testing.T) {
	if err := (&splitRuntime{}).QuiesceForExec(); err != nil {
		t.Fatal(err)
	}
	if err := (&splitRuntime{}).Close(); err != nil {
		t.Fatal(err)
	}
}

// Without a sessions directory there are no archived chats to read.
func TestArchivedCatalogWithoutASessionsDirectoryIsEmpty(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.sessionsDir = ""
	if got := a.archivedCatalog(); got != nil {
		t.Fatalf("archived catalogue without a sessions directory = %+v, want none", got)
	}
}
