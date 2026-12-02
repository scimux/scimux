package findquery

import (
	"strings"
	"testing"
	"time"
)

// TestConditionOutcomes drives the compound conditions and switch cases of the
// grammar to both outcomes. Each row names what it exercises; the branch
// ledger (g2-branch-ledger.txt) points at these rows and the shared fixture.
func TestConditionOutcomes(t *testing.T) {
	now := time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC)
	env := Env{Now: now, Loc: time.UTC, HasOrigin: true}
	rows := []struct {
		name      string
		input     string
		canonical string
		codes     string // comma-separated correction codes, empty for none
		terms     string
	}{
		// keyAt: a bare colon at a word start is literal text.
		{"colon-only-is-literal", ":", `":"`, "", ":"},
		{"colon-start-is-literal", ":x", `":x"`, "", ":x"},
		// keyAt: an unknown word with a colon is literal, and a known shortcut
		// is recognised with no colon-only special case.
		{"unknown-key-is-literal", "word:x", `"word:x"`, "", "word:x"},
		// readValue: an empty value before a space or at the end.
		{"empty-value-before-space", "type: poller", "poller", "", "poller"},
		// offsets: the sign and each field of an explicit offset.
		{"negative-offset", "from:2026-11-01T10:00-05:00", "from:2026-11-01T10:00-05:00", "", ""},
		{"offset-minute-60-invalid", "from:2026-11-01T10:00+00:60", "", "invalid_date", ""},
		{"offset-second-60-invalid", "from:2026-11-01T10:00+00:00:60", "", "invalid_date", ""},
		{"offset-with-seconds", "from:2026-11-01T10:00+00:00:30", "from:2026-11-01T10:00+00:00:30", "", ""},
		// localInstant: a day that overflows its month is not a real date.
		{"day-overflows-year", "from:2026-12-32", "", "invalid_date", ""},
		// relativeValue: digits too long for the integer parser.
		{"relative-digits-overflow", "from:99999999999999999999s", "", "out_of_range", ""},
		// spelledEnd: "ago" must end at a word boundary.
		{"spelled-not-at-boundary", "from:10 seconds agone", "", "unsupported_value", "seconds agone"},
		{"spelled-then-word", "from:10 seconds ago x", "from:2026-11-12T10:29:50+00:00 x", "", "x"},
		// applyScope: "here" is the scope only when unquoted.
		{"here-quoted-is-title", `in:"here"`, `in:"here"`, "", ""},
		{"here-case-insensitive", "in:HERE", "in:here", "", ""},
		// applyBound: a range that is ambiguous with no bound yet is not.
		{"single-clock-bound", "until:09:00", "until:2026-11-12T09:00+00:00", "", ""},
		{"datetime-after-day", "from:2026-11-01 until:2026-11-02T10:00", "from:2026-11-01 until:2026-11-02T10:00+00:00", "", ""},
		// text: an empty quoted phrase adds no words but still makes the query
		// non-plain.
		{"empty-phrase-adds-nothing", `poller ""`, "poller", "", "poller"},
		// finish: a phrase alone is not plain text, so its spacing is collapsed.
		{"phrase-only", `"poller   timeout"`, `"poller   timeout"`, "", "poller   timeout"},
		// termsText: a colon, a quote, or inner spacing forces quoting.
		{"terms-with-all-closers", "x\"y”z’w'", "x\"y”z’w'", "", "x\"y”z’w'"},
		{"terms-with-tab", "\"a\tb\"", "\"a\tb\"", "", "a\tb"},
		{"terms-plain-words", "poller timeout", "poller timeout", "", "poller timeout"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			q := Parse(r.input, env)
			if got := codes(q); got != r.codes {
				t.Errorf("corrections = %q, want %q (%+v)", got, r.codes, q.Corrections)
			}
			if r.canonical != "" || r.codes == "" {
				if got := q.Canonical(); got != r.canonical {
					t.Errorf("Canonical() = %q, want %q", got, r.canonical)
				}
			}
			if r.terms != "" && q.Terms != r.terms {
				t.Errorf("Terms = %q, want %q", q.Terms, r.terms)
			}
		})
	}
}

// TestCanonicalFallbacks covers the canonical forms a parsed query cannot
// reach: a title or terms holding every closing quote has no safe pair.
func TestCanonicalFallbacks(t *testing.T) {
	title := Query{Scope: Scope{Kind: ScopeTitle, Title: "a\"b”c’d'", Quoted: true}}
	if got, want := title.Canonical(), "in:a\"b”c’d'"; got != want {
		t.Errorf("unpairable quoted title: Canonical() = %q, want %q", got, want)
	}
	bare := Query{Scope: Scope{Kind: ScopeTitle, Title: "poller", Quoted: false}}
	if got, want := bare.Canonical(), "in:poller"; got != want {
		t.Errorf("unquoted title: Canonical() = %q, want %q", got, want)
	}
	if got := (Query{}).Canonical(); got != "" {
		t.Errorf("zero query: Canonical() = %q, want empty", got)
	}
	if !strings.Contains(Query{Terms: "a\"b“c"}.Canonical(), "a\"b") {
		t.Errorf("terms with quotes lost their text")
	}
}

func codes(q Query) string {
	var out []string
	for _, c := range q.Corrections {
		out = append(out, c.Code)
	}
	return strings.Join(out, ",")
}
