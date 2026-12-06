package sessionlog

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/scimux/scimux/internal/transcript"
)

// Memory is an append-only session-event buffer owned by one live worker.
// It intentionally has no serialization or replay path: when the worker exits,
// the buffer goes away with it.
type Memory struct {
	mu      sync.RWMutex
	events  []Event
	onClear func()
	epoch   uint64
}

var memoryWriters = struct {
	sync.RWMutex
	paths map[string]*Memory
}{paths: map[string]*Memory{}}

// BindMemoryWriter routes existing Writer{Path: path} calls in one live
// worker through its private buffer. The returned function removes only this
// binding, so a late shutdown cannot erase a replacement binding.
func BindMemoryWriter(path string, memory *Memory) (func(), error) {
	if path == "" || memory == nil {
		return nil, fmt.Errorf("sessionlog: invalid memory writer binding")
	}
	key := filepath.Clean(path)
	memoryWriters.Lock()
	if current := memoryWriters.paths[key]; current != nil && current != memory {
		memoryWriters.Unlock()
		return nil, fmt.Errorf("sessionlog: memory writer path already bound")
	}
	memoryWriters.paths[key] = memory
	memoryWriters.Unlock()
	return func() {
		memoryWriters.Lock()
		if memoryWriters.paths[key] == memory {
			delete(memoryWriters.paths, key)
		}
		memoryWriters.Unlock()
	}, nil
}

func memoryWriterFor(path string) *Memory {
	if path == "" {
		return nil
	}
	memoryWriters.RLock()
	memory := memoryWriters.paths[filepath.Clean(path)]
	memoryWriters.RUnlock()
	return memory
}

// BoundMemoryWriter returns the worker-lifetime sink currently owning path.
// It lets an application rebuild a derived mirror handle after its poller
// state is retired without falling back to the durable writer.
func BoundMemoryWriter(path string) *Memory { return memoryWriterFor(path) }

// NewMemory creates an empty worker-lifetime session-event buffer.
func NewMemory() *Memory { return &Memory{epoch: 1} }

// SetClearHook registers a worker-local cleanup for data paired with this
// session buffer. The callback runs after the clear event is committed and
// after the buffer lock is released.
func (m *Memory) SetClearHook(hook func()) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onClear = hook
	m.mu.Unlock()
}

// Append stores an isolated, schema-valid event. A real clear seam starts a
// fresh private page and drops the previous page's event references.
func (m *Memory) Append(ev Event) error {
	if m == nil {
		return fmt.Errorf("sessionlog: nil memory buffer")
	}
	if ev.Time == "" {
		ev.Time = nowStamp()
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	var copy Event
	// Marshal just produced this exact Event representation, so unmarshalling
	// it into the same schema cannot fail absent a programming/runtime defect.
	_ = json.Unmarshal(raw, &copy)
	copy.Prov = copyRaw(copy.Prov)
	clear := copy.T == "source" && copy.Source != nil && copy.Source.Reason == "clear"
	m.mu.Lock()
	if clear {
		for i := range m.events {
			m.events[i] = Event{}
		}
		m.events = nil
		m.epoch++
		if m.epoch == 0 {
			m.epoch = 1
		}
	}
	if m.epoch == 0 {
		m.epoch = 1
	}
	m.events = append(m.events, copy)
	hook := m.onClear
	m.mu.Unlock()
	if clear && hook != nil {
		hook()
	}
	return nil
}

// Events returns a detached snapshot suitable for the existing projections.
func (m *Memory) Events() []Event {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Event, len(m.events))
	for i, ev := range m.events {
		raw, _ := json.Marshal(ev)
		_ = json.Unmarshal(raw, &out[i])
		out[i].Prov = copyRaw(out[i].Prov)
	}
	return out
}

// EventsAfter returns records from the zero-based event cursor and the next
// cursor. A cursor beyond the current end fails closed with no records.
func (m *Memory) EventsAfter(cursor int) ([]Event, int, error) {
	if m == nil {
		return nil, 0, fmt.Errorf("sessionlog: nil memory buffer")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if cursor < 0 || cursor > len(m.events) {
		return nil, len(m.events), fmt.Errorf("sessionlog: invalid memory cursor")
	}
	out := make([]Event, len(m.events)-cursor)
	for i, ev := range m.events[cursor:] {
		raw, _ := json.Marshal(ev)
		_ = json.Unmarshal(raw, &out[i])
		out[i].Prov = copyRaw(out[i].Prov)
	}
	return out, len(m.events), nil
}

// EventsPage returns a detached bounded page from one append-stable snapshot.
// A clear/reset advances the epoch; callers carrying the previous epoch fail
// rather than combining pages from before and after that boundary.
func (m *Memory) EventsPage(cursor, limit int, epoch uint64, end int) (events []Event, next int, pageEpoch uint64, snapshotEnd int, done bool, err error) {
	if m == nil {
		return nil, cursor, 0, end, true, fmt.Errorf("sessionlog: nil memory buffer")
	}
	if limit <= 0 || limit > 256 {
		return nil, cursor, epoch, end, true, fmt.Errorf("sessionlog: invalid memory page limit")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	currentEpoch := m.epoch
	if currentEpoch == 0 {
		currentEpoch = 1
	}
	if epoch == 0 {
		if cursor != 0 || end != 0 {
			return nil, cursor, currentEpoch, 0, true, fmt.Errorf("sessionlog: invalid initial memory cursor")
		}
		epoch, end = currentEpoch, len(m.events)
	} else if epoch != currentEpoch {
		return nil, cursor, currentEpoch, len(m.events), true, fmt.Errorf("sessionlog: stale memory epoch")
	}
	if cursor < 0 || end < cursor || end > len(m.events) {
		return nil, cursor, epoch, end, true, fmt.Errorf("sessionlog: invalid memory page cursor")
	}
	next = cursor + limit
	if next > end {
		next = end
	}
	events = cloneEvents(m.events[cursor:next])
	return events, next, epoch, end, next == end, nil
}

func cloneEvents(events []Event) []Event {
	out := make([]Event, len(events))
	for i, ev := range events {
		raw, _ := json.Marshal(ev)
		_ = json.Unmarshal(raw, &out[i])
		out[i].Prov = copyRaw(out[i].Prov)
	}
	return out
}

// Reset releases the buffer's current event references.
func (m *Memory) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	for i := range m.events {
		m.events[i] = Event{}
	}
	m.events = nil
	m.epoch++
	if m.epoch == 0 {
		m.epoch = 1
	}
	m.mu.Unlock()
}

// ReadTurnsFromEvents applies the ordinary chat projection to a detached event
// snapshot, including the same meta-agent attribution as ReadTurns.
func ReadTurnsFromEvents(events []Event) []transcript.Turn {
	return turnsFromEvents(events)
}

// LatestUsageFromEvents applies the existing latest-occupancy projection.
func LatestUsageFromEvents(events []Event) (used, size int64) {
	return latestUsageFromEvents(events)
}

// PeekEvents renders the current source segment with the shared event formatter.
func PeekEvents(events []Event, maxLines int) string {
	return peekEvents(events, maxLines, "(no session events yet)")
}
