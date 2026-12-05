package findquery

import "strings"

// plannedKeys are reserved ahead of their use: ask, web, re, word and or are
// planned Find keys, and new is the browser's new: command (U-11). A Genie may
// not take any of them, so a later built-in never silently shadows a name
// (U-14c, genie-plan §2).
var plannedKeys = map[string]bool{
	"ask": true, "web": true, "re": true, "word": true, "or": true, "new": true,
}

// ReservedWord reports whether word may not name a Genie: a Find key or a People
// scope key that the parser reads, or a planned key. The match is
// case-insensitive, as key recognition is.
func ReservedWord(word string) bool {
	w := strings.ToLower(word)
	if _, ok := keyShortcuts[w]; ok {
		return true
	}
	return recognisedKeys[w] || peopleScopes[w] != "" || plannedKeys[w]
}
