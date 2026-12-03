package findindex

import (
	"testing"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/team"
)

// peopleGen is a generation over the People fixture and a room: the shared chat
// of peopleSetup, plus a room whose only comment is "lantern-44 arrived".
func peopleGen(t *testing.T) (*Generation, Input, team.CopyID) {
	t.Helper()
	dir, in, _ := peopleSetup(t)
	room := team.CopyID{Server: pServer, Owner: pServer, Chat: pRoom, Generation: pRoomGen}
	lantern := pRec(1, "c/0000000000000001", pChen, `{"v":1,"t":"comment","text":"lantern-44 arrived","anchor":0}`)
	if err := team.AppendCopy(dir, room, team.CommentsLog, []team.MirrorRecord{lantern}); err != nil {
		t.Fatal(err)
	}
	in.PeopleDir = dir
	in.People = append(in.People, PeopleSource{ID: room, Title: "lantern room", Created: "2026-11-14T09:00:00Z", Access: "write", Readable: true})
	in.Subs = append(in.Subs, pSub(pServer, pRoom, pRoomGen, "write"))
	m := NewMaintainer()
	if _, err := m.Sweep(in, Sweep{}); err != nil {
		t.Fatal(err)
	}
	return m.Current(), in, room
}

// rowTexts is the visible text of each row of a browse answer.
func rowTexts(rows []Row) map[string]Row {
	out := map[string]Row{}
	for _, r := range rows {
		key := r.Excerpt.Before + r.Excerpt.Match + r.Excerpt.After
		if key == "" {
			key = "id:" + r.ID // a row with no visible text is still a row
		}
		out[key] = r
	}
	return out
}

var browse = Options{Limit: 50, Before: 200, After: 200}

func TestPeopleKeyListsHumanMessagesOnly(t *testing.T) {
	g, _, _ := peopleGen(t)
	got := rowTexts(mustSearch(t, g, findquery.Query{People: "people"}, browse).Rows)
	for _, want := range []string{"quarry-23 merged", "birch-9 alarm", "lantern-44 arrived", "poller timeout"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("people: rows = %v, want %q", keysOf(got), want)
		}
	}
	for _, not := range []string{"cedar-41 retry", "forwarded-58 note", "poller timeout 2"} {
		if _, ok := got[not]; ok {
			t.Fatalf("people: rows include %q, which is not human-written", not)
		}
	}
}

func TestGroupKeyListsGroupMessagesOnly(t *testing.T) {
	g, _, _ := peopleGen(t)
	got := keysOf(rowTexts(mustSearch(t, g, findquery.Query{People: "group"}, browse).Rows))
	if len(got) != 1 || got[0] != "lantern-44 arrived" {
		t.Fatalf("group: rows = %v, want only the group's comment", got)
	}
}

func TestKindCommentListsOnlyComments(t *testing.T) {
	g, _, _ := peopleGen(t)
	got := keysOf(rowTexts(mustSearch(t, g, findquery.Query{Kinds: []findquery.Kind{findquery.KindComment}}, browse).Rows))
	if len(got) != 3 {
		t.Fatalf("kind:comment rows = %v, want the three comments", got)
	}
}

func TestPeopleRowsCarryAuthorProvenanceAndScope(t *testing.T) {
	g, _, _ := peopleGen(t)
	kinds := findquery.Query{Kinds: []findquery.Kind{findquery.KindMessage, findquery.KindComment}}
	got := rowTexts(mustSearch(t, g, kinds, browse).Rows)
	if r := got["quarry-23 merged"]; r.Author != pAda || r.People != "shared" || r.Provenance != "" {
		t.Fatalf("Ada's comment row = %+v, want her author id, the shared scope and no provenance", r)
	}
	if r := got["cedar-41 retry"]; r.Provenance != "agent" || r.Agent != "claude" || r.People != "shared" {
		t.Fatalf("agent row = %+v, want provenance agent, agent claude, shared scope", r)
	}
	if r := got["forwarded-58 note"]; r.Provenance != "forwarded" {
		t.Fatalf("forwarded row = %+v, want provenance forwarded", r)
	}
	if r := got["lantern-44 arrived"]; r.People != "group" {
		t.Fatalf("group row = %+v, want the group scope", r)
	}
}

func TestInTheRoomTitleScopesToTheRoom(t *testing.T) {
	g, _, _ := peopleGen(t)
	q := findquery.Query{Scope: findquery.Scope{Kind: findquery.ScopeTitle, Title: "lantern room"}}
	got := keysOf(rowTexts(mustSearch(t, g, q, browse).Rows))
	if len(got) == 0 {
		t.Fatal("in:\"lantern room\" found nothing")
	}
	for _, text := range got {
		if text != "lantern-44 arrived" && text != "lantern room" {
			t.Fatalf("in:\"lantern room\" rows = %v, want only the room's rows", got)
		}
	}
}

func TestAPeopleOriginIsThisChat(t *testing.T) {
	g, _, _ := peopleGen(t)
	shared := team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen}
	opt := browse
	opt.HasOrigin, opt.Origin = true, peopleRef(shared)
	res := mustSearch(t, g, findquery.Query{Terms: "quarry"}, opt)
	if len(res.Sections) == 0 || res.Sections[0].Name != SectionThisChat {
		t.Fatalf("sections = %+v, want this_chat first for a People origin", res.Sections)
	}
	if rows := res.Sections[0].Rows; len(rows) != 1 || rows[0].Author != pAda {
		t.Fatalf("This chat rows = %+v, want Ada's quarry comment", rows)
	}
}

// keysOf is the sorted-free key list of a map of rows.
func keysOf(m map[string]Row) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
