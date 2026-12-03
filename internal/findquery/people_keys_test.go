package findquery

import (
	"strings"
	"testing"
	"time"
)

// peopleEnv is the fixed clock and zone of the People key tests.
var peopleEnv = Env{Now: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC), Loc: time.UTC}

func TestPeopleAndGroupKeysSetThePeopleScope(t *testing.T) {
	cases := []struct {
		in     string
		people string
		terms  string
		kinds  []Kind
	}{
		{"people: quarry", "people", "quarry", nil},
		{"people:", "people", "", nil},
		{"people:quarry", "people", "quarry", nil},
		{"groups: lantern", "group", "lantern", nil},
		{"groups: people: lantern", "group", "lantern", nil}, // groups is the narrower scope
		{"people: groups:", "group", "", nil},
		{"group: lantern", "group", "lantern", nil},          // the singular alias still works
		{"GROUP: lantern", "group", "lantern", nil},          // keys are case-insensitive
		{"people: group:", "group", "", nil},
		{"rooms: lantern", "", "rooms: lantern", nil}, // rooms: is no key any more
		{"type:comment quarry", "", "quarry", []Kind{KindComment}},
		{"kind:comments", "", "", []Kind{KindComment}},
	}
	for _, c := range cases {
		q := Parse(c.in, peopleEnv)
		if q.People != c.people {
			t.Fatalf("Parse(%q).People = %q, want %q", c.in, q.People, c.people)
		}
		if q.Terms != c.terms {
			t.Fatalf("Parse(%q).Terms = %q, want %q", c.in, q.Terms, c.terms)
		}
		if len(q.Kinds) != len(c.kinds) || (len(c.kinds) == 1 && q.Kinds[0] != c.kinds[0]) {
			t.Fatalf("Parse(%q).Kinds = %v, want %v", c.in, q.Kinds, c.kinds)
		}
	}
}

func TestPeopleKeyIsLiteralWhenItIsNotAKey(t *testing.T) {
	q := Parse("peoplex: quarry", peopleEnv)
	if q.People != "" || !strings.Contains(q.Terms, "peoplex:") {
		t.Fatalf("Parse(peoplex:) = %+v, want the word kept as literal text", q)
	}
}

func TestPeopleScopeRoundTripsThroughCanonical(t *testing.T) {
	if got := Parse("groups: lantern", peopleEnv).Canonical(); got != "groups: lantern" {
		t.Fatalf("Canonical() = %q, want %q", got, "groups: lantern")
	}
	// The singular alias is accepted but is written back as the canonical groups:.
	if got := Parse("group: lantern", peopleEnv).Canonical(); got != "groups: lantern" {
		t.Fatalf("Canonical() of the alias group: = %q, want %q", got, "groups: lantern")
	}
	if got := Parse("people: quarry", peopleEnv).Canonical(); got != "people: quarry" {
		t.Fatalf("Canonical() = %q, want %q", got, "people: quarry")
	}
}
