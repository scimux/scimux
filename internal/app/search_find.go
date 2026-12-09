package app

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/findquery"
)

// findClockSlack bounds the visit clock a client may send: within 24 h of the
// server's clock, else the server's clock is used.
const findClockSlack = 24 * time.Hour

// findAnswerJSON is the additive find object of GET /api/search (D5). A page
// that predates it ignores it and renders groups.
type findAnswerJSON struct {
	Status      string                 `json:"status"`
	Generation  uint64                 `json:"generation"`
	Zone        string                 `json:"zone"`
	ZoneInvalid bool                   `json:"zone_invalid"`
	Tokens      []findTokenJSON        `json:"tokens"`
	Corrections []findquery.Correction `json:"corrections"`
	Total       int                    `json:"total"`
	Candidates  []findindex.Candidate  `json:"candidates,omitempty"`
	Sections    []findSectionJSON      `json:"sections,omitempty"`
	Rows        []findRowJSON          `json:"rows"`
	Next        string                 `json:"next,omitempty"`
	Partial     bool                   `json:"partial"`
	// Newer is how many matches the current generation has beyond this
	// snapshot. Zero on the current generation, and then the field is absent.
	Newer int `json:"newer,omitempty"`
}

// findSectionJSON is one group of the grouped view; More counts the rows the
// page does not show (This chat shows three).
type findSectionJSON struct {
	Name  string        `json:"name"`
	Total int           `json:"total"`
	More  int           `json:"more"`
	Next  string        `json:"next,omitempty"`
	Rows  []findRowJSON `json:"rows"`
	// Newer is how many matches the current generation has in this section
	// beyond the snapshot. Zero on the current generation, and then absent.
	Newer int `json:"newer,omitempty"`
}

// findRowJSON is one hit: kind, stable id, evidence field, raw excerpt, owning
// chat, address, file version (files) and the stored time.
type findRowJSON struct {
	Kind       string              `json:"kind"`
	ID         string              `json:"id"`
	Field      string              `json:"field"`
	Title      string              `json:"title,omitempty"`
	Section    string              `json:"section,omitempty"`
	Excerpt    findindex.Excerpt   `json:"excerpt"`
	Chat       findChatJSON        `json:"chat"`
	Address    findindex.Address   `json:"address"`
	File       *findindex.FileInfo `json:"file,omitempty"`
	Owner      *findindex.Address  `json:"owner,omitempty"`
	Time       string              `json:"time"`
	Activity   string              `json:"activity,omitempty"`
	Bookmarked bool                `json:"bookmarked"`
	People     *findPeopleJSON     `json:"people,omitempty"`
}

// findChatJSON names the chat that owns a row.
type findChatJSON struct {
	Kind     string `json:"kind,omitempty"`
	Node     string `json:"node,omitempty"`
	UID      string `json:"uid,omitempty"`
	Title    string `json:"title"`
	Archived bool   `json:"archived"`
}

// findVisit is what one request says about its visit.
type findVisit struct {
	env     findquery.Env
	opt     findindex.Options
	zone    string
	badZone bool
}

// findVisitOf reads the optional visit parameters: now (the clock snapshot of
// the visit), tz (an IANA zone), origin (the frozen chat), cursor and chat (a
// candidate's chat key, which scopes the answer; G10F-2).
func findVisitOf(r *http.Request, server time.Time) findVisit {
	v := r.URL.Query()
	vis := findVisit{env: findquery.Env{Now: server, Loc: time.UTC}, zone: "UTC"}
	if now, err := time.Parse(time.RFC3339Nano, v.Get("now")); err == nil && now.Sub(server).Abs() <= findClockSlack {
		vis.env.Now = now
	}
	if tz := v.Get("tz"); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			vis.env.Loc, vis.zone = loc, loc.String()
		} else {
			vis.badZone = true
		}
	}
	if o := v.Get("origin"); o != "" {
		vis.env.HasOrigin, vis.opt.HasOrigin = true, true
		if node, ok := strings.CutPrefix(o, "node:"); ok {
			vis.opt.Origin = findindex.ChatRef{Node: node}
		} else {
			vis.opt.Origin = findindex.ChatRef{UID: o}
		}
	}
	vis.opt.Before, vis.opt.After, vis.opt.Cursor = searchCtxBefore, searchCtxAfter, v.Get("cursor")
	vis.opt.Chat = v.Get("chat")
	return vis
}

// findStatus maps the index's answer status to the find contract.
func findStatus(s findindex.Status, partial bool) string {
	switch s {
	case findindex.StatusOK, findindex.StatusEmpty:
		if partial {
			return "partial"
		}
		return "ok"
	case findindex.StatusBadCursor:
		return "invalid"
	}
	return string(s)
}

// findWarmAnswer is the find object once a generation is published.
func findWarmAnswer(res findindex.Result, q findquery.Query, vis findVisit, heads map[string]searchSource) *findAnswerJSON {
	ans := &findAnswerJSON{Status: findStatus(res.Status, res.Partial), Generation: res.Gen,
		Zone: vis.zone, ZoneInvalid: vis.badZone, Tokens: tokensOf(q), Corrections: correctionsOf(q),
		Total: res.Total, Candidates: res.Candidates, Next: res.Next, Partial: res.Partial,
		Newer: res.Newer, Rows: rowsJSON(res.Rows, heads, res.Activity)}
	for _, s := range res.Sections {
		ans.Sections = append(ans.Sections, findSectionJSON{Name: s.Name, Total: s.Total,
			More: s.Total - len(s.Rows), Next: s.Next, Newer: s.Newer,
			Rows: rowsJSON(s.Rows, heads, res.Activity)})
	}
	return ans
}

// findColdAnswer is the find object before the first generation: indexing, the
// scan's first page as flat rows, and no cursor.
func findColdAnswer(q findquery.Query, vis findVisit, groups []searchGroupJSON, partial bool) *findAnswerJSON {
	return &findAnswerJSON{Status: "indexing", Zone: vis.zone, ZoneInvalid: vis.badZone,
		Tokens: tokensOf(q), Corrections: correctionsOf(q), Partial: partial, Rows: coldRows(groups)}
}

// findTokenJSON is one token of the answer. An applied from: or until: token also
// carries the instant the index evaluates (UTC) and the precision it was written
// at, so the browser labels the interval from the server's resolution.
type findTokenJSON struct {
	findquery.Token
	Resolved *findBoundJSON `json:"resolved,omitempty"`
}

// findBoundJSON is one resolved bound: From inclusive, Until exclusive.
type findBoundJSON struct {
	Time      string `json:"time"`
	Precision string `json:"precision"`
}

// tokensOf keeps the JSON array empty rather than null, and resolves each applied
// from: and until: token to its bound.
func tokensOf(q findquery.Query) []findTokenJSON {
	out := make([]findTokenJSON, 0, len(q.Tokens))
	for _, t := range q.Tokens {
		tj := findTokenJSON{Token: t}
		if t.Status == findquery.StatusOK {
			switch strings.ToLower(t.Key) {
			case "from":
				tj.Resolved = boundOf(q.From)
			case "until":
				tj.Resolved = boundOf(q.Until)
			}
		}
		out = append(out, tj)
	}
	return out
}

// boundOf is the resolved form of a set bound, nil when it is not set.
func boundOf(b findquery.Bound) *findBoundJSON {
	if !b.Set {
		return nil
	}
	return &findBoundJSON{Time: b.Time.UTC().Format(time.RFC3339), Precision: string(b.Precision)}
}

func correctionsOf(q findquery.Query) []findquery.Correction {
	if q.Corrections == nil {
		return []findquery.Correction{}
	}
	return q.Corrections
}

// rowsJSON presents the rows of one answer; a chat row carries its chat's last
// activity from act (the generation's table), when it has one.
func rowsJSON(rows []findindex.Row, heads map[string]searchSource, act map[string]time.Time) []findRowJSON {
	out := make([]findRowJSON, 0, len(rows))
	for _, r := range rows {
		row := findRowJSON{Kind: string(r.Kind), ID: r.ID, Field: r.Field, Title: r.Title,
			Section: r.Section, Excerpt: r.Excerpt, Chat: findChatOf(r.Chat, heads), Address: r.Address,
			File: r.File, Owner: r.Owner, Time: r.Time, Activity: activityOf(r, act), Bookmarked: r.Bookmarked}
		if r.People != "" {
			row.People = peopleJSONOf(r)
		}
		out = append(out, row)
	}
	return out
}

// activityOf is a chat row's last activity in RFC 3339 (UTC); "" for other rows
// and for a chat the table holds no message for.
func activityOf(r findindex.Row, act map[string]time.Time) string {
	if r.Kind != findindex.KindChat {
		return ""
	}
	t, ok := act[r.Chat.Key()]
	if !ok {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func findChatOf(c findindex.ChatRef, heads map[string]searchSource) findChatJSON {
	if c.Node == "" && c.UID == "" {
		return findChatJSON{}
	}
	h := heads[chatRefKey(c)]
	kind := "live"
	if _, ok := c.PeopleCopy(); ok {
		kind = "people"
	}
	return findChatJSON{Kind: kind, Node: c.Node, UID: c.UID, Title: h.title, Archived: h.archived}
}

// chatRefKey is the key a chat's catalogue entry is found under.
func chatRefKey(c findindex.ChatRef) string {
	if c.Node != "" {
		return "node:" + c.Node
	}
	return c.UID
}

// coldRows maps the scan's first page to flat find rows (message, file and
// bookmark hits only), each with an id made of the chat and the ordinal pair.
func coldRows(groups []searchGroupJSON) []findRowJSON {
	out := []findRowJSON{}
	for _, g := range groups {
		chat := findChatJSON{Kind: g.Kind, Node: g.ID, UID: g.UID, Title: g.Title, Archived: g.archived}
		for _, h := range g.Hits {
			row := findRowJSON{Kind: "message", Field: "text", Time: h.Time, Chat: chat,
				Excerpt: findindex.Excerpt{Before: h.Before, Match: h.Match, After: h.After},
				Address: findindex.Address{Segment: h.Segment, Record: h.Record},
				ID:      fmt.Sprintf("%s/%d/%d", chatRefKey(findindex.ChatRef{Node: g.ID, UID: g.UID}), h.Segment, h.Record)}
			switch h.Role {
			case "asset":
				row.Kind, row.Field = "file", "filename"
			case "bookmark":
				row.Kind, row.Bookmarked = "bookmark", true
			}
			out = append(out, row)
			if len(out) == findindex.DefaultLimit {
				return out
			}
		}
	}
	return out
}

// originLog is the log of the frozen origin chat, "" when the generation holds no
// such chat. A node origin names a live chat; a uid origin names the chat whose
// identity is that uid (a live chat's header uid, an archived chat's uid). The
// query-time top-up reads that log before the query runs.
func originLog(ref findindex.ChatRef, chats []findindex.ChatInfo) string {
	if _, ok := ref.PeopleCopy(); ok {
		return ref.UID // a People origin is topped up by its copy's key, not a log
	}
	for _, c := range chats {
		if ref.Node != "" && c.Ref.Node == ref.Node || ref.Node == "" && ref.UID != "" && c.Ref.UID == ref.UID {
			return c.Path
		}
	}
	return ""
}

// findRunner is the index the split runtime published, nil until it starts.
func (a *app) findRunner() *findindex.Runner { return a.findIdx.Load() }

// setFindRunner is the split runtime's hand-over of the index runner.
func (a *app) setFindRunner(r *findindex.Runner) { a.findIdx.Store(r) }
