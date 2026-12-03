package team

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Synthetic seats only: Ada, Ben and Chen by fixed fill patterns.
var (
	seatAda  = strings.Repeat("a", 32)
	seatBen  = strings.Repeat("b", 32)
	seatChen = strings.Repeat("c", 32)
)

// encodeCopyLine is the exact bytes the copy writer stores for one record.
func encodeCopyLine(t *testing.T, rec MirrorRecord) []byte {
	t.Helper()
	line, err := marshalCopyLine(copyLine{Seq: rec.Seq, Key: rec.Key, Author: rec.Author, At: rec.At, Body: rec.Body})
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func writeRawCopy(t *testing.T, dir string, id CopyID, log string, raw []byte) {
	t.Helper()
	path, err := copyLogPath(dir, id, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func listedFor(id CopyID) []Subscription {
	return []Subscription{{Server: id.Server, Owner: id.Owner, Chat: id.Chat, Generation: id.Generation}}
}

// drainCursor reads everything the cursor will give and returns the sequence
// numbers, the torn flag and the first error.
func drainCursor(t *testing.T, c *CopyCursor) ([]MirrorRecord, bool, error) {
	t.Helper()
	var got []MirrorRecord
	torn, err := c.Read(func(rec MirrorRecord) error {
		got = append(got, rec)
		return nil
	})
	return got, torn, err
}

func seqsOf(recs []MirrorRecord) []uint64 {
	out := make([]uint64, 0, len(recs))
	for _, rec := range recs {
		out = append(out, rec.Seq)
	}
	return out
}

func TestCopyCursorReadsCompleteLinesAndLeavesATornTailAlone(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, MirrorLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"user","text":"one"}`), copyRec(2, `{"v":1,"t":"user","text":"two"}`)}); err != nil {
		t.Fatal(err)
	}
	complete := readCopyFile(t, dir, id)
	torn := append(append([]byte(nil), complete...), []byte(`{"seq":3,"key":"k-3"`)...)
	writeRawCopy(t, dir, id, MirrorLog, torn)

	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatalf("OpenCopyCursor() error = %v", err)
	}
	got, tornSeen, err := drainCursor(t, c)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if want := []uint64{1, 2}; !equalSeqs(seqsOf(got), want) {
		t.Fatalf("Read() seqs = %v, want %v", seqsOf(got), want)
	}
	if !tornSeen {
		t.Fatal("Read() did not report the torn final line")
	}
	if offset, last := c.Position(); offset != int64(len(complete)) || last != 2 {
		t.Fatalf("Position() = (%d, %d), want (%d, 2)", offset, last, len(complete))
	}
	if !bytes.Equal(readCopyFile(t, dir, id), torn) {
		t.Fatal("a read-only cursor changed the copy file (it must not repair the torn tail)")
	}
}

func TestCopyCursorResumesAfterAnAppend(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, CommentsLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"comment","text":"a","anchor":0}`), copyRec(2, `{"v":1,"t":"comment","text":"b","anchor":0}`)}); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCopyCursor(dir, id, CommentsLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := drainCursor(t, c); !equalSeqs(seqsOf(got), []uint64{1, 2}) {
		t.Fatalf("first read seqs = %v, want [1 2]", seqsOf(got))
	}
	if err := AppendCopy(dir, id, CommentsLog, []MirrorRecord{copyRec(3, `{"v":1,"t":"comment","text":"c","anchor":0}`), copyRec(4, `{"v":1,"t":"comment","text":"d","anchor":0}`)}); err != nil {
		t.Fatal(err)
	}
	got, torn, err := drainCursor(t, c)
	if err != nil || torn {
		t.Fatalf("second read: err = %v, torn = %v", err, torn)
	}
	if !equalSeqs(seqsOf(got), []uint64{3, 4}) {
		t.Fatalf("second read seqs = %v, want [3 4] only", seqsOf(got))
	}
	commentsPath, err := copyLogPath(dir, id, CommentsLog)
	if err != nil {
		t.Fatal(err)
	}
	commentsRaw, err := os.ReadFile(commentsPath)
	if err != nil {
		t.Fatal(err)
	}
	if offset, last := c.Position(); offset != int64(len(commentsRaw)) || last != 4 {
		t.Fatalf("Position() after resume = (%d, %d), want the file end and 4", offset, last)
	}
}

func TestCopyCursorStopsAtARepeatedSeqWithoutRepair(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	var raw []byte
	raw = append(raw, encodeCopyLine(t, copyRec(1, `{"v":1,"t":"user","text":"one"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(2, `{"v":1,"t":"user","text":"two"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(2, `{"v":1,"t":"user","text":"two again"}`))...)
	raw = append(raw, encodeCopyLine(t, copyRec(3, `{"v":1,"t":"user","text":"three"}`))...)
	writeRawCopy(t, dir, id, MirrorLog, raw)

	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := drainCursor(t, c)
	if !errors.Is(err, ErrCopyDamaged) {
		t.Fatalf("Read() error = %v, want ErrCopyDamaged", err)
	}
	if !equalSeqs(seqsOf(got), []uint64{1, 2}) {
		t.Fatalf("Read() delivered seqs %v before the damage, want [1 2]", seqsOf(got))
	}
	if _, last := c.Position(); last != 2 {
		t.Fatalf("Position() last = %d, want 2 (the damaged line is not accepted)", last)
	}
	if !bytes.Equal(readCopyFile(t, dir, id), raw) {
		t.Fatal("a damaged copy was rewritten by the read-only cursor")
	}
}

func TestCopyCursorAbsentLogIsEmptyAndRefusesUnlistedCopies(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatalf("OpenCopyCursor(absent) error = %v", err)
	}
	if got, torn, err := drainCursor(t, c); len(got) != 0 || torn || err != nil {
		t.Fatalf("absent log read = (%d records, torn %v, err %v), want empty", len(got), torn, err)
	}
	if _, err := os.Stat(copyPathOf(dir, id)); !os.IsNotExist(err) {
		t.Fatal("reading an absent copy created it")
	}

	superseded := []Subscription{{Server: id.Server, Owner: id.Owner, Chat: id.Chat, Generation: strings.Repeat("9", 16)}}
	if _, err := OpenCopyCursor(dir, id, MirrorLog, superseded); !errors.Is(err, ErrCopySuperseded) {
		t.Fatalf("OpenCopyCursor(superseded generation) error = %v, want ErrCopySuperseded", err)
	}
	if _, err := OpenCopyCursor(dir, id, MirrorLog, nil); !errors.Is(err, ErrCopyNotListed) {
		t.Fatalf("OpenCopyCursor(no subscription) error = %v, want ErrCopyNotListed", err)
	}
	if _, err := OpenCopyCursor(dir, id, "unknown", listedFor(id)); !errors.Is(err, ErrCopyPath) {
		t.Fatalf("OpenCopyCursor(unknown log) error = %v, want ErrCopyPath", err)
	}
}

func TestCopyFoldClassifiesMirrorRecords(t *testing.T) {
	cases := []struct {
		name string
		body string
		want CopyEntry
		ok   bool
	}{
		{"typed prompt is the owner's words", `{"v":1,"t":"user","time":"2026-11-14T09:30:00Z","text":"poller timeout"}`, CopyEntry{Kind: CopyUser, Text: "poller timeout"}, true},
		{"forwarded AI text is never a typed prompt", `{"v":1,"t":"user","time":"2026-11-14T09:31:00Z","text":"agent said retry","prov":true}`, CopyEntry{Kind: CopyForwarded, Text: "agent said retry"}, true},
		{"agent output names its agent", `{"v":1,"t":"assistant","time":"2026-11-14T09:32:00Z","text":"Try a longer timeout.","agent":"claude"}`, CopyEntry{Kind: CopyAssistant, Text: "Try a longer timeout.", Agent: "claude"}, true},
		{"start is structure, not speech", `{"v":1,"t":"start","scope":"from_now","time":"2026-11-14T09:00:00Z"}`, CopyEntry{}, false},
		{"source is structure, not speech", `{"v":1,"t":"source","time":"2026-11-14T09:33:00Z","reason":"reset"}`, CopyEntry{}, false},
		{"an omitted turn has no text", `{"v":1,"t":"assistant","time":"2026-11-14T09:34:00Z","omitted":"large","agent":"claude"}`, CopyEntry{}, false},
		{"an unknown kind is skipped", `{"v":1,"t":"tool","text":"ls"}`, CopyEntry{}, false},
		{"a future version is skipped", `{"v":2,"t":"user","text":"later"}`, CopyEntry{}, false},
		{"a body that is not an object is skipped", `"user"`, CopyEntry{}, false},
		{"a turn without a version is skipped", `{"t":"user","text":"no version"}`, CopyEntry{}, false},
		{"a turn without a kind is skipped", `{"v":1,"text":"no kind"}`, CopyEntry{}, false},
		{"an empty turn text is skipped", `{"v":1,"t":"user","text":""}`, CopyEntry{}, false},
	}
	f := NewCopyFold()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := copyRec(uint64(i+1), tc.body)
			got, ok := f.Feed(MirrorLog, rec)
			if ok != tc.ok {
				t.Fatalf("Feed() ok = %v, want %v (entry %+v)", ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if got.Kind != tc.want.Kind || got.Text != tc.want.Text || got.Agent != tc.want.Agent || got.Seq != rec.Seq || got.At != rec.At {
				t.Fatalf("Feed() = %+v, want kind %q text %q agent %q", got, tc.want.Kind, tc.want.Text, tc.want.Agent)
			}
		})
	}
}

func TestCopyFoldKeepsOnlyTheCurrentTextOfAnEdit(t *testing.T) {
	ada := seatAda
	records := []MirrorRecord{
		comment(1, ada, `{"v":1,"t":"comment","text":"draft v1","anchor":0}`),
		edit(2, ada, 1, "draft v2"),
		edit(3, seatBen, 1, "Ben rewrites it"), // not the author: ignored
		edit(4, ada, 1, "   "),                 // blank without files: ignored
		reaction(5, seatBen, 1, "👍", true),     // reactions never change text
		edit(6, ada, 1, "draft v3"),
	}
	want := []CopyEntry{
		{Kind: CopyComment, Seq: 1, Author: ada, Text: "draft v1"},
		{Kind: CopyEdit, Seq: 2, Author: ada, Target: 1, Text: "draft v2"},
		{},
		{},
		{},
		{Kind: CopyEdit, Seq: 6, Author: ada, Target: 1, Text: "draft v3"},
	}
	f := NewCopyFold()
	var got []CopyEntry
	for _, rec := range records {
		entry, ok := f.Feed(CommentsLog, rec)
		if !ok {
			entry = CopyEntry{}
		}
		got = append(got, entry)
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Seq != want[i].Seq || got[i].Author != want[i].Author || got[i].Target != want[i].Target || got[i].Text != want[i].Text {
			t.Fatalf("record %d: Feed() = %+v, want %+v", i+1, got[i], want[i])
		}
	}
	// The independent oracle: the team package's own replay agrees on the final text.
	if replay := ReplayEdits(records); replay[1].Text != "draft v3" {
		t.Fatalf("oracle ReplayEdits()[1].Text = %q, want draft v3", replay[1].Text)
	}
}

func TestCopyFoldBlankEditNeedsStoredFiles(t *testing.T) {
	ada := seatAda
	f := NewCopyFold()
	withFiles := comment(1, ada, `{"v":1,"t":"comment","text":"photo","anchor":0,"attachments":[{}],"people_attachments":[{}]}`)
	textOnly := comment(2, ada, `{"v":1,"t":"comment","text":"words","anchor":0}`)
	for _, rec := range []MirrorRecord{withFiles, textOnly} {
		if _, ok := f.Feed(CommentsLog, rec); !ok {
			t.Fatalf("comment %d was not accepted", rec.Seq)
		}
	}
	if entry, ok := f.Feed(CommentsLog, edit(3, ada, 1, "")); !ok || entry.Kind != CopyEdit || entry.Text != "" {
		t.Fatalf("blank edit of a comment with files = %+v, %v; want an accepted blank edit", entry, ok)
	}
	if _, ok := f.Feed(CommentsLog, edit(4, ada, 2, "")); ok {
		t.Fatal("blank edit of a text-only comment was accepted")
	}
}

func equalSeqs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Coverage fill for the cursor's refusal paths (G2-8: named in the ledger).
func TestCopyCursorFindsItsGenerationAmongOtherListings(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	other := []Subscription{
		{Server: id.Server, Owner: id.Owner, Chat: strings.Repeat("e", 16), Generation: id.Generation},
		{Server: id.Server, Owner: id.Owner, Chat: id.Chat, Generation: id.Generation},
	}
	if _, err := OpenCopyCursor(dir, id, MirrorLog, other); err != nil {
		t.Fatalf("a listing with other chats first must still accept the copy: %v", err)
	}
}

func TestCopyCursorRefusesAShrunkCopy(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, MirrorLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"user","text":"one"}`)}); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := drainCursor(t, c); err != nil {
		t.Fatal(err)
	}
	writeRawCopy(t, dir, id, MirrorLog, nil)
	if _, err := c.Read(func(MirrorRecord) error { return nil }); !errors.Is(err, ErrCopyDamaged) {
		t.Fatalf("Read() after the copy shrank = %v, want ErrCopyDamaged", err)
	}
}

func TestCopyCursorReportsOpenStatAndReadFailures(t *testing.T) {
	snapshotCopy(t)
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, MirrorLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"user","text":"one"}`)}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("injected")
	noRead := func(MirrorRecord) error { t.Fatal("no record may be delivered"); return nil }

	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	copyOps.open = func(string, int, os.FileMode) (*os.File, error) { return nil, boom }
	if _, err := c.Read(noRead); !errors.Is(err, boom) {
		t.Fatalf("Read() with an open failure = %v, want the open error", err)
	}

	copyOps.open = func(name string, flag int, perm os.FileMode) (*os.File, error) {
		f, err := os.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		return f, nil
	}
	if _, err := c.Read(noRead); err == nil {
		t.Fatal("Read() on a closed handle (stat failure) returned no error")
	}

	copyOps.open = os.OpenFile
	copyOps.readAt = func(*os.File, []byte, int64) (int, error) { return 0, boom }
	if _, err := c.Read(noRead); !errors.Is(err, boom) {
		t.Fatalf("Read() with a read failure = %v, want the read error", err)
	}
}

func TestCopyCursorAbsentCopyFromAnOpenFailureIsNotAnError(t *testing.T) {
	snapshotCopy(t)
	dir := t.TempDir()
	id := sampleCopyID()
	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	copyOps.open = func(string, int, os.FileMode) (*os.File, error) { return nil, os.ErrNotExist }
	if torn, err := c.Read(func(MirrorRecord) error { return nil }); torn || err != nil {
		t.Fatalf("Read() of an absent copy = (%v, %v), want (false, nil)", torn, err)
	}
}

func TestCopyCursorStopsWhenTheCallbackRefuses(t *testing.T) {
	dir := t.TempDir()
	id := sampleCopyID()
	if err := AppendCopy(dir, id, MirrorLog, []MirrorRecord{copyRec(1, `{"v":1,"t":"user","text":"one"}`), copyRec(2, `{"v":1,"t":"user","text":"two"}`)}); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCopyCursor(dir, id, MirrorLog, listedFor(id))
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	if _, err := c.Read(func(MirrorRecord) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("Read() = %v, want the callback's error", err)
	}
	if offset, last := c.Position(); offset != 0 || last != 0 {
		t.Fatalf("Position() after a refused record = (%d, %d), want (0, 0): the refused record is not consumed", offset, last)
	}
}

func TestCopyFoldRefusesRecordsItCannotPlace(t *testing.T) {
	ada := seatAda
	f := NewCopyFold()
	if _, ok := f.Feed("unknown", copyRec(1, `{"v":1}`)); ok {
		t.Fatal("a record of an unknown log was classified")
	}
	refused := []struct {
		name string
		rec  MirrorRecord
	}{
		{"no sequence number", MirrorRecord{Seq: 0, Author: ada, Body: []byte(`{"v":1,"t":"comment","text":"x","anchor":0}`)}},
		{"no author", MirrorRecord{Seq: 1, Author: "", Body: []byte(`{"v":1,"t":"comment","text":"x","anchor":0}`)}},
		{"no kind", MirrorRecord{Seq: 1, Author: ada, Body: []byte(`{"v":1}`)}},
		{"not an object", MirrorRecord{Seq: 1, Author: ada, Body: []byte(`"comment"`)}},
		{"a comment without text or files", comment(1, ada, `{"v":1,"t":"comment","text":"","anchor":0}`)},
		{"an edit without a target", MirrorRecord{Seq: 2, Key: "e/0000000000000002", Author: ada, Body: []byte(`{"v":1,"t":"edit","text":"x"}`)}},
		{"an edit whose target is malformed", MirrorRecord{Seq: 2, Key: "e/0000000000000002", Author: ada, Body: []byte(`{"v":1,"t":"edit","target":"one","text":"x"}`)}},
		{"an edit of a comment never seen", edit(3, ada, 9, "x")},
	}
	for _, tc := range refused {
		if entry, ok := f.Feed(CommentsLog, tc.rec); ok {
			t.Fatalf("%s: classified as %+v", tc.name, entry)
		}
	}
}

// Each identity field, mismatching on its own, skips the listing (ledger: copy_read.go listedCopy).
func TestCopyCursorMatchesTheWholeIdentity(t *testing.T) {
	id := sampleCopyID()
	dir := t.TempDir()
	mismatches := map[string]Subscription{
		"other server": {Server: strings.Repeat("e", 32), Owner: id.Owner, Chat: id.Chat, Generation: id.Generation},
		"other owner":  {Server: id.Server, Owner: strings.Repeat("e", 32), Chat: id.Chat, Generation: id.Generation},
		"other chat":   {Server: id.Server, Owner: id.Owner, Chat: strings.Repeat("e", 16), Generation: id.Generation},
	}
	for name, sub := range mismatches {
		if _, err := OpenCopyCursor(dir, id, MirrorLog, []Subscription{sub}); !errors.Is(err, ErrCopyNotListed) {
			t.Fatalf("%s: OpenCopyCursor() = %v, want ErrCopyNotListed", name, err)
		}
	}
}

// A clone is independent: an edit applied to the clone does not reach the original (ledger: copy_entry.go Clone).
func TestCopyFoldCloneIsIndependent(t *testing.T) {
	ada := seatAda
	f := NewCopyFold()
	if _, ok := f.Feed(CommentsLog, comment(1, ada, `{"v":1,"t":"comment","text":"first","anchor":0}`)); !ok {
		t.Fatal("comment 1 was not accepted")
	}
	c := f.Clone()
	if _, ok := c.Feed(CommentsLog, edit(2, ada, 1, "second")); !ok {
		t.Fatal("the clone did not accept an edit of its own comment")
	}
	if _, ok := f.Feed(CommentsLog, edit(2, ada, 1, "third")); !ok {
		t.Fatal("the original lost its comment when the clone changed")
	}
	if _, ok := f.Feed(CommentsLog, edit(3, seatBen, 1, "not Ben's")); ok {
		t.Fatal("a clone shares its target map with the original")
	}
}
