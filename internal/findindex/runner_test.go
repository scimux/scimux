package findindex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// rnT0 is the schedule's clock origin. Every pass time is an offset from it.
var rnT0 = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

// rnLab is a data directory with two live chats (one of them idle), notes and
// ui.json, and a runner whose catalogue the test edits the way the app's node
// list changes.
type rnLab struct {
	t     *testing.T
	dir   string
	notes string
	ui    string
	live  []ChatSource
	r     *Runner
}

const (
	rnLivePath = "sessions/poller-timeout.jsonl"
	rnIdlePath = "sessions/idle-chat.jsonl"
)

func newRnLab(t *testing.T) *rnLab {
	t.Helper()
	dir := t.TempDir()
	lab := &rnLab{t: t, dir: dir, notes: filepath.Join(dir, "notes"), ui: filepath.Join(dir, "ui.json")}
	live := filepath.Join(dir, rnLivePath)
	idle := filepath.Join(dir, rnIdlePath)
	rnWriteChat(t, live, "poller-timeout", uidA, "Ada: retry round 001")
	rnWriteChat(t, idle, "idle-chat", uidB, "Ben: quiet dock")
	lab.live = []ChatSource{
		{Path: live, Node: "poller-timeout", Title: "poller timeout", Created: at0},
		{Path: idle, Node: "idle-chat", Title: "idle chat", Created: at0},
	}
	lab.r = NewRunner(Sources{
		Notes:  notestore.New(lab.notes),
		UI:     lab.ui,
		ReadUI: func() []Bookmark { return rnReadUI(t, lab.ui) },
		Live:   func() []ChatSource { return lab.live },
	})
	return lab
}

// livePath and idlePath are the two logs of the lab.
func (lab *rnLab) livePath() string { return lab.live[0].Path }
func (lab *rnLab) idlePath() string { return lab.live[1].Path }

// rnWriteChat writes a chat log: its header, a seam and one user turn per text.
func rnWriteChat(t *testing.T, path, node, uid string, texts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	evs := []sessionlog.Event{metaEv(node, uid), seamEv()}
	for i, tx := range texts {
		evs = append(evs, turnEv("user", minuteAt(i+1), tx))
	}
	appendLog(t, path, evs...)
}

// rnReadUI reads the bookmarks of a ui.json, or none when the file is absent.
func rnReadUI(t *testing.T, path string) []Bookmark {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Bookmarks []Bookmark `json:"bookmarks"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Bookmarks
}

// rnWriteUI writes ui.json with the given bookmarks.
func rnWriteUI(t *testing.T, path string, bms ...Bookmark) {
	t.Helper()
	b, err := json.Marshal(struct {
		Bookmarks []Bookmark `json:"bookmarks"`
	}{bms})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// rnRewriteSameSize replaces old by new in the file, which keeps its length,
// and restores the file's modification time when keepMtime is set.
func rnRewriteSameSize(t *testing.T, path, old, new string, keepMtime bool) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(old)) || len(old) != len(new) {
		t.Fatalf("fixture %s does not hold %q at the same length as %q", path, old, new)
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(b, []byte(old), []byte(new)), fi.Mode()); err != nil {
		t.Fatal(err)
	}
	if keepMtime {
		if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
}

// rnTick runs the pass due at now and fails the test on an error.
func rnTick(t *testing.T, r *Runner, now time.Time) Report {
	t.Helper()
	rep, err := r.Tick(now)
	if err != nil {
		t.Fatalf("tick at %s: %v (report %+v)", now.Sub(rnT0), err, rep)
	}
	return rep
}

// rnRows is every row the runner answers for the plain term.
func rnRows(t *testing.T, r *Runner, terms string) []Row {
	t.Helper()
	return pageAll(t, func(o Options) (Result, error) {
		return r.Search(context.Background(), findquery.Query{Terms: terms}, o)
	}, Options{Limit: MaxLimit})
}

// rnHas reports whether the runner answers the term with any row.
func rnHas(t *testing.T, r *Runner, terms string) bool {
	t.Helper()
	return len(rnRows(t, r, terms)) > 0
}

// rnRequireChecked fails unless the pass examined exactly the given logs.
func rnRequireChecked(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if strings.Join(g, "\n") != strings.Join(w, "\n") {
		t.Fatalf("%s: examined %q, want %q", label, got, want)
	}
}

// rnTree is every entry under root with its mode, size, time and content
// digest, so a byte-identical tree compares equal.
func rnTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		sum := ""
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h := sha256.Sum256(b)
			sum = hex.EncodeToString(h[:])
		}
		out[rel] = strings.Join([]string{fi.Mode().String(), strconv.FormatInt(fi.Size(), 10),
			strconv.FormatInt(fi.ModTime().UnixNano(), 10), sum}, " ")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRunnerIndexesInTheBackgroundAndReportsIndexingUntilItPublishes(t *testing.T) {
	lab := newRnLab(t)
	if got := lab.r.Status(); got != StatusIndexing {
		t.Fatalf("before the first pass: status %q, want %q", got, StatusIndexing)
	}
	rnTick(t, lab.r, rnT0)
	if got := lab.r.Status(); got != StatusOK {
		t.Fatalf("after the first pass: status %q, want %q", got, StatusOK)
	}
	if !rnHas(t, lab.r, "retry") {
		t.Fatal("the first pass did not index the live chat")
	}
}

func TestRunnerRecentlyChangedLogIsExaminedOnEveryTick(t *testing.T) {
	lab := newRnLab(t)
	arch := lab.idlePath()
	rnTick(t, lab.r, rnT0)
	appendLog(t, arch, turnEv("user", minuteAt(9), "Ben: fresh lantern"))
	rnRequireChecked(t, "0.5 s after the append", rnTick(t, lab.r, rnT0.Add(500*time.Millisecond)).Checked, lab.livePath(), arch)
	if !rnHas(t, lab.r, "lantern") {
		t.Fatal("an append to a recently changed idle log is not findable one tick later")
	}
	// Ten seconds have not passed since the last examination; the log is recent.
	rnRequireChecked(t, "1 s", rnTick(t, lab.r, rnT0.Add(time.Second)).Checked, lab.livePath(), arch)
	rnRequireChecked(t, "1.5 s", rnTick(t, lab.r, rnT0.Add(1500*time.Millisecond)).Checked, lab.livePath(), arch)
}

func TestRunnerBurstOfAppendsIsOneGenerationPerTick(t *testing.T) {
	lab := newRnLab(t)
	before := rnTick(t, lab.r, rnT0)
	for i := 0; i < 20; i++ {
		appendLog(t, lab.livePath(), turnEv("user", minuteAt(10+i), "Ada: burst token"))
	}
	after := rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !after.Published || after.Gen != before.Gen+1 {
		t.Fatalf("burst: published %v gen %d, want one new generation after %d", after.Published, after.Gen, before.Gen)
	}
	if got := len(rnRows(t, lab.r, "burst")); got != 20 {
		t.Fatalf("burst: %d rows, want 20", got)
	}
	idle := rnTick(t, lab.r, rnT0.Add(2*TickEvery))
	if idle.Published {
		t.Fatalf("an idle tick published generation %d", idle.Gen)
	}
}

func TestRunnerAppendIsFoundOnTheNextTick(t *testing.T) {
	lab := newRnLab(t)
	rnTick(t, lab.r, rnT0)
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "Ada: harbor cue"))
	if rnHas(t, lab.r, "harbor") {
		t.Fatal("the append is visible before any pass")
	}
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !rnHas(t, lab.r, "harbor") {
		t.Fatal("the append is not findable after one tick")
	}
}

func TestRunnerVerificationCatchesASameSizeRewriteOnlyAtItsFiveMinutePass(t *testing.T) {
	lab := newRnLab(t)
	rnTick(t, lab.r, rnT0)
	rnRewriteSameSize(t, lab.livePath(), "Ada", "Eve", false)
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if rnHas(t, lab.r, "eve") {
		t.Fatal("a same-size rewrite was read before the verification pass")
	}
	rnTick(t, lab.r, rnT0.Add(5*time.Minute-TickEvery))
	if rnHas(t, lab.r, "eve") {
		t.Fatal("a same-size rewrite was read before the five-minute mark")
	}
	rnTick(t, lab.r, rnT0.Add(5*time.Minute))
	if !rnHas(t, lab.r, "eve") || rnHas(t, lab.r, "ada") {
		t.Fatal("the five-minute verification did not re-read the rewritten log")
	}
}

func TestRunnerVerificationReadsNotesThroughTheirStatGate(t *testing.T) {
	lab := newRnLab(t)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "harbor light"}}})
	rnTick(t, lab.r, rnT0)
	note := filepath.Join(lab.notes, noteA, "note.json")
	rnRewriteSameSize(t, note, "harbor", "marbor", true)
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if rnHas(t, lab.r, "marbor") {
		t.Fatal("a note with the same size and time was read before verification")
	}
	rnTick(t, lab.r, rnT0.Add(5*time.Minute))
	if !rnHas(t, lab.r, "marbor") {
		t.Fatal("verification did not re-read the note")
	}
}

func TestRunnerNoteAndBookmarkChangesAreFoundOnTheNextTick(t *testing.T) {
	lab := newRnLab(t)
	rnTick(t, lab.r, rnT0)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "mooring lines"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "lantern cue", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !rnHas(t, lab.r, "mooring") {
		t.Fatal("a new note is not findable after one tick")
	}
	if !rnHas(t, lab.r, "lantern") {
		t.Fatal("a new bookmark is not findable after one tick")
	}
}

func TestRunnerTopUpFindsTheOriginsNewTurnNoteAndBookmarkWithoutATick(t *testing.T) {
	lab := newRnLab(t)
	other := filepath.Join(lab.dir, "sessions", "other-chat.jsonl")
	rnWriteChat(t, other, "other-chat", uidB+"b", "Chen: retry elsewhere")
	lab.live = append(lab.live, ChatSource{Path: other, Node: "other-chat", Title: "other chat", Created: at0})
	rnTick(t, lab.r, rnT0)

	at := rnT0.Add(100 * time.Millisecond)
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "Ada: origin turn"))
	appendLog(t, other, turnEv("user", minuteAt(9), "Chen: other turn"))
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "quay notes"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "pier bookmark", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})

	rep := rnTopUp(t, lab.r, at, lab.livePath())
	rnRequireChecked(t, "top-up", rep.Checked, lab.livePath())
	for _, want := range []string{"origin", "quay", "pier"} {
		if !rnHas(t, lab.r, want) {
			t.Fatalf("top-up: %q is not findable before any tick", want)
		}
	}
	if rnHas(t, lab.r, "other turn") {
		t.Fatal("top-up examined a log that is not the origin")
	}
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !rnHas(t, lab.r, "other turn") {
		t.Fatal("the tick after the top-up did not index the other chat")
	}
}

func TestRunnerTopUpBeyondItsBoundLeavesTheRestToTheTick(t *testing.T) {
	lab := newRnLab(t)
	rnTick(t, lab.r, rnT0)
	big := strings.Repeat("x", TopUpBytes+64<<10) + " bulkmarker"
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), big))
	rep := rnTopUp(t, lab.r, rnT0.Add(100*time.Millisecond), lab.livePath())
	if len(rep.Deferred) != 1 || rep.Deferred[0] != lab.livePath() {
		t.Fatalf("top-up deferred %q, want the origin", rep.Deferred)
	}
	res, err := lab.r.Search(context.Background(), findquery.Query{Terms: "bulkmarker"}, Options{Limit: MaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	if res.Partial || len(rnRows(t, lab.r, "bulkmarker")) != 0 {
		t.Fatalf("a deferred top-up is visible or partial: %+v", res)
	}
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !rnHas(t, lab.r, "bulkmarker") {
		t.Fatal("the tick did not read the deferred bytes")
	}
}

func TestRunnerDeletedSourcesLeaveMemoryAtTheNextPass(t *testing.T) {
	lab := newRnLab(t)
	stowaway := filepath.Join(lab.dir, "sessions", "stowaway.jsonl")
	rnWriteChat(t, stowaway, "stowaway", uidA+"s", "Ada: stowaway crate")
	lab.live = append(lab.live, ChatSource{Path: stowaway, Node: "stowaway", Title: "stowaway", Created: at0})
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteB, Title: "Retired", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s-b1", Title: "Old", Body: "retired crate"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "sunken anchor", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	rnTick(t, lab.r, rnT0)
	for _, want := range []string{"stowaway", "retired", "anchor"} {
		if !rnHas(t, lab.r, want) {
			t.Fatalf("setup: %q is not indexed", want)
		}
	}

	lab.live = lab.live[:len(lab.live)-1]
	if err := os.Remove(stowaway); err != nil {
		t.Fatal(err)
	}
	if err := notestore.New(lab.notes).Delete(noteB); err != nil {
		t.Fatal(err)
	}
	rnWriteUI(t, lab.ui)
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	for _, gone := range []string{"stowaway", "retired", "anchor"} {
		if rnHas(t, lab.r, gone) {
			t.Fatalf("%q survives its removal", gone)
		}
	}
}

func TestRunnerNewRenamedChatsAreFoundOnTheSameTick(t *testing.T) {
	lab := newRnLab(t)
	rnTick(t, lab.r, rnT0)
	fresh := filepath.Join(lab.dir, "sessions", "chat-new.jsonl")
	rnWriteChat(t, fresh, "chat-new", uidA+"n", "Chen: newchat token")
	lab.live = append(lab.live, ChatSource{Path: fresh, Node: "chat-new", Title: "new chat", Created: at0})
	lab.live[0].Title = "harbor review"
	rnTick(t, lab.r, rnT0.Add(TickEvery))
	if !rnHas(t, lab.r, "newchat") {
		t.Fatal("a new chat is not findable on the next tick")
	}
	if !rnHas(t, lab.r, "harbor review") {
		t.Fatal("a renamed chat is not findable by its new title on the next tick")
	}
}

func TestRunnerStartRunsOneTickerAndStopsIt(t *testing.T) {
	lab := newRnLab(t)
	ticks := make(chan time.Time)
	lab.r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	again := lab.r.Start(context.Background())
	if n := ActiveTickers(); n != 1 {
		t.Fatalf("two Starts run %d tickers, want one", n)
	}
	if !lab.r.Running() {
		t.Fatal("a started runner reports itself stopped")
	}
	rnFeed(t, ticks, rnT0.Add(TickEvery))
	stop()
	again()
	stop()
	if n := ActiveTickers(); n != 0 {
		t.Fatalf("after Stop: %d tickers, want none", n)
	}
	if lab.r.Running() {
		t.Fatal("a stopped runner reports itself running")
	}
	if got := lab.r.Status(); got != StatusOK {
		t.Fatalf("the first pass and the tick did not run: status %q", got)
	}
}

func TestRunnerStartReturnsBeforeTheFirstPassRuns(t *testing.T) {
	entered := make(chan struct{}, 1)
	gate := make(chan struct{})
	ticks := make(chan time.Time)
	lab := newRnLab(t)
	lab.r.src.Live = func() []ChatSource {
		entered <- struct{}{}
		<-gate
		return nil
	}
	lab.r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first pass never started in the background")
	}
	close(gate)
	stop()
}

func TestRunnerLeavesTheDataDirectoryByteIdentical(t *testing.T) {
	lab := newRnLab(t)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "mooring lines"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "lantern cue", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	before := rnTree(t, lab.dir)

	ticks := make(chan time.Time)
	lab.r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	for _, d := range []time.Duration{TickEvery, time.Second, 5 * time.Minute} {
		rnFeed(t, ticks, rnT0.Add(d))
	}
	rnTopUp(t, lab.r, rnT0.Add(5*time.Minute), lab.livePath())
	if !rnHas(t, lab.r, "mooring") {
		t.Fatal("the scratch index does not answer")
	}
	stop()
	if after := rnTree(t, lab.dir); !equalTrees(before, after) {
		t.Fatalf("the data directory changed:\nbefore %v\nafter  %v", before, after)
	}
}

func equalTrees(a, b map[string]string) bool {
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

// rnFeed delivers one scheduled tick to a started runner, failing the test
// instead of waiting forever when no schedule receives it.
func rnFeed(t *testing.T, ticks chan<- time.Time, at time.Time) {
	t.Helper()
	select {
	case ticks <- at:
	case <-time.After(10 * time.Second):
		t.Fatalf("the tick at %s was not received by the schedule", at.Sub(rnT0))
	}
}

// rnTopUp runs the query-time top-up at now and fails the test on an error.
func rnTopUp(t *testing.T, r *Runner, now time.Time, origin string) Report {
	t.Helper()
	rep, err := r.TopUp(now, origin)
	if err != nil {
		t.Fatalf("top-up at %s: %v", now.Sub(rnT0), err)
	}
	return rep
}

func TestRunnerWithoutItsOptionalSourcesIndexesItsLogs(t *testing.T) {
	lab := newRnLab(t)
	r := NewRunner(Sources{Live: func() []ChatSource { return lab.live }})
	rnTick(t, r, rnT0)
	if got := r.Status(); got != StatusOK {
		t.Fatalf("status %q, want %q", got, StatusOK)
	}
	if !rnHas(t, r, "retry") {
		t.Fatal("a runner without notes, bookmarks or an archive does not index its live log")
	}
	rnTopUp(t, r, rnT0.Add(time.Second), lab.livePath())
	empty := NewRunner(Sources{})
	rnTick(t, empty, rnT0)
	if got := empty.Status(); got != StatusOK {
		t.Fatalf("a runner with no sources: status %q, want %q", got, StatusOK)
	}
}

func TestRunnerStartUsesARealTickerAndStops(t *testing.T) {
	lab := newRnLab(t)
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	if !lab.r.Running() || ActiveTickers() != 1 {
		t.Fatal("a started runner with the real ticker is not running")
	}
	stop()
	if lab.r.Running() || ActiveTickers() != 0 {
		t.Fatal("a stopped runner with the real ticker is still running")
	}
}

// due decides which logs a pass examines. A log that is not a live chat's, did not
// change within RecentFor, and was examined less than IdleEvery ago is not due; it
// becomes due once it has been idle for IdleEvery (plan D2 schedule, branch pin).
func TestDueSkipsAnExaminedLogThatIsNotLiveRecentOrIdle(t *testing.T) {
	r := NewRunner(Sources{})
	const path = "/data/sessions/archive-like.jsonl"
	r.seen[path] = rnT0
	chats := []ChatSource{{Path: path}}
	if got := r.due(rnT0.Add(time.Second), chats, map[string]bool{}, false); got[path] {
		t.Fatal("an examined, non-live, quiet log is due a second after its examination")
	}
	if got := r.due(rnT0.Add(IdleEvery), chats, map[string]bool{}, false); !got[path] {
		t.Fatal("the same log is due once it has been idle for IdleEvery")
	}
}
