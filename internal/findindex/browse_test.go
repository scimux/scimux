package findindex

import (
	"fmt"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
)

// U-2 (browse): with no search terms the This chat section lists every row of
// the origin chat, newest first, paged at the page size, with no three-row
// limit. The three-row rule is for text terms only.
func TestBrowseThisChatListsEveryOriginRow(t *testing.T) {
	var items []Item
	for i := 0; i < 6; i++ {
		items = append(items, fxMsg(chatA, 0, i+2, "user", fmt.Sprintf("browse line %d", i), minuteAt(i+1)))
	}
	for i := 0; i < 2; i++ {
		items = append(items, fxMsg(chatC, 0, i+2, "user", fmt.Sprintf("other line %d", i), minuteAt(i+1)))
	}
	ix := Build(items)
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindMessage}}
	res := ix.Search(q, Options{Origin: chatA, HasOrigin: true})
	if len(res.Sections) != 2 {
		t.Fatalf("sections %+v, want This chat and Other chats", res.Sections)
	}
	this, other := res.Sections[0], res.Sections[1]
	if this.Name != SectionThisChat || this.Total != 6 || len(this.Rows) != 6 || this.Next != "" {
		t.Errorf("this chat browse: total %d rows %d next %q, want all 6 rows and no cursor", this.Total, len(this.Rows), this.Next)
	}
	if other.Name != SectionOtherChats || len(other.Rows) != 2 {
		t.Errorf("other chats browse: %+v, want its 2 rows", other)
	}
}

// The chat table of a published generation names each log by its path, its
// identity and its title; a runner that has published nothing names no chats.
func TestChatTableNamesEachPublishedLog(t *testing.T) {
	m := NewMaintainer()
	in := retryInput(t, 2)
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	chats := m.Current().Chats()
	if len(chats) != 1 || chats[0].Path != in.Chats[0].Path || chats[0].Title != "poller timeout" ||
		chats[0].Ref.Node != "poller-timeout" {
		t.Errorf("chat table %+v, want the one live chat of the input", chats)
	}
	if got := NewRunner(Sources{}).Chats(); len(got) != 0 {
		t.Errorf("a runner that has published nothing names %+v, want no chats", got)
	}
}

// A bare browse row shows its opening text within the excerpt window. A window
// wider than the text shows all of it; a narrower one cuts it (branch pin for
// browseHead: the window is not the limit when it exceeds the text).
func TestBrowseRowShowsTheWholeTextWhenTheWindowIsWider(t *testing.T) {
	ix := Build([]Item{fxMsg(chatA, 0, 2, "user", "browse line 0", minuteAt(1))})
	q := findquery.Query{Kinds: []findquery.Kind{findquery.KindMessage}}
	wide := ix.Search(q, Options{Origin: chatA, HasOrigin: true, Before: 500, After: 500})
	if got := wide.Sections[0].Rows[0].Excerpt.Before; got != "browse line 0" {
		t.Errorf("wide window shows %q, want the whole text", got)
	}
	narrow := ix.Search(q, Options{Origin: chatA, HasOrigin: true, Before: 6, After: 0})
	if got := narrow.Sections[0].Rows[0].Excerpt.Before; got != "browse" {
		t.Errorf("narrow window shows %q, want the first 6 runes", got)
	}
}
