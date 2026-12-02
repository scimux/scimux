package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
)

// TestFindCorpusPersistedStart measures the persisted index on the corpus named
// by SCIMUX_FIND_INDEX_CORPUS (G4b-2 step 5): a build from scratch, a build that
// writes the snapshot, restarts from the snapshot (verification and catch-up
// included), the snapshot size and the heap. Every write goes to a private copy
// of the corpus. Each Tick includes its own snapshot write, so the restart
// figures include one rewrite; the write cost is the build-and-write figure
// minus the build figure.
func TestFindCorpusPersistedStart(t *testing.T) {
	root := findIndexCorpusRoot(t)
	work := findCorpusWorkCopy(t, root)
	src := newFindCorpusApp(t, work).findSources()
	data := filepath.Join(work, "data")
	index := filepath.Join(data, "index", "find-v1")

	scratch := src
	scratch.DataDir = ""
	for i := 0; i < 3; i++ {
		before := findHeap()
		d, rep, r := findFirstPass(t, scratch)
		t.Logf("scratch build %d: ready in %s (read %d bytes, published %v); live heap %d KiB",
			i+1, d, rep.BytesRead, rep.Published, (findHeap()-before)>>10)
		runtime.KeepAlive(r)
	}

	d, _, _ := findFirstPass(t, src)
	fi, err := os.Stat(filepath.Join(index, "snapshot.json.gz"))
	if err != nil {
		t.Fatalf("no snapshot after the first pass: %v", err)
	}
	t.Logf("build and write: ready in %s; snapshot %d bytes", d, fi.Size())

	for i := 0; i < 5; i++ {
		before := findHeap()
		d, rep, r := findFirstPass(t, src)
		after := findHeap()
		t.Logf("restart %d: ready in %s (read %d bytes, verify %d bytes, rebuilt %d); live heap %d KiB",
			i+1, d, rep.BytesRead, rep.VerifyBytes, len(rep.Rebuilt), (int64(after)-int64(before))>>10)
		runtime.KeepAlive(r)
	}
}

// findFirstPass runs the first pass of a runner over src and returns how long it
// took to publish, with its report and the runner, which the caller keeps alive
// while it measures the heap.
func findFirstPass(t *testing.T, src findindex.Sources) (time.Duration, findindex.Report, *findindex.Runner) {
	t.Helper()
	r := findindex.NewRunner(src)
	start := time.Now()
	rep, err := r.Tick(start)
	d := time.Since(start)
	if err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if r.Status() != findindex.StatusOK {
		t.Fatalf("status %s after the first pass", r.Status())
	}
	return d, rep, r
}

// findHeap is the live heap after a collection, in bytes.
func findHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
