/* find-nav.js — the Universal Find focus, selection and visit state machine.
 *
 * Pure: state in, { state, effects } out. The shell (search.js, wired in G7)
 * applies the effects to the DOM and to the network; this module never touches
 * either, nor any storage, nor a timer.
 *
 * Zones (U-2): field | list | preview. Exactly one zone is active, and the
 * highlight() of each element says whether it carries the active teal, the
 * muted style of the previewed row, or nothing. The preview zone exists only
 * on wide layouts. Every request carries a number (req) and the query and
 * generation it belongs to; an answer applies only if it is the outstanding
 * request, so a late page of an older query or generation never repaints.
 */

export const ZONE_FIELD = "field";
export const ZONE_LIST = "list";
export const ZONE_PREVIEW = "preview";

/* Rows before the end of the loaded list at which the next page is requested. */
export const PREFETCH = 5;

const NAV_EFFECT = Object.freeze({ focus: "focus", show: "show", jump: "jump", preview: "preview",
  download: "download", close: "close", append: "append", caret: "caret", search: "search",
  page: "page", chooser: "chooser", navigate: "navigate", restore: "restore", originGone: "origin-removed" });

export function createNav({ wide = false } = {}) {
  return {
    zone: ZONE_FIELD, wide: !!wide, query: "", req: 0, qreq: 0, gen: 0, pending: 0, paging: false,
    cursor: "", rows: [], selected: 0, scroll: 0, status: "", chooser: null, composing: false,
    returnTo: null, wantSelected: null, wantScroll: null,
  };
}

const none = (state) => ({ state, effects: [] });
const eff = (type, extra = {}) => ({ type, ...extra });

/* highlight: which element carries the active teal, which is muted, which is idle. */
export function highlight(state) {
  return {
    field: state.zone === ZONE_FIELD ? "active" : "idle",
    row: state.zone === ZONE_LIST ? "active" : state.zone === ZONE_PREVIEW ? "muted" : "idle",
    preview: state.zone === ZONE_PREVIEW ? "active" : "idle",
    action: state.zone === ZONE_PREVIEW ? "active" : "idle",
  };
}

function setZone(state, zone) {
  return { ...state, zone, chooser: zone === ZONE_FIELD ? state.chooser : null };
}

const isPrintable = (ev) => typeof ev.key === "string" && [...ev.key].length === 1 && !ev.ctrlKey && !ev.metaKey && !ev.altKey;

/* moveTo selects row i (clamped) and asks for the next page near the end. */
function moveTo(state, i, effects) {
  const selected = Math.max(0, Math.min(i, state.rows.length - 1));
  let next = { ...state, selected };
  if (state.rows.length - 1 - selected <= PREFETCH) {
    const fetched = fetchPage(next);
    next = fetched.state;
    effects.push(...fetched.effects);
  }
  effects.push(eff(NAV_EFFECT.show, { row: selected }));
  return { state: next, effects };
}

/* fetchPage asks for the next page once: never two outstanding requests. */
export function fetchPage(state) {
  if (!state.cursor || state.pending) return none(state);
  const req = state.req + 1;
  const next = { ...state, req, pending: req, paging: true };
  return { state: next, effects: [eff(NAV_EFFECT.page, { req, qreq: state.qreq, gen: state.gen, cursor: state.cursor })] };
}

/* startQuery begins a new answer for query text: the list restarts at the top. */
export function startQuery(state, query) {
  const req = state.req + 1;
  const next = { ...state, req, qreq: req, query, pending: req, paging: false, cursor: "", rows: [], selected: 0, scroll: 0 };
  return { state: next, effects: [eff(NAV_EFFECT.search, { req, query })] };
}

/* answer applies one response. A response of a superseded request is ignored; a
   results_changed response restarts the same query at the top. */
export function answer(state, { req, gen, status = "ok", kinds = [], next = "" }) {
  if (req !== state.pending) return { state, effects: [], stale: true };
  if (status === "results_changed") {
    return { ...startQuery(state, state.query), stale: false };
  }
  if (state.paging && gen !== state.gen) return { state, effects: [], stale: true };
  const rows = state.paging ? state.rows.concat(kinds.map((kind) => ({ kind }))) : kinds.map((kind) => ({ kind }));
  let selected = state.selected;
  let scroll = state.scroll;
  if (!state.paging && state.wantSelected !== null) {
    selected = Math.max(0, Math.min(state.wantSelected, rows.length - 1));
    scroll = state.wantScroll ?? 0;
  }
  return {
    state: { ...state, gen: state.paging ? state.gen : gen, rows, cursor: next, pending: 0, paging: false,
      status, selected, scroll, wantSelected: null, wantScroll: null },
    effects: [],
    stale: false,
  };
}

/* scrolledTo reports the last visible row; near the end the next page is requested. */
export function scrolledTo(state, { scroll, lastVisible }) {
  const next = { ...state, scroll };
  if (state.rows.length - 1 - lastVisible <= PREFETCH) return fetchPage(next);
  return none(next);
}

/* onKey is the list, preview and field keys, and the chooser's keys while it is open. */
export function onKey(state, ev) {
  if (ev.isComposing || state.composing) return none(state);
  if (state.chooser) {
    const chosen = chooserKey(state, ev);
    if (chosen) return chosen;
  }
  if (state.zone === ZONE_FIELD) return fieldKey(state, ev);
  if (state.zone === ZONE_LIST) return listKey(state, ev);
  return previewKey(state, ev);
}

function chooserKey(state, ev) {
  const ch = state.chooser;
  const last = ch.values.length - 1;
  if (ev.key === "ArrowDown") return none({ ...state, chooser: { ...ch, index: Math.min(ch.index + 1, last) } });
  if (ev.key === "ArrowUp") return none({ ...state, chooser: { ...ch, index: Math.max(ch.index - 1, 0) } });
  if (ev.key === "Enter") {
    if (last < 0) return none(state);
    return { state: { ...state, chooser: null }, effects: [eff(NAV_EFFECT.chooser, { key: ch.key, value: ch.values[ch.index] })] };
  }
  if (ev.key === "Escape") return { state: { ...state, chooser: null }, effects: [] };
  return null;
}

function fieldKey(state, ev) {
  if (ev.key === "ArrowDown" && state.rows.length > 0) {
    return moveTo(setZone(state, ZONE_LIST), 0, [eff(NAV_EFFECT.focus, { zone: ZONE_LIST })]);
  }
  if (ev.key === "Escape") return { state, effects: [eff(NAV_EFFECT.close)] };
  return none(state);
}

function listKey(state, ev) {
  if (isPrintable(ev)) return typeInto(state, ev.key);
  switch (ev.key) {
    case "ArrowDown": return state.rows.length ? moveTo(state, state.selected + 1, []) : none(state);
    case "ArrowUp":
      if (state.selected > 0) return moveTo(state, state.selected - 1, []);
      return { state: setZone(state, ZONE_FIELD), effects: [eff(NAV_EFFECT.focus, { zone: ZONE_FIELD }), eff(NAV_EFFECT.caret, { at: "end" })] };
    case "Enter": return state.rows.length ? { state, effects: [eff(NAV_EFFECT.jump, { row: state.selected })] } : none(state);
    case "ArrowRight":
      if (!state.wide || !state.rows.length) return none(state);
      return { state: setZone(state, ZONE_PREVIEW), effects: [eff(NAV_EFFECT.focus, { zone: ZONE_PREVIEW }), eff(NAV_EFFECT.preview, { row: state.selected })] };
    case "Escape": return { state, effects: [eff(NAV_EFFECT.close)] };
    default: return none(state);
  }
}

function previewKey(state, ev) {
  if (isPrintable(ev)) return typeInto(state, ev.key);
  switch (ev.key) {
    case "ArrowDown":
    case "ArrowUp": {
      const step = ev.key === "ArrowDown" ? 1 : -1;
      if (!state.rows.length) return none(state);
      const moved = moveTo(state, state.selected + step, []);
      return { state: moved.state, effects: [...moved.effects, eff(NAV_EFFECT.preview, { row: moved.state.selected })] };
    }
    case "Enter": {
      if (!state.rows.length) return none(state);
      const row = state.selected;
      const type = state.rows[row].kind === "file" ? NAV_EFFECT.download : NAV_EFFECT.jump;
      return { state, effects: [eff(type, { row })] };
    }
    case "ArrowLeft": return { state: setZone(state, ZONE_LIST), effects: [eff(NAV_EFFECT.focus, { zone: ZONE_LIST })] };
    case "Escape": return { state, effects: [eff(NAV_EFFECT.close)] };
    default: return none(state);
  }
}

/* typeInto returns focus to the field and appends the text once. */
function typeInto(state, text) {
  return { state: setZone(state, ZONE_FIELD), effects: [eff(NAV_EFFECT.focus, { zone: ZONE_FIELD }), eff(NAV_EFFECT.append, { text })] };
}

/* onComposition: a composition is appended once, at its end, never per key. */
export function onComposition(state, { type, data = "" }) {
  if (type === "start") return none({ ...state, composing: true });
  if (type !== "end") return none(state);
  const next = { ...state, composing: false };
  if (!data || next.zone === ZONE_FIELD) return none(next);
  return typeInto(next, data);
}

/* setWide changes the layout. Leaving the wide layout while previewing lands in
   the list on the same row. The state is otherwise kept. */
export function setWide(state, wide) {
  if (wide || state.zone !== ZONE_PREVIEW) return none({ ...state, wide: !!wide });
  return { state: { ...setZone(state, ZONE_LIST), wide: false }, effects: [eff(NAV_EFFECT.focus, { zone: ZONE_LIST })] };
}

/* jump / open of a result: the first open of a visit records its origin, so Back
   restores that origin in one step however many results were inspected. */
export function openResult(state, ctx = {}) {
  const returnTo = state.returnTo ?? captureVisit(state, ctx);
  return { state: { ...state, returnTo }, effects: [eff(NAV_EFFECT.navigate, { row: state.selected })] };
}

/* back restores the origin of the visit once; a removed origin is said, not hidden. */
export function back(state, { originGone = false } = {}) {
  if (!state.returnTo) return none(state);
  const visit = state.returnTo;
  const next = { ...state, returnTo: null };
  if (originGone) return { state: next, effects: [eff(NAV_EFFECT.originGone, { visit })] };
  return { state: next, effects: [eff(NAV_EFFECT.restore, { visit })] };
}

/* captureVisit freezes what the visit started from: the origin chat, turn,
   offset, draft and focus, and the query and selection. */
export function captureVisit(state, ctx = {}) {
  return {
    origin: ctx.origin ?? null,
    turn: ctx.turn ?? null,
    offset: ctx.offset ?? 0,
    draft: ctx.draft ?? "",
    focus: ctx.focus ?? ZONE_FIELD,
    query: state.query,
    selected: state.selected,
    scroll: state.scroll,
    zone: state.zone,
  };
}

/* reopenVisit returns a state for a reopened Find: the query and the origin come
   back, and the selected row and scroll apply once the first page arrives. */
export function reopenVisit(visit, { wide = false } = {}) {
  const base = { ...createNav({ wide }), origin: visit.origin, returnTo: null, wantSelected: visit.selected, wantScroll: visit.scroll };
  return startQuery(base, visit.query);
}

/* reRows replaces the list's rows with the kinds of a new arrangement (the shell
   regroups sections and merges pages) and keeps the selection, clamped. */
export function reRows(state, kinds) {
  const rows = kinds.map((kind) => ({ kind }));
  return none({ ...state, rows, selected: Math.max(0, Math.min(state.selected, rows.length - 1)) });
}

/* settle closes the outstanding page request when its reply arrives. A reply to
   any other request is stale and leaves the state alone. */
export function settle(state, req) {
  if (req !== state.pending) return { state, stale: true };
  return { state: { ...state, pending: 0, paging: false }, stale: false };
}

/* anchorScrollTop is the preview pane's scroll position that shows the matched
   turn (G9, G8-3). A turn already fully in view keeps the reader's position;
   otherwise its middle goes to the middle of the pane, or its top when it is taller
   than the pane. The position never goes above the top. */
export function anchorScrollTop({ top, height, view, current }) {
  if (top >= current && top + height <= current + view) return current;
  const target = height >= view ? top : top + height / 2 - view / 2;
  return Math.max(0, target);
}
