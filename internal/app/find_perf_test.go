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
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/sessionlog"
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

// findUniqueTitleClass picks a chat title that names one chat and whose chat
// holds "retry" turns, so the resolvable title scope answers with matches. It
// tries every unique title in name order and keeps the one with the most rows.
func findUniqueTitleClass(t *testing.T, m *findindex.Maintainer, in findindex.Input) findIndexClass {
	t.Helper()
	count := map[string]int{}
	for _, c := range in.Chats {
		count[c.Title]++
	}
	var names []string
	for name, n := range count {
		if n == 1 && name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	best, bestTotal := "", -1
	for _, name := range names {
		res, err := m.Search(context.Background(), findIndexQuery(fmt.Sprintf("in:%q retry", name), false), findindex.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == findindex.StatusOK && res.Total > bestTotal {
			best, bestTotal = name, res.Total
		}
	}
	if best == "" {
		t.Fatal("no unique chat title resolves")
	}
	return findIndexClass{"title-scope", fmt.Sprintf("in:%q retry", best), false}
}

// TestFindIndexSpeedCheckpoint builds the answer state from scratch on the
// corpus (Maintainer.Update), reports build time and memory, then times every
// class on the warm state: the first page, and the whole answer by paging.
func TestFindIndexSpeedCheckpoint(t *testing.T) {
	root := findIndexCorpusRoot(t)
	oracle := loadFindQueryOracle(t, root)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)

	before := findHeapInUse()
	m := findindex.NewMaintainer()
	start := time.Now()
	rep, err := m.Update(in)
	if err != nil {
		t.Fatal(err)
	}
	buildWall := time.Since(start)
	after := findHeapInUse()
	t.Logf("build from scratch (Maintainer.Update): %s; logs %d; bytes read %d; heap in use %d -> %d bytes (delta %.1f MiB); generation %d",
		buildWall.Round(time.Millisecond), len(in.Chats), rep.BytesRead, before, after,
		float64(after-before)/(1<<20), rep.Gen)
	runtime.KeepAlive(m)

	classes := append([]findIndexClass(nil), findIndexClasses...)
	classes = append(classes, findUniqueTitleClass(t, m, in))
	origin := chatRefOf(findOriginUID)
	var failed []string
	for _, c := range classes {
		opt := findindex.Options{Origin: origin, HasOrigin: c.origin, Limit: findPerfLimit,
			Before: findPerfBefore, After: findPerfAfter}
		q := findIndexQuery(c.text, c.origin)
		run := func() (findindex.Result, time.Duration) {
			s := time.Now()
			res, err := m.Search(context.Background(), q, opt)
			if err != nil {
				t.Fatal(err)
			}
			return res, time.Since(s)
		}
		res, _ := run() // warm-up, not a sample
		wantStatus, want := oracle.answer(q, findOriginUID, c.origin)
		fopt := findindex.Options{Origin: origin, HasOrigin: c.origin, Limit: findindex.MaxLimit}
		var pageTimes []time.Duration
		got := findIndexIdentities(findAllRows(t, func(cursor string) findindex.Result {
			o := fopt
			o.Cursor = cursor
			s := time.Now()
			r, err := m.Search(context.Background(), q, o)
			if err != nil {
				t.Fatal(err)
			}
			pageTimes = append(pageTimes, time.Since(s))
			return r
		}))
		if string(res.Status) != wantStatus || strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("class %s: identities %d, oracle %q identities %d", c.class, len(got), wantStatus, len(want))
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
		pagesSorted := append([]time.Duration(nil), pageTimes...)
		sort.Slice(pagesSorted, func(i, j int) bool { return pagesSorted[i] < pagesSorted[j] })
		pp95, pmax := findPercentile(pagesSorted, 0.95), pagesSorted[len(pagesSorted)-1]
		verdict := "PASS"
		if p95 > findPerfP95Bound || max > findPerfMaxBound || pp95 > findPerfP95Bound || pmax > findPerfMaxBound {
			verdict = "MISS"
			failed = append(failed, c.class)
		}
		page := len(res.Rows)
		for _, sec := range res.Sections {
			page += len(sec.Rows)
		}
		t.Logf("summary %-17s n=%d p50 %s p95 %s max %s | paged %d pages p95 %s max %s total %d rows %d page %d status %s %s",
			c.class, len(sorted), ms(p50), ms(p95), ms(max), len(pageTimes), ms(pp95), ms(pmax),
			res.Total, len(got), page, res.Status, verdict)
	}
	if len(failed) > 0 {
		t.Errorf("checkpoint missed (p95 > %s or max > %s): %v", findPerfP95Bound, findPerfMaxBound, failed)
	}
}

// findLargestLog is the chat whose log is largest on disk, with its size.
func findLargestLog(t *testing.T, in findindex.Input) (findindex.ChatSource, int64) {
	t.Helper()
	var best findindex.ChatSource
	var bestSize int64 = -1
	for _, c := range in.Chats {
		if fi, err := os.Stat(c.Path); err == nil && fi.Size() > bestSize {
			best, bestSize = c, fi.Size()
		}
	}
	return best, bestSize
}

// TestFindIndexIncrementalCheckpoint measures the incremental path on the
// corpus: a full rebuild of the largest log alone, then, on the warm state,
// one visible turn appended to that log per update. Each update must read
// only the appended bytes (plus the fixed fingerprint windows, reported apart),
// and the appended turn must be findable at once.
func TestFindIndexIncrementalCheckpoint(t *testing.T) {
	root := findIndexCorpusRoot(t)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)
	big, size := findLargestLog(t, in)

	one := findindex.Input{Chats: []findindex.ChatSource{big}, Bookmarks: in.Bookmarks}
	start := time.Now()
	oneRep, err := findindex.NewMaintainer().Update(one)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("full rebuild of the largest log (%d bytes): %s; bytes read %d",
		size, time.Since(start).Round(time.Millisecond), oneRep.BytesRead)

	findPrivateLog(t, big.Path)
	m := findindex.NewMaintainer()
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	const updates = 30
	samples := make([]time.Duration, 0, updates)
	idle := make([]time.Duration, 0, updates)
	for i := 0; i < updates; i++ {
		w := sessionlog.Writer{Path: big.Path}
		ev := sessionlog.Event{T: "user", Time: "2026-12-02T09:00:00Z",
			Text: fmt.Sprintf("Ben: perfincrement turn %02d", i)}
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
		s := time.Now()
		rep, err := m.Update(in)
		if err != nil {
			t.Fatal(err)
		}
		samples = append(samples, time.Since(s))
		if !rep.Published {
			t.Fatalf("update %d after an append published nothing", i)
		}
		if i == 0 {
			t.Logf("first append: bytes read %d (the line is %d bytes), verification reads %d",
				rep.BytesRead, lineLen(t, big.Path), rep.VerifyBytes)
		}
		s = time.Now()
		if rep2, err := m.Update(in); err != nil || rep2.Published || rep2.BytesRead != 0 {
			t.Fatalf("idle update %d: published %v bytes %d err %v", i, rep2.Published, rep2.BytesRead, err)
		}
		idle = append(idle, time.Since(s))
	}
	res, err := m.Search(context.Background(), findIndexQuery("perfincrement", false), findindex.Options{})
	if err != nil || res.Total != updates {
		t.Fatalf("appended turns findable: total %d err %v, want %d", res.Total, err, updates)
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idleSorted := append([]time.Duration(nil), idle...)
	sort.Slice(idleSorted, func(i, j int) bool { return idleSorted[i] < idleSorted[j] })
	t.Logf("incremental update after one turn (publish included): samples (ms) %s", findFormatSamples(samples))
	t.Logf("summary incremental n=%d p50 %s p95 %s max %s; idle update p95 %s max %s",
		len(sorted), ms(findPercentile(sorted, 0.50)), ms(findPercentile(sorted, 0.95)), ms(sorted[len(sorted)-1]),
		ms(findPercentile(idleSorted, 0.95)), ms(idleSorted[len(idleSorted)-1]))
	if findPercentile(sorted, 0.95) > findPerfP95Bound || sorted[len(sorted)-1] > findPerfMaxBound {
		t.Errorf("incremental update missed the pass rule (p95 %s, max %s)", ms(findPercentile(sorted, 0.95)), ms(sorted[len(sorted)-1]))
	}
}

// findPrivateLog replaces the work copy's link to one log with a private copy
// of its bytes. Work-copy data links point into the corpus, so an append through
// a link would change the corpus itself; this makes the append land in scratch.
func findPrivateLog(t *testing.T, path string) {
	t.Helper()
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil { // the link only; its target is untouched
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("the appended log is still a link: %v %v", fi, err)
	}
}

// lineLen is the length of the last line of a log file, with its newline.
func lineLen(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimSuffix(string(data), "\n")
	return len(string(data)) - (strings.LastIndex(trimmed, "\n") + 1)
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
