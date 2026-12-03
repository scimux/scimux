package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/team"
)

// G13c S7: the People part of corpus-v3 (profile "people"). One shared chat
// received from a sharer (the sharer's own typed turn, a forwarded AI turn, an
// agent turn, two comments and an edited comment) and one room (its owner is its
// server, a comment). Every name and id is synthetic: seats Ada, Ben and Chen,
// fixed fill patterns, and each kind of text carries its own unique token. The
// records are written through the production copy writers.
const (
	peopleServer   = "11111111111111111111111111111111"
	peopleSharer   = "33333333333333333333333333333333"
	peopleChat     = "4444444444444444"
	peopleGen      = "6666666666666666"
	peopleGroup    = "5555555555555555"
	peopleGroupGen = "7777777777777777"
	peopleGeneral  = "0000000000000000"
	peopleDirect   = "d222222222222222"
	peopleAda      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	peopleBen      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	peopleChen     = "cccccccccccccccccccccccccccccccc"
	// the unique tokens of each kind; the never-match token is the stale comment text
	peopleTurnToken     = "peoplehumanturn"
	peopleForwardToken  = "peopleforwardedword"
	peopleAgentToken    = "peopleagentword"
	peopleCommentToken  = "peoplecommentword"
	peopleEditOldToken  = "peopleeditold"
	peopleEditNewToken  = "peopleeditnew"
	peopleGroupToken    = "groupcommentword"
	peopleGeneralToken  = "generalcommentword"
	peopleDirectToken   = "directcommentword"
	peopleEnvPeopleCorp = "SCIMUX_FIND_PEOPLE_CORPUS"
)

// peopleUID is the chat uid of one People copy, as /api/search names it.
func peopleUID(server, owner, chat, gen string) string {
	return "team:" + strings.Join([]string{server, owner, chat, gen}, "/")
}

// g.people writes the People copies and their truth lines. It runs only for the
// people profile, so corpus-v1 and corpus-v2 are generated as before.
func (g *findGen) people() {
	t := g.t
	subs := []team.Subscription{
		{Server: peopleServer, Owner: peopleSharer, Chat: peopleChat, Generation: peopleGen, ServerName: "Lab One",
			OwnerName: "Ben", Title: "harbor sync", Access: "read", State: "live", FirstSeen: "2026-11-14T09:00:00Z"},
		{Server: peopleServer, Owner: peopleServer, Chat: peopleGroup, Generation: peopleGroupGen, ServerName: "Lab One",
			OwnerName: "Lab One", Title: "retry seminar", Access: "write", State: "live", FirstSeen: "2026-11-14T09:00:00Z"},
		{Server: peopleServer, Owner: peopleServer, Chat: peopleGeneral, Generation: peopleGroupGen, ServerName: "Lab One",
			OwnerName: "Lab One", Title: "general", Access: "write", State: "live", FirstSeen: "2026-11-14T09:00:00Z"},
		{Server: peopleServer, Owner: peopleServer, Chat: peopleDirect, Generation: peopleGroupGen, ServerName: "Lab One",
			OwnerName: "Lab One", Title: "direct chat", Access: "write", State: "live", FirstSeen: "2026-11-14T09:00:00Z"},
	}
	if err := team.SaveSubs(g.dataDir, subs); err != nil {
		t.Fatal(err)
	}
	roster := []team.Person{{Server: peopleServer, Seat: peopleAda, Name: "Ada"}, {Server: peopleServer, Seat: peopleBen, Name: "Ben"},
		{Server: peopleServer, Seat: peopleChen, Name: "Chen"}}
	if err := team.SavePeople(g.dataDir, roster); err != nil {
		t.Fatal(err)
	}
	shared := team.CopyID{Server: peopleServer, Owner: peopleSharer, Chat: peopleChat, Generation: peopleGen}
	group := team.CopyID{Server: peopleServer, Owner: peopleServer, Chat: peopleGroup, Generation: peopleGroupGen}
	general := team.CopyID{Server: peopleServer, Owner: peopleServer, Chat: peopleGeneral, Generation: peopleGroupGen}
	direct := team.CopyID{Server: peopleServer, Owner: peopleServer, Chat: peopleDirect, Generation: peopleGroupGen}
	at := func(n int) string { return fmt.Sprintf("2026-11-14T09:%02d:00.000Z", n) }
	mirror := []team.MirrorRecord{
		{Seq: 1, Key: "m/0000000000000001", Author: peopleSharer, At: at(1), Body: json.RawMessage(`{"v":1,"t":"user","text":"Ada asks about the ` + peopleTurnToken + ` path"}`)},
		{Seq: 2, Key: "m/0000000000000002", Author: peopleSharer, At: at(2), Body: json.RawMessage(`{"v":1,"t":"user","text":"forwarded note on the ` + peopleForwardToken + ` queue","prov":true}`)},
		{Seq: 3, Key: "m/0000000000000003", Author: peopleSharer, At: at(3), Body: json.RawMessage(`{"v":1,"t":"assistant","text":"agent reply about the ` + peopleAgentToken + ` retry","agent":"Carla"}`)},
	}
	if err := team.AppendCopy(g.dataDir, shared, team.MirrorLog, mirror); err != nil {
		t.Fatal(err)
	}
	sharedText, groupPNG := peopleFixtureFiles(t)
	sharedFile := peopleFileStage(t, peopleSharedFileID, peopleSharedFileName, peopleSharedFileMIME, sharedText)
	groupFile := peopleFileStage(t, peopleGroupFileID, peopleGroupFileName, peopleGroupFileMIME, groupPNG)
	comments := []team.MirrorRecord{
		{Seq: 1, Key: "c/0000000000000001", Author: peopleAda, At: at(4), Body: json.RawMessage(`{"v":1,"t":"comment","text":"Ada on the ` + peopleCommentToken + ` lane","anchor":0}`)},
		{Seq: 2, Key: "c/0000000000000002", Author: peopleBen, At: at(5), Body: json.RawMessage(`{"v":1,"t":"comment","text":"Ben on the ` + peopleCommentToken + ` lane too","anchor":0}`)},
		{Seq: 3, Key: "c/0000000000000003", Author: peopleChen, At: at(6), Body: json.RawMessage(`{"v":1,"t":"comment","text":"Chen first wrote ` + peopleEditOldToken + ` here","anchor":0}`)},
		{Seq: 4, Key: "e/0000000000000004", Author: peopleChen, At: at(7), Body: json.RawMessage(`{"v":1,"t":"edit","target":3,"text":"Chen now says ` + peopleEditNewToken + ` here"}`)},
		{Seq: peopleSharedFileSeq, Key: "c/0000000000000005", Author: peopleBen, At: at(10), Body: peopleFileBody(t, "Plan attached for the harbor sync.", sharedFile)},
	}
	if err := team.AppendCopy(g.dataDir, shared, team.CommentsLog, comments); err != nil {
		t.Fatal(err)
	}
	groupComments := []team.MirrorRecord{
		{Seq: 1, Key: "c/0000000000000001", Author: peopleBen, At: at(8), Body: json.RawMessage(`{"v":1,"t":"comment","text":"Ben about the ` + peopleGroupToken + ` seminar","anchor":0}`)},
		{Seq: peopleGroupFileSeq, Key: "c/0000000000000002", Author: peopleChen, At: at(10), Body: peopleFileBody(t, "Photo of the seminar board.", groupFile)},
	}
	if err := team.AppendCopy(g.dataDir, group, team.CommentsLog, groupComments); err != nil {
		t.Fatal(err)
	}
	// The app establishes a copy's identity when it lists the copy (U-9), before any
	// retained bytes exist; the same order here. The identity is random per run.
	for _, id := range []team.CopyID{shared, group} {
		if _, err := team.EnsurePeopleCopyInstance(g.dataDir, id); err != nil {
			t.Fatal(err)
		}
	}
	// The retained bytes sit under the comment's sequence: the download route
	// serves them from there, with no server fetch.
	if err := team.SavePeoplePublished(g.dataDir, shared, peopleSharedFileSeq, sharedFile); err != nil {
		t.Fatal(err)
	}
	if err := team.SavePeoplePublished(g.dataDir, group, peopleGroupFileSeq, groupFile); err != nil {
		t.Fatal(err)
	}
	// The server's general channel and a direct chat are server-owned copies too:
	// People items, but shared, never a group.
	for _, c := range []struct {
		id   team.CopyID
		text string
	}{{general, peopleGeneralToken}, {direct, peopleDirectToken}} {
		if err := team.AppendCopy(g.dataDir, c.id, team.CommentsLog, []team.MirrorRecord{
			{Seq: 1, Key: "c/0000000000000001", Author: peopleBen, At: at(9), Body: json.RawMessage(`{"v":1,"t":"comment","text":"Ben in the ` + c.text + ` thread","anchor":0}`)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sharedUID := peopleUID(peopleServer, peopleSharer, peopleChat, peopleGen)
	groupUID := peopleUID(peopleServer, peopleServer, peopleGroup, peopleGroupGen)
	generalUID := peopleUID(peopleServer, peopleServer, peopleGeneral, peopleGroupGen)
	directUID := peopleUID(peopleServer, peopleServer, peopleDirect, peopleGroupGen)
	// The truth lines the oracle reads: the current text of each People item.
	g.truth = append(g.truth,
		findTruth{Kind: "people", Chat: sharedUID, Log: "mirror", Seq: 1, Role: "user", Scope: "shared", Text: "Ada asks about the " + peopleTurnToken + " path", Time: at(1)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "mirror", Seq: 2, Role: "user", Provenance: "forwarded", Scope: "shared", Text: "forwarded note on the " + peopleForwardToken + " queue", Time: at(2)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "mirror", Seq: 3, Role: "assistant", Provenance: "agent", Agent: "Carla", Scope: "shared", Text: "agent reply about the " + peopleAgentToken + " retry", Time: at(3)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "comments", Seq: 1, Role: "comment", Author: peopleAda, Scope: "shared", Text: "Ada on the " + peopleCommentToken + " lane", Time: at(4)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "comments", Seq: 2, Role: "comment", Author: peopleBen, Scope: "shared", Text: "Ben on the " + peopleCommentToken + " lane too", Time: at(5)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "comments", Seq: 3, Role: "comment", Author: peopleChen, Scope: "shared", Text: "Chen now says " + peopleEditNewToken + " here", Time: at(7)},
		findTruth{Kind: "people", Chat: sharedUID, Log: "comments", Seq: peopleSharedFileSeq, Role: "file", Author: peopleBen, Scope: "shared", Text: peopleSharedFileName, Time: at(10)},
		findTruth{Kind: "people", Chat: groupUID, Log: "comments", Seq: peopleGroupFileSeq, Role: "file", Author: peopleChen, Scope: "group", Text: peopleGroupFileName, Time: at(10)},
		findTruth{Kind: "people", Chat: groupUID, Log: "comments", Seq: 1, Role: "comment", Author: peopleBen, Scope: "group", Text: "Ben about the " + peopleGroupToken + " seminar", Time: at(8)},
		findTruth{Kind: "people", Chat: generalUID, Log: "comments", Seq: 1, Role: "comment", Author: peopleBen, Scope: "shared", Text: "Ben in the " + peopleGeneralToken + " thread", Time: at(9)},
		findTruth{Kind: "people", Chat: directUID, Log: "comments", Seq: 1, Role: "comment", Author: peopleBen, Scope: "shared", Text: "Ben in the " + peopleDirectToken + " thread", Time: at(9)},
	)
}

// peopleTruth reads the People items of truth.jsonl. The oracle reads only these
// lines and their own fields: it shares no code with the team fold or findindex.
func peopleTruth(t *testing.T, path string) []findTruth {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []findTruth
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var it findTruth
		if err := json.Unmarshal([]byte(line), &it); err != nil {
			t.Fatalf("truth line %q: %v", line, err)
		}
		if it.Kind == "people" {
			out = append(out, it)
		}
	}
	return out
}

// peopleIdentity names a People item the way a find row does: its kind, its chat
// uid and its address (log and sequence number).
func peopleIdentity(it findTruth) string {
	kind := "message"
	switch it.Role {
	case "comment":
		kind = "comment"
	case "file":
		kind = "file"
	}
	return fmt.Sprintf("%s|%s|%s|%d", kind, it.Chat, it.Log, it.Seq)
}

// peopleOracle is the expectation for one query: a plain token matches any People
// item whose text contains it (a file's text is its name); people: keeps the
// human-written items (the seats' comments and files, and the sharer's own turns,
// never forwarded or agent text), group: keeps group items only, type:comment keeps
// comments only and type:file keeps files only.
func peopleOracle(items []findTruth, key, kind, token string) []string {
	set := map[string]bool{}
	for _, it := range items {
		if !strings.Contains(strings.ToLower(it.Text), strings.ToLower(token)) {
			continue
		}
		human := it.Role == "comment" || it.Role == "file" || (it.Role == "user" && it.Provenance == "")
		if key == "people" && !human {
			continue
		}
		if key == "group" && (!human || it.Scope != "group") {
			continue
		}
		if kind == "comment" && it.Role != "comment" {
			continue
		}
		if kind == "file" && it.Role != "file" {
			continue
		}
		set[peopleIdentity(it)] = true
	}
	return sortedFindKeys(set)
}

// peopleHandler is the part of a find answer the People parity reads.
type peopleHandler struct {
	Find *struct {
		Rows     []peopleRow `json:"rows"`
		Sections []struct {
			Rows []peopleRow `json:"rows"`
			Next string      `json:"next"`
		} `json:"sections"`
		Next    string `json:"next"`
		Partial bool   `json:"partial"`
	} `json:"find"`
}

type peopleRow struct {
	Kind string `json:"kind"`
	Chat struct {
		UID string `json:"uid"`
	} `json:"chat"`
	Address struct {
		Log string `json:"log"`
		Seq uint64 `json:"seq"`
	} `json:"address"`
}

// peopleAnswer asks the real handler and names every row's identity. A page that
// is partial or has a next page fails: the People queries are small.
func peopleAnswer(t *testing.T, a *app, query string) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape(query), nil))
	if rec.Code != 200 {
		t.Fatalf("search %q: %d %s", query, rec.Code, rec.Body.String())
	}
	var out peopleHandler
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Find == nil {
		t.Fatalf("search %q carried no find block", query)
	}
	if out.Find.Partial || out.Find.Next != "" {
		t.Fatalf("search %q is paged or partial (partial=%v next=%q); the People queries must fit one page: %.300s", query, out.Find.Partial, out.Find.Next, rec.Body.String())
	}
	set := map[string]bool{}
	add := func(rows []peopleRow) {
		for _, r := range rows {
			set[fmt.Sprintf("%s|%s|%s|%d", r.Kind, r.Chat.UID, r.Address.Log, r.Address.Seq)] = true
		}
	}
	add(out.Find.Rows)
	for _, s := range out.Find.Sections {
		if s.Next != "" {
			t.Fatalf("search %q has a section with more pages", query)
		}
		add(s.Rows)
	}
	return sortedFindKeys(set)
}

// peopleParityQueries cover the People classes: each seat's comments, the sharer's
// own turn, forwarded and agent text (excluded from people:), the edit (the old
// text never matches), groups (and their place under people:), type:comment, and
// the stale comment text that must match nothing.
var peopleParityQueries = []struct {
	class, query, key, kind, token string
}{
	{"comments", "people: " + peopleCommentToken, "people", "", peopleCommentToken},
	{"human-turn", "people: " + peopleTurnToken, "people", "", peopleTurnToken},
	{"forwarded-excluded", "people: " + peopleForwardToken, "people", "", peopleForwardToken},
	{"agent-excluded", "people: " + peopleAgentToken, "people", "", peopleAgentToken},
	{"forwarded-plain", peopleForwardToken, "", "", peopleForwardToken},
	{"agent-plain", peopleAgentToken, "", "", peopleAgentToken},
	{"edit-current", "people: " + peopleEditNewToken, "people", "", peopleEditNewToken},
	{"edit-stale", "people: " + peopleEditOldToken, "people", "", peopleEditOldToken},
	{"edit-stale-plain", peopleEditOldToken, "", "", peopleEditOldToken},
	{"group", "groups: " + peopleGroupToken, "group", "", peopleGroupToken},
	{"group-alias", "group: " + peopleGroupToken, "group", "", peopleGroupToken},
	{"group-under-people", "people: " + peopleGroupToken, "people", "", peopleGroupToken},
	{"people-not-in-group", "groups: " + peopleCommentToken, "group", "", peopleCommentToken},
	{"general-under-people", "people: " + peopleGeneralToken, "people", "", peopleGeneralToken},
	{"general-not-group", "groups: " + peopleGeneralToken, "group", "", peopleGeneralToken},
	{"direct-under-people", "people: " + peopleDirectToken, "people", "", peopleDirectToken},
	{"direct-not-group", "groups: " + peopleDirectToken, "group", "", peopleDirectToken},
	{"comment-kind", "type:comment " + peopleCommentToken, "", "comment", peopleCommentToken},
	{"plain-comments", peopleCommentToken, "", "", peopleCommentToken},
	// G13e: the attachments. A file is a human comment's item, named by its file name.
	{"file-shared", "people: " + peopleSharedFileToken, "people", "", peopleSharedFileToken},
	{"file-shared-plain", peopleSharedFileToken, "", "", peopleSharedFileToken},
	{"file-kind", "type:file " + peopleSharedFileToken, "", "file", peopleSharedFileToken},
	{"file-group", "group: " + peopleGroupFileToken, "group", "", peopleGroupFileToken},
	{"file-group-under-people", "people: " + peopleGroupFileToken, "people", "", peopleGroupFileToken},
	{"file-shared-not-group", "groups: " + peopleSharedFileToken, "group", "", peopleSharedFileToken},
}

// TestFindCorpusPeopleParity runs the real handler over a scratch copy of the
// People corpus (SCIMUX_FIND_PEOPLE_CORPUS names it) and compares every class with
// the independent oracle over the People truth lines. It skips without the
// corpus, so the normal suites are unchanged.
func TestFindCorpusPeopleParity(t *testing.T) {
	root := os.Getenv(peopleEnvPeopleCorp)
	if root == "" {
		t.Skipf("%s is not set", peopleEnvPeopleCorp)
	}
	start := time.Now()
	items := peopleTruth(t, filepath.Join(root, "truth.jsonl"))
	if len(items) == 0 {
		t.Fatal("the corpus holds no People truth lines")
	}
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	publishFindIndex(t, a)
	for _, q := range peopleParityQueries {
		q := q
		t.Run(q.class, func(t *testing.T) {
			want := peopleOracle(items, q.key, q.kind, q.token)
			got := peopleAnswer(t, a, q.query)
			if strings.Join(want, "\n") != strings.Join(got, "\n") {
				t.Errorf("query %q:\n oracle %v\n handler %v", q.query, want, got)
			}
			t.Logf("query %q (%s): oracle %d, handler %d", q.query, q.class, len(want), len(got))
		})
	}
	t.Logf("People parity over %d items in %s", len(items), time.Since(start).Round(time.Millisecond))
}

// G13e: one People attachment in the shared chat and one in the group. Each is a
// comment whose manifest names its file; the bytes are retained under the
// comment's sequence, which is what the download route serves. The names carry
// unique tokens; the bytes are synthetic (a text file and a 4x4 PNG).
const (
	peopleSharedFileToken = "peopleattachword"
	peopleGroupFileToken  = "peoplegroupattachword"
	peopleSharedFileName  = "people-plan-peopleattachword.md"
	peopleGroupFileName   = "people-photo-peoplegroupattachword.png"
	peopleSharedFileID    = "eeeeeeeeeeeeeeee"
	peopleGroupFileID     = "ffffffffffffffff"
	peopleSharedFileMIME  = "text/markdown; charset=utf-8"
	peopleGroupFileMIME   = "image/png"
	peopleFileConfigHash  = "9999999999999999999999999999999999999999999999999999999999999999"
	peopleSharedFileSeq   = 5
	peopleGroupFileSeq    = 2
)

// peopleFixtureFiles returns the two synthetic payloads: a text file and a 4x4
// PNG. Both are deterministic, so the generator and the test agree on the bytes.
func peopleFixtureFiles(t *testing.T) (textBytes, pngBytes []byte) {
	t.Helper()
	textBytes = []byte("# Harbor plan\n\nSynthetic plan text for the People fixture.\n")
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 0x7f
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return textBytes, buf.Bytes()
}

// peopleFileStage is one retained attachment: its logical id, its bytes and the
// metadata that the manifest and the download route name.
func peopleFileStage(t *testing.T, id, name, mime string, data []byte) team.PeopleStage {
	t.Helper()
	sum := sha256.Sum256(data)
	return team.PeopleStage{ID: id, Hash: hex.EncodeToString(sum[:]), Name: name, MIME: mime, ConfigHash: peopleFileConfigHash, Data: data}
}

// peopleFileBody is the comment body that postPeopleFileComment writes for one
// attachment: the content text, the fallback text, and a version-1 manifest.
func peopleFileBody(t *testing.T, text string, file team.PeopleStage) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(struct {
		Version            int                          `json:"v"`
		Type               string                       `json:"t"`
		Text               string                       `json:"text"`
		Anchor             uint64                       `json:"anchor"`
		ContentText        string                       `json:"content_text"`
		AttachmentsVersion int                          `json:"people_attachments_version"`
		Attachments        []peopleAttachmentDescriptor `json:"people_attachments"`
	}{1, "comment", text + "\n" + peopleAttachmentNotice, 0, text, 1,
		[]peopleAttachmentDescriptor{{ID: file.ID, SHA256: file.Hash, Size: int64(len(file.Data)), Name: file.Name, MIME: file.MIME}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestPeopleCorpusAttachments: the small People profile carries one attachment in
// the shared chat and one in the group. Each has a truth line, a Find row under
// its own token that the oracle agrees with, and a download route that serves
// the retained bytes under the file's own name.
func TestPeopleCorpusAttachments(t *testing.T) {
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small-people"])
	items := peopleTruth(t, filepath.Join(root, "truth.jsonl"))
	var files []findTruth
	for _, it := range items {
		if it.Role == "file" {
			files = append(files, it)
		}
	}
	if len(files) != 2 {
		t.Fatalf("People attachments in truth: %d, want 2 (one shared, one group)", len(files))
	}
	if files[0].Text != peopleSharedFileName || files[0].Scope != "shared" || files[1].Text != peopleGroupFileName || files[1].Scope != "group" {
		t.Fatalf("People attachment truth lines: %+v", files)
	}
	a := newFindCorpusApp(t, root)
	publishFindIndex(t, a)
	for _, q := range []struct{ query, key, kind, token string }{
		{"people: " + peopleSharedFileToken, "people", "", peopleSharedFileToken},
		{"type:file " + peopleSharedFileToken, "", "file", peopleSharedFileToken},
		{"group: " + peopleGroupFileToken, "group", "", peopleGroupFileToken},
		{"groups: " + peopleSharedFileToken, "group", "", peopleSharedFileToken},
	} {
		want := peopleOracle(items, q.key, q.kind, q.token)
		if got := peopleAnswer(t, a, q.query); strings.Join(want, "\n") != strings.Join(got, "\n") {
			t.Errorf("query %q:\n oracle %v\n handler %v", q.query, want, got)
		}
	}
	dataDir := filepath.Join(root, "data")
	textBytes, pngBytes := peopleFixtureFiles(t)
	h := newTeamHandler(dataDir, fixedTeamClock(), nil)
	for _, c := range []struct {
		path, name string
		data       []byte
	}{
		{"/api/team/subscriptions/" + peopleServer + "/" + peopleSharer + "/" + peopleChat + "/" + peopleGen +
			fmt.Sprintf("/attachments/%d/%s", peopleSharedFileSeq, peopleSharedFileID), peopleSharedFileName, textBytes},
		{"/api/team/subscriptions/" + peopleServer + "/" + peopleServer + "/" + peopleGroup + "/" + peopleGroupGen +
			fmt.Sprintf("/attachments/%d/%s", peopleGroupFileSeq, peopleGroupFileID), peopleGroupFileName, pngBytes},
	} {
		rec := doTeam(h, http.MethodGet, peopleTestURL(t, dataDir, c.path), "")
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.data) {
			t.Errorf("download %s: status %d, %d bytes (want %d bytes)", c.name, rec.Code, rec.Body.Len(), len(c.data))
		}
		if !strings.Contains(rec.Header().Get("Content-Disposition"), c.name) {
			t.Errorf("download %s: disposition %q", c.name, rec.Header().Get("Content-Disposition"))
		}
	}
}
