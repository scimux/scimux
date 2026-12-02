package app

import (
	"sort"
	"strings"

	"github.com/scimux/scimux/internal/findindex"
)

// Legacy group caps: the pre-find shape of groups.
const (
	legacyHitsPerGroup = 20
	legacyMaxGroups    = 50
)

// legacyGroups regroups one find page's rows into the pre-find groups shape:
// kinds live|archived|bookmarks, roles, addresses, per-group cap 20 and group
// cap 50. Chat-title and note rows are left out; an old page cannot render them.
// It is the only producer of groups from the index.
//
// Legacy groups for pre-find pages; remove with the follow-up in FINAL.md.
func legacyGroups(rows []findindex.Row, heads map[string]searchSource) ([]searchGroupJSON, bool) {
	byKey := map[string]*searchGroupJSON{}
	var groups []*searchGroupJSON
	for _, r := range rows {
		if r.Kind == findindex.KindChat || r.Kind == findindex.KindNote {
			continue
		}
		key := chatRefKey(r.Chat)
		if r.Kind == findindex.KindBookmark && (r.Chat.Node == "" || r.Chat.Archived) {
			key = "bookmarks"
		}
		g := byKey[key]
		if g == nil {
			g = legacyHeader(key, r.Chat, heads)
			byKey[key] = g
			groups = append(groups, g)
		}
		g.Hits = append(g.Hits, legacyHit(r))
		if t := parseSearchTime(r.Time); t.After(g.newest) {
			g.newest = t
		}
	}
	capped := false
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].newest.After(groups[j].newest) })
	if len(groups) > legacyMaxGroups {
		groups, capped = groups[:legacyMaxGroups], true
	}
	out := make([]searchGroupJSON, 0, len(groups))
	for _, g := range groups {
		sort.SliceStable(g.Hits, func(i, j int) bool {
			return parseSearchTime(g.Hits[i].Time).After(parseSearchTime(g.Hits[j].Time))
		})
		if len(g.Hits) > legacyHitsPerGroup {
			g.Hits, capped = g.Hits[:legacyHitsPerGroup], true
		}
		out = append(out, *g)
	}
	return out, capped
}

// legacyHeader is the empty group of one key, with the chat's catalogue header.
func legacyHeader(key string, c findindex.ChatRef, heads map[string]searchSource) *searchGroupJSON {
	if key == "bookmarks" {
		return &searchGroupJSON{Kind: "bookmarks", Title: "Bookmarks", Hits: []searchHitJSON{}}
	}
	src := heads[key]
	g := &searchGroupJSON{Kind: "live", ID: c.Node, Title: src.title, LaneID: src.laneID, Agent: src.agent,
		Forkable: src.forkable, Hits: []searchHitJSON{}}
	if c.Archived || c.Node == "" {
		g.Kind, g.ID, g.UID = "archived", "", c.UID
		g.Forkable = src.forkable && c.UID != "" && !strings.HasPrefix(c.UID, "legacy:")
	}
	return g
}

// legacyHit is one row as a pre-find hit.
func legacyHit(r findindex.Row) searchHitJSON {
	h := searchHitJSON{Role: legacyRole(r), Segment: r.Address.Segment, Record: r.Address.Record, Time: r.Time,
		Before: r.Excerpt.Before, Match: r.Excerpt.Match, After: r.Excerpt.After}
	if r.Kind == findindex.KindBookmark {
		h.BookmarkID, h.UID = r.ID, r.Address.SourceUID
	}
	return h
}

// legacyRole is the pre-find role of a row.
func legacyRole(r findindex.Row) string {
	switch r.Kind {
	case findindex.KindFile:
		return "asset"
	case findindex.KindBookmark:
		return "bookmark"
	}
	return r.Role
}
