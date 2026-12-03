package findindex

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/team"
)

// The schedule (plan D2, DECISIONS G0-1): on a tick a log is examined when it is
// live, changed within RecentFor, never examined, or idle for IdleEvery. Every
// VerifyEvery the whole state is verified. A top-up reads at most TopUpBytes.
const (
	TickEvery   = 500 * time.Millisecond
	RecentFor   = time.Minute
	IdleEvery   = 10 * time.Second
	VerifyEvery = 5 * time.Minute
	TopUpBytes  = 256 << 10
)

// copyStamp is the stat of a People copy's two logs: the mirror, then the comments.
type copyStamp [2]fileStamp

// StatusIndexing answers a query made before the first generation is published.
const StatusIndexing Status = "indexing"

// Sources is what the runner reads. ReadUI runs only when ui.json changed; a
// nil function reads as empty.
type Sources struct {
	DataDir string // the data directory; "" keeps no persisted snapshot
	Notes   *notestore.Store
	UI      string
	ReadUI  func() []Bookmark
	Live    func() []ChatSource
	// People, Subs and PeopleFiles feed the People copies under DataDir. A nil
	// function reads as empty. The app supplies them (G13b-S3 red).
	People      func() []PeopleSource
	Subs        func() []team.Subscription
	PeopleFiles func(rec team.MirrorRecord) (PeopleComment, bool)
}

// Runner keeps one Maintainer current on the schedule; mu serialises its passes.
type Runner struct {
	src       Sources
	m         *Maintainer
	newTicker func(time.Duration) (<-chan time.Time, func())
	clock     func() time.Time

	mu       sync.Mutex
	live     []ChatSource
	verified time.Time
	seen     map[string]time.Time // last examination of each log
	changed  map[string]time.Time // last change of each log
	ui       fileStamp
	uiKnown  bool
	bms      []Bookmark
	allDue   bool // a bookmark changed: the next tick examines every log

	pexam  map[string]time.Time // last read of each People copy
	pstamp map[string]copyStamp // the copy's stamp as its last read saw it

	loaded  bool      // the snapshot was tried, on the first pass
	strict  bool      // the first sweep verifies a restored snapshot and drops what it cannot read
	dirty   bool      // the state changed since the last snapshot was captured
	flushed time.Time // when the last snapshot was captured
	seq     uint64    // the last captured snapshot
	status  error     // the last load or write failure, nil while current

	wmu     sync.Mutex // serialises snapshot writes
	written uint64     // the newest snapshot on disk, under wmu

	life    sync.Mutex
	running bool
	stop    func()
}

// fileStamp is a file's size and modification time.
type fileStamp struct{ size, mtime int64 }

// activeTickers counts the schedules running in this process.
var activeTickers atomic.Int64

// NewRunner returns a runner whose first pass publishes the first generation.
func NewRunner(src Sources) *Runner {
	return &Runner{src: src, m: NewMaintainer(), clock: time.Now, seen: map[string]time.Time{}, changed: map[string]time.Time{},
		pexam: map[string]time.Time{}, pstamp: map[string]copyStamp{},
		newTicker: func(d time.Duration) (<-chan time.Time, func()) { t := time.NewTicker(d); return t.C, t.Stop }}
}

// Tick runs the passes due at now; the first tick loads the snapshot, if any,
// and verifies every log. A snapshot the schedule writes is written after the
// lock is released.
func (r *Runner) Tick(now time.Time) (Report, error) {
	r.mu.Lock()
	if !r.loaded {
		r.loaded = true
		r.restore()
	}
	verify := r.verified.IsZero() || now.Sub(r.verified) >= VerifyEvery
	bms := r.bookmarks(verify)
	chats, live := r.catalogue()
	due := r.due(now, chats, live, verify || r.allDue)
	in := r.input(chats, bms)
	stamps := stampCopies(in)
	pdue := r.peopleDue(now, in, stamps, verify)
	rep, err := r.m.Sweep(in, Sweep{Due: func(p string) bool { return due[p] }, Verify: verify, Strict: r.strict,
		PeopleDue: func(k string) bool { return pdue[k] }})
	r.note(now, rep, due, stamps)
	r.allDue = false
	if verify && err == nil {
		r.verified = now
	}
	if err == nil {
		r.strict = false
	}
	var job *snapshotJob
	if err == nil { // a failed pass left the states it started from, which are already persisted
		job = r.capture(now, rep, false)
	}
	r.mu.Unlock()
	r.flush(job)
	return rep, err
}

// TopUp examines the origin log before a query, reading at most TopUpBytes of
// it, and the notes and bookmarks as they are now. Larger growth is left to the
// next tick and marks nothing partial. Before the first verified pass it does
// nothing: a restored snapshot is not served unverified.
func (r *Runner) TopUp(now time.Time, origin string) (Report, error) {
	r.mu.Lock()
	if r.verified.IsZero() {
		r.mu.Unlock()
		return Report{}, nil
	}
	bms := r.bookmarks(false)
	chats, _ := r.catalogue()
	in := r.input(chats, bms)
	stamps := stampCopies(in)
	due := map[string]bool{origin: true}
	// The bound applies to logs only: the origin copy is read to its end.
	rep, err := r.m.Sweep(in, Sweep{Due: func(p string) bool { return due[p] }, Bound: TopUpBytes,
		PeopleDue: func(k string) bool { return due[k] }})
	r.note(now, rep, due, stamps)
	var job *snapshotJob
	if err == nil { // a failed pass left the states it started from, which are already persisted
		job = r.capture(now, rep, false)
	}
	r.mu.Unlock()
	r.flush(job)
	return rep, err
}

// input is one pass's input: the catalogue, the notes, the bookmarks and the
// People copies under the data directory. Every pass names the copies, since a
// pass without them would purge them.
func (r *Runner) input(chats []ChatSource, bms []Bookmark) Input {
	in := Input{Chats: chats, Notes: r.src.Notes, Bookmarks: bms, PeopleDir: r.src.DataDir, PeopleFiles: r.src.PeopleFiles}
	if r.src.DataDir != "" {
		if r.src.People != nil {
			in.People = r.src.People()
		}
		if r.src.Subs != nil {
			in.Subs = r.src.Subs()
		}
	}
	return in
}

// catalogue returns the live chats and their paths. A deleted chat's log is never
// catalogued (U-5), so the live set is the whole catalogue.
func (r *Runner) catalogue() ([]ChatSource, map[string]bool) {
	var live []ChatSource
	if r.src.Live != nil {
		live = r.src.Live()
	}
	r.live = live
	set := make(map[string]bool, len(live))
	for _, c := range live {
		set[c.Path] = true
	}
	return append([]ChatSource(nil), live...), set
}

// due names the logs a pass examines: every log when all is set, else the live
// logs, the logs never examined, the logs changed within RecentFor and the logs
// idle for IdleEvery.
func (r *Runner) due(now time.Time, chats []ChatSource, live map[string]bool, all bool) map[string]bool {
	due := map[string]bool{}
	for _, c := range chats {
		seen, examined := r.seen[c.Path]
		ch, changed := r.changed[c.Path]
		if all || !examined || live[c.Path] || changed && now.Sub(ch) < RecentFor || now.Sub(seen) >= IdleEvery {
			due[c.Path] = true
		}
	}
	return due
}

// note records a pass: the due logs were examined, the changed logs changed, and
// each People copy the pass read is recorded with the stamp taken before the read.
func (r *Runner) note(now time.Time, rep Report, due map[string]bool, stamps map[string]copyStamp) {
	for p := range due {
		r.seen[p] = now
	}
	for _, p := range rep.Changed {
		r.changed[p] = now
	}
	for _, key := range rep.PeopleExamined {
		r.pexam[key] = now
		r.pstamp[key] = stamps[key]
	}
}

// peopleDue names the People copies a pass reads: every copy when all is set;
// else a copy never read, a copy whose logs changed since it was read, and a copy
// not read for IdleEvery.
func (r *Runner) peopleDue(now time.Time, in Input, stamps map[string]copyStamp, all bool) map[string]bool {
	due := map[string]bool{}
	for _, src := range in.People {
		key := peopleRef(src.ID).Key()
		seen, examined := r.pexam[key]
		if all || !examined || stamps[key] != r.pstamp[key] || now.Sub(seen) >= IdleEvery {
			due[key] = true
		}
	}
	return due
}

// bookmarks returns ui.json's bookmarks, read again when the file changed or
// force is set. A new bookmark set makes the next tick examine every log, since
// a bookmark can name any log.
func (r *Runner) bookmarks(force bool) []Bookmark {
	if r.src.ReadUI == nil {
		return nil
	}
	var st fileStamp
	if fi, err := os.Stat(r.src.UI); err == nil {
		st = fileStamp{fi.Size(), fi.ModTime().UnixNano()}
	}
	if force || !r.uiKnown || st != r.ui {
		r.ui, r.uiKnown, r.bms, r.allDue = st, true, r.src.ReadUI(), true
	}
	return r.bms
}

// Search answers q from the published generation.
func (r *Runner) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return r.m.Search(ctx, q, opt)
}

// Chats is the chat table of the published generation: what a query names its
// chats by, read without the runner's lock, so a request never waits for a pass.
func (r *Runner) Chats() []ChatInfo {
	return r.m.Current().Chats()
}

// Status is StatusIndexing until the first generation is published, then StatusOK.
func (r *Runner) Status() Status {
	if r.m.Current().ID == 0 {
		return StatusIndexing
	}
	return StatusOK
}

// Start runs the schedule on one ticker in the background and returns its stop
// function, which waits for a pass in progress and is idempotent. The first pass
// starts at once. A second Start runs no second ticker.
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
		r.Tick(r.clock())
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticks:
				r.Tick(now)
			}
		}
	}()
	var once sync.Once
	r.stop = func() {
		once.Do(func() {
			cancel()
			<-done
			r.mu.Lock()
			job := r.capture(r.clock(), Report{}, true)
			r.mu.Unlock()
			r.flush(job)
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
