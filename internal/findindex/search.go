package findindex

import (
	"sort"
	"strings"

	"github.com/scimux/scimux/internal/findquery"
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
}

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
	n := len(hits)
	if opt.Limit > 0 && opt.Limit < n {
		n = opt.Limit
	}
	for _, c := range hits[:n] {
		res.Rows = append(res.Rows, ix.row(c, merged[c]))
	}
	if opt.Full {
		for _, c := range hits {
			res.All = append(res.All, ix.row(c, merged[c]))
		}
	}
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

// matches returns the items that pass the filters and contain the lowered
// terms (every item when terms is empty), in rank order.
func (ix *Index) matches(terms string, q findquery.Query, scope string) []int32 {
	list, all := ix.candidates(terms)
	var hits []int32
	visit := func(i int32) {
		e := &ix.entries[i]
		if !passes(e, q, scope) || (terms != "" && !e.contains(terms)) {
			return
		}
		hits = append(hits, i)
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
		return ix.entries[hits[a]].ord < ix.entries[hits[b]].ord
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

// contains reports whether a lowered term occurs in one of the entry's fields.
func (e *entry) contains(terms string) bool {
	for _, f := range e.fields {
		if strings.Contains(f, terms) {
			return true
		}
	}
	return false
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
func (ix *Index) mergeBookmarks(hits []int32) ([]int32, map[int32]bool) {
	msgs := map[addrKey]int32{}
	for _, c := range hits {
		if e := &ix.entries[c]; e.item.Kind == KindMessage {
			a := e.item.Address
			msgs[addrKey{e.owner, a.Segment, a.Record}] = c
		}
	}
	merged := map[int32]bool{}
	kept := make([]int32, 0, len(hits))
	for _, c := range hits {
		e := &ix.entries[c]
		if a := e.item.Address; e.item.Kind == KindBookmark && a.SourceUID != "" {
			if m, ok := msgs[addrKey{a.SourceUID, a.Segment, a.Record}]; ok {
				merged[m] = true
				continue
			}
		}
		kept = append(kept, c)
	}
	return kept, merged
}

// row is the presentation of one entry; evidence and excerpts come later.
func (ix *Index) row(c int32, bookmarked bool) Row {
	it := ix.entries[c].item
	return Row{Kind: it.Kind, ID: it.ID, Chat: it.Chat, Time: it.Time, Title: it.Title,
		Address: it.Address, File: it.File, Archived: it.Archived, Bookmarked: bookmarked}
}
