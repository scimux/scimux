package findindex

import (
	"context"
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Options shapes one answer. Origin is the frozen chat of the Find visit when
// HasOrigin is set. Limit is the page size: zero or less means DefaultLimit and
// more than MaxLimit is MaxLimit. Cursor continues an earlier answer; it names
// the generation, the section and the position, and must come from the same
// query and origin. Before and After bound an excerpt's context in runes.
type Options struct {
	Origin    ChatRef
	HasOrigin bool
	Limit     int
	Before    int
	After     int
	Cursor    string
	// Chat, when set, is a chat key (a candidate's): the answer is scoped to that chat
	// and any title scope is overridden (G10F-2). "" means no chat key.
	Chat string
	// epoch is the maintainer that published the generation being searched.
	// An Index search leaves it zero, and its cursors stay four fields. A
	// maintainer sets it so a cursor from another maintainer is refused.
	epoch uint64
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
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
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
	Owner      *Address // files: the owning turn's address (F9)
	Bookmarked bool
	Tier       int
	Role       string // messages: user | assistant
	Section    string // notes: the section's title ("" for the note itself)
	// People rows: the writer's installation id (comments and files), the message's
	// provenance ("forwarded" or "agent"), the agent's name and the chat's scope.
	Author     string
	Provenance string
	Agent      string
	People     string
}

// Section is one group of the grouped view: its rows, its total and the cursor
// of its next page ("" when the page is the last).
type Section struct {
	Name  string
	Rows  []Row
	Total int
	Next  string
	// Newer is how many matches the current generation has in this section
	// beyond the snapshot this page was served from. Zero on the current
	// generation, and when the current generation has no more than the snapshot.
	Newer int
}

// Candidate is one chat a title scope could mean.
type Candidate struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Time     string `json:"time"`
	Archived bool   `json:"archived"`
	// LastActivity is the chat's newest message time (RFC 3339, UTC), "" when it has none.
	LastActivity string `json:"last_activity"`
}

// Result is one page of one answer. Total counts every match after filters and
// the bookmark merge. Rows (flat) or Sections (grouped) hold the page; Next is
// the cursor of the next flat page. Gen names the generation that answered.
type Result struct {
	Status     Status
	Candidates []Candidate
	Total      int
	Sections   []Section
	Rows       []Row
	Gen        uint64
	Partial    bool
	Next       string
	Activity   map[string]time.Time // chat key -> newest message time, for chat rows (U-4)
	// Newer is how many matches the current generation has beyond the snapshot
	// this page was served from (current total minus snapshot total, never
	// negative). Zero when the page is the current generation.
	Newer int
}

// thisChatShown is how many of This chat's strongest rows the grouped view
// shows first; the rest come by its cursor.
const thisChatShown = 3

// cancelEvery is how many entries matching visits between two context checks.
const cancelEvery = 1024

// Search answers q from this one segment, as generation 0. It is SearchCtx with
// a background context.
func (ix *Index) Search(q findquery.Query, opt Options) Result {
	res, _ := ix.SearchCtx(context.Background(), q, opt)
	return res
}

// SearchCtx answers q from this one segment. A cancelled context stops the
// matching and returns its error with no rows.
func (ix *Index) SearchCtx(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return searchSegments(ctx, 0, false, []*Index{ix}, nil, q, opt)
}

// pageSize bounds a page: a missing or non-positive size is the default.
func pageSize(limit int) int {
	switch {
	case limit <= 0:
		return DefaultLimit
	case limit > MaxLimit:
		return MaxLimit
	}
	return limit
}

// searchSegments answers q from the segments of one generation. It reads only
// those segments, so a publish that happens meanwhile does not change it.
func searchSegments(ctx context.Context, gen uint64, partial bool, segs []*Index, act map[string]time.Time, q findquery.Query, opt Options) (Result, error) {
	res := Result{Gen: gen, Partial: partial}
	qh := queryHash(q, opt)
	grouped := opt.HasOrigin && q.Scope.Kind == findquery.ScopeNone && opt.Chat == "" && !flatBrowse(q)
	var c cursor
	if opt.Cursor != "" {
		var ok bool
		if c, ok = decodeCursor(opt.Cursor); !ok || c.gen != gen || c.epoch != opt.epoch || c.qh != qh || grouped != (c.section != "") ||
			(grouped && c.section != SectionThisChat && c.section != SectionOtherChats) {
			return Result{Status: StatusBadCursor, Gen: gen, Partial: partial}, nil
		}
	}
	scope, status, cands := resolveScope(segs, q.Scope, opt, act)
	if status != StatusOK {
		return Result{Status: status, Candidates: cands, Gen: gen, Partial: partial}, nil
	}
	terms := lowerString(q.Terms)
	if terms == "" && scope == "" && !filtered(q) {
		return Result{Status: StatusEmpty, Gen: gen, Partial: partial}, nil
	}
	hits, err := matches(ctx, segs, terms, q, scope, act)
	if err != nil {
		return Result{}, err
	}
	var merged map[*entry]bool
	if q.Scope.Kind == findquery.ScopeNone {
		hits, merged = mergeBookmarks(hits)
	}
	if terms == "" && onlyKinds(q, findquery.KindNote) {
		hits = onePerNote(hits)
	}
	res.Status, res.Total = StatusOK, len(hits)
	if grouped {
		res.Sections = groupedPages(hits, merged, terms, opt, gen, qh, c, opt.Cursor != "")
		res.Activity = act
		return res, nil
	}
	start, end := window(len(hits), c.off, pageSize(opt.Limit))
	res.Rows = rowsOf(hits[start:end], merged, terms, opt)
	res.Activity = act
	if end < len(hits) {
		res.Next = encodeCursorEpoch(opt.epoch, gen, "", end, qh)
	}
	return res, nil
}

// flatBrowse reports a bare chats:, bookmarks: or notes: list (U-4): no terms,
// and only kinds that list flat. Bare messages: and files: stay grouped.
func flatBrowse(q findquery.Query) bool {
	if q.Terms != "" || len(q.Kinds) == 0 {
		return false
	}
	for _, k := range q.Kinds {
		if k != findquery.KindChat && k != findquery.KindBookmark && k != findquery.KindNote {
			return false
		}
	}
	return true
}

// onlyKinds reports whether q names kinds and nothing but kind k.
func onlyKinds(q findquery.Query, k findquery.Kind) bool {
	if len(q.Kinds) == 0 {
		return false
	}
	for _, x := range q.Kinds {
		if x != k {
			return false
		}
	}
	return true
}

// onePerNote keeps the first (newest) section of each note, so a bare notes:
// list has one row per note (U-4). hits arrive in rank order.
func onePerNote(hits []hit) []hit {
	seen := map[string]bool{}
	out := hits[:0]
	for _, h := range hits {
		if id := h.e.item.Address.NoteID; !seen[id] {
			seen[id] = true
			out = append(out, h)
		}
	}
	return out
}

// window returns the half-open range of a page of size rows from off.
func window(n, off, size int) (int, int) {
	start := off
	if start > n {
		start = n
	}
	end := start + size
	if end > n {
		end = n
	}
	return start, end
}

// groupedPages returns the grouped view. Without a cursor it is each section's
// first page; with one, only the section the cursor names, from its position.
// An empty section is omitted.
func groupedPages(hits []hit, merged map[*entry]bool, terms string, opt Options, gen uint64, qh string, c cursor, paged bool) []Section {
	key := opt.Origin.Key()
	var this, other []hit
	for _, h := range hits {
		if h.e.owner == key || (h.e.item.Kind == KindNote && slices.Contains(h.e.rel, key)) {
			this = append(this, h)
		} else {
			other = append(other, h)
		}
	}
	var out []Section
	for _, s := range []struct {
		name string
		hits []hit
	}{{SectionThisChat, this}, {SectionOtherChats, other}} {
		if paged && s.name != c.section {
			continue
		}
		off := 0
		if paged {
			off = c.off
		}
		if sec, ok := sectionPage(s.name, s.hits, merged, terms, opt, gen, qh, off); ok {
			out = append(out, sec)
		}
	}
	return out
}

// sectionPage is one page of a grouped section from position off. The first
// page of This chat shows thisChatShown rows; every other page shows the size.
func sectionPage(name string, hits []hit, merged map[*entry]bool, terms string, opt Options, gen uint64, qh string, off int) (Section, bool) {
	if len(hits) == 0 {
		return Section{}, false
	}
	size := pageSize(opt.Limit)
	if name == SectionThisChat && off == 0 && terms != "" {
		size = thisChatShown // a browse (no terms) lists every row, paged
	}
	start, end := window(len(hits), off, size)
	sec := Section{Name: name, Total: len(hits), Rows: rowsOf(hits[start:end], merged, terms, opt)}
	if end < len(hits) {
		sec.Next = encodeCursorEpoch(opt.epoch, gen, name, end, qh)
	}
	return sec, true
}

// rowsOf presents each hit of a page.
func rowsOf(hits []hit, merged map[*entry]bool, terms string, opt Options) []Row {
	rows := make([]Row, 0, len(hits))
	for _, h := range hits {
		rows = append(rows, rowOf(h, merged[h.e], terms, opt))
	}
	return rows
}

// cursor is a decoded page position.
type cursor struct {
	epoch   uint64
	gen     uint64
	section string
	off     int
	qh      string
}

// encodeCursor writes an Index cursor as "gen.section.offset.queryhash".
// A maintainer cursor appends its epoch, so the section stays the second field.
func encodeCursor(gen uint64, section string, off int, qh string) string {
	return encodeCursorEpoch(0, gen, section, off, qh)
}

// encodeCursorEpoch writes a cursor. Epoch zero keeps the four-field form an
// Index search has always written. Any other epoch is a fifth field.
func encodeCursorEpoch(epoch, gen uint64, section string, off int, qh string) string {
	if epoch == 0 {
		return fmt.Sprintf("%d.%s.%d.%s", gen, section, off, qh)
	}
	return fmt.Sprintf("%d.%s.%d.%s.%d", gen, section, off, qh, epoch)
}

// decodeCursor reads a cursor written by encodeCursor or encodeCursorEpoch.
// Four fields are epoch zero. Five fields carry the maintainer's epoch.
func decodeCursor(s string) (cursor, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 && len(parts) != 5 {
		return cursor{}, false
	}
	gen, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return cursor{}, false
	}
	off, err := strconv.Atoi(parts[2])
	if err != nil || off < 0 {
		return cursor{}, false
	}
	var epoch uint64
	if len(parts) == 5 {
		epoch, err = strconv.ParseUint(parts[4], 10, 64)
		if err != nil {
			return cursor{}, false
		}
	}
	return cursor{epoch: epoch, gen: gen, section: parts[1], off: off, qh: parts[3]}, true
}

// queryHash binds a cursor to its query, origin and view, so a cursor cannot
// page a different answer.
func queryHash(q findquery.Query, opt Options) string {
	h := fnv.New32a()
	h.Write([]byte(q.Canonical() + "\x00" + opt.Origin.Key() + strconv.FormatBool(opt.HasOrigin) + "\x00" + opt.Chat))
	return fmt.Sprintf("%08x", h.Sum32())
}

// filtered reports whether q narrows the items by anything but text and scope.
func filtered(q findquery.Query) bool {
	return len(q.Kinds) > 0 || len(q.Formats) > 0 || q.People != "" || q.From.Set || q.Until.Set
}

// resolveScope returns the chat key a scope names (empty when there is none),
// or the status that stops the answer, with the candidates of an ambiguous title.
// A chat key in opt overrides the query's scope (G10F-2).
func resolveScope(segs []*Index, sc findquery.Scope, opt Options, act map[string]time.Time) (string, Status, []Candidate) {
	if opt.Chat != "" {
		for _, ix := range segs {
			if ix.chatKeys[opt.Chat] {
				return opt.Chat, StatusOK, nil
			}
		}
		return "", StatusUnknownChat, nil
	}
	switch sc.Kind {
	case findquery.ScopeHere:
		if !opt.HasOrigin {
			return "", StatusNoCurrentChat, nil
		}
		key := opt.Origin.Key()
		for _, ix := range segs {
			if ix.chatKeys[key] {
				return key, StatusOK, nil
			}
		}
		return "", StatusUnknownChat, nil
	case findquery.ScopeTitle:
		want := lowerString(sc.Title)
		var cands []Candidate
		for _, ix := range segs {
			for i := range ix.entries {
				e := &ix.entries[i]
				if e.item.Kind == KindChat && e.fields[0] == want {
					cands = append(cands, Candidate{Key: e.owner, Title: e.item.Title,
						Time: e.item.Time, LastActivity: activityText(act, e.owner)})
				}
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
	e     *entry
	tier  int
	field int
}

// newer reports whether a sorts before b in recency: stamped items first,
// newest first, then by ID, so equal stamps keep a stable order.
func newer(a, b *entry, act map[string]time.Time) bool {
	at, aok := rank(a, act)
	bt, bok := rank(b, act)
	if aok != bok {
		return aok
	}
	if aok && !at.Equal(bt) {
		return bt.Before(at)
	}
	return a.item.ID < b.item.ID
}

// rank is the recency stamp of an entry: a chat's last activity when the
// generation knows one (U-4), else the item's own time.
func rank(e *entry, act map[string]time.Time) (time.Time, bool) {
	if e.item.Kind == KindChat {
		if t, ok := act[e.owner]; ok {
			return t, true
		}
	}
	return e.ts, e.hasTS
}

// matches returns the items of every segment that pass the filters and contain
// the lowered terms (every item when terms is empty), in rank order: tier, then
// recency. It checks ctx before the first entry and every cancelEvery entries.
func matches(ctx context.Context, segs []*Index, terms string, q findquery.Query, scope string, act map[string]time.Time) ([]hit, error) {
	var hits []hit
	n := 0
	visit := func(e *entry) error {
		if n%cancelEvery == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		n++
		if !passes(e, q, scope) {
			return nil
		}
		h := hit{e: e, tier: 2, field: -1}
		if terms != "" {
			f, tier, ok := e.best(terms)
			if !ok {
				return nil
			}
			h.field, h.tier = f, tier
		}
		hits = append(hits, h)
		return nil
	}
	for _, ix := range segs {
		list, all := ix.candidates(terms)
		if all {
			for i := range ix.entries {
				if err := visit(&ix.entries[i]); err != nil {
					return nil, err
				}
			}
			continue
		}
		for _, i := range list {
			if err := visit(&ix.entries[i]); err != nil {
				return nil, err
			}
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		ha, hb := hits[a], hits[b]
		if ha.tier != hb.tier {
			return ha.tier < hb.tier
		}
		return newer(ha.e, hb.e, act)
	})
	return hits, nil
}

// passes applies the kind, format, scope and time filters.
func passes(e *entry, q findquery.Query, scope string) bool {
	if len(q.Kinds) > 0 && !slices.Contains(q.Kinds, findquery.Kind(e.item.Kind)) {
		return false
	}
	if len(q.Formats) > 0 && (e.item.Kind != KindFile || !slices.Contains(q.Formats, e.format)) {
		return false
	}
	if q.People != "" && !peopleMember(e.item, q.People) {
		return false
	}
	if scope != "" && e.owner != scope && !(e.item.Kind == KindNote && slices.Contains(e.rel, scope)) {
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

// addrKey is a message's or bookmark's source address: chat key and ordinals.
type addrKey struct {
	chat     string
	seg, rec int
}

// mergeBookmarks drops each bookmark whose source message is also a hit: the
// pair is one row. merged names the messages that absorbed a bookmark.
func mergeBookmarks(hits []hit) ([]hit, map[*entry]bool) {
	msgs := map[addrKey]*entry{}
	for _, h := range hits {
		if h.e.item.Kind == KindMessage {
			a := h.e.item.Address
			msgs[addrKey{h.e.owner, a.Segment, a.Record}] = h.e
		}
	}
	merged := map[*entry]bool{}
	kept := make([]hit, 0, len(hits))
	for _, h := range hits {
		if a := h.e.item.Address; h.e.item.Kind == KindBookmark && a.SourceUID != "" {
			if m, ok := msgs[addrKey{a.SourceUID, a.Segment, a.Record}]; ok {
				merged[m] = true
				continue
			}
		}
		kept = append(kept, h)
	}
	return kept, merged
}

// rowOf is the presentation of one hit. The excerpt is the raw text around the
// match in the matched field; a bare browse has no match and shows the opening
// text of its primary field instead.
func rowOf(h hit, bookmarked bool, terms string, opt Options) Row {
	e := h.e
	it := e.item
	r := Row{Kind: it.Kind, ID: it.ID, Chat: it.Chat, Time: it.Time, Title: it.Title, Role: it.Role,
		Address: it.Address, File: it.File, Owner: it.Owner, Bookmarked: bookmarked, Tier: h.tier,
		Section: it.Heading, Author: it.Author, Provenance: it.Provenance, Agent: it.Agent, People: it.People}
	if h.field >= 0 {
		r.Field = e.fieldName(h.field)
		b, m, a, _ := sessionlog.ExcerptSpaced(e.rawField(h.field), []rune(terms), opt.Before, opt.After)
		r.Excerpt = Excerpt{Before: b, Match: m, After: a}
	} else {
		r.Excerpt = Excerpt{Before: browseHead(e, opt)}
	}
	return r
}

// browseHead is the opening text of a bare browse row, within the excerpt
// window: the title of a chat, note or file, the body of a message or bookmark.
func browseHead(e *entry, opt Options) string {
	field := 0
	if k := e.item.Kind; k == KindMessage || k == KindBookmark || k == KindComment {
		field = 2
	}
	rs := []rune(e.rawField(field))
	if n := opt.Before + opt.After; n < len(rs) {
		rs = rs[:n]
	}
	return sessionlog.CollapseWS(rs)
}

// activityText is a chat's last activity in RFC 3339 (UTC), "" when the table has
// no message for the chat (G10F-2; the same form as the find rows' activity).
func activityText(act map[string]time.Time, key string) string {
	t, ok := act[key]
	if !ok {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
