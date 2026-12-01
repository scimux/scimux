package team

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rooms of a team server (protocol §10): the seat's client side.

// ErrTitleTaken is a room title another room of the server has (409).
var ErrTitleTaken = errors.New("team: title taken")

// ErrBadRequest is a request the server refuses as malformed (400).
var ErrBadRequest = errors.New("team: bad request")

// Kinds of a room, as the protocol names them.
const (
	kindGeneral = "general"
	kindGroup   = "group"
	kindDirect  = "direct"
)

// RoomUsage is the usage object of a room.
type RoomUsage struct {
	LogBytes  int64 `json:"log_bytes"`
	LogMax    int64 `json:"log_max"`
	BlobBytes int64 `json:"blob_bytes"`
	BlobMax   int64 `json:"blob_max"`
	Blobs     int   `json:"blobs"`
	BlobsMax  int   `json:"blobs_max"`
}

// RoomEntry is one room in GET /v1/rooms.
type RoomEntry struct {
	Chat        string
	Title       string
	Kind        string
	CreatedAt   string
	MemberCount int
	Joined      bool
	Usage       *RoomUsage
}

// RoomsAnswer is GET /v1/rooms.
type RoomsAnswer struct {
	Rooms        []RoomEntry
	CapableSeats []string
}

// KindOf is the kind of a chat of a server, from its chat ID. "" for an ordinary
// channel, whose owner is not the server (protocol §10).
func KindOf(server, owner, chat string) string {
	if owner != server {
		return ""
	}
	switch {
	case chat == "0000000000000000":
		return kindGeneral
	case len(chat) == 16 && chat[0] == 'd':
		return kindDirect
	default:
		return kindGroup
	}
}

// mapRoomStatus maps a room route's status to its error. A status the room
// routes do not document keeps the channel mapping.
func mapRoomStatus(status int) error {
	switch status {
	case http.StatusBadRequest:
		return ErrBadRequest
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNoChannel
	case http.StatusConflict:
		return ErrTitleTaken
	case http.StatusUnprocessableEntity:
		return ErrUnknownMember
	case http.StatusInsufficientStorage:
		return ErrQuota
	default:
		return mapChannelStatus(status)
	}
}

// Rooms is GET /v1/rooms.
func (c *Client) Rooms(ctx context.Context, baseURL, token string) (RoomsAnswer, error) {
	status, raw, err := c.doAuthed(ctx, http.MethodGet, baseURL, "/v1/rooms", token, nil, maxChannelsBody)
	if err != nil {
		return RoomsAnswer{}, err
	}
	if status != http.StatusOK {
		return RoomsAnswer{}, mapRoomStatus(status)
	}
	return parseRooms(raw)
}

func parseRooms(raw []byte) (RoomsAnswer, error) {
	if !utf8.Valid(raw) {
		return RoomsAnswer{}, ErrProtocol
	}
	var doc struct {
		Rooms        *[]RoomEntry `json:"rooms"`
		CapableSeats *[]string    `json:"capable_seats"`
	}
	if err := decodeJSON(raw, &doc); err != nil || doc.Rooms == nil || doc.CapableSeats == nil {
		return RoomsAnswer{}, ErrProtocol
	}
	return RoomsAnswer{Rooms: *doc.Rooms, CapableSeats: *doc.CapableSeats}, nil
}

// UnmarshalJSON reads one room entry of GET /v1/rooms.
func (e *RoomEntry) UnmarshalJSON(raw []byte) error {
	var w struct {
		Chat        string     `json:"chat"`
		Title       string     `json:"title"`
		Kind        string     `json:"kind"`
		CreatedAt   string     `json:"created_at"`
		MemberCount int        `json:"member_count"`
		Joined      bool       `json:"joined"`
		Usage       *RoomUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	*e = RoomEntry{Chat: w.Chat, Title: w.Title, Kind: w.Kind, CreatedAt: w.CreatedAt, MemberCount: w.MemberCount, Joined: w.Joined, Usage: w.Usage}
	return nil
}

// CreateRoom is POST /v1/rooms: a new group whose only member is the caller.
func (c *Client) CreateRoom(ctx context.Context, baseURL, token, title string) (Channel, error) {
	body, err := marshalChannelBody(struct {
		Title string `json:"title"`
	}{Title: title})
	if err != nil {
		return Channel{}, ErrProtocol
	}
	return c.roomWrite(ctx, http.MethodPost, baseURL, "/v1/rooms", token, body, http.StatusCreated)
}

// RenameRoom is PUT /v1/rooms/{chat}. Only members of a group may rename it.
func (c *Client) RenameRoom(ctx context.Context, baseURL, token, chat, title string) (Channel, error) {
	body, err := marshalChannelBody(struct {
		Title string `json:"title"`
	}{Title: title})
	if err != nil {
		return Channel{}, ErrProtocol
	}
	return c.roomWrite(ctx, http.MethodPut, baseURL, "/v1/rooms/"+chat, token, body, http.StatusOK)
}

// JoinRoom is PUT /v1/rooms/{chat}/membership. Joining is idempotent.
func (c *Client) JoinRoom(ctx context.Context, baseURL, token, chat string) (Channel, error) {
	return c.roomWrite(ctx, http.MethodPut, baseURL, "/v1/rooms/"+chat+"/membership", token, nil, http.StatusOK)
}

// OpenDirect is PUT /v1/direct/{seat}. created is true when the answer is 201.
func (c *Client) OpenDirect(ctx context.Context, baseURL, token, seat string) (Channel, bool, error) {
	status, raw, err := c.doAuthed(ctx, http.MethodPut, baseURL, "/v1/direct/"+seat, token, nil, maxChannelsBody)
	if err != nil {
		return Channel{}, false, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return Channel{}, false, mapRoomStatus(status)
	}
	ch, err := parseListedChannel(raw)
	if err != nil {
		return Channel{}, false, ErrProtocol
	}
	return ch, status == http.StatusCreated, nil
}

// roomWrite sends one room write and reads the channel object it answers.
func (c *Client) roomWrite(ctx context.Context, method, baseURL, path, token string, body []byte, want int) (Channel, error) {
	status, raw, err := c.doAuthed(ctx, method, baseURL, path, token, body, maxChannelsBody)
	if err != nil {
		return Channel{}, err
	}
	if status != want {
		return Channel{}, mapRoomStatus(status)
	}
	ch, err := parseListedChannel(raw)
	if err != nil {
		return Channel{}, ErrProtocol
	}
	return ch, nil
}

// ValidRoomTitle reports whether a room title is allowed (protocol §10): 1 to
// 80 bytes of UTF-8, no control character, no leading or trailing space.
func ValidRoomTitle(title string) bool {
	if len(title) < 1 || len(title) > 80 || !utf8.ValidString(title) {
		return false
	}
	if strings.TrimSpace(title) != title {
		return false
	}
	for _, r := range title {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ValidRoomChat reports whether a chat ID has the shape of a room's: 16
// lower-case hex digits (protocol §10).
func ValidRoomChat(chat string) bool { return validHex(chat, 16) }

// ValidSeatID reports whether a seat ID has the shape of a seat's: 32
// lower-case hex digits.
func ValidSeatID(seat string) bool { return validHex(seat, 32) }

// DirectID is the chat ID of the direct chat between two seats: "d" and the
// first 15 hex digits of SHA-256 of the two seat IDs, lower one first (protocol
// §10). A chat with yourself uses one ID twice.
func DirectID(a, b string) string {
	lo, hi := a, b
	if hi < lo {
		lo, hi = hi, lo
	}
	sum := sha256.Sum256([]byte(lo + hi))
	return "d" + hex.EncodeToString(sum[:])[:15]
}
