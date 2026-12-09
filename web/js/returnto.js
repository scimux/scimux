/* returnto.js — the contextual return control (UI review item 18).
 *
 * A jump moves the user *sideways*: from the wall map, the search overlay, or
 * a note section straight into a chat. The ordinary "< Activities" back button
 * then lies — the chat's parent in the pane hierarchy is not where the user
 * came from, and the trip back was three taps.
 *
 * HIG has exactly one idiom for this: the navigation bar's leading back button
 * labelled with its *destination* (the system "< Messages" pill). So there is
 * no second control — #chatback simply renames itself while a return context
 * is live, and reverts the moment it stops being true.
 *
 * The context is deliberately fragile. It survives a jump and nothing else:
 * picking a different chat from Activities, tapping a sticky-note flag, or
 * starting a new thread all mean the user left that trajectory on purpose, and
 * a stale "< Search" would offer to restore a screen they had already
 * abandoned. Pure decisions only — the shell owns storage and DOM.
 */
import { esc } from "./format.js";

export const RETURN_MAP = "map";
export const RETURN_SEARCH = "search";
export const RETURN_NOTE = "note";

/* Longest note title we will put in the back button. Beyond this the label
   crowds the chat title next to it, so fall back to the generic noun — the
   same trade the system makes when a parent screen's title is too long. */
export const RETURN_LABEL_MAX = 24;

/* What #chatback reads with no return context: the chat's actual parent pane. */
export const DEFAULT_BACK_LABEL = "Activities";

const KINDS = [RETURN_MAP, RETURN_SEARCH, RETURN_NOTE];

const GENERIC_LABEL = {
  [RETURN_MAP]: "Map",
  [RETURN_SEARCH]: "Search",
  [RETURN_NOTE]: "Note",
};

/* makeReturnContext(kind, payload) -> a context, or null for an origin we do
   not know how to restore. Half a context is worse than none: it would render
   a back button that goes nowhere. The payload is whatever that origin needs
   to come back to the same place (map: node + stop; search: query; note: id). */
export function makeReturnContext(kind, payload){
  if (!kind || !KINDS.includes(kind)) return null;
  return { kind, ...(payload || {}) };
}

/* Whether a wall-map selection should remember the map at all.

   A return control only earns its place when the origin actually left the
   screen. On the desktop wall it never does: "Open chat" docks, so the map
   keeps the top half and "Return to Map" would point at what the user is
   already looking at — and because #chatback.hasreturn outspecifies
   .backbtn's desktop display:none, it re-appears there rather than staying
   hidden. The caller passes mapStays, decided *before* the dock transition,
   because the dock flag is not yet set when the selection is made. */
export function mapJumpReturnKind({ how, mapStays } = {}){
  return how === "jump" && !mapStays ? RETURN_MAP : null;
}

/* The destination's name, never a generic "Back". */
export function returnLabel(ctx){
  if (!ctx || !ctx.kind) return DEFAULT_BACK_LABEL;
  if (ctx.kind === RETURN_NOTE){
    const title = String(ctx.title || "").trim();
    if (title && title.length <= RETURN_LABEL_MAX) return title;
  }
  return GENERIC_LABEL[ctx.kind] || DEFAULT_BACK_LABEL;
}

/* The single decision behind #chatback: label, markup, assistive name, and
   whether the shell should treat a tap as "restore the origin" (hasReturn) or
   as the ordinary one-level-back.

   A return control reads "Return to <origin>", not just the origin's name: sat
   beside the chat title, the bare "‹ Map" was too quiet to find (review 2,
   item 3), and the shell frames it as a pill. A note's origin is a name the
   user gave it, so it is quoted; Map and Search are places in the UI and are
   not. Without a context the control stays the plain parent-pane back button. */

/* The wording of the jump-back shortcut. The header back control and the note
   and preview close controls share it, so the tooltip cannot drift. */
export function jumpBackTitle(mac){
  return "Back (" + (mac ? "⌥←" : "Alt+←") + ")";
}

export function jumpShortcutTitle(mac, hasStep){
  return hasStep ? jumpBackTitle(!!mac) : "";
}

export function chatBackState(ctx, { mac = false, previous = null } = {}){
  const label = returnLabel(ctx);
  const hasReturn = !!(ctx && ctx.kind);
  if (!hasReturn){
    /* U-17: with no Find trail live, the header names the chat the jump history
       would return to (its title), and says which key does it */
    if (!previous) return { hasReturn, label, html: "&#8249; " + esc(label), ariaLabel: "back to " + label, title: "" };
    const back = String(previous.title || "") || DEFAULT_BACK_LABEL;
    return {
      hasReturn,
      label: back,
      html: "&#8249; " + esc(back),
      ariaLabel: "back to " + back,
      title: jumpBackTitle(mac),
    };
  }
  const named = ctx.kind === RETURN_NOTE && label !== GENERIC_LABEL[RETURN_NOTE];
  const shown = named ? "&#8220;" + esc(label) + "&#8221;" : esc(label);
  /* the search return names the shortcut that reaches it too (U-8): ⌘K on Apple platforms */
  const title = ctx.kind === RETURN_SEARCH ? "Return to Search (" + (mac ? "⌘K" : "Ctrl+K") + ")" : "";
  return {
    hasReturn,
    label,
    html: "&#8249; Return to " + shown,
    ariaLabel: "return to " + label,
    title,
  };
}

/* What the *inside* of a presenting surface is called. The chat preview is drawn
   in the search overlay's own panel — same width, same offset, no entry
   animation — so a tap does not read as "a dialog opened" but as "the results
   became a chat". One level up from there is not "Search" as a whole, it is the
   list of results, and that is the shortest true name for where the dismissal
   lands. */
const MODAL_LABEL = {
  [RETURN_MAP]: "Map",
  [RETURN_SEARCH]: "Results",
  [RETURN_NOTE]: "Note",
};

/* The same pill on a *pushed modal*, with two deliberate differences from
   #chatback.

   It drops the verb. HIG's plain rule — title the back button with the previous
   screen — works here because the trip is one level inside one panel; #chatback
   needs "Return to Search" only because it crosses screens and sits beside the
   chat's own title, where a bare word went unnoticed (review 2, item 3).

   And it has no parent-pane fallback. A chat always has "Activities" above it;
   a modal with no presenter to name has nothing above it but the surface it was
   dropped onto, and offering to "go back" there would send the user somewhere
   they never came from. So the control does not exist rather than lying. */
export function returnPillState(ctx){
  if (!ctx || !ctx.kind) return { hasReturn: false, label: "", html: "", ariaLabel: "" };
  /* Never the note's own title: the modal shows a chat, and two document names
     side by side in one head make the user work out which is which. */
  const label = MODAL_LABEL[ctx.kind] || DEFAULT_BACK_LABEL;
  return {
    hasReturn: true,
    label,
    html: "&#8249; " + esc(label),
    ariaLabel: "back to " + label.toLowerCase(),
  };
}

/* The invalidation rule. `how` is why the chat became selected: only "jump"
   keeps the context alive. Anything else — a card tap, a sticky-note flag, a
   freshly forked thread — is the user deviating from the trajectory, and the
   return offer goes with it. */
export function returnAfterSelection(ctx, how){
  if (!ctx) return null;
  return how === "jump" ? ctx : null;
}

/* ---------- U-17 back to where I was ----------
   An in-page jump history: memory only, never history.pushState, never any
   browser storage (R-cache). Every "jump" from Find, a note, a bookmark or the
   map pushes the place it leaves; ⌥←/Alt+← pops one step back to it. */

export const JUMP_HISTORY_MAX = 50;
export const JUMP_SKIPPED_TOAST = "That chat is no longer here, so it was skipped.";

/* jumpEntry({ id, title, scroll, draft, caret, scrollHeight, clientHeight })
   — the place the user left. The id is required (a chat id or a People
   "team/" key). A caret is a character offset into the draft, or null when
   the prompt did not hold the caret.

   With scrollHeight and clientHeight, scroll is the list's scrollTop and is
   stored as the distance from the bottom (scrollHeight − clientHeight −
   scrollTop, never below 0). Earlier history grows the list only at the top,
   so a top-offset from the tall window falls off the bottom of the tail.
   Without both edges the number is stored as given, for callers that already
   hold a distance. */
export function jumpEntry({ id, title, scroll, draft, caret, scrollHeight, clientHeight } = {}){
  const key = String(id || "");
  if (!key) return null;
  const fromBottom = Number.isFinite(scrollHeight) && Number.isFinite(clientHeight)
    ? Math.max(0, scrollHeight - clientHeight - (Number.isFinite(scroll) ? scroll : 0))
    : (Number.isFinite(scroll) && scroll > 0 ? scroll : 0);
  return {
    id: key,
    title: String(title || "").trim(),
    scroll: fromBottom,
    draft: draft == null ? "" : String(draft),
    caret: Number.isInteger(caret) && caret >= 0 ? caret : null,
  };
}

/* Append a step, dropping the oldest beyond the cap. A missing step leaves the
   history as it is. Never mutates its input.

   sameOrigin keeps one hop when a preview's Open records the place the preview
   itself just recorded. surface "" is a live chat: select("jump") records that
   step, so this call must not add another. */
export function pushJumpEntry(history, entry, { sameOrigin = false, surface } = {}){
  if (surface === "") return history;
  if (!entry) return history;
  const top = history.length ? history[history.length - 1] : null;
  if (sameOrigin && top && top.id === entry.id && top.scroll === entry.scroll && top.draft === entry.draft && top.caret === entry.caret)
    return history;
  return [...history, entry].slice(-JUMP_HISTORY_MAX);
}

/* Pop the newest step whose target is still live. Steps whose target was
   removed (a deleted chat, a left group) are dropped and counted, so the caller
   can say so once. isLive(id) answers for chat ids and People keys alike. */
export function popJumpEntry(history, isLive){
  const rest = history.slice();
  let skipped = 0;
  while (rest.length){
    const entry = rest.pop();
    if (isLive(entry.id)) return { entry, history: rest, skipped };
    skipped++;
  }
  return { entry: null, history: rest, skipped };
}

/* Which Find target opens a surface the shell records a step for before it
   opens. A live chat is "", because select("jump") records that step. People
   and a bookmark with nowhere to open are "" too. */
export function findJumpSurface(target, { jumpTarget = "" } = {}){
  if (!target || target.people) return "";
  if (target.kind === "note") return "note";
  if (target.kind === "bookmark" && target.sourceUid) return "preview";
  if (jumpTarget === "preview") return "preview";
  if (jumpTarget === "unavailable" && target.node) return "";
  if (target.node && jumpTarget === "chat") return "";
  if (target.uid) return "preview";
  return "";
}

/* The key decision for ⌥←/Alt+←. Alt only (⌘ and Ctrl are other shortcuts,
   Shift extends a selection). Inside Find the key stays text editing. An open
   preview or note workspace closes on a fresh press, and a history step pops
   with it. A non-empty focused field keeps the key as word-left when the user
   can type in it. A field outside the open surface cannot be typed in while
   the surface is up, so it does not keep the key. inPreview and inNote count
   only when the caller passes false; omitted, the field still keeps the key.
   A held key (event.repeat) never pops and never closes, but it is still kept
   from the browser, so Windows/Linux never leave scimux by accident. close is
   omitted when nothing should close, so older callers see the same object as
   before. */
export function jumpKeyDecision({ key, altKey, metaKey, ctrlKey, shiftKey, repeat, editable, empty, overlay, preview, note, historyLength, inPreview, inNote } = {}){
  const none = { pop: false, preventDefault: false };
  if (key !== "ArrowLeft" || !altKey || metaKey || ctrlKey || shiftKey) return none;
  if (overlay) return none;
  if (editable && !empty){
    const behind = preview ? inPreview === false : note ? inNote === false : false;
    if (!behind) return none;
  }
  if (repeat) return { pop: false, preventDefault: true };
  const close = preview ? "preview" : (note && historyLength > 0 ? "note" : null);
  const decision = { pop: historyLength > 0, preventDefault: true };
  if (close) decision.close = close;
  return decision;
}

/* What restoring a step must put back, given the prompt's current draft and
   the list's current box. The shell applies it: the draft only when it
   differs (so typing is not disturbed), the caret only when one was recorded,
   and the focus with it. scroll on the step is a distance from the bottom.
   The target is that distance below the current max. When the tail is shorter
   than the distance, the place sat in history that is no longer loaded, and
   the offset clamps to 0. Without both edges the stored number is the target,
   which is what callers that omit the box already expect. */
export function jumpRestorePlan(entry, { draft = "", scrollHeight, clientHeight } = {}){
  const hasBox = Number.isFinite(scrollHeight) && Number.isFinite(clientHeight);
  const max = hasBox ? Math.max(0, scrollHeight - clientHeight) : 0;
  return {
    setDraft: entry.draft === draft ? null : entry.draft,
    caret: entry.caret,
    scroll: hasBox ? Math.max(0, max - entry.scroll) : entry.scroll,
    focusPrompt: entry.caret !== null,
  };
}

/* The order a shell applies when putting a step back. jumpRestorePlan decides
   the draft, caret, and offset. Focus, when this step asks for the keyboard
   and a caret was recorded, comes before the offset and tells the browser not
   to scroll the list. */
export function jumpRestoreActions(entry, { draft = "", focus = false, scrollHeight, clientHeight } = {}){
  const plan = jumpRestorePlan(entry, { draft, scrollHeight, clientHeight });
  const actions = [];
  if (plan.setDraft !== null) actions.push({ type: "draft", text: plan.setDraft });
  if (focus && plan.focusPrompt) actions.push({ type: "focus", caret: plan.caret, preventScroll: true });
  actions.push({ type: "scroll", top: plan.scroll });
  return actions;
}
