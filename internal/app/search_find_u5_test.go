package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

// U-5: a deleted chat's log (sessions/archive/) is never presented nor indexed,
// bare or typed, and the legacy groups drop it too. A chat in the Activities
// Archived tab (ui.json "archived") is a live node: included everywhere, openable,
// and flagged archived. A bookmark whose chat was deleted keeps its fallback.
// The fixtures are synthetic: chats alpha and beta, a deleted "gone" chat, and
// fixed UTC stamps.

// writeDeletedChat puts a deleted chat's log in sessions/archive/, the way a
// deleted node leaves its log behind.
func writeDeletedChat(t *testing.T, a *app) {
	t.Helper()
	dir := filepath.Join(a.sessionsDir, "archive")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	w := &sessionlog.Writer{Path: filepath.Join(dir, "gone.jsonl")}
	for _, ev := range []sessionlog.Event{
		{T: "meta", Time: "2026-07-10T00:00:00Z", Meta: &sessionlog.MetaEvent{Node: "gone", UID: "eeeeeeeeeeeeeeee",
			Agent: "claude", Created: "2026-07-10T00:00:00Z"}},
		{T: "user", Text: "gravel widget in the deleted chat", Time: "2026-07-10T01:00:00Z"},
	} {
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
}

// writeUIState writes ui.json with the given document: the Activities archived
// list and the bookmarks are the only parts Find reads.
func writeUIState(t *testing.T, a *app, doc string) {
	t.Helper()
	if err := os.WriteFile(a.uiPath, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// findChatNames lists the chat titles of every find row, flat or grouped.
func findChatNames(out findAnswer) []string {
	var names []string
	for _, r := range out.Find.Rows {
		names = append(names, r.Chat.Title)
	}
	for _, s := range out.Find.Sections {
		for _, r := range s.Rows {
			names = append(names, r.Chat.Title)
		}
	}
	return names
}

// A deleted chat is invisible to Find, typed or bare, indexed or not, and to the
// legacy groups: its words find nothing and its title is not a chat.
func TestDeletedChatsAreNeverPresented(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		a := findFixture(t, false)
		writeDeletedChat(t, a)
		if indexed {
			publishFindIndex(t, a)
		}
		name := map[bool]string{false: "scan", true: "index"}[indexed]
		out := findGet(t, a, "/api/search?q=gravel")
		if len(out.Groups) != 0 || len(out.Find.Rows) != 0 {
			t.Errorf("%s: deleted chat's words are presented: groups %+v rows %+v", name, out.Groups, out.Find.Rows)
		}
		for _, q := range []string{"/api/search?q=chats:", "/api/search?q=type:chat", "/api/search?q=widget"} {
			for _, n := range findChatNames(findGet(t, a, q)) {
				if n == "gone" || strings.Contains(n, "gone") {
					t.Errorf("%s: %s presents the deleted chat as %q", name, q, n)
				}
			}
		}
		if got := len(findGet(t, a, "/api/search?q=widget").Find.Rows); indexed && got != 3 {
			t.Errorf("index: widget rows %d, want the 3 live rows only", got)
		}
	}
}

// An Activities-archived chat is still a live node: its rows and its legacy group
// are live and openable, and the row's archived flag says so.
func TestActivitiesArchivedChatIsLiveAndFlagged(t *testing.T) {
	a := findFixture(t, true)
	writeUIState(t, a, `{"archived":["beta"]}`)
	out := findGet(t, a, "/api/search?q=widget")
	var beta, alpha bool
	for _, r := range out.Find.Rows {
		switch r.Chat.Node {
		case "beta":
			beta = true
			if r.Chat.Kind != "live" || !r.Chat.Archived {
				t.Errorf("beta row chat %+v, want live and archived", r.Chat)
			}
		case "alpha":
			alpha = true
			if r.Chat.Archived {
				t.Errorf("alpha row chat %+v is flagged archived", r.Chat)
			}
		}
	}
	if !beta || !alpha {
		t.Fatalf("rows %+v, want rows of both live chats", out.Find.Rows)
	}
	var betaGroup bool
	for _, g := range out.Groups {
		if g.ID == "beta" {
			betaGroup = g.Kind == "live"
		}
	}
	if !betaGroup {
		t.Errorf("legacy groups %+v, want beta as a live, openable group", out.Groups)
	}
	if got := findGet(t, a, "/api/search?q=type:chat").Find.Rows; len(got) < 2 {
		t.Errorf("bare chats %+v, want the archived live chat listed too", got)
	}
}

// A bookmark whose chat was deleted stays in Find with the source-gone fallback:
// its owner is unknown, so its chat is empty, and its text is still searchable.
func TestBookmarkOfADeletedChatKeepsItsFallback(t *testing.T) {
	a := findFixture(t, false)
	writeDeletedChat(t, a)
	writeUIState(t, a, `{"bookmarks":[{"t":"2026-07-11T00:00:00Z","text":"Ada: keep the gravel note",`+
		`"uid":"eeeeeeeeeeeeeeee","segment":0,"record":2,"node":""}]}`)
	publishFindIndex(t, a)
	out := findGet(t, a, "/api/search?q=bookmarks:")
	if len(out.Find.Rows) != 1 || out.Find.Rows[0].Kind != "bookmark" {
		t.Fatalf("rows %+v, want the one bookmark", out.Find.Rows)
	}
	if c := out.Find.Rows[0].Chat; c.Node != "" || c.UID != "" || c.Title != "" {
		t.Errorf("chat %+v, want the source-gone fallback (no chat)", c)
	}
	if got := findGet(t, a, "/api/search?q=gravel").Find.Rows; len(got) != 1 || got[0].Kind != "bookmark" {
		t.Errorf("gravel rows %+v, want the bookmark's own text only", got)
	}
}

// G6-5: the origin is the chat's uid when its log has a header, and the bare node
// id (or node:<id>) for a header-less live log. Unknown origins stay unknown.
func TestOriginAcceptsTheChatUIDAndABareNodeID(t *testing.T) {
	a := findFixture(t, false)
	liveNode(a, &Node{ID: "gamma", Title: "Gamma", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "gamma.jsonl", sessionlog.Event{T: "user", Text: "widget from a header-less chat", Time: "2026-07-14T04:00:00Z"})
	publishFindIndex(t, a)
	uid := alphaOrigin(t, a)
	cases := map[string]struct {
		origin, status string
		thisNode       string
	}{
		"uid of a headed chat":           {uid, "ok", "alpha"},
		"bare node id, headerless":       {"gamma", "ok", "gamma"},
		"node: prefix, headerless":       {"node:gamma", "ok", "gamma"},
		"unknown origin is no This chat": {"zzzzzzzz", "ok", ""},
	}
	for name, c := range cases {
		out := findGet(t, a, "/api/search?q=widget&origin="+c.origin)
		if out.Find.Status != c.status {
			t.Errorf("%s: status %q, want %q", name, out.Find.Status, c.status)
			continue
		}
		if c.thisNode == "" {
			if len(out.Find.Sections) > 0 && out.Find.Sections[0].Name == "this_chat" {
				t.Errorf("%s: sections %+v, want no This chat", name, out.Find.Sections)
			}
			continue
		}
		if len(out.Find.Sections) == 0 || out.Find.Sections[0].Name != "this_chat" {
			t.Errorf("%s: sections %+v, want This chat first", name, out.Find.Sections)
			continue
		}
		for _, r := range out.Find.Sections[0].Rows {
			if r.Chat.Node != c.thisNode {
				t.Errorf("%s: This chat row from %q, want %q", name, r.Chat.Node, c.thisNode)
			}
		}
	}
}

// The Activities Archived list is read defensively: no ui.json path, a missing
// file or a malformed document all mean no archived chats, never an error.
func TestActivityArchivedReadsNothingWhenUIIsAbsentOrBroken(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.uiPath = ""
	if got := a.activityArchived(); len(got) != 0 {
		t.Fatalf("no ui path: %v, want none", got)
	}
	a.uiPath = filepath.Join(t.TempDir(), "missing.json")
	if got := a.activityArchived(); len(got) != 0 {
		t.Fatalf("missing ui.json: %v, want none", got)
	}
	writeUIState(t, a, `{"archived": 7`)
	if got := a.activityArchived(); len(got) != 0 {
		t.Fatalf("malformed ui.json: %v, want none", got)
	}
}

// An ambiguous title lists its candidates with the archived flag of each chat, as
// the rows carry it: the Activities-archived one is flagged.
func TestAmbiguousCandidatesCarryTheArchivedFlag(t *testing.T) {
	a := findFixture(t, false)
	liveNode(a, &Node{ID: "dup-a", Title: "Dup", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	liveNode(a, &Node{ID: "dup-b", Title: "Dup", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "dup-a.jsonl", sessionlog.NewMeta("dup-a", "claude", "", "", a.home),
		sessionlog.Event{T: "user", Text: "retry here", Time: "2026-07-14T05:00:00Z"})
	appendLog(t, a, "dup-b.jsonl", sessionlog.NewMeta("dup-b", "claude", "", "", a.home),
		sessionlog.Event{T: "user", Text: "retry there", Time: "2026-07-14T06:00:00Z"})
	writeUIState(t, a, `{"archived":["dup-b"]}`)
	publishFindIndex(t, a)
	out := findGet(t, a, "/api/search?q=in:Dup%20retry")
	if out.Find.Status != "ambiguous_chat" || len(out.Find.Candidates) != 2 {
		t.Fatalf("status %q candidates %+v, want an ambiguous title with two candidates", out.Find.Status, out.Find.Candidates)
	}
	archived := 0
	for _, c := range out.Find.Candidates {
		if flag, _ := c["archived"].(bool); flag {
			archived++
		}
	}
	if archived != 1 {
		t.Errorf("candidates %+v, want exactly the Activities-archived chat flagged", out.Find.Candidates)
	}
}
