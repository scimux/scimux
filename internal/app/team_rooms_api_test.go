package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/identity"
	"github.com/scimux/scimux/internal/team"
)

// G2 subscriptions (plan §2.3, protocol §10): room subscriptions, the rooms
// directory, the clocks and the compatibility of the persisted file.

const (
	roomChat   = "1234567890abcdef"
	roomGen    = "0000000000000000"
	roomGroupG = "cccccccccccccccc"
)

// roomChannel is one room object of GET /v1/channels?rooms=1 for teamServerID.
func roomChannel(chat, title, kind, members, usage, stamp string, mirrorLast uint64) string {
	extra := ""
	if members != "" {
		extra += `,"members":[` + members + `]`
	}
	if usage != "" {
		extra += `,"usage":` + usage
	}
	if stamp != "" {
		extra += `,"renamed_by":"` + stamp + `","renamed_at":"2026-11-14T09:31:00.000Z"`
	}
	return `{"owner":"` + teamServerID + `","chat":"` + chat + `","title":"` + title + `","generation":"` + subGen + `","created_at":"2026-11-14T09:30:00.000Z","access":"write","mirror_last":` +
		jsonUint(mirrorLast) + `,"comments_last":0,"kind":"` + kind + `"` + extra + `}`
}

func jsonUint(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func member(seat, access string) string {
	return `{"seat":"` + seat + `","access":"` + access + `"}`
}

// roomsAnswer is GET /v1/rooms for the fake: general and the group, and who can ask.
func roomsAnswer(capable ...string) string {
	cap := make([]string, 0, len(capable))
	for _, c := range capable {
		cap = append(cap, `"`+c+`"`)
	}
	return `{"rooms":[` +
		`{"chat":"` + roomGen + `","title":"general","kind":"general","created_at":"2026-11-12T09:30:00.000Z","member_count":2,"joined":true,"usage":{"log_bytes":0,"log_max":268435456,"blob_bytes":0,"blob_max":268435456,"blobs":0,"blobs_max":4096}},` +
		`{"chat":"` + roomChat + `","title":"Synthetic room","kind":"group","created_at":"2026-11-14T09:30:00.000Z","member_count":1,"joined":true}` +
		`],"capable_seats":[` + strings.Join(cap, ",") + `]}`
}

// roomsOffScript is a fake lab with the rooms capability and one room, which
// the caller has joined.
func roomsScript(channels ...string) *subScript {
	return &subScript{
		roomsHeader:  true,
		channelsBody: channelsOf(channels...),
		roomsBody:    roomsAnswer(subOwner),
		seatsBody:    seatsOf(subOwnerB, "Ben", subOwner, "Ada"),
	}
}

func callsTo(calls []subCall, path string) []subCall {
	var out []subCall
	for _, c := range calls {
		if c.path == path {
			out = append(out, c)
		}
	}
	return out
}

func TestRoomsOffAsksNoRoomsAndShowsNoDirectory(t *testing.T) {
	script := &subScript{channelsBody: channelsOf(guestChannel(subOwner, subChat, "Synthetic title", subGen, "read", 1))}
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, rec := readSubList(t, h)
	if n := countSubPath(script.snapshot(), "/v1/rooms"); n != 0 {
		t.Fatalf("a server without the capability was asked for rooms %d times", n)
	}
	for _, c := range callsTo(script.snapshot(), "/v1/channels") {
		if c.query != "" {
			t.Fatalf("channels asked with %q without the capability", c.query)
		}
	}
	if list.Directory != nil || strings.Contains(rec.Body.String(), `"directory"`) {
		t.Fatalf("a server without the capability has no directory: %s", rec.Body.String())
	}
}

func TestRoomSubscriptionTakesTheServerNameAndNeverAsksForSeatsPerRoom(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	h, _, _ := subSurface(t, script)
	clock := holdClock(t, h)
	var last subListBody
	for tick := 0; tick < 7; tick++ { // 0 s to 60 s, one tick every 10 s
		last, _ = readSubList(t, h)
		*clock = clock.Add(10 * time.Second)
	}
	sub := mustFindSub(t, last, teamServerID, roomChat, subGen)
	if sub.OwnerName != "Lab One" {
		t.Fatalf("a room's owner name is the server name: %+v", sub)
	}
	calls := script.snapshot()
	if n := countSubPath(calls, "/v1/seats"); n != 2 {
		t.Fatalf("seat reads = %d, want 2: the directory roster once a minute (0 s and 60 s) and nothing else", n)
	}
	if rooms, channels := countSubPath(calls, "/v1/rooms"), countSubPath(calls, "/v1/channels"); rooms != channels || channels != 7 {
		t.Fatalf("one rooms ask per channels ask: rooms=%d channels=%d", rooms, channels)
	}
}

func TestRoomMirrorIsNeverFetched(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 3))
	script.mirrorBody = subPage(subGen, 3, false, subRecord(1, `{"x":1}`))
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	path := "/api/team/subscriptions/" + teamServerID + "/" + teamServerID + "/" + roomChat + "/" + subGen
	if rec := doTeam(h, http.MethodGet, path, ""); rec.Code != http.StatusOK {
		t.Fatalf("read %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range script.snapshot() {
		if strings.HasSuffix(c.path, "/mirror") {
			t.Fatalf("a room's mirror was fetched: %s", c.path)
		}
	}
}

func TestLaneIndexSkipsServerRooms(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Shared lane · Notes", "group", member(subOwner, "write"), "", "", 2))
	script.mirrorBody = subPage(subGen, 2, false, subRecord(1, `{"x":1}`), subRecord(2, `{"x":2}`))
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	if mustFindSub(t, list, teamServerID, roomChat, subGen).Lane != nil {
		t.Fatal("a group named like a lane is not a lane")
	}
	for _, c := range script.snapshot() {
		if strings.HasSuffix(c.path, "/mirror") {
			t.Fatalf("a lane pull ran for a room: %s", c.path)
		}
	}
}

func TestRoomsFailureKeepsChannelsAndMarksTheDirectoryStale(t *testing.T) {
	script := roomsScript(
		roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0),
		guestChannel(subOwnerB, subChatB, "Ordinary chat", subGenB, "read", 1),
	)
	script.roomsStatus = http.StatusInternalServerError
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	mustFindSub(t, list, teamServerID, roomChat, subGen)
	mustFindSub(t, list, subOwnerB, subChatB, subGenB)
	if list.Servers[0].Delivery != "ok" {
		t.Fatalf("a failed rooms ask does not change delivery: %+v", list.Servers)
	}
	if len(list.Directory) != 1 || !list.Directory[0].Stale {
		t.Fatalf("the directory is stale: %+v", list.Directory)
	}
}

func TestDirectoryListsTheRoomsOfACapableServer(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	self, err := identity.LoadInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Directory) != 1 {
		t.Fatalf("directory %+v", list.Directory)
	}
	d := list.Directory[0]
	if d.Server != teamServerID || d.Self != string(self) {
		t.Fatalf("server and self: %+v", d)
	}
	if len(d.Rooms) != 2 || d.Rooms[0].Kind != "general" || d.Rooms[1].Kind != "group" || d.Rooms[1].MemberCount != 1 || !d.Rooms[1].Joined {
		t.Fatalf("rooms %+v", d.Rooms)
	}
	if d.CapableSeats == nil || len(*d.CapableSeats) != 1 || (*d.CapableSeats)[0] != subOwner {
		t.Fatalf("capable seats %v", d.CapableSeats)
	}
	if len(d.Seats) != 2 || d.Seats[0] != (subSeat{ID: subOwnerB, Name: "Ben"}) || d.Seats[1] != (subSeat{ID: subOwner, Name: "Ada"}) {
		t.Fatalf("seats in the order the server sent them: %+v", d.Seats)
	}
	if d.Stale {
		t.Fatal("a directory that was just answered is not stale")
	}
}

// D2 (G9a, review-G8): an answer with no capable seats is an empty list, which
// the page reads as "every other seat needs to update". A directory that has no
// answer yet has no capable_seats at all, so the page shows no hint.
func TestDirectoryKeepsAnEmptyCapableListApartFromAbsent(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	script.roomsBody = roomsAnswer()
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	if len(list.Directory) != 1 {
		t.Fatalf("directory %+v", list.Directory)
	}
	if d := list.Directory[0]; d.CapableSeats == nil || len(*d.CapableSeats) != 0 {
		t.Fatalf("an answer with no capable seats is an empty list, not absent: %v", d.CapableSeats)
	}
}

func TestDirectoryWithNoAnswerHasNoCapableList(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	script.roomsStatus = http.StatusInternalServerError
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	if len(list.Directory) != 1 || !list.Directory[0].Stale {
		t.Fatalf("the directory is stale: %+v", list.Directory)
	}
	if list.Directory[0].CapableSeats != nil {
		t.Fatalf("a directory with no answer has no capable_seats: %v", *list.Directory[0].CapableSeats)
	}
}

func TestOfflineServerKeepsItsLastDirectory(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	h, _, _ := subSurface(t, script)
	clock := holdClock(t, h)
	readSubList(t, h)
	script.mu.Lock()
	script.dropPath = "/v1/hello"
	script.mu.Unlock()
	*clock = clock.Add(10 * time.Second)
	list, _ := readSubList(t, h)
	if list.Servers[0].Delivery != "offline" {
		t.Fatalf("delivery %q", list.Servers[0].Delivery)
	}
	if len(list.Directory) != 1 || len(list.Directory[0].Rooms) != 2 || list.Directory[0].Stale {
		t.Fatalf("an offline server keeps its last directory with no extra field: %+v", list.Directory)
	}
}

func TestRoomSubscriptionViewCarriesItsRoomFields(t *testing.T) {
	members := member(subOwner, "write") + `,` + member(subOwnerB, "write")
	usage := `{"log_bytes":40,"log_max":1000,"blob_bytes":5,"blob_max":2000,"blobs":1,"blobs_max":3}`
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", members, usage, subOwnerB, 2))
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, roomChat, subGen)
	if sub.Kind != "group" || len(sub.Members) != 2 {
		t.Fatalf("kind and members: %+v", sub)
	}
	if sub.Members[0] != (subMember{Seat: subOwner, Name: "Ada", Access: "write"}) || sub.Members[1] != (subMember{Seat: subOwnerB, Name: "Ben", Access: "write"}) {
		t.Fatalf("members with names from the roster: %+v", sub.Members)
	}
	if sub.Usage == nil || sub.Usage.Blobs != 1 || sub.Usage.LogMax != 1000 {
		t.Fatalf("usage %+v", sub.Usage)
	}
	if sub.RenamedBy != subOwnerB || sub.RenamedByName != "Ben" || sub.RenamedAt != "2026-11-14T09:31:00.000Z" {
		t.Fatalf("rename %+v", sub)
	}
}

func TestRoomKindIsKnownAfterARestartBeforeAnyAnswer(t *testing.T) {
	script := &subScript{roomsHeader: true, channelsStatus: http.StatusInternalServerError}
	h, dir, _ := subSurface(t, script)
	seedSub(t, dir, team.Subscription{
		Server: teamServerID, Owner: teamServerID, Chat: roomChat, Generation: subGen,
		ServerName: "Lab One", OwnerName: "Lab One", Title: "Synthetic room",
		Access: "write", State: "live", MirrorLast: 0, FirstSeen: "2026-11-12T09:30:00Z",
	})
	holdClock(t, h)
	list, _ := readSubList(t, h)
	sub := mustFindSub(t, list, teamServerID, roomChat, subGen)
	if sub.Kind != "group" {
		t.Fatalf("kind from the chat ID: %+v", sub)
	}
	if sub.Members != nil || sub.Usage != nil {
		t.Fatalf("members and usage come after the first answer: %+v", sub)
	}
}

// baseSubKeys are the keys the base seat writes for a subscription. A room
// subscription writes no other key: the file format is unchanged (§2.5).
var baseSubKeys = map[string]bool{
	"server": true, "owner": true, "chat": true, "generation": true, "server_name": true,
	"owner_name": true, "title": true, "access": true, "state": true, "mirror_last": true,
	"seen_mirror": true, "comments_last": true, "seen_comments": true, "first_seen": true,
	"owner_frontier": true,
}

func TestRoomSubscriptionsKeepTheBaseFileFormat(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), `{"log_bytes":1,"log_max":2,"blob_bytes":0,"blob_max":2,"blobs":0,"blobs_max":1}`, subOwner, 0))
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	raw, err := os.ReadFile(filepath.Join(dir, team.SubsFile))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		V             int              `json:"v"`
		Subscriptions []map[string]any `json:"subscriptions"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sub := range file.Subscriptions {
		for key := range sub {
			if !baseSubKeys[key] {
				t.Fatalf("the file gains key %q: %s", key, raw)
			}
		}
		if sub["chat"] == roomChat {
			found = true
			if sub["owner_name"] != "Lab One" {
				t.Fatalf("a room is named by its server: %s", raw)
			}
		}
	}
	if !found {
		t.Fatalf("no room subscription in %s", raw)
	}
	if _, err := team.LoadSubs(dir); err != nil {
		t.Fatal(err)
	}
}

// TestOrdinarySubscriptionJSONStaysTheBaseShape pins the wire shape of an
// ordinary subscription: the room fields are omitted, so the base keys
// remain byte-identical (G2, plan §2.3).
func TestOrdinarySubscriptionJSONStaysTheBaseShape(t *testing.T) {
	list := subListResponse{
		Subscriptions: []subscriptionView{{
			Server: teamServerID, ServerName: "Lab One", Owner: subOwner, OwnerName: "Ada",
			Chat: subChat, Generation: subGen, Title: "Synthetic title", Access: "read", State: "live",
			MirrorLast: 4, SeenMirror: 1, CommentsLast: 2, SeenComments: 0, Unread: true,
			FirstSeen: "2026-11-12T09:30:00Z",
		}},
		Servers: []subscriptionServerView{{ID: teamServerID, Delivery: "ok"}},
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"subscriptions":[{"server":"` + teamServerID + `","server_name":"Lab One","owner":"` + subOwner +
		`","owner_name":"Ada","chat":"` + subChat + `","generation":"` + subGen +
		`","title":"Synthetic title","access":"read","state":"live","mirror_last":4,"seen_mirror":1,` +
		`"comments_last":2,"seen_comments":0,"unread":true,"first_seen":"2026-11-12T09:30:00Z"}],` +
		`"servers":[{"id":"` + teamServerID + `","delivery":"ok"}],"truncated":false}`
	if string(raw) != want {
		t.Fatalf("ordinary list JSON\n got %s\nwant %s", raw, want)
	}
}

// TestRefusedServerEndsItsRoomsAndDropsNothingSilently: a refused server keeps
// its room subscription, which ends, and reports delivery "refused" as today
// (pins the base behaviour for rooms).
func TestRefusedServerEndsItsRoomsAndDropsNothingSilently(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	h, _, _ := subSurface(t, script)
	clock := holdClock(t, h)
	readSubList(t, h)
	script.mu.Lock()
	script.channelsStatus = http.StatusUnauthorized
	script.mu.Unlock()
	*clock = clock.Add(10 * time.Second)
	list, _ := readSubList(t, h)
	if list.Servers[0].Delivery != "refused" {
		t.Fatalf("delivery %q, want refused", list.Servers[0].Delivery)
	}
	sub := mustFindSub(t, list, teamServerID, roomChat, subGen)
	if sub.State != "ended" {
		t.Fatalf("the room ends, it is not dropped: %+v", sub)
	}
}

// TestNeedsSeatsIgnoresRoomsButNotOrdinaryChannels: a room subscription never
// asks for owner names; an ordinary channel from a seat still does (G2).
func TestNeedsSeatsIgnoresRoomsButNotOrdinaryChannels(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	room := team.Subscription{Server: teamServerID, Owner: teamServerID, Chat: roomChat, Access: "write"}
	ordinary := team.Subscription{Server: teamServerID, Owner: subOwner, Chat: subChat, Access: "read"}
	owned := team.Subscription{Server: teamServerID, Owner: teamServerID, Chat: subChat, Access: "owner"}
	if needsSeats([]team.Subscription{room}, teamServerID, subAsk{}, now) {
		t.Fatal("a room asks for owner names")
	}
	if !needsSeats([]team.Subscription{room, ordinary}, teamServerID, subAsk{}, now) {
		t.Fatal("an ordinary channel from a seat still asks for names")
	}
	if needsSeats([]team.Subscription{owned}, teamServerID, subAsk{}, now) {
		t.Fatal("an owned channel never asks for names")
	}
}

// baseSubscription and baseSubsFile are the base seat's persisted types, copied
// from 3b2db83 (internal/team/subs.go). A strict decode proves that a file
// written with room subscriptions adds no field the base does not know (§2.5).
type baseSubscription struct {
	Server        string          `json:"server"`
	Owner         string          `json:"owner"`
	Chat          string          `json:"chat"`
	Generation    string          `json:"generation"`
	ServerName    string          `json:"server_name"`
	OwnerName     string          `json:"owner_name"`
	Title         string          `json:"title"`
	Access        string          `json:"access"`
	State         string          `json:"state"`
	MirrorLast    uint64          `json:"mirror_last"`
	SeenMirror    uint64          `json:"seen_mirror"`
	CommentsLast  uint64          `json:"comments_last"`
	SeenComments  uint64          `json:"seen_comments"`
	FirstSeen     string          `json:"first_seen"`
	OwnerFrontier json.RawMessage `json:"owner_frontier,omitempty"`
}

type baseSubsFile struct {
	V             int                `json:"v"`
	Subscriptions []baseSubscription `json:"subscriptions"`
}

func TestRoomSubscriptionsDecodeWithTheBaseStruct(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), `{"log_bytes":1,"log_max":2,"blob_bytes":0,"blob_max":2,"blobs":0,"blobs_max":1}`, subOwner, 0))
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	raw, err := os.ReadFile(filepath.Join(dir, team.SubsFile))
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var file baseSubsFile
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("the base struct refuses the file: %v: %s", err, raw)
	}
	if len(file.Subscriptions) == 0 || file.Subscriptions[0].Chat != roomChat {
		t.Fatalf("the room is not in the file: %s", raw)
	}
}

// TestRoomOwnerNameFollowsTheServerName: a room subscription whose owner name
// is stale takes the server's current name on the next listing (G2).
func TestRoomOwnerNameFollowsTheServerName(t *testing.T) {
	script := roomsScript(roomChannel(roomChat, "Synthetic room", "group", member(subOwner, "write"), "", "", 0))
	h, dir, _ := subSurface(t, script)
	seedSub(t, dir, team.Subscription{
		Server: teamServerID, Owner: teamServerID, Chat: roomChat, Generation: subGen,
		ServerName: "Lab One", OwnerName: "Old name", Title: "Synthetic room",
		Access: "write", State: "live", FirstSeen: "2026-11-12T09:30:00Z",
	})
	holdClock(t, h)
	list, _ := readSubList(t, h)
	if sub := mustFindSub(t, list, teamServerID, roomChat, subGen); sub.OwnerName != "Lab One" {
		t.Fatalf("a room's owner name is the server name: %+v", sub)
	}
}
