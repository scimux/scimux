/* Activities card feature: #cardtabs + #cardlist rendering and card-local events.
 *
 * Packet 7A ownership inventory
 * -----------------------------
 * Owned roots:
 *   - #cardtabs  (tab strip: scope / optional Pinned / Archived)
 *   - #cardlist  (fold, activity cards, empty states)
 *
 * Inputs (explicit getters / pure args — never implicit globals):
 *   - nodes, selectedId (sel)
 *   - cardTab, laneFilter, attnFoldOpen, expanded
 *   - actionCard, editingDesc, editingTitle, editingTitleScope
 *   - cardsSig, pinDragging (feature-local during drag)
 *   - UI.pinned, UI.archived, UI.lanes, UI.bookmarks length
 *   - icons, agentLogo, laneSelectHTML / syncLanePicker / readLaneChoice
 *   - laneColor / laneName / laneList, CSS.escape
 *
 * Outputs:
 *   - HTML into #cardtabs / #cardlist
 *   - document.title attention prefix
 *   - age textContent refresh on signature equality
 *   - in-place state class / status line / order patch when only liveness moved
 *     (cardShapeSignature unchanged): no HTML is parsed and no card element is
 *     replaced, so editors, thumbnails and scroll survive the 2s poll
 *   - uiMutate pin/unpin/arch/unarch/pin-order; PATCH description+lane; DELETE node
 *   - callbacks: exitThread, selectNode, setLevel, setLaneFilter,
 *     renderChatHead, renderMap, updateLocalNode, scheduleTick
 *
 * Events owned here after one idempotent bind():
 *   - #cardtabs click (tab switch + clear-scope)
 *   - #cardlist click (fold/save/pin/exit/arch/trash/expand/open/actions-dismiss)
 *   - #cardlist touchstart/touchend (swipe-to-actions)
 *   - #cardlist dragstart/dragover/drop/dragend (pinned reorder)
 *   - longpress on #cardlist for title / folded-card actions / summary edit
 *   - CARD_TIME_SWAP_MS interval for age flip
 *
 * Not owned (stay shell / other features):
 *   - shell/spatial document gestures, emptyTap fold-back on #cardlist
 *   - document change for [data-lane-select] (shared with sheets)
 *   - setLaneFilter implementation + map chip callers
 *   - longpress helper implementation; chat/map/bookmark longpresses
 *   - startTitleEdit / commitTitleEdit / cancelTitleEdit (shared with chat)
 *   - document keydown/focusout title-edit handlers
 *   - laneOptionsHTML / fillLaneSelect / makeLane pure wrappers (shared sheets)
 *   - map, chat, composer, bookmarks, notes, search, sheets, polling
 *
 * Reuses (no algorithm duplication):
 *   format.js: esc, ageText, md (expanded card description — same renderer as
 *     chat details; never applied to the raw textarea editor)
 *   map-model.js: hardAttention, cardState, statusText, statusKind, displayReady,
 *     orderedNodes, pinnedOrder, isArchived, isPinned, inLaneScope, visibleCardLists
 *   lanes.js pure functions only via injected laneColor/laneName/laneList
 *   state.js only via injected uiMutate
 *
 * Module size: intentionally above the ~500-line soft guide — one factory owns
 * the complete Activities card surface (render + edit preservation + events).
 */

import { esc, ageText, md } from "./format.js";
import {
  hardAttention,
  cardState,
  statusText,
  statusKind,
  displayReady,
  orderedNodes,
  isArchived as isArchivedMod,
  isPinned as isPinnedMod,
  inLaneScope,
  visibleCardLists,
} from "./map-model.js";
import { focusAtEnd } from "./caret.js";
import { sharedActivityId, isSharedActivityId, sharedPinnedOrder, readActivityFolds, toggleActivityFold, LEAVE_LABEL_DEFAULT } from "./team-guest.js";
import { hubHeaderHTML, hubEntryHTML, hubStatusText, hubKindText } from "./team-hub.js";
import { createPopoverMenu, menuButtonHTML, menuSepHTML } from "./menu.js";

export const CARD_TIME_SWAP_MS = 30000;
/* What a click on a ⋮ menu row may carry: the same data attributes the
   overlay buttons had, so onListClick's existing branches do the work. */
const CARD_MENU_ITEMS = "[data-card-share],[data-card-collapse],[data-exit],[data-arch-action],[data-trash]";
/* Card actions that act on a whole chat: [dataset key, host hook, takes a team
   id]. onListClick dispatches the ⋮ items and the received card's Leave from
   this one table. */
const CARD_ACTS = [["cardShare", "shareChat", false], ["cardCollapse", "foldAllFor", false], ["cardLeave", "leaveShared", true]];

/* ---------- pure card time / meta / config ---------- */

export function cardConfigText(n){
  const parts = [(n && n.model) || "default"];
  if (n && n.effort) parts.push(n.effort);
  return parts.join("/");
}

export function cardTimeItems(n){
  const you = (n && n.last_interaction) || 0;
  const seen = (n && n.last_activity) || 0;
  const items = [];
  if (you) items.push({ key: "you", ms: you });
  if ((!you && seen) || (you && seen > you + 9000)) items.push({ key: "seen", ms: seen });
  return items;
}

export function cardTimeTitle(n, ageFn = ageText){
  const you = (n && n.last_interaction) || 0;
  const seen = (n && n.last_activity) || 0;
  if (you && seen) return `Last interaction ${ageFn(you)} · last seen ${ageFn(seen)}`;
  if (you) return `Last interaction ${ageFn(you)}`;
  return "Last seen";
}

export function cardTimeText(n, flip = 0, ageFn = ageText){
  const items = cardTimeItems(n);
  if (!items.length) return "";
  const it = items[flip % items.length];
  return `${it.key} ${ageFn(it.ms)}`;
}

export function cardTimeHTML(n, flip = 0, { escape = esc, ageFn = ageText } = {}){
  const txt = cardTimeText(n, flip, ageFn);
  if (!txt) {
    return `<span class="time" title=""></span>`;
  }
  return `<span class="time" title="${escape(cardTimeTitle(n, ageFn))}">${escape(txt)}</span>`;
}

/* Every token cardState can put on a card. The patch clears all of them before
   setting the current one, so the list must stay complete. */
export const CARD_STATES = ["closed", "attention", "working", "dead", "idle"];

/* The one volatile line of a card: the work/ready disc and the status text.
   cardHTML emits it at build time and the patch writes it back on a liveness
   flip — same function, so the two can never disagree about what the card
   should say. Ready reuses the workdot slot; Quiet has no disc. */
export function cardStatusHTML(n, flip = 0, deps = {}){
  const readyFn = deps.displayReady || displayReady;
  const ready = readyFn(n, { selectedId: deps.selectedId, seenAt: deps.seenAt });
  const working = cardState(n) === "working";
  const dot = working
    ? '<span class="workdot"></span>'
    : (ready ? '<span class="readydot" title="Ready to continue" aria-hidden="true"></span>' : "");
  return `${dot}<span class="st">${cardMetaHTML(n, flip, deps)}</span>`;
}

export function cardMetaHTML(n, flip = 0, deps = {}){
  const escape = deps.escape || esc;
  const ageFn = deps.ageFn || ageText;
  const status = deps.statusText || statusText;
  const kindFn = deps.statusKind || statusKind;
  const readyFn = deps.displayReady || displayReady;
  const ready = readyFn(n, { selectedId: deps.selectedId, seenAt: deps.seenAt });
  const word = ready
    ? `<span class="st-finished">${escape("Ready")}</span>`
    : escape(kindFn(n) === "finished" ? "quiet" : status(n).toLowerCase());
  return `${escape(cardConfigText(n))} · ${word} · ${cardTimeHTML(n, flip, { escape, ageFn })}`;
}

/* ---------- pure signature / tab / count / empty / fold decisions ---------- */

export function resolvePinnedTabFallback(cardTab, pinnedCount){
  /* If the last pin disappears while Pinned is open, fall back to All. */
  if (cardTab === "pinned" && !pinnedCount) return "current";
  return cardTab;
}

export function pinnedLiveCount(pinned, nodes){
  const byId = new Set((nodes || []).map(n => n.id));
  return (pinned || []).filter(id => byId.has(id)).length;
}

/* Everything outside the cards themselves. Shared by both signatures so the
   two can never drift apart on a field only one of them remembers. */
function cardsSignatureTail({
  sel, expanded, cardTab, laneFilter, foldLen,
  attnFoldOpen, bookmarksLen, lanes, pinned, actionCard, editingDesc, editingTitle,
}){
  return "|" + (sel || "")
    + "|" + [...(expanded || [])].join(",")
    + "|" + cardTab
    + "|" + laneFilter
    + "|" + foldLen
    + "|" + attnFoldOpen
    + "|" + (bookmarksLen || 0)
    + "|" + JSON.stringify(lanes || [])
    + "|" + JSON.stringify(pinned || [])
    + "|" + actionCard
    + "|" + editingDesc
    + "|" + editingTitle;
}

export function computeCardsSignature(args){
  const main = args.list || [];
  const fold = args.foldList || [];
  return JSON.stringify(main.concat(fold).map(n => [
    n.id, n.title, n.description, n.lane_id, n.ended_at || "", n.live, n.attention,
    n.model, n.effort, !!n.last_interaction, n.turn_done ? 1 : 0,
  ])) + cardsSignatureTail({ ...args, foldLen: fold.length });
}

/* The same signature with mechanical liveness removed. live flips every poll
   for a working agent and only changes the status line / state class — not
   card order (order is hard attention + last_interaction). What is left is
   what the card's HTML actually is — so when only this is unchanged, the DOM
   already holds every card and the render can patch instead of rebuild.
   Attention stays in: it moves a card between the list and the attention
   fold, which is structure, and it is a human-paced event anyway. */
export function cardShapeSignature(args){
  const main = args.list || [];
  const fold = args.foldList || [];
  const rows = main.concat(fold).map(n => [
    n.id, n.title, n.description, n.lane_id, n.ended_at || "", n.attention,
    n.model, n.effort, !!n.last_interaction,
  ]);
  rows.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0);
  return JSON.stringify(rows) + cardsSignatureTail({ ...args, foldLen: fold.length });
}

/* app.js clears cardsSig directly in a dozen places to force a rebuild. The
   shape half therefore rides inside the same string rather than in a second
   slot those clears would miss. U+0001 cannot occur in either half (both are
   JSON plus printable separators). */
const CARDS_SIG_SEP = "\u0001";

export function packCardsSig(shapeSig, sig){
  return shapeSig + CARDS_SIG_SEP + sig;
}

export function splitCardsSig(packed){
  const s = packed || "";
  const at = s.indexOf(CARDS_SIG_SEP);
  if (at < 0) return { shape: "", full: s };
  return { shape: s.slice(0, at), full: s.slice(at + 1) };
}

export function cardsRenderDecision(sig, cardsSig, pinDragging){
  if (pinDragging) return "skip";
  if (sig === cardsSig) return "ages";
  return "rebuild";
}

export function cardsRenderPlan({ sig, cardsSig, shapeSig, cardsShapeSig, pinDragging } = {}){
  if (pinDragging) return "skip";
  if (sig === cardsSig) return "ages";
  /* An empty stored shape means nothing has been rendered (or something
     invalidated); there is no DOM to patch, so it can never match. */
  if (shapeSig && shapeSig === cardsShapeSig) return "patch";
  return "rebuild";
}

/* ---------- in-place reordering ---------- */

/* Minimal insertBefore plan turning `current` into `desired`. Each entry is
   "move key in front of before" (before === null → append). Emits nothing when
   the order already holds, and one move for the ordinary case of a single card
   being promoted or demoted a tier. */
export function reorderPlan(current, desired){
  const cur = (current || []).slice();
  const want = desired || [];
  const plan = [];
  for (let i = 0; i < want.length; i++){
    const key = want[i];
    if (cur[i] === key) continue;
    const before = i < cur.length ? cur[i] : null;
    const at = cur.indexOf(key);
    if (at >= 0) cur.splice(at, 1);
    cur.splice(i, 0, key);
    plan.push({ key, before });
  }
  return plan;
}

/* Rewrite only the slots `order`'s members already occupy, leaving every other
   child in place. #cardlist also holds the attention-fold button and the
   empty state; those are structure, so under a patch they
   have not moved and must not be touched. A block whose members are not all
   present is left alone rather than guessed at. */
export function permuteSlots(current, order){
  const cur = current || [];
  const want = order || [];
  const set = new Set(want);
  const slots = cur.reduce((a, k) => a + (set.has(k) ? 1 : 0), 0);
  if (slots !== want.length) return cur.slice();
  let i = 0;
  return cur.map(k => set.has(k) ? want[i++] : k);
}

/* Mirrors the tabList/inScope filtering used for badges (not the fold). */
export function cardTabCount(nodes, { archivedTab, laneFilter, selectedId, archived } = {}){
  return orderedNodes(nodes).filter(n =>
    (isArchivedMod(n.id, archived) === archivedTab || (!archivedTab && hardAttention(n))) &&
    inLaneScope(n, { laneFilter, selectedId })).length;
}

export function emptyCardsHTML({ laneFilter, cardTab }){
  if (laneFilter) {
    return `<div class="empty">No ${cardTab === "archived" ? "archived " : ""}activities on this journey.</div>`;
  }
  if (cardTab === "archived") {
    return `<div class="empty">Nothing archived yet — long-press a card to archive it.</div>`;
  }
  return `<div class="empty">No activities yet.<br><br><button class="plus" style="width:auto;padding:0 16px" data-start-first>start the first one</button></div>`;
}

export function attnFoldButtonHTML(foldLen, attnFoldOpen){
  if (!foldLen) return "";
  return `
    <button class="attnfold ${attnFoldOpen ? "open" : ""}" data-attnfold
      aria-expanded="${attnFoldOpen}">
      <span class="attndot"></span>
      <span class="foldlabel">Input needed (${foldLen})</span>
      <span class="foldchev">&#8250;</span>
    </button>`;
}

export function cardTabsHTML({
  cardTab, laneFilter, laneColor, laneName, currentCount, archivedCount, pinnedCount,
  escape = esc, extra = "",
}){
  const scope = laneFilter
    ? `<span class="tabdot" style="background:${escape(laneColor)}"></span>${escape(laneName)} (${currentCount})<span class="x" data-clear-scope aria-label="show all activities">&#10005;</span>`
    : "All";
  const pc = pinnedCount || 0;
  return `<button data-tab="current" class="${cardTab === "current" ? "on" : ""}" aria-pressed="${cardTab === "current"}">${scope}</button>` +
    (pc ? `<button data-tab="pinned" class="${cardTab === "pinned" ? "on" : ""}" aria-pressed="${cardTab === "pinned"}">Pinned (${pc})</button>` : "") +
    extra +
    `<button data-tab="archived" class="${cardTab === "archived" ? "on" : ""}" aria-pressed="${cardTab === "archived"}">Archived (${archivedCount})</button>`;
}

/* Received cards are silent by default: every share today is write, so the
   access line would repeat itself. Only an ended share or a non-write access
   says something the user needs to know. */
export function sharedCardStatus(view){
  if (view.state === "ended") return "Sharing ended";
  if (view.access === "write") return "";
  return "Can view";
}

/* Drag end: persist DOM order, then append any off-screen survivors. */
export function pinOrderAfterDrag(domOrderIds, storedPinned){
  const order = (domOrderIds || []).filter(Boolean);
  const rest = (storedPinned || []).filter(id => !order.includes(id));
  return order.concat(rest);
}

export function cardSwipeOpensActions(dx, dy){
  return dx < -46 && Math.abs(dx) > Math.abs(dy) * 1.6;
}

/* ---------- edit-preservation pure key + restore loop ---------- */

export function cardEditKey(el, editingDesc){
  if (!el || !el.dataset) return "";
  if (el.dataset.titleInput != null) return "title:" + el.dataset.titleInput;
  /* every card carries a (hidden) descbox; only the one being edited may
     shadow a fresh server value */
  if (el.dataset.descInput != null)
    return editingDesc === el.dataset.descInput ? "desc:" + el.dataset.descInput : "";
  if (el.dataset.laneNew != null) return "lanenew:" + el.dataset.laneNew;
  if (typeof el.matches === "function" && el.matches("[data-lane-select]"))
    return "lanesel:" + (el.closest?.("[data-card-lane]")?.dataset?.cardLane || "");
  return "";
}

/* Snapshot edit fields, run render(), restore values/focus/selection.
   Root must expose querySelectorAll; document provides activeElement. */
export function withCardEditsPreserved(root, editingDesc, render, {
  document: doc = typeof document !== "undefined" ? document : null,
  syncLanePicker,
} = {}){
  if (!root) { render(); return; }
  const focusable = [["activityGroup","activity-group"], ["attnfold","attnfold"], ["open","open"], ["x","x"], ["pinAction","pin-action"], ["saveDesc","save-desc"], ["exit","exit"], ["archAction","arch-action"], ["trash","trash"], ["startFirst","start-first"], ["cardMenu","card-menu"], ["hubOpen","hub-open"], ["hubNew","hub-new"]];
  const active = root.contains?.(doc?.activeElement) ? doc.activeElement : null;
  const focusAttr = active && focusable.find(([key]) => Object.prototype.hasOwnProperty.call(active.dataset || {}, key));
  const focusValue = focusAttr && active.dataset[focusAttr[0]];
  const saved = {};
  let focusKey = "", selStart = 0, selEnd = 0;
  const fields = root.querySelectorAll ? root.querySelectorAll("input, textarea, select") : [];
  for (const el of fields){
    const k = cardEditKey(el, editingDesc);
    if (!k) continue;
    saved[k] = el.value;
    if (doc && el === doc.activeElement){
      focusKey = k;
      if (el.setSelectionRange){
        selStart = el.selectionStart ?? el.value.length;
        selEnd = el.selectionEnd ?? el.value.length;
      }
    }
  }
  const scrollTop = root.scrollTop;
  render();
  if (typeof scrollTop === "number") root.scrollTop = scrollTop;
  if (focusAttr && (!doc.activeElement || doc.activeElement === doc.body)) {
    const controls = root.querySelectorAll?.(`[data-${focusAttr[1]}]`) || [];
    for (const control of controls) if (control.dataset[focusAttr[0]] === focusValue && !control.disabled && (!control.getClientRects || control.getClientRects().length)) { control.focus?.({preventScroll:true}); break; }
  }
  if (!Object.keys(saved).length) return;
  const after = root.querySelectorAll ? root.querySelectorAll("input, textarea, select") : [];
  for (const el of after){
    const k = cardEditKey(el, editingDesc);
    if (!k || !(k in saved)) continue;
    if (el.value !== saved[k]) el.value = saved[k];
    if (typeof el.matches === "function" && el.matches("[data-lane-select]") && syncLanePicker)
      syncLanePicker(el);
    if (k === focusKey){
      el.focus?.();
      if (el.setSelectionRange && el.type !== "select-one"){
        try { el.setSelectionRange(selStart, selEnd); } catch { /* ignore */ }
      }
    }
  }
}

/* ---------- card actions (pure) ---------- */

/* Card buttons are icon-only. An owner card keeps pin and a ⋮ that opens the
   menu; a received card keeps pin and Leave, since two actions need no menu
   (plan D2). The lane wording only reaches aria-label and title. */
export function cardActionsHTML(n, ctx = {}){
  const icons = ctx.icons || {};
  const pinned = !!ctx.pinned;
  const pin = `<button class="pin" data-pin-action="${esc(n.id)}" aria-label="${pinned ? "unpin" : "pin"}">${pinned ? (icons.ICON_UNPIN || "") : (icons.ICON_PIN || "")}</button>`;
  if (n.shared){
    // An empty label means the chat cannot be left: general and a live direct chat.
    const label = esc(ctx.leaveLabel ?? LEAVE_LABEL_DEFAULT);
    if (!label) return `<div class="actions roundactions">${pin}</div>`;
    return `<div class="actions roundactions">${pin}<button class="leave" data-card-leave="${esc(n.id)}" aria-label="${label}" title="${label}">${icons.ICON_TRASH || ""}</button></div>`;
  }
  const expanded = ctx.menuOpen ? "true" : "false";
  return `<div class="actions roundactions">${pin}<button class="more" data-card-menu="${esc(n.id)}" aria-label="More actions for ${esc(n.title)}" title="More actions" aria-haspopup="menu" aria-expanded="${expanded}">${icons.ICON_MENU_DOTS || ""}</button></div>`;
}

/* Rows of the ⋮ menu, in plan order (D5). Share is shown only with a team
   server; End only while the chat is live; Delete is last and red. */
export function cardMenuHTML(n, ctx = {}){
  const icons = ctx.icons || {};
  const id = esc(n.id);
  const archived = !!ctx.archived;
  let html = "";
  if (ctx.canShare) html += menuButtonHTML({ attrs: `data-card-share="${id}"`, label: "Share…", icon: icons.SHARE_ICON || "" });
  html += menuButtonHTML({ attrs: `data-card-collapse="${id}"`, label: "Collapse steps", icon: icons.ICON_FOLD || "" });
  if (!n.ended_at) html += menuButtonHTML({ attrs: `data-exit="${id}"`, label: "End…", icon: icons.ICON_END || "" });
  html += menuButtonHTML({ attrs: `data-arch-action="${id}"`, label: archived ? "Restore" : "Archive", icon: (archived ? icons.ICON_RESTORE : icons.ICON_ARCHIVE) || "" });
  html += menuSepHTML();
  html += menuButtonHTML({ attrs: `data-trash="${id}"`, label: "Delete…", icon: icons.ICON_TRASH || "", danger: true });
  return html;
}

/* ---------- factory ---------- */

export function createCardsFeature(deps){
  const d = deps || {};
  const tabs = d.roots?.tabs;
  const list = d.roots?.list;
  const doc = d.document || (typeof document !== "undefined" ? document : null);
  const CSSRef = d.CSS || (typeof CSS !== "undefined" ? CSS : { escape: s => s });
  const setIntervalFn = d.setInterval || setInterval;
  const clearIntervalFn = d.clearInterval || clearInterval;

  let cardTimeFlip = 0;
  let pinDragging = false;
  let pinDragEl = null;
  let cardSwipe = null;
  let ageTimer = null;
  let bound = false;
  let activityFolds = readActivityFolds(d.storage);
  let lastRenderedTab = null;
  const cleanups = [];
  /* The ⋮ menu is one popover in the panel, open for at most one card. */
  let menuFor = "";
  const popMenu = createPopoverMenu(doc);
  const menuPanel = d.roots?.panel || list?.parentNode || null;

  const icons = d.icons || {};
  const escape = d.esc || esc;
  const ageFn = d.ageText || ageText;
  /* Same escape-first md() as chat details — prefer import; allow inject for tests. */
  const markdown = d.md || md;

  function g(name, fallback){
    const v = d[name];
    return typeof v === "function" ? v() : (v !== undefined ? v : fallback);
  }
  function set(name, value){
    const fn = d["set" + name[0].toUpperCase() + name.slice(1)];
    if (typeof fn === "function") fn(value);
  }

  function nodeById(id){
    if (typeof d.nodeById === "function") return d.nodeById(id);
    return (g("nodes", []) || []).find(n => n.id === id);
  }

  function isArchived(id){ return isArchivedMod(id, g("archived", [])); }
  function isPinned(id){ return isPinnedMod(id, g("pinned", [])); }
  function sharedViews(){ return d.sharedTab?.activities ? d.sharedTab.activities() : []; }
  function sharedGroups(){ return d.sharedTab?.groups ? d.sharedTab.groups() : []; }
  function pinnedCount(){
    return pinnedLiveCount(g("pinned", []), [...g("nodes", []), ...sharedViews().map(view => ({id:sharedActivityId(view)}))]);
  }

  function railboxHTML(n){
    const color = d.laneColor ? d.laneColor(n.lane_id) : "";
    const name = d.laneName ? d.laneName(n.lane_id) : (n.lane_id || "");
    return `<div class="railbox">
      <div class="railrow"><span class="k">Journey:</span>
        <span class="laneswatch" style="background:${escape(color)}"></span>
        <span>${escape(name)}</span></div>
    </div>`;
  }

  function laneBackground(color) {
    if (typeof color !== "string" || !/^#[0-9a-f]{6}$/.test(color)) return "";
    return ` style="background:${escape(color)}"`;
  }
  function cardHTML(n){
    if (n.shared) {
      const view = n.shared;
      const pinned = isPinned(n.id);
      const selected = d.sharedTab?.selected?.() === n.id;
      const title = n.hubLabel || view.title || "Untitled chat";
      const status = n.hubStatus || sharedCardStatus(view);
      const indent = n.laneIndent ? " lane-indent" : "";
      return `<div class="card shared-card ${selected ? "selected" : ""} ${g("actionCard", "") === n.id ? "actions-open" : ""}${indent}" ${g("cardTab", "current") === "pinned" ? 'draggable="true"' : ""} id="card-${escape(n.id)}">
        <span class="stripe"${laneBackground(n.laneColor)}></span><button class="go" data-open="${escape(n.id)}" aria-label="open ${escape(title)}${n.hubAbout ? ", " + escape(n.hubAbout) : ""}${n.hubUpdate ? ", needs to update" : ""}"></button>
        <div class="row1"><span class="agent-logo" title="${escape(n.hubAbout || "Shared activity")}">${(n.hubKind === "direct" ? icons.ICON_PERSON : icons.ICON_USERS) || ""}</span><span class="title">${escape(title)}</span>${pinned ? `<span class="pinflag" aria-label="pinned">${icons.ICON_PIN || ""}</span>` : ""}${view.unread ? '<span class="activity-unread" aria-label="unread"></span>' : view.unreadUnknown ? '<span title="Unread status unavailable" aria-label="Unread status unavailable">?</span>' : ""}</div>
        ${status ? `<div class="status">${escape(status)}</div>` : ""}${cardActionsHTML(n, { icons, pinned, leaveLabel: d.leaveLabel?.(n.id) })}</div>`;
    }
    const desc = n.description || n.prompt || "";
    const pinned = isPinned(n.id);
    const sel = g("sel", "");
    const expanded = g("expanded", new Set());
    const actionCard = g("actionCard", "");
    const editingDesc = g("editingDesc", "");
    const editingTitle = g("editingTitle", "");
    const editingTitleScope = g("editingTitleScope", "");
    const cardTab = g("cardTab", "current");
    const agentLogo = d.agentLogo || (() => "");
    const laneSelectHTML = d.laneSelectHTML || (() => "");
    const flip = cardTimeFlip;
    return `
    <div class="card ${cardState(n)} ${sel === n.id ? "selected" : ""} ${expanded.has(n.id) ? "expanded" : ""} ${!n.lane_id ? "lane-edit" : ""} ${actionCard === n.id ? "actions-open" : ""} ${editingDesc === n.id ? "editing" : ""} ${editingTitle === n.id && editingTitleScope === "cards" ? "title-editing" : ""}" ${cardTab === "pinned" ? 'draggable="true" ' : ""}id="card-${escape(n.id)}">
      <span class="stripe" style="background:${escape(d.laneColor ? d.laneColor(n.lane_id) : "")}"></span>
      <button class="go" data-open="${escape(n.id)}" aria-label="open ${escape(n.title)}"></button>
      <div class="row1">
        <span class="agent-logo" title="${escape(n.agent || "agent")}">${agentLogo(n.agent)}</span>
        ${editingTitle === n.id && editingTitleScope === "cards"
          ? `<input class="title-edit" data-title-input="${escape(n.id)}" value="${escape(n.title)}">`
          : `<span class="title" data-title="${escape(n.id)}">${escape(n.title)}</span>`}
        <button class="save-desc" data-save-desc="${escape(n.id)}" aria-label="save description">${icons.ICON_CHECK || ""}</button>
        ${pinned ? `<span class="pinflag" title="pinned" aria-label="pinned">${icons.ICON_PIN || ""}</span>` : ""}
        ${d.sharedTab?.ownerUnread?.(n.id) ? '<span class="activity-unread" aria-label="unread"></span>' : ""}
        ${d.sharedTab?.ownerUnreadStatus?.(n.id) === "unknown" ? '<span title="Unread status unavailable" aria-label="Unread status unavailable">?</span>' : ""}
        <button class="chev" data-x="${escape(n.id)}" aria-label="summary">&#8250;</button>
      </div>
      <div class="status">${cardStatusHTML(n, flip, { escape, ageFn, statusText, selectedId: sel, seenAt: g("readySeen", {}) })}</div>
      ${!n.lane_id ? `<div class="lanebox" data-card-lane="${escape(n.id)}">
        <div class="lanepick">
          <span class="laneswatch"></span>
          ${laneSelectHTML("", true)}
          <p class="laneshare" data-lane-share hidden></p>
        </div>
        <input data-lane-new="${escape(n.id)}" hidden placeholder="New lane name">
      </div>` : railboxHTML(n)}
      <div class="summary" data-desc="${escape(n.id)}">${desc ? markdown(desc) : "No description yet."}</div>
      <textarea class="descbox" data-desc-input="${escape(n.id)}">${escape(desc)}</textarea>
      ${cardActionsHTML(n, { icons, pinned, menuOpen: menuFor === n.id })}
    </div>`;
  }

  function renderCardTabs(){
    if (!tabs) return;
    const laneFilter = g("laneFilter", "");
    const cardTab = g("cardTab", "current");
    const nodes = g("nodes", []);
    const archived = g("archived", []);
    const sel = g("sel", "");
    const currentCount = cardTabCount(nodes, {
      archivedTab: false, laneFilter, selectedId: sel, archived,
    });
    const archivedCount = cardTabCount(nodes, {
      archivedTab: true, laneFilter, selectedId: sel, archived,
    });
    const color = laneFilter && d.laneColor ? d.laneColor(laneFilter) : "";
    const name = laneFilter && d.laneName ? d.laneName(laneFilter) : "";
    let extra = "";
    if (d.sharedTab) extra = d.sharedTab.tabHTML(cardTab === "shared");
    const html = cardTabsHTML({
      cardTab,
      laneFilter,
      laneColor: color,
      laneName: name,
      currentCount,
      archivedCount,
      pinnedCount: pinnedCount(),
      escape, extra,
    });
    const previous = tabs.querySelector?.(`[data-tab="${cardTab}"]`);
    const focused = tabs.contains?.(doc?.activeElement) ? doc.activeElement.dataset.tab : "";
    const scroll = tabs.scrollLeft;
    const changed = tabs.innerHTML !== html;
    let keepVisible = false;
    if (previous && changed) {
      const strip = tabs.getBoundingClientRect();
      const item = previous.getBoundingClientRect();
      keepVisible = item.left >= strip.left && item.right <= strip.right;
    }
    if (changed) {
      tabs.innerHTML = html;
      if (focused) tabs.querySelector?.(`[data-tab="${focused}"]`)?.focus({preventScroll:true});
      tabs.scrollLeft = scroll;
    }
    const selected = tabs.querySelector?.(`[data-tab="${cardTab}"]`);
    if (selected && (lastRenderedTab !== cardTab || !previous || keepVisible)) {
      const strip = tabs.getBoundingClientRect();
      const item = selected.getBoundingClientRect();
      if (item.left < strip.left) tabs.scrollLeft += item.left - strip.left;
      else if (item.right > strip.right) tabs.scrollLeft += item.right - strip.right;
    }
    lastRenderedTab = cardTab;
  }

  /* Runs on both poll branches, including the 304 short-circuit that is
     supposed to make an unchanged fleet nearly free — so it is driven by the
     cards actually in the DOM, not by the fleet. The card's element id is
     "card-" + the raw node id, so it round-trips without CSS.escape. */
  const CARD_ID_PREFIX = "card-";
  function updateCardAges(animate = false){
    const cards = list?.querySelectorAll?.(".card");
    if (!cards || !cards.length) return;
    const byId = new Map((g("nodes", []) || []).map(n => [n.id, n]));
    for (const card of cards){
      const n = byId.get(String(card.id || "").slice(CARD_ID_PREFIX.length));
      if (!n) continue;
      const time = card.querySelector?.(".time");
      if (!time) continue;
      const next = cardTimeText(n, cardTimeFlip, ageFn);
      if (time.textContent !== next) {
        time.textContent = next;
        if (animate) {
          time.classList.remove("roll-dn", "roll-up");
          void time.offsetWidth;
          time.classList.add("roll-dn");
        }
      }
      /* Guarded like the text above it: an attribute write per card per tick
         is style invalidation for a value that changes once a minute. */
      const title = cardTimeTitle(n, ageFn);
      if (time.title !== title) time.title = title;
    }
  }

  /* Repaint the volatile half of a list the DOM already holds: each card's
     state class and status line, then the order those states imply. No HTML is
     parsed, no element is destroyed — so the open editors, the loaded
     thumbnails and the scroll position all survive untouched, and
     withCardEditsPreserved has nothing to put back. */
  function patchCards(cardArr, foldList){
    if (!list) return;
    const byId = new Map([...(foldList || []), ...(cardArr || [])].map(n => [n.id, n]));
    const cards = list.querySelectorAll?.(".card") || [];
    for (const el of cards){
      const n = byId.get(String(el.id || "").slice(CARD_ID_PREFIX.length));
      if (!n || n.shared) continue;
      const state = cardState(n);
      for (const s of CARD_STATES) if (s !== state) el.classList?.remove?.(s);
      el.classList?.add?.(state);
      const status = el.querySelector?.(".status");
      if (!status) continue;
      const next = cardStatusHTML(n, cardTimeFlip, {
        escape, ageFn, statusText, selectedId: g("sel", ""), seenAt: g("readySeen", {}),
      });
      if (status.innerHTML !== next) status.innerHTML = next;
    }
    /* Every child, not just the cards: the fold button and the empty state
       hold slots too. Structural children have no id, so several can key as
       "" — permuteSlots never moves them, which leaves them in the same slots
       on both sides and reorderPlan reads that as already in place. */
    const children = Array.from(list.children || []);
    const current = children.map(el => el.id || "");
    const byKey = new Map(children.map(el => [el.id || "", el]));
    const keys = arr => (arr || []).map(n => CARD_ID_PREFIX + n.id);
    /* The fold cards and the main cards are two independently tiered blocks;
       everything else in #cardlist is structure and stays in its slot. */
    let desired = permuteSlots(current, keys(foldList));
    desired = permuteSlots(desired, keys(cardArr));
    for (const mv of reorderPlan(current, desired)){
      const el = byKey.get(mv.key);
      if (el) list.insertBefore?.(el, (mv.before && byKey.get(mv.before)) || null);
    }
    updateCardAges();
  }

  // hubSectionHTML is a server section: its header, then each entry. An entry
  // with a subscription is the received card; the others are open buttons (G5).
  function hubSectionHTML(section){
    const folded = activityFolds.has(section.key);
    let out = hubHeaderHTML(section, folded, { icons });
    if (folded) return out;
    for (const entry of [...section.rooms, ...section.people]) {
      if (entry.activityId) {
        const view = sharedViews().find(item => sharedActivityId(item) === entry.activityId);
        if (view) out += cardHTML({ id: entry.activityId, shared: view, hubKind: entry.kind, hubLabel: entry.label, hubStatus: hubStatusText(section, entry), hubAbout: hubKindText(section, entry), hubUpdate: entry.needsUpdate });
      } else {
        out += hubEntryHTML(entry, { icons });
      }
    }
    return out;
  }

  // Joins and direct chats are sent once: a click on the same entry while its
  // request is pending is ignored.
  const hubPendingKeys = new Set();
  function hubOpenClick(ds){
    const key = ds.hubKind + "/" + ds.hubServer + "/" + ds.hubId;
    if (hubPendingKeys.has(key)) return;
    hubPendingKeys.add(key);
    const pending = ds.hubKind === "direct" ? d.sharedTab?.hubDirect?.(ds.hubServer, ds.hubId) : d.sharedTab?.hubJoin?.(ds.hubServer, ds.hubId);
    const release = () => hubPendingKeys.delete(key);
    Promise.resolve(pending).then(release, release);
  }

  /* A rebuild can drop the ⋮ the menu is anchored to; close the menu then. */
  function renderCards(){
    renderCardsNow();
    syncMenuToCards();
  }

  function renderCardsNow(){
    if (pinDragging) return;
    let cardTab = g("cardTab", "current");
    const nextTab = resolvePinnedTabFallback(cardTab, pinnedCount());
    if (nextTab !== cardTab){
      cardTab = nextTab;
      set("cardTab", cardTab);
    }
    const nodes = g("nodes", []) || [];
    if (cardTab === "shared" && sharedViews().length === 0) {
      cardTab = "current";
      set("cardTab", cardTab);
    }
    const pinned = g("pinned", []);
    const archived = g("archived", []);
    const laneFilter = g("laneFilter", "");
    const sel = g("sel", "");
    let attnFoldOpen = g("attnFoldOpen", false);
    const vis = visibleCardLists(nodes, {
      cardTab, pinned, archived, laneFilter, selectedId: sel,
    });
    const cardArr = cardTab === "pinned" && d.sharedTab?.activities
      ? sharedPinnedOrder(nodes, sharedViews(), pinned) : cardTab === "shared" ? [] : vis.list;
    const foldList = vis.foldList;
    if (!foldList.length){
      attnFoldOpen = false;
      set("attnFoldOpen", false);
    }
    const expanded = g("expanded", new Set());
    const groups = cardTab === "current" || cardTab === "shared" ? sharedGroups() : [];
    const hub = cardTab === "current" || cardTab === "shared" ? (d.sharedTab?.hub?.() || []) : [];
    const activityShape = JSON.stringify([groups, hub, [...activityFolds],
      cardArr.filter(item => item.shared).map(item => item.shared), d.sharedTab?.selected?.() || "",
      Boolean(d.sharedTab?.mineUnread?.()), Boolean(d.sharedTab?.mineUnknown?.()), [...cardArr, ...foldList].filter(item => !item.shared).map(item => [item.id, d.sharedTab?.ownerUnread?.(item.id), d.sharedTab?.ownerUnreadStatus?.(item.id)]).sort((a,b) => a[0].localeCompare(b[0]))]);
    const sig = activityShape + computeCardsSignature({
      list: cardArr, foldList, sel, expanded, cardTab, laneFilter,
      attnFoldOpen,
      bookmarksLen: (g("bookmarks", []) || []).length,
      lanes: g("lanes", []),
      pinned,
      actionCard: g("actionCard", ""),
      editingDesc: g("editingDesc", ""),
      editingTitle: g("editingTitle", ""),
    });
    const shapeSig = activityShape + cardShapeSignature({
      list: cardArr, foldList, sel, expanded, cardTab, laneFilter,
      attnFoldOpen,
      bookmarksLen: (g("bookmarks", []) || []).length,
      lanes: g("lanes", []),
      pinned,
      actionCard: g("actionCard", ""),
      editingDesc: g("editingDesc", ""),
      editingTitle: g("editingTitle", ""),
    });
    const prev = splitCardsSig(g("cardsSig", ""));
    const decision = cardsRenderPlan({
      sig, cardsSig: prev.full, shapeSig, cardsShapeSig: prev.shape, pinDragging: false,
    });
    if (decision === "ages"){ updateCardAges(); return; }
    set("cardsSig", packCardsSig(shapeSig, sig));
    if (decision === "patch"){ patchCards(cardArr, foldList); return; }
    renderCardTabs();
    const foldHtml = !foldList.length ? "" : (
      attnFoldButtonHTML(foldList.length, attnFoldOpen) +
      (attnFoldOpen ? foldList.map(cardHTML).join("") : "")
    );
    const editingDesc = g("editingDesc", "");
    withCardEditsPreserved(list, editingDesc, () => {
      if (!list) return;
      const hasActivities = Boolean(d.sharedTab?.activities);
      if (!hasActivities || (cardTab !== "current" && cardTab !== "shared")) {
        list.innerHTML = foldHtml + (cardArr.length ? cardArr.map(cardHTML).join("") : emptyCardsHTML({ laneFilter, cardTab }));
        return;
      }
      const header = (key, label, unread, unknown, lane) => {
        const kind = lane ? " lane-group lane-indent" : "";
        const swatch = lane ? `<span class="laneswatch"${laneBackground(lane.color)}></span>` : "";
        return `<button class="attnfold activity-group${kind} ${activityFolds.has(key) ? "" : "open"}" data-activity-group="${escape(key)}" aria-expanded="${!activityFolds.has(key)}">${swatch}<span class="foldlabel">${escape(label)}</span>${unread ? '<span class="activity-unread" aria-label="unread"></span>' : unknown ? '<span title="Unread status unavailable" aria-label="Unread status unavailable">?</span>' : ""}<span class="foldchev">&#8250;</span></button>`;
      };
      let html = "";
      if (cardTab === "current") {
        const mine = activityFolds.has("mine") ? cardArr.filter(hardAttention) : cardArr;
        html = header("mine", "Mine", Boolean(d.sharedTab?.mineUnread?.()), Boolean(d.sharedTab?.mineUnknown?.())) + foldHtml + (mine.length ? mine.map(cardHTML).join("") : (!cardArr.length && !foldList.length ? emptyCardsHTML({laneFilter, cardTab}) : ""));
      }
      for (const section of hub) html += hubSectionHTML(section);
      for (const group of groups) {
        const key = "owner/" + group.key;
        const lanes = group.lanes || [];
        // A folded owner hides its lane sub-groups too; its header still
        // summarises unread state across loose and lane chats.
        const all = [...group.items, ...lanes.flatMap(lane => lane.items)];
        html += header(key, group.label, all.some(item => item.unread), all.some(item => item.unreadUnknown));
        if (activityFolds.has(key)) continue;
        for (const lane of lanes) {
          const laneKey = "owner/" + lane.key;
          html += header(laneKey, lane.label, lane.items.some(item => item.unread), lane.items.some(item => item.unreadUnknown), lane);
          if (!activityFolds.has(laneKey)) html += lane.items.map(view => cardHTML({id:sharedActivityId(view), shared:view, laneColor:lane.color, laneIndent:true})).join("");
        }
        html += group.items.map(view => cardHTML({id:sharedActivityId(view),shared:view})).join("");
      }
      list.innerHTML = html || '<div class="empty">No shared activities yet.</div>';
    }, { document: doc, syncLanePicker: d.syncLanePicker });
    const waiting = nodes.filter(hardAttention).length;
    if (doc) doc.title = (waiting ? `(${waiting}) ` : "") + "scimux";
    if (list && d.syncLanePicker) {
      list.querySelectorAll?.("[data-lane-select]")?.forEach?.(d.syncLanePicker);
    }
  }

  function invalidate(){ set("cardsSig", ""); }

  function onTabsClick(e){
    if (e.target.closest("[data-clear-scope]")){
      if (typeof d.setLaneFilter === "function") d.setLaneFilter("");
      return;
    }
    const b = e.target.closest("[data-tab]");
    if (!b) return;
    set("cardTab", b.dataset.tab);
    set("actionCard", "");
    set("editingDesc", "");
    if (tabs) {
      tabs.querySelectorAll("button").forEach(x => x.classList.toggle("on", x === b));
    }
    invalidate();
    renderCards();
  }

  /* Opening a card as a tap does; the ⋮ menu's Share, Collapse and Leave use
     it first, so those act on the chat that is actually selected. */
  function openCard(id){
    set("actionCard", "");
    set("editingDesc", "");
    if (isSharedActivityId(id)) {
      d.sharedTab?.open?.(id);
      return;
    }
    if (typeof d.selectNode === "function") d.selectNode(id);
    if (typeof d.isDesktop === "function" ? !d.isDesktop() : false) {
      if (typeof d.setLevel === "function") d.setLevel(1);
    }
  }

  function menuCtx(n){
    return { icons, archived: isArchived(n.id), canShare: !!d.canShare?.() };
  }

  function openMenu(id){
    const n = nodeById(id);
    const trigger = list?.querySelector?.(`[data-card-menu="${CSSRef.escape(id)}"]`);
    const menu = popMenu.open({
      panel: menuPanel, anchor: trigger, trigger, offset: 150,
      className: "popmenu cardmenu", html: cardMenuHTML(n, menuCtx(n)),
      onClick: onMenuClick, onClose: onMenuClosed,
    });
    menu?.querySelector?.("button")?.focus?.();
  }

  /* Runs once per dismissal (Escape, outside tap, item, teardown). A replaced
     menu clears menuFor first, so it never reaches here. The overlay stays up,
     as after a long-press, so Escape can focus the ⋮ inside it. A caller that
     also dismisses the overlay clears actionCard before it closes the menu. */
  function onMenuClosed(){
    if (!menuFor) return;
    const id = menuFor;
    menuFor = "";
    invalidate();
    renderCards();
    const active = doc?.activeElement;
    if (g("actionCard", "") === id && (!active || active === doc.body)) {
      list?.querySelector?.(`[data-card-menu="${CSSRef.escape(id)}"]`)?.focus?.();
    }
  }

  /* An item dismisses the menu and the overlay, then runs the same branch the
     overlay button ran. */
  function onMenuClick(ev){
    const item = ev.target?.closest?.(CARD_MENU_ITEMS);
    if (!item) return;
    ev.stopPropagation?.();
    set("actionCard", "");
    popMenu.close();
    onListClick({ target: item });
  }

  /* An outside tap dismisses the menu and the overlay. */
  function onDocClick(e){
    if (!popMenu.shouldCloseForClick(e.target, { exclude: "[data-card-menu]" })) return;
    set("actionCard", "");
    popMenu.close();
  }

  function syncMenuToCards(){
    if (!menuFor || list?.querySelector?.(`[data-card-menu="${CSSRef.escape(menuFor)}"]`)) return;
    menuFor = "";
    set("actionCard", "");
    popMenu.close();
  }

  async function onListClick(e){
	const start = e.target.closest("[data-start-first]");
	if (start){
	  doc?.getElementById?.("plusbtn")?.click?.();
	  return;
	}
    if (e.target.closest("[data-attnfold]")){
      set("attnFoldOpen", !g("attnFoldOpen", false));
      invalidate();
      renderCards();
      return;
    }
    const group = e.target.closest("[data-activity-group]");
    if (group) {
      activityFolds = toggleActivityFold(d.storage, activityFolds, group.dataset.activityGroup);
      invalidate(); renderCards();
      list?.querySelector?.(`[data-activity-group="${CSSRef.escape(group.dataset.activityGroup)}"]`)?.focus?.();
      return;
    }
    const hubOpen = e.target.closest("[data-hub-open]");
    if (hubOpen) { hubOpenClick(hubOpen.dataset); return; }
    const hubNew = e.target.closest("[data-hub-new]");
    if (hubNew) { d.sharedTab?.hubNew?.(hubNew.dataset.hubNew); return; }
    const blocked = [["[data-save-desc]", "saveDesc"], ["[data-exit]", "exit"], ["[data-arch-action]", "archAction"], ["[data-trash]", "trash"]];
    for (const [selector, field] of blocked) {
      const control = e.target.closest(selector);
      if (control && isSharedActivityId(control.dataset[field])) return;
    }
    const save = e.target.closest("[data-save-desc]");
    if (save){
      const id = save.dataset.saveDesc;
      const ta = doc?.querySelector?.(`[data-desc-input="${CSSRef.escape(id)}"]`);
      const description = ta ? ta.value.trim() : "";
      const laneBox = doc?.querySelector?.(`[data-card-lane="${CSSRef.escape(id)}"]`);
      const laneChoice = laneBox && d.readLaneChoice
        ? d.readLaneChoice(laneBox.querySelector("[data-lane-select]"), laneBox.querySelector("[data-lane-new]"))
        : {};
      if (laneChoice.error){
        if (typeof d.fieldError === "function")
          d.fieldError(laneBox.querySelector("[data-lane-new]"), laneChoice.error);
        laneBox.querySelector("[data-lane-new]")?.focus();
        return;
      }
      const body = { description };
      if (laneChoice.laneID) body.lane_id = laneChoice.laneID;
      try {
        const n = await d.api(`/api/nodes/${encodeURIComponent(id)}`, {
          method: "PATCH",
          body: JSON.stringify(body),
        });
        if (laneChoice.lane && typeof d.uiMutate === "function") {
          const lanes = typeof d.laneList === "function" ? d.laneList() : g("lanes", []);
          d.uiMutate({ k: "lanes", lanes: [...lanes, laneChoice.lane] });
        }
        if (typeof d.updateLocalNode === "function") d.updateLocalNode(n);
        set("editingDesc", "");
        invalidate();
        if (typeof d.invalidateChatSig === "function") d.invalidateChatSig();
        if (typeof d.invalidateMapSig === "function") d.invalidateMapSig();
        renderCards();
        if (typeof d.renderChatHead === "function") d.renderChatHead();
        if (typeof d.renderMap === "function") d.renderMap();
      } catch (err) {
        if (typeof d.alert === "function") d.alert(err.message);
      }
      return;
    }
    const moreBtn = e.target.closest("[data-card-menu]");
    if (moreBtn){
      const id = moreBtn.dataset.cardMenu;
      if (menuFor === id){ set("actionCard", ""); popMenu.close(); return; }
      menuFor = "";
      popMenu.close();
      menuFor = id;
      set("actionCard", id);
      invalidate();
      renderCards();
      openMenu(id);
      return;
    }
    for (const [key, hook, shared] of CARD_ACTS){
      const btn = e.target.closest(`[data-${key.replace(/[A-Z]/g, c => "-" + c.toLowerCase())}]`);
      if (!btn) continue;
      const id = btn.dataset[key];
      if (isSharedActivityId(id) !== shared) return;
      openCard(id);
      if (typeof d[hook] === "function") d[hook](id);
      return;
    }
    const pinBtn = e.target.closest("[data-pin-action]");
    if (pinBtn){
      const id = pinBtn.dataset.pinAction;
      if (isSharedActivityId(id) && !sharedViews().some(view => sharedActivityId(view) === id)) return;
      if (typeof d.uiMutate === "function")
        d.uiMutate({ k: isPinned(id) ? "unpin" : "pin", id });
      set("actionCard", "");
      invalidate();
      renderCards();
      return;
    }
    const endt = e.target.closest("[data-exit]");
    if (endt){
      set("actionCard", "");
      if (typeof d.exitThread === "function") d.exitThread(endt.dataset.exit);
      return;
    }
    const arch = e.target.closest("[data-arch-action]");
    if (arch){
      const id = arch.dataset.archAction;
      if (typeof d.uiMutate === "function")
        d.uiMutate({ k: isArchived(id) ? "unarch" : "arch", id });
      set("actionCard", "");
      invalidate();
      renderCards();
      return;
    }
    const trash = e.target.closest("[data-trash]");
    if (trash){
      const id = trash.dataset.trash;
      const n = nodeById(id);
      if (!n) return;
      const instance = n.instance_id || "";
      if (!instance && d.requireChatIdentity) {
        d.alert?.("This chat's identity is unavailable. Reconnect before removing it.");
        return;
      }
      const msg = n.adopted
        ? `Remove "${n.title}" from scimux? Its saved history will be archived and the retired external tmux session will keep running.`
        : `Remove "${n.title}" and close its running session/link?`;
      if (typeof d.confirm === "function" ? !d.confirm(msg) : !confirm(msg)) return;
      try {
        await d.api(`/api/nodes/${encodeURIComponent(id)}${instance ? `?chat_instance=${encodeURIComponent(instance)}` : ""}`, { method: "DELETE" });
        const current = nodeById(id);
        if (current && (current.instance_id || "") !== instance) return;
        if (isArchived(id) && typeof d.uiMutate === "function") d.uiMutate({ k: "unarch", id });
        if (isPinned(id) && typeof d.uiMutate === "function") d.uiMutate({ k: "unpin", id });
        if (typeof d.removeNode === "function") d.removeNode(id);
        else {
          /* shell mutates nodes array */
        }
        if (g("sel", "") === id) {
          if (typeof d.selectNode === "function") d.selectNode("");
          else set("sel", "");
        }
        set("actionCard", "");
        set("editingDesc", "");
        if (typeof d.invalidateStateEtag === "function") d.invalidateStateEtag();
        invalidate();
        if (typeof d.invalidateChatSig === "function") d.invalidateChatSig();
        if (typeof d.invalidateMapSig === "function") d.invalidateMapSig();
        renderCards();
        if (typeof d.renderChatHead === "function") d.renderChatHead();
        if (typeof d.renderMap === "function") d.renderMap();
        if (typeof d.scheduleTick === "function") d.scheduleTick();
      } catch (err) {
        if (typeof d.alert === "function") d.alert(err.message);
      }
      return;
    }
    const activeCard = e.target.closest(".card.actions-open");
    if (activeCard){
      const id = activeCard.querySelector(".go")?.dataset.open;
      if (id && g("actionCard", "") === id){
        set("actionCard", "");
        invalidate();
        renderCards();
        return;
      }
    }
    const x = e.target.closest("[data-x]");
    if (x){
      const id = x.dataset.x;
      const expanded = g("expanded", new Set());
      if (expanded.has(id)) expanded.delete(id); else expanded.add(id);
      set("actionCard", "");
      invalidate();
      renderCards();
      return;
    }
    const go = e.target.closest("[data-open]");
    if (go) openCard(go.dataset.open);
  }

  function onTouchStart(e){
    const card = e.target.closest(".card");
    const id = card?.querySelector(".go")?.dataset.open;
    if (!id || card.classList.contains("expanded") || card.classList.contains("editing")) return;
    const t = e.touches[0];
    cardSwipe = { id, x: t.clientX, y: t.clientY };
  }
  function onTouchEnd(e){
    if (!cardSwipe) return;
    const t = e.changedTouches[0], dx = t.clientX - cardSwipe.x, dy = t.clientY - cardSwipe.y;
    const id = cardSwipe.id;
    cardSwipe = null;
    if (cardSwipeOpensActions(dx, dy)){
      set("actionCard", id);
      set("editingDesc", "");
      invalidate();
      renderCards();
    }
  }

  function onDragStart(e){
    if (g("cardTab", "current") !== "pinned") return;
    const card = e.target.closest(".card");
    if (!card || card.classList.contains("editing") || card.classList.contains("title-editing")) return;
    pinDragging = true;
    pinDragEl = card;
    card.classList.add("dragging");
    try { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", ""); } catch { /* ignore */ }
  }
  function onDragOver(e){
    if (!pinDragging || !pinDragEl) return;
    e.preventDefault();
    const over = e.target.closest(".card");
    if (!over || over === pinDragEl) return;
    const r = over.getBoundingClientRect();
    const after = e.clientY > r.top + r.height / 2;
    over.parentNode.insertBefore(pinDragEl, after ? over.nextSibling : over);
  }
  function onDrop(e){ if (pinDragging) e.preventDefault(); }
  function onDragEnd(){
    if (!pinDragging) return;
    const order = [...(list?.querySelectorAll?.(".card") || [])]
      .map(c => c.querySelector(".go")?.dataset.open).filter(Boolean);
    pinDragEl?.classList.remove("dragging");
    pinDragEl = null;
    pinDragging = false;
    const next = pinOrderAfterDrag(order, g("pinned", []));
    if (typeof d.uiMutate === "function") d.uiMutate({ k: "pin-order", pinned: next });
    invalidate();
    renderCards();
  }

  function bind(){
    if (bound) return;
    bound = true;
    if (tabs) {
      tabs.addEventListener("click", onTabsClick);
      cleanups.push(() => tabs.removeEventListener("click", onTabsClick));
    }
    if (list) {
      list.addEventListener("click", onListClick);
      cleanups.push(() => list.removeEventListener("click", onListClick));
      list.addEventListener("touchstart", onTouchStart, { passive: true });
      cleanups.push(() => list.removeEventListener("touchstart", onTouchStart));
      list.addEventListener("touchend", onTouchEnd, { passive: true });
      cleanups.push(() => list.removeEventListener("touchend", onTouchEnd));
      list.addEventListener("dragstart", onDragStart);
      cleanups.push(() => list.removeEventListener("dragstart", onDragStart));
      list.addEventListener("dragover", onDragOver);
      cleanups.push(() => list.removeEventListener("dragover", onDragOver));
      list.addEventListener("drop", onDrop);
      cleanups.push(() => list.removeEventListener("drop", onDrop));
      list.addEventListener("dragend", onDragEnd);
      cleanups.push(() => list.removeEventListener("dragend", onDragEnd));
    }
    if (typeof d.longpress === "function" && list) {
      const titleCleanup = d.longpress(list, ".card .title", el => {
        if (el.dataset.title && !isSharedActivityId(el.dataset.title) && typeof d.startTitleEdit === "function") d.startTitleEdit(el.dataset.title, "cards");
      });
      if (typeof titleCleanup === "function") cleanups.push(titleCleanup);
      const cardCleanup = d.longpress(list, ".card", (el, ev) => {
        if (el.classList.contains("expanded") || el.closest(".editing")) return;
        if (ev?.target?.closest(".title,input,textarea,select,button")) return;
        const id = el.querySelector(".go")?.dataset.open;
        const n = id && nodeById(id);
        if (!n && !sharedViews().some(view => sharedActivityId(view) === id)) return;
        set("actionCard", g("actionCard", "") === id ? "" : id);
        set("editingDesc", "");
        invalidate();
        renderCards();
      });
      if (typeof cardCleanup === "function") cleanups.push(cardCleanup);
      const summaryCleanup = d.longpress(list, ".summary", el => {
        const id = el.dataset.desc;
        if (!id || isSharedActivityId(id)) return;
        const expanded = g("expanded", new Set());
        expanded.add(id);
        set("actionCard", "");
        set("editingDesc", id);
        invalidate();
        renderCards();
        const t = d.setTimeout || setTimeout;
        t(() => {
          const input = doc?.querySelector?.(`[data-desc-input="${CSSRef.escape(id)}"]`);
          if (input) focusAtEnd(input);
        }, 0);
      });
      if (typeof summaryCleanup === "function") cleanups.push(summaryCleanup);
    }
    doc?.addEventListener?.("click", onDocClick);
    cleanups.push(() => {
      doc?.removeEventListener?.("click", onDocClick);
      menuFor = "";
      popMenu.close();
    });
    ageTimer = setIntervalFn(() => {
      cardTimeFlip++;
      updateCardAges(true);
    }, CARD_TIME_SWAP_MS);
    cleanups.push(() => { if (ageTimer != null) clearIntervalFn(ageTimer); ageTimer = null; });
  }

  function destroy(){
    while (cleanups.length) {
      try { cleanups.pop()(); } catch { /* ignore */ }
    }
    bound = false;
    pinDragging = false;
    pinDragEl = null;
    cardSwipe = null;
  }

  return {
    render: renderCards,
    updateAges: updateCardAges,
    bind,
    destroy,
    invalidate,
  };
}
