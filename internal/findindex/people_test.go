package findindex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// Synthetic People fixtures: seats Ada, Ben and Chen by fixed fill patterns,
// a shared chat, an owned share and a room, all written through the production
// copy writer.
var (
	pAda     = strings.Repeat("a", 32)
	pBen     = strings.Repeat("b", 32)
	pChen    = strings.Repeat("c", 32)
	pServer  = strings.Repeat("1", 32)
	pOwner   = strings.Repeat("2", 32)
	pSharer  = strings.Repeat("3", 32)
	pChat    = strings.Repeat("4", 16)
	pRoom    = strings.Repeat("8", 16) // a group: not general (0…0) and not direct (d…)
	pGen     = strings.Repeat("6", 16)
	pRoomGen = strings.Repeat("7", 16)
)

// pRec is one copy record with a valid key, author and protocol time.
func pRec(seq uint64, key, author, body string) team.MirrorRecord {
	return team.MirrorRecord{Seq: seq, Key: key, Author: author, At: fmt.Sprintf("2026-11-14T09:%02d:00.000Z", seq), Body: json.RawMessage(body)}
}

func pSub(owner, chat, gen, access string) team.Subscription {
	return team.Subscription{Server: pServer, Owner: owner, Chat: chat, Generation: gen, ServerName: "Lab One", OwnerName: "Ada", Title: "poller timeout", Access: access, State: "active"}
}

// peopleSetup writes a shared chat (sharer's transcript plus three comments,
// one edited) and returns its data directory and the input that projects it.
func peopleSetup(t *testing.T) (string, Input, team.CopyID) {
	t.Helper()
	dir := t.TempDir()
	id := team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen}
	mirror := []team.MirrorRecord{
		pRec(1, "start", pSharer, `{"v":1,"t":"start","scope":"from_now","time":"2026-11-14T09:00:00Z"}`),
		pRec(2, "m/2", pSharer, `{"v":1,"t":"user","time":"2026-11-14T09:02:00Z","text":"poller timeout"}`),
		pRec(3, "m/3", pSharer, `{"v":1,"t":"assistant","time":"2026-11-14T09:03:00Z","text":"cedar-41 retry","agent":"claude"}`),
		pRec(4, "m/4", pSharer, `{"v":1,"t":"user","time":"2026-11-14T09:04:00Z","text":"forwarded-58 note","prov":true}`),
		pRec(5, "source", pSharer, `{"v":1,"t":"source","time":"2026-11-14T09:05:00Z","reason":"reset"}`),
	}
	if err := team.AppendCopy(dir, id, team.MirrorLog, mirror); err != nil {
		t.Fatal(err)
	}
	comments := []team.MirrorRecord{
		pRec(1, "c/0000000000000001", pAda, `{"v":1,"t":"comment","text":"quarry-17 ready","anchor":0}`),
		pRec(2, "c/0000000000000002", pBen, `{"v":1,"t":"comment","text":"birch-9 alarm","anchor":0}`),
		pRec(3, "r/0000000000000003", pChen, `{"v":1,"t":"reaction","target":1,"emoji":"👍","active":true}`),
		pRec(4, "c/0000000000000004", pChen, `{"v":1,"t":"comment","text":"","anchor":0}`),
		pRec(5, "e/0000000000000005", pAda, `{"v":1,"t":"edit","target":1,"text":"quarry-23 merged"}`),
	}
	if err := team.AppendCopy(dir, id, team.CommentsLog, comments); err != nil {
		t.Fatal(err)
	}
	in := Input{
		People:    []PeopleSource{{ID: id, Title: "poller timeout", Created: "2026-11-14T09:00:00Z"}},
		PeopleDir: dir,
		Subs:      []team.Subscription{pSub(pSharer, pChat, pGen, "write")},
	}
	return dir, in, id
}

// peopleRows are the People message and comment rows (not their chat titles).
func peopleRows(items []Item) []Item {
	var out []Item
	for _, it := range items {
		if it.People != "" && it.Kind != KindChat {
			out = append(out, it)
		}
	}
	return out
}

func peopleOf(items []Item, kind Kind) []Item {
	var out []Item
	for _, it := range items {
		if it.Kind == kind && it.People != "" {
			out = append(out, it)
		}
	}
	return out
}

func TestPeopleCommentsAreHumanRowsWithCurrentTextAndAuthorIDs(t *testing.T) {
	_, in, _ := peopleSetup(t)
	items := mustProject(t, in)
	comments := peopleOf(items, KindComment)
	if len(comments) != 2 {
		t.Fatalf("comment rows = %d, want 2 (the reaction and the blank comment are not rows)", len(comments))
	}
	byAuthor := map[string]Item{}
	for _, c := range comments {
		byAuthor[c.Author] = c
	}
	ada, ok := byAuthor[pAda]
	if !ok || ada.Body != "quarry-23 merged" {
		t.Fatalf("Ada's row = %+v, want the current text after her edit", ada)
	}
	if ada.Address.Log != "comments" || ada.Address.Seq != 1 || ada.Provenance != "" || ada.People != "shared" {
		t.Fatalf("Ada's row address/provenance/scope = %+v", ada)
	}
	if ben, ok := byAuthor[pBen]; !ok || ben.Body != "birch-9 alarm" || ben.Address.Seq != 2 {
		t.Fatalf("Ben's row = %+v", ben)
	}
	for _, it := range items {
		if strings.Contains(it.Body, "quarry-17") {
			t.Fatalf("the replaced text survives in item %q: %+v", it.ID, it)
		}
	}
}

func TestPeopleMirrorTurnsKeepTheirProvenance(t *testing.T) {
	_, in, _ := peopleSetup(t)
	items := mustProject(t, in)
	msgs := peopleOf(items, KindMessage)
	if len(msgs) != 3 {
		t.Fatalf("mirror rows = %d, want 3 (start and source are structure)", len(msgs))
	}
	want := map[string]struct{ role, prov, agent string }{
		"poller timeout":    {role: "user"},
		"cedar-41 retry":    {role: "assistant", prov: "agent", agent: "claude"},
		"forwarded-58 note": {role: "user", prov: "forwarded"},
	}
	for _, m := range msgs {
		w, ok := want[m.Body]
		if !ok {
			t.Fatalf("unexpected mirror row %+v", m)
		}
		if m.Role != w.role || m.Provenance != w.prov || m.Agent != w.agent || m.Address.Log != "mirror" || m.People != "shared" {
			t.Fatalf("row %q = role %q prov %q agent %q log %q scope %q, want %+v", m.Body, m.Role, m.Provenance, m.Agent, m.Address.Log, m.People, w)
		}
		if m.Provenance == "" && m.Role == "assistant" {
			t.Fatal("agent output is labelled as a person")
		}
	}
}

func TestPeopleChatItemCarriesTheSharedTitle(t *testing.T) {
	_, in, _ := peopleSetup(t)
	var chats []Item
	for _, it := range mustProject(t, in) {
		if it.Kind == KindChat && it.People != "" {
			chats = append(chats, it)
		}
	}
	if len(chats) != 1 || chats[0].Title != "poller timeout" || chats[0].People != "shared" {
		t.Fatalf("People chat items = %+v, want one shared chat titled poller timeout", chats)
	}
}

func TestPeopleOwnShareIndexesCommentsOnly(t *testing.T) {
	_, in, _ := peopleSetup(t)
	in.People[0].Access = "owner"
	in.Subs = []team.Subscription{pSub(pSharer, pChat, pGen, "owner")}
	items := mustProject(t, in)
	if n := len(peopleOf(items, KindMessage)); n != 0 {
		t.Fatalf("an owned share indexed %d mirror rows; its transcript is already searchable through its log", n)
	}
	if n := len(peopleOf(items, KindComment)); n != 2 {
		t.Fatalf("an owned share's comment rows = %d, want 2", n)
	}
}

func TestPeopleRoomsAreCopiesOwnedByTheirServer(t *testing.T) {
	dir := t.TempDir()
	id := team.CopyID{Server: pServer, Owner: pServer, Chat: pRoom, Generation: pRoomGen}
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{
		pRec(1, "c/0000000000000001", pBen, `{"v":1,"t":"comment","text":"room-only birch-3","anchor":0}`),
	}); err != nil {
		t.Fatal(err)
	}
	in := Input{
		People:    []PeopleSource{{ID: id, Title: "seminar", Created: "2026-11-14T09:00:00Z"}},
		PeopleDir: dir,
		Subs:      []team.Subscription{pSub(pServer, pRoom, pRoomGen, "write")},
	}
	items := mustProject(t, in)
	rooms := peopleOf(items, KindComment)
	if len(rooms) != 1 || rooms[0].People != "group" || rooms[0].Body != "room-only birch-3" {
		t.Fatalf("room rows = %+v, want one room row", rooms)
	}
	for _, it := range items {
		if it.Kind == KindChat && it.People != "" && (it.Title != "seminar" || it.People != "group") {
			t.Fatalf("room chat item = %+v", it)
		}
	}
}

func TestPeopleProjectionNeverWritesACopy(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	before := readFiles(t, filepath.Join(dir, team.CopiesDir))
	mustProject(t, in)
	if after := readFiles(t, filepath.Join(dir, team.CopiesDir)); !equalFiles(before, after) {
		t.Fatal("the projection changed a copy file (Find is read-only)")
	}
}

// The independent oracle: the expected searchable text and provenance of every
// record, written down from the fixture itself, never through the team reader.
func TestPeopleProjectionMatchesAnIndependentOracle(t *testing.T) {
	_, in, _ := peopleSetup(t)
	want := map[string]string{
		"poller timeout":    "user",
		"cedar-41 retry":    "assistant",
		"forwarded-58 note": "forwarded",
		"quarry-23 merged":  "comment",
		"birch-9 alarm":     "comment",
	}
	got := map[string]string{}
	for _, it := range peopleRows(mustProject(t, in)) {
		switch {
		case it.Kind == KindComment:
			got[it.Body] = "comment"
		case it.Provenance == "forwarded":
			got[it.Body] = "forwarded"
		case it.Provenance == "agent":
			got[it.Body] = "assistant"
		default:
			got[it.Body] = it.Role
		}
	}
	if !equalStringMaps(got, want) {
		t.Fatalf("items %v, oracle %v", got, want)
	}
}

// A copy that is not listed, or belongs to a superseded generation, is never read.
func TestPeopleUnlistedAndSupersededCopiesAreSkipped(t *testing.T) {
	_, in, _ := peopleSetup(t)
	in.Subs = nil
	if n := len(peopleOf(mustProject(t, in), KindComment)); n != 0 {
		t.Fatalf("an unlisted copy produced %d comment rows", n)
	}
	in.Subs = []team.Subscription{pSub(pSharer, pChat, strings.Repeat("9", 16), "write")}
	if n := len(peopleOf(mustProject(t, in), KindMessage)); n != 0 {
		t.Fatalf("a superseded copy produced %d mirror rows", n)
	}
}

func readFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		out[path] = raw
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equalFiles(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !bytes.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// G13c S8: group is the scope of groups only. A server's general channel and its
// direct chats are server-owned copies too, but they are shared, not groups.
func TestPeopleGeneralAndDirectChatsAreNotGroups(t *testing.T) {
	dir := t.TempDir()
	general, direct := strings.Repeat("0", 16), "d"+strings.Repeat("2", 15)
	in := Input{PeopleDir: dir}
	for i, chat := range []string{general, direct} {
		id := team.CopyID{Server: pServer, Owner: pServer, Chat: chat, Generation: pRoomGen}
		text := []string{"generalword", "directword"}[i]
		if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{
			pRec(1, "c/0000000000000001", pBen, `{"v":1,"t":"comment","text":"server-wide `+text+` note","anchor":0}`),
		}); err != nil {
			t.Fatal(err)
		}
		in.People = append(in.People, PeopleSource{ID: id, Title: []string{"general", "direct"}[i], Created: "2026-11-14T09:00:00Z"})
		in.Subs = append(in.Subs, pSub(pServer, chat, pRoomGen, "write"))
	}
	items := mustProject(t, in)
	comments := peopleOf(items, KindComment)
	if len(comments) != 2 {
		t.Fatalf("comment rows = %d, want one per chat", len(comments))
	}
	for _, it := range comments {
		if it.People != "shared" {
			t.Fatalf("general or direct comment scope = %q, want shared", it.People)
		}
	}
	for _, it := range items {
		if it.Kind == KindChat && it.People != "shared" {
			t.Fatalf("general or direct chat scope = %q, want shared", it.People)
		}
	}
}
