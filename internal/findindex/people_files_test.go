package findindex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// pFileDigest is a synthetic SHA-256 (64 hex) of the attached plot's bytes.
const pFileDigest = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

// pAdmit stands in for the app's attachment manifest check: a comment whose
// body carries a manifest yields its content text and one file; any other
// comment is not admitted.
func pAdmit(rec team.MirrorRecord) (PeopleComment, bool) {
	var body struct {
		Content *string `json:"content_text"`
	}
	if json.Unmarshal(rec.Body, &body) != nil || body.Content == nil || !strings.Contains(string(rec.Body), `"people_attachments"`) {
		return PeopleComment{}, false
	}
	file := PeopleFile{ID: "9999999999999999", SHA256: pFileDigest, Size: 12, Name: "plot.png", MIME: "image/png"}
	return PeopleComment{Text: *body.Content, Files: []PeopleFile{file}}, true
}

// pFileItems projects one shared chat with one comment that carries a file.
// The comment's wire text ends in the attachment notice, as the wire has it.
func pFileItems(t *testing.T, readable bool, admit func(team.MirrorRecord) (PeopleComment, bool)) []Item {
	t.Helper()
	dir := t.TempDir()
	id := team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen}
	body := `{"v":1,"t":"comment","text":"quarry-31 plot\n[Attachments unavailable in this version of scimux.]","anchor":0,` +
		`"content_text":"quarry-31 plot","people_attachments_version":1,"people_attachments":` +
		`[{"id":"9999999999999999","sha256":"` + pFileDigest + `","size":12,"name":"plot.png","mime":"image/png"}]}`
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{pRec(1, "c/0000000000000001", pAda, body)}); err != nil {
		t.Fatal(err)
	}
	in := Input{
		People:      []PeopleSource{{ID: id, Title: "poller timeout", Created: "2026-11-14T09:00:00Z", Access: "write", Readable: readable}},
		PeopleDir:   dir,
		Subs:        []team.Subscription{pSub(pSharer, pChat, pGen, "write")},
		PeopleFiles: admit,
	}
	return mustProject(t, in)
}

func TestPeopleCommentFilesAreFileRowsAndTheCommentShowsItsContentText(t *testing.T) {
	items := pFileItems(t, true, pAdmit)
	comments := peopleOf(items, KindComment)
	if len(comments) != 1 || comments[0].Body != "quarry-31 plot" {
		t.Fatalf("comment rows = %+v, want one row with its content text, not the attachment notice", comments)
	}
	files := peopleOf(items, KindFile)
	if len(files) != 1 {
		t.Fatalf("file rows = %d, want 1", len(files))
	}
	f := files[0]
	if f.Title != "plot.png" || f.File == nil || f.File.AssetID != "9999999999999999" || f.File.Version != pFileDigest || f.File.Availability != AvailPresent {
		t.Fatalf("file row = %+v (file %+v), want name, asset id, digest and present", f, f.File)
	}
	if f.Address != (Address{Log: "comments", Seq: 1}) || f.Owner == nil || *f.Owner != f.Address {
		t.Fatalf("file row address %+v owner %+v, want its comment's address", f.Address, f.Owner)
	}
	if f.Context != "quarry-31 plot" || f.Chat != comments[0].Chat || f.People != "shared" {
		t.Fatalf("file row context/chat/scope = %q %+v %q", f.Context, f.Chat, f.People)
	}
}

func TestPeopleFileRowsAreMissingWhenTheSeatCannotReadTheCopy(t *testing.T) {
	files := peopleOf(pFileItems(t, false, pAdmit), KindFile)
	if len(files) != 1 || files[0].File == nil || files[0].File.Availability != AvailMissing {
		t.Fatalf("file rows = %+v, want one row marked missing", files)
	}
}

func TestPeopleCommentsWithoutAnAdmittedManifestHaveNoFileRows(t *testing.T) {
	refuse := func(team.MirrorRecord) (PeopleComment, bool) { return PeopleComment{}, false }
	items := pFileItems(t, true, refuse)
	if files := peopleOf(items, KindFile); len(files) != 0 {
		t.Fatalf("file rows for an unadmitted manifest = %+v", files)
	}
	comments := peopleOf(items, KindComment)
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "Attachments unavailable") {
		t.Fatalf("unadmitted comment = %+v, want its wire text kept", comments)
	}
}
