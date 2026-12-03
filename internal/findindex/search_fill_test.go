package findindex

import (
	"reflect"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findquery"
)

// Coverage fill after the green commit (DECISIONS G2-8): the heading tier, the
// word-start rule after a space and in a title with a mid-word first occurrence,
// and a file name with no recognised format. Each outcome of the new branches is
// named in g4a-branch-ledger.txt.

func TestSearchHeadingWordStartIsTierOneAndMidWordIsBody(t *testing.T) {
	ix := Build(fxItems())

	word := ix.Search(findquery.Query{Terms: "section"}, Options{Before: 10, After: 10})
	for id, after := range map[string]string{
		"note|20260905T090000-aaaaaaaa|20260905T090100-s1": "1",
		"note|20260905T090000-aaaaaaaa|20260905T090200-s2": "2",
	} {
		r := rowByID(t, word.Rows, id)
		if want := (Excerpt{Match: "Section", After: " " + after}); r.Tier != 1 || r.Field != FieldText || r.Excerpt != want {
			t.Errorf("%s: tier %d field %q excerpt %+v, want tier 1 text %+v", id, r.Tier, r.Field, r.Excerpt, want)
		}
	}

	mid := ix.Search(findquery.Query{Terms: "ection"}, Options{})
	if r := rowByID(t, mid.Rows, "note|20260905T090000-aaaaaaaa|20260905T090100-s1"); r.Tier != 2 || r.Field != FieldText {
		t.Errorf("mid-word heading match: tier %d field %q, want tier 2 text", r.Tier, r.Field)
	}
}

func TestSearchWordStartAfterSpaceAndAfterAMidWordOccurrence(t *testing.T) {
	ix := Build(fxItems())
	timeout := ix.Search(findquery.Query{Terms: "timeout"}, Options{})
	for _, id := range []string{"chat|aaaaaaaaaaaaaaaa", "chat|bbbbbbbbbbbbbbbb"} {
		if r := rowByID(t, timeout.Rows, id); r.Tier != 1 || r.Field != FieldTitle {
			t.Errorf("%s: tier %d field %q, want a tier-1 title word match", id, r.Tier, r.Field)
		}
	}

	at := "2026-11-01T08:00:00Z"
	res := Build([]Item{
		fxChat(chatA, "xretry retry", at),
		fxChat(chatB, "xretry", at),
	}).Search(findquery.Query{Terms: "retry"}, Options{})
	if r := rowByID(t, res.Rows, "chat|aaaaaaaaaaaaaaaa"); r.Tier != 1 {
		t.Errorf("a later word start in a title: tier %d, want 1", r.Tier)
	}
	if r := rowByID(t, res.Rows, "chat|bbbbbbbbbbbbbbbb"); r.Tier != 2 {
		t.Errorf("a mid-word-only title: tier %d, want 2", r.Tier)
	}

	// A one-rune term that is the title's last rune, mid-word, leaves no room
	// for another occurrence: the scan ends with no word start.
	last := Build([]Item{fxChat(chatA, "ax", at)}).Search(findquery.Query{Terms: "x"}, Options{})
	if r := rowByID(t, last.Rows, "chat|aaaaaaaaaaaaaaaa"); r.Tier != 2 {
		t.Errorf("a final mid-word rune: tier %d, want 2", r.Tier)
	}
}

func TestFormatOfAPlainNameIsNoFormat(t *testing.T) {
	for _, name := range []string{"ledger.txt", "README", "notes.tar.gz"} {
		if got := formatOf(name); got != "" {
			t.Errorf("formatOf(%q) = %q, want no format", name, got)
		}
	}
}

func TestSearchBestFieldKeepsTheEarlierOfEqualOrWorseTiers(t *testing.T) {
	at := "2026-11-01T08:00:00Z"
	ix := Build([]Item{
		fxSection("20261201T000000-cccccccc", "20261201T000100-s1", "Outline", "lane tidy", "the lane", at),
	})
	res := ix.Search(findquery.Query{Terms: "lane"}, Options{Before: 10, After: 10})
	r := rowByID(t, res.Rows, "note|20261201T000000-cccccccc|20261201T000100-s1")
	if r.Tier != 1 || r.Field != FieldText || r.Excerpt != (Excerpt{Match: "lane", After: " tidy"}) {
		t.Errorf("heading and body both match: tier %d field %q excerpt %+v, want the tier-1 heading", r.Tier, r.Field, r.Excerpt)
	}
}

func TestSearchGroupedWithoutOtherChatsOmitsThatSection(t *testing.T) {
	res := Build(fxItems()).Search(findquery.Query{Terms: "tags"},
		Options{Origin: chatA, HasOrigin: true})
	if len(res.Sections) != 1 || res.Sections[0].Name != SectionThisChat || res.Sections[0].Total != 1 {
		t.Errorf("only this chat matches: sections %+v, want the this_chat section alone", res.Sections)
	}
}

func TestSearchBookmarkWithoutASourceIsNeverMerged(t *testing.T) {
	at := "2026-11-01T08:00:00Z"
	ix := Build([]Item{
		fxBookmark(at, "lane note", ChatRef{}, "", 0, 0),
		fxBookmark("2026-11-02T08:00:00Z", "lane note", ChatRef{}, "", 0, 1),
	})
	res := ix.Search(findquery.Query{Terms: "lane"}, Options{})
	if res.Total != 2 || len(res.Rows) != 2 {
		t.Errorf("two bookmarks with no source: total %d rows %d, want 2 each (nothing to merge with)", res.Total, len(res.Rows))
	}
}

func TestSearchDigitBeforeATermContinuesAWord(t *testing.T) {
	res := Build([]Item{fxChat(chatA, "a1retry", "2026-11-01T08:00:00Z")}).
		Search(findquery.Query{Terms: "retry"}, Options{})
	if r := rowByID(t, res.Rows, "chat|aaaaaaaaaaaaaaaa"); r.Tier != 2 {
		t.Errorf("a digit before the term: tier %d, want 2 (the word continues)", r.Tier)
	}
}

func TestSearchScopeAloneBrowsesTheChat(t *testing.T) {
	res := Build(fxItems()).Search(fxParse("in:here", true), Options{Origin: chatA, HasOrigin: true})
	if res.Status != StatusOK || len(res.Rows) == 0 {
		t.Fatalf("in:here alone: status %q rows %d, want the chat's items", res.Status, len(res.Rows))
	}
	for _, r := range res.Rows {
		if r.Field != "" {
			t.Errorf("%s: a browse row names no field, got %q", r.ID, r.Field)
		}
	}
}

func TestSearchFormatOrStampAloneBrowses(t *testing.T) {
	ix := Build(fxItems())
	byFormat := ix.Search(findquery.Query{Formats: []findquery.Format{findquery.FormatPDF}}, Options{})
	if got := orderedIDs(byFormat.Rows); len(got) != 1 || got[0] != "file|cccccccccccccccc|0|4" {
		t.Errorf("format alone: rows %v, want the pdf only", got)
	}
	byStamp := ix.Search(findquery.Query{From: findquery.Bound{Set: true,
		Time: fxNow.AddDate(0, -3, 0)}}, Options{})
	if byStamp.Total == 0 || byStamp.Total == len(fxItems()) {
		t.Errorf("from alone: total %d, want the items on or after the bound (and not all)", byStamp.Total)
	}
}

func TestSearchLimitLargerThanTheAnswerKeepsEveryRow(t *testing.T) {
	res := Build(fxItems()).Search(findquery.Query{Terms: "retry"}, Options{Limit: 50})
	if len(res.Rows) != 7 || res.Total != 7 {
		t.Errorf("limit 50: rows %d total %d, want all 7", len(res.Rows), res.Total)
	}
}

func TestSearchUndatedItemsKeepTheIDOrder(t *testing.T) {
	res := Build([]Item{
		fxMsg(chatA, 0, 9, "user", "Ada: lane sync", ""),
		fxMsg(chatA, 0, 8, "user", "Ada: lane check", ""),
	}).Search(findquery.Query{Terms: "lane"}, Options{})
	want := []string{"message|aaaaaaaaaaaaaaaa|0|8", "message|aaaaaaaaaaaaaaaa|0|9"}
	if !reflect.DeepEqual(orderedIDs(res.Rows), want) {
		t.Errorf("two undated items: order %v, want by ID %v", orderedIDs(res.Rows), want)
	}
}

func TestSearchCandidatesPickTheRarestTrigram(t *testing.T) {
	// 100 items hold "aaabbb"; one also holds "ccc". For "bbbccc" the rarest
	// trigram comes after the first; for "aaabbb" every trigram ties, so the
	// first one is kept.
	var items []Item
	for i := 0; i < 100; i++ {
		items = append(items, fxMsg(chatA, 0, 100+i, "user", "aaabbb", "2026-11-01T08:00:00Z"))
	}
	items = append(items, fxMsg(chatA, 0, 1, "user", "aaabbbccc", "2026-11-01T08:00:00Z"))
	ix := Build(items)
	if list, all := ix.candidates("bbbccc"); all || len(list) != 1 {
		t.Errorf("bbbccc: %d candidates (all %v), want the rare trigram's single posting", len(list), all)
	}
	if list, all := ix.candidates("aaabbb"); all || len(list) != 101 {
		t.Errorf("aaabbb: %d candidates (all %v), want the 101 items of a tied trigram", len(list), all)
	}
}

func TestSearchUntilAloneBrowsesTheItemsBeforeTheBound(t *testing.T) {
	bound := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	res := Build(fxItems()).Search(findquery.Query{Until: findquery.Bound{Set: true, Time: bound}}, Options{})
	if res.Status != StatusOK || res.Total == 0 || res.Total == len(fxItems()) {
		t.Fatalf("until alone: status %q total %d, want the items before the bound (and not all)", res.Status, res.Total)
	}
	for _, r := range res.Rows {
		at, err := time.Parse(time.RFC3339, r.Time)
		if err != nil || !at.Before(bound) {
			t.Errorf("%s at %q is not before the bound", r.ID, r.Time)
		}
	}
}
