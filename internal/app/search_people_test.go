package app

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// Synthetic People identities for the find tests: fixed fill patterns and the
// seats Ada and Ben.
var (
	spServer = strings.Repeat("1", 32)
	spSharer = strings.Repeat("3", 32)
	spChat   = strings.Repeat("4", 16)
	spGen    = strings.Repeat("6", 16)
	spAda    = strings.Repeat("a", 32)
	spPeople = "team:" + spServer + "/" + spSharer + "/" + spChat + "/" + spGen
)

// spSub is a complete subscription of the fixture's shared chat with the given
// access and state; SaveSubs validates every field.
func spSub(access, state string) team.Subscription {
	return team.Subscription{Server: spServer, Owner: spSharer, Chat: spChat, Generation: spGen, ServerName: "Lab One",
		OwnerName: "Ben", Title: "poller timeout", Access: access, State: state, FirstSeen: "2026-11-14T09:00:00Z"}
}

// spWritePeople writes one live shared copy with one comment by Ada and the
// names of the seats, all under the app's data directory.
func spWritePeople(t *testing.T, a *app) {
	t.Helper()
	dir := filepath.Dir(a.uiPath)
	id := team.CopyID{Server: spServer, Owner: spSharer, Chat: spChat, Generation: spGen}
	if err := team.SaveSubs(dir, []team.Subscription{spSub("write", "live")}); err != nil {
		t.Fatal(err)
	}
	if err := team.SavePeople(dir, []team.Person{{Server: spServer, Seat: spAda, Name: "Ada"}}); err != nil {
		t.Fatal(err)
	}
	comment := team.MirrorRecord{Seq: 1, Key: "c/0000000000000001", Author: spAda, At: "2026-11-14T09:01:00.000Z",
		Body: json.RawMessage(`{"v":1,"t":"comment","text":"quarry-23 merged","anchor":0}`)}
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{comment}); err != nil {
		t.Fatal(err)
	}
}

// spAnswer is the part of a find answer these tests read.
type spAnswer struct {
	Find struct {
		Rows []struct {
			Kind string `json:"kind"`
			Chat struct {
				Title string `json:"title"`
			} `json:"chat"`
			Address struct {
				Log string `json:"log"`
				Seq uint64 `json:"seq"`
			} `json:"address"`
			People *findPeopleJSON `json:"people"`
		} `json:"rows"`
		Sections []struct {
			Name string `json:"name"`
			Rows []struct {
				Kind string `json:"kind"`
			} `json:"rows"`
		} `json:"sections"`
	} `json:"find"`
}

// spSearch answers one request over the People fixture.
func spSearch(t *testing.T, a *app, raw string) spAnswer {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?"+raw, nil))
	var out spAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestPeopleCommentsAreFoundAndNamedInFind(t *testing.T) {
	a := findFixture(t, false)
	spWritePeople(t, a)
	publishFindIndex(t, a)
	out := spSearch(t, a, "q="+url.QueryEscape("people: quarry"))
	if len(out.Find.Rows) != 1 {
		t.Fatalf("people: quarry rows = %+v, want the one comment", out.Find.Rows)
	}
	r := out.Find.Rows[0]
	if r.Kind != "comment" || r.Chat.Title != "poller timeout" || r.Address.Log != "comments" || r.Address.Seq != 1 {
		t.Fatalf("row = %+v, want a comment of poller timeout at comments/1", r)
	}
	if r.People == nil || r.People.Scope != "shared" || r.People.Author != spAda || r.People.AuthorName != "Ada" || r.People.Server != spServer {
		t.Fatalf("row People = %+v, want scope shared, Ada's id and name, and the copy's server", r.People)
	}
}

func TestAPeopleOriginIsThisChatAndTheAnswerFindsIt(t *testing.T) {
	a := findFixture(t, false)
	spWritePeople(t, a)
	publishFindIndex(t, a)
	out := spSearch(t, a, "q=quarry&origin="+url.QueryEscape(spPeople))
	if len(out.Find.Sections) == 0 || out.Find.Sections[0].Name != "this_chat" || len(out.Find.Sections[0].Rows) != 1 {
		t.Fatalf("sections = %+v, want this_chat with the comment for a People origin", out.Find.Sections)
	}
}

func TestSubscriptionListIsReadAgainOnlyWhenItChanges(t *testing.T) {
	dir := t.TempDir()
	one := []team.Subscription{spSub("read", "live")}
	if err := team.SaveSubs(dir, one); err != nil {
		t.Fatal(err)
	}
	read := subsReader(dir)
	if got := read(); len(got) != 1 {
		t.Fatalf("subscriptions = %d, want 1", len(got))
	}
	if err := team.SaveSubs(dir, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(); len(got) != 0 {
		t.Fatalf("after the list was emptied, subscriptions = %d, want 0", len(got))
	}
	if err := team.SaveSubs(dir, one); err != nil {
		t.Fatal(err)
	}
	if got := read(); len(got) != 1 {
		t.Fatalf("subscriptions after the list was saved again = %d, want 1", len(got))
	}
	if err := os.WriteFile(filepath.Join(dir, team.SubsFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(); len(got) != 1 {
		t.Fatalf("a damaged list must keep the last good list: got %d, want 1", len(got))
	}
}

func TestPeopleFilesAreAdmittedOnlyWithAValidManifest(t *testing.T) {
	good := team.MirrorRecord{Seq: 2, Key: "c/0000000000000002", Author: spAda, At: "2026-11-14T09:02:00.000Z",
		Body: json.RawMessage(`{"v":1,"t":"comment","text":"quarry-31 plot\n[Attachments unavailable in this version of scimux.]","anchor":0,` +
			`"content_text":"quarry-31 plot","people_attachments_version":1,"people_attachments":[{"id":"9999999999999999",` +
			`"sha256":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","size":12,"name":"plot.png","mime":"image/png"}]}`)}
	c, ok := peopleFilesOf(good)
	if !ok || c.Text != "quarry-31 plot" || len(c.Files) != 1 || c.Files[0].Name != "plot.png" || c.Files[0].ID != "9999999999999999" || c.Files[0].Size != 12 {
		t.Fatalf("admitted comment = %+v, %v; want its text and its one file", c, ok)
	}
	plain := team.MirrorRecord{Seq: 3, Key: "c/0000000000000003", Author: spAda, At: "2026-11-14T09:03:00.000Z",
		Body: json.RawMessage(`{"v":1,"t":"comment","text":"plain words","anchor":0}`)}
	if _, ok := peopleFilesOf(plain); ok {
		t.Fatal("a comment without a manifest was admitted with files")
	}
	unsafe := good
	unsafe.Body = json.RawMessage(strings.Replace(string(good.Body), `"name":"plot.png"`, `"name":"../plot.png"`, 1))
	if _, ok := peopleFilesOf(unsafe); ok {
		t.Fatal("a manifest with an unsafe file name was admitted")
	}
}

func TestPeopleSourcesAreReadableOnlyWhileTheSubscriptionIsLive(t *testing.T) {
	base := team.Subscription{Server: spServer, Owner: spSharer, Chat: spChat, Generation: spGen, Title: "poller timeout", FirstSeen: "2026-11-14T09:00:00Z"}
	live, ended, own := base, base, base
	live.Access, live.State = "write", "live"
	ended.Access, ended.State = "write", "ended"
	own.Access, own.State, own.Chat = "owner", "live", strings.Repeat("5", 16)
	got := peopleSources([]team.Subscription{live, ended, own})
	if len(got) != 3 {
		t.Fatalf("People sources = %d, want one per subscription", len(got))
	}
	if !got[0].Readable || got[1].Readable || !got[2].Readable || got[2].Access != "owner" {
		t.Fatalf("readable = %v %v %v, want live readable, ended not, owner live readable", got[0].Readable, got[1].Readable, got[2].Readable)
	}
	if got[0].Title != "poller timeout" || got[0].Created != "2026-11-14T09:00:00Z" || got[0].ID.Chat != spChat {
		t.Fatalf("source = %+v, want the chat's title, first-seen time and identity", got[0])
	}
}

// A data directory that cannot be statted (a file where a directory should be)
// has no readable subscription list: the reader keeps its last list, which is none.
func TestASubscriptionListThatCannotBeStattedIsNotPurged(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := subsReader(notDir)(); got != nil {
		t.Fatalf("subscriptions under an unstattable directory = %v, want none", got)
	}
}

// A comment whose body is not JSON admits no files.
func TestAPeopleCommentThatIsNotJSONAdmitsNoFiles(t *testing.T) {
	if _, ok := peopleFilesOf(team.MirrorRecord{Seq: 4, Body: json.RawMessage(`not json`)}); ok {
		t.Fatal("a comment body that is not JSON was admitted")
	}
}

// A damaged subscription list adds no People chat titles to the heads.
func TestAPeopleHeadsAreNotAddedFromADamagedList(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, team.SubsFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	heads := map[string]searchSource{"node:alpha": {title: "Alpha"}}
	addPeopleHeads(heads, dir)
	if len(heads) != 1 {
		t.Fatalf("heads after a damaged list = %v, want the node heads only", heads)
	}
}

// Without an answer there are no names to apply.
func TestNoAnswerHasNoNamesToApply(t *testing.T) {
	applyPeopleFields(nil, t.TempDir())
}

// G13c S6: a People row names its copy's instance, the value the attachment routes
// require (copy_instance). The answer carries it as an additive People field, read
// from the subscription list at answer time, never stored in the index.
func TestPeopleRowsCarryTheListedCopyInstanceForTheirAttachments(t *testing.T) {
	original := readCopyInstance
	t.Cleanup(func() { readCopyInstance = original })
	readCopyInstance = func(dataDir string, id team.CopyID) (string, error) {
		return strings.Repeat("e", 32), nil
	}
	a := findFixture(t, false)
	spWritePeople(t, a)
	publishFindIndex(t, a)
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape("people: quarry"), nil))
	var raw struct {
		Find struct {
			Rows []struct {
				People map[string]any `json:"people"`
			} `json:"rows"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	if len(raw.Find.Rows) != 1 || raw.Find.Rows[0].People == nil {
		t.Fatalf("rows = %+v, want the one People comment", raw.Find.Rows)
	}
	if got := raw.Find.Rows[0].People["copy_instance"]; got != strings.Repeat("e", 32) {
		t.Fatalf("People.copy_instance = %v, want the listed copy's instance", got)
	}
}

// G13c S6 coverage: each copy's instance is read once per answer, the roster is
// read only for an authored row, a row that is not a People row is left alone,
// and a seat the roster does not name has an empty name.
func TestPeopleFieldsAreReadOncePerCopyAndNamesOnce(t *testing.T) {
	original := readCopyInstance
	t.Cleanup(func() { readCopyInstance = original })
	other := strings.Repeat("5", 16)
	var asked []team.CopyID
	readCopyInstance = func(dataDir string, id team.CopyID) (string, error) {
		asked = append(asked, id)
		return strings.Repeat("e", 32), nil
	}
	dir := t.TempDir()
	if err := team.SavePeople(dir, []team.Person{{Server: spServer, Seat: spAda, Name: "Ada"}}); err != nil {
		t.Fatal(err)
	}
	ans := &findAnswerJSON{
		Rows: []findRowJSON{
			{Kind: "comment", People: &findPeopleJSON{Server: spServer, Owner: spSharer, Chat: spChat, Generation: spGen, Author: spAda}},
			{Kind: "file", People: &findPeopleJSON{Server: spServer, Owner: spSharer, Chat: spChat, Generation: spGen}},
			{Kind: "message"},
		},
		Sections: []findSectionJSON{{Rows: []findRowJSON{
			{Kind: "comment", People: &findPeopleJSON{Server: spServer, Owner: spSharer, Chat: other, Generation: spGen, Author: "unknown-seat"}},
		}}},
	}
	applyPeopleFields(ans, dir)
	if len(asked) != 2 {
		t.Fatalf("copy instances read %d times, want once per copy (2)", len(asked))
	}
	if got := ans.Rows[0].People; got.AuthorName != "Ada" || got.CopyInstance != strings.Repeat("e", 32) {
		t.Fatalf("authored row People = %+v, want Ada and the copy's instance", got)
	}
	if got := ans.Rows[1].People; got.AuthorName != "" || got.CopyInstance != strings.Repeat("e", 32) {
		t.Fatalf("unauthored row People = %+v, want no name and the copy's instance", got)
	}
	if got := ans.Sections[0].Rows[0].People; got.AuthorName != "" {
		t.Fatalf("unknown seat named %q, want empty", got.AuthorName)
	}
	if ans.Rows[2].People != nil {
		t.Fatal("a row that is not a People row gained People fields")
	}
}
