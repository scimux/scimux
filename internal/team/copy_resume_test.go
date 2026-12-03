package team

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// resumeID is a synthetic copy identity by fixed fill patterns.
var resumeID = CopyID{Server: strings.Repeat("1", 32), Owner: strings.Repeat("2", 32), Chat: strings.Repeat("4", 16), Generation: strings.Repeat("6", 16)}

// resumeMirror is one mirror record by sequence number, from a synthetic seat.
func resumeMirror(seq uint64) MirrorRecord {
	return MirrorRecord{Seq: seq, Key: fmt.Sprintf("m/%d", seq), Author: seatAda, At: "2026-11-14T09:00:00.000Z",
		Body: json.RawMessage(fmt.Sprintf(`{"v":1,"t":"user","text":"poller timeout %d"}`, seq))}
}

func TestCopyLogFileNamesTheLogAndRefusesABadIdentity(t *testing.T) {
	dir := t.TempDir()
	want, err := copyLogPath(dir, resumeID, MirrorLog)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CopyLogFile(dir, resumeID, MirrorLog)
	if err != nil || got != want {
		t.Fatalf("CopyLogFile() = %q, %v; want %q", got, err, want)
	}
	if _, err := CopyLogFile(dir, CopyID{}, MirrorLog); err == nil {
		t.Fatal("CopyLogFile named a log for an empty identity")
	}
}

func TestResumedCursorReadsOnlyWhatFollowsItsPosition(t *testing.T) {
	dir := t.TempDir()
	subs := listedFor(resumeID)
	if err := AppendCopy(dir, resumeID, MirrorLog, []MirrorRecord{resumeMirror(1), resumeMirror(2)}); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCopyCursor(dir, resumeID, MirrorLog, subs)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := drainCursor(t, c); err != nil {
		t.Fatal(err)
	}
	offset, last := c.Position()
	if err := AppendCopy(dir, resumeID, MirrorLog, []MirrorRecord{resumeMirror(3), resumeMirror(4)}); err != nil {
		t.Fatal(err)
	}
	r, err := ResumeCopyCursor(dir, resumeID, MirrorLog, subs, offset, last)
	if err != nil {
		t.Fatalf("ResumeCopyCursor() error %v", err)
	}
	recs, _, err := drainCursor(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := seqsOf(recs); !reflect.DeepEqual(got, []uint64{3, 4}) {
		t.Fatalf("resumed read saw seqs %v, want [3 4]", got)
	}
}

func TestResumedCursorRefusesASupersededCopy(t *testing.T) {
	other := resumeID
	other.Generation = strings.Repeat("7", 16)
	if _, err := ResumeCopyCursor(t.TempDir(), resumeID, MirrorLog, listedFor(other), 0, 0); !errors.Is(err, ErrCopySuperseded) {
		t.Fatalf("ResumeCopyCursor() error = %v, want ErrCopySuperseded", err)
	}
}

func TestCopyFoldTargetsCarryIntoAResumedFold(t *testing.T) {
	f := NewCopyFold()
	for _, rec := range []MirrorRecord{
		comment(1, seatAda, `{"v":1,"t":"comment","text":"draft","anchor":0}`),
		comment(2, seatBen, `{"v":1,"t":"comment","text":"photo","anchor":0,"attachments":[{}],"people_attachments":[{}]}`),
	} {
		if _, ok := f.Feed(CommentsLog, rec); !ok {
			t.Fatalf("comment %d was not accepted", rec.Seq)
		}
	}
	want := []FoldTarget{{Seq: 1, Author: seatAda}, {Seq: 2, Author: seatBen, HasFiles: true}}
	if got := f.Targets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Targets() = %+v, want %+v", got, want)
	}
	g := NewCopyFoldFrom(f.Targets())
	if entry, ok := g.Feed(CommentsLog, edit(3, seatBen, 2, "")); !ok || entry.Kind != CopyEdit {
		t.Fatalf("resumed fold refused a blank edit of a comment with files: %+v, %v", entry, ok)
	}
	if _, ok := g.Feed(CommentsLog, edit(4, seatBen, 1, "x")); ok {
		t.Fatal("resumed fold accepted an edit by someone other than the author")
	}
	if entry, ok := g.Feed(CommentsLog, edit(5, seatAda, 1, "draft v2")); !ok || entry.Text != "draft v2" {
		t.Fatalf("resumed fold refused the author's edit: %+v, %v", entry, ok)
	}
}
