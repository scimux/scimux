package findindex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// swLogs is two chats, A and B, each with one turn that matches retry.
func swLogs(t *testing.T) (Input, string, string) {
	t.Helper()
	a := writeLog(t, metaEv("poller-timeout", uidA), seamEv(), turnEv("user", minuteAt(1), "Ada: retry a1"))
	b := writeLog(t, metaEv("chat-001", uidB), seamEv(), turnEv("user", minuteAt(1), "Ben: retry b1"))
	return Input{Chats: []ChatSource{
		{Path: a, Node: "poller-timeout", Title: "poller timeout", Created: at0},
		{Path: b, Node: "chat-001", Title: "second chat", Created: at0},
	}}, a, b
}

// swHas reports whether the maintainer's current answer to terms has a row.
func swHas(t *testing.T, m *Maintainer, terms string) bool {
	t.Helper()
	return len(answerIDs(t, m, findquery.Query{Terms: terms})) > 0
}

func TestSweepLeavesLogsOutsideDueUnopened(t *testing.T) {
	m := NewMaintainer()
	in, a, b := swLogs(t)
	mustUpdate(t, m, in)
	appendLog(t, a, turnEv("user", minuteAt(5), "Ada: alpha token"))
	appendLog(t, b, turnEv("user", minuteAt(5), "Ben: beta token"))
	rep, err := m.Sweep(in, Sweep{Due: func(p string) bool { return p == a }})
	if err != nil {
		t.Fatal(err)
	}
	rnRequireChecked(t, "sweep of A", rep.Checked, a)
	if !swHas(t, m, "alpha") {
		t.Fatal("the due log's append is not in the answer")
	}
	if swHas(t, m, "beta") {
		t.Fatal("a log outside the sweep was read")
	}
}

func TestSweepDefersADueLogBeyondItsBound(t *testing.T) {
	m := NewMaintainer()
	in, a, _ := swLogs(t)
	mustUpdate(t, m, in)
	appendLog(t, a, turnEv("user", minuteAt(5), strings.Repeat("y", 300<<10)+" boundmarker"))
	rep, err := m.Sweep(in, Sweep{Bound: TopUpBytes})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Deferred) != 1 || rep.Deferred[0] != a || len(rep.Skipped) != 0 {
		t.Fatalf("bounded sweep: deferred %q skipped %q, want the log deferred and nothing skipped", rep.Deferred, rep.Skipped)
	}
	res, err := m.Search(context.Background(), findquery.Query{Terms: "boundmarker"}, Options{Limit: MaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	if res.Partial || len(res.Rows) != 0 {
		t.Fatalf("a deferred log makes the answer partial or shows its bytes: %+v", res)
	}
	mustUpdate(t, m, in)
	if !swHas(t, m, "boundmarker") {
		t.Fatal("an unbounded pass did not read the deferred bytes")
	}
}

func TestSweepVerifyReadsThePrefixOfASameSizeLog(t *testing.T) {
	m := NewMaintainer()
	in, a, _ := swLogs(t)
	mustUpdate(t, m, in)
	rnRewriteSameSize(t, a, "Ada", "Eve", false)
	if _, err := m.Sweep(in, Sweep{}); err != nil {
		t.Fatal(err)
	}
	if swHas(t, m, "eve") {
		t.Fatal("an ordinary sweep read a same-size log")
	}
	if _, err := m.Sweep(in, Sweep{Verify: true}); err != nil {
		t.Fatal(err)
	}
	if !swHas(t, m, "eve") || swHas(t, m, "ada") {
		t.Fatal("a verifying sweep did not re-read the rewritten prefix")
	}
}

func TestSweepVerifyRereadsNotesThroughTheirStatGate(t *testing.T) {
	m := NewMaintainer()
	dir := t.TempDir()
	writeNoteDoc(t, dir, notestore.Note{ID: noteA, Title: "Quay plan", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s1", Title: "Plan", Body: "harbor light"}}})
	in := Input{Notes: notestore.New(dir)}
	mustUpdate(t, m, in)
	rnRewriteSameSize(t, filepath.Join(dir, noteA, "note.json"), "harbor", "marbor", true)
	if _, err := m.Sweep(in, Sweep{}); err != nil {
		t.Fatal(err)
	}
	if swHas(t, m, "marbor") {
		t.Fatal("an ordinary sweep read a note with its size and time unchanged")
	}
	if _, err := m.Sweep(in, Sweep{Verify: true}); err != nil {
		t.Fatal(err)
	}
	if !swHas(t, m, "marbor") {
		t.Fatal("a verifying sweep did not re-read the note")
	}
}

func TestSweepNotDueLogTakesItsCatalogueTitleButIsNotRead(t *testing.T) {
	m := NewMaintainer()
	in, _, b := swLogs(t)
	mustUpdate(t, m, in)
	in.Chats[0].Title = "harbor review"
	appendLog(t, b, turnEv("user", minuteAt(5), "Ben: unread token"))
	rep, err := m.Sweep(in, Sweep{Due: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Checked) != 0 {
		t.Fatalf("a sweep with nothing due examined %q", rep.Checked)
	}
	if !swHas(t, m, "harbor review") {
		t.Fatal("a renamed chat keeps its old title until its log is due")
	}
	if swHas(t, m, "unread") {
		t.Fatal("a log that is not due was read")
	}
}

func TestSweepNewLogWaitsForItsCheck(t *testing.T) {
	m := NewMaintainer()
	in, _, _ := swLogs(t)
	fresh := writeLog(t, metaEv("chat-new", uidA+"f"), seamEv(), turnEv("user", minuteAt(2), "Chen: frontier token"))
	in.Chats = append(in.Chats, ChatSource{Path: fresh, Node: "chat-new", Title: "new chat", Created: at0})
	only := func(p string) bool { return p == in.Chats[0].Path }
	mustUpdate(t, m, Input{Chats: in.Chats[:2]})
	if _, err := m.Sweep(in, Sweep{Due: only}); err != nil {
		t.Fatal(err)
	}
	if swHas(t, m, "frontier") {
		t.Fatal("a log that was never due is in the answer")
	}
	if _, err := m.Sweep(in, Sweep{}); err != nil {
		t.Fatal(err)
	}
	if !swHas(t, m, "frontier") {
		t.Fatal("the new log is not in the answer once it is due")
	}
}

func TestSweepReportsWhichLogsChangedAndWhichWereExamined(t *testing.T) {
	m := NewMaintainer()
	in, _, b := swLogs(t)
	mustUpdate(t, m, in)
	appendLog(t, b, sessionlog.Event{T: "user", Time: minuteAt(4), Text: "Ben: changed"})
	rep, err := m.Sweep(in, Sweep{})
	if err != nil {
		t.Fatal(err)
	}
	rnRequireChecked(t, "examined", rep.Checked, in.Chats[0].Path, in.Chats[1].Path)
	rnRequireChecked(t, "changed", rep.Changed, b)
}

func TestSweepDefersANewLogBeyondItsBound(t *testing.T) {
	m := NewMaintainer()
	in, _, _ := swLogs(t)
	big := writeLog(t, metaEv("chat-big", uidA+"g"), seamEv(), turnEv("user", minuteAt(2), strings.Repeat("z", TopUpBytes+64<<10)+" newborn"))
	in.Chats = append(in.Chats, ChatSource{Path: big, Node: "chat-big", Title: "big chat", Created: at0})
	rep, err := m.Sweep(in, Sweep{Bound: TopUpBytes})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Deferred) != 1 || rep.Deferred[0] != big || len(rep.Skipped) != 0 {
		t.Fatalf("bounded sweep: deferred %q skipped %q, want only the big new log deferred", rep.Deferred, rep.Skipped)
	}
	if swHas(t, m, "newborn") || !swHas(t, m, "retry") {
		t.Fatal("a deferred new log is in the answer, or the examined logs are not")
	}
}

func TestSweepBoundedPassOfAVanishedLogIsNotDeferred(t *testing.T) {
	m := NewMaintainer()
	in, a, _ := swLogs(t)
	mustUpdate(t, m, in)
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	rep, err := m.Sweep(in, Sweep{Bound: TopUpBytes})
	if err != nil || len(rep.Deferred) != 0 || len(rep.Skipped) != 0 {
		t.Fatalf("bounded pass of a vanished log: err %v deferred %q skipped %q", err, rep.Deferred, rep.Skipped)
	}
	if swHas(t, m, "retry a1") {
		t.Fatal("a vanished log is still answered")
	}
}
