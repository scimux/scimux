// mirror.go — the transcript mirror: projects what the tailer extracts from a
// tmux node's agent-CLI transcript (Claude session logs, adopted Codex
// rollouts) into the node's unified session log under <data>/sessions/. This
// is what makes every harness equal on disk: structured transports write the
// log directly as their primary history; tmux transports arrive at the same
// file, same schema, through this mirror. Readers (search, consolidation,
// sharing) never learn which transport produced a file.
//
// The mirror is write-only and transcript-driven — it ingests only from the
// tailer (never from handleSend), so prompts typed into an attached pane are
// captured identically to prompts sent through the web UI. Since phase 3 of
// the consolidation the mirror is also the chat's supply line: handleChat
// renders every transport from the session log (current segment = everything
// after the last source seam), so the log trails the transcript by at most
// one poll tick and the tailer serves only mechanics (needs-input,
// staleness, delivery confirmation).
package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/transcript"
)

// mirror is one node's projection state. All fields are owned by the poller
// goroutine: syncMirror is only called from poll (or warmStartup's one-shot
// poll), and a.mirrors[id] entries are created only on that path under a.mu.
// retireTranscript and removeNodeLocked deliberately delete map entries;
// nothing here needs a lock beyond the app-level map access.
type mirror struct {
	logw            *sessionlog.Writer
	private         bool
	privateBaseline bool // skip provider transcript content after a private worker restart
	// path is the transcript file the current source segment mirrors from;
	// mirrored counts the turns of that segment already in the log. Both are
	// recovered from the log itself on the first sync after a restart, so a
	// restart can never duplicate or drop turns.
	path     string
	mirrored int
	// mirroredTools counts tool stamps of the current source segment already
	// projected. Independent of the turn watermark so tool rows never inflate
	// the turn counter (V2-P2 / O6; same discipline as Phase-3 usage widen).
	mirroredTools int
	lastUsed      int64
	lastWin       int64
	// lastTurnID is the TurnID of the last emitted usage record. Together with
	// lastUsed/lastWin it forms the emission gate: occupancy change still
	// fires, and a new TurnID at the same occupancy also fires so Claude fare
	// does not drop consecutive turns with an identical Used snapshot
	// (Phase 7 bundled fix; ReadFare dedups by TurnID so extras are harmless).
	lastTurnID string
	// tsize is the transcript byte size mirrored so far — the restart fast
	// path's watermark. Recovered from the last "mark" record and re-persisted
	// as mirroring advances; a stat equal to it means "nothing new, skip".
	tsize int64
}

// syncMirror advances a tmux node's session log to match its transcript.
// Called once per poll tick; every step is incremental and cheap when nothing
// changed. Structured-transport nodes never reach this (poll continues before
// the tmux branch).
func (a *app) syncMirror(n *Node) {
	if a.sessionsDir == "" {
		return // no session store configured (bare test apps)
	}
	privatePolicy, policyErr := a.privateHistoryNode(n.ID)
	if policyErr != nil {
		return // uncertain ownership must never select durable transcript replay
	}
	if !privatePolicy && a.workers != nil && a.workers.manages(n.ID) {
		state := a.workers.State(n.ID)
		if state.Launch != nil && state.Launch.SaveHistory != nil && !*state.Launch.SaveHistory {
			privatePolicy = true
		}
	}
	a.mu.Lock()
	if a.mirrors == nil {
		a.mirrors = map[string]*mirror{}
	}
	m := a.mirrors[n.ID]
	if m == nil {
		m = &mirror{}
		a.mirrors[n.ID] = m
	}
	logPath := a.sessionLogPath(n.ID)
	ownedPrivate := m.private && m.logw != nil && m.logw.Memory != nil
	if !ownedPrivate && privatePolicy {
		if memory := sessionlog.BoundMemoryWriter(logPath); memory != nil {
			m.private = true
			m.logw = &sessionlog.Writer{Memory: memory}
		} else {
			m.private = true
			m.logw = nil
			a.mu.Unlock()
			return
		}
	}
	tpath := n.Transcript
	a.mu.Unlock()

	if tpath == "" {
		return // no transcript linked yet; nothing to mirror, create no log
	}

	// Recover the durable watermark before touching the transcript. The log is
	// the only persistent mirror state, and reading it here — our own compact
	// JSONL, not the agent's large transcript — is what lets an unchanged
	// transcript skip the far more expensive tailer parse on restart. Re-run
	// when the log path changes (a retitled node's slug moves the file).
	recovered := false
	if m.private {
		if m.logw == nil || m.logw.Memory == nil {
			return
		}
		if len(m.logw.Memory.Events()) == 0 {
			// This fixed-schema metadata event is always serializable into a
			// live Memory buffer, unlike disk writes which can fail for capacity.
			_ = m.logw.Append(sessionlog.NewMeta(n.ID, n.Agent, n.Model, n.Effort, n.Dir))
		}
		if m.privateBaseline {
			_ = a.initializePrivateMirrorBaseline(n, m, tpath)
			return
		}
	} else if m.logw == nil || m.logw.Path != logPath {
		recovered = true
		m.logw = &sessionlog.Writer{Path: logPath}
		st := replayMirrorState(logPath)
		m.path, m.mirrored, m.mirroredTools, m.lastUsed, m.lastWin, m.lastTurnID, m.tsize =
			st.path, st.mirrored, st.tools, st.used, st.win, st.turnID, st.size
		if !st.hasMeta {
			if err := m.logw.Append(sessionlog.NewMeta(n.ID, n.Agent, n.Model, n.Effort, n.Dir)); err != nil {
				m.logw = nil // retry next tick; don't advance state past a failed write
				return
			}
		}
	}

	// Fast path: transcripts are append-only, so a size still equal to the last
	// mirrored size means there is nothing new — one stat, no tailer, no parse.
	// This is the restart win: settled nodes (the common case) cost a stat each
	// instead of a full-file re-parse. A grown or shrunken file falls through to
	// the full parse below (correctness over the speed-up on change).
	forceRemirror := false
	fi, statErr := os.Stat(tpath)
	if statErr == nil && tpath == m.path && fi.Size() == m.tsize {
		// Usually unchanged bytes are the whole restart fast path. One narrow
		// exception is a parser widening: tailerFor's startup catch-up may now
		// recover a turn that the durable mirror watermark predates. Preserve
		// the old append-only segment and re-mirror the corrected view instead
		// of slicing it at the old positional count and shifting every turn.
		a.mu.Lock()
		caughtUp := a.tailers[n.ID]
		a.mu.Unlock()
		if caughtUp == nil || caughtUp.Path != tpath || caughtUp.TurnCount() == m.mirrored {
			return
		}
		forceRemirror = true
	} else if recovered && statErr == nil && tpath == m.path && m.tsize > 0 && fi.Size() > m.tsize {
		// The same widening, seen through a transcript that kept growing while
		// scimux restarted (a live chat across an upgrade). The full parse
		// below would slice the widened turn list at the old positional count,
		// duplicating a mirrored turn and still dropping the recovered one.
		// Count the bytes the watermark covers instead: more turns there than
		// were mirrored means the parser widened, so re-mirror. Fewer can only
		// be a stale mark after a failed append and stays incremental.
		if prior, ok := transcript.TurnsWithin(tpath, m.tsize); ok && prior > m.mirrored {
			forceRemirror = true
		}
	}

	tl := a.tailerFor(n)
	if tl == nil {
		return
	}
	turns := tl.Poll()
	tools := tl.ToolStamps() // locked snapshot; Poll already advanced Tools
	used, win := tl.Usage()
	bd := tl.UsageBreakdown()
	m.sync(a, n, tl.Path, turns, tools, used, win, bd, forceRemirror)
}

// initializePrivateMirrorBaseline records the provider transcript watermark
// before a recovered worker is exposed as ready. It never writes transcript
// content: only subsequent worker-owned events enter the private buffer.
func (a *app) initializePrivateMirrorBaseline(n *Node, m *mirror, tpath string) bool {
	tl := a.tailerFor(n)
	if tl == nil {
		return false
	}
	turns := tl.Poll()
	tools := tl.ToolStamps()
	used, win := tl.Usage()
	info, err := os.Stat(tpath)
	if err != nil {
		return false
	}
	m.path, m.tsize = tpath, info.Size()
	m.mirrored, m.mirroredTools = len(turns), len(tools)
	m.lastUsed, m.lastWin = used, win
	m.privateBaseline = false
	return true
}

// sync appends any new turns/tools/usage to the log and re-persists the
// transcript size watermark. The caller has already recovered durable state
// and confirmed the transcript changed (or is new). Fields are owned by the
// poller goroutine.
func (m *mirror) sync(a *app, n *Node, tpath string, turns []transcript.Turn, tools []transcript.ToolStamp, used, win int64, bd transcript.UsageBreakdown, forceRemirror bool) {
	if tpath == "" {
		return
	}
	// A different transcript file (first link, /clear rollover, corrected
	// adoption, relink) or a rebuilt one (rotation: the tailer reset and now
	// reports fewer turns than we mirrored) starts a new source segment.
	// Tools are also reset: a shorter tool list after rotation means the
	// tailer rewound, same signal as turns.
	if forceRemirror || tpath != m.path || len(turns) < m.mirrored || len(tools) < m.mirroredTools {
		sid := strings.TrimSuffix(filepath.Base(tpath), ".jsonl")
		if err := m.logw.Append(sessionlog.NewSource(tpath, sid)); err != nil {
			return
		}
		m.path, m.mirrored, m.mirroredTools, m.tsize = tpath, 0, 0, 0
	}
	for _, t := range turns[m.mirrored:] {
		// Role is "user"/"assistant" (transcript.ParseLine yields nothing
		// else), matching the log's record types; the transcript's own
		// timestamp rides along.
		if err := m.logw.Append(sessionlog.Event{T: t.Role, Text: t.Text, Time: t.Time, Prov: t.Prov}); err != nil {
			return // watermark stays; the failed turn is retried next tick
		}
		m.mirrored++
		// Markdown-mention scanning at turn-append time (upload-design.md,
		// "Ingestion Timing"). Tool rows are projected separately below —
		// rawInput is omitted from the mirror to keep the sensitivity surface
		// equal to today's chat-only mirror (file is still 0600).
		if a.assetHook != nil {
			if cands := asset.ScanMarkdown(t.Text); len(cands) > 0 {
				a.assetHook(n.ID, n.Dir, cands)
			}
		}
	}
	// V2-P2 / O6: project tool call+result stamps with CLI timestamps.
	// Does not advance m.mirrored (turn counter); replayMirrorState only
	// counts user/assistant for that watermark. P2 ride fold dedups so
	// extra tool records are harmless.
	for _, tool := range tools[m.mirroredTools:] {
		if tool.ID == "" {
			m.mirroredTools++
			continue
		}
		if err := m.logw.Append(sessionlog.Event{
			T:    "tool",
			Time: tool.Time,
			Tool: &sessionlog.ToolEvent{
				ID:     tool.ID,
				Title:  tool.Title,
				Status: tool.Status,
			},
		}); err != nil {
			return
		}
		m.mirroredTools++
	}
	// Emission gate: occupancy change (used/win) OR a new TurnID at the same
	// occupancy. Phase 3 only gated on occupancy, which dropped Claude turns
	// whose Used snapshot matched the previous turn; Phase 7 widens the gate
	// so fare is complete. ReadFare dedups by TurnID — extra emissions safe.
	if used > 0 && (used != m.lastUsed || win != m.lastWin || bd.TurnID != m.lastTurnID) {
		if err := m.logw.Append(sessionlog.Event{T: "usage", Usage: &sessionlog.UsageEvent{
			Used:                int(used),
			Size:                int(win),
			InputTokens:         int(bd.InputTokens),
			OutputTokens:        int(bd.OutputTokens),
			CachedReadTokens:    int(bd.CachedReadTokens),
			CacheCreationTokens: int(bd.CacheCreationTokens),
			TurnID:              bd.TurnID,
		}}); err != nil {
			return
		}
		m.lastUsed, m.lastWin, m.lastTurnID = used, win, bd.TurnID
	}
	// Persist the consumed transcript size so a restart can skip this file if it
	// has not grown. Only when it advances, so a settled node writes no marks;
	// stat again here (rather than trust the tailer offset) so the watermark is
	// exactly what the restart fast path compares against.
	if fi, err := os.Stat(tpath); err == nil && fi.Size() > m.tsize {
		if err := m.logw.Append(sessionlog.NewMark(fi.Size())); err != nil {
			return
		}
		m.tsize = fi.Size()
	}
}

// mirrorState is what replayMirrorState recovers from an existing log: the
// last source segment and how far mirroring got within it.
type mirrorState struct {
	hasMeta  bool
	path     string
	mirrored int
	tools    int // tool records in the current source segment
	used     int64
	win      int64
	turnID   string // last usage TurnID in the current segment (emission gate)
	size     int64  // transcript byte size at the last mark of the current segment
}

// replayMirrorState derives the mirror's resume point from the log file —
// the log is the only durable watermark, so restarts are idempotent by
// construction. A missing or unreadable file yields the zero state (fresh
// log, meta pending). Turn watermark counts only user/assistant — tool
// rows never inflate it (V2-P2).
func replayMirrorState(logPath string) mirrorState {
	var st mirrorState
	if _, err := os.Stat(logPath); err != nil {
		return st
	}
	for _, ev := range sessionlog.ReadEvents(logPath) {
		switch ev.T {
		case "meta":
			st.hasMeta = true
		case "source":
			if ev.Source != nil {
				// a new segment resets watermarks
				st.path, st.mirrored, st.tools, st.size = ev.Source.Path, 0, 0, 0
			}
		case "user", "assistant":
			st.mirrored++
		case "tool":
			st.tools++
		case "usage":
			if ev.Usage != nil {
				st.used, st.win = int64(ev.Usage.Used), int64(ev.Usage.Size)
				st.turnID = ev.Usage.TurnID
			}
		case "mark":
			if ev.Mark != nil {
				st.size = ev.Mark.Off
			}
		}
	}
	// A log that has meta but never a source (shouldn't occur for mirrored
	// nodes) resumes with no bound path; the next sync writes a source seam.
	return st
}
