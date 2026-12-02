package findindex

import (
	"context"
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

// Runner keeps one Maintainer current on the schedule. Tick, TopUp and the
// start-up pass are serialised; Search reads the published generation.
type Runner struct {
	src       Sources
	m         *Maintainer
	newTicker func(time.Duration) (<-chan time.Time, func())
	clock     func() time.Time
}

// NewRunner returns a runner whose first pass publishes the first generation.
func NewRunner(src Sources) *Runner {
	return &Runner{src: src, m: NewMaintainer(), newTicker: newTickerDefault, clock: time.Now}
}

func newTickerDefault(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// Tick runs the passes that are due at now.
func (r *Runner) Tick(now time.Time) (Report, error) { return Report{}, nil }

// TopUp examines the origin log before a query: at most TopUpBytes of it, and
// the notes and bookmarks as they are now.
func (r *Runner) TopUp(now time.Time, origin string) (Report, error) { return Report{}, nil }

// Search answers q from the published generation.
func (r *Runner) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return r.m.Search(ctx, q, opt)
}

// Status is StatusIndexing until the first generation is published.
func (r *Runner) Status() Status { return "" }

// Start runs the schedule on one ticker in the background and returns the
// stop function. A second Start on the same runner runs no second ticker.
func (r *Runner) Start(ctx context.Context) (stop func()) { return func() {} }

// Running reports whether the schedule is running.
func (r *Runner) Running() bool { return false }

// ActiveTickers counts the schedules running in this process.
func ActiveTickers() int { return 0 }
