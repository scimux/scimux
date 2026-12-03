package app

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// G13c step 0: Find reads the team files from filepath.Dir(a.uiPath), while
// the sharing handler reads them from the directory the muxer was started
// with. The proof goes through the real muxer-only startup (Command.Run), with
// a data flag that is not in clean form, and checks that both point at the same
// files: a subscription list saved through the handler is the list Find reads.
func TestMuxerTeamDirectoryIsTheFindDirectory(t *testing.T) {
	data := t.TempDir()
	flagged := data + string(filepath.Separator) + "." + string(filepath.Separator)
	cmd := &Command{
		Args: []string{"scimux", "-addr", "127.0.0.1:0", "-data", flagged},
		Home: t.TempDir(), Stdout: io.Discard, Stderr: io.Discard, muxerOnly: true,
	}
	if err := cmd.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer cmd.closeListener()
	defer cmd.closeOwnership()

	a := cmd.application
	if a == nil {
		t.Fatal("muxer-only startup built no application state")
	}
	th, ok := a.teamHandler.(*teamHandler)
	if !ok {
		t.Fatalf("team handler is %T, want *teamHandler", a.teamHandler)
	}
	findDir := filepath.Dir(a.uiPath)
	if got := filepath.Clean(th.dataDir); got != filepath.Clean(data) {
		t.Fatalf("team handler reads %q, want the data directory %q", got, data)
	}
	if got := filepath.Clean(th.dataDir); got != findDir {
		t.Fatalf("team handler reads %q but Find reads %q", got, findDir)
	}
	saved := []team.Subscription{{
		Server: strings.Repeat("a", 32), Owner: strings.Repeat("b", 32), Chat: strings.Repeat("c", 16), Generation: strings.Repeat("d", 16),
		ServerName: "Ada", OwnerName: "Ben", Title: "poller timeout", Access: "read", State: "live",
		FirstSeen: "2026-11-01T09:00:00Z",
	}}
	if err := team.SaveSubs(th.dataDir, saved); err != nil {
		t.Fatal(err)
	}
	seen := subsReader(findDir)()
	if len(seen) != 1 || seen[0].Chat != saved[0].Chat {
		t.Fatalf("Find saw %+v, want the subscription the handler saved", seen)
	}
}
