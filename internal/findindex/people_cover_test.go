package findindex

import (
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/team"
)

// pFailOpen and pFailStat make the copy-log I/O of the fingerprint fail, and
// restore it when the test ends.
func pFailOpen(t *testing.T) {
	t.Helper()
	saved := copyOpen
	copyOpen = func(string) (*os.File, error) { return nil, errors.New("synthetic open failure") }
	t.Cleanup(func() { copyOpen = saved })
}

func pFailStat(t *testing.T) {
	t.Helper()
	saved := copyStat
	copyStat = func(*os.File) (fs.FileInfo, error) { return nil, errors.New("synthetic stat failure") }
	t.Cleanup(func() { copyStat = saved })
}

func TestPeopleChatRefRoundTripsItsCopyIdentity(t *testing.T) {
	id := team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen}
	got, ok := PeopleChatRef(id).PeopleCopy()
	if !ok || got != id {
		t.Fatalf("PeopleCopy() of the People ref = %+v, %v; want %+v", got, ok, id)
	}
	for _, uid := range []string{"node:poller", "team:only/three/parts", "uid-without-prefix"} {
		if _, ok := (ChatRef{UID: uid}).PeopleCopy(); ok {
			t.Fatalf("PeopleCopy() of %q was accepted", uid)
		}
	}
}

func TestAFingerprintThatCannotOpenOrStatIsAnError(t *testing.T) {
	dir, _, id := peopleSetup(t)
	if _, _, _, err := fingerprintAt(dir, team.CopyID{}, team.CommentsLog, 0); err == nil {
		t.Fatal("a fingerprint of an empty identity was taken")
	}
	pFailOpen(t)
	if _, _, _, err := fingerprintAt(dir, id, team.CommentsLog, 0); err == nil {
		t.Fatal("a fingerprint of an unopenable log was taken")
	}
	copyOpen = os.Open
	pFailStat(t)
	if _, _, _, err := fingerprintAt(dir, id, team.CommentsLog, 0); err == nil {
		t.Fatal("a fingerprint of an unstattable log was taken")
	}
}

func TestAFileThatCannotBeFingerprintedFailsTheCopy(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	pFailOpen(t)
	r := peopleRunner(dir, &in)
	rep, err := r.Tick(pSnapAt.Add(VerifyEvery))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Skipped) != 1 {
		t.Fatalf("Skipped = %v, want the copy reported as unreadable", rep.Skipped)
	}
}

func TestAResumedCopyWithAStalePositionIsRefused(t *testing.T) {
	dir, in, _, st := resumedFixture(t)
	d := st.snap()
	if d.Mirror == nil {
		t.Fatal("the shared copy has no mirror position")
	}
	stale := *d.Mirror
	stale.Head++
	d.Mirror = &stale
	if _, err := resumePeople(dir, in.Subs, in.People[0], d); err != errStale {
		t.Fatalf("resumePeople() with a stale mirror position = %v, want errStale", err)
	}
	if _, err := resumeCursor(dir, in.Subs, team.CopyID{}, team.CommentsLog, cursorMark{}); err == nil {
		t.Fatal("resumeCursor() of an empty identity was accepted")
	}
}

func TestACopyStampOfAnEmptyIdentityIsZero(t *testing.T) {
	if got := copyStampOf(t.TempDir(), team.CopyID{}); got != (copyStamp{}) {
		t.Fatalf("copyStampOf(empty identity) = %+v, want zero", got)
	}
}

// A copy whose facts change while the runner is up is read again at once, even
// when the schedule would not read it: its chat title and its files depend on
// those facts.
func TestAChangedCopyIsReadAgainWithinTheSameRun(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	in.People[0].Title = "poller timeout, renamed"
	rep, err := r.Tick(pSnapAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.PeopleExamined) != 1 || r.m.peopleSt[0].src.Title != "poller timeout, renamed" {
		t.Fatalf("examined %v, title %q; want the renamed copy read again", rep.PeopleExamined, r.m.peopleSt[0].src.Title)
	}
}

// An own share has no mirror, so its snapshot records no mirror position.
func TestAnOwnShareSnapshotHasNoMirrorPosition(t *testing.T) {
	dir, in, id := peopleSetup(t)
	in.People[0].Access = "owner"
	in.Subs = []team.Subscription{pSub(id.Owner, id.Chat, id.Generation, "owner")}
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	if len(r.m.peopleSt) != 1 {
		t.Fatalf("People states = %d, want the own share", len(r.m.peopleSt))
	}
	if d := r.m.peopleSt[0].snap(); d.Mirror != nil {
		t.Fatalf("an own share's snapshot holds a mirror position: %+v", d.Mirror)
	}
}

// A valid identity whose logs do not exist yet has the zero stamp.
func TestACopyWithNoLogsYetHasTheZeroStamp(t *testing.T) {
	id := team.CopyID{Server: pServer, Owner: pSharer, Chat: pChat, Generation: pGen}
	if got := copyStampOf(t.TempDir(), id); got != (copyStamp{}) {
		t.Fatalf("copyStampOf(no logs) = %+v, want zero", got)
	}
}
