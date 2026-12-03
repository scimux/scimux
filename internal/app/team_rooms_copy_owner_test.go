package app

import (
	"net/http"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// Q7 (G13a, decided at G13): a mini-Slack room is a copy whose owner is its
// server, which is how team.KindOf tells a room from an ordinary channel. The
// proof goes through the real room-create route: the subscription the route
// lists for the new room has Owner == Server, and an ordinary channel does not.
func TestRoomCopiesAreOwnedByTheirServer(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	script.setChannels(channelsOf(group))
	h, dir, _ := subSurface(t, script)
	if rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	list, _ := readSubList(t, h)
	room := mustFindSub(t, list, teamServerID, roomChat, subGen)
	if room.Owner != room.Server {
		t.Fatalf("room copy owner = %q, want the server %q", room.Owner, room.Server)
	}
	if kind := team.KindOf(room.Server, room.Owner, room.Chat); kind != "group" {
		t.Fatalf("KindOf(room) = %q, want group", kind)
	}
	if kind := team.KindOf(teamServerID, subOwner, roomChat); kind != "" {
		t.Fatalf("KindOf(an ordinary channel owned by a seat) = %q, want none", kind)
	}
	subs, err := team.LoadSubs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.OpenCopyCursor(dir, team.CopyID{Server: room.Server, Owner: room.Owner, Chat: room.Chat, Generation: room.Generation}, team.MirrorLog, subs); err != nil {
		t.Fatalf("the room's copy is not readable by the adapter: %v", err)
	}
}
