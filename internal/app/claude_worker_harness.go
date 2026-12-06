package app

import (
	"context"
	"encoding/json"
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
		if h.memoryLog != nil {
			if hookID := h.app.claudeHookID(h.nodeID); hookID != "" {
				if err := h.app.configureClaudeHookHistoryPolicy(h.nodeID, hookID); err != nil {
					return "", err
				}
			}
			// Establish the recovered transcript watermark synchronously before
			// the worker reports ready. Otherwise an immediate new turn can be
			// mistaken for old provider history by the first poll lane.
			if existing.Transcript != "" {
				h.app.syncMirror(existing)
			}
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
	endPrivateLaunch := func() {}
	if h.memoryLog != nil {
		endPrivateLaunch = beginPrivateClaudeLaunch(h.app, n.ID)
	}
	status, launchErr := h.app.launchNode(n, nil)
	endPrivateLaunch()
	if launchErr != nil {
		return "", fmt.Errorf("claude session worker: launch (%d): %w", status, launchErr)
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
		if err := (&sessionlog.Writer{Memory: h.memoryLog}).Append(event); err != nil {
			return err
		}
		return nil
	}
	return (&sessionlog.Writer{Path: filepath.Join(h.app.sessionsDir, h.nodeID+".jsonl")}).Append(event)
}

func validClaudeHookPayloadKind(kind string) bool {
	switch kind {
	case "permission-request", "permission-answer", "asked-notice", "interaction-request", "interaction-answer", "interaction-recorded", "standing-question", "notification", "elicitation":
		return true
	default:
		return false
	}
}

func claudeHookPayloadKey(kind, id string) string { return kind + "\x00" + id }

func (h *claudeSessionHarness) hookBundlePath() string {
	if h == nil || h.app == nil || h.nodeID == "" {
		return ""
	}
	h.app.mu.Lock()
	hookID := h.app.claudeHooks[h.nodeID]
	if hookID == "" {
		hookID = h.app.pendingClaudeHooks[h.nodeID]
	}
	h.app.mu.Unlock()
	if !safePathComponent(hookID) {
		return ""
	}
	return filepath.Join(h.app.claudeHooksDir(), hookID)
}

type claudeHookPayloadRAM struct {
	mu     sync.RWMutex
	values map[string][]byte
	bytes  int
}

const claudeHookPayloadMaxBytes = 8 << 20
const claudeHookPayloadMaxItems = 1024

type privateClaudeLaunchKey struct {
	owner *app
	node  string
}

var privateClaudeLaunches sync.Map

func beginPrivateClaudeLaunch(owner *app, nodeID string) func() {
	key := privateClaudeLaunchKey{owner: owner, node: nodeID}
	privateClaudeLaunches.Store(key, struct{}{})
	return func() { privateClaudeLaunches.Delete(key) }
}

func (a *app) configureClaudeHookHistoryPolicy(nodeID, hookID string) error {
	if nodeID == "" || !safePathComponent(hookID) {
		return errors.New("private history: invalid Claude hook owner")
	}
	_, launchingPrivate := privateClaudeLaunches.Load(privateClaudeLaunchKey{owner: a, node: nodeID})
	private := launchingPrivate
	if !private {
		var err error
		private, err = a.privateHistoryNode(nodeID)
		if err != nil {
			return fmt.Errorf("private history: hook policy unavailable: %w", err)
		}
	}
	if !private {
		return nil
	}
	bundle := filepath.Join(a.claudeHooksDir(), hookID)
	marker := filepath.Join(bundle, "private-history")
	if info, err := os.Lstat(marker); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 0 {
			return errors.New("private history: Claude hook policy marker is not an empty owner-only file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		markerFile, createErr := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if createErr != nil {
			return createErr
		}
		if createErr = markerFile.Chmod(0o600); createErr == nil {
			createErr = markerFile.Close()
		} else {
			_ = markerFile.Close()
		}
		if createErr != nil {
			return createErr
		}
	}
	caps, ok := readClaudeHookCapabilities(bundle)
	if !ok || caps.Exec == "" {
		return errors.New("private history: Claude hook capability record unavailable")
	}
	caps.PrivateHistory, caps.NodeID, caps.DataDir = true, nodeID, filepath.Dir(a.sessionsDir)
	if memory := sessionlog.BoundMemoryWriter(a.sessionLogPath(nodeID)); memory != nil {
		bundlePath := filepath.Clean(bundle)
		memory.SetClearHook(func() { clearPrivateClaudePayloads(bundlePath) })
	}
	payload, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(bundle, ".capabilities-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(payload)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(bundle, "capabilities.json"))
}

func privateClaudeHookPolicy(bundle string) (claudeHookCapabilities, bool, error) {
	marker := filepath.Join(bundle, "private-history")
	private := false
	if info, err := os.Lstat(marker); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 0 {
			return claudeHookCapabilities{}, true, errors.New("private Claude hook policy marker is invalid")
		}
		private = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return claudeHookCapabilities{}, true, err
	}
	caps, ok := readClaudeHookCapabilities(bundle)
	if !ok {
		if private {
			return claudeHookCapabilities{}, true, errors.New("private Claude hook capability record unavailable")
		}
		return claudeHookCapabilities{}, false, nil
	}
	private = private || caps.PrivateHistory
	if !private {
		return caps, false, nil
	}
	if caps.NodeID == "" || caps.DataDir == "" || !safePathComponent(caps.NodeID) {
		return caps, true, errors.New("private Claude hook owner metadata unavailable")
	}
	return caps, true, nil
}

func privateClaudeHookClient(bundle string) (*sessionworker.Client, bool, error) {
	caps, private, err := privateClaudeHookPolicy(bundle)
	if err != nil || !private {
		return nil, private, err
	}
	locator, err := sessionworker.Discover(caps.DataDir, caps.NodeID)
	if err != nil {
		return nil, true, fmt.Errorf("private Claude hook worker unavailable: %w", err)
	}
	client, err := sessionworker.NewClient(locator.Link)
	if err != nil {
		return nil, true, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	hello, err := client.Hello(ctx)
	if err != nil {
		_ = client.Close()
		return nil, true, err
	}
	have := map[string]bool{}
	for _, capability := range hello.Capabilities {
		have[capability] = true
	}
	if !have[sessionworker.CapabilityPrivateHistoryV1] || !have[sessionworker.CapabilityClaudeHookMemoryV1] {
		_ = client.Close()
		return nil, true, errors.New("private Claude hook relay unsupported by owner")
	}
	return client, true, nil
}

func privateClaudeHookPut(bundle, kind, id string, payload []byte) (bool, error) {
	_, private, policyErr := privateClaudeHookPolicy(bundle)
	if policyErr != nil || !private {
		return private, policyErr
	}
	if ram := claudeHookPayloadRAMFor(bundle, false); ram != nil {
		return true, privateClaudePayloadPutLocal(bundle, kind, id, payload)
	}
	client, private, err := privateClaudeHookClient(bundle)
	if err != nil || !private {
		return private, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return true, client.PutClaudeHookPayload(ctx, kind, id, json.RawMessage(payload))
}

func privateClaudeHookRead(bundle, kind, id string) (bool, []byte, bool, error) {
	_, private, policyErr := privateClaudeHookPolicy(bundle)
	if policyErr != nil || !private {
		return private, nil, false, policyErr
	}
	if ram := claudeHookPayloadRAMFor(bundle, false); ram != nil {
		payload, found := privateClaudePayloadReadLocal(bundle, kind, id)
		return true, payload, found, nil
	}
	client, private, err := privateClaudeHookClient(bundle)
	if err != nil || !private {
		return private, nil, false, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	payload, found, err := client.ClaudeHookPayload(ctx, kind, id)
	return true, payload, found, err
}

func privateClaudeHookDelete(bundle, kind, id string) (bool, error) {
	_, private, policyErr := privateClaudeHookPolicy(bundle)
	if policyErr != nil || !private {
		return private, policyErr
	}
	if ram := claudeHookPayloadRAMFor(bundle, false); ram != nil {
		privateClaudePayloadDeleteLocal(bundle, kind, id)
		return true, nil
	}
	client, private, err := privateClaudeHookClient(bundle)
	if err != nil || !private {
		return private, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return true, client.DeleteClaudeHookPayload(ctx, kind, id)
}

/*
	if !private {
		return false, nil
	}
*/

var claudeHookPayloadRAMs sync.Map // canonical bundle path -> *claudeHookPayloadRAM

func claudeHookPayloadRAMFor(bundle string, create bool) *claudeHookPayloadRAM {
	if bundle == "" {
		return nil
	}
	bundle = filepath.Clean(bundle)
	if value, ok := claudeHookPayloadRAMs.Load(bundle); ok {
		return value.(*claudeHookPayloadRAM)
	}
	if !create {
		return nil
	}
	ram := &claudeHookPayloadRAM{values: make(map[string][]byte)}
	actual, _ := claudeHookPayloadRAMs.LoadOrStore(bundle, ram)
	return actual.(*claudeHookPayloadRAM)
}

func privateClaudePayloadPutLocal(bundle, kind, id string, payload []byte) error {
	if !validClaudeHookPayloadKind(kind) || !safePathComponent(id) || len(payload) == 0 || len(payload) > 1<<20 || !json.Valid(payload) {
		return fmt.Errorf("invalid private Claude hook payload (kind=%q safe_id=%t bytes=%d valid_json=%t)", kind, safePathComponent(id), len(payload), json.Valid(payload))
	}
	ram := claudeHookPayloadRAMFor(bundle, true)
	ram.mu.Lock()
	key := claudeHookPayloadKey(kind, id)
	old := len(ram.values[key])
	if (old == 0 && len(ram.values) >= claudeHookPayloadMaxItems) || ram.bytes-old+len(payload) > claudeHookPayloadMaxBytes {
		ram.mu.Unlock()
		return errors.New("private Claude hook memory limit exceeded")
	}
	ram.values[key] = append([]byte(nil), payload...)
	ram.bytes = ram.bytes - old + len(payload)
	ram.mu.Unlock()
	return nil
}

func privateClaudePayloadDeleteLocal(bundle, kind, id string) {
	if !validClaudeHookPayloadKind(kind) || !safePathComponent(id) {
		return
	}
	if ram := claudeHookPayloadRAMFor(bundle, false); ram != nil {
		ram.mu.Lock()
		key := claudeHookPayloadKey(kind, id)
		ram.bytes -= len(ram.values[key])
		delete(ram.values, key)
		ram.mu.Unlock()
	}
}

func privateClaudePayloadReadLocal(bundle, kind, id string) ([]byte, bool) {
	if !validClaudeHookPayloadKind(kind) || !safePathComponent(id) {
		return nil, false
	}
	ram := claudeHookPayloadRAMFor(bundle, false)
	if ram == nil {
		return nil, false
	}
	ram.mu.RLock()
	payload, ok := ram.values[claudeHookPayloadKey(kind, id)]
	ram.mu.RUnlock()
	return append([]byte(nil), payload...), ok
}

func clearPrivateClaudePayloads(bundle string) {
	if ram := claudeHookPayloadRAMFor(bundle, false); ram != nil {
		ram.mu.Lock()
		ram.values = make(map[string][]byte)
		ram.bytes = 0
		ram.mu.Unlock()
	}
}

func (h *claudeSessionHarness) PutClaudeHookPayload(_ context.Context, kind, id string, payload json.RawMessage) error {
	if h.memoryLog == nil {
		return errors.New("private Claude hook memory unavailable")
	}
	bundle := h.hookBundlePath()
	if bundle == "" {
		return errors.New("private Claude hook owner unavailable")
	}
	return privateClaudePayloadPutLocal(bundle, kind, id, payload)
}

func (h *claudeSessionHarness) ReadClaudeHookPayload(_ context.Context, kind, id string) (json.RawMessage, bool, error) {
	if h.memoryLog == nil {
		return nil, false, errors.New("private Claude hook memory unavailable")
	}
	if !validClaudeHookPayloadKind(kind) || !safePathComponent(id) {
		return nil, false, errors.New("invalid private Claude hook payload identity")
	}
	bundle := h.hookBundlePath()
	if bundle == "" {
		return nil, false, errors.New("private Claude hook owner unavailable")
	}
	payload, ok := privateClaudePayloadReadLocal(bundle, kind, id)
	return json.RawMessage(payload), ok, nil
}

func (h *claudeSessionHarness) DeleteClaudeHookPayload(_ context.Context, kind, id string) error {
	if h.memoryLog == nil {
		return errors.New("private Claude hook memory unavailable")
	}
	bundle := h.hookBundlePath()
	if bundle == "" {
		return errors.New("private Claude hook owner unavailable")
	}
	privateClaudePayloadDeleteLocal(bundle, kind, id)
	return nil
}

func (h *claudeSessionHarness) ReadPrivateEvents(_ context.Context, after, limit int, epoch uint64, end int) ([]sessionlog.Event, int, uint64, int, bool, error) {
	if h.memoryLog == nil {
		return nil, after, epoch, end, true, errors.New("private history unavailable")
	}
	return h.memoryLog.EventsPage(after, limit, epoch, end)
}

func (h *claudeSessionHarness) Stop(_ context.Context, terminateSession bool) error {
	n := h.node()
	var stopErr error
	h.stop.Do(func() {
		defer h.releasePrivateBufferBinding()
		defer func() {
			claudeHookPayloadRAMs.Delete(h.hookBundlePath())
		}()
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
