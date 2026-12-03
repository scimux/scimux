package findquery

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Europe/Berlin is needed on hosts without system zoneinfo
)

// fixtureCase mirrors one entry of the shared conformance fixture. The browser
// lexer (web/js/find-query.js, G6) reads the same file for token spans and
// statuses, so every field here is part of the cross-language contract.
type fixtureCase struct {
	Name      string `json:"name"`
	Input     string `json:"input"`
	Now       string `json:"now"`
	Zone      string `json:"zone"`
	HasOrigin bool   `json:"has_origin"`
	Expect    struct {
		Canonical string   `json:"canonical"`
		Kinds     []string `json:"kinds"`
		Formats   []string `json:"formats"`
		Scope     struct {
			Kind   string `json:"kind"`
			Title  string `json:"title"`
			Quoted bool   `json:"quoted"`
		} `json:"scope"`
		From   *string `json:"from"`
		Until  *string `json:"until"`
		Terms  string  `json:"terms"`
		Tokens []struct {
			Key    string `json:"key"`
			Start  int    `json:"start"`
			End    int    `json:"end"`
			Status string `json:"status"`
		} `json:"tokens"`
		Corrections []string `json:"corrections"`
		People      string   `json:"people"`
	} `json:"expect"`
}

const fixturePath = "../../web/test/testdata/find-query-cases.json"

func loadFixture(t *testing.T) []fixtureCase {
	t.Helper()
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read shared fixture: %v", err)
	}
	var cases []fixtureCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode shared fixture: %v", err)
	}
	return cases
}

func zoneFor(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load zone %q: %v", name, err)
	}
	return loc
}

func kindNames(ks []Kind) []string {
	out := []string{}
	for _, k := range ks {
		out = append(out, string(k))
	}
	return out
}

func formatNames(fs []Format) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, string(f))
	}
	return out
}

func scopeKindName(k ScopeKind) string {
	switch k {
	case ScopeHere:
		return "here"
	case ScopeTitle:
		return "title"
	default:
		return "none"
	}
}

func boundFixture(t *testing.T, b Bound, s *string, which string) {
	t.Helper()
	if s == nil {
		if b.Set {
			t.Errorf("%s: set to %s, want unset", which, b.Time.Format(time.RFC3339))
		}
		return
	}
	if !b.Set {
		t.Errorf("%s: unset, want %s", which, *s)
		return
	}
	want, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		t.Fatalf("%s: fixture time %q: %v", which, *s, err)
	}
	if !b.Time.Equal(want) {
		t.Errorf("%s = %s, want %s", which, b.Time.UTC().Format(time.RFC3339), want.UTC().Format(time.RFC3339))
	}
}

// TestSharedFixture is the Go half of the conformance contract. Every case
// must produce exactly the expected canonical form, filters, terms, token
// spans and statuses, and corrections, and the canonical form must parse back
// to itself.
func TestSharedFixture(t *testing.T) {
	cases := loadFixture(t)
	if len(cases) < 60 {
		t.Fatalf("fixture has %d cases, want at least 60", len(cases))
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			if seen[tc.Name] {
				t.Fatalf("duplicate case name %q", tc.Name)
			}
			seen[tc.Name] = true
			now, err := time.Parse(time.RFC3339, tc.Now)
			if err != nil {
				t.Fatalf("now: %v", err)
			}
			env := Env{Now: now, Loc: zoneFor(t, tc.Zone), HasOrigin: tc.HasOrigin}
			q := Parse(tc.Input, env)
			want := tc.Expect

			if got := q.Canonical(); got != want.Canonical {
				t.Errorf("Canonical() = %q, want %q", got, want.Canonical)
			}
			if got := kindNames(q.Kinds); !reflect.DeepEqual(got, nonNil(want.Kinds)) {
				t.Errorf("Kinds = %v, want %v", got, want.Kinds)
			}
			if got := formatNames(q.Formats); !reflect.DeepEqual(got, nonNil(want.Formats)) {
				t.Errorf("Formats = %v, want %v", got, want.Formats)
			}
			if got := scopeKindName(q.Scope.Kind); got != want.Scope.Kind {
				t.Errorf("Scope.Kind = %s, want %s", got, want.Scope.Kind)
			}
			if q.Scope.Title != want.Scope.Title || q.Scope.Quoted != want.Scope.Quoted {
				t.Errorf("Scope = %+v, want title %q quoted %v", q.Scope, want.Scope.Title, want.Scope.Quoted)
			}
			boundFixture(t, q.From, want.From, "From")
			boundFixture(t, q.Until, want.Until, "Until")
			if q.People != want.People {
				t.Errorf("People = %q, want %q", q.People, want.People)
			}
			if q.Terms != want.Terms {
				t.Errorf("Terms = %q, want %q", q.Terms, want.Terms)
			}

			gotTokens := []string{}
			for _, tok := range q.Tokens {
				gotTokens = append(gotTokens, tok.Key+"|"+strconv.Itoa(tok.Start)+"|"+strconv.Itoa(tok.End)+"|"+string(tok.Status))
			}
			wantTokens := []string{}
			for _, tok := range want.Tokens {
				wantTokens = append(wantTokens, tok.Key+"|"+strconv.Itoa(tok.Start)+"|"+strconv.Itoa(tok.End)+"|"+tok.Status)
			}
			if !reflect.DeepEqual(gotTokens, nonNil(wantTokens)) {
				t.Errorf("Tokens = %v, want %v", gotTokens, wantTokens)
			}
			gotCorr := []string{}
			for _, c := range q.Corrections {
				gotCorr = append(gotCorr, c.Code)
			}
			if !reflect.DeepEqual(gotCorr, nonNil(want.Corrections)) {
				t.Errorf("Corrections = %v, want %v", gotCorr, want.Corrections)
			}

			again := Parse(q.Canonical(), env)
			if again.Canonical() != q.Canonical() {
				t.Errorf("canonical not stable: %q then %q", q.Canonical(), again.Canonical())
			}
		})
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// legacyNeedle is the search needle the plain /api/search path uses today:
// TrimSpace, then clamp to 128 runes. A plain query must reach exactly this.
func legacyNeedle(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 128 {
		s = string(r[:128])
	}
	return s
}

func TestPlainQueriesKeepLegacySemantics(t *testing.T) {
	env := Env{Now: time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC), Loc: time.UTC}
	long := strings.Repeat("ab ", 60)
	for _, in := range []string{
		"poller",
		"  Poller Timeout  ",
		"a\tb",
		"ünïcode ✓",
		"foo:bar",
		"see http://example.test/a",
		"x",
		long,
	} {
		q := Parse(in, env)
		if want := legacyNeedle(in); q.Terms != want {
			t.Errorf("Parse(%q).Terms = %q, want legacy needle %q", in, q.Terms, want)
		}
		if len(q.Kinds) != 0 || q.Scope.Kind != ScopeNone || q.From.Set || q.Until.Set {
			t.Errorf("Parse(%q) applied a filter to a plain query: %+v", in, q)
		}
	}
}

func TestInputAndTermBounds(t *testing.T) {
	env := Env{Now: time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC), Loc: time.UTC}

	exact := strings.Repeat("a", 256)
	if q := Parse(exact, env); hasCode(q, "input_too_long") {
		t.Errorf("256-rune input reported input_too_long")
	}

	over := strings.Repeat("a", 300)
	q := Parse(over, env)
	if !hasCode(q, "input_too_long") {
		t.Fatalf("300-rune input: corrections %+v, want input_too_long", q.Corrections)
	}
	if c := q.Corrections[0]; c.Start != 256 || c.End != 300 {
		t.Errorf("input_too_long span = [%d,%d), want [256,300)", c.Start, c.End)
	}
	if got := len([]rune(q.Terms)); got != 128 {
		t.Errorf("terms from a truncated input have %d runes, want 128", got)
	}

	if q := Parse(strings.Repeat("b", 128), env); hasCode(q, "terms_too_long") {
		t.Errorf("128-rune term reported terms_too_long")
	}
	q = Parse(strings.Repeat("b", 129), env)
	if !hasCode(q, "terms_too_long") || len([]rune(q.Terms)) != 128 {
		t.Errorf("129-rune term: terms %d runes, corrections %+v, want clamp to 128 and terms_too_long",
			len([]rune(q.Terms)), q.Corrections)
	}

	eight := strings.TrimSpace(strings.Repeat("type:file ", 8))
	if q := Parse(eight, env); hasCode(q, "too_many_tokens") || len(q.Tokens) != 8 {
		t.Errorf("8 tokens: %d tokens, corrections %+v, want 8 and no too_many_tokens", len(q.Tokens), q.Corrections)
	}
	nine := eight + " in:here"
	q = Parse(nine, env)
	if len(q.Tokens) != 8 || !hasCode(q, "too_many_tokens") {
		t.Errorf("9 keys: %d tokens, corrections %+v, want 8 tokens and too_many_tokens", len(q.Tokens), q.Corrections)
	}
	if q.Scope.Kind != ScopeNone {
		t.Errorf("9th key applied a scope: %+v", q.Scope)
	}
}

func TestNilLocationMeansUTC(t *testing.T) {
	now := time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC)
	q := Parse("from:2026-11-01", Env{Now: now})
	if !q.From.Set || !q.From.Time.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("nil Loc: From = %+v, want 2026-11-01T00:00Z", q.From)
	}
}

func hasCode(q Query, code string) bool {
	for _, c := range q.Corrections {
		if c.Code == code {
			return true
		}
	}
	return false
}

// TestSubMinuteOffsetsRoundTrip is a regression test for a fuzzer find: a local
// time in Berlin's pre-1900 mean time has a seconds-level offset, which the
// canonical form must keep or the instant changes.
func TestSubMinuteOffsetsRoundTrip(t *testing.T) {
	env := Env{Now: time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC), Loc: zoneFor(t, "Europe/Berlin")}
	q := Parse("from:0000-01-01T00:00", env)
	if len(q.Corrections) != 0 || !q.From.Set {
		t.Fatalf("local mean time not accepted: %+v", q.Corrections)
	}
	canon := q.Canonical()
	if want := "from:0000-01-01T00:00+00:53:28"; canon != want {
		t.Errorf("Canonical() = %q, want %q", canon, want)
	}
	back := Parse(canon, env)
	if !back.From.Time.Equal(q.From.Time) {
		t.Errorf("round trip moved the instant: %v != %v", back.From.Time, q.From.Time)
	}
	if q2 := Parse("from:0000-01-01T00:00+25:00:00", env); !hasCode(q2, "invalid_date") {
		t.Errorf("offset hour 25 accepted: %+v", q2.Corrections)
	}
}
