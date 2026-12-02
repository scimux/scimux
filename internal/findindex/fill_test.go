package findindex

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
)

// writeOnly opens path for writing only: its stat works and every read fails.
func writeOnly(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// failingOpen makes openLog return f for path until the test ends.
func failingOpen(t *testing.T, path string, f *os.File) {
	t.Helper()
	prev := openLog
	openLog = func(p string) (*os.File, error) {
		if p == path {
			return f, nil
		}
		return prev(p)
	}
	t.Cleanup(func() { openLog = prev })
}

func TestUnreadableNewLogIsSkippedAndTheAnswerIsPartial(t *testing.T) {
	dir := t.TempDir()
	m := NewMaintainer()
	rep := mustUpdate(t, m, Input{Chats: []ChatSource{{Path: dir, Node: "poller-timeout", Title: "poller timeout", Created: at0}}})
	if !reflect.DeepEqual(rep.Skipped, []string{dir}) || !rep.Published {
		t.Fatalf("unreadable new log: report %+v, want it skipped in a published partial generation", rep)
	}
	if res, _ := m.Search(context.Background(), findquery.Query{Terms: "poller"}, Options{}); !res.Partial {
		t.Error("answer over a skipped new log is not partial")
	}
}

func TestNotesThatCannotBeListedFailTheUpdate(t *testing.T) {
	notAdir := filepath.Join(t.TempDir(), "notes")
	if err := os.WriteFile(notAdir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewMaintainer()
	mustUpdate(t, m, retryInput(t, 2))
	before := m.Current()
	rep, err := m.Update(Input{Chats: retryInput(t, 2).Chats, Notes: notestore.New(notAdir)})
	if err == nil || rep.Published || m.Current() != before {
		t.Fatalf("notes that cannot be listed: report %+v err %v, want an error and no new generation", rep, err)
	}
}

func TestBookmarksWithoutAUIDOrAStampNeverNameALog(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 2)
	mustUpdate(t, m, in)
	in.Bookmarks = []Bookmark{
		{T: at1, Text: "legacy, no uid", Node: "poller-timeout", Segment: 0, Record: 2},
		{T: "", Text: "unstamped", UID: uidA, Segment: 0, Record: 3},
	}
	if rep := mustUpdate(t, m, in); len(rep.Rebuilt) != 0 {
		t.Errorf("bookmarks that name no log rebuilt %v", rep.Rebuilt)
	}
	requireSameAnswer(t, m, in, "after bookmarks that name no log")
}

func TestSearchBeforeAnyUpdateIsEmpty(t *testing.T) {
	m := NewMaintainer()
	res, err := m.Search(context.Background(), findquery.Query{Terms: "retry"}, Options{})
	if err != nil || res.Status != StatusEmpty {
		t.Errorf("empty maintainer: status %s err %v, want %s", res.Status, err, StatusEmpty)
	}
	if m.Current().ID != 0 {
		t.Errorf("no update yet but the current generation is %d", m.Current().ID)
	}
}

func TestAStatErrorIsAnErrorNotAMissingLog(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close() // a closed file opens fine as a handle but cannot stat
	failingOpen(t, path, f)
	if _, err := ProjectFrom(ChatSource{Path: path}, Frontier{}, nil); err == nil {
		t.Error("a log whose stat fails projected without an error")
	}
}

func TestResumedPassStatErrorIsAnError(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), turnEv("user", at1, "Ada: retry"))
	pass, err := ProjectFrom(ChatSource{Path: path}, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := passFrom(f, f, ChatSource{Path: path}, pass.Next, nil); err == nil {
		t.Error("a resumed pass on a closed file returned no error")
	}
}

func TestProjectFromRestartsATruncatedLog(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), turnEv("user", at1, "Ada: retry one"),
		turnEv("user", at2, "Ada: retry two"))
	src := ChatSource{Path: path, Node: "poller-timeout"}
	first, err := ProjectFrom(src, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"t":"user","time":"`+at3+`","text":"Ben: retry short"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pass, err := ProjectFrom(src, first.Next, nil)
	if err != nil || !pass.Rebuilt || len(pass.Items) != 1 || pass.Items[0].Body != "Ben: retry short" {
		t.Fatalf("truncated log: pass %+v err %v, want a rebuild with the one turn left", pass, err)
	}
}

func TestVerificationReadErrorIsAnError(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), turnEv("user", at1, "Ada: retry"))
	src := ChatSource{Path: path}
	first, err := ProjectFrom(src, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendLog(t, path, turnEv("user", at2, "Ben: retry more"))
	failingOpen(t, path, writeOnly(t, path))
	if _, err := ProjectFrom(src, first.Next, nil); err == nil {
		t.Error("a resumed log whose prefix cannot be read projected without an error")
	}
}

func TestReadErrorMidPassIsAnError(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), turnEv("user", at1, "Ada: retry"))
	failingOpen(t, path, writeOnly(t, path))
	if _, err := ProjectFrom(ChatSource{Path: path}, Frontier{}, nil); err == nil {
		t.Error("a pass that cannot read its log returned no error")
	}
}

// failAt reads like the bytes of a file, except that every read starting at or
// after from fails.
type failAt struct {
	data []byte
	from int64
}

func (r failAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= r.from {
		return 0, io.ErrUnexpectedEOF
	}
	return copy(p, r.data[off:]), nil
}

func TestFingerprintReportsAFailedHeadOrTailRead(t *testing.T) {
	data := []byte(strings.Repeat("x", 3*fpWindow))
	if _, _, _, err := fingerprint(failAt{data: data, from: 0}, int64(len(data))); err == nil {
		t.Error("a failed head read is not reported")
	}
	if _, _, _, err := fingerprint(failAt{data: data, from: fpWindow}, int64(len(data))); err == nil {
		t.Error("a failed tail read is not reported")
	}
	if _, _, n, err := fingerprint(failAt{data: data, from: 1 << 30}, 2*fpWindow); err != nil || n != 2*fpWindow {
		t.Errorf("a clean fingerprint read %d bytes, err %v, want %d", n, err, 2*fpWindow)
	}
}

// TestBookmarkedTurnSurvivesAnAppendInItsOwnLog: the bookmark's turn is record 3
// of segment 1 (the seam at record 1 starts the segment), so the bookmark is
// owned by its chat, and the append leaves that owner in place.
func TestBookmarkedTurnSurvivesAnAppendInItsOwnLog(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 4)
	in.Bookmarks = []Bookmark{{T: at3, Text: "kept", UID: uidA, Segment: 1, Record: 3}}
	mustUpdate(t, m, in)
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(40), "Ben: retry after the bookmark"))
	mustUpdate(t, m, in)
	if got := answerIDs(t, m, findquery.Query{Terms: "kept"}); len(got) != 1 {
		t.Errorf("owned bookmark after an append answers %v, want one", got)
	}
	for _, r := range pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Kinds: []findquery.Kind{findquery.KindBookmark}}, o)
	}, Options{}) {
		if r.Chat.UID != uidA {
			t.Errorf("owned bookmark after an append has owner %+v, want its chat", r.Chat)
		}
	}
	requireSameAnswer(t, m, in, "after an append beside an owned bookmark")
}

func TestFileGainsItsSourceContextInPlace(t *testing.T) {
	m := NewMaintainer()
	path := writeLog(t, metaEv("poller-timeout", uidA), inlineAsset("a-1", "upload.txt", "notes", at0))
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	mustUpdate(t, m, in)
	appendLog(t, path, turnEv("user", at1, "Ada: attach the notes"))
	mustUpdate(t, m, in)
	files := pageAll(t, func(o Options) (Result, error) {
		return m.Search(context.Background(), findquery.Query{Kinds: []findquery.Kind{findquery.KindFile}}, o)
	}, Options{})
	if len(files) != 1 || files[0].Kind != KindFile {
		t.Fatalf("file rows %+v, want the one file", files)
	}
	requireSameAnswer(t, m, in, "after the file gained its context")
}

func TestCursorPastTheEndIsEmptyAndMalformedNumbersAreRefused(t *testing.T) {
	ix := Build(bulkItems(3))
	q := findquery.Query{Terms: "retry"}
	past := ix.Search(q, Options{Cursor: encodeCursor(0, "", 100, queryHash(q, Options{}))})
	if past.Status != StatusOK || len(past.Rows) != 0 || past.Next != "" {
		t.Errorf("a cursor past the end: status %s rows %d next %q, want OK, none, no cursor", past.Status, len(past.Rows), past.Next)
	}
	qh := queryHash(q, Options{})
	for name, c := range map[string]string{
		"generation is not a number": "x..0." + qh,
		"negative position":          "0..-1." + qh,
	} {
		if res := ix.Search(q, Options{Cursor: c}); res.Status != StatusBadCursor {
			t.Errorf("%s: status %s, want %s", name, res.Status, StatusBadCursor)
		}
	}
}

func TestCancellationStopsASingleRuneQueryToo(t *testing.T) {
	ix := Build(bulkItems(5))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ix.SearchCtx(ctx, findquery.Query{Terms: "x"}, Options{}); err != context.Canceled {
		t.Errorf("single-rune query under a cancelled context: err %v, want context.Canceled", err)
	}
}

// TestPostPassFingerprintReadErrorIsAnError: the stream reads the log, but the
// fingerprint read that closes the pass fails, which is an error for the pass.
func TestPostPassFingerprintReadErrorIsAnError(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), turnEv("user", at1, "Ada: retry"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := passFrom(f, failAt{data: []byte(""), from: 0}, ChatSource{Path: path}, Frontier{}, nil); err == nil {
		t.Error("a pass whose closing fingerprint cannot be read returned no error")
	}
}

func TestFirstUpdateWithNothingPublishesAnEmptyGeneration(t *testing.T) {
	m := NewMaintainer()
	rep := mustUpdate(t, m, Input{})
	if !rep.Published || rep.Gen != m.Current().ID || m.Current().ID == 0 {
		t.Errorf("first update with no sources: report %+v, current %d; want one published generation", rep, m.Current().ID)
	}
}

func TestMaintainerRefusesAMalformedCursor(t *testing.T) {
	m := NewMaintainer()
	mustUpdate(t, m, retryInput(t, 3))
	res, err := m.Search(context.Background(), findquery.Query{Terms: "retry"}, Options{Cursor: "bogus"})
	if err != nil || res.Status != StatusBadCursor {
		t.Errorf("malformed cursor at the maintainer: status %s err %v, want %s", res.Status, err, StatusBadCursor)
	}
}

func TestCursorsNeedTheirView(t *testing.T) {
	ix := Build(bulkItems(3))
	q := findquery.Query{Terms: "retry"}
	grouped := Options{Origin: chatA, HasOrigin: true}
	gh := queryHash(q, grouped)
	for name, c := range map[string]string{
		"a flat cursor in the grouped view":      encodeCursor(0, "", 1, gh),
		"an unknown section in the grouped view": encodeCursor(0, "bogus_section", 1, gh),
	} {
		o := grouped
		o.Cursor = c
		if res, _ := ix.SearchCtx(context.Background(), q, o); res.Status != StatusBadCursor {
			t.Errorf("%s: status %s, want %s", name, res.Status, StatusBadCursor)
		}
	}
	flat := Options{}
	o := flat
	o.Cursor = encodeCursor(0, SectionThisChat, 1, queryHash(q, flat))
	if res, _ := ix.SearchCtx(context.Background(), q, o); res.Status != StatusBadCursor {
		t.Errorf("a section cursor in the flat view: status %s, want %s", res.Status, StatusBadCursor)
	}
}

// TestTailRewriteIsCaughtWhenTheHeadMatches: the log is longer than the
// fingerprint window, and only its last turn changes (same length). The head
// still matches, so the tail fingerprint must catch the rewrite before the log
// resumes.
func TestTailRewriteIsCaughtWhenTheHeadMatches(t *testing.T) {
	long := strings.Repeat("lane ", 1200) // about 6 KiB per turn
	path := writeLog(t, metaEv("poller-timeout", uidA),
		turnEv("user", at1, "Ada: retry "+long), turnEv("user", at2, "Ben: retry "+long),
		turnEv("user", at3, "Chen: retry TAILMARK"))
	m := NewMaintainer()
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	mustUpdate(t, m, in)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "TAILMARK", "TAILMARX", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	appendLog(t, path, turnEv("user", minuteAt(40), "Ben: retry after the tail rewrite"))
	rep := mustUpdate(t, m, in)
	if !reflect.DeepEqual(rep.Rebuilt, []string{path}) {
		t.Errorf("tail rewrite: rebuilt %v, want the source", rep.Rebuilt)
	}
	requireSameAnswer(t, m, in, "after a tail rewrite and an append")
}

// TestAnUpdateRebuildsOnlyTheChangedLogsSegments: the generation's segments are
// one per log in input order, then the notes-and-bookmarks segment. An append
// to one log builds that log's segment; the other log keeps its own.
func TestAnUpdateRebuildsOnlyTheChangedLogsSegments(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 3)
	other := writeLog(t, metaEv("harbor-sync", uidB), seamEv(), turnEv("user", at1, "Chen: harbor retry"))
	in.Chats = append(in.Chats, ChatSource{Path: other, Node: "harbor-sync", Title: "harbor sync", Created: at0})
	mustUpdate(t, m, in)
	before := m.Current().segs
	appendLog(t, in.Chats[0].Path, turnEv("user", minuteAt(40), "Ben: retry newer"))
	mustUpdate(t, m, in)
	after := m.Current().segs
	if len(before) != 3 || len(after) != 3 {
		t.Fatalf("segments %d then %d, want one per log and the central segment (3)", len(before), len(after))
	}
	if after[0] == before[0] {
		t.Error("the changed log kept its old segment")
	}
	if after[1] != before[1] {
		t.Error("an unchanged log rebuilt its segment")
	}
}

// TestChunkBoundaryAnswersLikeAFreshBuild: a log longer than one chunk (256
// items) keeps answering like a fresh build as it grows past the boundary, and
// a late owner context updates an item in an earlier chunk.
func TestChunkBoundaryAnswersLikeAFreshBuild(t *testing.T) {
	m := NewMaintainer()
	path := writeLog(t, metaEv("poller-timeout", uidA), inlineAsset("a-1", "upload.txt", "notes", at0))
	in := Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}
	mustUpdate(t, m, in)
	for i := 0; i < chunkItems+40; i++ {
		appendLog(t, path, turnEv("user", minuteAt(i+1), fmt.Sprintf("Ada: retry boundary %03d", i)))
		if i%64 == 0 {
			mustUpdate(t, m, in)
		}
	}
	mustUpdate(t, m, in)
	if len(m.logs[path].segs) < 2 {
		t.Fatalf("the log has %d segments, want the boundary crossed", len(m.logs[path].segs))
	}
	requireSameAnswer(t, m, in, "past the chunk boundary")
	// The file's owner context lands in the first chunk, not the last.
	appendLog(t, path, turnEv("user", minuteAt(900), "Ben: attach the notes"))
	mustUpdate(t, m, in)
	requireSameAnswer(t, m, in, "owner context in an earlier chunk")
}
