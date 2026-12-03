package team

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// G2 seat client (protocol §10): kinds, the hello capability, the rooms=1
// query, room objects, GET /v1/rooms and the four room writes.

const (
	rSrv     = "000102030405060708090a0b0c0d0e0f"
	rAda     = "11111111111111111111111111111111"
	rBen     = "22222222222222222222222222222222"
	rGen     = "0000000000000000"
	rGroup   = "1234567890abcdef"
	rDirect  = "d234567890abcdef"
	rGroupG  = "0001020304050607"
	rCreated = "2026-11-12T09:30:00.000Z"
	rToken   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type canned struct {
	status int
	body   string
	header map[string]string
}

type fakeCall struct {
	method, path, query, body string
	auth                      string
}

type rooms struct {
	mu      sync.Mutex
	replies map[string]canned // key "METHOD path"
	calls   []fakeCall
}

func newRoomsFake(t *testing.T, replies map[string]canned) (*httptest.Server, *rooms) {
	t.Helper()
	f := &rooms{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, fakeCall{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(raw), auth: r.Header.Get("Authorization")})
		rep, ok := f.replies[r.Method+" "+r.URL.Path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for k, v := range rep.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rep.status)
		_, _ = io.WriteString(w, rep.body)
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func (f *rooms) last(t *testing.T) fakeCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no call")
	}
	return f.calls[len(f.calls)-1]
}

func roomObj(chat, kind, access string, members string) string {
	m := ""
	if members != "" {
		m = `,"members":[` + members + `]`
	}
	return `{"owner":"` + rSrv + `","chat":"` + chat + `","title":"seminar","generation":"` + rGroupG + `","created_at":"` + rCreated + `","access":"` + access + `","mirror_last":0,"comments_last":2,"kind":"` + kind + `"` + m + `}`
}

func TestKindOfByChatID(t *testing.T) {
	cases := []struct{ owner, chat, want string }{
		{rAda, rGen, ""},
		{rAda, rGroup, ""},
		{rSrv, rGen, kindGeneralWire},
		{rSrv, rDirect, kindDirectWire},
		{rSrv, rGroup, kindGroupWire},
		{rSrv, "d123", kindGroupWire},
	}
	for _, c := range cases {
		if got := KindOf(rSrv, c.owner, c.chat); got != c.want {
			t.Errorf("KindOf(%s, %s) = %q, want %q", c.owner, c.chat, got, c.want)
		}
	}
}

const (
	kindGeneralWire = "general"
	kindGroupWire   = "group"
	kindDirectWire  = "direct"
)

func TestHelloRoomsCapabilityIsExactlyOne(t *testing.T) {
	for header, want := range map[string]bool{"1": true, "2": false, "": false} {
		h := map[string]string{}
		if header != "" {
			h["Scimux-Rooms"] = header
		}
		srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/hello": {status: 200, body: `{"protocol":1,"server":{"id":"` + rSrv + `","name":"lab"}}`, header: h}})
		got, err := NewClient().Hello(context.Background(), srv.URL)
		if err != nil || got.Rooms != want {
			t.Errorf("hello with Scimux-Rooms %q: Rooms=%v err=%v, want %v", header, got.Rooms, err, want)
		}
	}
}

func TestChannelsRoomsQuerySentOnlyWhenAsked(t *testing.T) {
	srv, f := newRoomsFake(t, map[string]canned{"GET /v1/channels": {status: 200, body: `{"channels":[]}`}})
	c := NewClient()
	if _, err := c.ChannelsRooms(context.Background(), srv.URL, rToken, true, false); err != nil {
		t.Fatal(err)
	}
	if q := f.last(t).query; q != "" {
		t.Fatalf("no rooms, query %q", q)
	}
	if _, err := c.ChannelsRooms(context.Background(), srv.URL, rToken, true, true); err != nil {
		t.Fatal(err)
	}
	if q := f.last(t).query; q != "rooms=1" {
		t.Fatalf("rooms query %q, want rooms=1", q)
	}
	if _, err := c.Channels(context.Background(), srv.URL, rToken, true); err != nil {
		t.Fatal(err)
	}
	if q := f.last(t).query; q != "" {
		t.Fatalf("Channels sends no query, got %q", q)
	}
}

func TestRoomObjectsDecodeWithKindMembersUsageAndStamp(t *testing.T) {
	group := `{"owner":"` + rSrv + `","chat":"` + rGroup + `","title":"seminar","generation":"` + rGroupG + `","created_at":"` + rCreated + `","access":"write","mirror_last":0,"comments_last":2,"kind":"group","members":[{"seat":"` + rAda + `","access":"write"},{"seat":"` + rBen + `","access":"write"}],"usage":{"log_bytes":40,"log_max":1000,"blob_bytes":5,"blob_max":2000,"blobs":1,"blobs_max":3},"renamed_by":"` + rBen + `","renamed_at":"` + rCreated + `"}`
	general := roomObj(rGen, "general", "write", "")
	direct := `{"owner":"` + rSrv + `","chat":"` + rDirect + `","title":"","generation":"` + rGroupG + `","created_at":"` + rCreated + `","access":"write","mirror_last":0,"comments_last":0,"kind":"direct","members":[{"seat":"` + rAda + `","access":"write"}]}`
	srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/channels": {status: 200, body: `{"channels":[` + group + `,` + general + `,` + direct + `]}`}})
	list, err := NewClient().ChannelsRooms(context.Background(), srv.URL, rToken, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("list %+v", list)
	}
	g := list[0]
	if g.Kind != "group" || len(g.Members) != 2 || g.Access != "write" || g.RenamedBy != rBen || g.RenamedAt != rCreated {
		t.Fatalf("group %+v", g)
	}
	if g.Usage == nil || g.Usage.LogBytes != 40 || g.Usage.BlobsMax != 3 || g.Usage.BlobBytes != 5 {
		t.Fatalf("group usage %+v", g.Usage)
	}
	if list[1].Kind != "general" || len(list[1].Members) != 0 {
		t.Fatalf("general %+v", list[1])
	}
	if list[2].Kind != "direct" || list[2].Title != "" || len(list[2].Members) != 1 {
		t.Fatalf("direct %+v", list[2])
	}
}

func TestOrdinaryChannelWithMembersStillRefused(t *testing.T) {
	ordinary := `{"owner":"` + rAda + `","chat":"` + rGroup + `","title":"x","generation":"` + rGroupG + `","created_at":"` + rCreated + `","access":"read","mirror_last":0,"comments_last":0,"members":[{"seat":"` + rBen + `","access":"read"}]}`
	srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/channels": {status: 200, body: `{"channels":[` + ordinary + `]}`}})
	if _, err := NewClient().ChannelsRooms(context.Background(), srv.URL, rToken, true, true); !errors.Is(err, ErrProtocol) {
		t.Fatalf("an ordinary non-owner object with members: %v, want ErrProtocol", err)
	}
}

func TestRoomsAnswerDecodesEntriesAndCapableSeats(t *testing.T) {
	body := `{"rooms":[{"chat":"` + rGen + `","title":"general","kind":"general","created_at":"` + rCreated + `","member_count":2,"joined":true,"usage":{"log_bytes":0,"log_max":1,"blob_bytes":0,"blob_max":1,"blobs":0,"blobs_max":1}},{"chat":"` + rGroup + `","title":"seminar","kind":"group","created_at":"` + rCreated + `","member_count":1,"joined":false}],"capable_seats":["` + rBen + `"]}`
	srv, f := newRoomsFake(t, map[string]canned{"GET /v1/rooms": {status: 200, body: body}})
	got, err := NewClient().Rooms(context.Background(), srv.URL, rToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rooms) != 2 || got.Rooms[0].Kind != "general" || got.Rooms[0].Usage == nil || got.Rooms[1].Usage != nil || got.Rooms[1].Joined || got.Rooms[0].MemberCount != 2 {
		t.Fatalf("rooms %+v", got.Rooms)
	}
	if len(got.CapableSeats) != 1 || got.CapableSeats[0] != rBen {
		t.Fatalf("capable %v", got.CapableSeats)
	}
	if c := f.last(t); c.method != http.MethodGet || c.path != "/v1/rooms" || c.auth != "Bearer "+rToken {
		t.Fatalf("call %+v", c)
	}
	srv2, _ := newRoomsFake(t, map[string]canned{"GET /v1/rooms": {status: 200, body: `{"rooms":[]}`}})
	if _, err := NewClient().Rooms(context.Background(), srv2.URL, rToken); !errors.Is(err, ErrProtocol) {
		t.Fatalf("an answer without capable_seats: %v, want ErrProtocol", err)
	}
	srv3, _ := newRoomsFake(t, map[string]canned{"GET /v1/rooms": {status: 401, body: `{"error":"unauthorized"}`}})
	if _, err := NewClient().Rooms(context.Background(), srv3.URL, rToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("401: %v", err)
	}
}

func TestRoomWritesMapEveryDocumentedStatus(t *testing.T) {
	created := roomObj(rGroup, "group", "write", `{"seat":"`+rAda+`","access":"write"}`)
	type op struct {
		name, method, path string
		call               func(c *Client, srv string) error
		ok                 int
		okBody             string
	}
	ops := []op{
		{"create", http.MethodPost, "/v1/rooms", func(c *Client, s string) error {
			_, err := c.CreateRoom(context.Background(), s, rToken, "seminar")
			return err
		}, 201, created},
		{"rename", http.MethodPut, "/v1/rooms/" + rGroup, func(c *Client, s string) error {
			_, err := c.RenameRoom(context.Background(), s, rToken, rGroup, "seminar")
			return err
		}, 200, created},
		{"join", http.MethodPut, "/v1/rooms/" + rGroup + "/membership", func(c *Client, s string) error {
			_, err := c.JoinRoom(context.Background(), s, rToken, rGroup)
			return err
		}, 200, created},
		{"direct", http.MethodPut, "/v1/direct/" + rBen, func(c *Client, s string) error {
			_, _, err := c.OpenDirect(context.Background(), s, rToken, rBen)
			return err
		}, 201, roomObj(rDirect, "direct", "write", `{"seat":"`+rAda+`","access":"write"}`)},
	}
	errs := map[int]error{400: ErrBadRequest, 401: ErrUnauthorized, 403: ErrForbidden, 404: ErrNoChannel, 409: ErrTitleTaken, 422: ErrUnknownMember, 507: ErrQuota}
	for _, o := range ops {
		for status, want := range errs {
			if (o.name == "join" || o.name == "direct") && status == 409 {
				continue
			}
			if o.name == "direct" && status == 409 {
				continue
			}
			if o.name != "direct" && status == 422 {
				continue
			}
			srv, f := newRoomsFake(t, map[string]canned{o.method + " " + o.path: {status: status, body: `{"error":"x"}`}})
			err := o.call(NewClient(), srv.URL)
			if !errors.Is(err, want) {
				t.Errorf("%s %d: %v, want %v", o.name, status, err, want)
			}
			if c := f.last(t); c.method != o.method || c.path != o.path {
				t.Errorf("%s sent %s %s", o.name, c.method, c.path)
			}
		}
		srv, _ := newRoomsFake(t, map[string]canned{o.method + " " + o.path: {status: o.ok, body: o.okBody}})
		if err := o.call(NewClient(), srv.URL); err != nil {
			t.Errorf("%s %d: %v", o.name, o.ok, err)
		}
	}
}

func TestCreateRoomSendsTheTitleAndOpenDirectReportsCreated(t *testing.T) {
	srv, f := newRoomsFake(t, map[string]canned{
		"POST /v1/rooms":         {status: 201, body: roomObj(rGroup, "group", "write", `{"seat":"`+rAda+`","access":"write"}`)},
		"PUT /v1/direct/" + rBen: {status: 200, body: roomObj(rDirect, "direct", "write", `{"seat":"`+rAda+`","access":"write"}`)},
	})
	c := NewClient()
	if _, err := c.CreateRoom(context.Background(), srv.URL, rToken, "seminar"); err != nil {
		t.Fatal(err)
	}
	if b := f.last(t).body; b != `{"title":"seminar"}` {
		t.Fatalf("create body %q", b)
	}
	_, created, err := c.OpenDirect(context.Background(), srv.URL, rToken, rBen)
	if err != nil || created {
		t.Fatalf("an existing direct chat answers 200: created=%v err=%v", created, err)
	}
	srv2, _ := newRoomsFake(t, map[string]canned{"PUT /v1/direct/" + rBen: {status: 201, body: roomObj(rDirect, "direct", "write", `{"seat":"`+rAda+`","access":"write"}`)}})
	if _, created, err := c.OpenDirect(context.Background(), srv2.URL, rToken, rBen); err != nil || !created {
		t.Fatalf("a new direct chat answers 201: created=%v err=%v", created, err)
	}
}

// Error paths of the room calls (G2 coverage): transport failure, bodies that
// are not valid room answers, and a body that cannot be encoded.
func TestRoomCallsReportUnreachableServerAndBadAnswers(t *testing.T) {
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	gone.Close()
	c := NewClient()
	ctx := context.Background()
	if _, err := c.Rooms(ctx, gone.URL, rToken); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("Rooms on a closed server: %v", err)
	}
	if _, _, err := c.OpenDirect(ctx, gone.URL, rToken, rBen); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("OpenDirect on a closed server: %v", err)
	}
	if _, err := c.JoinRoom(ctx, gone.URL, rToken, rGroup); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("JoinRoom on a closed server: %v", err)
	}

	bad := map[string]canned{
		"GET /v1/rooms":                           {status: 200, body: "{\"rooms\":[{\"chat\":\"\xff\"}],\"capable_seats\":[]}"},
		"POST /v1/rooms":                          {status: 201, body: `{}`},
		"PUT /v1/direct/" + rBen:                  {status: 201, body: `{}`},
		"PUT /v1/rooms/" + rGroup + "/membership": {status: 200, body: `{}`},
	}
	srv, _ := newRoomsFake(t, bad)
	if _, err := c.Rooms(ctx, srv.URL, rToken); !errors.Is(err, ErrProtocol) {
		t.Fatalf("a room answer that is not UTF-8: %v", err)
	}
	if _, err := c.CreateRoom(ctx, srv.URL, rToken, "seminar"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("a create answer without a channel: %v", err)
	}
	if _, _, err := c.OpenDirect(ctx, srv.URL, rToken, rBen); !errors.Is(err, ErrProtocol) {
		t.Fatalf("a direct answer without a channel: %v", err)
	}
	if _, err := c.JoinRoom(ctx, srv.URL, rToken, rGroup); !errors.Is(err, ErrProtocol) {
		t.Fatalf("a join answer without a channel: %v", err)
	}

	entry, _ := newRoomsFake(t, map[string]canned{"GET /v1/rooms": {status: 200, body: `{"rooms":[1],"capable_seats":[]}`}})
	if _, err := c.Rooms(ctx, entry.URL, rToken); !errors.Is(err, ErrProtocol) {
		t.Fatalf("a room entry that is not an object: %v", err)
	}
}

// A body that cannot be encoded refuses the create and the rename before any
// request is sent (the hook is the one channel writes already use in tests).
func TestRoomTitleBodyThatCannotBeEncodedSendsNothing(t *testing.T) {
	orig := marshalChannelBody
	t.Cleanup(func() { marshalChannelBody = orig })
	marshalChannelBody = func(any) ([]byte, error) { return nil, errors.New("synthetic encode failure") }
	srv, f := newRoomsFake(t, map[string]canned{})
	c := NewClient()
	if _, err := c.CreateRoom(context.Background(), srv.URL, rToken, "seminar"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("create: %v", err)
	}
	if _, err := c.RenameRoom(context.Background(), srv.URL, rToken, rGroup, "seminar"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("rename: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 0 {
		t.Fatalf("a body that cannot be encoded sent %d requests", len(f.calls))
	}
}

// A room listed with an unknown kind, or with a rename stamp that is not a
// seat ID, is refused as a protocol error (§10, §6 rules).
func TestRoomListingRefusesUnknownKindAndBadStamp(t *testing.T) {
	member := `{"seat":"` + rAda + `","access":"write"}`
	badKind := roomObj(rGroup, "weird", "write", member)
	badStamp := `{"owner":"` + rSrv + `","chat":"` + rGroup + `","title":"seminar","generation":"` + rGroupG + `","created_at":"` + rCreated + `","access":"write","mirror_last":0,"comments_last":0,"kind":"group","members":[` + member + `],"renamed_by":"not-a-seat"}`
	for name, obj := range map[string]string{"kind": badKind, "stamp": badStamp} {
		srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/channels": {status: 200, body: `{"channels":[` + obj + `]}`}})
		if _, err := NewClient().ChannelsRooms(context.Background(), srv.URL, rToken, true, true); !errors.Is(err, ErrProtocol) {
			t.Fatalf("a room with a bad %s: %v, want ErrProtocol", name, err)
		}
	}
}

// A room call answered with a status the room routes do not document keeps
// the channel mapping (rooms.go mapRoomStatus default).
func TestRoomCallUndocumentedStatusKeepsTheChannelMapping(t *testing.T) {
	srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/rooms": {status: 500, body: `{"error":"x"}`}})
	_, err := NewClient().Rooms(context.Background(), srv.URL, rToken)
	if err == nil || err.Error() != mapChannelStatus(500).Error() {
		t.Fatalf("a 500 on a room call: %v, want the channel mapping %v", err, mapChannelStatus(500))
	}
}

// A room whose members are not a list of members is refused (§10 room
// objects carry members of their own shape).
func TestRoomMembersThatAreNotAListAreRefused(t *testing.T) {
	obj := roomObj(rGroup, "group", "write", `{"seat":5}`)
	srv, _ := newRoomsFake(t, map[string]canned{"GET /v1/channels": {status: 200, body: `{"channels":[` + obj + `]}`}})
	if _, err := NewClient().ChannelsRooms(context.Background(), srv.URL, rToken, true, true); !errors.Is(err, ErrProtocol) {
		t.Fatalf("members with a number seat: %v, want ErrProtocol", err)
	}
}
