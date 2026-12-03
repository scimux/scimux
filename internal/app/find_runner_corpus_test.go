//go:build unix

package app

import (
	"context"
	"fmt"
	"sort"
	"syscall"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Env-gated measurements of the background index on real time (plan D2, G4b-1
// item 6). They run the real schedule against a scratch copy of the corpus named
// by SCIMUX_FIND_INDEX_CORPUS; the corpus itself is never written. Every log the
// test appends to is first replaced by a private copy.
const (
	findFreshSamples = 20
	findFreshBound   = time.Second
	findCPUWindow    = 60 * time.Second
	findCPUBound     = 0.01 // share of one core, idle and under load
	findLoadEvery    = 100 * time.Millisecond
)

// findCPU is the process CPU time so far, user and system together.
func findCPU(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// findRunnerHas reports whether the runner answers the token with any row.
func findRunnerHas(t *testing.T, r *findindex.Runner, token string) bool {
	t.Helper()
	res, err := r.Search(context.Background(), findquery.Query{Terms: token}, findindex.Options{Limit: findindex.MaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Rows) > 0
}

// findAppendTurn appends one synthetic user turn to a log that is already a
// private copy (see TestFindRunnerFreshnessAndCostOnCorpus).
func findAppendTurn(t *testing.T, path, text string) {
	t.Helper()
	w := &sessionlog.Writer{Path: path}
	if err := w.Append(sessionlog.Event{T: "user", Time: "2026-11-30T12:00:00Z", Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestFindRunnerFreshnessAndCostOnCorpus(t *testing.T) {
	root := findIndexCorpusRoot(t)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)

	// Every log the test writes is replaced by a private copy before the runner
	// starts: a rewrite under a running schedule would make it rebuild the log,
	// and that cost would be measured as append latency or as CPU.
	var live findindex.ChatSource
	for _, c := range in.Chats {
		if c.Node != "" {
			live = c
			break
		}
	}
	if live.Path == "" {
		t.Fatal("the corpus has no live chat to append to")
	}
	big, size := findLargestLog(t, in)
	findPrivateLog(t, live.Path)
	findPrivateLog(t, big.Path)

	r := findindex.NewRunner(a.findSources())
	started := time.Now()
	stop := r.Start(context.Background())
	defer stop()
	for r.Status() != findindex.StatusOK {
		if time.Since(started) > 2*time.Minute {
			t.Fatal("the first generation was not published within two minutes")
		}
		time.Sleep(time.Millisecond)
	}
	t.Logf("start to first generation: %s (%d logs, warm)", time.Since(started).Round(time.Millisecond), len(in.Chats))

	samples := make([]time.Duration, 0, findFreshSamples)
	for i := 0; i < findFreshSamples; i++ {
		// A varied phase against the 500 ms tick: no sample lands on a tick.
		time.Sleep(time.Duration(300+(i*337)%700) * time.Millisecond)
		token := fmt.Sprintf("freshmarker%03d", i)
		at := time.Now()
		findAppendTurn(t, live.Path, "Ada: "+token)
		for !findRunnerHas(t, r, token) {
			if time.Since(at) > 10*time.Second {
				t.Fatalf("sample %d: %q is not findable after ten seconds", i, token)
			}
			time.Sleep(time.Millisecond)
		}
		samples = append(samples, time.Since(at))
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	t.Logf("append to findable (ms, in order): %s", findFormatSamples(samples))
	t.Logf("append to findable: p50 %s p95 %s max %s (bound %s on the max)",
		ms(findPercentile(sorted, 0.50)), ms(findPercentile(sorted, 0.95)), ms(sorted[len(sorted)-1]), findFreshBound)
	if sorted[len(sorted)-1] > findFreshBound {
		t.Errorf("freshness miss: max %s > %s", sorted[len(sorted)-1], findFreshBound)
	}

	before := findCPU(t)
	time.Sleep(findCPUWindow)
	idle := (findCPU(t) - before).Seconds() / findCPUWindow.Seconds()
	t.Logf("CPU idle over %s: %.4f of one core (bound %.2f)", findCPUWindow, idle, findCPUBound)
	if idle > findCPUBound {
		t.Errorf("idle CPU miss: %.4f > %.2f", idle, findCPUBound)
	}

	before = findCPU(t)
	start := time.Now()
	turns := 0
	for time.Since(start) < findCPUWindow {
		turns++
		w := &sessionlog.Writer{Path: big.Path}
		if err := w.Append(sessionlog.Event{T: "user", Time: "2026-11-30T12:00:00Z", Text: fmt.Sprintf("Ben: loadmarker%05d", turns)}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(findLoadEvery)
	}
	loaded := (findCPU(t) - before).Seconds() / time.Since(start).Seconds()
	t.Logf("CPU under load (%d appends every %s to a %d-byte log): %.4f of one core (bound %.2f)",
		turns, findLoadEvery, size, loaded, findCPUBound)
	if loaded > findCPUBound {
		t.Errorf("loaded CPU miss: %.4f > %.2f", loaded, findCPUBound)
	}
}
