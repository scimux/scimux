package findquery

import (
	"encoding/json"
	"os"
	"testing"
)

// keysFixturePath is the shared Find key table. The Node parity test reads the
// same file against web/js/find-query.js (DECISIONS GN-10).
const keysFixturePath = "testdata/keys.json"

type keysFixture struct {
	Schema int `json:"schema"`
	Keys   []struct {
		Key   string `json:"key"`
		Class string `json:"class"`
		Scope string `json:"scope"`
	} `json:"keys"`
	Reserved    []string `json:"reserved"`
	NotReserved []string `json:"not_reserved"`
}

func loadKeysFixture(t *testing.T) keysFixture {
	t.Helper()
	raw, err := os.ReadFile(keysFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var fx keysFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("%s: %v", keysFixturePath, err)
	}
	if fx.Schema != 1 {
		t.Fatalf("%s schema = %d, want 1", keysFixturePath, fx.Schema)
	}
	return fx
}

// TestSharedKeysFixtureMatchesParser holds the parser's key tables to the
// shared fixture in both directions: every recognised key is listed, and
// nothing listed is missing from the parser.
func TestSharedKeysFixtureMatchesParser(t *testing.T) {
	fx := loadKeysFixture(t)
	shortcuts := map[string]bool{}
	recognised := map[string]bool{}
	people := map[string]string{}
	for _, k := range fx.Keys {
		switch k.Class {
		case "shortcut":
			shortcuts[k.Key] = true
		case "recognised":
			recognised[k.Key] = true
		case "people":
			people[k.Key] = k.Scope
		default:
			t.Fatalf("fixture key %q has unknown class %q", k.Key, k.Class)
		}
	}
	if len(keyShortcuts) != len(shortcuts) {
		t.Fatalf("parser has %d shortcut keys, fixture lists %d", len(keyShortcuts), len(shortcuts))
	}
	for key := range shortcuts {
		if _, ok := keyShortcuts[key]; !ok {
			t.Fatalf("fixture shortcut %q is not a parser shortcut", key)
		}
	}
	if len(recognisedKeys) != len(recognised) {
		t.Fatalf("parser has %d recognised keys, fixture lists %d", len(recognisedKeys), len(recognised))
	}
	for key := range recognised {
		if !recognisedKeys[key] {
			t.Fatalf("fixture recognised key %q is not a parser key", key)
		}
	}
	if len(peopleScopes) != len(people) {
		t.Fatalf("parser has %d people scope keys, fixture lists %d", len(peopleScopes), len(people))
	}
	for key, scope := range people {
		if peopleScopes[key] != scope {
			t.Fatalf("people key %q maps to scope %q, fixture says %q", key, peopleScopes[key], scope)
		}
	}
}

// TestSharedKeysParseAsTheFixtureSays runs each listed key through Parse, so
// the behaviour (not only the table) agrees with the fixture.
func TestSharedKeysParseAsTheFixtureSays(t *testing.T) {
	fx := loadKeysFixture(t)
	for _, k := range fx.Keys {
		q := Parse(k.Key+": x", peopleEnv)
		switch k.Class {
		case "shortcut":
			if len(q.Kinds) != 1 || q.Terms != "x" {
				t.Fatalf("Parse(%q) = kinds %v terms %q, want one kind and terms x", k.Key+": x", q.Kinds, q.Terms)
			}
		case "recognised":
			if q.Terms == k.Key+": x" {
				t.Fatalf("Parse(%q) kept the recognised key as literal text", k.Key+": x")
			}
		case "people":
			if q.People != k.Scope {
				t.Fatalf("Parse(%q).People = %q, want %q", k.Key+": x", q.People, k.Scope)
			}
		}
	}
}

// TestSharedReservedWordsAreLiteralToTheServer pins the reserved list: each
// reserved word is literal text to the server parser and may not name a Genie,
// and a word that is not reserved stays free to name one.
func TestSharedReservedWordsAreLiteralToTheServer(t *testing.T) {
	fx := loadKeysFixture(t)
	for _, k := range fx.Keys {
		if !ReservedWord(k.Key) {
			t.Fatalf("ReservedWord(%q) = false, want true for a Find key", k.Key)
		}
	}
	for _, w := range fx.Reserved {
		if !ReservedWord(w) {
			t.Fatalf("ReservedWord(%q) = false, want true for a planned key", w)
		}
		if w == "new" {
			// new: is the browser's own command (U-11), never a server key.
			continue
		}
		if q := Parse(w+": x", peopleEnv); q.People != "" || len(q.Kinds) != 0 || q.Terms != w+": x" {
			t.Fatalf("Parse(%q) read a key, want literal text: %+v", w+": x", q)
		}
	}
	for _, w := range fx.NotReserved {
		if ReservedWord(w) {
			t.Fatalf("ReservedWord(%q) = true, want false", w)
		}
	}
	for _, w := range []string{"Ask", "FILES", "Group"} {
		if !ReservedWord(w) {
			t.Fatalf("ReservedWord(%q) = false, want true: reserved words are case-insensitive", w)
		}
	}
}
