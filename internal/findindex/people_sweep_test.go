package findindex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// Sweep-level People behaviour: a later pass reads only what was appended, a
// damaged copy keeps the last good projection, and a copy that leaves the
// listing drops out. Coverage fill for the pass paths (ledger: people.go).
func TestPeopleSweepsReadAppendsAndKeepTheLastGoodStateOnDamage(t *testing.T) {
	dir, in, id := peopleSetup(t)
	m := NewMaintainer()
	mustUpdate(t, m, in)
	if n := len(peopleOf(m.items(), KindComment)); n != 2 {
		t.Fatalf("first pass comment rows = %d, want 2", n)
	}

	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{
		pRec(6, "c/0000000000000006", pBen, `{"v":1,"t":"comment","text":"birch-31 later","anchor":0}`),
	}); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if n := len(peopleOf(m.items(), KindComment)); n != 3 {
		t.Fatalf("after an append the comment rows = %d, want 3", n)
	}

	// A repeated sequence number is damage: the copy is skipped and its last good state stays.
	path := filepath.Join(dir, team.CopiesDir, id.Server, id.Owner, id.Chat, id.Generation, "comments.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := append(raw, []byte(`{"seq":2,"key":"c/0000000000000002","author":"`+pBen+`","at":"2026-11-14T09:02:00.000Z","body":{"v":1,"t":"comment","text":"dup","anchor":0}}`+"\n")...)
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	rep := mustUpdate(t, m, in)
	if len(rep.Skipped) != 1 {
		t.Fatalf("damaged copy: Skipped = %v, want one copy", rep.Skipped)
	}
	if n := len(peopleOf(m.items(), KindComment)); n != 3 {
		t.Fatalf("a damaged copy changed the answer: %d comment rows, want the last good 3", n)
	}
	for _, it := range m.items() {
		if strings.Contains(it.Body, "dup") {
			t.Fatalf("a repeated-sequence line reached the answer: %+v", it)
		}
	}
}

func TestPeopleRoomThatLeavesTheListingDropsOut(t *testing.T) {
	_, in, _ := peopleSetup(t)
	m := NewMaintainer()
	mustUpdate(t, m, in)
	in.People = nil
	mustUpdate(t, m, in)
	if n := len(peopleRows(m.items())); n != 0 {
		t.Fatalf("a copy that left the listing still answers with %d rows", n)
	}
}

func TestPeopleOwnShareWithoutAListingIsSkippedQuietly(t *testing.T) {
	_, in, _ := peopleSetup(t)
	in.People[0].Access = "owner"
	in.Subs = nil
	items, err := Project(in)
	if err != nil {
		t.Fatalf("an unlisted own share is not an error: %v", err)
	}
	if n := len(peopleRows(items)); n != 0 {
		t.Fatalf("an unlisted own share answered %d rows", n)
	}
}

func TestPeopleDamagedFromTheStartIsAnUnreadableSource(t *testing.T) {
	dir, in, id := peopleSetup(t)
	path := filepath.Join(dir, team.CopiesDir, id.Server, id.Owner, id.Chat, id.Generation, "mirror.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte("not a record\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Project(in); err == nil {
		t.Fatal("a damaged People copy with no earlier state must be reported, not answered")
	}
}

// An edit whose comment has no item in the projection changes nothing (ledger: people.go apply).
func TestPeopleEditOfAnUnknownCommentChangesNothing(t *testing.T) {
	st := &peopleState{fold: team.NewCopyFold(), set: newItemSet(), scope: "shared", ref: peopleRef(team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen})}
	st.apply(team.CommentsLog, team.CopyEntry{Kind: team.CopyEdit, Seq: 9, Author: pAda, Target: 4, Text: "ghost-1"})
	if len(st.set.items) != 0 {
		t.Fatalf("an edit of a comment with no row created %d rows", len(st.set.items))
	}
}

// An own share has no mirror cursor; a second pass clones it without one (ledger: people.go clone).
func TestPeopleOwnShareSecondPassKeepsItsComments(t *testing.T) {
	dir, in, id := peopleSetup(t)
	in.People[0].Access = "owner"
	in.Subs = []team.Subscription{pSub(pSharer, pChat, pGen, "owner")}
	m := NewMaintainer()
	mustUpdate(t, m, in)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{
		pRec(6, "c/0000000000000006", pBen, `{"v":1,"t":"comment","text":"birch-44 owned","anchor":0}`),
	}); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, m, in)
	if n := len(peopleOf(m.items(), KindComment)); n != 3 {
		t.Fatalf("own share second pass comment rows = %d, want 3", n)
	}
}
