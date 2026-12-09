package findindex

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
)

// Page and generation bounds. A page holds at most MaxLimit rows. The store
// always keeps the current generation and the MaxHeld newest older ones. An
// older generation also stays while a cursor of it was issued or used within
// leaseTTL, and the held list never grows past maxLeased. A cursor of a
// generation that is no longer held, or whose lease has run out, is refused
// with StatusRestart. Segments are shared, so a held generation costs only the
// segments a later publish replaced.
const (
	DefaultLimit = 20
	MaxLimit     = 50
	MaxHeld      = 4
	maxLeased    = 16
	leaseTTL     = 10 * time.Minute
)

// Generation is one immutable answer state: its segments and whether a source
// was skipped when it was published. Queries read it and never change it.
type Generation struct {
	ID       uint64
	Partial  bool
	segs     []*Index
	chats    []ChatInfo
	activity map[string]time.Time // chat key -> newest message time (U-4 ranks chats by it)
	epoch    uint64               // the maintainer that published it; 0 on an Index search
	leased   time.Time            // last time a cursor of it was issued or used; zero is unleased
}

// chatActivity maps each chat that has a message to its newest message time. It
// sits beside the segments, not in them, so an append never rebuilds a chat's
// first segment just to move its rank.
func chatActivity(states []*logState) map[string]time.Time {
	out := map[string]time.Time{}
	for _, st := range states {
		if !st.last.IsZero() {
			out[st.ref().Key()] = st.last
		}
	}
	return out
}

// ChatInfo is one chat of a published generation: its log, its identity, its
// title and the archived header facts the caller supplied. An answer names its
// chats from this table, so no query reads a log header or the catalogue.
type ChatInfo struct {
	Path  string
	Ref   ChatRef
	Title string
}

// Chats returns the chats of this generation, in input order.
func (g *Generation) Chats() []ChatInfo {
	return g.chats
}

// chatInfos is the chat table of the given log states.
func chatInfos(states []*logState) []ChatInfo {
	out := make([]ChatInfo, 0, len(states))
	for _, st := range states {
		out = append(out, ChatInfo{Path: st.src.Path, Ref: st.chat.Chat, Title: st.chat.Title})
	}
	return out
}

// Search answers q from this generation. A cursor must name this generation.
func (g *Generation) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	opt.epoch = g.epoch
	return searchSegments(ctx, g.ID, g.Partial, g.segs, g.activity, q, opt)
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
	// BytesRead counts the log bytes consumed by the update; VerifyBytes the
	// prefix fingerprint reads, which are not log growth.
	BytesRead   int64
	VerifyBytes int64
	// Checked lists the logs this pass examined (stat or read), Changed the
	// logs whose state changed, Deferred the due logs left for a later pass.
	Checked  []string
	Changed  []string
	Deferred []string
	// Purged says the pass may have removed text: a log left the input or was
	// rebuilt. The snapshot is then written at once (G4b-2 step 2).
	Purged bool
	// PeopleChanged says a People copy's items changed (text, rows or files), so
	// the persisted state is stale.
	PeopleChanged bool
	// PeopleExamined names the People copies a pass read, by chat key.
	PeopleExamined []string
}

// Sweep says which logs one pass examines. Due names the logs to examine; a
// log outside it keeps its state and is not opened. Bound, when positive,
// defers a due log that has more than Bound bytes to read. Verify re-reads the
// fingerprint windows of every due log even at the same size, and every note
// file, ignoring the stat gate.
type Sweep struct {
	Due    func(path string) bool
	Bound  int64
	Verify bool
	// Strict drops a log that cannot be read instead of keeping its state: a
	// restored snapshot is never served past canonical storage.
	Strict bool
	// PeopleDue names the People copies this pass reads; nil reads every copy.
	// A copy not named keeps its state and is not opened.
	PeopleDue func(key string) bool
}

// Maintainer keeps the answer state current. Update is single-writer; Search
// may run alongside it and reads one published generation. Each log keeps its
// projection state and its segment; an update rebuilds only the segments of the
// logs whose items changed, plus the notes-and-bookmarks segment.
type Maintainer struct {
	mu       sync.RWMutex
	cur      *Generation
	held     []*Generation // older generations, newest first; MaxHeld always, leased ones up to maxLeased
	logs     map[string]*logState
	states   []*logState             // the logs' states in input order, as of the last update
	people   map[string]*peopleState // the People copies by chat key, as of the last update
	peopleSt []*peopleState          // the same copies in input order
	restored map[string]snapPeople   // the snapshot's People copies, until the first pass meets them
	notes    map[string]noteFile     // each note as last read, by ID (the stat gate)
	central  []Item                  // the notes and bookmarks of the current generation
	marked   map[string]bool         // bookmark IDs as of the last successful update
	partial  bool
	next     uint64
	epoch    uint64           // carried in every cursor this maintainer issues
	now      func() time.Time // nil means time.Now; tests set it and do not sleep
}

// epochSeq keeps two maintainers built in the same nanosecond apart even when
// the random read fails. It is not the epoch: a restart begins again at one.
var epochSeq uint64

// newEpoch is unique to one maintainer. The high bit keeps it off the zero an
// Index search encodes. Random bytes, the clock and a counter keep two
// maintainers in one process, and a process that starts again, from issuing
// the same value. A cursor that carries another epoch is refused, so a cursor
// from before a restart cannot page a later snapshot at its old offset.
func newEpoch() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	n := binary.BigEndian.Uint64(b[:]) ^ uint64(time.Now().UnixNano()) ^ atomic.AddUint64(&epochSeq, 1)
	return n | (1 << 63)
}

// NewMaintainer returns an empty maintainer; its first Update publishes.
func NewMaintainer() *Maintainer { return &Maintainer{epoch: newEpoch()} }

// syncInfo is what one log's sync did.
type syncInfo struct {
	bytes, verify int64
	rebuilt       bool
	skipped       bool
	changed       bool
	checked       bool // stat or read by this pass
	deferred      bool // due, but more than the sweep's bound to read
}

// Update brings the answer state to in. A log that did not grow costs no read;
// a grown log reads only its new complete lines. A log whose rebuild fails
// aborts the update, which then publishes nothing and reports the log in
// Report.Failed. A log that cannot be read is kept as it was and reported in
// Report.Skipped, which marks the generation partial. An update that changes
// nothing visible publishes nothing.
func (m *Maintainer) Update(in Input) (Report, error) { return m.Sweep(in, Sweep{}) }

// Sweep is Update restricted by sw: only the due logs are examined, and the
// rest keep their state. The catalogue fields of every log (its title, its
// creation stamp) are taken from in either way.
func (m *Maintainer) Sweep(in Input, sw Sweep) (Report, error) {
	var rep Report
	named := namedLogs(in.Bookmarks, m.marked)
	marks := bookmarkMarks(in.Bookmarks)
	next := make(map[string]*logState, len(in.Chats))
	states := make([]*logState, 0, len(in.Chats))
	known, decided := map[string]bool{}, map[string]bool{}
	changed := false
	for _, src := range in.Chats {
		old := m.logs[src.Path]
		due := sw.Due == nil || sw.Due(src.Path)
		st, info, err := syncLog(src, old, marks, named, sw, due)
		rep.BytesRead += info.bytes
		rep.VerifyBytes += info.verify
		if info.checked {
			rep.Checked = append(rep.Checked, src.Path)
		}
		if info.changed {
			rep.Changed = append(rep.Changed, src.Path)
		}
		if info.deferred {
			rep.Deferred = append(rep.Deferred, src.Path)
		}
		noteLogMark(known, decided, old, st, info)
		if info.rebuilt {
			rep.Rebuilt = append(rep.Rebuilt, src.Path)
			rep.Purged = true
		}
		if info.skipped {
			rep.Skipped = append(rep.Skipped, src.Path)
		}
		if err != nil {
			rep.Failed = src.Path
			return rep, err
		}
		if st == nil {
			continue
		}
		next[src.Path] = st
		states = append(states, st)
		changed = changed || info.changed
	}
	for p := range m.logs {
		if next[p] == nil {
			changed = true // the log left the input
			rep.Purged = true
		}
	}
	notes, err := m.listNotes(in.Notes, sw.Verify)
	if err != nil {
		return rep, err
	}
	central := centralItems(states, in.Bookmarks, notes)
	peopleNext, peopleStates, peopleChanged := m.syncAllPeople(in, sw, &rep)
	rep.PeopleChanged = peopleChanged
	changed = changed || peopleChanged
	partial := len(rep.Skipped) > 0
	changed = changed || partial != m.partial || !reflect.DeepEqual(central, m.central)
	m.logs, m.marked, m.states = next, settleMarks(in.Bookmarks, m.marked, known, decided), states
	m.people, m.peopleSt = peopleNext, peopleStates
	if !changed && m.cur != nil {
		rep.Gen = m.cur.ID
		return rep, nil
	}
	var segs []*Index
	for _, st := range states {
		segs = append(segs, st.segments()...)
	}
	for _, ps := range peopleStates {
		segs = append(segs, ps.segments()...)
	}
	segs = append(segs, Build(central))
	m.next++
	g := &Generation{ID: m.next, epoch: m.epoch, Partial: partial, segs: segs, chats: chatInfos(states), activity: chatActivity(states)}
	m.mu.Lock()
	if m.cur != nil {
		m.held = append([]*Generation{m.cur}, m.held...)
		m.pruneHeld(m.clock())
	}
	m.cur, m.central, m.partial = g, central, partial
	m.mu.Unlock()
	rep.Published, rep.Gen = true, g.ID
	return rep, nil
}

// syncLog brings one log's state to its file when the sweep makes it due. It
// returns the state to keep: a new one, the old one when the log is skipped or
// deferred, or nil when the log is new and not examined or unreadable. A log
// that is not due keeps its state without being opened. A rebuild is forced
// when a new bookmark names the log's identity or the log is shorter than its
// frontier; a read error on a forced rebuild, or on a frontier restart, is an
// error, and any other read error skips the log.
func syncLog(src ChatSource, old *logState, marks []Bookmark, named map[string]bool, sw Sweep, due bool) (*logState, syncInfo, error) {
	var info syncInfo
	if old == nil && !due {
		return nil, info, nil
	}
	if old != nil && !due && src == old.src {
		return old, info, nil
	}
	from := Frontier{}
	if old != nil {
		from = old.fr
	}
	var pass Pass
	var err error
	forced := false
	if old != nil && !due {
		pass = Pass{Next: from} // not examined: the state stands with the catalogue's fields
	} else {
		info.checked = true
		fi, serr := os.Stat(src.Path)
		forced = old != nil && (from.uid != "" && named[from.uid] || serr == nil && fi.Size() < from.offset)
		if forced {
			from = Frontier{}
		}
		if serr == nil && sw.Bound > 0 && fi.Size()-from.offset > sw.Bound {
			info.deferred = true
			if old == nil {
				return nil, info, nil
			}
			// A forced rebuild that does not fit must keep the indexed state.
			// An empty state at the old frontier would drop every message, and
			// that frontier would never be read again (F1).
			if forced {
				return old, info, nil
			}
			pass = Pass{Next: old.fr}
		} else if old != nil && !forced && !sw.Verify && serr == nil && fi.Size() == from.offset {
			if src == old.src {
				return old, info, nil // same size and source: the state stands, not reopened (G0-2)
			}
			pass = Pass{Next: from}
		} else {
			pass, err = ProjectFrom(src, from, marks)
		}
	}
	info.bytes, info.verify = pass.BytesRead, pass.VerifyBytes
	if err != nil {
		if old != nil && (forced || pass.Rebuilt) {
			return nil, info, err
		}
		info.skipped = true
		if sw.Strict {
			old = nil // a restored state that cannot be read is dropped
		}
		return old, info, nil
	}
	info.rebuilt = forced || pass.Rebuilt
	var st *logState
	switch {
	case pass.Missing:
		st = newLogState(src, Frontier{})
	case old == nil || info.rebuilt:
		st = newLogState(src, pass.Next)
		st.apply(pass.Items, true)
	case len(pass.Items) == 0:
		// Nothing to fold in: the state's items, maps and segments are shared
		// with the old state, which nothing changes, so no copy is made.
		shared := *old
		st = &shared
		st.src, st.fr = src, pass.Next
	default:
		st = old.clone()
		st.src, st.fr = src, pass.Next
		st.apply(pass.Items, false)
	}
	st.chat = st.chatItem()
	info.changed = old == nil || info.rebuilt || pass.Missing || len(pass.Items) > 0 ||
		old.fr.uid != st.fr.uid || !reflect.DeepEqual(st.chat, old.chat)
	if old != nil && !reflect.DeepEqual(st.chat, old.chat) {
		st.stale(0) // the chat item sits in the first segment
	}
	return st, info, nil
}

// namedLogs returns the UIDs of the logs that a bookmark added since the last
// update names. Only a bookmark with a UID and a stamp can own a record.
func namedLogs(bms []Bookmark, marked map[string]bool) map[string]bool {
	named := map[string]bool{}
	for _, bm := range bms {
		if bm.UID == "" || bm.T == "" {
			continue
		}
		if !marked[bookmarkID(bm)] {
			named[bm.UID] = true
		}
	}
	return named
}

// noteLogMark records whether a log's uid is in this input (known) and whether
// this pass decided a bookmark's owner for it (decided). A rebuild does, and so
// does a log read from the start. A pass that does not examine the log, or that
// defers it, decides nothing (F1, F2).
func noteLogMark(known, decided map[string]bool, old, st *logState, info syncInfo) {
	ref := st
	if ref == nil {
		ref = old
	}
	if ref == nil || ref.fr.uid == "" {
		return
	}
	known[ref.fr.uid] = true
	fresh := old == nil && st != nil && info.checked && !info.deferred
	if info.rebuilt || fresh {
		decided[ref.fr.uid] = true
	}
}

// settleMarks is the bookmark ids whose owner has been decided. A bookmark
// counts once the log it names was examined and rebuilt, or read from the
// start, on a pass that did not defer it. A bookmark whose log is not in the
// input has nothing to wait for and is marked: no later pass can grow an owner
// for a log that is gone. A bookmark already marked stays marked while it
// exists. A pass that skips the log or defers it leaves a new bookmark unmarked
// so a later pass can still rebuild (F1, F2).
func settleMarks(bms []Bookmark, prev, known, decided map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, bm := range bms {
		if bm.UID == "" || bm.T == "" {
			continue
		}
		if prev[bookmarkID(bm)] || !known[bm.UID] || decided[bm.UID] {
			out[bookmarkID(bm)] = true
		}
	}
	return out
}

// noteFile is one note file as the last update read it: its size and
// modification time, and the note when it parsed.
type noteFile struct {
	size, mtime int64
	note        notestore.Note
	ok          bool
}

// listNotes returns the store's notes in the order notestore.List gives. A note
// file whose size and modification time are unchanged is not read again (the
// stat gate, G0-2); a note that cannot be read is left out until its file
// changes. A store that cannot be listed is an error, and the cache is kept.
func (m *Maintainer) listNotes(s *notestore.Store, full bool) ([]notestore.Note, error) {
	if s == nil {
		m.notes = nil
		return nil, nil
	}
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		m.notes = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	next := make(map[string]noteFile, len(entries))
	var out []notestore.Note
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !notestore.ValidID(id) {
			continue
		}
		fi, err := os.Stat(filepath.Join(s.Dir, id, "note.json"))
		if err != nil {
			continue
		}
		nf := noteFile{size: fi.Size(), mtime: fi.ModTime().UnixNano()}
		if old, ok := m.notes[id]; ok && !full && old.size == nf.size && old.mtime == nf.mtime {
			nf.note, nf.ok = old.note, old.ok
		} else if nf.note, err = s.Get(id); err == nil {
			nf.ok = true
		}
		next[id] = nf
		if nf.ok {
			out = append(out, nf.note)
		}
	}
	m.notes = next
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Search answers q from the generation its cursor names, or from the current
// one without a cursor. A cursor whose epoch is not this maintainer's, or whose
// generation is no longer servable, restarts. Using a cursor renews its lease.
func (m *Maintainer) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	m.mu.Lock()
	if m.cur == nil {
		m.mu.Unlock()
		return Result{Status: StatusEmpty}, nil
	}
	g := m.cur
	now := m.clock()
	if c, ok := decodeCursor(opt.Cursor); ok {
		if c.epoch != m.epoch {
			m.mu.Unlock()
			return Result{Status: StatusRestart}, nil
		}
		if c.gen != m.cur.ID {
			g = m.heldFor(c.gen, now)
			if g == nil {
				m.mu.Unlock()
				return Result{Status: StatusRestart}, nil
			}
		}
		g.leased = now
	}
	m.mu.Unlock()
	res, err := g.Search(ctx, q, opt)
	if err != nil {
		return res, err
	}
	if cursorIssued(res) {
		m.mu.Lock()
		g.leased = m.clock()
		m.mu.Unlock()
	}
	return m.withNewer(g, q, opt, res), nil
}

// clock is the maintainer's clock. Tests set now so a lease can expire without
// sleeping; a nil now reads the wall clock.
func (m *Maintainer) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// pruneHeld keeps the MaxHeld newest generations, then leased ones whose lease
// is still inside leaseTTL, and stops at maxLeased. An unleased generation
// past MaxHeld is dropped. The newest MaxHeld stay either way.
func (m *Maintainer) pruneHeld(now time.Time) {
	if len(m.held) <= MaxHeld {
		return
	}
	out := make([]*Generation, 0, maxLeased)
	for i, h := range m.held {
		if i < MaxHeld || (leaseLive(h, now) && len(out) < maxLeased) {
			out = append(out, h)
		}
	}
	m.held = out
}

// heldFor is the held generation id when it may still answer a cursor. A
// generation inside the newest MaxHeld answers even after its lease expires.
// An older one answers only while its lease is live.
func (m *Maintainer) heldFor(id uint64, now time.Time) *Generation {
	for i, h := range m.held {
		if h.ID != id {
			continue
		}
		if i < MaxHeld || leaseLive(h, now) {
			return h
		}
		return nil
	}
	return nil
}

// leaseLive reports a lease that was stamped and is still inside leaseTTL.
// Exactly leaseTTL has expired.
func leaseLive(g *Generation, now time.Time) bool {
	if g.leased.IsZero() {
		return false
	}
	return now.Sub(g.leased) < leaseTTL
}

// cursorIssued reports an answer that handed the caller a cursor, which leases
// the generation that produced it.
func cursorIssued(res Result) bool {
	if res.Next != "" {
		return true
	}
	for _, s := range res.Sections {
		if s.Next != "" {
			return true
		}
	}
	return false
}

// withNewer sets how many matches the current generation has beyond the
// snapshot, when the page was served from a held generation. The current
// generation's own pages leave it zero. The recount reads the current
// generation with a fresh context; an empty recount clamps the count to zero.
func (m *Maintainer) withNewer(served *Generation, q findquery.Query, opt Options, res Result) Result {
	m.mu.RLock()
	cur := m.cur
	m.mu.RUnlock()
	if cur == nil || cur == served {
		return res
	}
	opt.Cursor = ""
	fresh, _ := cur.Search(context.Background(), q, opt)
	res.Newer = newerThan(fresh.Total, res.Total)
	for i := range res.Sections {
		res.Sections[i].Newer = newerThan(sectionTotal(fresh.Sections, res.Sections[i].Name), res.Sections[i].Total)
	}
	return res
}

// newerThan is how many matches current has beyond the snapshot, never negative.
func newerThan(cur, snap int) int {
	if cur > snap {
		return cur - snap
	}
	return 0
}

// sectionTotal is the total of the section named name, or 0 when that section
// is absent from the answer.
func sectionTotal(sections []Section, name string) int {
	total := 0
	for _, s := range sections {
		if s.Name == name {
			total = s.Total
		}
	}
	return total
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
