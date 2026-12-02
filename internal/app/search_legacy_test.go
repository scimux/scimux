package app

import (
	"testing"

	"github.com/scimux/scimux/internal/findindex"
)

// The pre-find role of a row: a file is an asset and a bookmark is a bookmark, and
// any other row keeps its own role (G10F-F7: the asset and bookmark arms had no test).
func TestLegacyRoleNamesRowsAsBeforeFind(t *testing.T) {
	cases := []struct {
		name string
		row  findindex.Row
		want string
	}{
		{"a file is an asset", findindex.Row{Kind: findindex.KindFile, Role: "user"}, "asset"},
		{"a bookmark is a bookmark", findindex.Row{Kind: findindex.KindBookmark, Role: "user"}, "bookmark"},
		{"a message keeps its role", findindex.Row{Kind: findindex.KindMessage, Role: "assistant"}, "assistant"},
	}
	for _, c := range cases {
		if got := legacyRole(c.row); got != c.want {
			t.Errorf("%s: legacyRole = %q, want %q", c.name, got, c.want)
		}
	}
}
