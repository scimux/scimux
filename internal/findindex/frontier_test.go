package findindex

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

// frontierLog is a synthetic log that exercises every owner path: an asset
// owned by the next turn, a dedup reference whose backing comes later, an
// asset owned by the turn before it, a bookmark on an asset, a seam that ends
// a pending owner search, a malformed line and a torn tail.
func frontierLog() []sessionlog.Event {
	return []sessionlog.Event{
		metaEv("poller-timeout", uidA),
		inlineAsset("a-1", "upload.txt", "notes", at0),
		turnEv("user", at1, "Ada: attach the notes"),
		{T: "asset", Time: at1, Asset: &sessionlog.AssetEvent{ID: "a-2", Name: "copy.txt", Storage: "", BackingID: "a-3"}},
		turnEv("assistant", at2, "Agent: got it"),
		inlineAsset("a-3", "backing.txt", "backing bytes", at2),
		seamEv(),
		inlineAsset("a-4", "late.txt", "late", at2),
		turnEv("user", at3, "Ben: poller timeout cause"),
		inlineAsset("a-5", "orphan.txt", "orphan", at3),
		seamEv(),
		turnEv("assistant", at3, "Chen: after the seam"),
	}
}

// frontierMarks are bookmarks on records of frontierLog: an asset with its
// owner in the next turn, a dedup reference with its owner in the following
// turn, a seam-terminated asset, and a record that never resolves.
func frontierMarks() []Bookmark {
	return []Bookmark{
		{T: at1, Text: "Ada: attach the notes", UID: uidA, Segment: 0, Record: 1},
		{T: at2, Text: "Agent: got it", UID: uidA, Segment: 0, Record: 3},
		{T: at3, Text: "orphan", UID: uidA, Segment: 1, Record: 9},
		{T: at3, Text: "missing", UID: uidA, Segment: 7, Record: 99},
	}
}

var frontierSrc = ChatSource{Title: "poller timeout", Node: "poller-timeout", Created: at0}

// upsertInto applies a pass's items to the items already seen: an item with
// the same ID replaces the earlier one, as the index does.
func upsertInto(seen map[string]Item, items []Item) {
	for _, it := range items {
		seen[it.ID] = it
	}
}

// projectWhole is the reference: one pass from the start of the file.
func projectWhole(t *testing.T, path string) map[string]Item {
	t.Helper()
	src := frontierSrc
	src.Path = path
	pass, err := ProjectFrom(src, Frontier{}, frontierMarks())
	if err != nil {
		t.Fatalf("ProjectFrom: %v", err)
	}
	seen := map[string]Item{}
	upsertInto(seen, pass.Items)
	return seen
}

// requireSameItems fails with the first identity whose final item differs.
func requireSameItems(t *testing.T, label string, got, want map[string]Item) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d items, want %d", label, len(got), len(want))
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok {
			t.Fatalf("%s: item %s missing", label, id)
		}
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("%s: item %s = %+v, want %+v", label, id, g, w)
		}
	}
}

// TestProjectFromAnyAppendSequenceGivesTheWholeProjection appends the same
// bytes in two pieces at every split point, and one byte at a time. After each
// pass the items seen so far, upserted by ID, must equal one projection of the
// whole file. A split inside a line is a torn tail the next pass must complete.
func TestProjectFromAnyAppendSequenceGivesTheWholeProjection(t *testing.T) {
	full := writeLog(t, frontierLog()...)
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	appendRaw(t, full, "{\"t\":\"user\",\"text\":\"torn")
	data, _ = os.ReadFile(full)
	want := projectWhole(t, full)
	if len(want) < 10 {
		t.Fatalf("fixture projects %d items, want the whole mix", len(want))
	}

	for cut := 0; cut <= len(data); cut++ {
		path := filepath.Join(t.TempDir(), "log.jsonl")
		if err := os.WriteFile(path, data[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		src := frontierSrc
		src.Path = path
		seen := map[string]Item{}
		first, err := ProjectFrom(src, Frontier{}, frontierMarks())
		if err != nil {
			t.Fatal(err)
		}
		upsertInto(seen, first.Items)
		appendFile(t, path, data[cut:])
		second, err := ProjectFrom(src, first.Next, frontierMarks())
		if err != nil {
			t.Fatal(err)
		}
		upsertInto(seen, second.Items)
		requireSameItems(t, fmt.Sprintf("two-piece split at %d", cut), seen, want)
	}

	path := filepath.Join(t.TempDir(), "log.jsonl")
	src := frontierSrc
	src.Path = path
	seen := map[string]Item{}
	var fr Frontier
	for i := range data {
		appendFile(t, path, data[i:i+1])
		pass, err := ProjectFrom(src, fr, frontierMarks())
		if err != nil {
			t.Fatal(err)
		}
		upsertInto(seen, pass.Items)
		fr = pass.Next
	}
	requireSameItems(t, "one byte at a time", seen, want)
}

// appendFile appends raw bytes to a log that may not exist yet.
func appendFile(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
}

// TestAssetOwnedByTheNextTurnGetsItsContextOnceThatTurnIsAppended: an upload
// is findable before its prompt exists, and gains its source context when the
// prompt that references it is appended.
func TestAssetOwnedByTheNextTurnGetsItsContextOnceThatTurnIsAppended(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), inlineAsset("a-1", "upload.txt", "notes", at0))
	src := frontierSrc
	src.Path = path
	before, err := ProjectFrom(src, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Items) != 1 || before.Items[0].Kind != KindFile || before.Items[0].Context != "" {
		t.Fatalf("before the prompt: items %+v, want one file with no context yet", before.Items)
	}

	appendLog(t, path, turnEv("user", at1, "Ada: attach the notes"))
	after, err := ProjectFrom(src, before.Next, nil)
	if err != nil {
		t.Fatal(err)
	}
	var file *Item
	for i := range after.Items {
		if after.Items[i].Kind == KindFile {
			file = &after.Items[i]
		}
	}
	if file == nil || file.ID != before.Items[0].ID {
		t.Fatalf("after the prompt: no update for %s in %+v", before.Items[0].ID, after.Items)
	}
	if file.Context != "Ada: attach the notes" {
		t.Errorf("context = %q, want the owning prompt's text", file.Context)
	}
	if got, ok := oracle(t, path, 0, 1); !ok || got != file.Context {
		t.Errorf("ReadTurnWindow owner = %q ok=%v, want the same context", got, ok)
	}
}

// TestSeamEndsAPendingOwnerUnresolved: an asset whose segment ends before any
// turn follows it has no owner, exactly as ReadTurnWindow reports it, even when
// a turn follows the seam.
func TestSeamEndsAPendingOwnerUnresolved(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), inlineAsset("a-1", "upload.txt", "notes", at0),
		seamEv(), turnEv("user", at1, "Chen: the next segment"))
	pass, err := ProjectFrom(ChatSource{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}, Frontier{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	files := ofKind(pass.Items, KindFile)
	if len(files) != 1 || files[0].Context != "" {
		t.Fatalf("file items %+v, want one with no owner context", files)
	}
	if _, ok := oracle(t, path, 0, 1); ok {
		t.Error("ReadTurnWindow resolved an owner across the seam")
	}
}

// TestProjectFromReadsEachByteOnce: a whole pass reads the file once, and an
// incremental pass reads only the bytes appended since its frontier.
func TestProjectFromReadsEachByteOnce(t *testing.T) {
	path := writeLog(t, frontierLog()...)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	src := frontierSrc
	src.Path = path
	whole, err := ProjectFrom(src, Frontier{}, frontierMarks())
	if err != nil {
		t.Fatal(err)
	}
	if whole.BytesRead != info.Size() {
		t.Errorf("whole pass read %d bytes, the log is %d", whole.BytesRead, info.Size())
	}

	added := []byte("{\"t\":\"user\",\"text\":\"Ben: one more\"}\n")
	appendFile(t, path, added)
	next, err := ProjectFrom(src, whole.Next, frontierMarks())
	if err != nil {
		t.Fatal(err)
	}
	if next.BytesRead != int64(len(added)) {
		t.Errorf("incremental pass read %d bytes, appended %d", next.BytesRead, len(added))
	}
}

// TestConflictingLogKeepsTheFirstHeaderUID: a log that carries two IDs is
// identified by its first header, as /api/search reports it, not by no ID.
func TestConflictingLogKeepsTheFirstHeaderUID(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: first"), metaEv("poller-timeout", uidB),
		turnEv("assistant", at2, "Agent: second"))
	items := mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}})
	if items[0].ID != "chat|"+uidA {
		t.Fatalf("chat id = %q, want the first header uid", items[0].ID)
	}
	for _, m := range ofKind(items, KindMessage) {
		if m.Chat.UID != uidA || m.Chat.Node != "poller-timeout" {
			t.Errorf("message %s chat = %+v, want the first header uid", m.ID, m.Chat)
		}
	}
}

// TestUnreadableLogIsAnErrorNotAnEmptyLog: a log that exists but cannot be read
// is an error for the pass that reads it; a missing log is simply empty.
func TestUnreadableLogIsAnErrorNotAnEmptyLog(t *testing.T) {
	dir := t.TempDir()
	if _, err := ProjectFrom(ChatSource{Path: dir}, Frontier{}, nil); err == nil {
		t.Error("ProjectFrom on a directory: no error")
	}
	if _, err := Project(Input{Chats: []ChatSource{{Path: dir}}}); err == nil {
		t.Error("Project on a directory: no error")
	}
	pass, err := ProjectFrom(ChatSource{Path: filepath.Join(dir, "absent.jsonl")}, Frontier{}, nil)
	if err != nil || len(pass.Items) != 0 || pass.BytesRead != 0 {
		t.Errorf("missing log: items %d bytes %d err %v, want empty and no error", len(pass.Items), pass.BytesRead, err)
	}
}

// TestBookmarkOwnedByTheFirstChatWithItsUID: two logs carry the same identity
// and both hold the bookmarked record. The first chat in input order owns it.
func TestBookmarkOwnedByTheFirstChatWithItsUID(t *testing.T) {
	body := []sessionlog.Event{metaEv("poller-timeout", uidA), seamEv(), turnEv("user", at1, "Ada: poller timeout reply")}
	first := writeLog(t, body...)
	second := writeLog(t, body...)
	items := mustProject(t, Input{
		Chats: []ChatSource{
			{Path: first, Node: "poller-timeout", Title: "poller timeout", Created: at0},
			{Path: second, Node: "poller-copy", Title: "poller timeout copy", Created: at0},
		},
		Bookmarks: []Bookmark{{T: at2, Text: "Ada: poller timeout reply", UID: uidA, Segment: 1, Record: 2}},
	})
	bms := ofKind(items, KindBookmark)
	if len(bms) != 1 || bms[0].Chat.Node != "poller-timeout" {
		t.Fatalf("bookmark owner = %+v, want the first chat with the uid", bms)
	}
}

// TestBookmarkWithoutAStampIsNeverAnOwnedItem: a bookmark with a UID and no
// stamp is not an item, owned or not.
func TestBookmarkWithoutAStampIsNeverAnOwnedItem(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(), turnEv("user", at1, "Ada: stamped"))
	items := mustProject(t, Input{
		Chats:     []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}},
		Bookmarks: []Bookmark{{T: "", Text: "unstamped", UID: uidA, Segment: 1, Record: 2}},
	})
	if got := ofKind(items, KindBookmark); len(got) != 0 {
		t.Fatalf("unstamped bookmark became items: %+v", got)
	}
	pass, err := ProjectFrom(ChatSource{Path: path}, Frontier{}, bookmarkMarks([]Bookmark{{T: "", UID: uidA, Segment: 1, Record: 2}}))
	if err != nil || len(pass.Items) != 1 || pass.Items[0].Kind != KindMessage {
		t.Fatalf("pass with an unstamped mark: %+v err %v, want the one message only", pass.Items, err)
	}
}

// TestBookmarkIsOwnedOnlyByTheChatWithItsUID: two logs hold a turn at the same
// address. A bookmark that names one UID is owned by that chat, never by the
// other chat that happens to hold the same (segment, record).
func TestBookmarkIsOwnedOnlyByTheChatWithItsUID(t *testing.T) {
	a := writeLog(t, metaEv("poller-timeout", uidA), seamEv(), turnEv("user", at1, "Ada: in chat A"))
	b := writeLog(t, metaEv("poller-copy", uidB), seamEv(), turnEv("user", at1, "Ben: in chat B"))
	items := mustProject(t, Input{
		Chats: []ChatSource{
			{Path: a, Node: "poller-timeout", Title: "poller timeout", Created: at0},
			{Path: b, Node: "poller-copy", Title: "poller copy", Created: at0},
		},
		Bookmarks: []Bookmark{{T: at2, Text: "Ben: in chat B", UID: uidB, Segment: 1, Record: 2}},
	})
	bms := ofKind(items, KindBookmark)
	if len(bms) != 1 || bms[0].Chat.UID != uidB || bms[0].Chat.Node != "poller-copy" {
		t.Fatalf("bookmark owner = %+v, want chat B", bms)
	}
}
