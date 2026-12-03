package app

import (
	"net/http"
	"testing"

	"github.com/scimux/scimux/internal/identity"
	"github.com/scimux/scimux/internal/team"
)

// G4 fix-up V1: a direct subscription view carries its peer, resolved from the
// roster cache, the people file and self, so an ended chat stays reachable.
// Self is this data directory's installation ID, the seat the chats are
// derived from (protocol §10).

func directSub(chat string) team.Subscription {
	return team.Subscription{
		Server: teamServerID, Owner: teamServerID, Chat: chat, Generation: subGen,
		ServerName: "Lab One", OwnerName: "Lab One", Access: "write", State: "ended",
		FirstSeen: "2026-11-12T09:30:00Z",
	}
}

// selfSeat is this data directory's seat, and the roster names it with Ada and
// Ben, so the peers resolve from the roster.
func selfSeat(t *testing.T, dir string, script *subScript) string {
	t.Helper()
	self, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	script.mu.Lock()
	script.seatsBody = seatsOf(string(self), "Ada", subOwnerB, "Ben")
	script.mu.Unlock()
	return string(self)
}

func TestDirectViewPeerComesFromTheRosterWhenTheChatIsNotListed(t *testing.T) {
	script := newRoomScript()
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	self := selfSeat(t, dir, script)
	if err := team.SavePeople(dir, []team.Person{{Server: teamServerID, Seat: subOwnerB, Name: "Ben from people"}}); err != nil {
		t.Fatal(err)
	}
	chat := team.DirectID(self, subOwnerB)
	seedSub(t, dir, directSub(chat))
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, chat, subGen)
	if sub.Peer == nil || sub.Peer.Seat != subOwnerB || sub.Peer.Name != "Ben" {
		t.Fatalf("the roster name wins over the people file: peer %+v", sub.Peer)
	}
}

func TestDirectViewPeerFallsBackToThePeopleFileWithoutARoster(t *testing.T) {
	script := newRoomScript()
	script.channelsStatus = http.StatusInternalServerError
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	self := selfSeat(t, dir, script)
	if err := team.SavePeople(dir, []team.Person{{Server: teamServerID, Seat: subOwnerB, Name: "Ben from people"}}); err != nil {
		t.Fatal(err)
	}
	chat := team.DirectID(self, subOwnerB)
	seedSub(t, dir, directSub(chat))
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, chat, subGen)
	if sub.Peer == nil || sub.Peer.Seat != subOwnerB || sub.Peer.Name != "Ben from people" {
		t.Fatalf("after a restart the people file names the peer: %+v", sub.Peer)
	}
}

func TestDirectViewPeerOfTheChatWithYourselfIsYou(t *testing.T) {
	script := newRoomScript()
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	self := selfSeat(t, dir, script)
	chat := team.DirectID(self, self)
	seedSub(t, dir, directSub(chat))
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, chat, subGen)
	if sub.Peer == nil || sub.Peer.Seat != self || sub.Peer.Name != "Ada" {
		t.Fatalf("the chat with yourself has you as its peer: %+v", sub.Peer)
	}
}

func TestDirectViewWithoutAKnownSeatHasNoPeer(t *testing.T) {
	script := newRoomScript()
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	chat := "d0123456789abcde"
	seedSub(t, dir, directSub(chat))
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, chat, subGen)
	if sub.Peer != nil {
		t.Fatalf("a chat no known seat derives has no peer: %+v", sub.Peer)
	}
}

// directPeer's candidate rules, one by one (G4 fix-up V1 coverage): people of
// another server are not candidates, an empty roster name does not replace a
// people name, and an empty self has no chat with anyone.
func TestDirectPeerCandidateRules(t *testing.T) {
	const ben = "22222222222222222222222222222222"
	chat := team.DirectID(subOwner, ben)
	cases := []struct {
		name   string
		self   string
		names  map[string]string
		people []team.Person
		want   *subscriptionPeer
	}{
		{"another server's people are not candidates", subOwner, nil,
			[]team.Person{{Server: "dddddddddddddddddddddddddddddddd", Seat: ben, Name: "Ben"}}, nil},
		{"an empty roster name keeps the people name", subOwner, map[string]string{ben: ""},
			[]team.Person{{Server: teamServerID, Seat: ben, Name: "Ben from people"}}, &subscriptionPeer{Seat: ben, Name: "Ben from people"}},
		{"a person with no seat is not a candidate", subOwner, nil,
			[]team.Person{{Server: teamServerID, Seat: "", Name: "Nobody"}}, nil},
		{"no self, no chat", "", map[string]string{ben: "Ben"}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := directPeer(chat, teamServerID, tc.self, tc.names, tc.people)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("peer %+v, want %+v", got, tc.want)
			}
		})
	}
}
