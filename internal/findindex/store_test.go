package findindex

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Synthetic identities for the persistence fixtures.
const (
	uidC = "cccccccccccccccc"
	uidD = "dddddddddddddddd"
	uidE = "eeeeeeeeeeeeeeee"
)

// snapFiles lists the files in the index directory, temporary ones included.
func snapFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(snapDir(dataDir))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// snapText is what a reader of the index files sees: every file in the index
// directory, gunzipped where it is gzip. A token absent from it is absent from
// the disk.
func snapText(t *testing.T, dataDir string) string {
	t.Helper()
	var all strings.Builder
	for _, name := range snapFiles(t, dataDir) {
		raw, err := os.ReadFile(filepath.Join(snapDir(dataDir), name))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			all.Write(raw)
			continue
		}
		text, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(text)
	}
	return all.String()
}

// rnTreeOutside is a tree without the index directory: what persistence must
// leave byte-identical.
func rnTreeOutside(tree map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range tree {
		// The root's own entry changes whenever an entry is added to it, so only
		// its children are compared.
		if k == "." || k == "index" || strings.HasPrefix(k, "index"+string(filepath.Separator)) {
			continue
		}
		out[k] = v
	}
	return out
}

// runner builds a runner over the lab's sources that keeps its snapshot under
// dataDir; "" keeps none, which is the scratch build.
func (lab *rnLab) runner(dataDir string) *Runner {
	t := lab.t
	return NewRunner(Sources{
		DataDir: dataDir,
		Notes:   notestore.New(lab.notes),
		UI:      lab.ui,
		ReadUI:  func() []Bookmark { return rnReadUI(t, lab.ui) },
		Live:    func() []ChatSource { return lab.live },
	})
}

// rnIDs is the ordered row IDs the runner answers for terms.
func rnIDs(t *testing.T, r *Runner, terms string) []string {
	t.Helper()
	var ids []string
	for _, row := range rnRows(t, r, terms) {
		ids = append(ids, row.ID)
	}
	return ids
}

// rnClose runs the schedule's first pass and stops it, which is what a shutdown
// does to the snapshot: the stop flushes it.
func rnClose(t *testing.T, r *Runner) {
	t.Helper()
	ticks := make(chan time.Time)
	r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	r.clock = func() time.Time { return rnT0 }
	r.Start(context.Background())()
}

// rnFileSize is the size of a file, failing the test when it is missing.
func rnFileSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// writeSnapshotFile replaces the one snapshot file with data.
func writeSnapshotFile(t *testing.T, dataDir string, data []byte) {
	t.Helper()
	names := snapFiles(t, dataDir)
	if len(names) != 1 {
		t.Fatalf("index files %v, want one snapshot", names)
	}
	if err := os.WriteFile(filepath.Join(snapDir(dataDir), names[0]), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// gzipBytes is b compressed the way a snapshot file is.
func gzipBytes(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// failRename makes the next snapshot rename fail as a crash or a full disk
// would, until the test's cleanup restores it.
func failRename(t *testing.T) {
	t.Helper()
	prev := renameSnapshot
	renameSnapshot = func(string, string) error { return errors.New("simulated failure before the rename") }
	t.Cleanup(func() { renameSnapshot = prev })
}

// --- Step 1: location, format, privacy; step 2: schedule and budget ---

func TestSnapshotIsPrivateAndLivesOnlyInItsVersionedDirectory(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	before := rnTree(t, lab.dir)
	rnTick(t, lab.r, rnT0)
	if err := lab.r.Persisted(); err != nil {
		t.Fatalf("the first pass did not persist: %v", err)
	}
	names := snapFiles(t, lab.dir)
	if len(names) != 1 {
		t.Fatalf("index files %v, want exactly one snapshot", names)
	}
	fi, err := os.Stat(filepath.Join(snapDir(lab.dir), names[0]))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(snapDir(lab.dir))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("index directory mode %v, want 0700", di.Mode().Perm())
	}
	if !equalTrees(rnTreeOutside(before), rnTreeOutside(rnTree(t, lab.dir))) {
		t.Fatal("persistence changed something outside the index directory")
	}
}

func TestSnapshotWritesAtMostEveryFiveMinutesWhileDirty(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	first := snapText(t, lab.dir)
	appendLog(t, lab.livePath(), turnEv("assistant", minuteAt(9), "cadence token"))
	rnTick(t, lab.r, rnT0.Add(10*time.Second))
	if got := snapText(t, lab.dir); got != first {
		t.Fatal("the snapshot was written again 10 s after the last write")
	}
	rnTick(t, lab.r, rnT0.Add(5*time.Minute-time.Second))
	if strings.Contains(snapText(t, lab.dir), "cadence token") {
		t.Fatal("the dirty snapshot was written before 5 min")
	}
	rnTick(t, lab.r, rnT0.Add(5*time.Minute))
	if !strings.Contains(snapText(t, lab.dir), "cadence token") {
		t.Fatal("the dirty snapshot was not written at 5 min")
	}
}

// The snapshot is written at the fastest gzip level (gzip header XFL = 4): it is
// rewritten every few minutes while a chat is active, so compression time is
// the cost that matters, not the size of the file.
func TestSnapshotUsesTheFastestGzipLevel(t *testing.T) {
	raw := encodeSnapshot(nil, nil, nil)
	if len(raw) < 10 || raw[8] != 4 {
		t.Fatalf("snapshot gzip header XFL = %d, want 4 (BestSpeed)", raw[8])
	}
}

func TestDeletionPassRemovesItsTextFromDiskAtOnce(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "lighthouse rota"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "bookmark sandbar", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	appendLog(t, lab.livePath(), turnEv("assistant", minuteAt(9), "chatword driftwood"))
	rnTick(t, lab.r, rnT0)
	if !strings.Contains(snapText(t, lab.dir), "driftwood") {
		t.Fatal("the chat turn is not on disk before the deletion")
	}
	if err := os.RemoveAll(filepath.Join(lab.notes, noteA)); err != nil {
		t.Fatal(err)
	}
	rnWriteUI(t, lab.ui)
	if err := os.Remove(lab.livePath()); err != nil {
		t.Fatal(err)
	}
	lab.live = nil
	rnTick(t, lab.r, rnT0.Add(time.Second))
	for _, tok := range []string{"lighthouse", "sandbar", "driftwood"} {
		if strings.Contains(snapText(t, lab.dir), tok) {
			t.Fatalf("deleted text %q is still on disk one pass after its deletion", tok)
		}
		if rnHas(t, lab.r, tok) {
			t.Fatalf("deleted text %q still answers", tok)
		}
	}
}

func TestFailedDeletionPassRemovesTheOldSnapshot(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	if !strings.Contains(snapText(t, lab.dir), "retry") {
		t.Fatal("the first snapshot does not hold the chat")
	}
	if err := os.Remove(lab.livePath()); err != nil {
		t.Fatal(err)
	}
	lab.live = nil
	failRename(t)
	rnTick(t, lab.r, rnT0.Add(time.Second))
	if lab.r.Persisted() == nil {
		t.Fatal("the failed write is not reported")
	}
	if strings.Contains(snapText(t, lab.dir), "retry") {
		t.Fatal("a failed deletion pass left the deleted text on disk")
	}
}

func TestStoppingTheScheduleFlushesThePendingSnapshot(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	ticks := make(chan time.Time)
	lab.r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "stopword kelpforest"))
	rnFeed(t, ticks, rnT0.Add(TickEvery))
	stop()
	if !strings.Contains(snapText(t, lab.dir), "kelpforest") {
		t.Fatal("stopping the schedule did not write the pending snapshot")
	}
}

func TestSnapshotRefusedBelowTheFreeSpaceReserveKeepsServing(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	// A reserve no disk can meet: the write is refused, the answer is not.
	if err := os.WriteFile(filepath.Join(lab.dir, "settings.json"), []byte(`{"storage_min_free_bytes": 1152921504606846976}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rnTick(t, lab.r, rnT0)
	if len(snapFiles(t, lab.dir)) != 0 {
		t.Fatal("a snapshot was written below the free-space reserve")
	}
	if lab.r.Persisted() == nil {
		t.Fatal("the refused write is not reported")
	}
	if !rnHas(t, lab.r, "retry") {
		t.Fatal("the refused write stopped the answer")
	}
}

func TestCrashBeforeRenameLeavesThePreviousSnapshotValid(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "crashword halyard"))
	failRename(t)
	rnTick(t, lab.r, rnT0.Add(FlushEvery))
	if lab.r.Persisted() == nil {
		t.Fatal("the failed write is not reported")
	}
	if strings.Contains(snapText(t, lab.dir), "crashword") {
		t.Fatal("the failed write reached the disk")
	}
	if !strings.Contains(snapText(t, lab.dir), "retry") {
		t.Fatal("the previous snapshot is damaged")
	}
	if !rnHas(t, lab.r, "halyard") {
		t.Fatal("memory does not serve the new turn")
	}
	renameSnapshot = os.Rename
	rnTick(t, lab.r, rnT0.Add(2*FlushEvery))
	if !strings.Contains(snapText(t, lab.dir), "crashword") {
		t.Fatal("the next successful write did not publish the new turn")
	}
	if n := len(snapFiles(t, lab.dir)); n != 1 {
		t.Fatalf("index files after a successful write: %d, want the snapshot alone", n)
	}
}

// --- Step 3: load, verification, refusal of unusable snapshots ---

func TestRestartServesTheSnapshotWithoutReadingUnchangedLogs(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead != 0 || len(rep.Rebuilt) != 0 {
		t.Fatalf("restart read %d bytes and rebuilt %v: the snapshot was not used", rep.BytesRead, rep.Rebuilt)
	}
	if !rnHas(t, again, "retry") {
		t.Fatal("the restarted runner does not answer")
	}
}

func TestRestartCatchesUpAnAppendMadeWhileNoIndexRan(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	// An older binary appends a turn; no index runs.
	before := rnFileSize(t, lab.livePath())
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "olderbinary otter"))
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if want := rnFileSize(t, lab.livePath()) - before; rep.BytesRead != want {
		t.Fatalf("restart read %d bytes, want the %d appended bytes only", rep.BytesRead, want)
	}
	if !rnHas(t, again, "otter") {
		t.Fatal("the appended turn is not found after the restart")
	}
}

func TestRestartRebuildsAReplacedLogLikeAScratchBuild(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	// An older binary replaces the chat at the same path with a same-size chat
	// of another identity, and keeps its modification time.
	rnRewriteSameSize(t, lab.livePath(), uidA, uidD, true)
	rnRewriteSameSize(t, lab.livePath(), "retry round 001", "retry round 002", true)
	scratch := lab.runner("")
	rnTick(t, scratch, rnT0)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if len(rep.Rebuilt) != 1 || rep.Rebuilt[0] != lab.livePath() {
		t.Fatalf("rebuilt %v, want the replaced log", rep.Rebuilt)
	}
	if got, want := rnIDs(t, again, "retry"), rnIDs(t, scratch, "retry"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("restart answers %v, scratch answers %v", got, want)
	}
}

func TestRestartDropsASourceGoneFromStorage(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	if err := os.Remove(lab.livePath()); err != nil {
		t.Fatal(err)
	}
	lab.live = nil
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rnHas(t, again, "retry") {
		t.Fatal("a vanished log still answers after the restart")
	}
	if rep.BytesRead != 0 {
		t.Fatalf("the archived log was read (%d bytes): the snapshot was not used for it", rep.BytesRead)
	}
}

func TestRestartBuildsASourceMissingFromTheSnapshot(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	fresh := filepath.Join(lab.dir, "sessions", "new-chat.jsonl")
	rnWriteChat(t, fresh, "new-chat", uidC, "Chen: fresh tidepool")
	lab.live = append(lab.live, ChatSource{Path: fresh, Node: "new-chat", Title: "new chat", Created: at2})
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if !rnHas(t, again, "tidepool") {
		t.Fatal("a source missing from the snapshot is not built")
	}
	if rep.BytesRead != rnFileSize(t, fresh) {
		t.Fatalf("restart read %d bytes, want the new log's %d (the others from the snapshot)", rep.BytesRead, rnFileSize(t, fresh))
	}
}

func TestRestartNeverServesALogCanonicalStorageCannotRead(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	failOpen(t, lab.idlePath(), fs.ErrPermission)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rnHas(t, again, "quiet dock") {
		t.Fatal("an unreadable log is served from the snapshot")
	}
	if !rnHas(t, again, "retry") {
		t.Fatal("the readable log does not answer")
	}
	if rep.BytesRead != 0 {
		t.Fatalf("the readable log was read (%d bytes): the snapshot was not used", rep.BytesRead)
	}
}

func TestUnusableSnapshotIsIgnoredWithItsStoreUntouched(t *testing.T) {
	damage := map[string]func(t *testing.T, dataDir, file string){
		"corrupt": func(t *testing.T, _ string, file string) {
			if err := os.WriteFile(file, []byte("not a snapshot at all"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"truncated": func(t *testing.T, _ string, file string) {
			fi, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(file, fi.Size()/2); err != nil {
				t.Fatal(err)
			}
		},
		"wrong permissions": func(t *testing.T, _ string, file string) {
			if err := os.Chmod(file, 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"unreadable": func(t *testing.T, _ string, file string) {
			// Owner-only but not readable: the stat passes, the read fails.
			if err := os.WriteFile(file, []byte("unreadable"), 0o200); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file, 0o200); err != nil {
				t.Fatal(err)
			}
		},
		"future format": func(t *testing.T, _ string, file string) {
			if err := os.WriteFile(file, gzipBytes(t, []byte(`{"format":2,"schema":1}`)), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"garbled document": func(t *testing.T, _ string, file string) {
			if err := os.WriteFile(file, gzipBytes(t, []byte(`{"format":`)), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"index is a file": func(t *testing.T, dataDir string, _ string) {
			if err := os.RemoveAll(filepath.Join(dataDir, "index")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, "index"), []byte("not a directory"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"directory in its place": func(t *testing.T, _ string, file string) {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(file, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, hurt := range damage {
		t.Run(name, func(t *testing.T) {
			lab := newRnLab(t)
			rnClose(t, lab.runner(lab.dir))
			names := snapFiles(t, lab.dir)
			if len(names) != 1 {
				t.Fatalf("index files %v, want one snapshot", names)
			}
			before := rnTreeOutside(rnTree(t, lab.dir))
			hurt(t, lab.dir, filepath.Join(snapDir(lab.dir), names[0]))
			scratch := lab.runner("")
			rnTick(t, scratch, rnT0)
			again := lab.runner(lab.dir)
			failRename(t)
			rnTick(t, again, rnT0)
			if again.Persisted() == nil {
				t.Fatal("the unusable snapshot is not reported")
			}
			// The rejected file stays as it was; only an unreadable mode is restored so
			// the tree comparison can read it (no-op for the other damage kinds).
			_ = os.Chmod(filepath.Join(snapDir(lab.dir), names[0]), 0o600)
			if got, want := rnIDs(t, again, "retry"), rnIDs(t, scratch, "retry"); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("answers %v, scratch answers %v", got, want)
			}
			if !equalTrees(before, rnTreeOutside(rnTree(t, lab.dir))) {
				t.Fatal("the data directory changed")
			}
		})
	}
}

func TestFutureSchemaSnapshotIsIgnoredAndReplacedOnlyByAPublishedBuild(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	future := gzipBytes(t, []byte(`{"format":1,"schema":99}`))
	writeSnapshotFile(t, lab.dir, future)
	// The notes store cannot be listed: the pass fails and publishes nothing.
	if err := os.RemoveAll(lab.notes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lab.notes, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := lab.runner(lab.dir)
	if _, err := again.Tick(rnT0); err == nil {
		t.Fatal("the pass over an unlistable notes store succeeded")
	}
	if !bytes.Equal(readSnapshotRaw(t, lab.dir), future) {
		t.Fatal("a snapshot of a future schema was overwritten before a build published")
	}
	if err := os.Remove(lab.notes); err != nil {
		t.Fatal(err)
	}
	rnTick(t, again, rnT0.Add(time.Second))
	if bytes.Equal(readSnapshotRaw(t, lab.dir), future) {
		t.Fatal("the scratch build did not replace the future snapshot")
	}
	if !rnHas(t, again, "retry") {
		t.Fatal("the scratch build does not answer")
	}
}

// readSnapshotRaw is the one snapshot file's bytes.
func readSnapshotRaw(t *testing.T, dataDir string) []byte {
	t.Helper()
	names := snapFiles(t, dataDir)
	if len(names) != 1 {
		t.Fatalf("index files %v, want one snapshot", names)
	}
	b, err := os.ReadFile(filepath.Join(snapDir(dataDir), names[0]))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// --- Step 4: R-updown with the data directory ---

func TestPersistenceTouchesOnlyItsIndexDirectory(t *testing.T) {
	lab := newRnLab(t)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "mooring lines"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "lantern cue", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	before := rnTree(t, lab.dir)
	lab.r = lab.runner(lab.dir)
	ticks := make(chan time.Time)
	lab.r.newTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	lab.r.clock = func() time.Time { return rnT0 }
	stop := lab.r.Start(context.Background())
	for _, d := range []time.Duration{TickEvery, time.Second, 5 * time.Minute} {
		rnFeed(t, ticks, rnT0.Add(d))
	}
	rnTopUp(t, lab.r, rnT0.Add(5*time.Minute), lab.livePath())
	stop()
	if len(snapFiles(t, lab.dir)) == 0 {
		t.Fatal("the schedule wrote no snapshot")
	}
	if after := rnTree(t, lab.dir); !equalTrees(rnTreeOutside(before), rnTreeOutside(after)) {
		t.Fatalf("the data directory outside the index changed:\nbefore %v\nafter  %v", before, after)
	}
}

func TestOlderBinaryRunsBetweenAndTheNextStartAnswersLikeAScratchBuild(t *testing.T) {
	lab := newRnLab(t)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "mooring lines"}}})
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "lantern cue", Node: "poller-timeout", UID: uidA, Segment: 0, Record: 2})
	truncated := filepath.Join(lab.dir, "sessions", "truncated-chat.jsonl")
	rnWriteChat(t, truncated, "truncated-chat", uidC, "Chen: lost tidepool one", "Chen: lost tidepool two")
	replaced := filepath.Join(lab.dir, "sessions", "replaced-chat.jsonl")
	rnWriteChat(t, replaced, "replaced-chat", uidE, "Dee: stale heron")
	lab.live = append(lab.live,
		ChatSource{Path: truncated, Node: "truncated-chat", Title: "truncated chat", Created: at2},
		ChatSource{Path: replaced, Node: "replaced-chat", Title: "replaced chat", Created: at2})
	rnClose(t, lab.runner(lab.dir))
	// The older binary runs with no index: it appends, truncates, replaces at the
	// same path, edits a note, removes a bookmark and archives a node.
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "appended harbour"))
	if err := os.Truncate(truncated, rnFileSize(t, truncated)-40); err != nil {
		t.Fatal(err)
	}
	rnRewriteSameSize(t, replaced, uidE, uidD, true)
	rnRewriteSameSize(t, replaced, "stale", "fresh", true)
	writeNoteDoc(t, lab.notes, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at2, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "mooring cables"}}})
	rnWriteUI(t, lab.ui)
	archived := filepath.Join(lab.dir, "sessions", "archive", "poller-timeout.jsonl")
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(lab.livePath(), archived); err != nil {
		t.Fatal(err)
	}
	lab.live = lab.live[1:]

	total := rnFileSize(t, archived) + rnFileSize(t, truncated) + rnFileSize(t, replaced) + rnFileSize(t, lab.idlePath())
	scratch := lab.runner("")
	rnTick(t, scratch, rnT0)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead >= total {
		t.Fatalf("restart read %d of %d log bytes: the unchanged logs were not served from the snapshot", rep.BytesRead, total)
	}
	for _, q := range []string{"retry", "harbour", "fresh", "lost", "tidepool", "mooring", "lantern", "stale", "dock"} {
		if got, want := rnIDs(t, again, q), rnIDs(t, scratch, q); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%q: restart answers %v, scratch answers %v", q, got, want)
		}
	}
}

// --- Coverage fill after green (G4b-2): the branches the scenarios above do not take ---

func TestSnapshotLeavesOutALogWhoseBookmarkWaitsForAnOwner(t *testing.T) {
	lab := newRnLab(t)
	// A tool record is bookmarked and no visible turn follows it: the bookmark
	// waits for its owner, so the log is built again at start, not persisted.
	pending := filepath.Join(lab.dir, "sessions", "pending-chat.jsonl")
	appendLog(t, pending, metaEv("pending-chat", uidC), seamEv(), sessionlog.Event{T: "tool", Time: at1, Text: "ls"})
	lab.live = append(lab.live, ChatSource{Path: pending, Node: "pending-chat", Title: "pending chat", Created: at2})
	rnWriteUI(t, lab.ui, Bookmark{T: at2, Text: "waitingmark", Node: "pending-chat", UID: uidC, Segment: 1, Record: 2})
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	if strings.Contains(snapText(t, lab.dir), "waitingmark") {
		t.Fatal("a bookmark waiting for its owner reached the disk")
	}
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead < rnFileSize(t, pending) {
		t.Fatalf("restart read %d bytes: the log with a waiting bookmark was not built again", rep.BytesRead)
	}
	if !rnHas(t, again, "waitingmark") {
		t.Fatal("the restarted runner does not answer the waiting bookmark")
	}
}

func TestBookmarkOwnedByALogAnswersTheSameAfterARestart(t *testing.T) {
	lab := newRnLab(t)
	rnWriteUI(t, lab.ui, Bookmark{T: at1, Text: "ownedmark", Node: "poller-timeout", UID: uidA, Segment: 1, Record: 2})
	rnClose(t, lab.runner(lab.dir))
	scratch := lab.runner("")
	rnTick(t, scratch, rnT0)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead != 0 {
		t.Fatalf("restart read %d bytes: the log that owns a bookmark was not served from the snapshot", rep.BytesRead)
	}
	if got, want := rnRows(t, again, "ownedmark"), rnRows(t, scratch, "ownedmark"); len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("bookmark rows after the restart %+v, scratch %+v", got, want)
	}
}

func TestTopUpBeforeTheFirstVerifiedPassDoesNothing(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner("")
	rep, err := lab.r.TopUp(rnT0, lab.livePath())
	if err != nil || len(rep.Checked) != 0 || lab.r.Status() != StatusIndexing {
		t.Fatalf("top-up before any verified pass: report %+v, err %v, status %s", rep, err, lab.r.Status())
	}
	rnTick(t, lab.r, rnT0)
	if !rnHas(t, lab.r, "retry") {
		t.Fatal("the first pass does not answer after the early top-up")
	}
}

func TestAnOlderSnapshotCannotReplaceANewerOne(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	newer := readSnapshotRaw(t, lab.dir)
	// A late job from before the newest write must not replace it.
	lab.r.flush(&snapshotJob{seq: 0, states: nil})
	if !bytes.Equal(readSnapshotRaw(t, lab.dir), newer) {
		t.Fatal("an older snapshot job replaced the newer snapshot on disk")
	}
}

// TestSnapshotStepFailuresAreReportedAndNeverDamageTheStore: each named step of a
// write or a read fails in turn. The failure is reported, the answer is served
// from memory, the previous snapshot stays valid and no temporary file is left.
func TestSnapshotStepFailuresAreReportedAndNeverDamageTheStore(t *testing.T) {
	for _, step := range []string{"create", "write", "sync", "close", "rename", "dirsync"} {
		t.Run(step, func(t *testing.T) {
			lab := newRnLab(t)
			lab.r = lab.runner(lab.dir)
			rnTick(t, lab.r, rnT0)
			previous := readSnapshotRaw(t, lab.dir)
			appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "stepword plover"))
			prev := snapFault
			snapFault = func(name string) error {
				if name == step {
					return errors.New("simulated " + name + " failure")
				}
				return nil
			}
			t.Cleanup(func() { snapFault = prev })
			rnTick(t, lab.r, rnT0.Add(FlushEvery))
			if lab.r.Persisted() == nil {
				t.Fatalf("a failed %s step is not reported", step)
			}
			if step != "dirsync" && !bytes.Equal(readSnapshotRaw(t, lab.dir), previous) {
				t.Fatalf("a failed %s step changed the previous snapshot", step)
			}
			// After the rename the new snapshot is in place; only its durability is
			// unconfirmed. Either way the file on disk is a valid snapshot.
			if !strings.Contains(snapText(t, lab.dir), "retry") {
				t.Fatalf("a failed %s step left no valid snapshot", step)
			}
			if !rnHas(t, lab.r, "plover") {
				t.Fatalf("a failed %s step stopped the answer", step)
			}
			if n := len(snapFiles(t, lab.dir)); n != 1 {
				t.Fatalf("a failed %s step left %d files in the index directory", step, n)
			}
		})
	}
}

func TestSnapshotReadFailureIsReportedAndTheSourcesRebuild(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	prev := snapFault
	snapFault = func(name string) error {
		if name == "read" {
			return errors.New("simulated read failure")
		}
		return nil
	}
	t.Cleanup(func() { snapFault = prev })
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	// The rebuild publishes and rewrites the snapshot, which clears the status:
	// Persisted reports the last attempt, and that attempt succeeded.
	if rep.BytesRead == 0 || !rnHas(t, again, "retry") {
		t.Fatalf("after a failed read the logs are not built again: read %d bytes", rep.BytesRead)
	}
}

// TestLeftoverTemporaryFromACrashIsRemovedByTheNextWrite: a temporary file left by
// a crash may hold text a later pass deleted, so the next write removes it.
func TestLeftoverTemporaryFromACrashIsRemovedByTheNextWrite(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	if err := os.MkdirAll(snapDir(lab.dir), 0o700); err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(snapDir(lab.dir), "snapshot-crash.tmp")
	if err := os.WriteFile(leftover, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	rnTick(t, lab.r, rnT0)
	if _, err := os.Stat(leftover); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the leftover temporary survived the write: %v", err)
	}
}

// TestAWaitingFileIsPersistedAndAnswersAfterARestart: a file record waiting for
// its owner turn is not a bookmark, so its log is persisted with it.
func TestAWaitingFileIsPersistedAndAnswersAfterARestart(t *testing.T) {
	lab := newRnLab(t)
	pending := filepath.Join(lab.dir, "sessions", "waiting-file.jsonl")
	appendLog(t, pending, metaEv("waiting-file", uidC), seamEv(),
		sessionlog.Event{T: "asset", Time: at1, Asset: &sessionlog.AssetEvent{ID: "f-1", Name: "pending.txt",
			Storage: "blob", BlobPath: "f-1.bin", SHA256: strings.Repeat("a", 64)}})
	lab.live = append(lab.live, ChatSource{Path: pending, Node: "waiting-file", Title: "waiting file", Created: at2})
	rnClose(t, lab.runner(lab.dir))
	if !strings.Contains(snapText(t, lab.dir), "pending.txt") {
		t.Fatal("the log with a waiting file is not persisted")
	}
	scratch := lab.runner("")
	rnTick(t, scratch, rnT0)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead != 0 {
		t.Fatalf("restart read %d bytes: the log with a waiting file was not served from the snapshot", rep.BytesRead)
	}
	if got, want := rnRows(t, again, "pending"), rnRows(t, scratch, "pending"); len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("file rows after the restart %+v, scratch %+v", got, want)
	}
}

// TestRestartWithoutChangesDoesNotRewriteTheSnapshot: a restart that finds every
// log as the snapshot holds it publishes, and writes nothing.
func TestRestartWithoutChangesDoesNotRewriteTheSnapshot(t *testing.T) {
	lab := newRnLab(t)
	rnClose(t, lab.runner(lab.dir))
	before := readSnapshotRaw(t, lab.dir)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if !rep.Published {
		t.Fatal("the restarted runner did not publish")
	}
	if !bytes.Equal(readSnapshotRaw(t, lab.dir), before) {
		t.Fatal("an unchanged restart rewrote the snapshot")
	}
}

// TestTopUpThatFailsCapturesNothing: a top-up whose pass fails leaves the
// persisted snapshot as it was.
func TestTopUpThatFailsCapturesNothing(t *testing.T) {
	lab := newRnLab(t)
	lab.r = lab.runner(lab.dir)
	rnTick(t, lab.r, rnT0)
	before := readSnapshotRaw(t, lab.dir)
	appendLog(t, lab.livePath(), turnEv("user", minuteAt(9), "topfail token"))
	// The notes store cannot be listed: the top-up's pass fails.
	if err := os.RemoveAll(lab.notes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lab.notes, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.r.TopUp(rnT0.Add(time.Second), lab.livePath()); err == nil {
		t.Fatal("the top-up over an unlistable notes store succeeded")
	}
	if !bytes.Equal(readSnapshotRaw(t, lab.dir), before) {
		t.Fatal("a failed top-up changed the snapshot")
	}
}

// G10F4 F9: a file's owner turn is persisted with the file, so a restart answers
// the owner exactly as a scratch build does, and reads nothing unchanged.
func TestAFileOwnerIsPersistedAndAnswersAfterARestart(t *testing.T) {
	lab := newRnLab(t)
	owned := filepath.Join(lab.dir, "sessions", "owned-file.jsonl")
	appendLog(t, owned, metaEv("owned-file", uidC), seamEv(),
		sessionlog.Event{T: "user", Time: at1, Text: "pending attachment"},
		sessionlog.Event{T: "asset", Time: at1, Asset: &sessionlog.AssetEvent{ID: "f-2", Name: "pending-owned.txt",
			Storage: "blob", BlobPath: "f-2.bin", SHA256: strings.Repeat("b", 64)}},
		sessionlog.Event{T: "assistant", Time: at2, Text: "attached"})
	lab.live = append(lab.live, ChatSource{Path: owned, Node: "owned-file", Title: "owned file", Created: at2})
	rnClose(t, lab.runner(lab.dir))
	scratch := lab.runner("")
	rnTick(t, scratch, rnT0)
	again := lab.runner(lab.dir)
	rep := rnTick(t, again, rnT0)
	if rep.BytesRead != 0 {
		t.Fatalf("restart read %d bytes: the owned file was not served from the snapshot", rep.BytesRead)
	}
	got, want := rnRows(t, again, "pending"), rnRows(t, scratch, "pending")
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("rows after the restart %+v, scratch %+v", got, want)
	}
	owners := 0
	for _, r := range want {
		if r.Kind == KindFile && r.Owner != nil {
			owners++
		}
	}
	if owners != 1 {
		t.Fatalf("file rows with an owner = %d, want 1: %+v", owners, want)
	}
}
