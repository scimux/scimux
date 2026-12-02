package findindex

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Options shapes one answer. Origin is the frozen chat of the Find visit when
// HasOrigin is set. Limit bounds the rows of the flat list, or of the Other
// chats section; Limit <= 0 returns every row. Full also fills Result.All with
// every match in rank order, without excerpts (the parity witness reads it).
// Before and After bound an excerpt's context in runes.
type Options struct {
	Origin    ChatRef
	HasOrigin bool
	Limit     int
	Full      bool
	Before    int
	After     int
	Cursor    string
}

// Status is the state of one answer. Zero matches with StatusOK is a valid
// answer, distinct from every chat-scope status.
type Status string

// Answer statuses.
const (
	StatusOK            Status = "ok"
	StatusEmpty         Status = "empty"
	StatusNoCurrentChat Status = "no_current_chat"
	StatusUnknownChat   Status = "unknown_chat"
	StatusAmbiguousChat Status = "ambiguous_chat"
	StatusRestart       Status = "results_changed"
	StatusBadCursor     Status = "bad_cursor"
)

// Section names of the grouped view.
const (
	SectionThisChat   = "this_chat"
	SectionOtherChats = "other_chats"
)

// Evidence fields: which searchable field the row matched.
const (
	FieldTitle    = "title"
	FieldFilename = "filename"
	FieldText     = "text"
	FieldSource   = "source"
)

// Excerpt is the raw text around a match: before, the match as written, after.
type Excerpt struct {
	Before, Match, After string
}

// Row is one ranked hit.
type Row struct {
	Kind       Kind
	ID         string
	Chat       ChatRef
	Time       string
	Title      string
	Field      string
	Excerpt    Excerpt
	Address    Address
	File       *FileInfo
	Archived   bool
	Bookmarked bool
	Tier       int
}

// Section is one group of the grouped view.
type Section struct {
	Name  string
	Rows  []Row
	Total int
	Next  string
}

// Candidate is one chat a title scope could mean.
type Candidate struct {
	Key      string
	Title    string
	Time     string
	Archived bool
}

// Result is one answer. Total counts every match after filters and the
// bookmark merge; Rows (flat) or Sections (grouped) hold the page.
type Result struct {
	Status     Status
	Candidates []Candidate
	Total      int
	Sections   []Section
	Rows       []Row
	All        []Row
	Gen        uint64
	Partial    bool
	Next       string
}

// thisChatShown is how many of This chat's strongest rows the grouped view
// shows; the rest are counted, not listed.
const thisChatShown = 3

// Search answers q against the snapshot. Nothing in ix changes.
func (ix *Index) Search(q findquery.Query, opt Options) Result {
	scope, status, cands := ix.resolveScope(q.Scope, opt)
	if status != StatusOK {
		return Result{Status: status, Candidates: cands}
	}
	terms := lowerString(q.Terms)
	if terms == "" && scope == "" && !filtered(q) {
		return Result{Status: StatusEmpty}
	}
	hits := ix.matches(terms, q, scope)
	var merged map[int32]bool
	if q.Scope.Kind == findquery.ScopeNone {
		hits, merged = ix.mergeBookmarks(hits)
	}
	res := Result{Status: StatusOK, Total: len(hits)}
	if opt.Full {
		for _, h := range hits {
			res.All = append(res.All, ix.row(h, merged[h.i], terms, opt, false))
		}
	}
	if opt.HasOrigin && q.Scope.Kind == findquery.ScopeNone {
		res.Sections = ix.sections(hits, merged, terms, opt)
		return res
	}
	res.Rows = ix.page(hits, merged, terms, opt, opt.Limit)
	return res
}

// filtered reports whether q narrows the items by anything but text and scope.
func filtered(q findquery.Query) bool {
	return len(q.Kinds) > 0 || len(q.Formats) > 0 || q.From.Set || q.Until.Set
}

// resolveScope returns the chat key a scope names (empty when there is none),
// or the status that stops the answer, with the candidates of an ambiguous title.
func (ix *Index) resolveScope(sc findquery.Scope, opt Options) (string, Status, []Candidate) {
	switch sc.Kind {
	case findquery.ScopeHere:
		if !opt.HasOrigin {
			return "", StatusNoCurrentChat, nil
		}
		key := opt.Origin.Key()
		if !ix.chatKeys[key] {
			return "", StatusUnknownChat, nil
		}
		return key, StatusOK, nil
	case findquery.ScopeTitle:
		want := lowerString(sc.Title)
		var cands []Candidate
		for i := range ix.entries {
			e := &ix.entries[i]
			if e.item.Kind == KindChat && e.fields[0] == want {
				cands = append(cands, Candidate{Key: e.owner, Title: e.item.Title,
					Time: e.item.Time, Archived: e.item.Archived})
			}
		}
		sort.Slice(cands, func(a, b int) bool { return cands[a].Key < cands[b].Key })
		switch len(cands) {
		case 0:
			return "", StatusUnknownChat, nil
		case 1:
			return cands[0].Key, StatusOK, nil
		}
		return "", StatusAmbiguousChat, cands
	}
	return "", StatusOK, nil
}

// hit is one matching item: its entry, its tier (0 exact title or filename, 1
// word or prefix in a title or heading, 2 body or context) and the field that
// matched best, an index into entry.fields (-1 for a browse with no terms).
type hit struct {
	i     int32
	tier  int
	field int
}

// matches returns the items that pass the filters and contain the lowered
// terms (every item when terms is empty), in rank order: tier, then recency.
func (ix *Index) matches(terms string, q findquery.Query, scope string) []hit {
	list, all := ix.candidates(terms)
	var hits []hit
	visit := func(i int32) {
		e := &ix.entries[i]
		if !passes(e, q, scope) {
			return
		}
		h := hit{i: i, tier: 2, field: -1}
		if terms != "" {
			f, tier, ok := e.best(terms)
			if !ok {
				return
			}
			h.field, h.tier = f, tier
		}
		hits = append(hits, h)
	}
	if all {
		for i := range ix.entries {
			visit(int32(i))
		}
	} else {
		for _, i := range list {
			visit(i)
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		ha, hb := hits[a], hits[b]
		if ha.tier != hb.tier {
			return ha.tier < hb.tier
		}
		return ix.entries[ha.i].ord < ix.entries[hb.i].ord
	})
	return hits
}

// passes applies the kind, format, scope and time filters.
func passes(e *entry, q findquery.Query, scope string) bool {
	if len(q.Kinds) > 0 && !hasKind(q.Kinds, e.item.Kind) {
		return false
	}
	if len(q.Formats) > 0 && (e.item.Kind != KindFile || !hasFormat(q.Formats, e.format)) {
		return false
	}
	if scope != "" && e.owner != scope && !(e.item.Kind == KindNote && hasString(e.rel, scope)) {
		return false
	}
	if q.From.Set && (!e.hasTS || e.ts.Before(q.From.Time)) {
		return false
	}
	if q.Until.Set && (!e.hasTS || !e.ts.Before(q.Until.Time)) {
		return false
	}
	return true
}

// best returns the field a lowered term matches with the lowest tier, or ok
// false when no field contains it. Ties keep the earlier field: title, heading,
// body, context.
func (e *entry) best(terms string) (field, tier int, ok bool) {
	field, tier = -1, 3
	for f, s := range e.fields {
		if !strings.Contains(s, terms) {
			continue
		}
		t := 2
		switch f {
		case 0:
			if s == terms {
				t = 0
			} else if wordStart(s, terms) {
				t = 1
			}
		case 1:
			if wordStart(s, terms) {
				t = 1
			}
		}
		if t < tier {
			field, tier = f, t
		}
	}
	return field, tier, field >= 0
}

// wordStart reports whether terms occurs in s at the start of a word: at the
// beginning, or after a rune that is neither a letter nor a digit.
func wordStart(s, terms string) bool {
	for off := 0; off < len(s); {
		i := strings.Index(s[off:], terms)
		if i < 0 {
			return false
		}
		at := off + i
		if at == 0 {
			return true
		}
		if r, _ := utf8.DecodeLastRuneInString(s[:at]); !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
		off = at + 1
	}
	return false
}

// fieldName is the evidence label of a matched field of e.
func (e *entry) fieldName(f int) string {
	switch f {
	case 0:
		if e.item.Kind == KindFile {
			return FieldFilename
		}
		return FieldTitle
	case 1, 2:
		return FieldText
	}
	return FieldSource
}

// rawField is the unlowered text of field f of e.
func (e *entry) rawField(f int) string {
	it := e.item
	switch f {
	case 0:
		return it.Title
	case 1:
		return it.Heading
	case 2:
		return it.Body
	}
	return it.Context
}

func hasKind(ks []findquery.Kind, k Kind) bool {
	for _, x := range ks {
		if string(x) == string(k) {
			return true
		}
	}
	return false
}

func hasFormat(fs []findquery.Format, f findquery.Format) bool {
	for _, x := range fs {
		if x == f {
			return true
		}
	}
	return false
}

func hasString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// addrKey is a message's or bookmark's source address: chat key and ordinals.
type addrKey struct {
	chat     string
	seg, rec int
}

// mergeBookmarks drops each bookmark whose source message is also a hit: the
// pair is one row. merged names the messages that absorbed a bookmark.
func (ix *Index) mergeBookmarks(hits []hit) ([]hit, map[int32]bool) {
	msgs := map[addrKey]int32{}
	for _, h := range hits {
		if e := &ix.entries[h.i]; e.item.Kind == KindMessage {
			a := e.item.Address
			msgs[addrKey{e.owner, a.Segment, a.Record}] = h.i
		}
	}
	merged := map[int32]bool{}
	kept := make([]hit, 0, len(hits))
	for _, h := range hits {
		e := &ix.entries[h.i]
		if a := e.item.Address; e.item.Kind == KindBookmark && a.SourceUID != "" {
			if m, ok := msgs[addrKey{a.SourceUID, a.Segment, a.Record}]; ok {
				merged[m] = true
				continue
			}
		}
		kept = append(kept, h)
	}
	return kept, merged
}

// sections splits the answer into This chat (the origin's own items, the
// strongest thisChatShown listed) and Other chats (by rank, up to Limit). An
// empty section is omitted.
func (ix *Index) sections(hits []hit, merged map[int32]bool, terms string, opt Options) []Section {
	key := opt.Origin.Key()
	var this, other []hit
	for _, h := range hits {
		if ix.entries[h.i].owner == key {
			this = append(this, h)
		} else {
			other = append(other, h)
		}
	}
	var out []Section
	if len(this) > 0 {
		out = append(out, Section{Name: SectionThisChat, Total: len(this),
			Rows: ix.page(this, merged, terms, opt, thisChatShown)})
	}
	if len(other) > 0 {
		out = append(out, Section{Name: SectionOtherChats, Total: len(other),
			Rows: ix.page(other, merged, terms, opt, opt.Limit)})
	}
	return out
}

// page returns the first limit rows of hits (every row when limit <= 0), with
// their excerpts.
func (ix *Index) page(hits []hit, merged map[int32]bool, terms string, opt Options, limit int) []Row {
	n := len(hits)
	if limit > 0 && limit < n {
		n = limit
	}
	rows := make([]Row, 0, n)
	for _, h := range hits[:n] {
		rows = append(rows, ix.row(h, merged[h.i], terms, opt, true))
	}
	return rows
}

// row is the presentation of one hit. The excerpt is the raw text around the
// match in the matched field; it is filled only for page rows.
func (ix *Index) row(h hit, bookmarked bool, terms string, opt Options, withExcerpt bool) Row {
	e := &ix.entries[h.i]
	it := e.item
	r := Row{Kind: it.Kind, ID: it.ID, Chat: it.Chat, Time: it.Time, Title: it.Title,
		Address: it.Address, File: it.File, Archived: it.Archived, Bookmarked: bookmarked, Tier: h.tier}
	if h.field >= 0 {
		r.Field = e.fieldName(h.field)
		if withExcerpt {
			b, m, a, _ := sessionlog.Excerpt(e.rawField(h.field), []rune(terms), opt.Before, opt.After)
			r.Excerpt = Excerpt{Before: b, Match: m, After: a}
		}
	}
	return r
}
