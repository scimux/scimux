package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/scimux/scimux/internal/dialoghint"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
	"github.com/scimux/scimux/internal/tmuxsession"
)

var errClaudeWorkerConflict = errors.New("claude session worker: state conflict")

type preparedClaudeAnswer struct {
	dialogID   string
	keys       []string
	standingID string
}

// claudeSessionHarness puts the existing one-node Claude controller behind
// the same semantic operations as the structured harnesses. The controller's
// journal is private to this worker; the shared session log remains the sole
// conversation read path used by the muxer.
type claudeSessionHarness struct {
	nodeID       string
	app          *app
	stateDir     string
	memoryLog    *sessionlog.Memory
	memoryUnbind func()

	pollMu          sync.Mutex
	snapshot        sessionworker.State
	ready           bool
	answerMu        sync.Mutex
	answers         map[string]preparedClaudeAnswer
	privateEvidence string
	start           sync.Once
	stop            sync.Once
	laneStarted     bool // guarded by pollMu
	stopping        bool // guarded by pollMu
	stopCh          chan struct{}
	done            chan struct{}
}

func newClaudeSessionHarness(config sessionWorkerConfig) (*claudeSessionHarness, error) {
	if config.Home == "" || config.Socket == "" || !safePathComponent(config.NodeID) {
		return nil, errors.New("claude session worker: incomplete home, socket, or node identity")
	}
	stateDir := filepath.Join(config.DataDir, "control", "worker-state", config.NodeID)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("claude session worker: create state directory: %w", err)
	}
	if err := os.Chmod(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("claude session worker: protect state directory: %w", err)
	}
	controller, err := newApp(Config{
		Home: config.Home, DataDir: config.DataDir, Socket: config.Socket,
	}, appDeps{
		Server:          tmuxsession.NewServer(config.Socket),
		StorePath:       filepath.Join(stateDir, "harness.jsonl"),
		ClaudeHooksDir:  filepath.Join(config.DataDir, "claude-hooks"),
		SkipHookCleanup: true,
	})
	if err != nil {
		return nil, err
	}
	h := &claudeSessionHarness{
		nodeID: config.NodeID, app: controller, stateDir: stateDir,
		answers: map[string]preparedClaudeAnswer{}, stopCh: make(chan struct{}), done: make(chan struct{}),
	}
	return h, nil
}

func (h *claudeSessionHarness) startLanes() {
	h.start.Do(func() {
		h.pollMu.Lock()
		if h.stopping {
			h.pollMu.Unlock()
			return
		}
		h.laneStarted = true
		h.pollMu.Unlock()
		h.recoverInteractions(time.Now())
		go func() {
			defer close(h.done)
			poll := time.NewTicker(2 * time.Second)
			permission := time.NewTicker(claudePermLaneEvery)
			defer poll.Stop()
			defer permission.Stop()
			for {
				select {
				case <-poll.C:
					h.poll()
				case <-permission.C:
					h.app.resolveClaudePermissions()
				case <-h.stopCh:
					return
				}
			}
		}()
	})
}

func (h *claudeSessionHarness) poll() {
	h.pollMu.Lock()
	defer h.pollMu.Unlock()
	h.recoverInteractions(time.Now())
	h.app.poll()
	h.snapshot = h.projectState()
	h.ready = true
}

func (h *claudeSessionHarness) recoverInteractions(now time.Time) {
	if h == nil || h.app == nil {
		return
	}
	n := h.node()
	if n == nil {
		return
	}
	h.app.publishClaudeBindingFence(n.ID)
	recoverClaudeInteractionBundle(h.app.claudeHookBundle(n), now)
}

func (h *claudeSessionHarness) refreshState() {
	h.pollMu.Lock()
	h.snapshot = h.projectState()
	h.ready = true
	h.pollMu.Unlock()
}

func (h *claudeSessionHarness) node() *Node {
	h.app.mu.Lock()
	defer h.app.mu.Unlock()
	return h.app.byID[h.nodeID]
}

func (h *claudeSessionHarness) Launch(_ context.Context, req sessionworker.LaunchRequest) (string, error) {
	if req.Adopted {
		return "", errors.New("external Claude sessions cannot be attached")
	}
	if req.NodeID != h.nodeID || req.Agent != "claude" || req.Dir == "" || req.Title == "" || (!req.Existing && req.Prompt == "" && !claudeLaunchEmptyPromptAllowed(req)) {
		return "", errors.New("claude session worker: invalid launch request")
	}
	defer h.refreshState()
	if req.SaveHistory == nil {
		private, policyErr := h.app.privateHistoryNode(h.nodeID)
		if policyErr != nil {
			return "", fmt.Errorf("claude session worker: history policy unavailable: %w", policyErr)
		}
		if private {
			choice := false
			req.SaveHistory = &choice
		}
	}
	h.app.mu.Lock()
	if existing := h.app.byID[h.nodeID]; existing != nil {
		sid := existing.SessionID
		h.app.mu.Unlock()
		if req.SaveHistory != nil && !*req.SaveHistory && h.memoryLog == nil {
			if err := ensurePrivateSessionLogIdentity(h.app.sessionLogPath(h.nodeID), existing); err != nil {
				return "", err
			}
			h.memoryLog = sessionlog.NewMemory()
			unbind, err := sessionlog.BindMemoryWriter(filepath.Join(h.app.sessionsDir, h.nodeID+".jsonl"), h.memoryLog)
			if err != nil {
				return "", err
			}
			h.memoryUnbind = unbind
			h.app.assetHook = nil
			h.app.mu.Lock()
			if h.app.mirrors == nil {
				h.app.mirrors = map[string]*mirror{}
			}
			h.app.mirrors[h.nodeID] = &mirror{private: true, privateBaseline: true, logw: &sessionlog.Writer{Memory: h.memoryLog}}
			h.app.mu.Unlock()
		}
		h.startLanes()
		return sid, nil
	}
	h.app.mu.Unlock()
	if req.SaveHistory != nil && !*req.SaveHistory {
		if err := ensurePrivateSessionLogIdentity(h.app.sessionLogPath(h.nodeID), &Node{
			ID: h.nodeID, Agent: "claude", Model: req.Model, Effort: req.Effort, Dir: req.Dir,
		}); err != nil {
			return "", err
		}
		h.memoryLog = sessionlog.NewMemory()
		unbind, err := sessionlog.BindMemoryWriter(filepath.Join(h.app.sessionsDir, h.nodeID+".jsonl"), h.memoryLog)
		if err != nil {
			return "", err
		}
		h.memoryUnbind = unbind
		h.app.assetHook = nil
		h.app.mu.Lock()
		if h.app.mirrors == nil {
			h.app.mirrors = map[string]*mirror{}
		}
		h.app.mirrors[h.nodeID] = &mirror{private: true, logw: &sessionlog.Writer{Memory: h.memoryLog}}
		h.app.mu.Unlock()
	} else {
		h.releasePrivateBufferBinding()
		h.memoryLog = nil
	}
	launchOK := false
	defer func() {
		if !launchOK {
			h.releasePrivateBufferBinding()
			h.memoryLog = nil
		}
	}()
	sid := req.SessionID
	if sid == "" {
		var err error
		sid, err = newUUID()
		if err != nil {
			return "", err
		}
	}
	n := &Node{
		ID: h.nodeID, Parent: req.Parent, Title: req.Title, Prompt: req.Prompt,
		Description: req.Description, Rationale: req.Rationale, LaneID: req.LaneID, ForkKind: req.ForkKind,
		Agent: "claude", Model: req.Model, Effort: req.Effort, Dir: req.Dir,
		SessionID: sid, Transport: req.Transport, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if n.Description == "" {
		n.Description = n.Prompt
	}
	if n.Transport == "" {
		n.Transport = "tmux"
	}
	if req.CreatedAt != "" {
		n.CreatedAt = req.CreatedAt
	}
	n.Transcript, n.Adopted, n.AXScreenReader = req.Transcript, req.Adopted, req.AXScreenReader
	if req.Existing {
		if !h.app.server.Session(n.ID).Alive() {
			return "", fmt.Errorf("%w: existing tmux session is not alive", errClaudeWorkerConflict)
		}
		if err := h.app.appendRecord(storeRecord{Type: "node", Node: n}); err != nil {
			return "", err
		}
		h.app.mu.Lock()
		h.app.nodes = append(h.app.nodes, n)
		h.app.byID[n.ID] = n
		h.app.mu.Unlock()
		if safePathComponent(req.HookID) {
			gen := req.HookGeneration
			if gen < 1 {
				gen = 1
			}
			if err := h.app.appendRecord(storeRecord{Type: "claude-hook", ID: n.ID, HookID: req.HookID, Generation: gen}); err != nil {
				return "", err
			}
			h.app.mu.Lock()
			h.app.claudeHooks[n.ID], h.app.claudeGens[n.ID] = req.HookID, gen
			if n.Transcript != "" {
				h.app.claudeAck[n.ID] = true
			}
			h.app.mu.Unlock()
			h.app.noteClaudeHookCapabilitiesForNode(n.ID)
			h.app.publishClaudeBindingFence(n.ID)
		}
		h.startLanes()
		return sid, nil
	}
	if status, err := h.app.launchNode(n, nil); err != nil {
		return "", fmt.Errorf("claude session worker: launch (%d): %w", status, err)
	}
	h.app.mu.Lock()
	h.app.nodes = append(h.app.nodes, n)
	h.app.byID[n.ID] = n
	h.app.mu.Unlock()
	if hookID := h.app.takePendingClaudeHook(n.ID); hookID != "" {
		if err := h.app.appendRecord(storeRecord{Type: "claude-hook", ID: n.ID, HookID: hookID, Generation: 1}); err != nil {
			_ = h.app.server.Session(n.ID).Kill()
			h.app.archiveHookBundle(hookID)
			return "", err
		}
		h.app.mu.Lock()
		h.app.claudeHooks[n.ID], h.app.claudeGens[n.ID] = hookID, 1
		if claudeLaunchDeliversFirstPrompt(req) {
			h.app.sendState[n.ID] = sendSubmitting
		}
		h.app.mu.Unlock()
		h.app.publishClaudeBindingFence(n.ID)
	}
	h.startLanes()
	if claudeLaunchDeliversFirstPrompt(req) {
		go h.app.runClaudeInitialDelivery(n)
	}
	launchOK = true
	return sid, nil
}

func ensurePrivateSessionLogIdentity(path string, n *Node) error {
	if path == "" || n == nil {
		return errors.New("private history: canonical log identity unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("private history: canonical log is not a regular file")
		}
		events := sessionlog.ReadEvents(path)
		for _, event := range events {
			meta := event.Meta
			if event.T != "meta" || event.Time == "" || event.Text != "" || event.Tool != nil || event.Usage != nil || meta == nil || meta.Node != n.ID || meta.Agent != n.Agent || meta.Model != n.Model || meta.Effort != n.Effort || meta.Dir != n.Dir || meta.UID == "" || meta.Created == "" || event.Source != nil || event.Mark != nil || event.Asset != nil || event.AssetImport != nil || event.Station != nil || event.Attention != nil || event.Decision != nil || event.StopReason != "" || event.Error != "" || len(event.Prov) != 0 {
				return errors.New("private history: refusing to bind a log containing noncanonical content")
			}
		}
		if len(events) == 0 {
			return (&sessionlog.Writer{Path: path}).Append(sessionlog.NewMeta(n.ID, n.Agent, n.Model, n.Effort, n.Dir))
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return (&sessionlog.Writer{Path: path}).Append(sessionlog.NewMeta(n.ID, n.Agent, n.Model, n.Effort, n.Dir))
}

func (h *claudeSessionHarness) releasePrivateBufferBinding() {
	if h.memoryUnbind != nil {
		h.memoryUnbind()
		h.memoryUnbind = nil
	}
}

func (h *claudeSessionHarness) Send(_ context.Context, text string) (sessionworker.Delivery, error) {
	defer h.refreshState()
	n := h.node()
	if n == nil {
		return sessionworker.Delivery{}, errClaudeWorkerConflict
	}
	status, delivery, err := h.app.sendTmuxPrompt(n, text, false)
	if err != nil {
		if status == 409 {
			return sessionworker.Delivery{}, fmt.Errorf("%w: %v", errClaudeWorkerConflict, err)
		}
		return sessionworker.Delivery{}, err
	}
	return sessionworker.Delivery{Status: string(delivery), Text: deliveryText(delivery, text)}, nil
}

func (h *claudeSessionHarness) Clear(context.Context) (sessionworker.Delivery, error) {
	defer h.refreshState()
	n := h.node()
	if n == nil {
		return sessionworker.Delivery{}, errClaudeWorkerConflict
	}
	status, delivery, err := h.app.sendTmuxPrompt(n, "/clear", true)
	if err != nil {
		if status == 409 {
			return sessionworker.Delivery{}, fmt.Errorf("%w: %v", errClaudeWorkerConflict, err)
		}
		return sessionworker.Delivery{}, err
	}
	return sessionworker.Delivery{Status: string(delivery), Text: deliveryText(delivery, "/clear")}, nil
}

func deliveryText(delivery initialDelivery, text string) string {
	if delivery == initialUnconfirmed {
		return text
	}
	return ""
}

func (h *claudeSessionHarness) ResolveDelivery(context.Context) error {
	defer h.refreshState()
	h.app.mu.Lock()
	defer h.app.mu.Unlock()
	if h.app.sendState[h.nodeID] == sendSubmitting {
		return errClaudeWorkerConflict
	}
	delete(h.app.sendState, h.nodeID)
	return nil
}

func (h *claudeSessionHarness) Interrupt(context.Context) (sessionworker.ActionEvidence, error) {
	defer h.refreshState()
	n := h.node()
	if n == nil {
		return sessionworker.ActionEvidence{}, errClaudeWorkerConflict
	}
	s := h.app.server.Session(n.ID)
	cap, err := s.Capture()
	if err != nil {
		return sessionworker.ActionEvidence{}, fmt.Errorf("refusing interrupt without pane evidence (capture failed): %w", err)
	}
	if err := s.SendKey("Escape"); err != nil {
		return sessionworker.ActionEvidence{}, err
	}
	h.app.mu.Lock()
	if h.app.sendState[n.ID] != sendSubmitting {
		delete(h.app.sendState, n.ID)
	}
	h.app.mu.Unlock()
	h.app.endClaudePermissionTurn(n)
	evidence := "interrupt: " + lastLines(cap, 12)
	if h.memoryLog != nil {
		h.answerMu.Lock()
		h.privateEvidence = evidence
		h.answerMu.Unlock()
		evidence = ""
	}
	return sessionworker.ActionEvidence{Evidence: evidence, Keys: []string{"Escape"}}, nil
}

// claudeNativePreparePause and claudeNativeQuestionAfterValidation are nil in
// production. Tests use them to exercise state and pane changes between the
// initial permission snapshot and the standing-question checks.
var claudeNativePreparePause func(*Node)
var claudeNativeQuestionAfterValidation func(*Node)

func (h *claudeSessionHarness) PreparePermission(_ context.Context, decision sessionworker.PermissionDecision) (sessionworker.PreparedPermission, error) {
	n := h.node()
	if n == nil {
		return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
	}
	if h.app.claudeInteractionBlocksNativeKey(n) {
		return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
	}
	dlg := h.app.claudeVisibleDialog(n)
	if decision.RequestID == "" || decision.RequestID != dlg.DialogID {
		return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
	}
	options := h.app.claudeDialogOptions(n, dlg)
	allowed := false
	for _, option := range options {
		if option.Key == decision.Key {
			allowed = true
			break
		}
	}
	if !allowed {
		return sessionworker.PreparedPermission{}, errors.New("key is not an option on this dialog")
	}
	cap, err := h.app.server.Session(n.ID).Capture()
	if err != nil {
		return sessionworker.PreparedPermission{}, fmt.Errorf("refusing keypress without pane evidence (capture failed): %w", err)
	}
	keys := tmuxKeySequence(n, decision.Key)
	if pause := claudeNativePreparePause; pause != nil {
		pause(n)
	}
	standingID := ""
	if st, ok := standingVisibleForSession(h.app.claudeHookBundle(n), n.SessionID); ok && st.Status == standingOutstanding {
		bundle := h.app.claudeHookBundle(n)
		if st.SentKey != "" || standingStructuredDecisionPending(bundle, st.ID) || (st.Manual && st.ManualEpoch != dlg.DialogID) {
			return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
		}
		if !dlg.Question {
			// This epoch is classified as a permission dialog, not the standing
			// AskUserQuestion. Preserve its ordinary native controls without
			// attributing their key to the standing question.
		} else if err := h.validateStandingDialog(n, st, dlg); err == nil {
			if pause := claudeNativeQuestionAfterValidation; pause != nil {
				pause(n)
			}
			options = h.app.claudeDialogOptions(n, dlg)
			_, choices, block := matchStandingMenu(st.Questions, options)
			if block != "" {
				return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
			}
			questionKey := false
			for _, choice := range choices {
				if choice.Key == decision.Key {
					questionKey = true
					break
				}
			}
			if !questionKey {
				return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
			}
			standingID = st.ID
		} else if st.Manual || standingMenuMatchesLabels(st.Questions, options) {
			return sessionworker.PreparedPermission{}, errClaudeWorkerConflict
		}
	}
	token := newWorkerInstanceID()
	evidence := lastLines(cap, 12)
	if h.memoryLog != nil {
		h.answerMu.Lock()
		h.privateEvidence = evidence
		h.answerMu.Unlock()
		evidence = ""
	}
	h.answerMu.Lock()
	h.answers[token] = preparedClaudeAnswer{dialogID: dlg.DialogID, keys: keys, standingID: standingID}
	h.answerMu.Unlock()
	return sessionworker.PreparedPermission{Token: token, Evidence: evidence, Keys: keys}, nil
}

// claudeNativeDeliveryPause is nil in production. Tests use it to publish
// structured ownership after the initial guard and before the delivery lock.
var claudeNativeDeliveryPause func(*claudeSessionHarness)

func (h *claudeSessionHarness) DeliverPermission(_ context.Context, token string) error {
	defer h.refreshState()
	if h.app.claudeInteractionBlocksNativeKey(h.node()) {
		return errClaudeWorkerConflict
	}
	if pause := claudeNativeDeliveryPause; pause != nil {
		pause(h)
	}
	h.answerMu.Lock()
	prepared, ok := h.answers[token]
	delete(h.answers, token)
	h.answerMu.Unlock()
	if !ok {
		return errClaudeWorkerConflict
	}
	n := h.node()
	if n == nil {
		return errClaudeWorkerConflict
	}
	if h.app.claudeVisibleDialog(n).DialogID != prepared.dialogID {
		return errClaudeWorkerConflict
	}
	if isClaudeWorkspaceTrustRequestID(prepared.dialogID) {
		cap, err := h.app.server.Session(n.ID).Capture()
		if err != nil || !dialoghint.LooksLikeWorkspaceTrust(cap) {
			return errClaudeWorkerConflict
		}
	}
	if prepared.standingID != "" {
		// The structured bridge keeps today's clear: its standing question owns
		// the answer, so the terminal epoch is retired, never continued.
		if err := h.deliverManualStandingKey(n, prepared); err != nil {
			return err
		}
		h.app.retireClaudeVisibleDialog(n, prepared.dialogID)
	} else {
		// A plain native key continues a question exactly as handleKey does, so
		// the next question in the same dialog is still shown.
		if err := h.sendPreparedNativeKeys(n, prepared.keys); err != nil {
			return err
		}
		if !h.app.continueClaudeQuestionOnKey(n, prepared.dialogID) {
			h.app.retireClaudeVisibleDialog(n, prepared.dialogID)
		}
	}
	h.app.mu.Lock()
	prev := h.app.attn[n.ID]
	h.app.attn[n.ID] = ""
	delete(h.app.attnAt, n.ID)
	h.app.mu.Unlock()
	h.app.persistAttentionTransition(n, prev, "")
	return nil
}

func (h *claudeSessionHarness) deliverManualStandingKey(n *Node, prepared preparedClaudeAnswer) error {
	standingDeliveryMu.Lock()
	defer standingDeliveryMu.Unlock()
	bundle := h.app.claudeHookBundle(n)
	unlock, err := lockStandingFence(bundle)
	if err != nil {
		return errClaudeWorkerConflict
	}
	defer unlock()
	st, ok := readStandingQuestion(bundle, prepared.standingID)
	if !ok || st.Status != standingOutstanding || st.SentKey != "" || standingStructuredDecisionPending(bundle, st.ID) || (st.Manual && st.ManualEpoch != prepared.dialogID) {
		return errClaudeWorkerConflict
	}
	dlg := h.app.claudeVisibleDialog(n)
	if dlg.DialogID != prepared.dialogID {
		return errClaudeWorkerConflict
	}
	if err := h.validateStandingDialog(n, st, dlg); err != nil {
		return errClaudeWorkerConflict
	}
	if pause := standingManualAfterValidation; pause != nil {
		pause(n)
	}
	options := h.app.claudeDialogOptions(n, dlg)
	_, choices, block := matchStandingMenu(st.Questions, options)
	if block != "" {
		return errClaudeWorkerConflict
	}
	key := ""
	for _, choice := range choices {
		if reflect.DeepEqual(tmuxKeySequence(n, choice.Key), prepared.keys) {
			key = choice.Key
			break
		}
	}
	if key == "" {
		return errClaudeWorkerConflict
	}
	st.SentEpoch = prepared.dialogID
	st.SentKey = key
	st.Delivery = "unconfirmed"
	path, err := interactionChild(bundle, "standing", st.ID+".json")
	if err != nil || writeClaudePermFile(path, st) != nil {
		return fmt.Errorf("%w: could not persist no-replay fence", errInteractionIO)
	}
	if err := markInteractionExpired(bundle, st.ID); err != nil {
		return fmt.Errorf("%w: could not fence structured helper", errInteractionIO)
	}
	if err := h.app.server.Session(n.ID).SendKeys(prepared.keys...); err != nil {
		return fmt.Errorf("%w: %v", errInteractionIO, err)
	}
	if pause := standingNativeAfterSend; pause != nil {
		pause()
	}
	st.Delivery = "sent"
	if err := writeClaudePermFile(path, st); err != nil {
		return fmt.Errorf("%w: key was sent, but persisting the standing record failed", errInteractionIO)
	}
	h.app.retireClaudeVisibleDialog(n, prepared.dialogID)
	return nil
}

// sendPreparedNativeKeys rechecks structured ownership while holding the
// interaction fence, then sends. Publication takes the same fence, so an
// owner cannot appear between the check and the keystrokes.
func (h *claudeSessionHarness) sendPreparedNativeKeys(n *Node, keys []string) error {
	bundle := h.app.claudeHookBundle(n)
	if bundle != "" && bundleSupportsInteraction(bundle) {
		unlock, err := lockInteractionFence(bundle)
		if err != nil {
			return errClaudeWorkerConflict
		}
		defer unlock()
		if h.app.claudeInteractionBlocksNativeKey(n) {
			return errClaudeWorkerConflict
		}
	}
	return h.app.server.Session(n.ID).SendKeys(keys...)
}

func (h *claudeSessionHarness) State(context.Context) sessionworker.State {
	h.pollMu.Lock()
	defer h.pollMu.Unlock()
	if !h.ready {
		return sessionworker.State{Live: "exited"}
	}
	return h.snapshot
}

func (h *claudeSessionHarness) projectState() sessionworker.State {
	h.app.mu.Lock()
	n := h.app.byID[h.nodeID]
	if n == nil {
		h.app.mu.Unlock()
		return sessionworker.State{Live: "exited"}
	}
	copyNode := *n
	launch := sessionworker.LaunchRequest{
		NodeID: n.ID, Agent: n.Agent, Parent: n.Parent, Title: n.Title, Prompt: n.Prompt,
		Description: n.Description, Rationale: n.Rationale, LaneID: n.LaneID, ForkKind: n.ForkKind,
		Dir: n.Dir, Model: n.Model, Effort: n.Effort, Transport: n.Transport, SessionID: n.SessionID,
		Transcript: n.Transcript, Adopted: n.Adopted, AXScreenReader: n.AXScreenReader, CreatedAt: n.CreatedAt,
		HookID: h.app.claudeHookIDLocked(n.ID), HookGeneration: h.app.claudeGenerationLocked(n.ID),
	}
	state := sessionworker.State{
		Launch: &launch, SessionID: n.SessionID, Live: h.app.live[n.ID], Attention: h.app.attn[n.ID], LastError: h.app.claudeLaunchErr[n.ID],
		Transcript: n.Transcript, AXScreenReader: n.AXScreenReader, TurnDone: h.app.turnDone[n.ID],
		Delivery: h.app.sendState[n.ID], Supervision: string(h.app.claudeSupervisionOf(n)),
		HookID: h.app.claudeHookIDLocked(n.ID), HookGeneration: h.app.claudeGenerationLocked(n.ID),
	}
	aa := h.app.autoApproveViewOf(n)
	state.AutoApprove = sessionworker.AutoApprove{Supported: aa.Supported, Enabled: aa.Enabled, Phase: aa.Phase, Count: aa.Count, Error: aa.Error}
	h.app.mu.Unlock()
	// tmux is an external process. Never hold the application state lock while
	// waiting on it; a stalled socket must not block hooks or permission state.
	state.HasSession = h.app.server.Session(copyNode.ID).Alive()

	// Reuse the characterized Claude projection itself. The worker protocol is
	// typed, but its values are obtained from the same function the monolith
	// uses, avoiding a second implementation of delivery/attention semantics.
	overlay := map[string]any{}
	h.app.tmuxChatInto(overlay, &copyNode, h.app.segment(&copyNode))
	state.Live, _ = overlay["live"].(string)
	state.Attention, _ = overlay["attention"].(string)
	state.Delivery, _ = overlay["delivery"].(string)
	state.Supervision, _ = overlay["supervision"].(string)
	state.Pending, _ = overlay["pending"].(bool)
	state.Fallback, _ = overlay["fallback"].(bool)
	state.Source, _ = overlay["source"].(string)
	state.Reason, _ = overlay["reason"].(string)
	state.Watermark, _ = overlay["watermark"].(int64)
	state.Progress, _ = overlay["progress"].(int)
	state.PendingCalls, _ = overlay["pending_calls"].(int)
	state.WaitingOn, _ = overlay["waiting_on"].(string)
	state.ReplyReady, _ = overlay["reply_ready"].(bool)
	state.TurnInFlight, _ = overlay["turn_in_flight"].(bool)
	if message, ok := overlay["error"].(string); ok {
		state.LastError = message
	}
	if dialogID, _ := overlay["perm_dialog_id"].(string); dialogID != "" {
		opts, _ := overlay["perm_options"].([]PermOption)
		converted := make([]sessionworker.PermissionOption, len(opts))
		for i, option := range opts {
			converted[i] = sessionworker.PermissionOption{Key: option.Key, Name: option.Name, Kind: option.Kind}
		}
		state.Permission = &sessionworker.PendingPermission{
			RequestID: dialogID, Title: stringValue(overlay["perm_title"]), ToolKind: stringValue(overlay["perm_tool_kind"]),
			Reason: stringValue(overlay["perm_reason"]), Options: converted, Dialog: true, Manual: boolValue(overlay["perm_manual"]),
		}
		if view, ok := overlay["perm_question"].(*dialoghint.AXQuestionView); ok && view != nil {
			state.Permission.Question = workerPermissionQuestion(view)
		}
	}
	state.Compacting, _ = overlay["compacting"].(bool)
	state.CompactTrigger, _ = overlay["compact_trigger"].(string)
	state.ElicitationCount, _ = overlay["elicitation_count"].(int)
	views, _ := overlay["elicitations"].([]claudeElicitationView)
	for _, view := range views {
		state.Elicitations = append(state.Elicitations, sessionworker.Elicitation{Server: view.Server, Message: view.Message, Mode: view.Mode, URL: view.URL})
	}
	if interaction, ok := overlay["claude_interaction"].(sessionworker.InteractionView); ok {
		copied := interaction
		state.ClaudeInteraction = &copied
	}
	return state
}

// workerPermissionQuestion copies the description-only question view into the
// worker protocol's own type, so sessionworker never imports dialoghint. The
// JSON stays the same as the conversation API's perm_question.
func workerPermissionQuestion(view *dialoghint.AXQuestionView) *sessionworker.PermissionQuestion {
	out := &sessionworker.PermissionQuestion{
		Text:    view.Text,
		Headers: make([]sessionworker.PermissionQuestionHeader, 0, len(view.Headers)),
		Options: make([]sessionworker.PermissionQuestionOption, 0, len(view.Options)),
	}
	for _, h := range view.Headers {
		out.Headers = append(out.Headers, sessionworker.PermissionQuestionHeader{Name: h.Name, Answered: h.Answered})
	}
	for _, o := range view.Options {
		out.Options = append(out.Options, sessionworker.PermissionQuestionOption{Key: o.Key, Label: o.Label, Description: o.Description})
	}
	return out
}

func stringValue(value any) string {
	out, _ := value.(string)
	return out
}

func boolValue(value any) bool {
	out, _ := value.(bool)
	return out
}

func (h *claudeSessionHarness) Peek(_ context.Context, mode string) string {
	n := h.node()
	if n == nil {
		return "(session exited or unavailable)"
	}
	var out string
	var err error
	if mode == "visible" {
		out, err = h.app.server.Session(n.ID).CaptureVisible()
	} else {
		out, err = h.app.server.Session(n.ID).Capture()
	}
	if err != nil {
		return "(session exited or unavailable)\n\n" + err.Error()
	}
	return out
}

func (h *claudeSessionHarness) SetAutoApprove(_ context.Context, enabled bool) (sessionworker.AutoApprove, error) {
	defer h.refreshState()
	h.app.mu.Lock()
	n := h.app.byID[h.nodeID]
	live := h.app.live[h.nodeID]
	h.app.mu.Unlock()
	if n == nil {
		return sessionworker.AutoApprove{}, errClaudeWorkerConflict
	}
	view := h.app.setAutoApproveEnabled(h.nodeID, enabled, live, "", 0)
	return sessionworker.AutoApprove{Supported: view.Supported, Enabled: view.Enabled, Phase: view.Phase, Count: view.Count, Error: view.Error}, nil
}

func (h *claudeSessionHarness) RecordStartFailure(_ context.Context, message string) error {
	if message == "" {
		return nil
	}
	return h.AppendSessionEvent(context.Background(), sessionlog.Event{T: "error", Error: message})
}

func (h *claudeSessionHarness) AppendSessionEvent(_ context.Context, event sessionlog.Event) error {
	if h.memoryLog != nil {
		return (&sessionlog.Writer{Memory: h.memoryLog}).Append(event)
	}
	return (&sessionlog.Writer{Path: filepath.Join(h.app.sessionsDir, h.nodeID+".jsonl")}).Append(event)
}

func (h *claudeSessionHarness) ReadPrivateEvents(_ context.Context, after, limit int) ([]sessionlog.Event, int, bool, error) {
	if h.memoryLog == nil {
		return nil, after, true, errors.New("private history unavailable")
	}
	events, next, err := h.memoryLog.EventsAfter(after)
	if err != nil {
		return nil, after, true, err
	}
	if limit > 0 && len(events) > limit {
		events = events[:limit]
		next = after + len(events)
	}
	return events, next, next == len(h.memoryLog.Events()), nil
}

func (h *claudeSessionHarness) Stop(_ context.Context, terminateSession bool) error {
	n := h.node()
	var stopErr error
	h.stop.Do(func() {
		defer h.releasePrivateBufferBinding()
		h.pollMu.Lock()
		h.stopping = true
		laneStarted := h.laneStarted
		h.pollMu.Unlock()
		close(h.stopCh)
		if laneStarted {
			<-h.done
		}
		if n == nil {
			return
		}
		if !terminateSession {
			return
		}
		stopErr = h.app.closeOwned(n)
		if hookID := h.app.claudeHookID(n.ID); hookID != "" {
			h.app.archiveHookBundle(hookID)
		}
		if err := h.app.appendRecord(storeRecord{Type: "delete", ID: n.ID, Time: time.Now().UTC().Format(time.RFC3339)}); stopErr == nil {
			stopErr = err
		}
	})
	return stopErr
}

func (h *claudeSessionHarness) Conflict(err error) bool {
	return errors.Is(err, errClaudeWorkerConflict) || errors.Is(err, errClaudeTurnInFlight)
}
