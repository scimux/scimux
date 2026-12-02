package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
)

// findCPUMinutesEnv sets how long TestFindCorpusWriteCPU runs the real schedule.
const findCPUMinutesEnv = "SCIMUX_FIND_CPU_MINUTES"

// TestFindCorpusWriteCost measures the snapshot write on the corpus named by
// SCIMUX_FIND_INDEX_CORPUS (G5 step 0). Five times, a turn with a unique token
// is appended to the largest log and the tick at the flush time writes the
// snapshot; the tick one second later writes nothing. The difference of the two
// ticks is the write cost; both run the same sweep. All writes go to a private
// copy of the corpus.
func TestFindCorpusWriteCost(t *testing.T) {
	root := findIndexCorpusRoot(t)
	work := findCorpusWorkCopy(t, root)
	r := findindex.NewRunner(newFindCorpusApp(t, work).findSources())
	t0 := time.Now()
	if _, err := r.Tick(t0); err != nil {
		t.Fatalf("build and first write: %v", err)
	}
	log, line := largestCorpusLog(t, work)
	for i := 1; i <= 5; i++ {
		due := t0.Add(time.Duration(i) * findindex.FlushEvery)
		appendCorpusLine(t, log, withToken(t, line, "writecost"+strconv.Itoa(i)))
		beforeSize, beforeMod := snapshotStamp(t, work)
		start := time.Now()
		rep, err := r.Tick(due)
		if err != nil {
			t.Fatalf("flush tick %d: %v", i, err)
		}
		flushed := time.Since(start)
		if size, mod := snapshotStamp(t, work); size == beforeSize && mod.Equal(beforeMod) {
			t.Fatalf("flush tick %d did not rewrite the snapshot (changed %d logs)", i, len(rep.Changed))
		} else {
			t.Logf("snapshot %d bytes", size)
		}
		appendCorpusLine(t, log, withToken(t, line, "writecostplain"+strconv.Itoa(i)))
		start = time.Now()
		if _, err := r.Tick(due.Add(time.Second)); err != nil {
			t.Fatalf("plain tick %d: %v", i, err)
		}
		plain := time.Since(start)
		t.Logf("write sample %d: tick with snapshot %s, tick without %s, write cost %s",
			i, flushed, plain, flushed-plain)
	}
}

// TestFindCorpusWriteCPU runs the real schedule for SCIMUX_FIND_CPU_MINUTES
// minutes on a private copy of the corpus, appending one turn to the largest
// log every 100 ms. It reports the process CPU share over the run and the time
// of the stop flush, which is the flush that QuiesceForExec and Close wait for.
func TestFindCorpusWriteCPU(t *testing.T) {
	minutes, _ := strconv.Atoi(os.Getenv(findCPUMinutesEnv))
	if minutes <= 0 {
		t.Skipf("set %s to the run length in minutes", findCPUMinutesEnv)
	}
	root := findIndexCorpusRoot(t)
	work := findCorpusWorkCopy(t, root)
	r := findindex.NewRunner(newFindCorpusApp(t, work).findSources())
	log, line := largestCorpusLog(t, work)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := r.Start(ctx)
	for r.Status() != findindex.StatusOK {
		time.Sleep(50 * time.Millisecond)
	}
	before := processCPU(t)
	began := time.Now()
	appends := 0
	for time.Since(began) < time.Duration(minutes)*time.Minute {
		appendCorpusLine(t, log, withToken(t, line, "cpurun"+strconv.Itoa(appends)))
		appends++
		time.Sleep(100 * time.Millisecond)
	}
	wall := time.Since(began)
	cpu := processCPU(t) - before
	start := time.Now()
	stop()
	t.Logf("%d min run: %d appends, process CPU %s over %s wall (%.2f %% of one core); stop flush %s",
		minutes, appends, cpu, wall.Round(time.Second), 100*float64(cpu)/float64(wall), time.Since(start))
}

// largestCorpusLog returns the largest session log under the work copy and its
// last complete line. The work copy links each session log into the corpus, so
// the log is first replaced by a private copy: an append through the link would
// write into the corpus. Sizes are read through the link, not from its entry.
func largestCorpusLog(t *testing.T, work string) (string, string) {
	t.Helper()
	var best string
	var size int64
	err := filepath.WalkDir(filepath.Join(work, "data", "sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".jsonl" {
			return err
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Size() > size {
			best, size = p, fi.Size()
		}
		return nil
	})
	if err != nil || best == "" {
		t.Fatalf("no session log in the work copy: %v", err)
	}
	raw, err := os.ReadFile(best)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(best); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(best); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(best, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	end := len(raw) - 1
	for end >= 0 && raw[end] == '\n' {
		end--
	}
	start := end
	for start > 0 && raw[start-1] != '\n' {
		start--
	}
	return best, string(raw[start : end+1])
}

// withToken returns a turn record whose text starts with token, so the append
// changes what is searchable and the snapshot must be rewritten.
func withToken(t *testing.T, line, token string) string {
	t.Helper()
	var ev map[string]any
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		t.Fatal(err)
	}
	ev["text"] = token + " " + ev["t"].(string)
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// appendCorpusLine appends one complete record to a log of the work copy.
func appendCorpusLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// snapshotStamp is the persisted snapshot's size and modification time.
func snapshotStamp(t *testing.T, work string) (int64, time.Time) {
	t.Helper()
	fi, err := os.Stat(filepath.Join(work, "data", "index", "find-v1", "snapshot.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size(), fi.ModTime()
}

// processCPU is the user and system CPU time of this process so far.
func processCPU(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
