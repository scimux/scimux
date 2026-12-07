// genie_ask.go — the Genie question route and its turn lock (Genie plan §3;
// DECISIONS GN-5). A question is one user turn sent through the existing send
// path (handleSend), so Claude, ACP and codex keep their own busy and delivery
// rules. The bar is locked while a turn runs: a second question is refused.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// genieAskInput is the question body and optional ephemeral context. Context is
// framed server-side before it enters the existing send and session-log path.
type genieAskInput struct {
	Text    string            `json:"text"`
	Context genieContextInput `json:"context,omitempty"`
}

// handleGenieAsk sends one question to the Genie's warm session.
func (a *app) handleGenieAsk(w http.ResponseWriter, r *http.Request) {
	g, ok := a.genieNamed(r.PathValue("name"))
	if !ok {
		http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
		return
	}
	var in genieAskInput
	if err := decodeJSON(w, r, &in); err != nil {
		http.Error(w, "genie question must be a JSON object", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		http.Error(w, "question must not be empty", http.StatusBadRequest)
		return
	}
	if !a.genieBeginTurn(g.ID) {
		http.Error(w, "genie is still answering the last question", http.StatusConflict)
		return
	}
	// An edit may have completed after the first lookup but before the turn
	// lock was acquired. Refresh while this turn owns the lock so it can only
	// dispatch against the latest saved configuration.
	a.genieAskFreshConfiguration(w, g, func(latest genie) {
		a.sendGenieAsk(w, r, in, latest)
	})
}

func (a *app) sendGenieAsk(w http.ResponseWriter, r *http.Request, in genieAskInput, g genie) {
	n, err := a.genieWarmStartForTurn(g, true)
	if err != nil {
		a.genieEndTurn(g.ID)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if a.genieTrustNeeded(n) {
		a.genieEndTurn(g.ID)
		writeJSONStatus(w, http.StatusConflict, map[string]string{"reason": "trust_needed"})
		return
	}
	if !a.genieAwaitReady(n) {
		a.genieEndTurn(g.ID)
		writeJSONStatus(w, http.StatusConflict, map[string]string{"reason": "not_ready"})
		return
	}
	// The log can still end in the previous answer until this dispatch writes
	// its own events. Do not let that old answer release the new turn lock.
	events, err := a.genieSessionEvents(g, n.ID)
	if err != nil {
		a.genieEndTurn(g.ID)
		http.Error(w, "private history owner is unavailable; refusing disk logging", http.StatusServiceUnavailable)
		return
	}
	a.genieSetTurnStart(g.ID, n.ID, len(events))
	// One primed lease per question (GN-6): read-only unless Auto-approve is on.
	// The send arms it; a refused send leaves nothing primed behind.
	a.enableAutoApproveLease(n.ID, a.proc(n), !g.AutoApprove)
	status, body := a.genieSend(r.Context(), n, frameGenieContext(in.Text, in.Context))
	if status < 200 || status > 299 {
		a.disableAutoApprove(n.ID)
		a.genieEndTurn(g.ID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// genieAskFreshConfiguration closes the lookup-to-turn-lock race: a question
// must use the latest saved settings, and a deleted Genie cannot continue.
func (a *app) genieAskFreshConfiguration(w http.ResponseWriter, g genie, proceed func(genie)) {
	latest, err := a.listGenies()
	if err != nil {
		a.genieEndTurn(g.ID)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if at := indexGenie(latest, g.ID); at >= 0 {
		proceed(latest[at])
		return
	}
	a.genieEndTurn(g.ID)
	http.Error(w, errGenieNotFound.Error(), http.StatusNotFound)
}

// genieReadyPoll is how often a waiting question re-reads the session's start.
const genieReadyPoll = 25 * time.Millisecond

// genieAwaitReady waits until a Genie's Claude session has acknowledged its
// start, the moment the chat's send gate opens for a prompt. It gives up at
// genieReadyWait, or at once when the launch failed. Other harnesses are ready
// at once.
func (a *app) genieAwaitReady(n *Node) bool {
	if n.Agent != "claude" {
		return true
	}
	deadline := time.Now().Add(a.genieReadyWait)
	for {
		switch a.genieClaudeView(n).Sup {
		case claudeSupStrict:
			return true
		case claudeSupFailed:
			return false
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(genieReadyPoll)
	}
}

// genieReadyWaitDefault is how long a question waits for its warm Claude session
// to start; the poller acknowledges SessionStart well inside it.
const genieReadyWaitDefault = 60 * time.Second

// genieNamed finds a Genie by its name, case-insensitively, as the bar types it.
func (a *app) genieNamed(name string) (genie, bool) {
	list, err := a.listGenies()
	if err != nil {
		return genie{}, false
	}
	for _, g := range list {
		if strings.EqualFold(g.Name, name) {
			return g, true
		}
	}
	return genie{}, false
}

// genieBeginTurn locks the Genie for one question; false while one is running.
func (a *app) genieBeginTurn(id string) bool {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	if a.genieBusy == nil {
		a.genieBusy = map[string]bool{}
	}
	if a.genieBusyAfter == nil {
		a.genieBusyAfter = map[string]int{}
	}
	if a.genieBusyNode == nil {
		a.genieBusyNode = map[string]string{}
	}
	if a.genieBusy[id] {
		return false
	}
	a.genieBusy[id] = true
	a.genieBusyAfter[id] = -1
	a.genieBusyNode[id] = ""
	return true
}

// genieSetTurnStart binds this turn's existing log cursor to its session
// owner. The pair is the lease an answer projection must still own to release.
func (a *app) genieSetTurnStart(id, nodeID string, after int) {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	if a.genieBusy[id] {
		a.genieBusyAfter[id] = after
		a.genieBusyNode[id] = nodeID
	}
}

// genieTurnStartCursor returns -1 until this busy turn has been dispatched.
func (a *app) genieTurnStartCursor(id string) int {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	if !a.genieBusy[id] {
		return -1
	}
	// genieBeginTurn initializes this cursor under the same mutex as the busy
	// latch, so a busy turn always has an entry (initially -1).
	return a.genieBusyAfter[id]
}

// genieEndTurn unlocks the Genie when its turn ends or never starts.
func (a *app) genieEndTurn(id string) {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	delete(a.genieBusy, id)
	delete(a.genieBusyAfter, id)
	delete(a.genieBusyNode, id)
}

// genieEndTurnIfCurrent releases only the accepted question whose owner and
// cursor the completing answer read observed. A delayed read cannot unlock a
// later question, even when an owner rebind reused the same numeric cursor.
func (a *app) genieEndTurnIfCurrent(id, nodeID string, after int) bool {
	a.genieWarmMu.Lock()
	defer a.genieWarmMu.Unlock()
	if !a.genieBusy[id] || a.genieBusyNode[id] != nodeID || a.genieBusyAfter[id] != after {
		return false
	}
	delete(a.genieBusy, id)
	// Retain the completed current lease until another BeginTurn or an
	// explicit reset. Concurrent readers can still identify the same failure,
	// and an older projection can detect that a later turn superseded it.
	return true
}

// genieSend runs the existing send path for one Genie turn and returns its
// status and body. It is the chat send itself, not a second send path.
func (a *app) genieSend(ctx context.Context, n *Node, text string) (int, []byte) {
	payload, _ := json.Marshal(map[string]string{"text": text})
	req := genieRequest(ctx, http.MethodPost, "/api/nodes/"+n.ID+"/send", payload, n.ID)
	out := newGenieCapture()
	a.handleSend(out, req)
	return out.status(), out.body.Bytes()
}

// genieRequest is an in-process request for an existing handler. Its path is
// built from ids the server minted, so it is never parsed from user input and
// building it cannot fail.
func genieRequest(ctx context.Context, method, path string, body []byte, nodeID string) *http.Request {
	req := &http.Request{
		Method: method, URL: &url.URL{Path: path}, Header: http.Header{},
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)),
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.SetPathValue("id", nodeID)
	return req.WithContext(ctx)
}

// genieCapture records a handler's response without a network connection.
type genieCapture struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newGenieCapture() *genieCapture { return &genieCapture{header: http.Header{}} }

func (c *genieCapture) Header() http.Header { return c.header }

func (c *genieCapture) WriteHeader(code int) {
	if c.code == 0 {
		c.code = code
	}
}

func (c *genieCapture) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = http.StatusOK
	}
	return c.body.Write(b)
}

func (c *genieCapture) status() int {
	if c.code == 0 {
		return http.StatusOK
	}
	return c.code
}
