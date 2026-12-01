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
