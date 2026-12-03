package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// G14 P1: a People attachment whose copy this seat can no longer read still has
// its bytes retained under the comment's sequence. The attachment route serves
// retained bytes before it asks the server, so the Find row must say present and
// carry the copy instance the route requires.

// peopleFileRow is the part of a file row these tests read.
type peopleFileRow struct {
	File *struct {
		AssetID      string `json:"asset_id"`
		Availability string `json:"availability"`
	} `json:"file"`
	Address struct {
		Log string `json:"log"`
		Seq uint64 `json:"seq"`
	} `json:"address"`
	People *struct {
		CopyInstance string `json:"copy_instance"`
	} `json:"people"`
}

// peopleFileRows answers query and returns its file rows (the People attachments).
func peopleFileRows(t *testing.T, a *app, query string) []peopleFileRow {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape(query), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("search %q: %d %s", query, rec.Code, rec.Body.String())
	}
	var out struct {
		Find struct {
			Rows     []json.RawMessage `json:"rows"`
			Sections []struct {
				Rows []json.RawMessage `json:"rows"`
			} `json:"sections"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var files []peopleFileRow
	add := func(raw json.RawMessage) {
		var row struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &row); err != nil || row.Kind != "file" {
			return
		}
		var f peopleFileRow
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	for _, r := range out.Find.Rows {
		add(r)
	}
	for _, s := range out.Find.Sections {
		for _, r := range s.Rows {
			add(r)
		}
	}
	return files
}

// endPeopleSubscription sets one subscription's state to ended in the data
// directory's subscription file, keeping every other field.
func endPeopleSubscription(t *testing.T, dataDir, title string) {
	t.Helper()
	path := filepath.Join(dataDir, team.SubsFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int              `json:"v"`
		Subs    []map[string]any `json:"subscriptions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range doc.Subs {
		if s["title"] == title {
			s["state"] = "ended"
			found = true
		}
	}
	if !found {
		t.Fatalf("no subscription titled %q", title)
	}
	out, err := json.Marshal(map[string]any{"v": doc.Version, "subscriptions": doc.Subs})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// sharedPeopleCopy is the shared chat's copy, the one whose attachment the tests
// read: its retained bytes live under the comment's sequence.
var sharedPeopleCopy = team.CopyID{Server: peopleServer, Owner: peopleSharer, Chat: peopleChat, Generation: peopleGen}

func sharedAttachmentPath() string {
	return fmt.Sprintf("/api/team/subscriptions/%s/%s/%s/%s/attachments/%d/%s",
		peopleServer, peopleSharer, peopleChat, peopleGen, peopleSharedFileSeq, peopleSharedFileID)
}

// TestPeopleRetainedAttachmentIsPresentWhenTheCopyEnded: the shared copy ended, so
// this seat cannot read it, but the attachment's bytes are retained. Find says the
// bytes are present, carries the copy instance, and the route serves the file.
func TestPeopleRetainedAttachmentIsPresentWhenTheCopyEnded(t *testing.T) {
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small-people"])
	dataDir := filepath.Join(root, "data")
	endPeopleSubscription(t, dataDir, "harbor sync")
	a := newFindCorpusApp(t, root)
	publishFindIndex(t, a)

	instance, err := team.ReadPeopleCopyInstance(dataDir, sharedPeopleCopy)
	if err != nil || instance == "" {
		t.Fatalf("copy instance: %q, %v", instance, err)
	}
	rows := peopleFileRows(t, a, "people: "+peopleSharedFileToken)
	if len(rows) != 1 || rows[0].File == nil {
		t.Fatalf("file rows for the shared attachment: %+v, want one", rows)
	}
	if got := rows[0].File.Availability; got != "present" {
		t.Errorf("availability %q, want present: the copy is not readable but its bytes are retained", got)
	}
	if rows[0].People == nil || rows[0].People.CopyInstance != instance {
		t.Errorf("row copy instance %+v, want %q", rows[0].People, instance)
	}
	textBytes, _ := peopleFixtureFiles(t)
	h := newTeamHandler(dataDir, fixedTeamClock(), nil)
	rec := doTeam(h, http.MethodGet, peopleTestURL(t, dataDir, sharedAttachmentPath()), "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), textBytes) {
		t.Errorf("download of the retained bytes: status %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), peopleSharedFileName) {
		t.Errorf("disposition %q, want the real file name", rec.Header().Get("Content-Disposition"))
	}
}

// TestPeopleAttachmentWithoutRetainedBytesStaysMissingWhenTheCopyEnded: the same
// ended copy, but nothing is retained for the attachment. Find keeps it missing
// and the route offers no bytes.
func TestPeopleAttachmentWithoutRetainedBytesStaysMissingWhenTheCopyEnded(t *testing.T) {
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small-people"])
	dataDir := filepath.Join(root, "data")
	endPeopleSubscription(t, dataDir, "harbor sync")
	retained := filepath.Join(dataDir, team.CopiesDir, peopleServer, peopleSharer, peopleChat, peopleGen,
		"people-records", team.CommentsLog, fmt.Sprint(peopleSharedFileSeq), peopleSharedFileID+".json")
	if err := os.Remove(retained); err != nil {
		t.Fatal(err)
	}
	a := newFindCorpusApp(t, root)
	publishFindIndex(t, a)

	rows := peopleFileRows(t, a, "people: "+peopleSharedFileToken)
	if len(rows) != 1 || rows[0].File == nil {
		t.Fatalf("file rows for the shared attachment: %+v, want one", rows)
	}
	if got := rows[0].File.Availability; got != "missing" {
		t.Errorf("availability %q, want missing: nothing is retained and the copy is not readable", got)
	}
	h := newTeamHandler(dataDir, fixedTeamClock(), nil)
	rec := doTeam(h, http.MethodGet, peopleTestURL(t, dataDir, sharedAttachmentPath()), "")
	if rec.Code == http.StatusOK {
		t.Errorf("download without retained bytes: status 200, want the route to refuse")
	}
}

// TestFindCorpusWorkCopyKeepsPeopleRecordsReadable: the corpus work copy must let
// the team reader open the People identity. The reader refuses any symlink on the
// copy's path, so a linked team-copies tree loses the copy instance that Find rows
// carry (the corpus-v3 shape).
func TestFindCorpusWorkCopyKeepsPeopleRecordsReadable(t *testing.T) {
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small-people"])
	want, err := team.ReadPeopleCopyInstance(filepath.Join(root, "data"), sharedPeopleCopy)
	if err != nil || want == "" {
		t.Fatalf("source instance: %q, %v", want, err)
	}
	work := findCorpusWorkCopy(t, root)
	got, err := team.ReadPeopleCopyInstance(filepath.Join(work, "data"), sharedPeopleCopy)
	if err != nil || got != want {
		t.Errorf("work copy instance %q, %v; want %q", got, err, want)
	}
}
