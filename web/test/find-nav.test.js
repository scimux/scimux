/* Tests for web/js/find-nav.js — the Universal Find focus, selection and visit
 * state machine (U-2 and plan §4). Each test drives the pure state machine
 * with key events and checks the state and the effects the shell will apply. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

import {
  ZONE_FIELD, ZONE_LIST, ZONE_PREVIEW, PREFETCH, createNav, highlight, startQuery, answer,
  fetchPage, scrolledTo, onKey, onComposition, setWide, openResult, back, captureVisit, reopenVisit,
} from "../js/find-nav.js";

import * as navModule from "../js/find-nav.js";
const anchorScrollTop = (o) => navModule.anchorScrollTop(o);

const key = (k, extra = {}) => ({ key: k, ...extra });
const kinds = (...ks) => ks;
const types = (effects) => effects.map((e) => e.type);

/* a state with a loaded first page of rows of the given kinds */
function loaded(list = kinds("chat", "message", "note", "file", "bookmark"), extra = {}) {
  const start = startQuery(createNav({ wide: true, ...extra }), "poller");
  const first = answer(start.state, { req: start.state.pending, gen: 7, kinds: list, next: "" });
  return first.state;
}

/* ---- 1. Zones and highlights -------------------------------------------- */

test("exactly one zone is active, and only that zone carries the teal", () => {
  const field = highlight({ zone: ZONE_FIELD });
  assert.deepEqual(field, { field: "active", row: "idle", preview: "idle", action: "idle" });
  const list = highlight({ zone: ZONE_LIST });
  assert.deepEqual(list, { field: "idle", row: "active", preview: "idle", action: "idle" });
  const preview = highlight({ zone: ZONE_PREVIEW });
  assert.deepEqual(preview, { field: "idle", row: "muted", preview: "active", action: "active" });
});

test("the previewed row is muted while the preview is active, not otherwise", () => {
  assert.equal(highlight({ zone: ZONE_PREVIEW }).row, "muted");
  assert.equal(highlight({ zone: ZONE_LIST }).row, "active");
  assert.equal(highlight({ zone: "unknown" }).row, "idle");
});

test("createNav defaults to the compact layout with the field focused", () => {
  const s = createNav();
  assert.equal(s.zone, ZONE_FIELD);
  assert.equal(s.wide, false);
  assert.equal(createNav({ wide: true }).wide, true);
});

/* ---- 2. Keys: field ----------------------------------------------------- */

test("↓ from the field enters the list on row 0", () => {
  const s = loaded();
  const r = onKey({ ...s, zone: ZONE_FIELD, selected: 3 }, key("ArrowDown"));
  assert.equal(r.state.zone, ZONE_LIST);
  assert.equal(r.state.selected, 0);
  assert.deepEqual(r.effects.map((e) => [e.type, e.zone ?? e.row]), [["focus", ZONE_LIST], ["show", 0]]);
});

test("↓ from the field with no rows does nothing", () => {
  const r = onKey(createNav(), key("ArrowDown"));
  assert.equal(r.state.zone, ZONE_FIELD);
  assert.deepEqual(r.effects, []);
});

test("the field keeps its own typing, caret and Enter; Esc closes Find from the field", () => {
  const s = loaded();
  assert.deepEqual(onKey(s, key("ArrowUp")).effects, []);
  assert.deepEqual(onKey(s, key("ArrowLeft")).effects, []);
  assert.deepEqual(onKey(s, key("Enter")).effects, []);
  assert.deepEqual(onKey(s, key("a")).effects, []);
  assert.deepEqual(onKey(s, key("Escape")).effects.map((e) => e.type), ["close"]);
});

/* ---- 3. Keys: list ----------------------------------------------------- */

test("↑/↓ move in the list without leaving it, and clamp at the ends", () => {
  let s = onKey({ ...loaded(), zone: ZONE_LIST }, key("ArrowDown")).state;
  assert.equal(s.selected, 1);
  s = onKey(s, key("ArrowUp")).state;
  assert.equal(s.selected, 0);
  s = { ...s, selected: 4, rows: loaded().rows };
  assert.equal(onKey(s, key("ArrowDown")).state.selected, 4);
});

test("↑ on row 0 returns to the field, caret at the end", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 0 };
  const r = onKey(s, key("ArrowUp"));
  assert.equal(r.state.zone, ZONE_FIELD);
  assert.deepEqual(r.effects.map((e) => [e.type, e.at ?? e.zone]), [["focus", ZONE_FIELD], ["caret", "end"]]);
});

test("↑/↓ with no rows do nothing; Enter and → with no rows do nothing", () => {
  const s = { ...createNav({ wide: true }), zone: ZONE_LIST };
  assert.deepEqual(onKey(s, key("ArrowDown")).effects, []);
  assert.deepEqual(onKey(s, key("Enter")).effects, []);
  assert.deepEqual(onKey(s, key("ArrowRight")).effects, []);
});

test("Enter in the list jumps to the selected row for every kind", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 2 };
  assert.deepEqual(onKey(s, key("Enter")).effects, [{ type: "jump", row: 2 }]);
});

test("→ in the list opens the preview on wide layouts and moves focus into it", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 3 };
  const r = onKey(s, key("ArrowRight"));
  assert.equal(r.state.zone, ZONE_PREVIEW);
  assert.deepEqual(r.effects.map((e) => [e.type, e.zone ?? e.row]), [["focus", ZONE_PREVIEW], ["preview", 3]]);
});

test("→ in the list on a compact layout does nothing: there is no preview zone", () => {
  const s = { ...loaded(undefined, { wide: false }), zone: ZONE_LIST, selected: 1 };
  assert.equal(s.wide, false);
  const r = onKey(s, key("ArrowRight"));
  assert.equal(r.state.zone, ZONE_LIST);
  assert.deepEqual(r.effects, []);
});

test("← in the list does nothing", () => {
  const s = { ...loaded(), zone: ZONE_LIST };
  assert.deepEqual(onKey(s, key("ArrowLeft")).effects, []);
});

test("typing from the list returns focus to the field and appends the character once", () => {
  const s = { ...loaded(), zone: ZONE_LIST };
  const r = onKey(s, key("é"));
  assert.equal(r.state.zone, ZONE_FIELD);
  assert.deepEqual(r.effects.filter((e) => e.type === "append"), [{ type: "append", text: "é" }]);
});

test("Esc closes Find from the list", () => {
  const s = { ...loaded(), zone: ZONE_LIST };
  assert.deepEqual(onKey(s, key("Escape")).effects.map((e) => e.type), ["close"]);
});

test("a modified key is not typed text", () => {
  const s = { ...loaded(), zone: ZONE_LIST };
  assert.deepEqual(onKey(s, key("c", { ctrlKey: true })).effects, []);
  assert.deepEqual(onKey(s, key("c", { metaKey: true })).effects, []);
  assert.deepEqual(onKey(s, key("c", { altKey: true })).effects, []);
  assert.deepEqual(onKey(s, key("Dead")).effects, []);
});

/* ---- 4. Keys: preview -------------------------------------------------- */

test("↑/↓ in the preview move the selection, the preview follows, the zone stays", () => {
  const s = { ...loaded(), zone: ZONE_PREVIEW, selected: 1 };
  const down = onKey(s, key("ArrowDown"));
  assert.equal(down.state.zone, ZONE_PREVIEW);
  assert.equal(down.state.selected, 2);
  assert.deepEqual(down.effects.filter((e) => e.type === "preview"), [{ type: "preview", row: 2 }]);
  const up = onKey(down.state, key("ArrowUp"));
  assert.equal(up.state.selected, 1);
  assert.equal(up.state.zone, ZONE_PREVIEW);
});

test("↑/↓ in the preview with no rows do nothing", () => {
  const s = { ...createNav({ wide: true }), zone: ZONE_PREVIEW };
  assert.deepEqual(onKey(s, key("ArrowDown")).effects, []);
});

test("Enter in the preview on a file downloads and keeps Find open", () => {
  const s = { ...loaded(kinds("chat", "file")), zone: ZONE_PREVIEW, selected: 1 };
  assert.deepEqual(onKey(s, key("Enter")).effects, [{ type: "download", row: 1 }]);
});

test("Enter in the preview on another kind jumps, as Enter in the list does", () => {
  const s = { ...loaded(kinds("note", "bookmark")), zone: ZONE_PREVIEW, selected: 0 };
  assert.deepEqual(onKey(s, key("Enter")).effects, [{ type: "jump", row: 0 }]);
  const b = { ...s, selected: 1 };
  assert.deepEqual(onKey(b, key("Enter")).effects, [{ type: "jump", row: 1 }]);
});

test("Enter in the preview with no rows does nothing", () => {
  const s = { ...createNav({ wide: true }), zone: ZONE_PREVIEW };
  assert.deepEqual(onKey(s, key("Enter")).effects, []);
});

test("← in the preview closes it: focus returns to the list on the same row", () => {
  const s = { ...loaded(), zone: ZONE_PREVIEW, selected: 2 };
  const r = onKey(s, key("ArrowLeft"));
  assert.equal(r.state.zone, ZONE_LIST);
  assert.equal(r.state.selected, 2);
  assert.deepEqual(r.effects.map((e) => e.type), ["focus"]);
});

test("→ in the preview does nothing, and Esc closes from the preview", () => {
  const s = { ...loaded(), zone: ZONE_PREVIEW };
  assert.deepEqual(onKey(s, key("ArrowRight")).effects, []);
  assert.deepEqual(onKey(s, key("Escape")).effects.map((e) => e.type), ["close"]);
});

test("typing from the preview returns focus to the field and appends once", () => {
  const s = { ...loaded(), zone: ZONE_PREVIEW };
  const r = onKey(s, key("x"));
  assert.equal(r.state.zone, ZONE_FIELD);
  assert.deepEqual(r.effects.filter((e) => e.type === "append"), [{ type: "append", text: "x" }]);
});

test("a key that is none of these does nothing in the preview or the list", () => {
  assert.deepEqual(onKey({ ...loaded(), zone: ZONE_PREVIEW }, key("Tab")).effects, []);
  assert.deepEqual(onKey({ ...loaded(), zone: ZONE_LIST }, key("Tab")).effects, []);
});

/* ---- 5. The chooser takes navigation precedence -------------------------- */

test("with the chooser open, ↑/↓ move its choice and Enter commits it", () => {
  const s = { ...loaded(), chooser: { key: "type", values: ["file", "chat", "pdf"], index: 0 } };
  const down = onKey(s, key("ArrowDown"));
  assert.equal(down.state.chooser.index, 1);
  assert.equal(down.state.zone, ZONE_FIELD);
  const down2 = onKey(down.state, key("ArrowDown"));
  const down3 = onKey(down2.state, key("ArrowDown"));
  assert.equal(down3.state.chooser.index, 2, "clamped at the last choice");
  const up = onKey(down3.state, key("ArrowUp"));
  assert.equal(up.state.chooser.index, 1);
  const top = onKey({ ...s, chooser: { ...s.chooser, index: 0 } }, key("ArrowUp"));
  assert.equal(top.state.chooser.index, 0, "clamped at the first choice");
  const commit = onKey(up.state, key("Enter"));
  assert.equal(commit.state.chooser, null);
  assert.deepEqual(commit.effects, [{ type: "chooser", key: "type", value: "chat" }]);
});

test("with the chooser open, Esc closes the chooser and leaves Find open", () => {
  const s = { ...loaded(), chooser: { key: "in", values: ["here"], index: 0 } };
  const r = onKey(s, key("Escape"));
  assert.equal(r.state.chooser, null);
  assert.deepEqual(r.effects, []);
});

test("an empty chooser commits nothing on Enter", () => {
  const s = { ...loaded(), chooser: { key: "in", values: [], index: 0 } };
  const r = onKey(s, key("Enter"));
  assert.deepEqual(r.effects, []);
  assert.notEqual(r.state.chooser, null);
});

test("with the chooser open, a key it does not use falls through to the field", () => {
  const s = { ...loaded(), chooser: { key: "type", values: ["file"], index: 0 } };
  const r = onKey(s, key("ArrowRight"));
  assert.deepEqual(r.effects, []);
  assert.equal(r.state.zone, ZONE_FIELD);
});

/* ---- 6. Wide and compact transitions ------------------------------------ */

test("leaving the wide layout while previewing lands in the list on the same row", () => {
  const s = { ...loaded(), zone: ZONE_PREVIEW, selected: 3, scroll: 40, query: "poller" };
  const r = setWide(s, false);
  assert.equal(r.state.zone, ZONE_LIST);
  assert.equal(r.state.selected, 3);
  assert.equal(r.state.scroll, 40);
  assert.equal(r.state.query, "poller");
  assert.equal(r.state.wide, false);
  assert.deepEqual(r.effects.map((e) => e.type), ["focus"]);
});

test("a layout change keeps the query, selection, scroll and zone", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 2, scroll: 12, query: "poller" };
  const narrow = setWide(s, false);
  assert.deepEqual([narrow.state.zone, narrow.state.selected, narrow.state.scroll, narrow.state.query],
    [ZONE_LIST, 2, 12, "poller"]);
  assert.deepEqual(narrow.effects, []);
  const wide = setWide(narrow.state, true);
  assert.equal(wide.state.wide, true);
  assert.equal(wide.state.selected, 2);
});

test("a layout change while the field is focused keeps the field", () => {
  const s = { ...loaded(), zone: ZONE_FIELD };
  const r = setWide(s, false);
  assert.equal(r.state.zone, ZONE_FIELD);
  assert.deepEqual(r.effects, []);
});

/* ---- 7. Endless list ---------------------------------------------------- */

test("the next page is requested near the end, with the answer's cursor", () => {
  const start = startQuery(createNav({ wide: true }), "poller");
  const first = answer(start.state, { req: start.state.pending, gen: 4, kinds: Array(20).fill("chat"), next: "4.x.20.q" });
  assert.equal(first.state.cursor, "4.x.20.q");
  const far = onKey({ ...first.state, zone: ZONE_LIST, selected: 0 }, key("ArrowDown"));
  assert.equal(far.state.selected, 1);
  assert.equal(types(far.effects).includes("page"), false, "row 1 of 20 is far from the end");
  const near = onKey({ ...first.state, zone: ZONE_LIST, selected: 20 - 1 - PREFETCH }, key("ArrowDown"));
  assert.ok(types(near.effects).includes("page"), "within PREFETCH of the end requests a page");
  assert.equal(near.state.pending, near.state.req);
});

test("never two outstanding page requests", () => {
  const s = { ...loaded(), cursor: "1.x.5.q" };
  const first = fetchPage(s);
  assert.equal(first.effects.length, 1);
  const second = fetchPage(first.state);
  assert.deepEqual(second.effects, []);
});

test("a page with no cursor is never requested", () => {
  assert.deepEqual(fetchPage(loaded()).effects, []);
});

test("a scroll near the end requests the next page; far from it does not", () => {
  const s = { ...loaded(Array(20).fill("chat")), cursor: "1.x.5.q" };
  const far = scrolledTo(s, { scroll: 0, lastVisible: 0 });
  assert.equal(far.state.scroll, 0);
  assert.deepEqual(far.effects, []);
  const near = scrolledTo(s, { scroll: 300, lastVisible: s.rows.length - 1 });
  assert.equal(near.state.scroll, 300);
  assert.equal(near.effects[0].type, "page");
});

test("a page appends to the rows it extends, from the same query and generation", () => {
  const s = { ...loaded(kinds("chat", "note")), cursor: "7.x.2.q" };
  const req = fetchPage(s);
  const page = answer(req.state, { req: req.state.pending, gen: 7, kinds: kinds("file"), next: "" });
  assert.deepEqual(page.state.rows.map((r) => r.kind), ["chat", "note", "file"]);
  assert.equal(page.state.cursor, "");
  assert.equal(page.state.pending, 0);
});

test("a page of another generation is ignored", () => {
  const s = { ...loaded(kinds("chat")), cursor: "7.x.1.q" };
  const req = fetchPage(s);
  const late = answer(req.state, { req: req.state.pending, gen: 8, kinds: kinds("file"), next: "" });
  assert.equal(late.stale, true);
  assert.equal(late.state.rows.length, 1);
});

test("results changed restarts cleanly at the top, keeping the query", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 3, scroll: 90, cursor: "7.x.5.q" };
  const req = fetchPage(s);
  const changed = answer(req.state, { req: req.state.pending, gen: 9, status: "results_changed", kinds: [], next: "" });
  assert.equal(changed.stale, false);
  assert.equal(changed.state.query, "poller");
  assert.equal(changed.state.selected, 0);
  assert.equal(changed.state.scroll, 0);
  assert.deepEqual(changed.state.rows, []);
  assert.equal(changed.effects[0].type, "search");
  assert.equal(changed.effects[0].query, "poller");
});

/* ---- 8. Stale and out-of-order responses -------------------------------- */

test("only the newest query's answer applies", () => {
  const a = startQuery(createNav({ wide: true }), "poll");
  const b = startQuery(a.state, "poller");
  const old = answer(b.state, { req: a.state.pending, gen: 1, kinds: kinds("chat") });
  assert.equal(old.stale, true);
  assert.deepEqual(old.state.rows, []);
  const fresh = answer(b.state, { req: b.state.pending, gen: 2, kinds: kinds("note") });
  assert.equal(fresh.stale, false);
  assert.deepEqual(fresh.state.rows.map((r) => r.kind), ["note"]);
});

test("a superseded query never repaints, even when its answer arrives last", () => {
  const a = startQuery(createNav({ wide: true }), "a");
  const b = startQuery(a.state, "ab");
  const late = answer(b.state, { req: a.state.pending, gen: 1, status: "ok", kinds: kinds("chat", "chat") });
  assert.equal(late.stale, true);
  assert.equal(late.state.pending, b.state.pending);
});

test("the answer's status is kept, so partial and indexing show truthfully", () => {
  const start = startQuery(createNav(), "poller");
  const partial = answer(start.state, { req: start.state.pending, gen: 1, status: "partial", kinds: [] });
  assert.equal(partial.state.status, "partial");
});

test("a first answer keeps a restored selection and scroll; a missing scroll starts at the top", () => {
  const start = startQuery({ ...createNav({ wide: true }), wantSelected: 9, wantScroll: 120 }, "poller");
  const first = answer(start.state, { req: start.state.pending, gen: 3, kinds: kinds("chat", "chat", "chat", "chat") });
  assert.equal(first.state.selected, 3, "clamped to the rows that came back");
  assert.equal(first.state.scroll, 120);
  assert.equal(first.state.wantSelected, null);
  const bare = startQuery({ ...createNav(), wantSelected: 1, wantScroll: null }, "poller");
  const b = answer(bare.state, { req: bare.state.pending, gen: 3, kinds: kinds("chat", "chat") });
  assert.equal(b.state.selected, 1);
  assert.equal(b.state.scroll, 0);
});

test("an answer with no rows and no restored selection keeps the top", () => {
  const start = startQuery(createNav(), "poller");
  const r = answer(start.state, { req: start.state.pending, gen: 1 });
  assert.equal(r.state.selected, 0);
  assert.equal(r.state.status, "ok");
});

/* ---- 9. Composition: appended once, at compositionend ------------------- */

test("a composition is ignored per key and appended once at its end", () => {
  let s = { ...loaded(), zone: ZONE_LIST };
  s = onComposition(s, { type: "start" }).state;
  assert.equal(s.composing, true);
  for (const k of ["k", "a", "n", "a"]) {
    const r = onKey(s, key(k, { isComposing: true }));
    assert.deepEqual(r.effects, [], "no per-keystroke append during composition");
  }
  assert.deepEqual(onKey(s, key("x")).effects, [], "keys during composition are the IME's");
  s = onComposition(s, { type: "update", data: "カナ" }).state;
  const end = onComposition(s, { type: "end", data: "カナ" });
  assert.equal(end.state.composing, false);
  assert.equal(end.state.zone, ZONE_FIELD);
  assert.deepEqual(end.effects.filter((e) => e.type === "append"), [{ type: "append", text: "カナ" }]);
});

test("a composition ended in the field is the field's, and an empty one appends nothing", () => {
  const inField = onComposition({ ...loaded(), zone: ZONE_FIELD, composing: true }, { type: "end", data: "ü" });
  assert.deepEqual(inField.effects, []);
  const empty = onComposition({ ...loaded(), zone: ZONE_LIST, composing: true }, { type: "end" });
  assert.deepEqual(empty.effects, []);
  assert.equal(empty.state.composing, false);
});

test("an unknown composition event changes nothing", () => {
  const s = loaded();
  assert.deepEqual(onComposition(s, { type: "bogus" }).state, s);
});

/* ---- 10. Visit snapshot, Back and reopen -------------------------------- */

test("a visit captures the origin, turn, offset, draft, focus, query and selection", () => {
  const s = { ...loaded(), zone: ZONE_LIST, selected: 2, scroll: 33, query: "poller" };
  const v = captureVisit(s, { origin: "uid-a", turn: 4, offset: 120, draft: "half a sentence", focus: "composer" });
  assert.deepEqual(v, { origin: "uid-a", turn: 4, offset: 120, draft: "half a sentence", focus: "composer",
    query: "poller", selected: 2, scroll: 33, zone: ZONE_LIST });
});

test("a visit with no context captures empty defaults", () => {
  const v = captureVisit(loaded());
  assert.deepEqual([v.origin, v.turn, v.offset, v.draft, v.focus], [null, null, 0, "", ZONE_FIELD]);
});

test("Back restores the origin in one step, however many results were inspected", () => {
  const ctx = { origin: "uid-a", turn: 2, offset: 40, draft: "d", focus: "composer" };
  let s = { ...loaded(), zone: ZONE_LIST };
  const first = openResult(s, ctx);
  assert.equal(first.effects[0].type, "navigate");
  s = { ...first.state, selected: 3 };
  const second = openResult(s, { origin: "someone-else" });
  assert.equal(second.state.returnTo.origin, "uid-a", "one origin per visit");
  const restored = back(second.state);
  assert.equal(restored.effects[0].type, "restore");
  assert.equal(restored.effects[0].visit.origin, "uid-a");
  assert.equal(restored.state.returnTo, null);
  assert.deepEqual(back(restored.state).effects, [], "a second Back has nothing to restore");
});

test("openResult with no context records an empty origin, and Back without a visit does nothing", () => {
  const opened = openResult({ ...loaded(), zone: ZONE_LIST });
  assert.equal(opened.state.returnTo.origin, null);
  assert.deepEqual(back(loaded()).effects, []);
});

test("a removed origin is said, not restored", () => {
  const opened = openResult({ ...loaded(), zone: ZONE_LIST }, { origin: "gone" });
  const r = back(opened.state, { originGone: true });
  assert.equal(r.effects[0].type, "origin-removed");
  assert.equal(r.effects[0].visit.origin, "gone");
  assert.equal(r.state.returnTo, null);
});

test("Back with the default options restores the origin", () => {
  const opened = openResult({ ...loaded(), zone: ZONE_LIST }, { origin: "uid-a" });
  assert.equal(back(opened.state, {}).effects[0].type, "restore");
});

test("reopening Find restores the query, the selected row, the scroll and the frozen origin", () => {
  const visit = { origin: "uid-a", query: "files:README.md in:here", selected: 4, scroll: 80 };
  const reopened = reopenVisit(visit, { wide: true });
  assert.equal(reopened.state.query, "files:README.md in:here");
  assert.equal(reopened.state.origin, "uid-a");
  assert.equal(reopened.state.wide, true);
  assert.equal(reopened.effects[0].type, "search");
  assert.equal(reopened.effects[0].query, "files:README.md in:here");
  const answered = answer(reopened.state, { req: reopened.state.pending, gen: 5, kinds: kinds("file", "file", "file", "file", "file") });
  assert.equal(answered.state.selected, 4);
  assert.equal(answered.state.scroll, 80);
});

test("reopening with no layout given is compact", () => {
  assert.equal(reopenVisit({ origin: null, query: "x", selected: 0, scroll: 0 }).state.wide, false);
});

/* ---- 11. R-cache: the state machine touches no storage ------------------ */

test("the state machine touches no browser storage, network or timers", () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const src = readFileSync(join(here, "..", "js", "find-nav.js"), "utf8");
  for (const word of ["localStorage", "sessionStorage", "indexedDB", "caches", "fetch(", "setTimeout", "setInterval", "document", "window"]) {
    assert.equal(src.includes(word), false, `find-nav.js must not reference ${word}`);
  }
});

test("the state machine runs with storage and the network made to throw", () => {
  const touched = [];
  const trap = (name) => ({ configurable: true, get() { touched.push(name); throw new Error(`${name} touched`); } });
  Object.defineProperty(globalThis, "localStorage", trap("localStorage"));
  Object.defineProperty(globalThis, "sessionStorage", trap("sessionStorage"));
  const savedFetch = globalThis.fetch;
  globalThis.fetch = () => { touched.push("fetch"); throw new Error("fetch touched"); };
  try {
    let s = loaded();
    s = onKey(s, key("ArrowDown")).state;
    s = onKey(s, key("ArrowRight")).state;
    s = onComposition(s, { type: "end", data: "é" }).state;
    openResult(s, { origin: "uid-a" });
    assert.deepEqual(touched, []);
  } finally {
    delete globalThis.localStorage;
    delete globalThis.sessionStorage;
    globalThis.fetch = savedFetch;
  }
});

test("the page size bound is a small, fixed number of rows", () => {
  assert.equal(PREFETCH, 5);
});

/* ---------- G7: the list rows follow the answer; a page reply settles ---------- */

import * as fn from "../js/find-nav.js";

test("reRows keeps the selection (clamped) and makes no effects", () => {
  let s = fn.createNav({ wide: true });
  s = { ...s, rows: [{ kind: "message" }, { kind: "chat" }, { kind: "note" }], selected: 2 };
  const kept = fn.reRows(s, ["file", "chat"]);
  assert.deepEqual(kept.state.rows, [{ kind: "file" }, { kind: "chat" }]);
  assert.equal(kept.state.selected, 1, "the selection is clamped to the new list");
  assert.deepEqual(kept.effects, []);
  assert.equal(fn.reRows(s, []).state.selected, 0);
});

test("settle: a page reply clears the outstanding request; a superseded one is stale", () => {
  const s = { ...fn.createNav(), pending: 7, paging: true };
  const ok = fn.settle(s, 7);
  assert.equal(ok.stale, false);
  assert.equal(ok.state.pending, 0);
  assert.equal(ok.state.paging, false);
  const old = fn.settle(s, 6);
  assert.equal(old.stale, true);
  assert.equal(old.state.pending, 7, "a stale reply leaves the outstanding request alone");
});

/* ---------- the wide preview's anchor scroll (G9 step 0, G8-3) ----------
   The matched turn is brought into view inside the preview pane; a turn that is
   already visible keeps the scroll position; a turn taller than the pane shows
   its top; the target never goes above the top. */
test("anchorScrollTop keeps a turn that is already in view where the reader left it", () => {
  assert.equal(anchorScrollTop({ top: 100, height: 50, view: 400, current: 0 }), 0);
  assert.equal(anchorScrollTop({ top: 500, height: 50, view: 400, current: 300 }), 300, "visible after scrolling");
});

test("anchorScrollTop brings a turn below the pane to its middle", () => {
  assert.equal(anchorScrollTop({ top: 900, height: 60, view: 400, current: 0 }), 730);
});

test("anchorScrollTop brings a turn above the pane to its middle and never goes above the top", () => {
  assert.equal(anchorScrollTop({ top: 350, height: 100, view: 400, current: 0 }), 200, "partly below the fold");
  assert.equal(anchorScrollTop({ top: 50, height: 40, view: 400, current: 300 }), 0, "clamped at the top");
});

test("anchorScrollTop shows the top of a turn taller than the pane", () => {
  assert.equal(anchorScrollTop({ top: 1000, height: 500, view: 400, current: 0 }), 1000);
});
