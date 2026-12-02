package findindex

import (
	"context"
	"os"
	"reflect"
	"sync"

	"github.com/scimux/scimux/internal/findquery"
)

// Page and generation bounds. A page holds at most MaxLimit rows; the store
// holds the current generation and at most MaxHeld older ones, so a cursor of an
// evicted generation is refused with StatusRestart.
const (
	DefaultLimit = 20
	MaxLimit     = 50
	MaxHeld      = 4
)

// Generation is one immutable answer state: its segments and whether a source
// was skipped when it was published. Queries read it and never change it.
type Generation struct {
	ID      uint64
	Partial bool
	segs    []*Index
}

// Search answers q from this generation. A cursor must name this generation.
func (g *Generation) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return searchSegments(ctx, g.ID, g.Partial, g.segs, q, opt)
}

// Report says what one Update did: whether it published a generation, the
// generation now current, the sources skipped and the source whose rebuild
// failed (the update then published nothing).
type Report struct {
	Published bool
	Gen       uint64
	Skipped   []string
	Failed    string
	Rebuilt   []string
	BytesRead int64
}

// Maintainer keeps the answer state current. Update is single-writer; Search
// may run alongside it and reads one published generation.
type Maintainer struct {
	mu    sync.RWMutex
	cur   *Generation
	held  []*Generation // older generations, newest first, at most MaxHeld
	items []Item        // the projection the current generation was built from
	next  uint64
}

// NewMaintainer returns an empty maintainer; its first Update publishes.
func NewMaintainer() *Maintainer { return &Maintainer{} }

// Update brings the answer state to in. An unchanged projection publishes
// nothing, so a duplicate notification is harmless.
func (m *Maintainer) Update(in Input) (Report, error) {
	items, err := Project(in)
	if err != nil {
		return Report{}, err
	}
	if m.cur != nil && reflect.DeepEqual(items, m.items) {
		return Report{Gen: m.cur.ID}, nil
	}
	m.next++
	g := &Generation{ID: m.next, segs: []*Index{Build(items)}}
	m.mu.Lock()
	if m.cur != nil {
		m.held = append([]*Generation{m.cur}, m.held...)
		if len(m.held) > MaxHeld {
			m.held = m.held[:MaxHeld]
		}
	}
	m.cur, m.items = g, items
	m.mu.Unlock()
	return Report{Published: true, Gen: g.ID}, nil
}

// Search answers q from the generation its cursor names, or from the current
// one without a cursor. A cursor of an evicted generation restarts.
func (m *Maintainer) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	m.mu.RLock()
	g := m.cur
	held := m.held
	m.mu.RUnlock()
	if g == nil {
		return Result{Status: StatusEmpty}, nil
	}
	if c, ok := decodeCursor(opt.Cursor); ok && c.gen != g.ID {
		g = nil
		for _, h := range held {
			if h.ID == c.gen {
				g = h
			}
		}
		if g == nil {
			return Result{Status: StatusRestart}, nil
		}
	}
	return g.Search(ctx, q, opt)
}

// Current is the generation new queries read.
func (m *Maintainer) Current() *Generation {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cur == nil {
		return &Generation{}
	}
	return m.cur
}

// openLog opens a session log for a projection pass. Tests replace it to fail
// a read as an access loss.
var openLog = os.Open
