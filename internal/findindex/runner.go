package findindex

import (
	"context"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
)

// The schedule (plan D2, DECISIONS G0-1). A log is due on a tick when it is a
// live node's log, when it changed within RecentFor, or when IdleEvery has
// passed since it was last examined. Every VerifyEvery the whole state is
// verified. A query-time top-up reads at most TopUpBytes of the origin log.
const (
	TickEvery   = 500 * time.Millisecond
	RecentFor   = time.Minute
	IdleEvery   = 10 * time.Second
	VerifyEvery = 5 * time.Minute
	TopUpBytes  = 256 << 10
)

// StatusIndexing answers a query made before the first generation is published.
const StatusIndexing Status = "indexing"

// Sources is what the runner reads. Live returns the running nodes' logs and
// Archived the archived logs; ReadUI returns ui.json's bookmarks and is called
// only when UI's size or time changed. A nil function reads as empty.
type Sources struct {
	Notes    *notestore.Store
	UI       string
	ReadUI   func() []Bookmark
	Live     func() []ChatSource
	Archived func() []ChatSource
}

// Runner keeps one Maintainer current on the schedule. Tick and TopUp are
// serialised by mu; Search reads the published generation without it.
type Runner struct {
	src       Sources
	m         *Maintainer
	newTicker func(time.Duration) (<-chan time.Time, func())
	clock     func() time.Time

	mu       sync.Mutex
	live     []ChatSource         // the live chats of the last catalogue
	archived []ChatSource         // the archived chats, listed at archAt
	archAt   time.Time            // when the archive was last listed
	verified time.Time            // when the last verifying pass ran
	seen     map[string]time.Time // when each log was last examined
	changed  map[string]time.Time // when each log last changed
	ui       fileStamp            // ui.json as the bookmarks were last read
	uiKnown  bool                 // the bookmarks have been read once
	bms      []Bookmark           // the bookmarks of the last read
	allDue   bool                 // a bookmark changed: the next tick examines every log

	life    sync.Mutex
	running bool
	stop    func()
}

// fileStamp identifies one version of a file: its size and modification time.
type fileStamp struct {
	size, mtime int64
}

// activeTickers counts the schedules running in this process.
var activeTickers atomic.Int64

// NewRunner returns a runner whose first pass publishes the first generation.
func NewRunner(src Sources) *Runner {
	return &Runner{src: src, m: NewMaintainer(), newTicker: newTickerDefault, clock: time.Now,
		seen: map[string]time.Time{}, changed: map[string]time.Time{}}
}

func newTickerDefault(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// Tick runs the passes that are due at now. The first tick examines every log
// and every note; later ticks follow the schedule. A failed pass is recorded
// as an attempt, so a failing log waits for its own schedule.
func (r *Runner) Tick(now time.Time) (Report, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	verify := r.verified.IsZero() || now.Sub(r.verified) >= VerifyEvery
	bms := r.bookmarks(verify)
	chats, live := r.catalogue(now)
	all := verify || r.allDue
	due := r.dueSet(now, chats, live, all)
	rep, err := r.m.Sweep(Input{Chats: chats, Notes: r.src.Notes, Bookmarks: bms},
		Sweep{Due: func(p string) bool { return due[p] }, Verify: verify})
	r.record(now, rep, due)
	r.allDue = false
	if verify {
		r.verified = now
	}
	return rep, err
}

// TopUp examines the origin log before a query: at most TopUpBytes of its new
// bytes, and the notes and bookmarks as they are now. A larger growth is left
// to the next tick and marks nothing partial.
func (r *Runner) TopUp(now time.Time, origin string) (Report, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bms := r.bookmarks(false)
	chats, _ := r.catalogue(now)
	due := map[string]bool{origin: true}
	rep, err := r.m.Sweep(Input{Chats: chats, Notes: r.src.Notes, Bookmarks: bms},
		Sweep{Due: func(p string) bool { return due[p] }, Bound: TopUpBytes})
	r.record(now, rep, due)
	return rep, err
}

// catalogue returns the chats the passes read: the live ones, then the
// archived ones. The archive is listed every IdleEvery and at once when the
// live set changes, so a chat that ends is found in its archive on that pass.
func (r *Runner) catalogue(now time.Time) ([]ChatSource, map[string]bool) {
	live := []ChatSource(nil)
	if r.src.Live != nil {
		live = r.src.Live()
	}
	if r.archAt.IsZero() || now.Sub(r.archAt) >= IdleEvery || !reflect.DeepEqual(live, r.live) {
		r.archived = nil
		if r.src.Archived != nil {
			r.archived = r.src.Archived()
		}
		r.archAt = now
	}
	r.live = live
	set := make(map[string]bool, len(live))
	chats := make([]ChatSource, 0, len(live)+len(r.archived))
	for _, c := range live {
		set[c.Path] = true
		chats = append(chats, c)
	}
	return append(chats, r.archived...), set
}

// dueSet names the logs a pass examines: all of them when all is set, else
// the live logs, the logs that changed within RecentFor, the logs never
// examined, and the logs whose IdleEvery has passed.
func (r *Runner) dueSet(now time.Time, chats []ChatSource, live map[string]bool, all bool) map[string]bool {
	due := make(map[string]bool, len(chats))
	for _, c := range chats {
		seen, examined := r.seen[c.Path]
		ch, changed := r.changed[c.Path]
		switch {
		case all, !examined, live[c.Path]:
			due[c.Path] = true
		case changed && now.Sub(ch) < RecentFor, now.Sub(seen) >= IdleEvery:
			due[c.Path] = true
		}
	}
	return due
}

// record notes what a pass did: the due logs were examined, the changed logs
// changed.
func (r *Runner) record(now time.Time, rep Report, due map[string]bool) {
	for p := range due {
		r.seen[p] = now
	}
	for _, p := range rep.Changed {
		r.changed[p] = now
	}
}

// bookmarks returns the bookmarks of ui.json, read again when the file's size
// or time changed or when force is set. A changed bookmark set makes the next
// tick examine every log, since a new bookmark can name any log.
func (r *Runner) bookmarks(force bool) []Bookmark {
	if r.src.ReadUI == nil {
		return nil
	}
	var st fileStamp
	if fi, err := os.Stat(r.src.UI); err == nil {
		st = fileStamp{size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	}
	if force || !r.uiKnown || st != r.ui {
		r.ui, r.uiKnown = st, true
		r.bms = r.src.ReadUI()
		r.allDue = true
	}
	return r.bms
}

// Search answers q from the published generation.
func (r *Runner) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return r.m.Search(ctx, q, opt)
}

// Status is StatusIndexing until the first generation is published, then
// StatusOK.
func (r *Runner) Status() Status {
	if r.m.Current().ID == 0 {
		return StatusIndexing
	}
	return StatusOK
}

// Start runs the schedule on one ticker in the background and returns the
// stop function. The first pass starts at once, after Start has returned. A
// second Start on the same runner runs no second ticker and returns the same
// stop function. Stop waits for the pass in progress, and is idempotent.
func (r *Runner) Start(ctx context.Context) (stop func()) {
	r.life.Lock()
	defer r.life.Unlock()
	if r.stop != nil {
		return r.stop
	}
	ctx, cancel := context.WithCancel(ctx)
	ticks, halt := r.newTicker(TickEvery)
	done := make(chan struct{})
	r.running = true
	activeTickers.Add(1)
	go func() {
		defer close(done)
		defer activeTickers.Add(-1)
		defer halt()
		_, _ = r.Tick(r.clock())
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticks:
				_, _ = r.Tick(now)
			}
		}
	}()
	var once sync.Once
	r.stop = func() {
		once.Do(func() {
			cancel()
			<-done
			r.life.Lock()
			r.running = false
			r.life.Unlock()
		})
	}
	return r.stop
}

// Running reports whether the schedule is running.
func (r *Runner) Running() bool {
	r.life.Lock()
	defer r.life.Unlock()
	return r.running
}

// ActiveTickers counts the schedules running in this process.
func ActiveTickers() int { return int(activeTickers.Load()) }
