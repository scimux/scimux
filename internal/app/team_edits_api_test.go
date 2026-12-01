package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/scimux/scimux/internal/identity"
	"github.com/scimux/scimux/internal/team"
)

// fileCommentBody is a stored file comment with an empty caption: its text is
// the attachment notice and its files sit under people_attachments.
const fileCommentBody = `{"v":1,"t":"comment","text":"[Attachments unavailable in this version of scimux.]","anchor":0,"people_attachments_version":1,"people_attachments":[{"id":"0123456789abcdef"}]}`

type editAppend struct{ key, body string }

// editRelay is a synthetic relay for People writes. It remembers each appended
// key, so an exact retry answers as a duplicate with the same sequence. It can
// answer a fixed status, and it can run a hook before answering a POST.
type editRelay struct {
	mu      sync.Mutex
	status  int
	onPost  func()
	seqs    map[string]uint64
	appends []editAppend
}

func (rl *editRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/hello" {
		_, _ = io.WriteString(w, helloJSON(teamServerID, "Synthetic"))
		return
	}
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/comments") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	rl.mu.Lock()
	hook, status := rl.onPost, rl.status
	rl.mu.Unlock()
	if hook != nil {
		hook()
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	var req struct {
		Entries []struct {
			Key  string          `json:"key"`
			Body json.RawMessage `json:"body"`
		} `json:"entries"`
	}
	if json.Unmarshal(raw, &req) != nil || len(req.Entries) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	entry := req.Entries[0]
	rl.mu.Lock()
	seq, duplicate := rl.seqs[entry.Key]
	if !duplicate {
		seq = uint64(len(rl.seqs)) + 2
		rl.seqs[entry.Key] = seq
		rl.appends = append(rl.appends, editAppend{key: entry.Key, body: string(entry.Body)})
	}
	rl.mu.Unlock()
	_, _ = fmt.Fprintf(w, `{"generation":"%s","results":[{"key":"%s","seq":%d,"duplicate":%t}],"last":%d}`, subGen, entry.Key, seq, duplicate, seq)
}

func (rl *editRelay) appended() []editAppend {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return append([]editAppend(nil), rl.appends...)
}

// editFixture is a joined, writable chat whose copy holds: 1 a comment by the
// viewer, 2 a comment by another member, 3 a reaction by that member on 1, and
// 4 a file comment by the viewer with an empty caption.
type editFixture struct {
	h     http.Handler
	dir   string
	relay *editRelay
	path  string
}

func newEditFixture(t *testing.T, wrap func(*team.Client)) *editFixture {
	t.Helper()
	relay := &editRelay{seqs: make(map[string]uint64)}
	srv := httptest.NewServer(relay)
	t.Cleanup(srv.Close)
	client := clientFor(srv)
	if wrap != nil {
		wrap(client)
	}
	h, dir := testTeamSurface(t, client)
	joinLab(t, dir, teamServerID, srv.URL)
	seedSub(t, dir, writableReactionSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	viewer, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.EnsurePeopleCopyInstance(dir, id); err != nil {
		t.Fatal(err)
	}
	rows := []team.MirrorRecord{
		{Seq: 1, Key: "c/0000000000000001", Author: string(viewer), At: "2026-11-14T09:30:00.000Z", Body: json.RawMessage(`{"v":1,"t":"comment","text":"draft v1","anchor":0}`)},
		{Seq: 2, Key: "c/0000000000000002", Author: subOwner, At: "2026-11-14T09:31:00.000Z", Body: json.RawMessage(`{"v":1,"t":"comment","text":"not yours","anchor":0}`)},
		{Seq: 3, Key: "r/0000000000000003", Author: subOwner, At: "2026-11-14T09:32:00.000Z", Body: json.RawMessage(`{"v":1,"t":"reaction","target":1,"emoji":"thumbs_up","active":true}`)},
		{Seq: 4, Key: "c/0000000000000004", Author: string(viewer), At: "2026-11-14T09:33:00.000Z", Body: json.RawMessage(fileCommentBody)},
	}
	if err := team.AppendCopy(dir, id, team.CommentsLog, rows); err != nil {
		t.Fatal(err)
	}
	instance, err := team.ReadPeopleCopyInstance(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	return &editFixture{h: h, dir: dir, relay: relay, path: subReadPath() + "/edits?copy_instance=" + instance}
}

func editJSON(target, text, key string) string {
	return fmt.Sprintf(`{"target":%s,"text":%q,"key":%q}`, target, text, key)
}

func TestTeamEditPostAppendsAuthorsEditIdempotently(t *testing.T) {
	f := newEditFixture(t, nil)
	first := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"draft v2","key":"0123456789abcdef"}`)
	var got struct {
		Seq uint64 `json:"seq"`
	}
	if first.Code != http.StatusOK || json.Unmarshal(first.Body.Bytes(), &got) != nil || got.Seq != 2 {
		t.Fatalf("edit post = %d %s", first.Code, first.Body.String())
	}
	if appends := f.relay.appended(); len(appends) != 1 || appends[0].key != "e/0123456789abcdef" || appends[0].body != `{"v":1,"t":"edit","target":1,"text":"draft v2"}` {
		t.Fatalf("relay saw %+v", appends)
	}
	retry := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"draft v2","key":"0123456789abcdef"}`)
	if retry.Code != http.StatusOK || json.Unmarshal(retry.Body.Bytes(), &got) != nil || got.Seq != 2 || len(f.relay.appended()) != 1 {
		t.Fatalf("exact retry was not idempotent: %d %s", retry.Code, retry.Body.String())
	}
	html := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"<b>&</b> ✓","key":"fedcba9876543210"}`)
	if html.Code != http.StatusOK {
		t.Fatalf("html text post = %d %s", html.Code, html.Body.String())
	}
	if appends := f.relay.appended(); len(appends) != 2 || appends[1].body != `{"v":1,"t":"edit","target":1,"text":"<b>&</b> ✓"}` {
		t.Fatalf("edit body was escaped or changed: %+v", appends)
	}
	limit := doTeam(f.h, http.MethodPost, f.path, editJSON("1", strings.Repeat("a", 16384), "1111111111111111"))
	if limit.Code != http.StatusOK {
		t.Fatalf("16384-byte edit = %d %s", limit.Code, limit.Body.String())
	}
	caption := doTeam(f.h, http.MethodPost, f.path, `{"target":4,"text":"","key":"2222222222222222"}`)
	if caption.Code != http.StatusOK {
		t.Fatalf("empty caption on a file comment = %d %s", caption.Code, caption.Body.String())
	}
	if appends := f.relay.appended(); len(appends) != 4 || appends[3].body != `{"v":1,"t":"edit","target":4,"text":""}` {
		t.Fatalf("file caption edit = %+v", appends)
	}
}

func TestTeamEditPostRequiresOwnCommentTarget(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"another member's comment", `{"target":2,"text":"x","key":"0123456789abcdef"}`, http.StatusForbidden, "not_author"},
		{"reaction target", `{"target":3,"text":"x","key":"0123456789abcdef"}`, http.StatusBadRequest, "bad_request"},
		{"missing target", `{"target":9,"text":"x","key":"0123456789abcdef"}`, http.StatusBadRequest, "bad_request"},
		{"zero target", `{"target":0,"text":"x","key":"0123456789abcdef"}`, http.StatusBadRequest, "bad_request"},
		{"blank text on a text comment", `{"target":1,"text":" \n\t ","key":"0123456789abcdef"}`, http.StatusBadRequest, "bad_request"},
		{"empty text on a text comment", `{"target":1,"text":"","key":"0123456789abcdef"}`, http.StatusBadRequest, "bad_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, nil)
			rec := doTeam(f.h, http.MethodPost, f.path, tc.body)
			assertAPIError(t, rec, tc.status, tc.code)
			if len(f.relay.appended()) != 0 {
				t.Fatal("a refused edit reached the relay")
			}
		})
	}
}

func TestTeamEditPostRejectsMalformedBodies(t *testing.T) {
	key := `,"key":"0123456789abcdef"}`
	for _, body := range []string{
		`{"target":1,"text":"x","key":"0123456789abcdef","extra":1}`,
		`{"target":1,"text":"x"}`,
		`{"target":1,"text":"x","key":"0123456789ABCDEF"}`,
		`{"target":1,"text":"x","key":"0123456789abcde"}`,
		`{"target":1,"key":"0123456789abcdef"}`,
		`{"text":"x","key":"0123456789abcdef"}`,
		`{"target":1,"text":"x","key":"0123456789abcdef"} {}`,
		`{"target":1,"text":"ok"`,
		`{"target":1,"text":"` + strings.Repeat("a", 16385) + `"` + key,
		"{\"target\":1,\"text\":\"\xff\"" + key,
		`{"target":1,"text":"` + strings.Repeat("a", 64<<10) + `"` + key,
	} {
		f := newEditFixture(t, nil)
		rec := doTeam(f.h, http.MethodPost, f.path, body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %.60q... = %d %s", body, rec.Code, rec.Body.String())
		}
		if len(f.relay.appended()) != 0 {
			t.Errorf("body %.60q... reached the relay", body)
		}
	}
}

func TestTeamEditPostFencesCopyInstance(t *testing.T) {
	f := newEditFixture(t, nil)
	body := `{"target":1,"text":"x","key":"0123456789abcdef"}`
	base := subReadPath() + "/edits"
	for _, tc := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"missing", base, http.StatusConflict, "copy_instance_required"},
		{"extra query", f.path + "&after=0", http.StatusConflict, "copy_instance_required"},
		{"changed", base + "?copy_instance=" + strings.Repeat("f", 32), http.StatusConflict, "copy_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAPIError(t, doTeam(f.h, http.MethodPost, tc.path, body), tc.status, tc.code)
		})
	}
}

func TestTeamEditPostReportsSubscriptionState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, dir string)
		status int
		code   string
	}{
		{"read only", func(t *testing.T, dir string) {
			subs := loadSubFile(t, dir)
			subs[0].Access = "read"
			if err := team.SaveSubs(dir, subs); err != nil {
				t.Fatal(err)
			}
		}, http.StatusForbidden, "read_only"},
		{"ended", func(t *testing.T, dir string) {
			subs := loadSubFile(t, dir)
			subs[0].State = "ended"
			if err := team.SaveSubs(dir, subs); err != nil {
				t.Fatal(err)
			}
		}, http.StatusConflict, "not_active"},
		{"not joined", func(t *testing.T, dir string) {
			if err := team.Remove(dir, teamServerID); err != nil {
				t.Fatal(err)
			}
		}, http.StatusConflict, "not_active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, nil)
			tc.change(t, f.dir)
			rec := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"x","key":"0123456789abcdef"}`)
			assertAPIError(t, rec, tc.status, tc.code)
			if len(f.relay.appended()) != 0 {
				t.Fatal("a refused edit reached the relay")
			}
		})
	}
}

func TestTeamEditRouteAcceptsOnlyPost(t *testing.T) {
	f := newEditFixture(t, nil)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := doTeam(f.h, method, f.path, `{"target":1,"text":"x","key":"0123456789abcdef"}`)
		assertAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}

func TestTeamEditPostMapsRelayResults(t *testing.T) {
	failAppend := func(c *team.Client) { c.Transport = reactionFailAppendRoundTripper{base: c.Transport} }
	for _, tc := range []struct {
		name       string
		status     int
		wrap       func(*team.Client)
		wantStatus int
		wantCode   string
	}{
		{name: "missing channel", status: http.StatusNotFound, wantStatus: http.StatusConflict, wantCode: "not_active"},
		{name: "stale generation", status: http.StatusConflict, wantStatus: http.StatusConflict, wantCode: "not_active"},
		{name: "forbidden", status: http.StatusForbidden, wantStatus: http.StatusForbidden, wantCode: "read_only"},
		{name: "unauthorized", status: http.StatusUnauthorized, wantStatus: http.StatusBadGateway, wantCode: "refused"},
		{name: "offline", wrap: failAppend, wantStatus: http.StatusBadGateway, wantCode: "offline"},
		{name: "protocol failure", status: http.StatusInternalServerError, wantStatus: http.StatusBadGateway, wantCode: "changed"},
		{name: "quota", status: http.StatusInsufficientStorage, wantStatus: http.StatusInsufficientStorage, wantCode: "server_full"},
		{name: "too large", status: http.StatusRequestEntityTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, tc.wrap)
			f.relay.status = tc.status
			rec := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"x","key":"0123456789abcdef"}`)
			assertAPIError(t, rec, tc.wantStatus, tc.wantCode)
			// Relay outcomes never end the subscription: a retry may still be sent.
			if subs := loadSubFile(t, f.dir); subs[0].State != "live" {
				t.Fatalf("relay outcome ended the subscription: %q", subs[0].State)
			}
		})
	}
}

func TestTeamEditPostRejectsAuthorityLostMidRequest(t *testing.T) {
	f := newEditFixture(t, nil)
	f.relay.onPost = func() {
		subs, err := team.LoadSubs(f.dir)
		if err != nil {
			t.Error(err)
			return
		}
		subs[0].Access = "read"
		if err := team.SaveSubs(f.dir, subs); err != nil {
			t.Error(err)
		}
	}
	rec := doTeam(f.h, http.MethodPost, f.path, `{"target":1,"text":"x","key":"0123456789abcdef"}`)
	assertAPIError(t, rec, http.StatusConflict, "copy_changed")
}

func editRecord(seq uint64, author string, target uint64, text string) team.MirrorRecord {
	body, _ := json.Marshal(map[string]any{"v": 1, "t": "edit", "target": target, "text": text})
	return team.MirrorRecord{Seq: seq, Key: fmt.Sprintf("e/%016x", seq), Author: author, At: "2026-11-14T09:40:00.000Z", Body: body}
}

func TestTeamCommentsReadReturnsValidatedEdits(t *testing.T) {
	h, dir := testTeamSurface(t, team.NewClient())
	seedSub(t, dir, baseSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	viewer, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.EnsurePeopleCopyInstance(dir, id); err != nil {
		t.Fatal(err)
	}
	rows := []team.MirrorRecord{
		{Seq: 1, Key: "c/0000000000000001", Author: string(viewer), At: "2026-11-14T09:30:00.000Z", Body: json.RawMessage(`{"v":1,"t":"comment","text":"draft v1","anchor":0}`)},
		{Seq: 2, Key: "c/0000000000000002", Author: subOwner, At: "2026-11-14T09:31:00.000Z", Body: json.RawMessage(`{"v":1,"t":"comment","text":"not yours","anchor":0}`)},
		{Seq: 3, Key: "r/0000000000000003", Author: subOwner, At: "2026-11-14T09:32:00.000Z", Body: json.RawMessage(`{"v":1,"t":"reaction","target":1,"emoji":"thumbs_up","active":true}`)},
		{Seq: 4, Key: "c/0000000000000004", Author: string(viewer), At: "2026-11-14T09:33:00.000Z", Body: json.RawMessage(fileCommentBody)},
		editRecord(5, string(viewer), 1, "draft v2"),
		editRecord(6, subOwner, 1, "hijack"),
		editRecord(7, string(viewer), 2, "wrong author"),
		editRecord(8, string(viewer), 5, "edit of an edit"),
		editRecord(9, string(viewer), 1, "draft v3"),
		editRecord(10, string(viewer), 4, ""),
		editRecord(11, string(viewer), 1, " \n "),
		{Seq: 12, Key: "r/000000000000000c", Author: string(viewer), At: "2026-11-14T09:40:00.000Z", Body: json.RawMessage(`{"v":1,"t":"edit","target":1,"text":"bad prefix"}`)},
		editRecord(13, subOwner, 2, "not yours v2"),
	}
	if err := team.AppendCopy(dir, id, team.CommentsLog, rows); err != nil {
		t.Fatal(err)
	}
	rec := doTeam(h, http.MethodGet, subReadPath()+"/comments?after=0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("comments read = %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Entries   []map[string]any     `json:"entries"`
		Edits     []team.EditEvent     `json:"edits"`
		Reactions []team.ReactionEvent `json:"reactions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	type want struct {
		seq, target uint64
		text        string
		mine        bool
	}
	wantEdits := []want{{5, 1, "draft v2", true}, {9, 1, "draft v3", true}, {10, 4, "", true}, {13, 2, "not yours v2", false}}
	if len(got.Edits) != len(wantEdits) {
		t.Fatalf("edits = %+v", got.Edits)
	}
	for i, w := range wantEdits {
		edit := got.Edits[i]
		if edit.Seq != w.seq || edit.Target != w.target || edit.Text != w.text || edit.Mine != w.mine || edit.Type != "edit" || edit.Version != 1 {
			t.Errorf("edit %d = %+v, want %+v", i, edit, w)
		}
	}
	if got.Edits[3].Author != subOwner || got.Edits[0].Author != string(viewer) || got.Edits[0].Key != "e/0000000000000005" || got.Edits[0].At != "2026-11-14T09:40:00.000Z" {
		t.Errorf("edit envelope fields = %+v", got.Edits)
	}
	var entrySeqs []float64
	for _, entry := range got.Entries {
		entrySeqs = append(entrySeqs, entry["seq"].(float64))
		if entry["seq"] == float64(1) && entry["text"] != "draft v1" {
			t.Errorf("entry text changed by an edit: %v", entry["text"])
		}
	}
	if fmt.Sprint(entrySeqs) != "[1 2 4]" {
		t.Errorf("edits or invalid records leaked into entries: %v", entrySeqs)
	}
	if len(got.Reactions) != 1 || got.Reactions[0].Seq != 3 {
		t.Errorf("reactions = %+v", got.Reactions)
	}
}

func TestTeamCommentsReadEditsIsAnEmptyArray(t *testing.T) {
	h, dir := testTeamSurface(t, team.NewClient())
	seedSub(t, dir, baseSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	seedReactionTarget(t, dir, id, subOwner)
	rec := doTeam(h, http.MethodGet, subReadPath()+"/comments?after=0", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"edits":[]`) {
		t.Fatalf("edits must be an empty array: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTeamCommentsReadReportsDamagedEditTarget(t *testing.T) {
	h, dir := testTeamSurface(t, team.NewClient())
	seedSub(t, dir, baseSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	viewer, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedReactionTarget(t, dir, id, string(viewer))
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{editRecord(2, string(viewer), 1, "draft v2")}); err != nil {
		t.Fatal(err)
	}
	originalRead := readReactionCopy
	t.Cleanup(func() { readReactionCopy = originalRead })
	readReactionCopy = func(string, team.CopyID, string, uint64, int, int) ([]team.MirrorRecord, uint64, error) {
		return nil, 0, errors.New("synthetic target read failure")
	}
	rec := doTeam(h, http.MethodGet, subReadPath()+"/comments?after=0", "")
	assertAPIError(t, rec, http.StatusInternalServerError, "copy_damaged")
}

func TestTeamCommentsReadOmitsInvalidAnnotations(t *testing.T) {
	h, dir := testTeamSurface(t, team.NewClient())
	seedSub(t, dir, baseSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	viewer, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.EnsurePeopleCopyInstance(dir, id); err != nil {
		t.Fatal(err)
	}
	rows := []team.MirrorRecord{
		{Seq: 1, Key: "c/0000000000000001", Author: subOwner, At: "2026-11-14T09:30:00.000Z", Body: json.RawMessage(`{"v":1,"t":"comment","text":"hello","anchor":0}`)},
		{Seq: 2, Key: "r/0000000000000002", Author: subOwner, At: "2026-11-14T09:31:00.000Z", Body: json.RawMessage(`{"v":1,"t":"reaction","target":1,"emoji":"thumbs_up","active":true}`)},
		editRecord(3, string(viewer), 1, "not the author"),
	}
	if err := team.AppendCopy(dir, id, team.CommentsLog, rows); err != nil {
		t.Fatal(err)
	}
	rec := doTeam(h, http.MethodGet, subReadPath()+"/comments?after=0", "")
	var got struct {
		Entries   []map[string]any     `json:"entries"`
		Edits     []team.EditEvent     `json:"edits"`
		Reactions []team.ReactionEvent `json:"reactions"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("comments read = %d %s", rec.Code, rec.Body.String())
	}
	if len(got.Edits) != 0 || len(got.Reactions) != 0 || len(got.Entries) != 1 {
		t.Fatalf("invalid annotations were not omitted: edits=%+v reactions=%+v entries=%d", got.Edits, got.Reactions, len(got.Entries))
	}
}

func TestTeamCommentsReadDoesNotTrustAWrongTargetRecord(t *testing.T) {
	h, dir := testTeamSurface(t, team.NewClient())
	seedSub(t, dir, baseSub())
	id := team.CopyID{Server: teamServerID, Owner: subOwner, Chat: subChat, Generation: subGen}
	viewer, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedReactionTarget(t, dir, id, string(viewer))
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{editRecord(2, string(viewer), 1, "draft v2")}); err != nil {
		t.Fatal(err)
	}
	originalRead := readReactionCopy
	t.Cleanup(func() { readReactionCopy = originalRead })
	readReactionCopy = func(string, team.CopyID, string, uint64, int, int) ([]team.MirrorRecord, uint64, error) {
		return []team.MirrorRecord{{Seq: 9, Key: "c/0000000000000009", Author: string(viewer), Body: json.RawMessage(`{"v":1,"t":"comment","text":"other","anchor":0}`)}}, 9, nil
	}
	rec := doTeam(h, http.MethodGet, subReadPath()+"/comments?after=0", "")
	var got struct {
		Edits []team.EditEvent `json:"edits"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Edits) != 0 {
		t.Fatalf("a target record at another sequence was trusted: %d %s", rec.Code, rec.Body.String())
	}
}
