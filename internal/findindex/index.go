package findindex

import (
	"path"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/scimux/scimux/internal/findquery"
)

// Index is one immutable snapshot of projected items, built once by Build and
// only read by Search. Postings map a lowered rune trigram (or bigram, for
// two-rune terms) to the items that contain it, in item order, once per item.
// A query takes the shortest posting of its terms and verifies each candidate
// by substring, so no match is missed and no answer is approximate.
type Index struct {
	entries  []entry
	trigrams map[uint64][]int32
	bigrams  map[uint64][]int32
	chatKeys map[string]bool
}

// entry is one item with what a query reads: its lowered fields, the parsed
// stamp, the owning chat's key, the notes' relation keys and the recency rank.
type entry struct {
	item   Item
	fields [4]string // lowered Title, Heading, Body, Context
	ts     time.Time
	hasTS  bool
	ord    int32 // recency rank: 0 is the newest; ties fall back to the ID
	owner  string
	rel    []string
	format findquery.Format
}

// Build indexes items into a new snapshot. The input is not retained.
func Build(items []Item) *Index {
	ix := &Index{
		entries:  make([]entry, len(items)),
		trigrams: map[uint64][]int32{},
		bigrams:  map[uint64][]int32{},
		chatKeys: map[string]bool{},
	}
	for i, it := range items {
		ix.entries[i] = newEntry(it)
		if it.Kind == KindChat {
			ix.chatKeys[ix.entries[i].owner] = true
		}
	}
	ix.rank()
	for i := range ix.entries {
		ix.post(int32(i))
	}
	return ix
}

// newEntry lowers the item's fields and reads its stamp and owners.
func newEntry(it Item) entry {
	e := entry{item: it, fields: [4]string{lowerString(it.Title), lowerString(it.Heading),
		lowerString(it.Body), lowerString(it.Context)}}
	if ts, err := time.Parse(time.RFC3339Nano, it.Time); err == nil {
		e.ts, e.hasTS = ts, true
	}
	if it.Chat != (ChatRef{}) {
		e.owner = it.Chat.Key()
	}
	for _, r := range it.Relations {
		e.rel = append(e.rel, r.Key())
	}
	if it.Kind == KindFile {
		e.format = formatOf(it.Title)
	}
	return e
}

// rank sets each entry's recency rank: stamped items first, newest first, then
// by ID, so equal stamps keep a stable order.
func (ix *Index) rank() {
	order := make([]int32, len(ix.entries))
	for i := range order {
		order[i] = int32(i)
	}
	sort.Slice(order, func(a, b int) bool {
		ea, eb := &ix.entries[order[a]], &ix.entries[order[b]]
		if ea.hasTS != eb.hasTS {
			return ea.hasTS
		}
		if ea.hasTS && !ea.ts.Equal(eb.ts) {
			return eb.ts.Before(ea.ts)
		}
		return ea.item.ID < eb.item.ID
	})
	for pos, i := range order {
		ix.entries[i].ord = int32(pos)
	}
}

// post adds item i to the trigram and bigram postings of each of its fields.
func (ix *Index) post(i int32) {
	for _, f := range ix.entries[i].fields {
		var a, b, c rune
		n := 0
		for _, r := range f {
			a, b, c = b, c, r
			n++
			if n >= 2 {
				addPosting(ix.bigrams, key2(b, c), i)
			}
			if n >= 3 {
				addPosting(ix.trigrams, key3(a, b, c), i)
			}
		}
	}
}

// addPosting appends i unless the posting already ends with it: an item's
// postings are written together, so a repeat is always the last element.
func addPosting(m map[uint64][]int32, k uint64, i int32) {
	list := m[k]
	if n := len(list); n > 0 && list[n-1] == i {
		return
	}
	m[k] = append(list, i)
}

func key2(a, b rune) uint64    { return uint64(a)<<21 | uint64(b) }
func key3(a, b, c rune) uint64 { return uint64(a)<<42 | uint64(b)<<21 | uint64(c) }

// candidates returns the items that may contain the lowered terms, or all when
// no posting can narrow them (a term of one rune). Items are in item order.
func (ix *Index) candidates(terms string) (list []int32, all bool) {
	rs := []rune(terms)
	switch {
	case len(rs) < 2:
		return nil, true
	case len(rs) == 2:
		return ix.bigrams[key2(rs[0], rs[1])], false
	}
	var best []int32
	for i := 0; i+2 < len(rs); i++ {
		p := ix.trigrams[key3(rs[i], rs[i+1], rs[i+2])]
		if i == 0 || len(p) < len(best) {
			best = p
		}
	}
	return best, false
}

// lowerString lowers each rune on its own, as the legacy scanner does, so a
// byte-level substring test on the result matches rune for rune.
func lowerString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// formatOf is the file subset a name belongs to, by its extension.
func formatOf(name string) findquery.Format {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		return findquery.FormatPDF
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return findquery.FormatImage
	case ".md", ".markdown":
		return findquery.FormatMarkdown
	case ".csv":
		return findquery.FormatCSV
	}
	return ""
}
