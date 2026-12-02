package app

// The G4a speed checkpoint: the warm in-memory index answering each query class
// on a corpus, timed server-side. Each sample is the whole answer: parse,
// match, filter, rank, the first page and its excerpts. Env-gated by
// SCIMUX_FIND_INDEX_CORPUS, like the other corpus tests; it skips otherwise.
//
// Pass rule (plan D2, G4a): for every class, p95 <= 40 ms and max <= 60 ms, and
// the answer's size equals the oracle's. A failed class is reported, not
// narrowed.

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
)

const (
	findPerfSamples  = 40 // timed runs per class, after one untimed warm-up
	findPerfLimit    = 20 // rows per first page
	findPerfBefore   = 60 // excerpt context, runes
	findPerfAfter    = 120
	findPerfP95Bound = 40 * time.Millisecond
	findPerfMaxBound = 60 * time.Millisecond
)

// findPercentile is the nearest-rank percentile of sorted samples.
func findPercentile(sorted []time.Duration, p float64) time.Duration {
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// findHeapInUse forces a collection and returns the heap in use.
func findHeapInUse() int64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.HeapInuse)
}

// TestFindIndexSpeedCheckpoint builds the index from scratch on the corpus,
// reports build time and memory, then times every class on the warm index.
func TestFindIndexSpeedCheckpoint(t *testing.T) {
	root := findIndexCorpusRoot(t)
	oracle := loadFindQueryOracle(t, root)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)

	before := findHeapInUse()
	start := time.Now()
	items, err := findindex.Project(in)
	if err != nil {
		t.Fatal(err)
	}
	projectWall := time.Since(start)
	start = time.Now()
	ix := findindex.Build(items)
	buildWall := time.Since(start)
	itemCount := len(items)
	items = nil
	after := findHeapInUse()
	t.Logf("build from scratch: project %s, index %s, total %s; logs %d, items %d; heap in use %d -> %d bytes (delta %.1f MiB)",
		projectWall.Round(time.Millisecond), buildWall.Round(time.Millisecond),
		(projectWall + buildWall).Round(time.Millisecond), len(in.Chats), itemCount, before, after,
		float64(after-before)/(1<<20))
	runtime.KeepAlive(ix)

	origin := chatRefOf(findOriginUID)
	var failed []string
	for _, c := range findIndexClasses {
		opt := findindex.Options{Origin: origin, HasOrigin: c.origin, Limit: findPerfLimit,
			Before: findPerfBefore, After: findPerfAfter}
		run := func() (findindex.Result, time.Duration) {
			s := time.Now()
			q := findIndexQuery(c.text, c.origin)
			res := ix.Search(q, opt)
			return res, time.Since(s)
		}
		res, _ := run() // warm-up, not a sample
		// Parity, untimed: the full answer's identities against the oracle.
		fq := findIndexQuery(c.text, c.origin)
		fopt := findindex.Options{Origin: origin, HasOrigin: c.origin, Limit: findindex.MaxLimit}
		full := ix.Search(fq, fopt)
		wantStatus, want := oracle.answer(fq, findOriginUID, c.origin)
		got := findIndexIdentities(findIndexAllRows(t, ix, fq, fopt))
		if string(full.Status) != wantStatus || strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("class %s: status %q identities %d, oracle %q identities %d", c.class, full.Status,
				len(got), wantStatus, len(want))
		}
		samples := make([]time.Duration, 0, findPerfSamples)
		for i := 0; i < findPerfSamples; i++ {
			_, d := run()
			samples = append(samples, d)
		}
		t.Logf("class %s %q samples (ms): %s", c.class, c.text, findFormatSamples(samples))
		sorted := append([]time.Duration(nil), samples...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		p50, p95, max := findPercentile(sorted, 0.50), findPercentile(sorted, 0.95), sorted[len(sorted)-1]
		verdict := "PASS"
		if p95 > findPerfP95Bound || max > findPerfMaxBound {
			verdict = "MISS"
			failed = append(failed, c.class)
		}
		page := len(res.Rows)
		for _, sec := range res.Sections {
			page += len(sec.Rows)
		}
		t.Logf("summary %-17s n=%d p50 %s p95 %s max %s rows %d page %d status %s %s",
			c.class, len(sorted), ms(p50), ms(p95), ms(max), res.Total, page, res.Status, verdict)
	}
	if len(failed) > 0 {
		t.Errorf("checkpoint missed (p95 > %s or max > %s): %v", findPerfP95Bound, findPerfMaxBound, failed)
	}
}

// ms formats a duration in milliseconds with three decimals.
func ms(d time.Duration) string {
	return fmt.Sprintf("%.3f ms", float64(d.Microseconds())/1000)
}

// findFormatSamples lists every sample in milliseconds, in run order.
func findFormatSamples(ds []time.Duration) string {
	parts := make([]string, 0, len(ds))
	for _, d := range ds {
		parts = append(parts, fmt.Sprintf("%.3f", float64(d.Microseconds())/1000))
	}
	return strings.Join(parts, " ")
}
