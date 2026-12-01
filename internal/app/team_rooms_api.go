package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/scimux/scimux/internal/identity"
	"github.com/scimux/scimux/internal/team"
)

// Room routes of the seat (plan §2.3, brief G3 R-a and R-b). Each write is
// checked locally first, sends the token only after hello names the stored
// server and advertises rooms, and then answers the room's view after an
// immediate refresh of that one server.

// roomsRoute reports whether a team path is one of the room routes:
// /api/team/servers/{id}/rooms, .../rooms/{chat}[/membership] or .../direct/{seat}.
func roomsRoute(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/team/servers/")
	if !ok {
		return false
	}
	_, tail, found := strings.Cut(rest, "/")
	return found && (tail == "rooms" || strings.HasPrefix(tail, "rooms/") || strings.HasPrefix(tail, "direct/"))
}

// serveRooms dispatches the room routes; anything else under them is 404.
func (h *teamHandler) serveRooms(w http.ResponseWriter, r *http.Request) {
	rest, _ := strings.CutPrefix(r.URL.Path, "/api/team/servers/")
	id, tail, _ := strings.Cut(rest, "/")
	parts := strings.Split(tail, "/")
	switch {
	case len(parts) == 1 && parts[0] == "rooms" && r.Method == http.MethodPost:
		h.createRoom(w, r, id)
	case len(parts) == 2 && parts[0] == "rooms" && r.Method == http.MethodPut:
		h.renameRoom(w, r, id, parts[1])
	case len(parts) == 3 && parts[0] == "rooms" && parts[2] == "membership" && r.Method == http.MethodPut:
		h.joinRoom(w, r, id, parts[1])
	case len(parts) == 2 && parts[0] == "direct" && r.Method == http.MethodPut:
		h.openDirect(w, r, id, parts[1])
	default:
		writeTeamError(w, http.StatusNotFound, "not_found")
	}
}

type roomTitleBody struct {
	Title string `json:"title"`
}

// roomTitleRequest reads {"title"} and checks the title locally. It answers
// the error itself and reports false when the request must stop.
func roomTitleRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req roomTitleBody
	if decodeTeamJoin(w, r, &req) != nil || !team.ValidRoomTitle(req.Title) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return "", false
	}
	return req.Title, true
}

func (h *teamHandler) createRoom(w http.ResponseWriter, r *http.Request, id string) {
	entry, ok := h.beginServer(w, id)
	if !ok {
		return
	}
	title, ok := roomTitleRequest(w, r)
	if !ok || !h.roomsServer(w, r, entry) {
		return
	}
	ch, err := h.client.CreateRoom(r.Context(), entry.URL, entry.Token, title)
	h.answerRoomWrite(w, r, entry, ch, http.StatusCreated, err)
}

func (h *teamHandler) renameRoom(w http.ResponseWriter, r *http.Request, id, chat string) {
	entry, ok := h.beginServer(w, id)
	if !ok {
		return
	}
	if !team.ValidRoomChat(chat) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	title, ok := roomTitleRequest(w, r)
	if !ok || !h.roomsServer(w, r, entry) {
		return
	}
	ch, err := h.client.RenameRoom(r.Context(), entry.URL, entry.Token, chat, title)
	h.answerRoomWrite(w, r, entry, ch, http.StatusOK, err)
}

func (h *teamHandler) joinRoom(w http.ResponseWriter, r *http.Request, id, chat string) {
	entry, ok := h.beginServer(w, id)
	if !ok {
		return
	}
	if !team.ValidRoomChat(chat) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	// Joining has no body: an empty body is the only accepted one.
	if err := decodeTeamJoin(w, r, &struct{}{}); err != nil && !errors.Is(err, io.EOF) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !h.roomsServer(w, r, entry) {
		return
	}
	ch, err := h.client.JoinRoom(r.Context(), entry.URL, entry.Token, chat)
	h.answerRoomWrite(w, r, entry, ch, http.StatusOK, err)
}

func (h *teamHandler) openDirect(w http.ResponseWriter, r *http.Request, id, seat string) {
	entry, ok := h.beginServer(w, id)
	if !ok {
		return
	}
	if !team.ValidSeatID(seat) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !h.roomsServer(w, r, entry) {
		return
	}
	ch, created, err := h.client.OpenDirect(r.Context(), entry.URL, entry.Token, seat)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	h.answerRoomWrite(w, r, entry, ch, status, err)
}

// roomsServer runs hello before any token is sent. The stored URL must still
// name the stored server, and the server must advertise rooms. It answers the
// error itself and reports false when the request must stop.
func (h *teamHandler) roomsServer(w http.ResponseWriter, r *http.Request, entry team.Entry) bool {
	hello, err := h.client.Hello(r.Context(), entry.URL)
	if err != nil {
		if errors.Is(err, team.ErrUnreachable) {
			writeTeamError(w, http.StatusBadGateway, "unreachable")
		} else {
			writeTeamError(w, http.StatusBadGateway, "bad_server")
		}
		return false
	}
	if hello.ID != entry.ID {
		writeTeamError(w, http.StatusBadGateway, "bad_server")
		return false
	}
	if !hello.Rooms {
		writeTeamError(w, http.StatusNotFound, "not_found")
		return false
	}
	return true
}

// answerRoomWrite answers a room write with the room's view. A failed write
// answers its error word. A write that succeeded is listed by an immediate
// refresh of its own server; if that listing lacks the room, the answer is the
// delivery word of that refresh, and the room appears in the next list. The refresh's delivery word maps to a documented word.
func (h *teamHandler) answerRoomWrite(w http.ResponseWriter, r *http.Request, entry team.Entry, ch team.Channel, status int, err error) {
	if err != nil {
		writeRoomWriteError(w, err)
		return
	}
	view, found, word, err := h.refreshRoom(r.Context(), entry, ch)
	if err != nil {
		writeTeamError(w, http.StatusInternalServerError, "store_unavailable")
		return
	}
	if !found {
		status, code := deliveryError(word)
		writeTeamError(w, status, code)
		return
	}
	writeJSONStatus(w, status, view)
}

// writeRoomWriteError maps a room write's error to its status and word (brief R-b).
func writeRoomWriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, team.ErrBadRequest):
		writeTeamError(w, http.StatusBadRequest, "bad_request")
	case errors.Is(err, team.ErrUnreachable):
		writeTeamError(w, http.StatusBadGateway, "unreachable")
	case errors.Is(err, team.ErrUnauthorized):
		writeTeamError(w, http.StatusBadGateway, "refused")
	case errors.Is(err, team.ErrForbidden):
		writeTeamError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, team.ErrNoChannel):
		writeTeamError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, team.ErrTitleTaken):
		writeTeamError(w, http.StatusConflict, "title_taken")
	case errors.Is(err, team.ErrUnknownMember):
		writeTeamError(w, http.StatusUnprocessableEntity, "unknown_member")
	case errors.Is(err, team.ErrQuota):
		writeTeamError(w, http.StatusInsufficientStorage, "room_full")
	default:
		writeTeamError(w, http.StatusBadGateway, "bad_server")
	}
}

// deliveryError is the error of a refresh that did not list the room, from the
// delivery word of that refresh (brief R-b words).
func deliveryError(word string) (int, string) {
	switch word {
	case "offline":
		return http.StatusBadGateway, "unreachable"
	case "refused":
		return http.StatusBadGateway, "refused"
	case "changed":
		return http.StatusBadGateway, "bad_server"
	default:
		return http.StatusInternalServerError, "store_unavailable"
	}
}

// refreshRoom lists the one server at once. The ten-second gate applies to the
// other servers only. It returns the room's view when that listing carries the
// room; otherwise the delivery word of the refresh, mapped by deliveryError.
func (h *teamHandler) refreshRoom(ctx context.Context, entry team.Entry, ch team.Channel) (subscriptionView, bool, string, error) {
	inst, err := identity.LoadInstallation(h.dataDir)
	if err != nil {
		return subscriptionView{}, false, "", err
	}
	now := h.now().UTC()
	h.mu.Lock()
	if h.subAsks == nil {
		h.subAsks = map[string]subAsk{}
	}
	ask := h.subAsks[entry.ID]
	ask.channels = now
	h.subAsks[entry.ID] = ask
	h.mu.Unlock()
	outcomes := []subOutcome{h.askChannels(ctx, entry)}
	seatDue := h.planSeats(string(inst), outcomes, now)
	seats := make([]seatOutcome, 0, len(seatDue))
	for _, due := range seatDue {
		seats = append(seats, h.askSeats(ctx, due))
	}
	view, err := h.commitSubs(string(inst), outcomes, seats, now)
	if err != nil {
		return subscriptionView{}, false, "", err
	}
	h.mu.Lock()
	word := h.deliveryWord(entry.ID)
	h.mu.Unlock()
	for _, sub := range view.Subscriptions {
		if sub.Server == entry.ID && sub.Owner == entry.ID && sub.Chat == ch.Chat && sub.Generation == ch.Generation {
			return sub, true, word, nil
		}
	}
	return subscriptionView{}, false, word, nil
}

// roomSubscriptionCannotLeave reports whether a subscription is a room that
// the seat cannot leave: general and direct chats stay (protocol §10).
func roomSubscriptionCannotLeave(id team.CopyID) bool {
	kind := team.KindOf(id.Server, id.Owner, id.Chat)
	return kind == "general" || kind == "direct"
}
