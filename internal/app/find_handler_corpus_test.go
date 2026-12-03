package app

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/findindex"
)

// TestFindCorpusHandlerLatency times GET /api/search through the real handler
// (httptest, JSON encoding included) on a private copy of the corpus named by
// SCIMUX_FIND_INDEX_CORPUS, with the index published first (a warm server).
// Every G4a query class runs 30 times, plus a resolvable title-scope class. The
// bound (G5): p95 <= 40 ms and max <= 60 ms per class. It reports every class
// with its response size.
func TestFindCorpusHandlerLatency(t *testing.T) {
	root := findIndexCorpusRoot(t)
	work := findCorpusWorkCopy(t, root)
	a := newFindCorpusApp(t, work)
	r := findindex.NewRunner(a.findSources())
	if _, err := r.Tick(time.Now()); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	a.setFindRunner(r)

	// Classes flagged with an origin (the G4a rule) send the first live chat as
	// the frozen origin, so the here-scope class reads the origin as a client does.
	// The origin is the uid a row names its chat by: a headed log is keyed by its
	// uid, so node:<id> would match nothing. The first live chat with a header.
	origin := ""
	for _, live := range a.liveCatalog() {
		if m := readLogMeta(live.path); m != nil && m.UID != "" {
			origin = "&origin=" + url.QueryEscape(m.UID)
			break
		}
	}
	var urls []string
	for _, c := range findIndexClasses {
		u := "/api/search?q=" + url.QueryEscape(c.text)
		if c.origin {
			u += origin
		}
		urls = append(urls, c.text+"|"+u)
	}
	urls = append(urls, findTitleScopeQuery(t, a)+"|"+"/api/search?q="+url.QueryEscape(findTitleScopeQuery(t, a)))
	const samples = 30
	for _, entry := range urls {
		name, target := entry[:strings.IndexByte(entry, '|')], entry[strings.IndexByte(entry, '|')+1:]
		if strings.HasPrefix(name, "in:here") {
			// The here-scope class must answer rows from a real origin: an origin
			// the index does not match answers nothing, and timing that is not the class.
			rec := httptest.NewRecorder()
			a.handleSearch(rec, httptest.NewRequest("GET", target, nil))
			var out findAnswer
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Find == nil ||
				len(out.Find.Rows) == 0 && len(out.Find.Sections) == 0 {
				t.Errorf("%s: the origin answers no rows; the class must run with a real origin", name)
			}
		}
		durs := make([]time.Duration, 0, samples)
		size := 0
		for i := 0; i < samples; i++ {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("GET", target, nil)
			start := time.Now()
			a.handleSearch(rec, req)
			durs = append(durs, time.Since(start))
			if rec.Code != 200 {
				t.Fatalf("%s: code %d", name, rec.Code)
			}
			size = rec.Body.Len()
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		p95, max := findPercentile(durs, 0.95), durs[len(durs)-1]
		t.Logf("class %-22q p95 %s max %s response %d bytes; %s", name, p95, max, size, findFormatSamples(durs))
		if p95 > 40*time.Millisecond || max > 60*time.Millisecond {
			t.Errorf("class %q: p95 %s max %s, the bound is p95 <= 40 ms and max <= 60 ms", name, p95, max)
		}
	}
}

// findTitleScopeQuery is a title scope that resolves to exactly one chat, with
// a term the chat carries. The title is taken through the handler, so the
// class is answered the way a client asks it.
func findTitleScopeQuery(t *testing.T, a *app) string {
	t.Helper()
	count := map[string]int{}
	for _, s := range a.searchCatalog() {
		count[s.title]++
	}
	var titles []string
	for title, n := range count {
		if n == 1 && title != "" {
			titles = append(titles, title)
		}
	}
	sort.Strings(titles)
	for _, title := range titles {
		q := fmt.Sprintf("in:%q retry", title)
		rec := httptest.NewRecorder()
		a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape(q), nil))
		var out findAnswer
		if rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &out) == nil && out.Find != nil && out.Find.Status == "ok" {
			return q
		}
	}
	t.Fatal("no unique chat title resolves")
	return ""
}
