package app

import (
	"strings"
	"testing"
)

// Each validation rule has one short reason code. The order is fixed: a reserved
// word is reserved whatever its length, then the length floor, the one-word
// shape, the ceiling, and finally a duplicate of another Genie's name.
func TestGenieNameReasons(t *testing.T) {
	others := []genie{{ID: "g-peter", Name: "Peter"}}
	cases := []struct {
		name   string
		selfID string
		want   string
	}{
		{"ask", "", "reserved"},
		{"Files", "", "reserved"},
		{"new", "", "reserved"},
		{"", "", "too_short"},
		{"a", "", "too_short"},
		{"ab", "", ""},
		{"Carla", "", ""},
		{"Ben2", "", ""},
		{"pe ter", "", "not_one_word"},
		{"peter!", "", "not_one_word"},
		{"1abc", "", "not_one_word"},
		{"Anaïs", "", "not_one_word"},
		{strings.Repeat("a", 16), "", ""},
		{strings.Repeat("a", 17), "", "too_long"},
		{"peter", "", "duplicate"},
		{"PETER", "", "duplicate"},
		{"peter", "g-peter", ""}, // editing a Genie keeps its own name
	}
	for _, c := range cases {
		if got := genieNameReason(c.name, others, c.selfID); got != c.want {
			t.Fatalf("genieNameReason(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

// Muse is excluded from Genie harnesses for now (GN-7). The other harnesses are
// the static agent list, matched by the name a harness is published under.
func TestGenieHarnessIsFromTheHarnessListWithoutMuse(t *testing.T) {
	for _, name := range []string{"claude", "codex", "pi", "cursor", "vibe", "copilot"} {
		if !genieHarnessKnown(name) {
			t.Fatalf("genieHarnessKnown(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"muse", "nonesuch", "", "cursor-agent"} {
		if genieHarnessKnown(name) {
			t.Fatalf("genieHarnessKnown(%q) = true, want false", name)
		}
	}
}

// The model and effort are opaque identifiers the harness owns; the record only
// bounds them, and an empty value means the harness's own default.
func TestGenieFieldBound(t *testing.T) {
	if got := genieFieldReason(""); got != "" {
		t.Fatalf("empty field reason = %q, want accepted", got)
	}
	if got := genieFieldReason(strings.Repeat("m", 64)); got != "" {
		t.Fatalf("64-byte field reason = %q, want accepted", got)
	}
	if got := genieFieldReason(strings.Repeat("m", 65)); got != "too_long" {
		t.Fatalf("65-byte field reason = %q, want too_long", got)
	}
}

// The refusal reads as its reason, so a log line names the rule that refused.
func TestGenieRefusalErrorNamesTheReason(t *testing.T) {
	err := genieRefusal{Reason: "reserved", Field: "name"}
	if got := err.Error(); got != "genie refused: reserved" {
		t.Fatalf("Error() = %q, want the reason named", got)
	}
}
