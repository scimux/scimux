package app

import (
	"context"
	"net/http"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// T1: a chat the lane's start map does not know is enrolled from the lane's
// scope. from_now starts at the chat's current record count. all keeps the
// whole history.
func TestT1LaneEnrolsAnUnknownChatByTheLaneScope(t *testing.T) {
	t.Run("from_now", func(t *testing.T) {
		got, records := enrolUnknownLaneChat(t, "from_now")
		if got.Scope != "from_now" || got.Start != records {
			t.Fatalf("T1 from_now: scope %q start %d, want from_now at record count %d", got.Scope, got.Start, records)
		}
	})
	t.Run("all", func(t *testing.T) {
		got, _ := enrolUnknownLaneChat(t, "all")
		if got.Scope != "all" || got.Start != 0 {
			t.Fatalf("T1 all: scope %q start %d, want all from 0", got.Scope, got.Start)
		}
	})
}

func enrolUnknownLaneChat(t *testing.T, scope string) (team.Share, int) {
	t.Helper()
	box, dir, _, script := laneBox(t)
	script.putStatus = http.StatusCreated
	script.channelsBody = `{"channels":[]}`
	appendLaneNode(t, dir, "moved", "Moved", laneLocal, "2026-11-12T09:00:00Z")
	writeChatLog(t, dir, "moved", shareUIDB, 2)
	saveLane(t, dir, team.LaneShare{
		Scope:  scope,
		Starts: map[string]int{"other": 1},
	}, "2026-11-12T09:30:00Z")
	box.tick(context.Background())
	got, ok := shareForNode(t, dir, "moved")
	_, records, curOK := (&teamHandler{dataDir: dir}).chatCursor("moved")
	if !ok || !curOK || records == 0 {
		t.Fatalf("T1: enrolled %v cursor %v records %d", ok, curOK, records)
	}
	return got, records
}
