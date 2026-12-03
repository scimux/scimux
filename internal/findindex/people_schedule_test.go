package findindex

import (
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/team"
)

// hasKey reports whether keys names key.
func hasKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

func TestAnIdleCopyIsNotReadOnEveryTick(t *testing.T) {
	dir, in, id := peopleSetup(t)
	r := peopleRunner(dir, &in)
	key := peopleRef(id).Key()
	for _, step := range []struct {
		at   time.Duration
		read bool
	}{{0, true}, {500 * time.Millisecond, false}, {5 * time.Second, false}, {IdleEvery, true}} {
		rep, err := r.Tick(pSnapAt.Add(step.at))
		if err != nil {
			t.Fatal(err)
		}
		if got := hasKey(rep.PeopleExamined, key); got != step.read {
			t.Fatalf("tick at +%v read the idle copy = %v, want %v (examined %v)", step.at, got, step.read, rep.PeopleExamined)
		}
	}
}

func TestAnAppendedCommentIsFoundWithinOneLiveTick(t *testing.T) {
	dir, in, id := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	lantern := pRec(6, "c/0000000000000006", pChen, `{"v":1,"t":"comment","text":"lantern-44 arrived","anchor":0}`)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{lantern}); err != nil {
		t.Fatal(err)
	}
	rep, err := r.Tick(pSnapAt.Add(600 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if !hasKey(rep.PeopleExamined, peopleRef(id).Key()) {
		t.Fatalf("the copy that grew was not read within one live tick (examined %v)", rep.PeopleExamined)
	}
	if body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(r))), "|"); !strings.Contains(body, "lantern-44") {
		t.Fatalf("rows after the tick = %q, want the appended comment", body)
	}
}

func TestATopUpReadsOnlyItsPeopleOrigin(t *testing.T) {
	dir, in, id := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	lantern := pRec(6, "c/0000000000000006", pChen, `{"v":1,"t":"comment","text":"lantern-45 arrived","anchor":0}`)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{lantern}); err != nil {
		t.Fatal(err)
	}
	rep, err := r.TopUp(pSnapAt.Add(time.Second), peopleRef(id).Key())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.PeopleExamined) != 1 || rep.PeopleExamined[0] != peopleRef(id).Key() {
		t.Fatalf("the top-up of a People origin read %v, want only that copy", rep.PeopleExamined)
	}
	if body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(r))), "|"); !strings.Contains(body, "lantern-45") {
		t.Fatalf("rows after the top-up = %q, want the origin's appended comment without a tick", body)
	}
}

func TestAVerificationPassReadsEveryCopy(t *testing.T) {
	dir, in, id := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	rep, err := r.Tick(pSnapAt.Add(VerifyEvery))
	if err != nil {
		t.Fatal(err)
	}
	if !hasKey(rep.PeopleExamined, peopleRef(id).Key()) {
		t.Fatalf("the five-minute verification did not read the copy (examined %v)", rep.PeopleExamined)
	}
}
