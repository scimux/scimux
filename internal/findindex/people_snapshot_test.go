package findindex

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/team"
)

// peopleRunner is a runner whose People copies are the fixture's input.
func peopleRunner(dir string, in Input) *Runner {
	return NewRunner(Sources{DataDir: dir,
		People: func() []PeopleSource { return in.People },
		Subs:   func() []team.Subscription { return in.Subs },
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
	pTick(t, peopleRunner(dir, in), pSnapAt)
	if !strings.Contains(snapText(t, dir), "birch-9 alarm") {
		t.Fatal("the People text is not in the snapshot")
	}
	again := peopleRunner(dir, in)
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
	pTick(t, peopleRunner(dir, in), pSnapAt)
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
	again := peopleRunner(dir, in)
	pTick(t, again, pSnapAt.Add(time.Second))
	body := strings.Join(bodiesOf(peopleRows(peopleItemsOf(again))), "|")
	if !strings.Contains(body, "birch-8 alarm") || strings.Contains(body, "birch-9 alarm") {
		t.Fatalf("restarted rows = %q, want the copy as it is now (birch-8) and never the stale snapshot text", body)
	}
}

func TestPeopleEditsAfterARestartAreJudgedByTheRestoredTargets(t *testing.T) {
	dir, in, id := peopleSetup(t)
	pTick(t, peopleRunner(dir, in), pSnapAt)
	relay := pRec(6, "e/0000000000000006", pBen, `{"v":1,"t":"edit","target":2,"text":"birch-9 relayed"}`)
	if err := team.AppendCopy(dir, id, team.CommentsLog, []team.MirrorRecord{relay}); err != nil {
		t.Fatal(err)
	}
	again := peopleRunner(dir, in)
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
	r := peopleRunner(dir, in)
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
