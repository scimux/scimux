package team

import (
	"strings"
	"testing"
)

// G3: the local room title rule and the chat ID shape (protocol §10).

func TestValidRoomTitleFollowsTheProtocolRule(t *testing.T) {
	ok := []string{"seminar", "Journal club", "Ada & Ben — notes", strings.Repeat("x", 80), "naïve"}
	for _, title := range ok {
		if !ValidRoomTitle(title) {
			t.Errorf("%q should be a valid title", title)
		}
	}
	bad := map[string]string{
		"empty":          "",
		"81 bytes":       strings.Repeat("x", 81),
		"leading space":  " seminar",
		"trailing space": "seminar ",
		"tab":            "semi\tnar",
		"newline":        "semi\nnar",
		"invalid UTF-8":  "semi\xffnar",
		"DEL control":    "semi\x7fnar",
		"80 CJK = 240 B": strings.Repeat("語", 80),
	}
	for name, title := range bad {
		if ValidRoomTitle(title) {
			t.Errorf("%s: %q should be refused", name, title)
		}
	}
}

func TestValidRoomChatIsSixteenLowerHex(t *testing.T) {
	if !ValidRoomChat("1234567890abcdef") || !ValidRoomChat("0000000000000000") {
		t.Fatal("sixteen lower-case hex digits are a chat ID")
	}
	for _, chat := range []string{"", "1234567890ABCDEF", "1234567890abcde", "1234567890abcdeg", "1234567890abcdef0"} {
		if ValidRoomChat(chat) {
			t.Errorf("%q is not a chat ID", chat)
		}
	}
}

func TestValidSeatIDIsThirtyTwoLowerHex(t *testing.T) {
	if !ValidSeatID("11111111111111111111111111111111") {
		t.Fatal("thirty-two lower-case hex digits are a seat ID")
	}
	for _, seat := range []string{"", "1111111111111111111111111111111", "111111111111111111111111111111111", "1111111111111111111111111111111G", "1111111111111111111111111111111A"} {
		if ValidSeatID(seat) {
			t.Errorf("%q is not a seat ID", seat)
		}
	}
}

// G4 fix-up V1: a direct chat's ID is derived from its two seats, so the seat
// can resolve the peer of a chat that the server no longer lists (protocol §10).
func TestDirectIDMatchesTheServerEncoding(t *testing.T) {
	const ada = "11111111111111111111111111111111"
	const ben = "22222222222222222222222222222222"
	const chen = "33333333333333333333333333333333"
	if got := DirectID(ada, ben); got != "de202864e38dd6b5" {
		t.Fatalf("DirectID(ada, ben) = %q, want de202864e38dd6b5", got)
	}
	if DirectID(ben, ada) != DirectID(ada, ben) {
		t.Fatal("the order of the seats does not matter")
	}
	if got := DirectID(ada, ada); got != "d3138bb9bc78df27" {
		t.Fatalf("the chat with yourself = %q", got)
	}
	if got := DirectID(chen, ada); got != "d23c168c715a3e80" {
		t.Fatalf("DirectID(chen, ada) = %q", got)
	}
	if got := DirectID(ada, ben); len(got) != 16 || got[0] != 'd' {
		t.Fatalf("a direct chat ID is d plus fifteen hex digits: %q", got)
	}
}
