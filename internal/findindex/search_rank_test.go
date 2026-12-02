package findindex

import (
	"reflect"
	"testing"

	"github.com/scimux/scimux/internal/findquery"
)

// These tests pin the presentation of an answer: tiers (exact title or
// filename, then word or prefix in a title or heading, then body or context),
// recency inside a tier, the stable identity as the last tie-break, evidence
// fields and excerpts, the grouped view and paging. Fixtures are fxItems.

func rowByID(t *testing.T, rows []Row, id string) Row {
	t.Helper()
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row %s in %v", id, orderedIDs(rows))
	return Row{}
}

func TestSearchRanksExactTitleThenWordThenBodyThenRecency(t *testing.T) {
	ix := Build(fxItems())

	exact := ix.Search(findquery.Query{Terms: "poller timeout"}, Options{})
	wantExact := []string{
		"chat|aaaaaaaaaaaaaaaa", "chat|bbbbbbbbbbbbbbbb",
		"file|bbbbbbbbbbbbbbbb|0|4", "message|bbbbbbbbbbbbbbbb|0|3"}
	if !reflect.DeepEqual(orderedIDs(exact.Rows), wantExact) {
		t.Errorf("poller timeout: order %v, want exact titles, then body and context by recency %v",
			orderedIDs(exact.Rows), wantExact)
	}

	word := ix.Search(findquery.Query{Terms: "poll"}, Options{})
	wantWord := []string{
		"chat|aaaaaaaaaaaaaaaa", "chat|bbbbbbbbbbbbbbbb",
		"file|aaaaaaaaaaaaaaaa|0|4", "message|aaaaaaaaaaaaaaaa|0|2",
		"file|bbbbbbbbbbbbbbbb|0|4", "message|bbbbbbbbbbbbbbbb|0|3", "message|bbbbbbbbbbbbbbbb|0|2"}
	if !reflect.DeepEqual(orderedIDs(word.Rows), wantWord) {
		t.Errorf("poll: order %v, want word-start titles, then bodies by recency %v",
			orderedIDs(word.Rows), wantWord)
	}
}

func TestSearchFilenameWordMatchOutranksOlderFilenameByRecency(t *testing.T) {
	res := Build(fxItems()).Search(findquery.Query{Terms: "figwhistle"}, Options{})
	want := []string{"file|aaaaaaaaaaaaaaaa|0|4", "file|bbbbbbbbbbbbbbbb|0|5"}
	if !reflect.DeepEqual(orderedIDs(res.Rows), want) {
		t.Errorf("figwhistle: order %v, want %v (two versions, newest first)", orderedIDs(res.Rows), want)
	}
	for _, r := range res.Rows {
		if r.Field != FieldFilename || r.Excerpt.Match != "figwhistle" {
			t.Errorf("%s: field %q match %q, want filename and the name as written", r.ID, r.Field, r.Excerpt.Match)
		}
	}
}

func TestSearchTiesFallBackToTheStableIdentity(t *testing.T) {
	at := "2026-11-01T08:00:00Z"
	ix := Build([]Item{
		fxMsg(chatA, 0, 9, "user", "Ada: lane sync", at),
		fxMsg(chatA, 0, 8, "user", "Ada: lane check", at),
	})
	res := ix.Search(findquery.Query{Terms: "lane"}, Options{})
	want := []string{"message|aaaaaaaaaaaaaaaa|0|8", "message|aaaaaaaaaaaaaaaa|0|9"}
	if !reflect.DeepEqual(orderedIDs(res.Rows), want) {
		t.Errorf("equal stamp and tier: order %v, want by ID %v", orderedIDs(res.Rows), want)
	}
}

func TestSearchEvidenceNamesTheFieldAndKeepsTheRawExcerpt(t *testing.T) {
	ix := Build(fxItems())
	opt := Options{Before: 100, After: 100}

	retry := ix.Search(findquery.Query{Terms: "retry"}, opt)
	cases := []struct {
		id, field, before, match, after string
	}{
		{"message|aaaaaaaaaaaaaaaa|0|5", FieldText, "Ben: <b>", "retry", "</b> tags stay raw"},
		{"file|aaaaaaaaaaaaaaaa|0|4", FieldSource, "Ada:", "retry", "the poller now"},
		{"note|20260905T090000-aaaaaaaa|20260905T090100-s1", FieldText, "", "retry", "plan for the lane"},
		{"message|aaaaaaaaaaaaaaaa|0|3", FieldText, "Agent:", "Retry", "queued for the lane"},
	}
	for _, c := range cases {
		r := rowByID(t, retry.Rows, c.id)
		got := Excerpt{Before: c.before, Match: c.match, After: c.after}
		if r.Field != c.field || r.Excerpt != got {
			t.Errorf("%s: field %q excerpt %+v, want %q %+v", c.id, r.Field, r.Excerpt, c.field, got)
		}
	}

	title := ix.Search(findquery.Query{Terms: "poller timeout"}, opt)
	if r := rowByID(t, title.Rows, "chat|aaaaaaaaaaaaaaaa"); r.Field != FieldTitle || r.Excerpt.Match != "poller timeout" {
		t.Errorf("chat title: field %q match %q", r.Field, r.Excerpt.Match)
	}
	if r := rowByID(t, title.Rows, "file|bbbbbbbbbbbbbbbb|0|4"); r.Field != FieldSource || r.Title != "notes.csv" {
		t.Errorf("file source row: field %q title %q, want source and its name", r.Field, r.Title)
	}
}

func TestSearchMarksAMessageThatAbsorbedItsBookmark(t *testing.T) {
	ix := Build(fxItems())
	unscoped := ix.Search(findquery.Query{Terms: "retry"}, Options{})
	if r := rowByID(t, unscoped.Rows, "message|aaaaaaaaaaaaaaaa|0|2"); !r.Bookmarked {
		t.Errorf("the message of a merged bookmark is not marked Bookmarked")
	}
	if r := rowByID(t, unscoped.Rows, "message|aaaaaaaaaaaaaaaa|0|3"); r.Bookmarked {
		t.Errorf("a message without a bookmark is marked Bookmarked")
	}

	scoped := ix.Search(fxParse("in:here retry", true), Options{Origin: chatA, HasOrigin: true})
	if r := rowByID(t, scoped.Rows, "message|aaaaaaaaaaaaaaaa|0|2"); r.Bookmarked {
		t.Errorf("a scoped answer keeps the bookmark as its own row, not a merged mark")
	}
}

func TestSearchGroupsThisChatThenOtherChats(t *testing.T) {
	ix := Build(fxItems())
	opt := Options{Origin: chatA, HasOrigin: true, Before: 100, After: 100}
	res := ix.Search(findquery.Query{Terms: "retry"}, opt)

	if len(res.Rows) != 0 {
		t.Errorf("grouped answer also filled the flat rows: %v", orderedIDs(res.Rows))
	}
	if len(res.Sections) != 2 {
		t.Fatalf("sections %+v, want this chat and other chats", res.Sections)
	}
	this, other := res.Sections[0], res.Sections[1]
	if this.Name != SectionThisChat || this.Total != 4 {
		t.Errorf("this chat: name %q total %d, want this_chat with 4 matches", this.Name, this.Total)
	}
	wantThis := []string{"message|aaaaaaaaaaaaaaaa|0|5", "message|aaaaaaaaaaaaaaaa|0|3", "file|aaaaaaaaaaaaaaaa|0|4"}
	if !reflect.DeepEqual(orderedIDs(this.Rows), wantThis) {
		t.Errorf("this chat rows %v, want the three strongest %v", orderedIDs(this.Rows), wantThis)
	}
	wantOther := []string{"message|bbbbbbbbbbbbbbbb|0|2", "note|20260905T090000-aaaaaaaa|20260905T090100-s1", "message|cccccccccccccccc|0|3"}
	if other.Name != SectionOtherChats || other.Total != 3 || !reflect.DeepEqual(orderedIDs(other.Rows), wantOther) {
		t.Errorf("other chats: name %q total %d rows %v, want %v", other.Name, other.Total, orderedIDs(other.Rows), wantOther)
	}

	limited := ix.Search(findquery.Query{Terms: "retry"}, Options{Origin: chatA, HasOrigin: true, Limit: 2})
	if got := limited.Sections[1]; len(got.Rows) != 2 || got.Total != 3 {
		t.Errorf("limit 2: other chats rows %d total %d, want 2 of 3", len(got.Rows), got.Total)
	}
}

func TestSearchOmitsEmptySectionsAndExplicitScopeOverridesGrouping(t *testing.T) {
	ix := Build(fxItems())
	harbor := ix.Search(findquery.Query{Terms: "harbor"}, Options{Origin: chatA, HasOrigin: true})
	if len(harbor.Sections) != 1 || harbor.Sections[0].Name != SectionOtherChats {
		t.Fatalf("empty this-chat section not omitted: %+v", harbor.Sections)
	}
	wantHarbor := []string{"chat|cccccccccccccccc", "message|cccccccccccccccc|0|2"}
	if !reflect.DeepEqual(orderedIDs(harbor.Sections[0].Rows), wantHarbor) {
		t.Errorf("harbor: other chats %v, want %v", orderedIDs(harbor.Sections[0].Rows), wantHarbor)
	}

	scoped := ix.Search(fxParse(`in:"harbor sync" retry`, true), Options{Origin: chatA, HasOrigin: true})
	if len(scoped.Sections) != 0 || !reflect.DeepEqual(orderedIDs(scoped.Rows), []string{"message|cccccccccccccccc|0|3"}) {
		t.Errorf("explicit scope: sections %+v rows %v, want a flat list", scoped.Sections, orderedIDs(scoped.Rows))
	}
}

func TestSearchPagesAndFullListAreBounded(t *testing.T) {
	ix := Build(fxItems())
	want := []string{"message|aaaaaaaaaaaaaaaa|0|5", "message|aaaaaaaaaaaaaaaa|0|3", "file|aaaaaaaaaaaaaaaa|0|4",
		"message|aaaaaaaaaaaaaaaa|0|2", "message|bbbbbbbbbbbbbbbb|0|2",
		"note|20260905T090000-aaaaaaaa|20260905T090100-s1", "message|cccccccccccccccc|0|3"}

	page := ix.Search(findquery.Query{Terms: "retry"}, Options{Limit: 2, Full: true})
	if page.Total != 7 || len(page.Rows) != 2 {
		t.Errorf("limit 2: total %d rows %d, want 7 and 2", page.Total, len(page.Rows))
	}
	if !reflect.DeepEqual(orderedIDs(page.All), want) {
		t.Errorf("full list %v, want every match in rank order %v", orderedIDs(page.All), want)
	}
	for _, r := range page.All {
		if r.Excerpt != (Excerpt{}) {
			t.Errorf("full list row %s carries an excerpt; only page rows do", r.ID)
		}
	}

	unpaged := ix.Search(findquery.Query{Terms: "retry"}, Options{})
	if len(unpaged.Rows) != 7 || unpaged.Total != 7 {
		t.Errorf("no limit: rows %d total %d, want 7 and 7", len(unpaged.Rows), unpaged.Total)
	}
}
