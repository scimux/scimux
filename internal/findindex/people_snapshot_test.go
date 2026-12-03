package findindex

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/team"
)

// peopleRunner is a runner whose People copies are the fixture's input, read at
// each pass, so a test can change the input between passes.
func peopleRunner(dir string, in *Input) *Runner {
	return NewRunner(Sources{DataDir: dir,
		People:      func() []PeopleSource { return in.People },
		Subs:        func() []team.Subscription { return in.Subs },
		PeopleFiles: in.PeopleFiles,
	})
}

// pTick runs one pass at a fixed instant.
func pTick(t *testing.T, r *Runner, at time.Time) {
	t.Helper()
	if _, err := r.Tick(at); err != nil {
		t.Fatal(err)
	}
}

// peopleItemsOf is the People items a runner serves, sorted by ID.
func peopleItemsOf(r *Runner) []Item {
	var out []Item
	for _, st := range r.m.peopleSt {
		out = append(out, st.set.items...)
	}
	return sortedItems(out)
}

func sortedItems(items []Item) []Item {
	out := append([]Item(nil), items...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

var pSnapAt = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

func TestPeopleCopiesRestartFromTheSnapshotAsAScratchBuildWould(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	if !strings.Contains(snapText(t, dir), "birch-9 alarm") {
		t.Fatal("the People text is not in the snapshot")
	}
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	want := sortedItems(peopleRows(mustProject(t, in)))
	if len(want) == 0 {
		t.Fatal("the fixture has no People rows")
	}
	if got := sortedItems(peopleRows(peopleItemsOf(again))); !reflect.DeepEqual(got, want) {
		t.Fatalf("restarted People rows = %+v\nwant %+v", got, want)
	}
}

func TestPeopleSnapshotOfACopyChangedUnderneathIsRebuiltNotServed(t *testing.T) {
	dir, in, id := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	path, err := team.CopyLogFile(dir, id, team.CommentsLog)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(raw, []byte("birch-9 alarm"), []byte("birch-8 alarm"), 1)
	if len(edited) != len(raw) || bytes.Equal(edited, raw) {
		t.Fatal("the fixture edit must keep the size and change the bytes")
	}
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(again))), "|")
	if !strings.Contains(body, "birch-8 alarm") || strings.Contains(body, "birch-9 alarm") {
		t.Fatalf("restarted rows = %q, want the copy as it is now (birch-8) and never the stale snapshot text", body)
	}
}

func TestPeopleEditsAfterARestartAreJudgedByTheRestoredTargets(t *testing.T) {
	dir, in, id := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	relay := pRec(6, "e/0000000000000006", pBen, `{"v":1,"t":"edit","target":2,"text":"birch-9 relayed"}`)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{relay}); err != nil {
		t.Fatal(err)
	}
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(again))), "|")
	if !strings.Contains(body, "birch-9 relayed") || strings.Contains(body, "birch-9 alarm") {
		t.Fatalf("rows after a restart and an edit = %q, want the edited text only", body)
	}
}

func TestPeopleSnapshotOfAnOlderSchemaIsIgnoredAndTheCopiesAreRead(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(map[string]any{"format": snapFormat, "schema": 2, "logs": []any{}}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(dir, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	want := sortedItems(peopleRows(mustProject(t, in)))
	if got := sortedItems(peopleRows(peopleItemsOf(r))); len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("rows under an older snapshot = %d, want the %d rows of a scratch build", len(got), len(want))
	}
}

// bodiesOf is the body text of each item, in order.
func bodiesOf(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Body)
	}
	return out
}

// resumedFixture runs one pass over the fixture and returns the live state of its
// shared copy, with the input it came from.
func resumedFixture(t *testing.T) (dir string, in Input, id team.CopyID, st *peopleState) {
	t.Helper()
	dir, in, id = peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	if len(r.m.peopleSt) != 1 {
		t.Fatalf("People states = %d, want 1", len(r.m.peopleSt))
	}
	return dir, in, id, r.m.peopleSt[0]
}

func TestAResumedCopyStartsWhereItsSnapshotStopped(t *testing.T) {
	dir, in, _, st := resumedFixture(t)
	d := st.snap()
	resumed, err := resumePeople(dir, in.Subs, in.People[0], d)
	if err != nil {
		t.Fatalf("resumePeople() error %v", err)
	}
	if off, last := resumed.comments.Position(); off != d.Comments.Offset || last != d.Comments.Last {
		t.Fatalf("resumed comments at (%d, %d), want the stored (%d, %d)", off, last, d.Comments.Offset, d.Comments.Last)
	}
	if !reflect.DeepEqual(resumed.set.items, st.set.items) {
		t.Fatalf("resumed items differ from the live ones")
	}
}

func TestAResumedCopyWhoseFileChangedIsRefused(t *testing.T) {
	dir, in, id, st := resumedFixture(t)
	d := st.snap()
	path, err := team.CopyLogFile(dir, id, team.CommentsLog)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resumePeople(dir, in.Subs, in.People[0], d); err != errStale {
		t.Fatalf("resumePeople() after a truncation = %v, want errStale", err)
	}
}

func TestAnOwnShareRestoresItsCommentsOnly(t *testing.T) {
	dir, in, _, st := resumedFixture(t)
	own := in.People[0]
	own.Access = "owner"
	d := st.snap()
	if _, err := resumePeople(dir, in.Subs, own, d); err == nil {
		t.Fatal("an own share restored with a mirror position")
	}
	d.Mirror = nil
	if _, err := resumePeople(dir, in.Subs, own, d); err != nil {
		t.Fatalf("an own share without a mirror position = %v, want it resumed", err)
	}
}

// snapHolds reports whether the snapshot file holds text (decompressed).
func snapHolds(t *testing.T, dir, text string) bool {
	t.Helper()
	return strings.Contains(snapText(t, dir), text)
}

func TestRemovedSubscriptionPurgesItsTextFromMemoryAndDiskInOnePass(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	if !snapHolds(t, dir, "birch-9 alarm") {
		t.Fatal("the People text is not on disk before the removal")
	}
	in.People, in.Subs = nil, nil
	pTick(t, r, pSnapAt.Add(time.Second))
	if snapHolds(t, dir, "birch-9 alarm") || snapHolds(t, dir, "quarry") {
		t.Fatal("the removed copy's text is still on disk after its removal pass")
	}
	if len(r.m.peopleSt) != 0 {
		t.Fatalf("the removed copy is still in memory: %d states", len(r.m.peopleSt))
	}
}

func TestACopyDroppedWhileNoIndexRanIsPurgedAtStart(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	in.People, in.Subs = nil, nil
	pTick(t, peopleRunner(dir, &in), pSnapAt.Add(time.Second))
	if snapHolds(t, dir, "birch-9 alarm") {
		t.Fatal("a copy dropped while no index ran is still on disk after the first pass")
	}
}

func TestAnEndedShareKeepsItsTextInTheSnapshot(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	in.Subs[0].State = "ended"
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	if !snapHolds(t, dir, "birch-9 alarm") {
		t.Fatal("an ended share's text left the snapshot; it is retained until the share is removed")
	}
}

func TestAnEditLeavesItsOldTextFromTheSnapshotAtTheNextFlush(t *testing.T) {
	dir, in, id := peopleSetup(t)
	r := peopleRunner(dir, &in)
	pTick(t, r, pSnapAt)
	relay := pRec(6, "e/0000000000000006", pBen, `{"v":1,"t":"edit","target":2,"text":"birch-9 relayed"}`)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{relay}); err != nil {
		t.Fatal(err)
	}
	pTick(t, r, pSnapAt.Add(FlushEvery+time.Second))
	if snapHolds(t, dir, "birch-9 alarm") || !snapHolds(t, dir, "birch-9 relayed") {
		t.Fatal("the edited comment's old text is still in the snapshot after the flush")
	}
}

// A copy longer than its fingerprint window keeps a same-size change in its
// middle unseen by a restart: the stored text is served, as the snapshot says.
// That is the known limit of head and tail fingerprints (copies are append-only
// by invariant, DECISIONS G4b1-5). The test proves the restart resumed the copy
// instead of reading it again.
func TestARestartServesTheSnapshotWhenTheCopyHoldsItsFingerprints(t *testing.T) {
	dir, in, id := peopleSetup(t)
	// The note sits between two padded stretches, each longer than a window, so it
	// lies in neither the head nor the tail fingerprint.
	var long []team.MirrorRecord
	for seq := uint64(6); seq < 40; seq++ {
		text := `{"v":1,"t":"comment","text":"` + strings.Repeat("padding ", 40) + `","anchor":0}`
		if seq == 21 {
			text = `{"v":1,"t":"comment","text":"middle birch-9 note","anchor":0}`
		}
		long = append(long, pRec(seq, fmt.Sprintf("c/%016d", seq), pChen, text))
	}
	if err := team.AppendCopy(dir, id, team.CommentsLog, long); err != nil {
		t.Fatal(err)
	}
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	path, err := team.CopyLogFile(dir, id, team.CommentsLog)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(raw)) <= 2*fpWindow {
		t.Fatalf("the copy is %d bytes; it must exceed both fingerprint windows", len(raw))
	}
	middle := bytes.Replace(raw, []byte("middle birch-9 note"), []byte("middle birch-8 note"), 1)
	if err := os.WriteFile(path, middle, 0o600); err != nil {
		t.Fatal(err)
	}
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(again))), "|")
	if !strings.Contains(body, "middle birch-9 note") {
		t.Fatalf("restart rows do not hold the snapshot's text: a restart re-read the whole copy")
	}
}

// A restarted copy whose facts changed (here its title) is read again from its
// start: the answer names the new title, never the snapshot's.
func TestARestartedCopyWhoseFactsChangedIsReadAgain(t *testing.T) {
	dir, in, _ := peopleSetup(t)
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	in.People[0].Title = "poller timeout, renamed"
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	if len(again.m.peopleSt) != 1 || again.m.peopleSt[0].src.Title != "poller timeout, renamed" {
		t.Fatalf("restarted copy title = %+v, want the renamed title", again.m.peopleSt)
	}
	if got := sortedItems(peopleRows(peopleItemsOf(again))); !reflect.DeepEqual(got, sortedItems(peopleRows(mustProject(t, in)))) {
		t.Fatal("restarted rows differ from a scratch build of the renamed copy")
	}
}

// A restarted copy whose readability changed has its file rows recomputed: the
// availability the snapshot stored was the old seat's.
func TestARestartedCopyWhoseReadabilityChangedRecomputesItsFiles(t *testing.T) {
	dir, in, id := peopleSetup(t)
	body := `{"v":1,"t":"comment","text":"quarry-31 plot\n[Attachments unavailable in this version of scimux.]","anchor":0,` +
		`"content_text":"quarry-31 plot","people_attachments_version":1,"people_attachments":` +
		`[{"id":"9999999999999999","sha256":"` + pFileDigest + `","size":12,"name":"plot.png","mime":"image/png"}]}`
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{pRec(6, "c/0000000000000006", pBen, body)}); err != nil {
		t.Fatal(err)
	}
	in.PeopleFiles, in.People[0].Readable = pAdmit, true
	pTick(t, peopleRunner(dir, &in), pSnapAt)
	in.People[0].Readable = false
	again := peopleRunner(dir, &in)
	pTick(t, again, pSnapAt.Add(time.Second))
	files := peopleOf(peopleItemsOf(again), KindFile)
	if len(files) != 1 || files[0].File == nil || files[0].File.Availability != AvailMissing {
		t.Fatalf("file rows after the seat lost read access = %+v, want one missing", files)
	}
}
