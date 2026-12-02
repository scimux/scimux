package app

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

// The Find opt-in of /api/preview (U-6). Without live=1 the endpoint is the base
// surface: notes, bookmarks and the chat-preview modal still open a deleted
// chat's window. Find asks with live=1, and only then is a deleted chat refused
// with a truthful message and no turn text. The base tests in preview_test.go
// pin the no-opt-in behaviour; these pin the opt-in.

// deadChatHit is the first hit of q in an archived log, and that log's uid.
func deadChatHit(t *testing.T, a *app, file, q string) (sessionlog.Hit, string) {
	t.Helper()
	return scanFirstHit(t, filepath.Join(a.sessionsDir, "archive", file), q)
}

// liveChatHit is the first hit of q in a live node's log, and that log's uid.
func liveChatHit(t *testing.T, a *app, node, q string) (sessionlog.Hit, string) {
	t.Helper()
	return scanFirstHit(t, a.sessionLogPath(node), q)
}

func scanFirstHit(t *testing.T, path, q string) (sessionlog.Hit, string) {
	t.Helper()
	res := sessionlog.ScanLog(path, q, sessionlog.ScanOptions{Before: searchCtxBefore, After: searchCtxAfter,
		MaxHits: searchHitsPerFile, MaxBytes: searchBytesCap})
	if len(res.Hits) == 0 {
		t.Fatalf("no hit of %q in %s", q, path)
	}
	return res.Hits[0], res.UID
}

// seedDeletedChats writes one archived log with a uid and one header-less legacy
// archived log, the two shapes a deleted chat can take.
func seedDeletedChats(t *testing.T, a *app) (uid string) {
	t.Helper()
	appendLog(t, a, filepath.Join("archive", "dead.jsonl"),
		sessionlog.NewMeta("dead", "codex", "sonnet", "high", a.home),
		sessionlog.Event{T: "user", Text: "the deleted needle", Time: "2026-07-10T00:00:00Z"},
	)
	appendLog(t, a, filepath.Join("archive", "ancient.jsonl"),
		sessionlog.Event{T: "user", Text: "the legacy needle", Time: "2026-07-10T00:00:00Z"},
	)
	_, uid = deadChatHit(t, a, "dead.jsonl", "needle")
	return uid
}

// Without the opt-in a deleted chat's window is served exactly as at base: 200,
// its turn text, and no Find message. This is what notes, bookmarks and the
// chat-preview modal rely on.
func TestPreviewServesADeletedChatWithoutTheFindOptIn(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	uid := seedDeletedChats(t, a)
	for _, u := range []string{uid, "legacy:ancient.jsonl"} {
		code, out, body := doPreviewRaw(t, a, "/api/preview?uid="+u)
		if code != http.StatusOK {
			t.Fatalf("deleted uid %q without live=1: code = %d, want 200 as at base", u, code)
		}
		if out.Node != "" {
			t.Errorf("deleted uid %q names node %q, want none", u, out.Node)
		}
		if strings.Contains(body, "This chat was deleted") {
			t.Errorf("deleted uid %q without live=1 carries the Find message: %s", u, body)
		}
	}
}

// Find's opt-in refuses a deleted chat by uid, legacy ref and address alike: 410,
// the truthful message, and no turn text in the body.
func TestPreviewRefusesADeletedChatForFind(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	uid := seedDeletedChats(t, a)
	urls := []string{
		"/api/preview?live=1&uid=" + uid,
		"/api/preview?live=1&uid=legacy:ancient.jsonl",
		"/api/preview?live=1&uid=" + uid + "&seg=0&rec=1&at=2026-07-10T00:00:00Z",
	}
	for _, u := range urls {
		code, _, body := doPreviewRaw(t, a, u)
		if code != http.StatusGone {
			t.Errorf("%s: code = %d, want %d", u, code, http.StatusGone)
		}
		if !strings.Contains(body, "This chat was deleted") {
			t.Errorf("%s: body = %q, want the truthful message", u, body)
		}
		if strings.Contains(body, "needle") {
			t.Errorf("%s leaked its content: %q", u, body)
		}
	}
}

// With the opt-in a live chat is served exactly as without it, naming its node.
func TestPreviewServesALiveChatForFind(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	liveNode(a, &Node{ID: "alpha", Title: "Alpha study", Agent: "claude", CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "alpha.jsonl",
		sessionlog.NewMeta("alpha", "claude", "opus", "", a.home),
		sessionlog.Event{T: "user", Text: "the live needle", Time: "2026-07-14T01:00:00Z"},
	)
	uid := readLogMeta(a.sessionLogPath("alpha")).UID
	code, out, _ := doPreviewRaw(t, a, "/api/preview?live=1&uid="+uid+"&at=2026-07-14T01:00:00Z")
	if code != http.StatusOK {
		t.Fatalf("live chat with live=1: code = %d, want 200", code)
	}
	if out.Node != "alpha" {
		t.Errorf("node = %q, want alpha", out.Node)
	}
}
