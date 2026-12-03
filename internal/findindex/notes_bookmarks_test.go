package findindex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/scimux/scimux/internal/notestore"
)

// writeNoteDoc writes a note document the way notestore reads it, with the
// stamps the test controls.
func writeNoteDoc(t *testing.T, dir string, n notestore.Note) {
	t.Helper()
	if !notestore.ValidID(n.ID) {
		t.Fatalf("fixture note id %q is not valid", n.ID)
	}
	if err := os.MkdirAll(filepath.Join(dir, n.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, n.ID, "note.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	noteA = "20260901T120000-a0000000"
	noteB = "20260902T120000-b0000000"
	noteC = "20260903T120000-c0000000"
)

func TestNotesProjectCurrentSectionsWithRelationsAndNoArchive(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	writeNoteDoc(t, dir, notestore.Note{
		ID: noteA, Title: "Outline 00", Created: at0, Edited: at2, Order: 0,
		Sections: []notestore.Section{
			{ID: "s-a1", Title: "Section 1", Body: "poller timeout plan", Order: 0,
				References: []notestore.Reference{{ID: "r1", Source: notestore.Source{UID: uidA, Segment: 1, Record: 2, Node: "poller-timeout"}}}},
			{ID: "s-a2", Title: "Section 2", Body: "unbound follow-up", Order: 1},
		},
	})
	writeNoteDoc(t, dir, notestore.Note{ID: noteC, Title: "Empty outline", Created: at0, Edited: at3, Order: 2})
	writeNoteDoc(t, dir, notestore.Note{ID: noteB, Title: "Retired", Created: at0, Edited: at1, Order: 1,
		Sections: []notestore.Section{{ID: "s-b1", Title: "Old", Body: "retired text"}}})
	if err := notestore.New(dir).Delete(noteB); err != nil {
		t.Fatal(err)
	}

	items := mustProject(t, Input{Notes: notestore.New(dir)})
	notes := ofKind(items, KindNote)
	if len(notes) != 3 {
		t.Fatalf("got %d note items, want 3 (two sections and one empty note): %+v", len(notes), notes)
	}
	s1, s2, empty := notes[0], notes[1], notes[2]

	if s1.Title != "Outline 00" || s1.Heading != "Section 1" || s1.Body != "poller timeout plan" || s1.Time != at2 {
		t.Errorf("section 1 = %+v", s1)
	}
	if s1.Address.NoteID != noteA || s1.Address.SectionID != "s-a1" || s1.ID != "note|"+noteA+"|s-a1" {
		t.Errorf("section 1 address = %+v id %q", s1.Address, s1.ID)
	}
	if len(s1.Relations) != 1 || s1.Relations[0].UID != uidA || s1.Relations[0].Node != "poller-timeout" {
		t.Errorf("section 1 relations = %+v, want the referenced chat", s1.Relations)
	}
	if s1.Chat != (ChatRef{}) {
		t.Errorf("a note never has an owning chat, got %+v", s1.Chat)
	}
	if s2.Heading != "Section 2" || len(s2.Relations) != 0 {
		t.Errorf("unbound section = %+v", s2)
	}
	if empty.Title != "Empty outline" || empty.Address.SectionID != "" || empty.ID != "note|"+noteC+"|" || empty.Time != at3 {
		t.Errorf("empty note = %+v id %q", empty, empty.ID)
	}
	for _, n := range notes {
		if n.Body == "retired text" || n.Title == "Retired" {
			t.Errorf("archived note leaked into the index: %+v", n)
		}
	}
}

func TestNoteStoreThatCannotBeListedIsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Project(Input{Notes: notestore.New(file)}); err == nil {
		t.Fatal("Project over an unlistable notes directory returned no error")
	}
}

func TestBookmarksResolveTheirOwningChatOrKeepTheirFallback(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: poller timeout reply"))
	chat := ChatSource{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}
	items := mustProject(t, Input{
		Chats: []ChatSource{chat},
		Bookmarks: []Bookmark{
			{T: "2026-11-01T08:37:00Z", Text: "Ada: poller timeout reply", Node: "poller-timeout", UID: uidA, Segment: 1, Record: 2},
			{T: "2026-11-01T09:14:00Z", Text: "Ben: source was removed", Node: "chat-gone", UID: "0000000000000000", Segment: 0, Record: 999999},
			{T: "2026-11-01T10:00:00Z", Text: "Chen: legacy bookmark", Node: "poller-timeout"},
			{T: "", Text: "no stamp, not an item"},
			{T: "2026-11-01T08:37:00Z", Text: "Ada: poller timeout reply", Node: "poller-timeout", UID: uidA, Segment: 1, Record: 2},
		},
	})
	bms := ofKind(items, KindBookmark)
	if len(bms) != 3 {
		t.Fatalf("got %d bookmark items, want 3 (empty stamp skipped, duplicate merged): %+v", len(bms), bms)
	}

	resolved, gone, legacy := bms[0], bms[1], bms[2]
	if resolved.Chat.UID != uidA || resolved.Chat.Node != "poller-timeout" {
		t.Errorf("resolved bookmark owner = %+v", resolved.Chat)
	}
	if resolved.Address.SourceUID != uidA || resolved.Address.Segment != 1 || resolved.Address.Record != 2 || resolved.Time != "2026-11-01T08:37:00Z" {
		t.Errorf("resolved bookmark address = %+v time %q", resolved.Address, resolved.Time)
	}
	if resolved.ID != "bookmark|2026-11-01T08:37:00Z|"+uidA+"|1|2" {
		t.Errorf("resolved bookmark id = %q", resolved.ID)
	}
	if gone.Chat != (ChatRef{}) || gone.Body != "Ben: source was removed" || gone.Time != "2026-11-01T09:14:00Z" {
		t.Errorf("bookmark with a gone source = %+v, want no owner and its stored text", gone)
	}
	if legacy.Chat.Node != "poller-timeout" || legacy.Chat.UID != uidA || legacy.Address.SourceUID != "" {
		t.Errorf("legacy bookmark = %+v address %+v, want the live chat by node and no stored source", legacy.Chat, legacy.Address)
	}
}

func TestNoteSectionRelationsAreDistinctAndSkipEmptySources(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	ref := func(id string, src notestore.Source) notestore.Reference {
		return notestore.Reference{ID: id, Source: src}
	}
	writeNoteDoc(t, dir, notestore.Note{
		ID: noteA, Title: "Outline 00", Created: at0, Edited: at2,
		Sections: []notestore.Section{{ID: "s-a1", Title: "Section 1", Body: "relations", References: []notestore.Reference{
			ref("r1", notestore.Source{UID: uidA, Node: "poller-timeout", Segment: 1, Record: 2}),
			ref("r2", notestore.Source{UID: uidA, Node: "poller-timeout", Segment: 1, Record: 3}), // same chat again
			ref("r3", notestore.Source{}), // no source at all
			ref("r4", notestore.Source{UID: uidB, Node: "poller-timeout-2"}),
		}}},
	})
	notes := ofKind(mustProject(t, Input{Notes: notestore.New(dir)}), KindNote)
	if len(notes) != 1 {
		t.Fatalf("got %d note items, want 1", len(notes))
	}
	want := []ChatRef{{Node: "poller-timeout", UID: uidA}, {Node: "poller-timeout-2", UID: uidB}}
	got := notes[0].Relations
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("relations = %+v, want %+v", got, want)
	}
}

func TestBookmarksWithoutAResolvableOwnerStayUnowned(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(), turnEv("user", at1, "Ada: short log"))
	items := mustProject(t, Input{
		Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}},
		Bookmarks: []Bookmark{
			// The chat exists but this address is past its last record.
			{T: "2026-11-01T08:40:00Z", Text: "Ada: past the end", Node: "poller-timeout", UID: uidA, Segment: 9, Record: 9},
			// A legacy bookmark with no node hint at all.
			{T: "2026-11-01T08:41:00Z", Text: "Ben: no hint"},
			// A legacy bookmark naming a node that has no live chat now.
			{T: "2026-11-01T08:42:00Z", Text: "Chen: node gone", Node: "poller-retired"},
		},
	})
	bms := ofKind(items, KindBookmark)
	if len(bms) != 3 {
		t.Fatalf("got %d bookmark items, want 3", len(bms))
	}
	for _, b := range bms {
		if b.Chat != (ChatRef{}) {
			t.Errorf("bookmark %q has owner %+v, want none", b.Body, b.Chat)
		}
		if b.Body == "" {
			t.Errorf("bookmark lost its stored text: %+v", b)
		}
	}
}
