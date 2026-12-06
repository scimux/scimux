package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/scimux/scimux/internal/acp"
	"github.com/scimux/scimux/internal/acp/codex"
	"github.com/scimux/scimux/internal/acp/muse"
	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/sessionworker"
)

// oneSessionHarness narrows the existing multi-node manager interface to the
// one node owned by a session-worker process. Harness policy and protocol state
// machines remain in their existing managers; only reconnect-stable lifecycle
// observations, such as the bounded completion latch, live at this boundary.
type oneSessionHarness struct {
	nodeID             string
	sessionLogPath     string
	manager            procManager
	stateMu            sync.Mutex
	afterLaunch        func(sessionworker.LaunchRequest, string)
	beforeState        func()
	logw               *sessionlog.Writer
	memoryLog          *sessionlog.Memory
	memoryUnbind       func()
	privateEvidence    string // raw action evidence stays inside the owning worker
	historyPolicyKnown bool
	saveHistory        bool
	launch             *sessionworker.LaunchRequest
	lastLive           string
	lastChg            time.Time
	turnDone           bool
}

func newOneSessionHarness(nodeID string, manager procManager) *oneSessionHarness {
	return &oneSessionHarness{nodeID: nodeID, manager: manager}
}

// newProductionSessionHarness constructs exactly one existing structured
// manager behind the per-chat boundary. It intentionally contains no new
// harness policy: ACP, Codex, and Muse keep their already-tested state
// machines and session-log writers; the worker only changes their lifetime
// and address.
func newProductionSessionHarness(config sessionWorkerConfig) (sessionworker.Harness, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	if config.Identity.Agent == "claude" {
		return newClaudeSessionHarness(config)
	}
	sessionsDir := filepath.Join(config.DataDir, "sessions")
	assetOwner := &app{
		sessionsDir:  sessionsDir,
		assetsDir:    filepath.Join(config.DataDir, "assets"),
		settingsPath: filepath.Join(config.DataDir, "settings.json"),
	}
	var manager procManager
	switch config.Identity.Agent {
	case "pi", "opencode", "grok", "cursor", "dsh", "vibe", "copilot":
		m := acpManager{acp.NewManager(sessionsDir)}
		m.SetAssetHook(assetOwner.ingestAssetHook)
		manager = m
		assetOwner.acp = m
	case "codex":
		m := codexManager{codex.NewManager(sessionsDir)}
		m.SetAssetHook(assetOwner.ingestAssetHook)
		manager = m
	case "muse":
		m := museManager{muse.NewManager(sessionsDir)}
		m.SetAssetHook(assetOwner.ingestAssetHook)
		manager = m
	default:
		return nil, fmt.Errorf("session worker: unsupported agent %q", config.Identity.Agent)
	}
	harness := newOneSessionHarness(config.NodeID, manager)
	harness.sessionLogPath = filepath.Join(sessionsDir, config.NodeID+".jsonl")
	harness.logw = &sessionlog.Writer{Path: harness.sessionLogPath}
	if config.Identity.Agent == "pi" {
		assetOwner.home, _ = os.UserHomeDir()
		node := &Node{ID: config.NodeID, Agent: "pi", Transport: "acp"}
		harness.afterLaunch = func(req sessionworker.LaunchRequest, sessionID string) {
			node.SessionID, node.Dir, node.Model, node.Effort = sessionID, req.Dir, req.Model, req.Effort
		}
		harness.beforeState = func() { assetOwner.syncPiFare(node) }
	}
	return harness, nil
}

func (h *oneSessionHarness) Launch(_ context.Context, req sessionworker.LaunchRequest) (string, error) {
	if req.NodeID != h.nodeID {
		return "", errors.New("session worker launch is for another node")
	}
	if h.historyPolicyKnown {
		if req.SaveHistory != nil && *req.SaveHistory != h.saveHistory {
			return "", errors.New("session worker: history policy is immutable for this worker")
		}
	} else {
		h.saveHistory = req.SaveHistory == nil || *req.SaveHistory
		h.historyPolicyKnown = true
	}
	if !h.saveHistory && h.memoryLog == nil {
		h.memoryLog = sessionlog.NewMemory()
	} else if h.saveHistory {
		h.memoryLog = nil
	}
	if owner, ok := h.manager.(interface{ SetMemoryLog(*sessionlog.Memory) }); ok {
		owner.SetMemoryLog(h.memoryLog)
	} else if h.memoryLog != nil {
		h.memoryLog = nil
		return "", errors.New("private history unsupported by session manager; refusing disk logging")
	}
	if h.memoryLog != nil {
		if owner, ok := h.manager.(interface{ SetAssetHook(asset.IngestFunc) }); ok {
			owner.SetAssetHook(nil)
		}
	}
	if h.memoryLog != nil {
		h.logw = &sessionlog.Writer{Path: h.sessionLogPath, Memory: h.memoryLog}
		if h.sessionLogPath != "" && h.memoryUnbind == nil {
			unbind, bindErr := sessionlog.BindMemoryWriter(h.sessionLogPath, h.memoryLog)
			if bindErr != nil {
				return "", fmt.Errorf("session worker: bind private history writer: %w", bindErr)
			}
			h.memoryUnbind = unbind
		}
	}
	sid, err := h.manager.Launch(h.nodeID, req.Agent, req.Dir, req.Model, req.Effort)
	if err == nil {
		h.stateMu.Lock()
		launch := req
		h.launch = &launch
		h.lastLive = h.manager.Live(h.nodeID)
		h.lastChg = time.Time{}
		h.turnDone = false
		h.stateMu.Unlock()
		if h.afterLaunch != nil {
			h.afterLaunch(req, sid)
		}
	}
	return sid, err
}

func (h *oneSessionHarness) Send(_ context.Context, text string) (sessionworker.Delivery, error) {
	err := h.manager.Send(h.nodeID, text)
	if err == nil {
		// Send acceptance is the mechanical start edge. Record it here even if
		// a very fast harness is quiet again before the next State request.
		h.stateMu.Lock()
		h.lastLive = "active"
		h.lastChg = time.Now()
		h.turnDone = false
		h.stateMu.Unlock()
	}
	return sessionworker.Delivery{Status: sessionworker.DeliveryAcknowledged}, err
}

func (h *oneSessionHarness) Clear(context.Context) (sessionworker.Delivery, error) {
	err := h.manager.Clear(h.nodeID)
	if err == nil {
		h.stateMu.Lock()
		h.lastLive = h.manager.Live(h.nodeID)
		h.lastChg = time.Time{}
		h.turnDone = false
		h.stateMu.Unlock()
	}
	return sessionworker.Delivery{Status: sessionworker.DeliveryAcknowledged}, err
}

func (h *oneSessionHarness) ResolveDelivery(context.Context) error { return nil }

func (h *oneSessionHarness) Interrupt(context.Context) (sessionworker.ActionEvidence, error) {
	return sessionworker.ActionEvidence{}, h.manager.Interrupt(h.nodeID)
}

func (h *oneSessionHarness) PreparePermission(_ context.Context, decision sessionworker.PermissionDecision) (sessionworker.PreparedPermission, error) {
	token, evidence, err := h.manager.PrepareResolve(h.nodeID, decision.RequestID, decision.Key)
	if err == nil && h.memoryLog != nil {
		h.stateMu.Lock()
		h.privateEvidence = evidence
		h.stateMu.Unlock()
		evidence = ""
	}
	return sessionworker.PreparedPermission{Token: token, Evidence: evidence}, err
}

func (h *oneSessionHarness) DeliverPermission(_ context.Context, token string) error {
	return h.manager.Deliver(h.nodeID, token)
}

func (h *oneSessionHarness) State(context.Context) sessionworker.State {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	if h.beforeState != nil {
		h.beforeState()
	}
	state := sessionworker.State{
		Launch:     h.launch,
		HasSession: h.manager.HasSession(h.nodeID),
		Live:       h.manager.Live(h.nodeID),
		Attention:  h.manager.Attention(h.nodeID),
		LastError:  h.manager.LastError(h.nodeID),
	}
	now := time.Now()
	state.TurnDone = structuredTurnDone(state.Live, state.Attention, h.lastLive, state.LastError, "", h.turnDone, h.lastChg, now)
	if state.Live == "active" {
		h.lastChg = now
	}
	h.lastLive, h.turnDone = state.Live, state.TurnDone
	if provider, ok := h.manager.(interface{ SessionID(string) string }); ok {
		state.SessionID = provider.SessionID(h.nodeID)
	}
	if pending, ok := h.manager.Pending(h.nodeID); ok {
		options := make([]sessionworker.PermissionOption, len(pending.Options))
		for i, option := range pending.Options {
			options[i] = sessionworker.PermissionOption{Key: option.Key, Name: option.Name, Kind: option.Kind}
		}
		state.Permission = &sessionworker.PendingPermission{
			RequestID: pending.RequestID, Title: pending.Title, ToolKind: pending.ToolKind,
			Reason: pending.Reason, Options: options,
		}
	}
	if incarnation, maxSequence, ok := h.manager.PermissionBoundary(h.nodeID); ok {
		state.PermissionBoundary = &sessionworker.PermissionBoundary{Incarnation: incarnation, MaxSequence: maxSequence}
	}
	if reporter, ok := h.manager.(museFingerprintReporter); ok {
		state.MuseSchemaMismatch = reporter.FingerprintMismatch(h.nodeID)
	}
	return state
}

func (h *oneSessionHarness) Peek(context.Context, string) string {
	return h.manager.Peek(h.nodeID)
}

// SetAutoApprove reports unsupported because structured auto-approval remains
// muxer policy: its incarnation/sequence
// fence is already transport-independent. Claude uses this operation because
// its hook rendezvous must be mutated by the process that owns that harness.
func (h *oneSessionHarness) SetAutoApprove(context.Context, bool) (sessionworker.AutoApprove, error) {
	return sessionworker.AutoApprove{Supported: false, Phase: "off"}, nil
}

func (h *oneSessionHarness) RecordStartFailure(_ context.Context, message string) error {
	return h.manager.RecordStartFailure(h.nodeID, errors.New(message))
}

func (h *oneSessionHarness) ReadPrivateEvents(_ context.Context, cursor, limit int, epoch uint64, end int) ([]sessionlog.Event, int, uint64, int, bool, error) {
	if h.memoryLog == nil {
		return nil, cursor, epoch, end, true, errors.New("private history is not enabled")
	}
	return h.memoryLog.EventsPage(cursor, limit, epoch, end)
}

func (h *oneSessionHarness) AppendSessionEvent(_ context.Context, event sessionlog.Event) error {
	if h.logw == nil {
		return errors.New("session worker: session log writer unavailable")
	}
	return h.logw.Append(event)
}

func (h *oneSessionHarness) Stop(context.Context, bool) error {
	err := h.manager.Kill(h.nodeID)
	if err == nil && h.memoryUnbind != nil {
		h.memoryUnbind()
		h.memoryUnbind = nil
	}
	return err
}

func (h *oneSessionHarness) Conflict(err error) bool { return h.manager.Conflict(err) }
