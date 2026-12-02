package app

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Search bounds. These are the global caps the /api/search handler layers over
// ScanLog's per-file limits: a query as short as minSearchQuery is ignored (the
// field is searched live as the user types), each file yields at most
// searchHitsPerFile hits, the response carries at most searchMaxGroups groups,
// and any cap tripping sets Partial.
const (
	minSearchQuery     = 2
	maxSearchQuery     = 128     // clamp the scanned query so a pathological length can't drive the scan cost
	searchHitsPerFile  = 20      // per-file hit cap (ScanLog)
	searchHitsPerGroup = 20      // per-group hit cap after log+bookmark merge
	searchMaxFiles     = 500     // stop scanning after this many catalog sources
	searchMaxHitsTotal = 500     // stop scanning once this many log hits accumulate
	searchMaxGroups    = 50      // response group cap
	searchBytesCap     = 8 << 20 // per-file read ceiling, matches ScanLog's buffer
	searchCtxBefore    = 60      // excerpt window, runes
	searchCtxAfter     = 60
)

// searchHitJSON is one match in the response. Log hits carry (segment, record);
// bookmark hits carry bookmark_id and the referenced turn_time. Role is user|assistant|
// asset|bookmark.
type searchHitJSON struct {
	Role       string `json:"role"`
	Segment    int    `json:"segment,omitempty"`
	Record     int    `json:"record,omitempty"`
	UID        string `json:"uid,omitempty"`
	BookmarkID string `json:"bookmark_id,omitempty"`
	Time       string `json:"time"`
	TurnTime   string `json:"turn_time,omitempty"`
	Before     string `json:"before"`
	Match      string `json:"match"`
	After      string `json:"after"`
}

// searchGroupJSON is one chat's (or the Bookmarks bucket's) matches. Kind is
// live|archived|bookmarks; ID is the live node id (show-to-chat live path, fork);
// UID is the log's on-disk identity ("legacy:<path>" for header-less logs, empty
// for the Bookmarks bucket).
type searchGroupJSON struct {
	Kind     string          `json:"kind"`
	ID       string          `json:"id,omitempty"`
	UID      string          `json:"uid,omitempty"`
	Title    string          `json:"title"`
	LaneID   string          `json:"lane_id,omitempty"`
	Agent    string          `json:"agent,omitempty"`
	Forkable bool            `json:"forkable"`
	Hits     []searchHitJSON `json:"hits"`

	newest   time.Time // ordering key, not serialized
	archived bool      // live: the Activities Archived tab holds the chat; not serialized
}

type searchResponseJSON struct {
	Query   string            `json:"query"`
	Groups  []searchGroupJSON `json:"groups"`
	Partial bool              `json:"partial"`
	Find    *findAnswerJSON   `json:"find,omitempty"`
}

// searchSource is one log to scan plus the group header it produces. It is
// assembled per request from three places (the searchCatalog): live nodes from
// memory, archived logs from their on-disk meta header, and — separately — bookmarks
// from ui.json.
type searchSource struct {
	kind      string // "live" | "archived"
	id        string // live node id ("" for archived)
	path      string
	legacyRef string // archived-only: path relative to sessions/archive, the "legacy:" uid for a header-less log (never the absolute path — that would leak the local data dir)
	title     string
	laneID    string
	agent     string
	forkable  bool
	created   string // creation stamp: the node's CreatedAt, or the archived meta's Created
	uid       string // archived: the chat's identity, the meta UID or "legacy:<name>"
	archived  bool   // live: the Activities Archived tab holds the chat (U-5)
}

// searchCatalog enumerates every log the corpus can match this request: the live
// nodes held in memory, each flagged when the Activities Archived tab holds it.
// A deleted chat's log (sessions/archive) is never catalogued (U-5). Bookmarks
// (ui.json) are folded in later, in handleSearch.
func (a *app) searchCatalog() []searchSource {
	cat := a.liveCatalog()
	arch := a.activityArchived()
	for i := range cat {
		cat[i].archived = arch[cat[i].id]
	}
	return cat
}

// activityArchived is the set of live node ids in ui.json's "archived" list: the
// Activities Archived tab. Such a chat is still a live node (U-5); only its row
// flag says it is archived. Any read or parse failure yields the empty set.
func (a *app) activityArchived() map[string]bool {
	out := map[string]bool{}
	if a.uiPath == "" {
		return out
	}
	b, err := os.ReadFile(a.uiPath)
	if err != nil {
		return out
	}
	var doc struct {
		Archived []string `json:"archived"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return out
	}
	for _, id := range doc.Archived {
		out[id] = true
	}
	return out
}

// liveCatalog lists the live nodes held in memory: no disk access.
func (a *app) liveCatalog() []searchSource {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []searchSource
	for _, n := range a.nodes {
		out = append(out, searchSource{
			kind:     "live",
			id:       n.ID,
			path:     a.sessionLogPath(n.ID),
			title:    n.Title,
			laneID:   n.LaneID,
			agent:    n.Agent,
			forkable: n.Dir != "" && dirExists(n.Dir),
			created:  n.CreatedAt,
		})
	}
	return out
}

// findSources is the catalogue the index maintainer reads. The live readers are
// the ones /api/search scans, so the index and the legacy scan name the same logs.
// There is no archived reader: a deleted chat's log is never indexed (U-5).
func (a *app) findSources() findindex.Sources {
	return findindex.Sources{
		DataDir: filepath.Dir(a.uiPath), // the data directory holds ui.json
		Notes:   a.notes,
		UI:      a.uiPath,
		ReadUI:  a.searchBookmarks,
		Live:    func() []findindex.ChatSource { return a.findChats(a.liveCatalog()) },
	}
}

// findChats converts catalogue sources into the chat sources the index reads.
func (a *app) findChats(srcs []searchSource) []findindex.ChatSource {
	out := make([]findindex.ChatSource, 0, len(srcs))
	for _, s := range srcs {
		cs := findindex.ChatSource{Path: s.path, Title: s.title, Created: s.created,
			LegacyRef: s.legacyRef, Archived: s.kind == "archived"}
		if s.kind == "live" {
			cs.Node, cs.AssetsRoot = s.id, a.assetsDir
		} else {
			cs.Agent, cs.Forkable = s.agent, s.forkable
		}
		out = append(out, cs)
	}
	return out
}

// readLogMeta returns a log's meta header, or nil for a header-less/unreadable
// log. It streams only the leading lines — the header is the first record by
// construction — and is defensive: a missing file or a torn/malformed line is
// skipped, never an error. It stops at the first successfully-parsed record,
// since a non-meta first record means the log has no header.
func readLogMeta(path string) *sessionlog.MetaEvent {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), searchBytesCap)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev sessionlog.Event
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.T == "meta" {
			return ev.Meta
		}
		return nil
	}
	return nil
}

// dirExists reports whether path is an existing directory — the dir-gone guard
// on fork eligibility.
func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// handleSearch answers GET /api/search?q= with the corpus matches grouped by
// chat and ordered by recency. A query shorter than minSearchQuery returns an
// empty result (the field is searched live as the user types), never an error;
// everything downstream is defensive — a missing log, a torn line, an
// unparseable ui.json all degrade to fewer hits, never a 500.
func (a *app) handleSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	raw := r.URL.Query().Get("q")
	q := strings.TrimSpace(raw)
	// Legacy groups keep the 128-rune clamp; find parses the whole input.
	if qr := []rune(q); len(qr) > maxSearchQuery {
		q = string(qr[:maxSearchQuery])
	}
	ctx := r.Context()
	vis := findVisitOf(r, time.Now())
	query := findquery.Parse(raw, vis.env)
	run := a.findRunner()
	if run == nil || run.Status() != findindex.StatusOK {
		resp := a.searchScan(ctx, q)
		resp.Find = findColdAnswer(query, vis, resp.Groups, resp.Partial)
		writeJSON(w, resp)
		return
	}
	chats := run.Chats()
	if vis.opt.HasOrigin {
		vis.opt.Origin = resolveOrigin(vis.opt.Origin, chats)
	}
	if p := originLog(vis.opt.Origin, chats); vis.opt.HasOrigin && p != "" {
		_, _ = run.TopUp(vis.env.Now, p) // the origin's newest turn, before the query
	}
	res, err := run.Search(ctx, query, vis.opt)
	if err != nil {
		return // cancelled: nothing is published
	}
	heads := chatHeads(a.searchCatalog())
	markArchivedCandidates(res.Candidates, chats, heads)
	page := res.Rows
	for _, sec := range res.Sections {
		page = append(page, sec.Rows...)
	}
	resp := searchResponseJSON{Query: q, Groups: []searchGroupJSON{}, Partial: res.Partial}
	if n := len([]rune(strings.TrimSpace(raw))); n >= minSearchQuery && n <= maxSearchQuery {
		var capped bool
		resp.Groups, capped = legacyGroups(page, heads)
		resp.Partial = resp.Partial || capped
	}
	resp.Find = findWarmAnswer(res, query, vis, heads)
	writeJSON(w, resp)
}

// searchScan answers q from a scan of every log, as the search did before the
// index: the legacy groups and their partial flag. It serves until the first
// generation is published.
func (a *app) searchScan(ctx context.Context, q string) searchResponseJSON {
	resp := searchResponseJSON{Query: q, Groups: []searchGroupJSON{}}
	if len([]rune(q)) < minSearchQuery {
		return resp
	}

	opt := sessionlog.ScanOptions{
		Before: searchCtxBefore, After: searchCtxAfter,
		MaxHits: searchHitsPerFile, MaxBytes: searchBytesCap,
	}

	// groups keyed by a stable identity: live node id, archived uid/legacy path,
	// or the "bookmarks" bucket. liveSrc lets a bookmark fold into its owning live chat's
	// group even when that chat produced no text hit of its own.
	groups := map[string]*searchGroupJSON{}
	liveSrc := map[string]searchSource{}
	partial := false

	order := func(g *searchGroupJSON, t time.Time) {
		if t.After(g.newest) {
			g.newest = t
		}
	}

	catalog := a.searchCatalog()
	for _, src := range catalog {
		if src.kind == "live" {
			liveSrc[src.id] = src
		}
	}
	filesScanned, totalHits := 0, 0
	for _, src := range catalog {
		// Stop scanning once a global cap is met — the discipline that keeps the
		// no-cache scan bounded even against a large archive: files scanned and
		// total hits are hard ceilings, and tripping either marks the result partial.
		if filesScanned >= searchMaxFiles || totalHits >= searchMaxHitsTotal {
			partial = true
			break
		}
		// An aborted request (a superseded keystroke) stops the scan server-side,
		// not just in the browser — the load the debounce/abort machinery targets.
		if ctx.Err() != nil {
			partial = true
			break
		}
		filesScanned++
		res := sessionlog.ScanLogCtx(ctx, src.path, q, opt)
		if res.Partial {
			partial = true
		}
		if len(res.Hits) == 0 {
			continue
		}
		// Trim this file's hits to the remaining total-hit budget so the response
		// never carries more than searchMaxHitsTotal log hits (the per-file cap
		// alone lets the last scanned file overshoot the global ceiling). ScanLog
		// appends in file (oldest-first) order, and the per-group sort below is
		// newest-first, so keep the *tail* — discarding the budget overflow from
		// the oldest hits leaves the newest (most useful) matches intact.
		if remaining := searchMaxHitsTotal - totalHits; len(res.Hits) > remaining {
			res.Hits = res.Hits[len(res.Hits)-remaining:]
			partial = true
		}
		totalHits += len(res.Hits)
		key, uid := src.id, res.UID
		if src.kind == "archived" {
			if uid == "" {
				uid = "legacy:" + src.legacyRef
			}
			key = uid
		}
		// Forkability: a live group forks the in-memory node (src.forkable is the
		// authoritative dir-exists affordance), so it must NOT be gated on the log's
		// on-disk UID — a header-less/UID-less log would otherwise report the same
		// live node non-forkable here yet forkable via a folded bookmark (below). The
		// UID gate is meaningful only for archived groups, which fork from the log.
		forkable := src.forkable
		if src.kind == "archived" {
			forkable = forkable && uid != "" && !strings.HasPrefix(uid, "legacy:")
		}
		g := &searchGroupJSON{
			Kind: src.kind, ID: src.id, UID: uid,
			Title: src.title, LaneID: src.laneID, Agent: src.agent,
			Forkable: forkable, archived: src.archived,
		}
		for _, h := range res.Hits {
			g.Hits = append(g.Hits, searchHitJSON{
				Role: h.Role, Segment: h.Segment, Record: h.Record, Time: h.Time,
				Before: h.Before, Match: h.Match, After: h.After,
			})
			order(g, parseSearchTime(h.Time))
		}
		groups[key] = g
	}

	// Bookmarks: fold into the owning live chat when it matched or exists; otherwise
	// the "Bookmarks" bucket. A bookmark referencing a live node that produced no log hit
	// still needs a group, so create the live group on demand from its source.
	for _, bookmark := range a.searchBookmarks() {
		b, m, af, ok := searchExcerpt(bookmark.Text, q)
		if !ok {
			continue
		}
		hit := searchHitJSON{
			Role: "bookmark", BookmarkID: bookmark.T, Time: bookmark.T, TurnTime: bookmark.TurnTime,
			UID: bookmark.UID, Segment: bookmark.Segment, Record: bookmark.Record,
			Before: b, Match: m, After: af,
		}
		var g *searchGroupJSON
		if src, ok := liveSrc[bookmark.Node]; bookmark.Node != "" && ok {
			g = groups[bookmark.Node]
			if g == nil {
				g = &searchGroupJSON{
					Kind: "live", ID: src.id, Title: src.title,
					LaneID: src.laneID, Agent: src.agent, Forkable: src.forkable,
				}
				groups[bookmark.Node] = g
			}
		}
		if g == nil {
			g = groups["bookmarks"]
			if g == nil {
				g = &searchGroupJSON{Kind: "bookmarks", Title: "Bookmarks"}
				groups["bookmarks"] = g
			}
		}
		g.Hits = append(g.Hits, hit)
		order(g, parseSearchTime(bookmark.T))
	}

	for _, g := range groups {
		sort.SliceStable(g.Hits, func(i, j int) bool {
			return parseSearchTime(g.Hits[i].Time).After(parseSearchTime(g.Hits[j].Time))
		})
		// Per-group hit cap: applied after the log+bookmark merge so a single chat can't
		// dominate the feed. The newest hits survive (the sort above is newest-first).
		if len(g.Hits) > searchHitsPerGroup {
			g.Hits = g.Hits[:searchHitsPerGroup]
			partial = true
		}
		resp.Groups = append(resp.Groups, *g)
	}
	sort.SliceStable(resp.Groups, func(i, j int) bool {
		return resp.Groups[i].newest.After(resp.Groups[j].newest)
	})
	if len(resp.Groups) > searchMaxGroups {
		resp.Groups = resp.Groups[:searchMaxGroups]
		partial = true
	}
	resp.Partial = partial
	return resp
}

// resolveOrigin names the frozen origin among a generation's chats (G6-5). A
// "node:<id>" origin is that live node, headed or not. A bare origin is the chat's
// uid when a chat has it; otherwise it is the id of a header-less live node.
func resolveOrigin(ref findindex.ChatRef, chats []findindex.ChatInfo) findindex.ChatRef {
	for _, c := range chats {
		if ref.UID != "" && c.Ref.UID == ref.UID || ref.Node != "" && c.Ref.Node == ref.Node {
			return c.Ref
		}
	}
	if ref.UID != "" {
		return findindex.ChatRef{Node: ref.UID}
	}
	return ref
}

// markArchivedCandidates flags each candidate of an ambiguous title whose live
// node is in the Activities Archived tab, the same flag the rows carry.
func markArchivedCandidates(cands []findindex.Candidate, chats []findindex.ChatInfo, heads map[string]searchSource) {
	for i := range cands {
		for _, c := range chats {
			if c.Ref.Key() == cands[i].Key && heads[chatRefKey(c.Ref)].archived {
				cands[i].Archived = true
			}
		}
	}
}

// chatHeads indexes the catalogue by chatRefKey: the chat header of a find row
// or a legacy group.
func chatHeads(cat []searchSource) map[string]searchSource {
	heads := make(map[string]searchSource, len(cat))
	for _, s := range cat {
		if s.kind == "live" {
			heads["node:"+s.id] = s
		} else {
			heads[s.uid] = s
		}
	}
	return heads
}

// searchBookmarks reads ui.json through the narrow defensive reader. Any failure —
// missing file, invalid JSON, bookmarks not an array — yields no bookmarks, never an
// error: the server treats the client-owned document as untrusted input.
func (a *app) searchBookmarks() []findindex.Bookmark {
	if a.uiPath == "" {
		return nil
	}
	b, err := os.ReadFile(a.uiPath)
	if err != nil {
		return nil
	}
	var doc struct {
		Bookmarks []findindex.Bookmark `json:"bookmarks"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return nil
	}
	return doc.Bookmarks
}

// searchExcerpt runs ScanLog's excerpt window over a single string (a bookmark's
// text), returning the escaped-later before/match/after spans, or ok=false when
// the query is absent.
func searchExcerpt(text, query string) (before, match, after string, ok bool) {
	res := sessionlog.ScanString(text, query, searchCtxBefore, searchCtxAfter)
	if !res.OK {
		return "", "", "", false
	}
	return res.Before, res.Match, res.After, true
}

// parseSearchTime parses an RFC3339 stamp for recency ordering, tolerating the
// nanosecond and second-precision variants both transports emit. An unparseable
// or empty stamp sorts oldest (zero time).
func parseSearchTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}
