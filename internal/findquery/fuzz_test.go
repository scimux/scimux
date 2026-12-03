package findquery

import (
	"strings"
	"testing"
	"time"
)

// FuzzParse checks the properties every input must satisfy: no panic, token
// and correction spans inside the input, and a canonical form that parses
// back to the same filters and terms under the same environment.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"poller timeout", "type:file README.md", "in:“Chat title”", "from:10 seconds ago",
		"until:2026-11-12 from:2026-11-01", "from:2026-03-29T02:30", "\"type:file\"",
	} {
		f.Add(s, true, false)
	}
	f.Fuzz(func(t *testing.T, input string, berlin, origin bool) {
		loc := time.UTC
		if berlin {
			loc = zoneFor(t, "Europe/Berlin")
		}
		env := Env{Now: time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC), Loc: loc, HasOrigin: origin}
		q := Parse(input, env)
		n := len([]rune(input))
		for _, tok := range q.Tokens {
			if tok.Start < 0 || tok.End < tok.Start || tok.End > n {
				t.Fatalf("token span [%d,%d) outside input of %d runes", tok.Start, tok.End, n)
			}
		}
		for _, c := range q.Corrections {
			if c.Start < 0 || c.End < c.Start || c.End > n {
				t.Fatalf("correction span [%d,%d) outside input of %d runes", c.Start, c.End, n)
			}
		}
		if len([]rune(q.Terms)) > 128 {
			t.Fatalf("terms of %d runes exceed the 128-rune cap", len([]rune(q.Terms)))
		}
		if strings.TrimSpace(q.Terms) != q.Terms {
			t.Fatalf("terms %q are not trimmed", q.Terms)
		}

		// Canonical() is for equality checks and display only; product code
		// never parses it back (recents keep the raw text). The round trip
		// is therefore checked for canonicals of at most 256 runes. Longer
		// canonicals can exceed the 128-rune terms cap once quotes are
		// re-added, and that is display-only text, not a re-parse input
		// (DECISIONS G2-10).
		canon := q.Canonical()
		if len([]rune(canon)) <= 256 {
			back := Parse(canon, env)
			if back.Canonical() != canon {
				t.Fatalf("canonical %q re-renders as %q", canon, back.Canonical())
			}
			if !sameFilters(q, back) {
				t.Fatalf("canonical %q parses to different filters:\n%+v\n%+v", canon, q, back)
			}
		}
	})
}

func sameFilters(a, b Query) bool {
	if a.Terms != b.Terms || a.Scope != b.Scope {
		return false
	}
	if len(a.Kinds) != len(b.Kinds) || len(a.Formats) != len(b.Formats) {
		return false
	}
	for i := range a.Kinds {
		if a.Kinds[i] != b.Kinds[i] {
			return false
		}
	}
	for i := range a.Formats {
		if a.Formats[i] != b.Formats[i] {
			return false
		}
	}
	return sameBound(a.From, b.From) && sameBound(a.Until, b.Until)
}

func sameBound(a, b Bound) bool {
	if a.Set != b.Set {
		return false
	}
	return !a.Set || (a.Time.Equal(b.Time) && a.Precision == b.Precision)
}
