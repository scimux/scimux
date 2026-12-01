package team

import (
	"context"
	"errors"
)

// Rooms of a team server (protocol §10). Stubs for the G2 red commit.

// ErrTitleTaken is a room title another room of the server has (409).
var ErrTitleTaken = errors.New("team: title taken")

// ErrBadRequest is a request the server refuses as malformed (400).
var ErrBadRequest = errors.New("team: bad request")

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

// KindOf is the kind of a chat of a server, from its chat ID. "" for an ordinary channel.
func KindOf(server, owner, chat string) string { return "" }

// Rooms is GET /v1/rooms. Stub.
func (c *Client) Rooms(ctx context.Context, baseURL, token string) (RoomsAnswer, error) {
	return RoomsAnswer{}, nil
}

// CreateRoom is POST /v1/rooms. Stub.
func (c *Client) CreateRoom(ctx context.Context, baseURL, token, title string) (Channel, error) {
	return Channel{}, nil
}

// RenameRoom is PUT /v1/rooms/{chat}. Stub.
func (c *Client) RenameRoom(ctx context.Context, baseURL, token, chat, title string) (Channel, error) {
	return Channel{}, nil
}

// JoinRoom is PUT /v1/rooms/{chat}/membership. Stub.
func (c *Client) JoinRoom(ctx context.Context, baseURL, token, chat string) (Channel, error) {
	return Channel{}, nil
}

// OpenDirect is PUT /v1/direct/{seat}; created is true on 201. Stub.
func (c *Client) OpenDirect(ctx context.Context, baseURL, token, seat string) (Channel, bool, error) {
	return Channel{}, false, nil
}

// ChannelsRooms is GET /v1/channels, with ?rooms=1 when rooms is true. Stub.
func (c *Client) ChannelsRooms(ctx context.Context, baseURL, token string, skipInvalidIDs, rooms bool) ([]Channel, error) {
	return nil, nil
}
