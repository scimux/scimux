package app

import (
	"net/http"
	"testing"

	"github.com/scimux/scimux/internal/team"
)

// G4 fix-up V1: a direct subscription view carries its peer, resolved from the
// roster cache, the people file and self, so an ended chat stays reachable.

// The chat IDs of Ada with Ben and of Ada with herself (protocol §10).
const (
	directBenChat  = "de202864e38dd6b5"
	directSelfChat = "d3138bb9bc78df27"
)

func directSub(chat string) team.Subscription {
	return team.Subscription{
		Server: teamServerID, Owner: teamServerID, Chat: chat, Generation: subGen,
		ServerName: "Lab One", OwnerName: "Lab One", Access: "write", State: "ended",
		FirstSeen: "2026-11-12T09:30:00Z",
	}
}

func TestDirectViewPeerComesFromTheRosterWhenTheChatIsNotListed(t *testing.T) {
	script := newRoomScript()
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	if err := team.SavePeople(dir, []team.Person{{Server: teamServerID, Seat: subOwnerB, Name: "Ben from people"}}); err != nil {
		t.Fatal(err)
	}
	chat := directBenChat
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
	if err := team.SavePeople(dir, []team.Person{{Server: teamServerID, Seat: subOwnerB, Name: "Ben from people"}}); err != nil {
		t.Fatal(err)
	}
	chat := directBenChat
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
	chat := directSelfChat
	seedSub(t, dir, directSub(chat))
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, chat, subGen)
	if sub.Peer == nil || sub.Peer.Seat != subOwner || sub.Peer.Name != "Ada" {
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
