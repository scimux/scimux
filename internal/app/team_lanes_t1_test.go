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

// T1b: an unknown chat in a from_now lane is enrolled at its record count only
// when the chat existed before the lane was shared. A later chat, and a chat
// with no created stamp, is shared from the first record.
func TestT1bNewChatInAFromNowLaneStartsAtZero(t *testing.T) {
	const sharedAt = "2026-11-12T12:00:00Z"
	t.Run("T1b created after the share", func(t *testing.T) {
		got, records := enrolLaneChatAt(t, sharedAt, "2026-11-12T12:01:00Z", 1)
		if records != 2 || got.Scope != "all" || got.Start != 0 {
			t.Fatalf("T1b new chat: scope %q start %d records %d, want all from 0 with 2 records", got.Scope, got.Start, records)
		}
	})
	t.Run("T1b created before the share", func(t *testing.T) {
		got, records := enrolLaneChatAt(t, sharedAt, "2026-11-12T11:00:00Z", 5)
		if records != 6 || got.Scope != "from_now" || got.Start != 6 {
			t.Fatalf("T1b old chat: scope %q start %d records %d, want from_now at 6", got.Scope, got.Start, records)
		}
	})
	t.Run("T1b missing createdAt", func(t *testing.T) {
		got, records := enrolLaneChatAt(t, sharedAt, "", 1)
		if got.Scope != "all" || got.Start != 0 {
			t.Fatalf("T1b undated chat: scope %q start %d records %d, want all from 0", got.Scope, got.Start, records)
		}
	})
}

func enrolLaneChatAt(t *testing.T, sharedAt, created string, users int) (team.Share, int) {
	t.Helper()
	box, dir, _, script := laneBox(t)
	script.putStatus = http.StatusCreated
	script.channelsBody = `{"channels":[]}`
	appendLaneNode(t, dir, "chat", "Chat", laneLocal, created)
	writeChatLog(t, dir, "chat", shareUIDB, users)
	saveLane(t, dir, team.LaneShare{
		Scope:    "from_now",
		SharedAt: sharedAt,
		Starts:   map[string]int{"other": 1},
	}, "2026-11-12T12:00:00Z")
	box.tick(context.Background())
	got, ok := shareForNode(t, dir, "chat")
	_, records, curOK := (&teamHandler{dataDir: dir}).chatCursor("chat")
	if !ok || !curOK || records == 0 {
		t.Fatalf("T1b: enrolled %v cursor %v records %d", ok, curOK, records)
	}
	return got, records
}
