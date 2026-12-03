package findquery

import (
	"strings"
	"time"
)

// titlePairs are the delimiters a chat title may be written with, in preference
// order. A title is quoted with the first pair whose closer it does not contain,
// so the closer cannot end the quote early. An in: value takes single quotes.
var titlePairs = [][2]string{{`"`, `"`}, {"“", "”"}, {"‘", "’"}, {"'", "'"}}

// textPairs are the delimiters free text may be written with. Single quotes are
// ordinary characters there (see closerFor), so they are not offered.
var textPairs = [][2]string{{`"`, `"`}, {"“", "”"}}

// Canonical renders q as one deterministic string: type filters, the chat
// scope, the bounds in local or explicit time, then the terms. A type filter
// for a format is written with its implied file kind, and a bound keeps the
// precision it was written with, so parsing the string under the same Env
// yields the same filters and terms.
func (q Query) Canonical() string {
	var parts []string
	if q.People != "" {
		parts = append(parts, peopleKeyText(q.People)+":")
	}
	for _, k := range q.Kinds {
		parts = append(parts, "type:"+string(k))
	}
	for _, f := range q.Formats {
		parts = append(parts, "type:"+string(f))
	}
	switch q.Scope.Kind {
	case ScopeHere:
		parts = append(parts, "in:here")
	case ScopeTitle:
		parts = append(parts, "in:"+titleText(q.Scope))
	}
	if q.From.Set {
		parts = append(parts, "from:"+boundText(q.From, false))
	}
	if q.Until.Set {
		parts = append(parts, "until:"+boundText(q.Until, true))
	}
	if q.Terms != "" {
		parts = append(parts, termsText(q.Terms))
	}
	return strings.Join(parts, " ")
}

// peopleKeyText is the key that writes a People scope: groups: for the group
// scope (the singular group: is read but never written), people: otherwise.
func peopleKeyText(scope string) string {
	if scope == "group" {
		return "groups"
	}
	return scope
}

// titleText writes a title as it was read: bare when it came unquoted, else
// inside a pair whose closer the title does not contain.
func titleText(s Scope) string {
	if !s.Quoted {
		return s.Title
	}
	open, closer, ok := choosePair(s.Title, titlePairs)
	if !ok {
		return s.Title
	}
	return open + s.Title + closer
}

// boundText writes a bound at its own precision. A calendar day is written as
// its date, with an until written as the last named day (its exclusive end
// minus one day). Clock and datetime values carry an explicit offset, so the
// instant survives an ambiguous local time.
func boundText(b Bound, isUntil bool) string {
	switch b.Precision {
	case PrecisionDay:
		t := b.Time
		if isUntil {
			y, m, d := t.Date()
			t = time.Date(y, m, d-1, 0, 0, 0, 0, t.Location())
		}
		return t.Format("2006-01-02")
	case PrecisionSecond:
		return b.Time.Format(withOffset(b.Time, "2006-01-02T15:04:05-07:00"))
	}
	return b.Time.Format(withOffset(b.Time, "2006-01-02T15:04-07:00"))
}

// withOffset adds the offset's seconds to a layout when the zone has them, so
// the written instant is exact (pre-1900 local mean times are not whole minutes).
func withOffset(t time.Time, layout string) string {
	if _, off := t.Zone(); off%60 != 0 {
		return layout + ":00"
	}
	return layout
}

// termsText writes the terms bare when they parse back unchanged as words. A
// text that holds a colon, a quote, or whitespace other than single spaces is
// quoted, so no word can read as a key or a quote, and inner spacing survives.
func termsText(terms string) string {
	if !strings.ContainsAny(terms, `":“”‘’'`) && strings.Join(strings.Fields(terms), " ") == terms {
		return terms
	}
	open, closer, ok := choosePair(terms, textPairs)
	if !ok {
		return terms
	}
	return open + terms + closer
}

// choosePair returns the first of pairs whose closer text does not contain.
func choosePair(text string, pairs [][2]string) (string, string, bool) {
	for _, pr := range pairs {
		if !strings.Contains(text, pr[1]) {
			return pr[0], pr[1], true
		}
	}
	return "", "", false
}
