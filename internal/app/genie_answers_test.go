package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
	"github.com/scimux/scimux/internal/transcript"
)

func TestGenieAnswerRowsKeepTheFinalAnswersAfterTheLastQuestion(t *testing.T) {
	events := []sessionlog.Event{
		{T: "assistant", Text: "an earlier answer"},
		{T: "user", Text: "how many docs?"},
		{T: "tool", Tool: &sessionlog.ToolEvent{ID: "t1", Title: "Glob docs", Kind: "search"}},
		{T: "assistant", Text: "Twelve docs."},
		{T: "assistant", Text: "Twelve, in docs/."},
	}
	rows, steps, next := genieAnswerRows(events, 0)
	want := []genieAnswer{{Seq: 3, Text: "Twelve docs."}, {Seq: 4, Text: "Twelve, in docs/."}}
	if !reflect.DeepEqual(rows, want) || steps != 1 || next != 5 {
		t.Fatalf("rows=%v steps=%d next=%d; want %v, 1 step, next 5", rows, steps, next, want)
	}
	rows, _, _ = genieAnswerRows(events, 4)
	if !reflect.DeepEqual(rows, []genieAnswer{{Seq: 4, Text: "Twelve, in docs/."}}) {
		t.Fatalf("rows after cursor 4 = %v, want only the last row", rows)
	}
}

func TestGenieTurnStartRespectsOnlyTheClearSourceSeam(t *testing.T) {
	cases := []struct {
		name   string
		events []sessionlog.Event
		want   int
	}{
		{name: "ordinary current question", events: []sessionlog.Event{{T: "user"}, {T: "assistant"}}, want: 0},
		{name: "source without metadata is not a clear seam", events: []sessionlog.Event{{T: "user"}, {T: "source"}}, want: 0},
		{name: "mechanical source is not a clear seam", events: []sessionlog.Event{{T: "user"}, {T: "source", Source: &sessionlog.SourceEvent{Reason: "rebind"}}}, want: 0},
		{name: "clear seam starts an empty page", events: []sessionlog.Event{{T: "user"}, {T: "assistant"}, {T: "source", Source: &sessionlog.SourceEvent{Reason: "clear"}}}, want: 2},
		{name: "question after clear owns the page", events: []sessionlog.Event{{T: "user"}, {T: "source", Source: &sessionlog.SourceEvent{Reason: "clear"}}, {T: "user"}}, want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := genieTurnStart(tc.events); got != tc.want {
				t.Fatalf("genieTurnStart = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestGenieAnswersOldProjectionCannotReleaseReboundTurn(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	const id = "genie-lease"
	if !a.genieBeginTurn(id) {
		t.Fatal("begin old turn")
	}
	a.genieSetTurnStart(id, "old-node", 5)
	_, oldNodeID, oldAfter := a.genieTurnState(id)
	if oldNodeID != "old-node" || oldAfter != 5 {
		t.Fatalf("old projection lease = %q/%d, want old-node/5", oldNodeID, oldAfter)
	}
	if !a.genieEndTurnIfCurrent(id, oldNodeID, oldAfter) { // another reader completed the old turn
		t.Fatal("current projection did not release its own lease")
	}
	if busy, nodeID, after := a.genieTurnState(id); busy || nodeID != oldNodeID || after != oldAfter {
		t.Fatalf("completed current lease = %v/%q/%d, want retained idle old-node/5", busy, nodeID, after)
	}
	if a.genieEndTurnIfCurrent(id, oldNodeID, oldAfter) {
		t.Fatal("an already released lease was reported current")
	}
	if !a.genieBeginTurn(id) {
		t.Fatal("begin new turn after old completion")
	}
	a.genieSetTurnStart(id, "rebound-node", 5)            // an owner rebind can reuse a numeric log cursor
	if a.genieEndTurnIfCurrent(id, oldNodeID, oldAfter) { // stale completion from the old projection
		t.Fatal("stale completion matched the rebound owner's turn lease")
	}
	if !a.genieIsBusy(id) {
		t.Fatal("stale completion released the newly accepted owner turn")
	}
	if !a.genieEndTurnIfCurrent(id, "rebound-node", 5) {
		t.Fatal("rebound owner did not release its own lease")
	}
	if !a.genieBeginTurn(id) {
		t.Fatal("begin next turn on the rebound owner")
	}
	a.genieSetTurnStart(id, "old-node", 6)
	if a.genieEndTurnIfCurrent(id, oldNodeID, oldAfter) {
		t.Fatal("stale cursor released the next question on the same owner")
	}
	if !a.genieIsBusy(id) {
		t.Fatal("stale cursor cleared the current turn lock")
	}
	if !a.genieEndTurnIfCurrent(id, "old-node", 6) || a.genieIsBusy(id) {
		t.Fatal("matching owner/cursor lease did not release its own turn")
	}
}

type blockingGenieAnswersProc struct {
	*genieCountingProc
	entered chan struct{}
	release chan struct{}
}

func (p *blockingGenieAnswersProc) Live(string) string {
	p.entered <- struct{}{}
	<-p.release
	return "quiet"
}

func TestGenieAnswersDoesNotPairOldOwnerProjectionWithNewTurnLease(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = base
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	oldNode, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	appendTestLog(t, a.sessionLogPath(oldNode.ID),
		sessionlog.Event{T: "user", Text: "old question"},
		sessionlog.Event{T: "assistant", Text: "old answer"},
	)
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin old turn")
	}
	a.genieSetTurnStart(g.ID, oldNode.ID, 0)
	proc := &blockingGenieAnswersProc{
		genieCountingProc: base,
		entered:           make(chan struct{}),
		release:           make(chan struct{}),
	}
	a.testProc = proc
	h := newTestHandler(t, a)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	}()
	select {
	case <-proc.entered:
	case <-time.After(testEnterWait):
		t.Fatal("answer projection did not reach the blocking live-state read")
	}
	if !a.genieEndTurnIfCurrent(g.ID, oldNode.ID, 0) {
		t.Fatal("complete old turn")
	}
	newNode := &Node{ID: "genie-rebound-owner", Agent: "codex", Transport: "codex"}
	a.mu.Lock()
	a.byID[newNode.ID] = newNode
	a.mu.Unlock()
	if err := a.setGenieNodeID(g.ID, newNode.ID); err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin rebound turn")
	}
	a.genieSetTurnStart(g.ID, newNode.ID, 0) // cursor zero is reused by this owner
	close(proc.release)
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-result:
	case <-time.After(testEnterWait):
		t.Fatal("answer route did not finish")
	}
	var body struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	if !body.Busy || len(body.Answers) != 0 || !a.genieIsBusy(g.ID) {
		t.Fatalf("stale owner projection released or leaked into rebound turn: body=%s lock=%v", rec.Body, a.genieIsBusy(g.ID))
	}
}

func TestGenieAnswersRefusesPrivateHistoryWithoutWorker(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{live: "quiet", hasSession: true}}
	private := false
	g, err := a.createGenie(genieInput{Name: "Private", Harness: "codex", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "private-answer-owner", Title: g.Name, Agent: g.Harness, Model: g.Model, Effort: g.Effort, Dir: g.ScratchDir}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.byID[n.ID] = n
	a.nodes = append(a.nodes, n)
	a.mu.Unlock()
	rec := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/private/answers?after=0", "", false)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("answers without private owner = %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("private answers Cache-Control = %q; want no-store", got)
	}
}

func TestGenieAnswersStaleSameOwnerCursorCannotReleaseLaterQuestion(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = base
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "first question"}, sessionlog.Event{T: "assistant", Text: "first answer"})
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin first question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	proc := &blockingGenieAnswersProc{genieCountingProc: base, entered: make(chan struct{}), release: make(chan struct{})}
	a.testProc = proc
	h := newTestHandler(t, a)
	staleResult := make(chan *httptest.ResponseRecorder, 1)
	go func() { staleResult <- routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false) }()
	select {
	case <-proc.entered:
	case <-time.After(testEnterWait):
		t.Fatal("stale answer read did not block at the live-state seam")
	}

	// A second real answers route completes question one while the first read
	// is held. Then a new question on the same node receives a later cursor.
	a.testProc = base
	completed := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var completedBody struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if completed.Code != http.StatusOK || json.Unmarshal(completed.Body.Bytes(), &completedBody) != nil || completedBody.Busy || len(completedBody.Answers) != 1 || completedBody.Answers[0].Text != "first answer" {
		t.Fatalf("second reader did not complete the first question: %d %s", completed.Code, completed.Body)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin later question on the same owner")
	}
	a.genieSetTurnStart(g.ID, n.ID, 2)
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "second question"})
	close(proc.release)
	var stale *httptest.ResponseRecorder
	select {
	case stale = <-staleResult:
	case <-time.After(testEnterWait):
		t.Fatal("stale answer read did not finish")
	}
	var staleBody struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if stale.Code != http.StatusOK || json.Unmarshal(stale.Body.Bytes(), &staleBody) != nil {
		t.Fatalf("stale answers = %d %s", stale.Code, stale.Body)
	}
	if !staleBody.Busy || len(staleBody.Answers) != 0 || !a.genieIsBusy(g.ID) {
		t.Fatalf("old same-owner cursor released or populated the later question: body=%s lock=%v", stale.Body, a.genieIsBusy(g.ID))
	}
}

func TestGenieAnswersConcurrentReadersKeepTheCompletedLeaseCurrent(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = base
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "same question"}, sessionlog.Event{T: "assistant", Text: "same answer"})
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	proc := &blockingGenieAnswersProc{genieCountingProc: base, entered: make(chan struct{}, 2), release: make(chan struct{})}
	a.testProc = proc
	h := newTestHandler(t, a)
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false) }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-proc.entered:
		case <-time.After(testEnterWait):
			t.Fatal("both concurrent readers did not reach the shared projection")
		}
	}
	close(proc.release)
	for i := 0; i < 2; i++ {
		rec := <-results
		var body struct {
			Answers []genieAnswer `json:"answers"`
			Busy    bool          `json:"busy"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Busy || len(body.Answers) != 1 || body.Answers[0].Text != "same answer" {
			t.Fatalf("concurrent answer projection = %d %s", rec.Code, rec.Body)
		}
	}
}

func TestGenieAnswersSuppressesProjectionWhenBoundOwnerDiffersFromTurnOwner(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	oldNode, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	newNode := &Node{ID: "genie-rebound-projection", Agent: "codex", Transport: "codex"}
	a.mu.Lock()
	a.byID[newNode.ID] = newNode
	a.mu.Unlock()
	appendTestLog(t, a.sessionLogPath(newNode.ID),
		sessionlog.Event{T: "user", Text: "stale projected question"},
		sessionlog.Event{T: "assistant", Text: "stale projected answer"},
	)
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin old-owner turn")
	}
	a.genieSetTurnStart(g.ID, oldNode.ID, 0)
	if err := a.setGenieNodeID(g.ID, newNode.ID); err != nil {
		t.Fatal(err)
	}
	rec := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var body struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	if !body.Busy || len(body.Answers) != 0 || !a.genieIsBusy(g.ID) {
		t.Fatalf("a new owner's completed page escaped its old-owner lease: body=%s lock=%v", rec.Body, a.genieIsBusy(g.ID))
	}
}

func TestGenieAnswersSuppressesLeaseForOwnerRemovedByNodeLifecycle(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "question"}, sessionlog.Event{T: "assistant", Text: "must not escape"})
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	del := routeRequest(newTestHandler(t, a), http.MethodDelete, "/api/nodes/"+n.ID, "", true)
	if del.Code != http.StatusOK {
		t.Fatalf("delete bound owner = %d %s", del.Code, del.Body)
	}
	answers := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var body struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if answers.Code != http.StatusOK || json.Unmarshal(answers.Body.Bytes(), &body) != nil {
		t.Fatalf("answers after owner deletion = %d %s", answers.Code, answers.Body)
	}
	if !body.Busy || len(body.Answers) != 0 || !a.genieIsBusy(g.ID) {
		t.Fatalf("deleted owner's projection escaped or released its lease: body=%s lock=%v", answers.Body, a.genieIsBusy(g.ID))
	}
}

func TestGenieAnswersDiscardsIdleProjectionAfterCompletedTurnChangesLease(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = base
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	proc := &blockingGenieAnswersProc{genieCountingProc: base, entered: make(chan struct{}), release: make(chan struct{})}
	a.testProc = proc
	h := newTestHandler(t, a)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false) }()
	select {
	case <-proc.entered:
	case <-time.After(testEnterWait):
		t.Fatal("idle answer projection did not reach the live-state seam")
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin question while idle projection is in flight")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "new question"}, sessionlog.Event{T: "assistant", Text: "new answer"})
	if !a.genieEndTurnIfCurrent(g.ID, n.ID, 0) {
		t.Fatal("complete current question through its owner/cursor lease")
	}
	close(proc.release)
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-result:
	case <-time.After(testEnterWait):
		t.Fatal("idle answer projection did not finish")
	}
	var body struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("answers after lease change = %d %s", rec.Code, rec.Body)
	}
	if body.Busy || len(body.Answers) != 0 {
		t.Fatalf("idle projection published a page read before the accepted turn: %s", rec.Body)
	}
}

func TestGenieAnswersKeepsNoRowsWhenFullResetChangesLeaseInFlight(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	base := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = base
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "question without an answer yet"})
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	proc := &blockingGenieAnswersProc{genieCountingProc: base, entered: make(chan struct{}), release: make(chan struct{})}
	a.testProc = proc
	h := newTestHandler(t, a)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false) }()
	select {
	case <-proc.entered:
	case <-time.After(testEnterWait):
		t.Fatal("answer projection did not reach the live-state seam")
	}
	a.genieEndTurn(g.ID)
	close(proc.release)
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-result:
	case <-time.After(testEnterWait):
		t.Fatal("reset-stale answer projection did not finish")
	}
	var body struct {
		Answers []genieAnswer `json:"answers"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Answers) != 0 {
		t.Fatalf("full reset during projection leaked rows: %d %s", rec.Code, rec.Body)
	}
}

func TestGenieAnswersReleaseOnlyCanonicalTerminalRateLimitError(t *testing.T) {
	f := &fakeTmux{list: []string{"cl1"}, alive: map[string]bool{"cl1": true}}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "cl1", hookSIDOwn)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(bundle, "synthetic-terminal-error.jsonl")
	transcriptText := "{\"type\":\"user\",\"timestamp\":\"2026-12-04T20:00:00Z\",\"message\":{\"role\":\"user\",\"content\":\"Synthetic marked question\"}}\n" +
		"{\"type\":\"assistant\",\"timestamp\":\"2026-12-04T20:00:01Z\",\"isApiErrorMessage\":true,\"error\":\"rate_limit\",\"message\":{\"role\":\"assistant\",\"stop_reason\":\"stop_sequence\",\"content\":\"Synthetic provider limit\"}}\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptText), 0o600); err != nil {
		t.Fatal(err)
	}
	n.Transcript = transcriptPath
	a.mu.Lock()
	a.tailers[n.ID] = &transcript.Tailer{Path: transcriptPath}
	a.mu.Unlock()
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Time: "2026-12-04T20:00:00Z", Text: "Synthetic marked question"},
		sessionlog.Event{T: "assistant", Time: "2026-12-04T20:00:01Z", Text: "Synthetic provider limit"},
	)
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin terminal-error turn")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	rec := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Busy          bool          `json:"busy"`
		Answers       []genieAnswer `json:"answers"`
		TerminalError string        `json:"terminal_error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Busy || got.TerminalError != "rate_limit" || len(got.Answers) != 0 {
		t.Fatalf("terminal result = %+v, want released lock, explicit rate_limit, and no fabricated answer", got)
	}
	repeated := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	if repeated.Code != http.StatusOK || !strings.Contains(repeated.Body.String(), `"terminal_error":"rate_limit"`) || strings.Contains(repeated.Body.String(), `"answers":[{"seq"`) {
		t.Fatalf("repeated poll lost the retained owner/cursor lease or exposed its error row: %d %s", repeated.Code, repeated.Body)
	}
}

func TestGenieAnswersFailsClosedIfPrivateTerminalRecheckLosesOwner(t *testing.T) {
	f := &fakeTmux{list: []string{"private-terminal"}, alive: map[string]bool{"private-terminal": true}}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "private-terminal", hookSIDOwn)
	n.Adopted = true // keep terminal transcript in the existing node while events stay worker-owned
	transcriptPath := filepath.Join(bundle, "synthetic-private-terminal.jsonl")
	transcriptText := "{\"type\":\"user\",\"timestamp\":\"2026-12-04T20:00:00Z\",\"message\":{\"role\":\"user\",\"content\":\"Synthetic marked question\"}}\n" +
		"{\"type\":\"assistant\",\"timestamp\":\"2026-12-04T20:00:01Z\",\"isApiErrorMessage\":true,\"error\":\"rate_limit\",\"message\":{\"role\":\"assistant\",\"stop_reason\":\"stop_sequence\",\"content\":\"Synthetic provider limit\"}}\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptText), 0o600); err != nil {
		t.Fatal(err)
	}
	n.Transcript = transcriptPath
	a.mu.Lock()
	a.tailers[n.ID] = &transcript.Tailer{Path: transcriptPath}
	a.mu.Unlock()
	private := false
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude", SaveHistory: &private})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	h := &privateHistoryHarness{mode: "error-second", events: []sessionlog.Event{
		{T: "user", Time: "2026-12-04T20:00:00Z", Text: "Synthetic marked question"},
		{T: "assistant", Time: "2026-12-04T20:00:01Z", Text: "Synthetic provider limit"},
	}}
	m, cleanup := privateHistoryWorker(t, h, true)
	defer cleanup()
	a.workers = m
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin terminal-error turn")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	rec := routeRequest(newTestHandler(t, a), http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "private history owner is unavailable") {
		t.Fatalf("answers after owner loss = %d %s; want fail-closed 503", rec.Code, rec.Body)
	}
}

func TestGenieAnswersTerminalFailureBelongsOnlyToItsAcceptedQuestion(t *testing.T) {
	f := &fakeTmux{list: []string{"cl1"}, alive: map[string]bool{"cl1": true}}
	a := newTestApp(t, f)
	n, bundle := seedPermClaude(t, a, "cl1", hookSIDOwn)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setGenieNodeID(g.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(bundle, "synthetic-terminal-error-retry.jsonl")
	const stamp = "2026-12-05T00:40:00Z"
	transcriptText := "{\"type\":\"user\",\"timestamp\":\"2026-12-05T00:39:59Z\",\"message\":{\"role\":\"user\",\"content\":\"first question\"}}\n" +
		"{\"type\":\"assistant\",\"timestamp\":\"" + stamp + "\",\"isApiErrorMessage\":true,\"error\":\"rate_limit\",\"message\":{\"role\":\"assistant\",\"stop_reason\":\"stop_sequence\",\"content\":\"Synthetic provider limit\"}}\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptText), 0o600); err != nil {
		t.Fatal(err)
	}
	n.Transcript = transcriptPath
	a.mu.Lock()
	a.tailers[n.ID] = &transcript.Tailer{Path: transcriptPath}
	a.mu.Unlock()
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Time: "2026-12-05T00:39:59Z", Text: "first question"},
		sessionlog.Event{T: "assistant", Time: stamp, Text: "Synthetic provider limit"},
	)
	h := newTestHandler(t, a)
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin first question")
	}
	a.genieSetTurnStart(g.ID, n.ID, 0)
	first := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var firstBody struct {
		Busy          bool          `json:"busy"`
		Answers       []genieAnswer `json:"answers"`
		TerminalError string        `json:"terminal_error"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatal(err)
	}
	if firstBody.Busy || firstBody.TerminalError != "rate_limit" || len(firstBody.Answers) != 0 {
		t.Errorf("first failed question = %+v, want explicit failure, released lock, and no answer row", firstBody)
	}
	// Clearing only volatile turn state models a process restart: the current
	// failure remains recoverable from the ordinary log and bounded transcript.
	a.genieEndTurn(g.ID)
	repeated := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var repeatedBody struct {
		Busy          bool          `json:"busy"`
		Answers       []genieAnswer `json:"answers"`
		TerminalError string        `json:"terminal_error"`
	}
	if err := json.Unmarshal(repeated.Body.Bytes(), &repeatedBody); err != nil {
		t.Fatal(err)
	}
	if repeatedBody.Busy || repeatedBody.TerminalError != "rate_limit" || len(repeatedBody.Answers) != 0 {
		t.Errorf("repeated poll = %+v, want persistent failure status and no successful answer", repeatedBody)
	}
	var readers sync.WaitGroup
	concurrent := make([]string, 2)
	for i := range concurrent {
		readers.Add(1)
		go func(i int) {
			defer readers.Done()
			rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
			var body struct {
				Busy          bool          `json:"busy"`
				Answers       []genieAnswer `json:"answers"`
				TerminalError string        `json:"terminal_error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				concurrent[i] = "invalid response: " + err.Error()
				return
			}
			if body.Busy || body.TerminalError != "rate_limit" || len(body.Answers) != 0 {
				concurrent[i] = "nonpersistent status"
			}
		}(i)
	}
	readers.Wait()
	for i, got := range concurrent {
		if got != "" {
			t.Errorf("concurrent read %d = %s, want persistent current failure without answer", i, got)
		}
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "source", Source: &sessionlog.SourceEvent{Reason: "clear"}})
	reset := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var resetBody struct {
		Busy          bool          `json:"busy"`
		Answers       []genieAnswer `json:"answers"`
		TerminalError string        `json:"terminal_error"`
	}
	if err := json.Unmarshal(reset.Body.Bytes(), &resetBody); err != nil {
		t.Fatal(err)
	}
	if resetBody.TerminalError != "" || len(resetBody.Answers) != 0 {
		t.Errorf("clear page still exposed prior terminal failure: %+v", resetBody)
	}

	if !a.genieBeginTurn(g.ID) {
		t.Fatal("begin explicit retry")
	}
	a.genieSetTurnStart(g.ID, n.ID, len(sessionlog.ReadEvents(a.sessionLogPath(n.ID))))
	second := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var secondBody struct {
		Busy          bool          `json:"busy"`
		Answers       []genieAnswer `json:"answers"`
		TerminalError string        `json:"terminal_error"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatal(err)
	}
	if !secondBody.Busy || secondBody.TerminalError != "" || len(secondBody.Answers) != 0 {
		t.Fatalf("unconsumed retry question = %+v, want owned busy turn with no stale error or answer", secondBody)
	}
}

func TestGenieTerminalErrorOwnershipRequiresCurrentQuestionAndMirroredError(t *testing.T) {
	const stamp = "2026-12-05T00:40:00Z"
	cases := []struct {
		name        string
		events      []sessionlog.Event
		after       int
		timestamp   string
		wantEvent   int
		wantCurrent bool
	}{
		{name: "current question", events: []sessionlog.Event{{T: "user"}, {T: "assistant", Time: stamp}}, after: 0, timestamp: stamp, wantEvent: 1, wantCurrent: true},
		{name: "older error remains history", events: []sessionlog.Event{{T: "user"}, {T: "assistant", Time: stamp}}, after: 2, timestamp: stamp, wantEvent: 1},
		{name: "matching timestamp before current question is not current", events: []sessionlog.Event{{T: "assistant", Time: stamp}, {T: "user"}}, after: 1, timestamp: stamp, wantEvent: 0},
		{name: "no current user", events: []sessionlog.Event{{T: "assistant", Time: stamp}}, after: 0, timestamp: stamp, wantEvent: 0},
		{name: "timestamp does not match", events: []sessionlog.Event{{T: "user"}, {T: "assistant", Time: "other"}}, after: 0, timestamp: stamp, wantEvent: -1},
		{name: "empty timestamp", events: []sessionlog.Event{{T: "user"}, {T: "assistant", Time: stamp}}, after: 0, wantEvent: -1},
		{name: "non-assistant event", events: []sessionlog.Event{{T: "user"}, {T: "tool", Time: stamp}}, after: 0, timestamp: stamp, wantEvent: -1},
		{name: "no cursor", events: []sessionlog.Event{{T: "user"}, {T: "assistant", Time: stamp}}, after: -1, timestamp: stamp, wantEvent: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event := genieTerminalErrorEvent(tc.events, tc.timestamp)
			if event != tc.wantEvent {
				t.Fatalf("error event = %d, want %d", event, tc.wantEvent)
			}
			current := genieTerminalErrorBelongsToTurn(tc.events, tc.after, event)
			if current != tc.wantCurrent {
				t.Fatalf("belongs to current turn = %v, want %v", current, tc.wantCurrent)
			}
		})
	}
}

func TestGenieAnswerRowsDiscardProgressBeforeToolsAndKeepFinalsAfterSnapshot(t *testing.T) {
	events := []sessionlog.Event{
		{T: "user", Text: "question"},
		{T: "assistant", Text: "Progress commentary."},
		{T: "tool", Tool: &sessionlog.ToolEvent{ID: "read", Title: "Read", Kind: "read"}},
		{T: "assistant", Text: "Final answer A."},
		{T: "assistant", Text: "Final answer B."},
		{T: "tool", Tool: &sessionlog.ToolEvent{ID: "snapshot", Title: "Application snapshot", Kind: "application_snapshot"}},
	}
	rows, steps, _ := genieAnswerRows(events, 0)
	want := []genieAnswer{{Seq: 3, Text: "Final answer A."}, {Seq: 4, Text: "Final answer B."}}
	if !reflect.DeepEqual(rows, want) || steps != 1 {
		t.Fatalf("rows=%v steps=%d; want only completed finals %v and one agent step", rows, steps, want)
	}
}

func TestGenieAnswerRowsHandlesToolWithoutProjectionDetails(t *testing.T) {
	events := []sessionlog.Event{
		{T: "user", Text: "question"},
		{T: "tool"},
		{T: "assistant", Text: "final"},
	}
	rows, steps, _ := genieAnswerRows(events, 0)
	if len(rows) != 1 || rows[0].Text != "final" || steps != 1 {
		t.Fatalf("rows=%+v steps=%d; an unknown tool record remains a collapsed step", rows, steps)
	}
}

func TestGenieClaudeProgressClassificationUsesExactToolStamp(t *testing.T) {
	assistant := sessionlog.Event{T: "assistant", Time: "2026-12-04T10:00:01Z", Text: "commentary"}
	if genieClaudeProgressBeforeTool([]sessionlog.Event{assistant}, 0) {
		t.Fatal("assistant without a tool timestamp was classified as progress")
	}
	assistant.Time = ""
	events := []sessionlog.Event{
		assistant,
		{T: "tool", Time: "2026-12-04T10:00:02Z", Tool: &sessionlog.ToolEvent{ID: "different-time"}},
		{T: "tool", Time: "", Tool: &sessionlog.ToolEvent{ID: "empty-time"}},
		{T: "tool", Time: "", Tool: &sessionlog.ToolEvent{ID: "snapshot", Kind: "application_snapshot"}},
	}
	if genieClaudeProgressBeforeTool(events, 0) {
		t.Fatal("empty or audit-only timestamps classified assistant output as progress")
	}
	assistant.Time = "2026-12-04T10:00:01Z"
	events[0] = assistant
	events = append(events, sessionlog.Event{T: "tool", Time: assistant.Time, Tool: &sessionlog.ToolEvent{ID: "matching-tool"}})
	if !genieClaudeProgressBeforeTool(events, 0) {
		t.Fatal("assistant sharing the canonical tool stamp was not classified as progress")
	}
}

func TestGenieClaudeCurrentQuestionIgnoresOldToolAndUnknownLegacyTool(t *testing.T) {
	stamp := "2026-12-04T10:00:01Z"
	t.Run("old equal-stamp tool does not suppress current final", func(t *testing.T) {
		events := []sessionlog.Event{
			{T: "user", Text: "earlier question"},
			{T: "assistant", Time: stamp, Text: "old progress"},
			{T: "tool", Time: stamp, Tool: &sessionlog.ToolEvent{ID: "old-call", Kind: "read"}},
			{T: "user", Text: "current question"},
			{T: "assistant", Time: stamp, Text: "current final"},
		}
		rows, steps, _ := genieAnswerRowsForAgent(events, 0, "claude")
		if !reflect.DeepEqual(rows, []genieAnswer{{Seq: 4, Text: "current final"}}) || steps != 0 {
			t.Errorf("current rows=%+v steps=%d; old same-stamp tool must not suppress the current final", rows, steps)
		}
	})
	t.Run("unknown legacy tool without projection details", func(t *testing.T) {
		legacy := []sessionlog.Event{
			{T: "user", Text: "legacy question"},
			{T: "assistant", Time: stamp, Text: "legacy answer"},
			{T: "tool", Time: stamp}, // old records may have no projected Tool details
		}
		if genieClaudeProgressBeforeTool(legacy, 1) {
			t.Error("tool without projection details must not classify an assistant row as Claude progress")
		}
		legacyRows, legacySteps, _ := genieAnswerRowsForAgent(legacy, 0, "claude")
		if !reflect.DeepEqual(legacyRows, []genieAnswer{{Seq: 1, Text: "legacy answer"}}) || legacySteps != 1 {
			t.Errorf("legacy rows=%+v steps=%d; want the answer and one collapsed unknown tool step", legacyRows, legacySteps)
		}
	})
}

func TestGenieTurnDoneAfterRequiresProviderCompletionAndPostCursorFinal(t *testing.T) {
	events := []sessionlog.Event{{T: "assistant", Text: "old"}, {T: "user", Text: "new"}, {T: "assistant", Text: "final"}}
	if genieTurnDoneAfter(events, true, -1, "codex") {
		t.Fatal("negative cursor accepted")
	}
	if genieTurnDoneAfter(events, false, 1, "codex") {
		t.Fatal("incomplete provider turn released the lock")
	}
	if !genieTurnDoneAfter(events, true, 1, "codex") {
		t.Fatal("completed provider turn with a post-cursor final stayed locked")
	}
	if genieTurnDoneAfter(events[:2], true, 1, "codex") {
		t.Fatal("provider completion without a final row released the lock")
	}
}

func TestGenieTurnIsDoneOnlyWhenAnswerFollowsTheQuestionAndAgentIsQuiet(t *testing.T) {
	question := sessionlog.Event{T: "user", Text: "q"}
	answer := sessionlog.Event{T: "assistant", Text: "a"}
	cases := []struct {
		name   string
		events []sessionlog.Event
		live   string
		want   bool
	}{
		{"answer after question, quiet", []sessionlog.Event{question, answer}, "quiet", true},
		{"answer after question, still active", []sessionlog.Event{question, answer}, "active", false},
		{"question only", []sessionlog.Event{question}, "quiet", false},
		{"question last, after an answer", []sessionlog.Event{answer, question}, "quiet", false},
		{"empty log", nil, "quiet", false},
	}
	for _, tc := range cases {
		if got := genieTurnDone(tc.events, tc.live); got != tc.want {
			t.Errorf("%s: done = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The answers route reads the Genie's own log and releases the bar's lock once
// the turn is done.
func TestGenieAnswersRouteReadsTheTurnAndReleasesTheLock(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"how many docs?"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm: %v", err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Text: "how many docs?"},
		sessionlog.Event{T: "assistant", Text: "Twelve docs."})

	proc.stubProc.mu.Lock()
	proc.stubProc.live = "active"
	proc.stubProc.mu.Unlock()
	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var body struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
		Next    int           `json:"next"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	if len(body.Answers) != 0 || !body.Busy {
		t.Fatalf("while active: %+v, want progress withheld and turn busy", body)
	}
	activeCursor := body.Next

	proc.stubProc.mu.Lock()
	proc.stubProc.live = "quiet"
	proc.stubProc.mu.Unlock()
	rec = routeRequest(h, http.MethodGet, fmt.Sprintf("/api/genies/ada/answers?after=%d", activeCursor), "", false)
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Busy {
		t.Fatalf("after the turn: %s, want not busy", rec.Body)
	}
	if len(body.Answers) != 1 || body.Answers[0].Text != "Twelve docs." {
		t.Fatalf("after the turn: %+v, want the completed final", body)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"again"}`, true); rec.Code/100 != 2 {
		t.Fatalf("ask after the turn released the lock = %d %s, want accepted", rec.Code, rec.Body)
	}
}

func TestGenieWorkerClaudeUsesOwnerReplyReadyAfterProgressPoll(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/genie-claude-progress-final.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(fixture)), "\n")
	transcriptPath := filepath.Join(t.TempDir(), "worker-session.jsonl")
	progressTranscript := strings.Join(lines[:3], "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(progressTranscript), 0o600); err != nil {
		t.Fatal(err)
	}
	n.Transcript = transcriptPath
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Text: "synthetic question"},
		sessionlog.Event{T: "assistant", Text: "Synthetic progress commentary.", Time: "2026-12-04T10:00:01Z"},
		sessionlog.Event{T: "tool", Time: "2026-12-04T10:00:01Z", Tool: &sessionlog.ToolEvent{ID: "genie-tool-synthetic", Title: "Read sample.txt", Kind: "read"}},
	)
	harness := &syntheticSessionHarness{launched: true, state: sessionworker.State{
		HasSession: true, SessionID: "worker-session", Live: "active", Transcript: transcriptPath,
		TurnInFlight: true, ReplyReady: false,
	}}
	attachSyntheticWorker(t, a, n.ID, harness)
	h := newTestHandler(t, a)
	read := func(after int) struct {
		Answers []genieAnswer `json:"answers"`
		Next    int           `json:"next"`
	} {
		t.Helper()
		rec := routeRequest(h, http.MethodGet, fmt.Sprintf("/api/genies/ada/answers?after=%d", after), "", false)
		var body struct {
			Answers []genieAnswer `json:"answers"`
			Next    int           `json:"next"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("worker answers = %d %s", rec.Code, rec.Body)
		}
		return body
	}
	active := read(0)
	if len(active.Answers) != 0 {
		t.Fatalf("worker progress poll exposed an answer: %+v", active)
	}
	completedTranscript := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(completedTranscript), 0o600); err != nil {
		t.Fatal(err)
	}
	harness.mu.Lock()
	harness.state.Live = "quiet"
	harness.state.ReplyReady = true
	harness.state.TurnInFlight = false
	harness.mu.Unlock()
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "assistant", Text: "Completed answer A.", Time: "2026-12-04T10:00:03Z"},
		sessionlog.Event{T: "assistant", Text: "Completed answer B.", Time: "2026-12-04T10:00:04Z"},
	)
	a.workers.invalidate(n.ID)
	completed := read(active.Next)
	want := []genieAnswer{{Seq: 3, Text: "Completed answer A."}, {Seq: 4, Text: "Completed answer B."}}
	if !reflect.DeepEqual(completed.Answers, want) {
		t.Fatalf("worker owner completed rows = %+v, want %+v (agent=%q adopted=%v managed=%v ownerReady=%v cursor=%d)", completed.Answers, want, n.Agent, n.Adopted, a.workers.manages(n.ID), a.workers.State(n.ID).ReplyReady, active.Next)
	}
}

func TestGenieClaudeReplyReadyFallsBackToTheLegacyChatProjection(t *testing.T) {
	transcriptPath := filepath.Join(t.TempDir(), "adopted-claude.jsonl")
	stamp := "2026-12-04T10:00:03Z"
	appendLines(t, transcriptPath,
		`{"type":"user","timestamp":"`+stamp+`","message":{"role":"user","content":"synthetic question"}}`,
		`{"type":"assistant","timestamp":"`+stamp+`","message":{"role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Completed answer."}]}}`,
	)
	for _, tc := range []struct {
		name, nodeID string
		adopted      bool
		workerMap    bool
	}{
		{name: "workers nil", nodeID: "legacy-claude"},
		{name: "adopted", nodeID: "adopted-claude", adopted: true},
		{name: "worker manager does not manage node", nodeID: "unmanaged-claude", workerMap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t, &fakeTmux{})
			if tc.workerMap {
				a.workers = &workerManager{entries: map[string]*workerEntry{}}
			}
			n := &Node{ID: tc.nodeID, Agent: "claude", Adopted: tc.adopted, Transcript: transcriptPath}
			if !a.genieClaudeReplyReady(n) {
				t.Fatal("Claude reply readiness did not use the refreshed legacy chat projection")
			}
		})
	}
}

func TestGenieClaudeShowsOnlyTranscriptCompletedAnswersAndKeepsSnapshotNeutral(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	proc.stubProc.mu.Lock()
	proc.stubProc.live = "active"
	proc.stubProc.mu.Unlock()
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/genie-claude-progress-final.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(fixture)), "\n")
	transcriptPath := filepath.Join(t.TempDir(), "synthetic-session.jsonl")
	n.Transcript = transcriptPath
	if err := os.WriteFile(transcriptPath, []byte(strings.Join(lines[:3], "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tailer := &transcript.Tailer{Path: transcriptPath}
	turns := tailer.Poll()
	tools := tailer.ToolStamps()
	appendProviderProjection := func(newTurns []transcript.Turn, newTools []transcript.ToolStamp) {
		t.Helper()
		var projected []sessionlog.Event
		for _, turn := range newTurns {
			projected = append(projected, sessionlog.Event{T: turn.Role, Text: turn.Text, Time: turn.Time, Prov: turn.Prov})
		}
		for _, tool := range newTools {
			projected = append(projected, sessionlog.Event{T: "tool", Time: tool.Time, Tool: &sessionlog.ToolEvent{
				ID: tool.ID, Title: tool.Title, Status: tool.Status,
			}})
		}
		appendTestLog(t, a.sessionLogPath(n.ID), projected...)
	}
	appendProviderProjection(turns, tools)
	a.mu.Lock()
	a.byID[n.ID].Transcript = transcriptPath
	a.tailers[n.ID] = tailer
	a.mu.Unlock()
	h := newTestHandler(t, a)
	read := func(query string) ([]genieAnswer, string) {
		t.Helper()
		rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0"+query, "", false)
		var body struct {
			Answers []genieAnswer `json:"answers"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("answers = %d %s", rec.Code, rec.Body)
		}
		return body.Answers, rec.Body.String()
	}
	if got, payload := read(""); len(got) != 0 {
		t.Fatalf("active provider progress escaped as final: %+v (%s)", got, payload)
	}
	if err := os.WriteFile(transcriptPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	allTurns := tailer.Poll()
	appendProviderProjection(allTurns[len(turns):], tailer.ToolStamps()[len(tools):])
	proc.stubProc.mu.Lock()
	proc.stubProc.live = "quiet"
	proc.stubProc.mu.Unlock()
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "tool", Tool: &sessionlog.ToolEvent{
		ID: "snapshot", Title: "Genie note replacement snapshot", Kind: "application_snapshot", Status: "completed",
	}})
	got, payload := read("&steps=1")
	want := []genieAnswer{{Seq: 4, Text: "Completed answer A."}, {Seq: 5, Text: "Completed answer B."}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completed provider rows = %+v, want %+v; payload %s; events %+v", got, want, payload, sessionlog.ReadEvents(a.sessionLogPath(n.ID)))
	}
	var expanded struct {
		Steps    int         `json:"steps"`
		StepList []genieStep `json:"step_list"`
	}
	if err := json.Unmarshal([]byte(payload), &expanded); err != nil || expanded.Steps != 2 || len(expanded.StepList) != 2 {
		t.Fatalf("provider steps = %+v err=%v; application snapshot must stay outside the two tool steps", expanded, err)
	}
}

func TestGenieAnswersDoesNotReleaseANewTurnFromThePreviousAnswer(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatalf("create Genie: %v", err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm: %v", err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Text: "first question"},
		sessionlog.Event{T: "assistant", Text: "first answer"})
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("could not acquire the fresh turn lock")
	}
	// The native send may still be waiting for readiness and has not claimed a
	// session cursor yet. The prior answer must not release this new lock.
	preDispatch := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var preDispatchBody struct {
		Answers []genieAnswer `json:"answers"`
		Busy    bool          `json:"busy"`
	}
	if preDispatch.Code != http.StatusOK || json.Unmarshal(preDispatch.Body.Bytes(), &preDispatchBody) != nil || !preDispatchBody.Busy || len(preDispatchBody.Answers) != 0 || !a.genieIsBusy(g.ID) {
		t.Fatalf("prior answer escaped before the new dispatch cursor existed: body=%s lock=%v", preDispatch.Body, a.genieIsBusy(g.ID))
	}
	a.genieSetTurnStart(g.ID, n.ID, 2)
	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var body struct {
		Busy bool `json:"busy"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	if !body.Busy {
		t.Fatalf("previous completed answer released the new turn lock: %s", rec.Body)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "assistant"})
	rec = routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || !body.Busy {
		t.Fatalf("empty assistant event released the new turn lock: %d %s", rec.Code, rec.Body)
	}
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.Event{T: "user", Text: "second question"},
		sessionlog.Event{T: "assistant", Text: "second answer"})
	rec = routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Busy {
		t.Fatalf("new completed answer did not release its turn: %d %s", rec.Code, rec.Body)
	}
	a.genieSetTurnStart(g.ID, n.ID, 9)
	if busy, nodeID, cursor := a.genieTurnState(g.ID); busy || nodeID != n.ID || cursor != 2 {
		t.Fatalf("late cursor update changed the retained completed lease: %v/%q/%d", busy, nodeID, cursor)
	}
}

func appendTestLog(t *testing.T, path string, events ...sessionlog.Event) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, ev := range events {
		line, _ := json.Marshal(ev)
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
}

// G6 coverage/characterization: the canonical Codex projection sends completed
// agentMessage items as assistant, command items as tool, and discards reasoning.
// This route exposes only final assistant rows; the count is available by default
// and the ordered tool list requires the existing steps=1 opt-in.
func TestGenieAnswersKeepAlternativesAndCollapseToolStepsByDefault(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.testProc = &genieCountingProc{stubProc: &stubProc{}}
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatalf("warm: %v", err)
	}
	appendTestLog(t, a.sessionLogPath(n.ID),
		sessionlog.NewMeta(n.ID, n.Agent, n.Model, n.Effort, n.Dir),
		sessionlog.Event{T: "user", Text: "prior question"},
		sessionlog.Event{T: "assistant", Text: "prior answer"},
		sessionlog.Event{T: "source", Source: &sessionlog.SourceEvent{Reason: "clear"}},
		sessionlog.Event{T: "user", Text: "current question"},
		sessionlog.Event{T: "reasoning", Text: "private reasoning must not render"},
		sessionlog.Event{T: "tool", Tool: &sessionlog.ToolEvent{ID: "step-1", Title: "Read docs", Kind: "read"}},
		sessionlog.Event{T: "tool", Tool: &sessionlog.ToolEvent{ID: "step-2", Title: "Count files", Kind: "search"}},
		sessionlog.Event{T: "assistant", Text: "First final answer"},
		sessionlog.Event{T: "assistant", Text: "Second final alternative"},
	)
	h := newTestHandler(t, a)
	plain := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0", "", false)
	var compact map[string]json.RawMessage
	if plain.Code != http.StatusOK || json.Unmarshal(plain.Body.Bytes(), &compact) != nil {
		t.Fatalf("collapsed answers = %d %s", plain.Code, plain.Body)
	}
	var answers []genieAnswer
	if err := json.Unmarshal(compact["answers"], &answers); err != nil {
		t.Fatal(err)
	}
	var steps int
	if err := json.Unmarshal(compact["steps"], &steps); err != nil {
		t.Fatal(err)
	}
	if len(answers) != 2 || answers[0].Text != "First final answer" || answers[1].Text != "Second final alternative" || steps != 2 {
		t.Fatalf("collapsed current turn = answers %+v, steps %d", answers, steps)
	}
	if _, present := compact["step_list"]; present {
		t.Fatalf("collapsed default included step list: %s", plain.Body)
	}
	if strings.Contains(plain.Body.String(), "private reasoning") || strings.Contains(plain.Body.String(), "Read docs") {
		t.Fatalf("collapsed answer payload exposed non-final content: %s", plain.Body)
	}

	expanded := routeRequest(h, http.MethodGet, "/api/genies/ada/answers?after=0&steps=1", "", false)
	var detail struct {
		Answers  []genieAnswer `json:"answers"`
		Steps    int           `json:"steps"`
		StepList []genieStep   `json:"step_list"`
	}
	if expanded.Code != http.StatusOK || json.Unmarshal(expanded.Body.Bytes(), &detail) != nil {
		t.Fatalf("expanded answers = %d %s", expanded.Code, expanded.Body)
	}
	if len(detail.Answers) != 2 || detail.Steps != 2 || len(detail.StepList) != 2 ||
		detail.StepList[0].Title != "Read docs" || detail.StepList[1].Title != "Count files" {
		t.Fatalf("expanded current turn = %+v, want two final rows and two ordered steps", detail)
	}
}

func TestGenieAnswersResolveAnEligibleAutoApproveBeforePublishingHumanPrompt(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &genieCountingProc{stubProc: &stubProc{live: "active", hasSession: true, boundarySet: true, boundaryIncarn: "inc", clearOnDeliver: true}}
	a.testProc = proc
	h := newTestHandler(t, a)
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", AutoApprove: true})
	if err != nil {
		t.Fatal(err)
	}
	n, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	if !autoApproveSupported(n) {
		t.Fatalf("Genie node transport %q is not structured for auto-approval", n.transport())
	}
	a.enableAutoApproveLease(n.ID, proc, false)
	proc.mu.Lock()
	proc.hasPending = true
	proc.pending = allowPending("inc:9")
	proc.pending.ToolKind = "execute"
	proc.mu.Unlock()
	a.mu.Lock()
	lease := a.autoApprove[n.ID]
	a.mu.Unlock()
	if lease == nil || lease.Phase != autoPhaseArmed {
		t.Fatalf("auto-approval lease = %+v, want armed", lease)
	}
	appendTestLog(t, a.sessionLogPath(n.ID), sessionlog.Event{T: "user", Text: "run tests"})

	rec := routeRequest(h, http.MethodGet, "/api/genies/ada/answers", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("answers = %d %s", rec.Code, rec.Body)
	}
	if perm := decodeAnswerPermission(t, rec.Body.Bytes()); perm != nil {
		a.mu.Lock()
		currentLease := a.autoApprove[n.ID]
		a.mu.Unlock()
		proc.mu.Lock()
		prepareCalls, deliverCalls := proc.prepareCalls, proc.deliverCalls
		proc.mu.Unlock()
		t.Fatalf("auto-approved request was published as a human prompt: %v; lease=%+v prepare=%d deliver=%d", perm, currentLease, prepareCalls, deliverCalls)
	}
	proc.mu.Lock()
	delivered := proc.deliverCalls
	proc.mu.Unlock()
	if delivered != 1 {
		t.Fatalf("automatic deliveries = %d, want 1", delivered)
	}
}
