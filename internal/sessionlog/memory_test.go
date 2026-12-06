package sessionlog

import (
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
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("memory append created a session file: %v", err)
	}
	got := memory.Events()
	if len(got) != 1 || got[0].T != "user" || got[0].Text != "synthetic private question" {
		t.Fatalf("private memory events = %+v", got)
	}
	got[0].Text = "mutated snapshot"
	if memory.Events()[0].Text != "synthetic private question" {
		t.Fatal("Events returned mutable aliases into the worker buffer")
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
	after, next, err := memory.EventsAfter(1)
	if err != nil || next != 2 || !reflect.DeepEqual(after, events[1:]) {
		t.Fatalf("EventsAfter = %+v, %d, %v", after, next, err)
	}
	if _, _, err := memory.EventsAfter(3); err == nil {
		t.Fatal("cursor beyond end accepted")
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
	if _, err := BindMemoryWriter(path, second); err == nil {
		t.Fatal("conflicting live worker binding succeeded")
	}
	if err := (&Writer{Path: path}).Append(Event{T: "user", Text: "first private"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(first.Events()) != 1 {
		t.Fatalf("bound writer reached disk or missed memory: stat=%v events=%+v", err, first.Events())
	}
	if err := (&Writer{Path: path}).Append(NewClearSource("session-after-clear")); err != nil { t.Fatal(err) }
	if got := first.Events(); len(got) != 1 || got[0].Source == nil || got[0].Source.Reason != "clear" {
		t.Fatalf("bound clear seam did not replace the private page: %+v", got)
	}
	releaseFirst()
	releaseSecond, err := BindMemoryWriter(path, second)
	if err != nil {
		t.Fatal(err)
	}
	releaseFirst() // a stale release must not remove the replacement binding
	if err := (&Writer{Path: path}).Append(Event{T: "assistant", Text: "second private"}); err != nil {
		t.Fatal(err)
	}
	if len(second.Events()) != 1 {
		t.Fatalf("stale release removed the replacement binding: %+v", second.Events())
	}
	releaseSecond()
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
