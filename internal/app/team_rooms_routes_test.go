package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scimux/scimux/internal/identity"
	"github.com/scimux/scimux/internal/team"
)

// G3 room routes (plan §2.3, brief R-a..R-c): create, rename, join, direct,
// the refresh after a write, and the leave guard on the removal route.

const (
	routeDirect = "d234567890abcdef"
	routeRooms  = "/api/team/servers/" + teamServerID + "/rooms"
)

// newRoomScript is a lab that advertises rooms and lists none yet.
func newRoomScript() *subScript {
	return &subScript{roomsHeader: true, channelsBody: channelsOf(), seatsBody: seatsOf(subOwner, "Ada", subOwnerB, "Ben")}
}

func (s *subScript) answer(key string, status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replies == nil {
		s.replies = map[string]subReply{}
	}
	s.replies[key] = subReply{status: status, body: body}
}

func (s *subScript) setChannels(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channelsBody = body
}

func callsWith(calls []subCall, method, path string) []subCall {
	var out []subCall
	for _, c := range calls {
		if c.method == method && c.path == path {
			out = append(out, c)
		}
	}
	return out
}

func subsBytes(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, team.SubsFile))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func roomSubPath(chat string) string {
	return "/api/team/subscriptions/" + teamServerID + "/" + teamServerID + "/" + chat + "/" + subGen
}

func decodeSubView(t *testing.T, rec *httptest.ResponseRecorder) subView {
	t.Helper()
	var view subView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("view %q: %v", rec.Body.String(), err)
	}
	return view
}

func TestRoomCreateAnswersTheRoomViewAfterAnImmediateRefresh(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	script.setChannels(channelsOf(group))
	h, _, _ := subSurface(t, script)
	rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	view := decodeSubView(t, rec)
	if view.Server != teamServerID || view.Chat != roomChat || view.Kind != "group" || view.Title != "seminar" || view.Access != "write" || view.OwnerName != "Lab One" {
		t.Fatalf("room view %+v", view)
	}
	if len(view.Members) != 1 || view.Members[0].Seat != subOwner || view.Members[0].Name != "Ada" {
		t.Fatalf("members %+v", view.Members)
	}
	calls := script.snapshot()
	posts := callsWith(calls, http.MethodPost, "/v1/rooms")
	if len(posts) != 1 || posts[0].body != `{"title":"seminar"}` || posts[0].auth != "Bearer "+teamToken {
		t.Fatalf("the write sent %+v", posts)
	}
	if n := countSubPath(calls, "/v1/channels"); n != 1 {
		t.Fatalf("the write refreshes its server at once: channels asks = %d", n)
	}
}

func TestRoomRoutesRefuseBadInputBeforeAnyNetworkCall(t *testing.T) {
	long := `{"title":"` + strings.Repeat("x", 5000) + `"}`
	chatPath := routeRooms + "/" + roomChat
	for _, tc := range []struct{ name, method, path, body string }{
		{"empty body", http.MethodPost, routeRooms, ""},
		{"not JSON", http.MethodPost, routeRooms, "{"},
		{"unknown field", http.MethodPost, routeRooms, `{"title":"seminar","extra":1}`},
		{"trailing value", http.MethodPost, routeRooms, `{"title":"seminar"} {}`},
		{"oversized", http.MethodPost, routeRooms, long},
		{"empty title", http.MethodPost, routeRooms, `{"title":""}`},
		{"leading space", http.MethodPost, routeRooms, `{"title":" seminar"}`},
		{"control character", http.MethodPost, routeRooms, `{"title":"semi\u0007nar"}`},
		{"title over 80 bytes", http.MethodPost, routeRooms, `{"title":"` + strings.Repeat("x", 81) + `"}`},
		{"rename empty", http.MethodPut, chatPath, `{"title":""}`},
		{"rename unknown field", http.MethodPut, chatPath, `{"title":"x","x":1}`},
		{"join with a body", http.MethodPut, chatPath + "/membership", `{"x":1}`},
		{"join with a malformed chat", http.MethodPut, routeRooms + "/NOTHEX/membership", ""},
		{"direct with a malformed seat", http.MethodPut, routeRooms[:len(routeRooms)-len("/rooms")] + "/direct/bad", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			h, _, _ := subSurface(t, script)
			assertAPIError(t, doTeam(h, tc.method, tc.path, tc.body), http.StatusBadRequest, "bad_request")
			if n := len(script.snapshot()); n != 0 {
				t.Fatalf("%d requests reached the server", n)
			}
		})
	}
}

func TestRoomRoutesNeedAJoinedServer(t *testing.T) {
	script := newRoomScript()
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPost, "/api/team/servers/"+teamOtherID+"/rooms", `{"title":"seminar"}`), http.StatusNotFound, "not_found")
	if n := len(script.snapshot()); n != 0 {
		t.Fatalf("%d requests for a server that is not joined", n)
	}
}

func TestRoomRoutesNeedTheRoomsCapability(t *testing.T) {
	script := newRoomScript()
	script.roomsHeader = false
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusNotFound, "not_found")
	if n := len(callsWith(script.snapshot(), http.MethodPost, "/v1/rooms")); n != 0 {
		t.Fatalf("a server without the capability got %d room writes", n)
	}
}

func TestRoomRoutesSendNoTokenToAServerThatIsNotTheStoredOne(t *testing.T) {
	script := newRoomScript()
	script.helloID = teamOtherID
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusBadGateway, "bad_server")
	for _, c := range script.snapshot() {
		if c.auth != "" {
			t.Fatalf("the token was sent to a server that named another id: %s %s", c.method, c.path)
		}
	}
}

func TestRoomRoutesMapEveryStatusToItsWord(t *testing.T) {
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	chatPath := routeRooms + "/" + roomChat
	type route struct {
		name, method, path, body, key string
		statuses                      []int
	}
	common := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusInsufficientStorage, http.StatusInternalServerError}
	for _, r := range []route{
		{"create", http.MethodPost, routeRooms, `{"title":"seminar"}`, "POST /v1/rooms", append([]int{http.StatusConflict}, common...)},
		{"rename", http.MethodPut, chatPath, `{"title":"seminar"}`, "PUT /v1/rooms/" + roomChat, append([]int{http.StatusConflict}, common...)},
		{"join", http.MethodPut, chatPath + "/membership", "", "PUT /v1/rooms/" + roomChat + "/membership", common},
		{"direct", http.MethodPut, routeRooms[:len(routeRooms)-len("/rooms")] + "/direct/" + subOwnerB, "", "PUT /v1/direct/" + subOwnerB, append([]int{http.StatusUnprocessableEntity}, common...)},
	} {
		for _, status := range r.statuses {
			t.Run(r.name+" "+http.StatusText(status), func(t *testing.T) {
				script := newRoomScript()
				script.answer(r.key, status, `{"error":"x"}`)
				script.setChannels(channelsOf(group))
				h, _, _ := subSurface(t, script)
				rec := doTeam(h, r.method, r.path, r.body)
				want := map[int]struct {
					code   int
					reason string
				}{
					http.StatusBadRequest:          {400, "bad_request"},
					http.StatusUnauthorized:        {502, "refused"},
					http.StatusForbidden:           {403, "forbidden"},
					http.StatusNotFound:            {404, "not_found"},
					http.StatusConflict:            {409, "title_taken"},
					http.StatusUnprocessableEntity: {422, "unknown_member"},
					http.StatusInsufficientStorage: {507, "room_full"},
					http.StatusInternalServerError: {502, "bad_server"},
				}[status]
				assertAPIError(t, rec, want.code, want.reason)
			})
		}
	}
}

func TestRoomRoutesAnswerTheRoomViewOfEachWrite(t *testing.T) {
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	direct := roomChannel(routeDirect, "", "direct", member(subOwner, "write")+","+member(subOwnerB, "write"), "", "", 0)
	chatPath := routeRooms + "/" + roomChat
	directPath := routeRooms[:len(routeRooms)-len("/rooms")] + "/direct/" + subOwnerB
	for _, tc := range []struct {
		name, method, path, body, key string
		status                        int
		body2, chat, kind             string
	}{
		{"rename", http.MethodPut, chatPath, `{"title":"seminar"}`, "PUT /v1/rooms/" + roomChat, http.StatusOK, group, roomChat, "group"},
		{"join", http.MethodPut, chatPath + "/membership", "", "PUT /v1/rooms/" + roomChat + "/membership", http.StatusOK, group, roomChat, "group"},
		{"direct created", http.MethodPut, directPath, "", "PUT /v1/direct/" + subOwnerB, http.StatusCreated, direct, routeDirect, "direct"},
		{"direct existing", http.MethodPut, directPath, "", "PUT /v1/direct/" + subOwnerB, http.StatusOK, direct, routeDirect, "direct"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			script.answer(tc.key, tc.status, tc.body2)
			script.setChannels(channelsOf(group, direct))
			h, _, _ := subSurface(t, script)
			rec := doTeam(h, tc.method, tc.path, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d %s", rec.Code, rec.Body.String())
			}
			view := decodeSubView(t, rec)
			if view.Chat != tc.chat || view.Kind != tc.kind || view.Server != teamServerID || view.OwnerName != "Lab One" {
				t.Fatalf("view %+v", view)
			}
		})
	}
}

func TestRoomWriteRefreshesItsServerWithoutTheTenSecondGate(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	script.setChannels(channelsOf(group))
	if rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	if n := countSubPath(script.snapshot(), "/v1/channels"); n != 2 {
		t.Fatalf("channels asks = %d, want 2: the list and the write's refresh", n)
	}
	list, _ := readSubList(t, h)
	mustFindSub(t, list, teamServerID, roomChat, subGen)
	if n := countSubPath(script.snapshot(), "/v1/channels"); n != 2 {
		t.Fatalf("the next list at the same instant asks again: %d", n)
	}
}

func TestRoomWriteRefreshLeavesOtherServersAlone(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	other := newRoomScript()
	other.helloID = teamOtherID
	srvB := httptest.NewServer(other)
	t.Cleanup(srvB.Close)
	joinLab(t, dir, teamOtherID, srvB.URL)
	readSubList(t, h)
	before := countSubPath(other.snapshot(), "/v1/channels")
	script.setChannels(channelsOf(group))
	if rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	if after := countSubPath(other.snapshot(), "/v1/channels"); after != before {
		t.Fatalf("the write refreshed a server it did not write to: %d -> %d", before, after)
	}
}

func TestRoomWriteWithAFailedRefreshAnswersTheDeliveryWord(t *testing.T) {
	for _, tc := range []struct {
		name, word string
		channels   int
		drop       string
	}{
		{"changed", "bad_server", http.StatusInternalServerError, ""},
		{"offline", "unreachable", 0, "/v1/channels"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
			script.answer("POST /v1/rooms", http.StatusCreated, group)
			script.channelsStatus = tc.channels
			script.dropPath = tc.drop
			h, _, _ := subSurface(t, script)
			assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusBadGateway, tc.word)
			if n := len(callsWith(script.snapshot(), http.MethodPost, "/v1/rooms")); n != 1 {
				t.Fatalf("the write was sent %d times", n)
			}
		})
	}
}

func TestRoomWritesAndListsRunConcurrently(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	script.setChannels(channelsOf(group))
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	var wg sync.WaitGroup
	failures := make(chan string, 16)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`); rec.Code != http.StatusCreated {
				failures <- "create " + rec.Body.String()
			}
		}()
		go func() {
			defer wg.Done()
			if rec := doTeam(h, http.MethodGet, "/api/team/subscriptions", ""); rec.Code != http.StatusOK {
				failures <- "list " + rec.Body.String()
			}
		}()
	}
	wg.Wait()
	close(failures)
	for f := range failures {
		t.Error(f)
	}
}

func TestLeaveGroupLeavesTheServerAndRemovesTheLocalCopy(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.setChannels(channelsOf(group))
	h, dir, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	copyFile := seedRemovalCopy(t, dir, team.CopyID{Server: teamServerID, Owner: teamServerID, Chat: roomChat, Generation: subGen})
	if _, err := os.Stat(copyFile); err != nil {
		t.Fatalf("the copy is on disk before the leave: %v", err)
	}
	script.answer("DELETE /v1/channels/"+teamServerID+"/"+roomChat+"/membership", http.StatusNoContent, "")
	if rec := doTeam(h, http.MethodDelete, roomSubPath(roomChat), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("leave %d %s", rec.Code, rec.Body.String())
	}
	if n := len(callsWith(script.snapshot(), http.MethodDelete, "/v1/channels/"+teamServerID+"/"+roomChat+"/membership")); n != 1 {
		t.Fatalf("the seat left the group %d times", n)
	}
	if _, err := os.Stat(copyFile); !os.IsNotExist(err) {
		t.Fatalf("the local copy is still on disk: %v", err)
	}
	subs, err := team.LoadSubs(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range subs {
		if sub.Chat == roomChat {
			t.Fatalf("the room is still in the subscriptions: %+v", sub)
		}
	}
}

func TestLeaveGeneralAndLiveDirectAreRefusedWithoutTouchingFiles(t *testing.T) {
	general := roomChannel(roomGen, "general", "general", "", "", "", 0)
	direct := roomChannel(routeDirect, "", "direct", member(subOwner, "write")+","+member(subOwnerB, "write"), "", "", 0)
	for _, tc := range []struct{ name, chat string }{{"general", roomGen}, {"live direct", routeDirect}} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			script.setChannels(channelsOf(general, direct))
			h, dir, _ := subSurface(t, script)
			holdClock(t, h)
			readSubList(t, h)
			before := subsBytes(t, dir)
			assertAPIError(t, doTeam(h, http.MethodDelete, roomSubPath(tc.chat), ""), http.StatusConflict, "cannot_leave")
			if !bytes.Equal(before, subsBytes(t, dir)) {
				t.Fatal("a refused leave changed the subscriptions file")
			}
			if n := len(callsWith(script.snapshot(), http.MethodDelete, "/v1/channels/"+teamServerID+"/"+tc.chat+"/membership")); n != 0 {
				t.Fatalf("a refused leave reached the server %d times", n)
			}
		})
	}
}

func TestEndedDirectIsRemovedLocallyWithoutNetwork(t *testing.T) {
	script := newRoomScript()
	h, dir, _ := subSurface(t, script)
	seedSub(t, dir, team.Subscription{
		Server: teamServerID, Owner: teamServerID, Chat: routeDirect, Generation: subGen,
		ServerName: "Lab One", OwnerName: "Lab One", Access: "write", State: "ended",
		FirstSeen: "2026-11-12T09:30:00Z",
	})
	if rec := doTeam(h, http.MethodDelete, roomSubPath(routeDirect), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove ended direct %d %s", rec.Code, rec.Body.String())
	}
	if n := len(callsWith(script.snapshot(), http.MethodDelete, "/v1/channels/"+teamServerID+"/"+routeDirect+"/membership")); n != 0 {
		t.Fatalf("an ended direct reached the server %d times", n)
	}
	subs, err := team.LoadSubs(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range subs {
		if sub.Chat == routeDirect {
			t.Fatalf("the ended direct is still stored: %+v", sub)
		}
	}
}

func TestLastLeaverRemovesTheRoomFromTheList(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.setChannels(channelsOf(group))
	h, _, _ := subSurface(t, script)
	holdClock(t, h)
	readSubList(t, h)
	// The server deletes the group with its last member, so it is no longer listed.
	script.answer("DELETE /v1/channels/"+teamServerID+"/"+roomChat+"/membership", http.StatusNoContent, "")
	script.setChannels(channelsOf())
	if rec := doTeam(h, http.MethodDelete, roomSubPath(roomChat), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("last leave %d %s", rec.Code, rec.Body.String())
	}
	list, _ := readSubList(t, h)
	if _, ok := findSub(list, teamServerID, roomChat, subGen); ok {
		t.Fatalf("the deleted room is still listed: %+v", list.Subscriptions)
	}
}

// The maintainer-approved Non-goals sentence (H9) and the storage note for room
// data are part of the documented contract; both are checked against the files.
func TestRoomDocsCarryTheApprovedSentenceAndTheStorageNote(t *testing.T) {
	root := filepath.Join("..", "..")
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	sentence := "Colleagues on a team server can also talk in shared groups and direct chats; no agent takes part in them."
	if !strings.Contains(strings.Join(strings.Fields(string(readme)), " "), sentence) {
		t.Error("README missing the approved rooms sentence")
	}
	storage, err := os.ReadFile(filepath.Join(root, "docs", "invariants", "storage.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(storage), "never written to `team-subs.json`") {
		t.Error("storage invariant does not state that room data is not persisted")
	}
}

// Coverage of the room routes' remaining paths: unknown shapes, unjoined
// servers, a hello that fails, a write that is dropped, and a refresh that
// fails, is refused, or does not list the room (G3 new-code rule).
func TestRoomRoutesRefuseUnknownShapesAndUnjoinedServers(t *testing.T) {
	script := newRoomScript()
	h, _, _ := subSurface(t, script)
	base := "/api/team/servers/" + teamServerID
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, base + "/rooms"},
		{http.MethodPut, base + "/rooms"},
		{http.MethodPost, base + "/rooms/" + roomChat},
		{http.MethodPut, base + "/direct"},
		{http.MethodPut, base + "/rooms/" + roomChat + "/membership/extra"},
	} {
		assertAPIError(t, doTeam(h, tc.method, tc.path, ""), http.StatusNotFound, "not_found")
	}
	unjoined := "/api/team/servers/" + teamOtherID
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, unjoined + "/rooms/" + roomChat, `{"title":"seminar"}`},
		{http.MethodPut, unjoined + "/rooms/" + roomChat + "/membership", ""},
		{http.MethodPut, unjoined + "/direct/" + subOwnerB, ""},
	} {
		assertAPIError(t, doTeam(h, tc.method, tc.path, tc.body), http.StatusNotFound, "not_found")
	}
	if n := len(script.snapshot()); n != 0 {
		t.Fatalf("%d requests for unknown shapes or unjoined servers", n)
	}
}

func TestRoomRenameRefusesAMalformedChat(t *testing.T) {
	script := newRoomScript()
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPut, routeRooms+"/NOTHEX", `{"title":"seminar"}`), http.StatusBadRequest, "bad_request")
	if n := len(script.snapshot()); n != 0 {
		t.Fatalf("%d requests for a malformed chat", n)
	}
}

func TestRoomRoutesAnswerHelloFailures(t *testing.T) {
	for _, tc := range []struct {
		name, word string
		helloCode  int
		drop       string
		status     int
	}{
		{"hello protocol", "bad_server", http.StatusInternalServerError, "", 502},
		{"hello offline", "unreachable", 0, "/v1/hello", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			script.helloStatus = tc.helloCode
			script.dropPath = tc.drop
			h, _, _ := subSurface(t, script)
			assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), tc.status, tc.word)
			for _, c := range script.snapshot() {
				if c.auth != "" {
					t.Fatalf("the token was sent after a failed hello: %s %s", c.method, c.path)
				}
			}
		})
	}
}

func TestRoomWriteDroppedAnswersUnreachable(t *testing.T) {
	script := newRoomScript()
	script.dropPath = "/v1/rooms"
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusBadGateway, "unreachable")
}

func TestRoomWriteWhoseRefreshIsRefusedOrDoesNotListTheRoomAnswersItsWord(t *testing.T) {
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	for _, tc := range []struct {
		name, word string
		channels   string
		status     int
		code       int
	}{
		{"refused refresh", "refused", "", http.StatusUnauthorized, http.StatusBadGateway},
		{"listed without the room", "store_unavailable", channelsOf(), 0, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := newRoomScript()
			script.answer("POST /v1/rooms", http.StatusCreated, group)
			script.channelsStatus = tc.status
			script.setChannels(channelsOf())
			if tc.channels != "" {
				script.setChannels(tc.channels)
			}
			h, _, _ := subSurface(t, script)
			rec := doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`)
			if rec.Code != tc.code {
				t.Fatalf("status %d %s, want %d", rec.Code, rec.Body.String(), tc.code)
			}
			if tc.word != "store_unavailable" {
				assertAPIError(t, rec, tc.code, tc.word)
			}
		})
	}
}

func TestRoomWriteWithDamagedStateAnswersStoreUnavailable(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	script.setChannels(channelsOf(group))
	h, dir, _ := subSurface(t, script)
	if err := os.WriteFile(filepath.Join(dir, team.SubsFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, doTeam(h, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusInternalServerError, "store_unavailable")

	script2 := newRoomScript()
	script2.answer("POST /v1/rooms", http.StatusCreated, group)
	h2, dir2, _ := subSurface(t, script2)
	if err := os.WriteFile(filepath.Join(dir2, identity.InstallationFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, doTeam(h2, http.MethodPost, routeRooms, `{"title":"seminar"}`), http.StatusInternalServerError, "store_unavailable")
}

// The room routes sit behind the same mutation guard as the other team writes:
// a missing CSRF token is refused before any request reaches the server.
func TestRoomRoutesAreBehindTheMutationGuard(t *testing.T) {
	script := newRoomScript()
	group := roomChannel(roomChat, "seminar", "group", member(subOwner, "write"), "", "", 0)
	script.answer("POST /v1/rooms", http.StatusCreated, group)
	script.setChannels(channelsOf(group))
	h, _, _ := subSurface(t, script)
	guarded := guardMutations(h)
	call := func(withToken bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787"+routeRooms, strings.NewReader(`{"title":"seminar"}`))
		req.Header.Set("Content-Type", "application/json")
		if withToken {
			req.Header.Set("X-Scimux-CSRF", csrfToken)
		}
		rec := httptest.NewRecorder()
		guarded.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(false); rec.Code != http.StatusForbidden {
		t.Fatalf("a write without the CSRF token: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(callsWith(script.snapshot(), http.MethodPost, "/v1/rooms")); n != 0 {
		t.Fatalf("a write without the CSRF token reached the server %d times", n)
	}
	if rec := call(true); rec.Code != http.StatusCreated {
		t.Fatalf("a write with the CSRF token: %d %s", rec.Code, rec.Body.String())
	}
}

// Join and direct need the rooms capability just as create does.
func TestJoinAndDirectNeedTheRoomsCapability(t *testing.T) {
	script := newRoomScript()
	script.roomsHeader = false
	h, _, _ := subSurface(t, script)
	assertAPIError(t, doTeam(h, http.MethodPut, routeRooms+"/"+roomChat+"/membership", ""), http.StatusNotFound, "not_found")
	assertAPIError(t, doTeam(h, http.MethodPut, routeRooms[:len(routeRooms)-len("/rooms")]+"/direct/"+subOwnerB, ""), http.StatusNotFound, "not_found")
	for _, c := range script.snapshot() {
		if c.path != "/v1/hello" {
			t.Fatalf("a request reached a server without rooms: %s %s", c.method, c.path)
		}
	}
}
