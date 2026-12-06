package sessionlog

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/scimux/scimux/internal/transcript"
)

// Memory is an append-only session-event buffer owned by one live worker.
// It intentionally has no serialization or replay path: when the worker exits,
// the buffer goes away with it.
type Memory struct {
	mu     sync.RWMutex
	events []Event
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
func NewMemory() *Memory { return &Memory{} }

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
	m.mu.Lock()
	if copy.T == "source" && copy.Source != nil && copy.Source.Reason == "clear" {
		for i := range m.events {
			m.events[i] = Event{}
		}
		m.events = nil
	}
	m.events = append(m.events, copy)
	m.mu.Unlock()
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
	m.mu.Unlock()
}

// ReadTurnsFromEvents applies the ordinary chat projection to a detached event
// snapshot, including the same meta-agent attribution as ReadTurns.
func ReadTurnsFromEvents(events []Event) []transcript.Turn {
	turns := make([]transcript.Turn, 0, len(events))
	agent := ""
	for _, ev := range events {
		if ev.T == "meta" && ev.Meta != nil && ev.Meta.Agent != "" {
			agent = ev.Meta.Agent
		}
		if (ev.T == "user" || ev.T == "assistant") && strings.TrimSpace(ev.Text) != "" {
			turns = append(turns, chatTurn(ev, "", agent, 0, 0))
		}
	}
	return turns
}

// LatestUsageFromEvents applies the existing latest-occupancy projection.
func LatestUsageFromEvents(events []Event) (used, size int64) {
	for _, ev := range events {
		if ev.T != "usage" || ev.Usage == nil {
			continue
		}
		if ev.Usage.Used > 0 {
			used = int64(ev.Usage.Used)
		}
		if ev.Usage.Size > 0 {
			size = int64(ev.Usage.Size)
		}
	}
	return used, size
}

// PeekEvents renders the current source segment with the shared event formatter.
func PeekEvents(events []Event, maxLines int) string {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].T == "source" {
			events = events[i:]
			break
		}
	}
	lines := make([]string, 0, len(events))
	for _, ev := range events {
		lines = append(lines, formatEvent(ev))
	}
	if maxLines >= 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	if len(lines) == 0 {
		return "(no session events yet)"
	}
	return strings.Join(lines, "\n")
}
