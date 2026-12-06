# Claude Code: the hook-owned agent

## Save chat history

The immutable Genie choice is selected before the Claude worker starts or
recovers a pane. When disabled, the worker's session events and typed
permission, interaction, standing-question, notification and elicitation
payloads stay in worker memory; hook files may retain only content-free control
envelopes and ownership/fence metadata. They must never contain the private
question, answer, tool input, notification body or URL. Optional authenticated
hook-to-worker capability failure is fail-closed. Existing classifiers,
ownership fences and the validated clear seam remain authoritative; successful
clear retires the private buffer, while refused clear preserves it. Worker exit
loses the scimux buffer and recovery must not replay native provider history.
Native provider records and explicit note/file saves are outside this choice.
An older binary that ignores the flag is not a privacy guarantee.

Part of the scimux invariant set (`AGENTS.md`), split out because it binds
only once you are inside the code it governs. **Read this before editing
`internal/app/claude_*.go`, the hook helper commands, `capabilities.json`
handling, or anything that launches, binds or retires a Claude pane.** Nearly
every rule here was written after a live failure, so a rule that looks like an
accident is the one most likely to be load-bearing: check here before
"fixing" it.

Claude is the one agent scimux drives through official hooks instead of
supervision heuristics, so it has its own rules. All of this applies to a
*scimux-owned* Claude node; Codex, Muse, and the ACP harnesses (pi, opencode,
grok, cursor, dsh, vibe, and copilot) keep their structured-transport behavior.

## A transcript is bound only by that node's own SessionStart hook

Every
launch mints a fresh hook bundle under `~/.scimux/claude-hooks/<hex-id>/`
(`settings.json` 0600, subdirectories 0700) and passes it as `--settings`;
that file registers scimux itself as the `SessionStart` command, so the hook
firing *is* both the process→transcript ownership proof and the
startup/hook-health acknowledgement. When attachment staging is configured,
the same file also grants the node's staging dir through
`permissions.additionalDirectories`. The undocumented transcript
`bridge_status` record is not a readiness condition.
- Flags: `--session-id` seeds the first transcript, `--continue` is
  forbidden, and `--settings` must precede `--remote-control` (an
  optional-value flag that would otherwise swallow it). Owned launches also
  set `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1`, pass `--ax-screen-reader`, and
  pass **no** `--add-dir`: Claude 2.1.328+ asks a per-session trust question
  before the session starts for every untrusted `--add-dir` folder, while
  command-line settings grants apply without it, so the attachment staging
  dir is granted through the bundle settings instead. The staging dir only
  ever holds flat `<random-token>-<basename>` uploads
  (`storeAttachmentSized`), so the grant cannot load project configuration
  from it. The working directory (`n.Dir`) is never passed as an added
  directory, and scimux never edits undocumented trust-state files. An exact
  pre-session workspace-trust dialog is instead surfaced as an audited
  `y`/`n` web decision; generic lettered menus remain inert.
  Throwaway usage and model-probe sessions set the same narrow suppression:
  no Claude process scimux starts may surface the survey. The bundle settings
  also carry `skillOverrides: {"auto-mode-setup": "off"}`: the "Teach auto
  mode about your environment?" offer is a numbered end-of-turn dialog that
  would take the next delivered prompt as a menu answer. Claude deep-merges
  this object with the user's own `skillOverrides`, so it masks nothing else;
  `/auto-mode-setup` stays available in an unsupervised `claude`, and its
  `~/.claude/settings.json` result applies to owned panes. Probes need no
  entry: they never run in auto mode.
- Only Claude's default `~/.claude` state root is supported;
  `CLAUDE_CONFIG_DIR` is deliberately not evaluated, and transcript-path
  validation stays anchored under `~/.claude/projects` unless that scope
  decision is explicitly revisited.
- Bindings are per-node and generation-numbered (`claude-binding` records,
  replayed *after* ordinary node records so a later title edit cannot wipe
  one); retired paths and session ids become `deadTranscripts` tombstones
  that can never be rebound for that node. Sources `startup`, `clear`, `compact` and `resume`
  are accepted and never become inspect attention; `fork` is rejected. A
  valid changed session/path is rebound under the full
  path-claim/tombstone/persistence/seam rules — never left silently on the
  old transcript. A rebind that fails before the binding record is durable
  keeps the previous binding in memory and in replay, and surfaces an inline
  error rather than inspect. Once that record is durable and the node names
  the new session, the commit stands and the old path stays tombstoned. If
  the helper fence cannot be published, sending stays blocked with that fence
  failure. The worker republishes the fence, and the same SessionStart
  finishes retirement. That failure is not reported as if the previous
  transcript were still attached.
- Capability is **fail-closed**: no complete current bundle means
  `claude_unsupported` with an inline explanation — never inspect/fallback
  supervision, never an owner guessed from the pane cmdline. Adopted,
  incomplete, legacy and moved-binary bundles are unsupported.
  `capabilities.json` proves the layout from disk and records the `exec`
  path `settings.json` baked; a fresh bundle reports `claude_starting` and
  becomes authoritative only after that process's valid SessionStart.
- Two consequences to know before "fixing" a bug report: delivery timing is
  never transcript-ownership evidence — Claude may hold a paste behind a
  local modal and append it to the same transcript later, so only a validated
  successor SessionStart may replace a binding — and because `settings.json`
  bakes `os.Executable()`, a pane that outlives a *move* of the binary keeps a
  settings file pointing nowhere, so its next `/clear` silently fails to bind
  (rebuilding in place is harmless). A just-created successor may also hold
  only meta records; "no recognized content yet" is never staleness
  (`maybeRelinkTranscript`).
- **`/clear` is refused while a turn is in flight**, with the same
  `errClaudeTurnInFlight` 409 every other Claude send gets. Claude Code
  absorbs a mid-turn paste into the running turn — its own transcript names
  this, `absorbed_mid_turn` — and an absorbed *slash command* evaporates
  leaving no record at all, while the paste still reports delivered. The
  fence reads the accepted-turn nonce and must never *claim* one: a page turn
  is not a turn, and `beginClaudeAcceptedTurn` mints and persists a nonce.
  Pane liveness is deliberately not the predicate either — approval dialogs
  are mechanically quiet and a `/clear` at one is legitimate.
- **A Claude page turn is authored by the hook, never by the send.**
  Delivering `/clear` proves only that a paste was accepted, and retirement
  is irreversible — it tombstones the transcript path and session id for
  good, so a page turn taken on the delivery report alone strands a live
  session's mirror for the rest of its life; a live session was stranded this
  way. So the send does nothing but note the time
  (`noteClaudeClearSent`), and the whole page turn — retire the old link,
  tombstone it transactionally with the successor binding, append the
  path-less seam — belongs to `commitClaudeBinding` under `SessionStart
  source:"clear"`, which already did exactly that for a `/clear` typed
  straight into the pane. Nothing else needs to be durable: the hook event
  lands in the bundle inbox, so a restart mid-wait loses only the notice.
  That notice is the other half — a `/clear` that never turns a page must not
  be silent, so `reconcileClaudeClear` gives up after `claudeDeliveryGiveUp`
  and says so inline. **Never retry `/clear`**: a retry that races a
  late-arriving rollover pages twice and throws away a turn the user has
  already spent.

## The first prompt is gated on the hook, not on the transcript file

It is
pasted exactly once, only after a valid SessionStart, and its pale bubble
goes solid only when the matching transcript user turn confirms delivery.
The acknowledgement is deliberately the **hook arriving**, not the file
existing: the CLI creates that file lazily, so an idle launch has none for
SessionStart to name and the first prompt is what brings it into being —
gating the paste on the file is a deadlock. A SessionStart failing *only* on
the missing file therefore releases the paste gate (`claudeStartPending`,
fenced by session id) and nothing else; do not re-tighten it. The send gate stays held so no later prompt overtakes the
first.

The one exception is a Genie warm launch (GN-1, `LaunchRequest.Warm`): it
carries no first prompt, so it pastes nothing, latches no submit gate and runs
no initial delivery. The first Genie question is the first paste, and it waits
for SessionStart (the send is refused until the session is strict). A Genie
session never sends a prompt on its own; only a question the user sent with
Enter reaches it. Its workspace trust is answered only through the existing
dialog key (`y` on the live `workspace-trust:<sid>` epoch, GN-2): scimux never
writes Claude's trust file.

## Delivery confirmation has two clocks

, because SessionStart attests the
*launch* while only the transcript attests that the prompt *arrived*.
`claudeDeliveryTimeout` (15 s) ends only the synchronous wait and expiry
there is neutral — no error, no draft restore, bubble stands, send gate
held, poller releases it when the mirrored turn appears. It becomes an
inline error, draft restored, only at `claudeDeliveryGiveUp` (180 s); that
outer bound must stay reachable, because a paste swallowed by a startup,
trust, login or rate-limit dialog never reaches Claude's prompt and patience
without a floor is a silent hang. The neutral window is projected as its own
`delivery: "delivering"`, never the ordinary `unconfirmed` — which offers a
resume button and claims the send is unconfirmed, a lie while SessionStart
has arrived; for the same reason the pending note names delivery rather than
SessionStart. SessionStart timeout and paste failure are inline errors that
restore the prompt as the node's draft and never retry. An exact
workspace-trust dialog is the exception: it raises `attention:"dialog"`
immediately, so the user can answer through the ordinary audited remote-key
route, and extends the SessionStart wait to `claudeDeliveryGiveUp`; expiry
then becomes the inline error. A generic lettered startup dialog is **not**
diagnosed as workspace trust and retains the ordinary short timeout.

## An approval is answered through the hook, never through the pane

The
bundle registers `PermissionRequest` (`__claude-permission-hook`) and
`Stop`/`StopFailure` (`__claude-stop-hook`) beside SessionStart.
`PreToolUse` is deliberately never registered (it fires for every tool call,
decision needed or not); `SubagentStop` likewise never.
- The hook is registered on every owned launch but *authorizes* nothing
  until a lease is armed: with no `perm/lease` marker it prints nothing and
  exits 0, so Claude falls through to its own dialog as if no hook existed.
  It is not silent, though — see the escalation notice.
- Claude offers the hook **no menu and no `tool_use_id`**, so the rendezvous
  is keyed by a hook-minted nonce (one blocked helper = one request = one
  answer), and "allow once" is an *omission*: emit `{"behavior":"allow"}`
  and never `updatedPermissions`, the only member that would persist a rule.
- Ordering that must not be inverted: arm flips in-memory state *then*
  writes the marker; disarm removes the marker *then* clears state, so a
  stale marker can only cost a tool call the helper's deadline, never
  authorize one; and a request is claimed by rename before it is audited,
  audited before it is answered. The marker is published only in the `armed`
  phase — Claude's substitute for the structured transports' enable cutoff,
  since a call that asked before the marker existed left no request to
  answer.
- A lease latches the first `prompt_id` it answers and declines requests
  from another turn (prompt_id is the CLI's own turn identity, shared by a
  parent and its subagent, so the fence holds even when the mechanical turn
  edge is missed). It lives on the lease, not the node, so a fresh lease is
  a fresh fence with no clearing step to forget.
- The two deadlines are deliberately different numbers: the helper waits
  `permHookDeadline` (5 s, generous — a loaded host runs the lane late), the
  app stops answering at the strictly shorter `permAnswerWindow`, because an
  answer written at the helper's last instant would be audited as an
  approval nobody read. A decline that failed *only* on that clock is
  reported; a policy decline stays silent, or every plan-mode call would cry
  wolf.

## Auto-approve is one turn, for every agent

Same label everywhere
("Auto-approve this turn"); it disarms at turn completion, stop/interrupt,
un-toggling, `/clear`, `/exit`, and the hard resets nobody chooses (process
or session loss, node delete, restart — the lease is never persisted).
Enabling *during* a Claude approval dialog still arms the current turn:
those dialogs are mechanically quiet, so `live=="active"` is the wrong
predicate — owing, an unresolved call, or a standing escalation notice means
the turn is still open.
- Claude's turn-completion edge is the official `Stop` hook, not pane
  quietness and not the next accepted prompt. A Stop notice settles a lease
  only if its lease id is still armed, it is inside its TTL, `session_id`
  matches, and its turn nonce matches the current or closing accepted turn —
  a late Stop from turn N must not revoke, clear or tombstone turn N+1.
  Codex/ACP keep their protocol settle. `capabilities.json` carries
  `"stop"`, so a pre-Stop launch is visible on disk and still auto-approves
  through the transcript fallback. `stop_hook_active` writes nothing — that
  turn is still running.
- Failure keeps authority: quarantine on session mismatch or TTL leaves the
  lease **armed**. The turn nonce is published durably before Enter and
  publication failure refuses the send; a second turn is refused until the
  prior matching Stop drained, so a delayed helper cannot relabel turn N as
  N+1. The poller republishes the arm marker only below half of
  `claudeLeaseTTL` (30 min), so Stop still sees it on a long turn without an
  fsync every tick.
- A read-only lease (a Genie without Auto-approve, GN-6) answers only the
  `read` and `search` kinds: Claude's Read, Glob and Grep, and a structured
  request whose ToolKind is `read` or `search`. Anything else (a write, a
  command, an unknown kind) stays with the human. A Genie with Auto-approve on
  holds the full lease, primed once per question.
- An auto-approve failure (deadline, policy, competing hook, upstream
  ask/deny) is an inline error only: while the lease covers a visible dialog
  scimux publishes no map/card attention and does not open the terminal. A
  dialog the read-only lease does not cover is attention like any unarmed
  dialog, with no lease error recorded. An unread
  Error on the lease is dropped at the boundary, as for every agent — the
  session-log audit still has it. Disabling auto-approve reevaluates a
  still-current dialog epoch and only then publishes attention.
- AskUserQuestion, ExitPlanMode, plan choices, deny rules and unknown modes
  are **never** auto-answered. A human reply to the first two is a different
  path, described below. It does not arm, count, or satisfy the lease.

## Structured question and plan replies stay on PermissionRequest

`PreToolUse` stays unregistered. Every new hook bundle advertises manual
interaction without a feature flag. An already launched chat follows its
original bundle and executable. Old bundles are not rewritten.

On a capable bundle, `AskUserQuestion` and `ExitPlanMode` take a narrow
`PermissionRequest` branch before ordinary auto-approval. Every other tool,
and every legacy bundle without interaction support, keeps the existing helper behavior,
including the empty `{"behavior":"allow"}` stdout. That empty allow is not a
human answer: it omits `updatedInput`. A human answer may send `updatedInput`
only to preserve the hook's original tool input and append `answers`. Plan
approval may also attach one server-built, session-scoped `setMode` of
`default` or `acceptEdits` when the human selected that mode. `restore`
changes nothing and must not be described as manual review. The browser
cannot supply `updatedPermissions`. No persistent allow rule is emitted, and
`bypassPermissions` is not offered.

Discussion and a request to revise the plan use `decision.behavior: deny`,
`interrupt: false`, and the human's non-empty feedback, with application
context kept separate from that feedback. Cancellation uses deny with
`interrupt: true`. `continue: false` alone is not a cancellation. Stop and
`PostToolUseFailure` are not guaranteed after that cancellation. An emitted
cancel settles on the first poller tick where the node's pane is quiet and
the cancel's accepted turn is still current or closing. Settlement does not
wait for transcript evidence and needs neither a transcript path nor a
tailer. It never settles on an active tick, even when the transcript already
shows an interruption notice. Settlement has the same effects as Interrupt:
it retracts the lease, clears auto-approve and attention, tombstones the
session's asked notices, clears the visible-dialog epoch, marks the turn
closed, clears elicitations, drops the notify inbox, closes the accepted-turn
token, clears the dialog note, and writes the interrupted marker. Closing
the accepted-turn token lets a new send begin. The quiet pane is a heuristic
snapshot, not proof that Claude consumed the reply. A static modal can look
quiet before Claude reads the emitted reply, so a new send can begin in that
window. A cancel for turn N never closes turn N+1.

A REST `202` means the worker durably recorded the human's intent. It does not
mean Claude consumed the reply. That first audit row makes no delivery claim.
If revalidation or answer publication fails after the audit append, the worker
appends a correlated outcome with source `application` after releasing the fence.
Its `outcome` contains only delivery status and fixed context, never repeated
human content or raw errors. Chat labels this row Application. The statuses are:
known stale/expired rejection is `not_delivered`; I/O failure leaves delivery
`unconfirmed`, since an I/O error cannot prove withdrawal or non-consumption.
The original row is never rewritten. No answer is published when
the initial audit fails. Failure to append the outcome is itself an audit error.
A killed helper or a short stdout write leaves delivery unconfirmed, and an
uncertain reply is not replayed into a new helper or turn. No hook is registered
to confirm consumption: `emitted` attests only a complete stdout write.

Before publishing a request, the helper locks its request-specific waiter file
and holds that lock through stdout. The kernel releases the lock when the helper
exits, including on SIGKILL. Submission and native-key guards detect that loss
without waiting for the deadline. Recovery and a successor helper release the
dead slot and retire its payload. Legacy requests without the lock marker retain
the deadline-only bound. Recovery uses the existing worker's ownership; it never
claims a second PID owner file. Raw payloads are otherwise deleted after the
helper deadline. An emitted cancellation keeps only a minimal fence — action, turn,
and turn generation — so settlement still works after the payload is gone,
including across a worker restart. That fence is not hook stdout and is not
replayed. The helper
deadline for these two tools is the hook registration minus 30 seconds. The
registration is 2,000,000 seconds (about 23 days, below the 2^31 millisecond
hook limit), so the helper stops at 1,999,970 seconds, and the app stops
accepting decisions 15 seconds before that. The helper polls every 25 ms for
the first 10 seconds, then every 250 ms. The ordinary 5-second auxiliary
permission deadline is unchanged. The timeout is a
field in the settings document before serialization, never a JSON byte patch.
Immutable capability manifests are cached with file-identity checks; enabled
bundles still check that the baked executable remains usable.

A settled request ends its helper. When transcript evidence retires the asked
notice, or the session is invalidated (including the turn reset after
Interrupt), scimux expires the active request under the interaction fence, so
the helper exits without stdout.
A terminal answer never ends the hook on its own: Claude keeps the hook running
after the terminal dialog is answered (measured on Claude 2.1.334). A chat
launched before this change keeps the registration and the content-addressed
helper executable baked into its bundle, so it keeps the old 180/150/135-second
deadlines until it is relaunched.

An unanswered `AskUserQuestion` outlives all of those helper clocks. Its
normalized question record remains under the private hook bundle after the raw
request is retired, and matching asked-notice evidence is retained past the
ordinary four-hour leak backstop. The answer cutoff only transfers
authority from the structured helper to the current native dialog; it never
removes the chat card or its question attention. The poller still snapshots
the current pane and never infers a dialog from quietness.

Native submission rechecks the session binding, current notification epoch,
visible prompt text, and numbered option labels while holding the interaction
fence. Immediately before a key can be sent, scimux records a durable
no-replay marker and an unconfirmed delivery state. That marker prevents a
helper that is still alive between the answer cutoff and the helper deadline
from emitting a structured answer too. A successful `SendKeys` changes the audit to `sent`,
not consumed; an I/O error or process crash stays unconfirmed. A new
notification epoch cannot replay an answer for the same request. When a
structured answer file or claim already exists, native delivery refuses it.

The current native bridge can answer one visible single-select question when
its exact question text and option labels match the retained request. AX
dialog headers and quote-prefixed prompt lines are normalized against the
retained header and prompt; numbered answer rows must still match, with only
the native `Other` and `Chat about this` suffix rows allowed. A terminal
handoff validates the current dialog and records its epoch. Existing key
controls can then answer the question once: the worker persists an unconfirmed
no-replay marker before sending, and stale or fresh notification epochs cannot
authorize another key. The standing question remains visible and in attention
until transcript or lifecycle evidence settles it. The
standing side store is capped at 256 records and 8 MiB per hook bundle;
admission collects only already-resolved records and refuses growth when the
remaining records are still outstanding or damaged. It does not expose
multi-select or free-text `Other` through the native bridge. The card's
terminal handoff is an audited UI handoff only: it sends no key, keeps the
standing question and attention, and enables the existing epoch-bound native
controls only for the dialog validated at handoff. It does not convert a sent
or uncertain answer into a retry. The
Notification hook still has no PermissionRequest id, so the visible epoch is
not proof of exact request identity; question text and choices are additional
guards, not a replacement for such an upstream identity. Those cases remain
manual in the terminal and are a known limitation of this implementation.

Cancellation polling scans current requests and minimal cancellation fences,
not the historical acknowledgement directory. Payload retirement also removes
the claim. Small request-specific replay fences remain for the bundle's lifetime
so an old helper identity cannot emit twice.

The helper-visible binding fence is `perm/generation.json`. The owning worker
is its only writer. The file records the authoritative generation, node, and
session when that generation is at least 1 and the bundle was minted with the
interaction capability. A muxer projection or a recovery snapshot must not
rewrite it. A generation of 0 does not replace a file that is already there,
and an empty session does not clear a session the fence already records.
Emission reads the fence again under the same lock publication holds. A
helper also re-reads the published answer under that lock: bytes read before
a failed publication withdrew the file are not authority to emit. A
request stamped with a generation does not write stdout when the fence is
missing, unreadable, corrupt, or names a different generation, node, or
session. A request with no such binding and no fence remains a legacy request.
A publication that cannot install the new session removes the fence instead of
leaving the previous one authoritative. Gate-off and legacy bundles do not
grow this file.

While the structured request owns the turn, native `/key` delivery is refused.
The check runs again at the moment of delivery, holding the same interaction
fence that publication holds, so a request that arrives after the first check
cannot be followed by native keys. `terminal` revokes that ownership before
the existing visible-dialog epoch is authoritative again.

The reply shapes were qualified on Claude Code 2.1.304. They are not a claim
about every later CLI build. Multi-select labels are joined with `", "` in
option order on that version only. A comma in an option label sends the ask to
the native path only when that question is multi-select. A single-select label
is returned verbatim as that question's answer.

## Strict terminal policy

Maintainer-approved. For a SessionStart-acknowledged node with the complete current bundle
(SessionStart, PermissionRequest, Notification(`permission_prompt`), Stop,
StopFailure, PreCompact, PostCompact, Elicitation, ElicitationResult), the
tmux terminal may be visible only when the user opened it with the terminal
button, or when auto-approve is unarmed and a current permission dialog is
structurally proven.
- Notification(`permission_prompt`) proves only that *a* dialog is visible —
  its payload carries no PermissionRequest id and no tool_use id, so scimux
  claims **no** exact request correlation and never parses pane text to
  invent one. The UI action is bound to a server-minted visible-dialog epoch
  (`perm_dialog_id`); a `/key` body carrying `dialog_id` is fail-closed
  (missing, retired or mismatched → 409, never typed into Claude's prompt).
  A key answer through `handleKey`, or a plain native key through the
  worker's `DeliverPermission` (no standing question), to an `AskUserQuestion`
  epoch whose asked notice still stands, and that no structured interaction or
  standing question owns, replaces the epoch with a successor (`continued:
  true`, fresh id, same session, title, and tool) instead of clearing it. An id
  or write error falls back to the clear. The structured native bridge
  (`DeliverPermission` with a standing question) keeps the clear, as does every
  other retire caller. The continued epoch is shown only while the pane
  corroborates (a validated numbered menu, a lettered y/n menu closed by its
  Enter prompt, or the cancel anchor without the working footer), and a later
  Notification or the retirement of the asked notice replaces it. On a
  multi-question ask, the review step ("Review your answers", one `question →
  answer` pair per question, then the lettered y/n menu) is a question with
  options `y` and `n`; `perm_question` describes it and never adds a key.
  Notifications are fenced by the accepted-turn nonce so a closed turn's
  notice cannot mint an epoch for the next one.
- Keys and labels come only from a structurally validated current AX menu or
  another exact source; invented Yes / "don't ask again" / No rows are never
  shown. A standing ask's tool hint classifies `AskUserQuestion` and
  `ExitPlanMode` over a generic Notification title. If exact options cannot
  be extracted, the chat shows an inline manual-response state plus Open
  Terminal — no guessed buttons. While auto-approve is armed the map stays
  un-yellowed and the terminal does not auto-open, but the chat still shows
  epoch-bound controls, never generic unbound keys.
- Pane quietness, AX static rendering, unresolved transcript calls,
  missing/stale/unparseable transcripts, fallback chat and owing timeouts
  must never open the terminal automatically and must never emit
  "quiet · inspect terminal"; transcript and startup faults become inline
  status or error states. Compaction is not a permission dialog. A moved or
  missing scimux executable invalidates hook capability; Stop clears
  obsolete attention and terminal-forcing state.

## An escalation notice is evidence, never an answer

The hook writes
`perm/asked/<nonce>.json` for *every* decision it escalates, armed or not
(`internal/app/claude_asked.go`), because it knows the one thing no
transcript or pane reasoning can recover: whether a dialog is about to be
drawn. An unresolved `tool_use` over a confined animation is byte-identical
between a long-running tool and a dialog with parallel calls animating
behind it.
- Where the bundle proves the layout (`capabilities.json` gains `"asked"`, a
  gate independent of `"permission"` so older bundles degrade to *no gate*,
  never to *no attention*), the notice is the sole authority on the
  active-pane paths: a notice raises immediately, classified by tool name;
  no notice suppresses both the `animStallAfter` degradation and the
  attention-preservation window. Both gates also require the baked `exec`
  path to still be a runnable file, because a bundle whose binary moved
  writes no notices and its silence must never read as "Claude asked
  nothing".
- It also raises where nothing else can: Claude flushes the `tool_use`
  record only *after* approval, so for a first blocked call the waiting
  helper is the only proof the dialog exists. The quiet-pane fallback is
  deliberately **not** gated — rate-limit menus, trust-folder and login
  prompts fire no hook and reach a quiet pane.
- Retirement: by the helper when it auto-approves; by the **specific tool
  call** the notice announced; by recognized transcript **growth** as a
  fallback; and by a generous TTL as a leak backstop. Pane geometry is
  deliberately not a retirement signal.
- An `AskUserQuestion` or `ExitPlanMode` ask that the classifier sends
  native also stores `native_reason`, the classifier's fixed reason string,
  never input text. A structured ask and an ordinary tool omit it. An
  option-level `preview` (string or null, at most 2048 bytes, counted in
  the rendered size) stays structured. Any other unknown member still goes
  native.
- The per-call rule is primary and is an exact join: the notice stores a
  digest of the `tool_input` — never the input itself, because a disarmed
  session writes one per decision without the human having consented to any
  audit — and Claude writes the matching `tool_use` record only after the
  human answers, so that record proves the dialog closed. It retires
  regardless of what else is in flight, and each record is credited once
  (per-node watermark) so one approved call cannot drain notices for dialogs
  still on screen.
- Growth covers what no digest can join — a dismissed dialog, or an ask that
  never becomes a `tool_use` record (plan choice, question) — under strict
  guards: exactly one notice, oldest first, only a notice **older** than the
  newest dated turn (an agent that printed text and *then* asked produces
  the reverse ordering), and only with no unresolved call at all. Those
  guards also mean growth cannot carry the load alone — a working agent
  nearly always has a call pending — which is why the per-call join is
  primary. The watermark still advances on every tick, including ticks the
  pending set blocks: a frozen mark could not report the growth the *next*
  resolution writes.

## Compaction and MCP elicitation are passive chat UX

PreCompact/
PostCompact and Elicitation/ElicitationResult ride the same private bundle.
Their helpers never print to stdout/stderr and always exit 0, so scimux can
neither block compaction nor deny or rewrite an MCP exchange, and they
retain none of the sensitive payload (`custom_instructions`,
`compact_summary`, `requested_schema`, result `content`). Both states appear
on `GET /api/nodes/{id}/chat` only, never `/api/state`, and both
capabilities are part of the complete current bundle (older bundles are
`claude_unsupported` until relaunch).
- Compaction (`compacting: true`) shows a transient status with the working
  pulse on, composer busy, `reply_ready` false. It never feeds attention,
  mechanical liveness, map/card yellow, terminal forcing, a session-log
  event or a source seam, and does not change `SessionStart
  source:"compact"` binding.
- A current elicitation (`elicitation_waiting` plus bounded metadata) raises
  yellow `question` attention even while auto-approve is armed, is never
  auto-answered and never auto-opens the terminal; the chat explains the
  request and offers Open Terminal without inventing Yes/No or keypad
  controls. Same-identity SessionStart `compact`/`resume` leave it standing;
  `/clear`, Stop, StopFailure, interrupt, `/exit`, a changed-session rebind,
  process loss and node deletion clear it and tombstone unresolved
  asked/epoch records so a later turn cannot pair with them.

## The usage status line is not a hook, and never rides a supervised pane

Claude states subscription quota (`rate_limits.five_hour`, `.seven_day`)
nowhere except the JSON it pipes to a configured `statusLine` command. Reading
it replaced an OAuth call that read the CLI's stored credentials file and
spoke to an undocumented endpoint with the user's own bearer token; that path
was **deleted, not kept as a fallback**, because a path that reads a token is
a path that can be asked to read a token. Do not reintroduce it.

- **The status line goes on a throwaway probe session only.** A status line
  replaces Claude's own footer, and with it the `esc to interrupt` anchor
  `internal/dialoghint` and the poller read to suppress false attention.
  A controlled comparison showed that the anchor disappeared with a status
  line installed. Installing one on a supervised pane
  trades supervision — the product — for a gauge. `docs/invariants/attention.md`
  owns the anchor; this rule is why it is still there to own.
- **The usage probe stays in `~/.scimux/probe`** because it submits a turn,
  which writes a session file associated with its working directory.
- **The probe is not a hook bundle.** It proves no ownership, binds no
  transcript and answers no approval, so it gets its own tiny settings file
  with a `statusLine` key and nothing else: no `hooks`, no
  `capabilities.json`, no bundle subdirectory, no entry in
  `claudeHookBundleSubdirs`. Nothing about it is fail-closed-capability
  gated, because there is no capability to prove.
- **This helper prints, and every other one must not.** Its stdout *is* the
  status line, so `FuzzClaudeHookStdin`'s "writes nothing to stdout" contract
  does not cover it and must not be widened to. `FuzzClaudeUsageStatusLine`
  states the matching contract instead: stdout is exactly one fixed literal
  for every possible input, never a byte derived from the snapshot — which
  carries `cwd`, `transcript_path` and workspace paths.
- **A blank reading never erases a good one.** `rate_limits` is absent until
  the session's first API response, so the status line fires several times
  with nothing in it. Only a snapshot with a usable window touches the marker;
  the marker's *arrival* is the probe's completion signal, which is why the
  probe deletes it before launching and why a stale marker is never served as
  a fresh reading.
- **The argv is a measured cost control, not a style choice.** Cold-cache
  comparisons showed that successively removing tools and setting sources,
  replacing the system prompt, and carrying the prompt in argv reduced the
  input cost to a small fraction of a default TUI launch. Repeated probes did
  not visibly move the displayed quota gauge. Dropping a flag can therefore
  multiply the cost of measuring a budget by spending it. Two things
  that look like options are not: headless `claude -p` never invokes a status
  line (so the probe must be a real TUI), and `--bare` forces
  `ANTHROPIC_API_KEY` auth (so it would measure the wrong account).
- **The gauge is off until the user says otherwise.** `claude_usage_checks`
  in `~/.scimux/settings.json` gates `collectClaudeUsage` *first*, before the
  live-node check and before anything is launched. The gate is on the side
  that spends, not on the browser that renders, and every failure mode reads
  as off — a missing, unreadable or nonsense settings file is "no consent
  given", never consent. This is the one store here whose degrade direction is
  a promise rather than a convenience. `errClaudeUsageOff` is a distinct
  sentinel and surfaces as `"off": true` on `/api/usage` because it is the
  only dark gauge a tap can fix: the browser must tell it from a failure
  without matching on English, the same reason `#m_pair` has `#m_pair_note`.
- **Probes use a dedicated session namespace.** Every probe session name
  starts with `probeSessionPrefix` (`claudeUsageProbeSessionName`). These
  temporary panes are separate from supervised chats and launch without tools
  or user settings, using scimux's own status line. Keep new probe shapes in
  the same namespace. scimux does not discover or offer external sessions for
  adoption; only scimux-created chats participate in supervision and recovery.
- **A probe is justified by an open Claude session, nothing else.** The
  refresh policy in `usage.go` is the whole schedule — prompt-driven, at most
  one reading per `usageMinInterval`, never a wall clock. `hasLiveClaudeNode`
  is the extra gate: a Codex or Grok prompt drives the same refresh cycle, and
  without it a user not touching Claude would be billed for a Claude reading.
  When the user is genuinely rate-limited the probe turn is refused, so the
  gauge goes dark exactly when it matters most; that is honest ("usage
  unavailable"), and inventing a number from a failed turn would not be.

## The model catalog is read, not asked

Which concrete model ids this account can launch used to be a `claude -p`
turn: the model was asked to recite a list the CLI already holds (measured
20,146 input tokens, ~$0.02, on whatever model the user's settings defaulted
to, so an Opus default paid several times that). That was the wrong
instrument, and it is deleted — `claudeModelPrompt`, `parseClaudeModels` and
`probeClaudeModels` are gone. Do not reintroduce a billed model probe.

- The model probe launches in the first trusted folder listed in
  `~/.claude.json` (lexically sorted, existing directories only). That
  undocumented file is read-only and bounded; `~/.scimux/probe` is the fallback.
- Measured on Claude Code 2.1.289: neither a no-prompt launch nor one that
  submits only `/model` writes a session file under `~/.claude/projects` or
  anything into the working directory, so re-linking has nothing to adopt
  even when the trusted folder is a supervised node's directory. The
  picker's `/model` is, however, appended to `~/.claude/history.jsonl` under
  that folder: one prompt-history line per picker run, accepted by the
  maintainer on 2026-10-04. The usage probe submits a real turn, which
  would write a session file, so it stays in `~/.scimux/probe`.
- A workspace-trust prompt aborts the probe with `errClaudeProbeUntrusted`.
  Failed catalog reads back off for one hour on the background path for the
  same CLI version; an explicit update check bypasses this backoff.
- **A launch with no prompt costs nothing.** `claude --model <candidate>`
  renders its status line before any API request, and the status line states
  the model the CLI *resolved* — `--model sonnet` comes back
  `claude-sonnet-5`. Measured over nine launches: zero API calls, zero tokens.
  The whole property rests on submitting nothing, which is why
  `claudeModelProbeArgv` carries no prompt and no `-p`
  (`TestClaudeModelProbeArgvSubmitsNothing` is the fence), and why headless
  `-p` is not an option anyway: it renders no status line at all.
- **`display_name == id` is the validity oracle, and the only one there is.**
  A known id comes back with a friendly name ("Opus 5"); an id the catalog
  does not know echoes itself. It is not decoration: on 2.1.267 `--model opus`
  still expands to `claude-4-6-opus` — family after version, an id the API
  refuses — which is the whole reason scimux resolves ids rather than passing
  aliases through. `claudeModelIDPattern` is anchored so that form can never
  match.
- **Two rounds, and the second one costs a session.** Aliases first
  (authoritative: the CLI resolved them itself); the `/model` picker only for
  what the aliases could not answer. A family that survives neither round is
  *dropped*, never guessed — the launcher then passes the bare alias, which is
  what scimux did before any of this existed. Display names are lossy
  (`claude-fable-5` and `claude-fable-5-1` both render "Fable 5"), so a
  picker-derived id is a candidate that must be probed and family-checked
  before use: an answer from another family would relabel a model, and
  choosing "opus" in scimux would quietly launch Sonnet.
- **Opening the picker is a read.** The picker's own footer says Enter sets
  the default, so no key is ever pressed on a row and the session is killed
  with the picker still open, which changes nothing persistent. The only thing
  submitted is `/model` itself, exactly once — a second one would land in a
  picker that did open, where it is text in a filter box. Readiness is the
  model marker's arrival, not a sleep and not a guess at the TUI's chrome:
  the status line renders when the session is up, so that file is mechanical
  proof a paste will land.
- **The picker gets a probe directory of its own** (`claudeModelPickerDirName`)
  and that is what makes the previous bullet true. It is the only probe whose
  readiness is a marker's *existence*; a candidate probe reads the marker's
  contents, so a sibling's leftover fails the family check. Measured on
  2.1.267: a candidate probe's status line writes the shared marker once more
  *after* its session is killed, landing after the picker cleared the
  directory and indistinguishable from the picker's own. Readiness fired
  before the picker's TUI existed, the one `/model` paste was discarded, the
  capture spent its whole 20 s on a pane that would never draw a picker — and
  the run dropped `opus`, the single family the picker exists to name. Do not
  merge the directories back: clearing a file you do not own is not
  ownership, and the paste is deliberately not retried.
- **The cache is keyed on the CLI's version, with time as the backstop.** New
  ids arrive with a new claude build, so `claude --version` (a local
  subprocess that spends nothing) is the cheap gate on the expensive half.
  `claudeCacheTTL` is a day rather than the old week because there is no
  longer a bill to amortize — it exists only for a scimux that outlives a
  release without restarting. An *unknown* installed version is not a
  mismatch: it means the question could not be asked, and a stored answer
  inside the backstop beats none.
- **The expensive machinery is installed, not constructed.**
  `installClaudeModelProbe` runs on the serve path only, so `ensureClaudeModels`
  is inert in every test and from every handler that has no resolver. That is
  what lets `handleAgents` and `handleHarnessLatest` ask for a refresh at all
  without the suite ever launching a real `claude`. Ordinary agent reads start
  a coalesced refresh in the background; the explicit harness-update check
  bypasses the version/age cache and waits for a coalesced zero-token refresh,
  so it is a completion boundary even for a server-side model release that did
  not change the installed CLI version.
