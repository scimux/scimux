package sessionlog

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMemoryWriterKeepsEventsOnlyInRAMAndClearDropsPriorPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.jsonl")
	memory := NewMemory()
	writer := &Writer{Path: path, Memory: memory}
	if err := writer.Append(Event{T: "user", Text: "synthetic private question"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Append(Event{T: "tool", Time: "2026-01-02T03:04:05Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("memory append created a session file: %v", err)
	}
	got := memory.Events()
	if len(got) != 2 || got[0].T != "user" || got[0].Text != "synthetic private question" || got[1].Time != "2026-01-02T03:04:05Z" {
		t.Fatalf("private memory events = %+v", got)
	}
	got[0].Text = "mutated snapshot"
	if memory.Events()[0].Text != "synthetic private question" {
		t.Fatal("Events returned mutable aliases into the worker buffer")
	}
	if err := writer.Append(NewSource("synthetic-next-page", "session-next")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Append(NewClearSource("session-after-clear")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Append(Event{T: "assistant", Text: "new page"}); err != nil {
		t.Fatal(err)
	}
	want := []Event{NewClearSource("session-after-clear"), {T: "assistant", Text: "new page"}}
	events := memory.Events()
	if len(events) != len(want) || events[1].Text != want[1].Text || events[0].Source == nil || events[0].Source.Reason != "clear" {
		t.Fatalf("events after clear = %+v, want current page only: %+v", events, want)
	}
	after, cursor, epoch, end, done, err := memory.EventsPage(0, 1, 0, 0)
	after, cursor, epoch, end, done, err = memory.EventsPage(cursor, 1, epoch, end)
	if err != nil || cursor != 2 || !done || !reflect.DeepEqual(after, events[1:]) {
		t.Fatalf("second memory page = %+v, %d, %d, %d, %v, %v", after, cursor, epoch, end, done, err)
	}
	if _, _, _, _, _, err := memory.EventsPage(3, 1, epoch, end); err == nil {
		t.Fatal("cursor beyond end accepted")
	}
	if events, next, _, _, done, err := memory.EventsPage(cursor, 1, epoch, end); err != nil || len(events) != 0 || next != 2 || !done {
		t.Fatalf("cursor at end = %+v, %d, %v, %v", events, next, err, done)
	}
	if _, _, _, _, _, err := memory.EventsPage(-1, 1, epoch, end); err == nil {
		t.Fatal("negative cursor accepted")
	}
	if _, _, _, _, _, err := memory.EventsPage(0, 257, epoch, end); err == nil {
		t.Fatal("page larger than the public bound accepted")
	}
	if _, _, _, _, _, err := memory.EventsPage(0, 1, 0, 1); err == nil {
		t.Fatal("initial cursor with a caller-supplied end accepted")
	}
	if _, _, _, _, _, err := memory.EventsPage(0, 1, epoch, end+1); err == nil {
		t.Fatal("snapshot end beyond current buffer accepted")
	}
}

func TestMemoryHandlesZeroAndWrappedEpochsAndNilCleanupHook(t *testing.T) {
	var nilMemory *Memory
	nilMemory.SetClearHook(func() { t.Fatal("nil memory invoked cleanup") })
	nilMemory.Reset()
	if err := nilMemory.Append(Event{T: "user"}); err == nil {
		t.Fatal("nil memory accepted an event")
	}
	m := &Memory{}
	if _, _, epoch, _, _, err := m.EventsPage(0, 1, 0, 0); err != nil || epoch != 1 {
		t.Fatalf("initial page from zero-value memory epoch=%d err=%v", epoch, err)
	}
	if _, _, _, _, _, err := m.EventsPage(1, 1, 0, 0); err == nil {
		t.Fatal("nonzero cursor accepted for initial zero-value epoch")
	}
	if err := m.Append(Event{T: "assistant", Text: "synthetic zero-epoch recovery"}); err != nil {
		t.Fatal(err)
	}
	if m.epoch != 1 {
		t.Fatalf("append recovered epoch to %d, want 1", m.epoch)
	}
	m.epoch = math.MaxUint64
	m.Reset()
	if m.epoch != 1 || len(m.events) != 0 {
		t.Fatalf("reset wrapped epoch to %d with %d events, want clean epoch 1", m.epoch, len(m.events))
	}
	m.epoch = math.MaxUint64
	if err := m.Append(Event{T: "source", Source: &SourceEvent{Reason: "clear"}}); err != nil {
		t.Fatal(err)
	}
	if m.epoch != 1 {
		t.Fatalf("clear wrapped epoch to %d, want 1", m.epoch)
	}
}

func TestMemoryClearRunsWorkerLocalPairedStateCleanupAfterUnlock(t *testing.T) {
	m := NewMemory()
	called := 0
	m.SetClearHook(func() { called++ })
	if err := m.Append(Event{T: "assistant", Text: "synthetic before"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Append(Event{T: "source", Source: &SourceEvent{Reason: "clear"}}); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("clear cleanup calls = %d, want 1", called)
	}
	if events := m.Events(); len(events) != 1 || events[0].Source == nil || events[0].Source.Reason != "clear" {
		t.Fatalf("events after clear = %#v", events)
	}
}

func TestMemoryPagesUseStableAppendSnapshotAndRejectClearEpochMix(t *testing.T) {
	m := NewMemory()
	for _, text := range []string{"synthetic one", "synthetic two"} {
		if err := m.Append(Event{T: "assistant", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	first, next, epoch, end, done, err := m.EventsPage(0, 1, 0, 0)
	if err != nil || len(first) != 1 || next != 1 || epoch == 0 || end != 2 || done {
		t.Fatalf("first page = %#v %d %d %d %v %v", first, next, epoch, end, done, err)
	}
	if err := m.Append(Event{T: "assistant", Text: "synthetic appended after snapshot"}); err != nil {
		t.Fatal(err)
	}
	second, next, pageEpoch, pageEnd, done, err := m.EventsPage(next, 1, epoch, end)
	if err != nil || len(second) != 1 || second[0].Text != "synthetic two" || next != 2 || pageEpoch != epoch || pageEnd != end || !done {
		t.Fatalf("second page included post-snapshot data: %#v %d %d %d %v %v", second, next, pageEpoch, pageEnd, done, err)
	}
	first, next, epoch, end, done, err = m.EventsPage(0, 1, 0, 0)
	if err != nil || done {
		t.Fatalf("fresh snapshot = %#v %d %d %d %v %v", first, next, epoch, end, done, err)
	}
	if err := m.Append(Event{T: "source", Source: &SourceEvent{Reason: "clear"}}); err != nil {
		t.Fatal(err)
	}
	// Restore the previous snapshot length. The stale page must fail because
	// its epoch changed, even though its cursor and end fit the refilled page.
	for _, text := range []string{"synthetic refill one", "synthetic refill two"} {
		if err := m.Append(Event{T: "assistant", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, _, _, err := m.EventsPage(next, 1, epoch, end); err == nil {
		t.Fatal("equal-length refilled page accepted a stale snapshot epoch")
	}
	if _, _, _, _, _, err := m.EventsPage(0, 0, 0, 0); err == nil {
		t.Fatal("zero-size page was accepted")
	}
}

func TestMemoryResetDropsEventsAndMemoryWriterWithoutBufferFails(t *testing.T) {
	memory := NewMemory()
	if err := memory.Append(Event{T: "assistant", Text: "synthetic answer"}); err != nil {
		t.Fatal(err)
	}
	memory.Reset()
	if got := memory.Events(); len(got) != 0 {
		t.Fatalf("events after reset = %+v", got)
	}
	if err := (&Writer{}).Append(Event{T: "user", Text: "not stored"}); err == nil {
		t.Fatal("writer without disk or memory destination succeeded")
	}
	var nilWriter *Writer
	if err := nilWriter.Append(Event{T: "user"}); err == nil {
		t.Fatal("nil writer succeeded")
	}
	var nilMemory *Memory
	if _, _, _, _, _, err := nilMemory.EventsPage(0, 1, 0, 0); err == nil {
		t.Fatal("nil memory accepted a page cursor")
	}
}

func TestBoundPathWriterUsesOnlyTheCurrentWorkerMemory(t *testing.T) {
	if _, err := BindMemoryWriter("", NewMemory()); err == nil {
		t.Fatal("empty path binding succeeded")
	}
	if _, err := BindMemoryWriter("ignored", nil); err == nil {
		t.Fatal("nil buffer binding succeeded")
	}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	first, second := NewMemory(), NewMemory()
	releaseFirst, err := BindMemoryWriter(path, first)
	if err != nil {
		t.Fatal(err)
	}
	if got := BoundMemoryWriter(path); got != first {
		t.Fatalf("bound memory lookup = %p, want current worker buffer %p", got, first)
	}
	releaseSame, err := BindMemoryWriter(path, first)
	if err != nil || BoundMemoryWriter(path) != first {
		t.Fatalf("same-owner rebinding = %p, %v; want idempotent binding to %p", BoundMemoryWriter(path), err, first)
	}
	if _, err := BindMemoryWriter(path, second); err == nil {
		t.Fatal("conflicting live worker binding succeeded")
	}
	if err := (&Writer{Path: path}).Append(Event{T: "user", Text: "first private"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(first.Events()) != 1 {
		t.Fatalf("bound writer reached disk or missed memory: stat=%v events=%+v", err, first.Events())
	}
	if err := (&Writer{Path: path}).Append(NewClearSource("session-after-clear")); err != nil {
		t.Fatal(err)
	}
	if got := first.Events(); len(got) != 1 || got[0].Source == nil || got[0].Source.Reason != "clear" {
		t.Fatalf("bound clear seam did not replace the private page: %+v", got)
	}
	releaseFirst()
	releaseSecond, err := BindMemoryWriter(path, second)
	if err != nil {
		t.Fatal(err)
	}
	releaseFirst() // a stale release must not remove the replacement binding
	releaseSame()  // nor may an older same-owner release remove its replacement
	if BoundMemoryWriter(path) != second {
		t.Fatal("stale release removed the replacement memory owner")
	}
	if err := (&Writer{Path: path}).Append(Event{T: "assistant", Text: "second private"}); err != nil {
		t.Fatal(err)
	}
	if len(second.Events()) != 1 {
		t.Fatalf("stale release removed the replacement binding: %+v", second.Events())
	}
	releaseSecond()
	if got := BoundMemoryWriter(path); got != nil {
		t.Fatalf("released path retained memory owner %p", got)
	}
	if err := (&Writer{Path: path}).Append(Event{T: "user", Text: "durable after release"}); err != nil {
		t.Fatal(err)
	}
	if len(ReadEvents(path)) != 1 || len(second.Events()) != 1 {
		t.Fatalf("released path writer did not return to disk: disk=%+v memory=%+v", ReadEvents(path), second.Events())
	}
	if memoryWriterFor("") != nil {
		t.Fatal("empty path resolved a memory writer")
	}
}

func TestMemoryAppendKeepsNonClearSourceOnCurrentPage(t *testing.T) {
	m := NewMemory()
	if err := m.Append(Event{T: "assistant", Text: "synthetic answer without source"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Append(Event{T: "source", Text: "synthetic source without source metadata"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Append(Event{T: "source", Source: &SourceEvent{Reason: "synthetic-relink"}}); err != nil {
		t.Fatal(err)
	}
	events := m.Events()
	if len(events) != 3 || events[0].Source != nil || events[0].Text != "synthetic answer without source" || events[1].T != "source" || events[1].Source != nil || events[2].Source == nil || events[2].Source.Reason != "synthetic-relink" {
		t.Fatalf("non-clear source event = %+v", events)
	}
}

func TestMemoryProjectionsReuseSavedHistoryViews(t *testing.T) {
	events := []Event{
		{T: "meta"},
		{T: "meta", Meta: &MetaEvent{Agent: "claude"}},
		{T: "user", Text: "  question  "},
		{T: "assistant", Text: "   "},
		{T: "assistant", Text: "answer"},
		{T: "usage"},
		{T: "usage", Usage: &UsageEvent{Used: 9, Size: 100}},
		{T: "usage", Usage: &UsageEvent{Used: 0, Size: 0}},
		{T: "source", Source: &SourceEvent{Path: "synthetic-session"}},
		{T: "assistant", Text: "latest"},
	}
	turns := ReadTurnsFromEvents(events)
	if len(turns) != 3 || turns[1].Agent != "claude" || turns[2].Text != "latest" {
		t.Fatalf("turn projection = %+v", turns)
	}
	if used, size := LatestUsageFromEvents(events); used != 9 || size != 100 {
		t.Fatalf("latest usage = %d/%d", used, size)
	}
	peek := PeekEvents(events, 2)
	if peek != "— source synthetic-session\n« latest" {
		t.Fatalf("peek projection = %q", peek)
	}
	if PeekEvents(nil, -1) != "(no session events yet)" || PeekEvents([]Event{{T: "user", Text: "x"}}, 0) != "(no session events yet)" {
		t.Fatal("empty and zero-line projections must use the existing empty marker")
	}
	if err := NewMemory().Append(Event{T: "user", Prov: json.RawMessage("not-json")}); err == nil {
		t.Fatal("invalid event JSON was accepted")
	}
	var nilMemory *Memory
	if err := nilMemory.Append(Event{T: "user"}); err == nil || nilMemory.Events() != nil {
		t.Fatal("nil memory accepted an append or returned events")
	}
	nilMemory.Reset()
}
