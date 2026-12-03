package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/team"
)

// findPeopleJSON is the People part of a find row: the copy the row belongs to,
// its scope, the author (the writer's id and, resolved at answer time, the name)
// and the message's provenance.
type findPeopleJSON struct {
	Scope      string `json:"scope"`
	Server     string `json:"server"`
	Owner      string `json:"owner"`
	Chat       string `json:"chat"`
	Generation string `json:"generation"`
	Author     string `json:"author,omitempty"`
	AuthorName string `json:"author_name,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Agent      string `json:"agent,omitempty"`
	// CopyInstance is the copy identity the attachment routes require (G13c S6).
	CopyInstance string `json:"copy_instance,omitempty"`
}

// fileSig is a file's size and modification time: the cheap test of a change.
type fileSig struct{ size, mtime int64 }

// subsReader returns the subscription list of dataDir. The file is read again
// only when its size or modification time changed, since a find pass asks every
// tick. A missing file is no subscriptions; a file that cannot be read keeps the
// last good list, so a damaged file never purges the copies.
func subsReader(dataDir string) func() []team.Subscription {
	var mu sync.Mutex
	var cached []team.Subscription
	var sig fileSig
	known := false
	return func() []team.Subscription {
		mu.Lock()
		defer mu.Unlock()
		fi, err := os.Stat(filepath.Join(dataDir, team.SubsFile))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return cached
		}
		now := fileSig{fi.Size(), fi.ModTime().UnixNano()}
		if !known || now != sig {
			subs, err := team.LoadSubs(dataDir)
			if err != nil {
				return cached
			}
			cached, sig, known = subs, now, true
		}
		return cached
	}
}

// peopleSources names the People copies a subscription list holds. A copy is
// readable while its subscription is live and grants read, write or owner access;
// an ended share keeps its text but is not readable.
func peopleSources(subs []team.Subscription) []findindex.PeopleSource {
	out := make([]findindex.PeopleSource, 0, len(subs))
	for _, s := range subs {
		readable := s.State == "live" && (s.Access == "read" || s.Access == "write" || s.Access == "owner")
		out = append(out, findindex.PeopleSource{ID: team.CopyID{Server: s.Server, Owner: s.Owner, Chat: s.Chat, Generation: s.Generation},
			Title: s.Title, Created: s.FirstSeen, Access: s.Access, Readable: readable})
	}
	return out
}

// peopleFilesOf admits a comment's attachment manifest with the same check the
// comment's own view uses (projectPeopleAttachments): a manifest that does not
// pass yields no files, and the comment keeps its wire text.
func peopleFilesOf(rec team.MirrorRecord) (findindex.PeopleComment, bool) {
	var body struct {
		Text *string `json:"text"`
	}
	if json.Unmarshal(rec.Body, &body) != nil || body.Text == nil {
		return findindex.PeopleComment{}, false
	}
	entry := map[string]any{}
	projectPeopleAttachments(rec.Body, *body.Text, entry)
	files, ok := entry["attachments"].([]map[string]any)
	if !ok {
		return findindex.PeopleComment{}, false
	}
	text, _ := entry["text"].(string)
	out := findindex.PeopleComment{Text: text, Files: make([]findindex.PeopleFile, 0, len(files))}
	for _, f := range files {
		out.Files = append(out.Files, findindex.PeopleFile{ID: f["id"].(string), SHA256: f["sha256"].(string),
			Size: f["size"].(int64), Name: f["name"].(string), MIME: f["mime"].(string)})
	}
	return out, true
}

// peopleJSONOf is the People part of a row. The copy identity comes from the
// row's chat; the author's name is filled in at answer time (applyPeopleFields).
func peopleJSONOf(r findindex.Row) *findPeopleJSON {
	id, _ := r.Chat.PeopleCopy()
	return &findPeopleJSON{Scope: r.People, Server: id.Server, Owner: id.Owner, Chat: id.Chat,
		Generation: id.Generation, Author: r.Author, Provenance: r.Provenance, Agent: r.Agent}
}

// addPeopleHeads adds each People copy's chat to the chat heads, so its rows name
// the copy's title.
func addPeopleHeads(heads map[string]searchSource, dataDir string) {
	subs, err := team.LoadSubs(dataDir)
	if err != nil {
		return
	}
	for _, s := range subs {
		heads[findindex.PeopleChatRef(team.CopyID{Server: s.Server, Owner: s.Owner, Chat: s.Chat, Generation: s.Generation}).UID] = searchSource{title: s.Title}
	}
}

// readCopyInstance reads a People copy's persisted identity. Find is a read path,
// so it never establishes one (the listing does, U-9); "" when none is stored.
var readCopyInstance = team.ReadPeopleCopyInstance

// applyPeopleFields fills in each People row's copy instance, read once per copy
// per answer, and its author's name, read once per answer. Neither is stored in
// the index.
func applyPeopleFields(ans *findAnswerJSON, dataDir string) {
	if ans == nil {
		return
	}
	var rows []*findRowJSON
	collect := func(rs []findRowJSON) {
		for i := range rs {
			if rs[i].People != nil {
				rows = append(rows, &rs[i])
			}
		}
	}
	collect(ans.Rows)
	for i := range ans.Sections {
		collect(ans.Sections[i].Rows)
	}
	if len(rows) == 0 {
		return
	}
	instances := map[team.CopyID]string{}
	var names map[[2]string]string
	for _, r := range rows {
		id := team.CopyID{Server: r.People.Server, Owner: r.People.Owner, Chat: r.People.Chat, Generation: r.People.Generation}
		inst, ok := instances[id]
		if !ok {
			inst, _ = readCopyInstance(dataDir, id)
			instances[id] = inst
		}
		r.People.CopyInstance = inst
		if r.People.Author != "" {
			if names == nil {
				names = peopleNames(dataDir)
			}
			r.People.AuthorName = names[[2]string{r.People.Server, r.People.Author}]
		}
		if r.File != nil && r.File.Availability == findindex.AvailMissing && peopleBytesRetained(dataDir, id, r.Address.Seq, r.File.AssetID) {
			// A copy this seat cannot read still serves its retained bytes (the
			// attachment route reads them first). The index's own value is not touched.
			f := *r.File
			f.Availability = findindex.AvailPresent
			r.File = &f
		}
	}
}

// peopleBytesRetained says whether an attachment's bytes are retained in the copy
// under the comment's sequence and verify. The attachment route serves them
// without asking the server, so they are present whether or not the copy is readable.
func peopleBytesRetained(dataDir string, id team.CopyID, seq uint64, asset string) bool {
	_, err := team.ReadPeoplePublished(dataDir, id, seq, asset)
	return err == nil
}

// peopleNames maps each seat of the People roster to its name.
func peopleNames(dataDir string) map[[2]string]string {
	people, _ := team.LoadPeople(dataDir)
	names := make(map[[2]string]string, len(people))
	for _, p := range people {
		names[[2]string{p.Server, p.Seat}] = p.Name
	}
	return names
}
