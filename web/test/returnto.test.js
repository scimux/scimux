/* Tests for web/js/returnto.js — the contextual return control (item 18).
 *
 * HIG idiom: the navigation bar's leading back button labelled with its
 * *destination* (the system "‹ Messages" pill). It names where the tap lands,
 * it lives at the leading edge, and it disappears the moment the navigation
 * stack stops being valid. These tests pin exactly those three properties. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const __dirname = dirname(fileURLToPath(import.meta.url));
import {
  RETURN_MAP,
  RETURN_SEARCH,
  RETURN_NOTE,
  RETURN_LABEL_MAX,
  DEFAULT_BACK_LABEL,
  makeReturnContext,
  returnLabel,
  chatBackState,
  returnPillState,
  returnAfterSelection,
  JUMP_HISTORY_MAX,
  JUMP_SKIPPED_TOAST,
  jumpEntry,
  pushJumpEntry,
  popJumpEntry,
  jumpKeyDecision,
  jumpRestorePlan,
} from "../js/returnto.js";

/* ---------- makeReturnContext ---------- */

test("makeReturnContext carries the origin kind and its restore payload", () => {
  const ctx = makeReturnContext(RETURN_MAP, { nodeId: "n1", stopTime: "2026-08-01T10:00:00Z" });
  assert.equal(ctx.kind, "map");
  assert.equal(ctx.nodeId, "n1");
  assert.equal(ctx.stopTime, "2026-08-01T10:00:00Z");
});

test("makeReturnContext rejects an unknown origin — no silent half-context", () => {
  assert.equal(makeReturnContext("elsewhere", {}), null);
  assert.equal(makeReturnContext("", {}), null);
  assert.equal(makeReturnContext(null), null);
});

test("makeReturnContext tolerates a missing payload", () => {
  const ctx = makeReturnContext(RETURN_SEARCH);
  assert.equal(ctx.kind, "search");
});

/* ---------- returnLabel: name the destination ---------- */

test("returnLabel names the destination, never a generic Back", () => {
  assert.equal(returnLabel(makeReturnContext(RETURN_MAP)), "Map");
  assert.equal(returnLabel(makeReturnContext(RETURN_SEARCH)), "Search");
});

test("returnLabel uses the note's own title when it is short enough", () => {
  const ctx = makeReturnContext(RETURN_NOTE, { noteId: "s1", title: "Fare design" });
  assert.equal(returnLabel(ctx), "Fare design");
});

test("returnLabel falls back to the generic noun when the title would overflow", () => {
  const long = "x".repeat(RETURN_LABEL_MAX + 1);
  const ctx = makeReturnContext(RETURN_NOTE, { noteId: "s1", title: long });
  assert.equal(returnLabel(ctx), "Note");
});

test("returnLabel falls back to the generic noun for an untitled note", () => {
  assert.equal(returnLabel(makeReturnContext(RETURN_NOTE, { noteId: "s1" })), "Note");
  assert.equal(returnLabel(makeReturnContext(RETURN_NOTE, { noteId: "s1", title: "   " })), "Note");
});

test("returnLabel of no context is the plain Activities parent", () => {
  assert.equal(returnLabel(null), DEFAULT_BACK_LABEL);
});

/* ---------- chatBackState: the one decision behind #chatback ---------- */

test("chatBackState with no context is the ordinary Activities back button", () => {
  const st = chatBackState(null);
  assert.equal(st.hasReturn, false);
  assert.equal(st.label, "Activities");
  assert.match(st.html, /^&#8249;/);          // leading chevron, HIG back button
  assert.match(st.ariaLabel, /Activities/);
});

/* A bare "‹ Map" next to the chat title was too quiet to find (review 2,
   item 3): the control has to say what it does, in a framed pill. */
test("chatBackState with a context spells out the return and marks itself", () => {
  const st = chatBackState(makeReturnContext(RETURN_MAP));
  assert.equal(st.hasReturn, true);
  assert.equal(st.label, "Map");
  assert.equal(st.html, "&#8249; Return to Map");
  assert.match(st.ariaLabel, /return to Map/i);
});

test("a note origin is quoted, because the label is a name the user gave it", () => {
  const st = chatBackState(makeReturnContext(RETURN_NOTE, { title: "Fare plan" }));
  assert.equal(st.label, "Fare plan");
  assert.equal(st.html, "&#8249; Return to &#8220;Fare plan&#8221;");
});

test("a generic origin is not quoted: Map and Search are UI places, not names", () => {
  assert.ok(!chatBackState(makeReturnContext(RETURN_SEARCH)).html.includes("&#8220;"));
});

test("chatBackState escapes a note title so it cannot inject markup", () => {
  const st = chatBackState(makeReturnContext(RETURN_NOTE, { title: "a<b>&c" }));
  assert.ok(!st.html.includes("<b>"), `raw markup leaked into the back button: ${st.html}`);
  assert.ok(st.html.includes("&lt;b&gt;"), `title must be escaped: ${st.html}`);
  assert.ok(st.html.includes("&amp;c"), `ampersand must be escaped: ${st.html}`);
});

/* ---------- returnPillState: the same idiom on a pushed modal ---------- */

/* HIG's plain rule — a back button is titled with the previous screen — applies
   cleanly here, unlike on #chatback. The chat's pill has to shout "Return to
   Search" because it crosses a real distance: the user is in a different screen
   than the one they left, with the chat's own title beside it. The preview never
   left: it is drawn in the search overlay's own panel, at the same width and the
   same offset, so from the seat the results simply became a chat. One level up
   is the results, and the shortest true name for them is what the pill says. */
test("a pushed modal names the screen underneath it, plainly", () => {
  const st = returnPillState(makeReturnContext(RETURN_SEARCH));
  assert.equal(st.hasReturn, true);
  assert.equal(st.label, "Results");
  assert.match(st.html, /^&#8249; Results$/);
  assert.equal(st.ariaLabel, "back to results");
});

test("the modal pill is shorter than the chat's — different distances, different words", () => {
  const ctx = makeReturnContext(RETURN_SEARCH);
  assert.match(chatBackState(ctx).html, /Return to Search/);
  assert.ok(!returnPillState(ctx).html.includes("Return to"),
    "a one-level dismissal inside the same panel does not need the verb");
});

test("a note-presented modal names the note generically, not the note's own title", () => {
  /* The preview shows a *chat*. Titling its back button with the note's name
     would put two document names side by side in one head and make the user
     work out which one they are reading. */
  const st = returnPillState(makeReturnContext(RETURN_NOTE, { title: "Fare study" }));
  assert.equal(st.label, "Note");
  assert.match(st.html, /^&#8249; Note$/);
});

test("with no presenter to name, a pushed modal shows no return control at all", () => {
  /* #chatback falls back to its parent pane ("‹ Activities"); a modal has no
     parent pane, and offering one would send the user somewhere they never
     came from. */
  const st = returnPillState(null);
  assert.equal(st.hasReturn, false);
  assert.equal(st.html, "");
  assert.ok(!st.html.includes(DEFAULT_BACK_LABEL));
});

/* ---------- returnAfterSelection: the invalidation rule ---------- */

test("a jump keeps the return context alive", () => {
  const ctx = makeReturnContext(RETURN_SEARCH, { query: "fare" });
  assert.deepEqual(returnAfterSelection(ctx, "jump"), ctx);
});

test("selecting a chat any other way drops the context — the trajectory deviated", () => {
  const ctx = makeReturnContext(RETURN_MAP);
  assert.equal(returnAfterSelection(ctx, "card"), null);
  assert.equal(returnAfterSelection(ctx, "flag"), null);
  assert.equal(returnAfterSelection(ctx, "new"), null);
  assert.equal(returnAfterSelection(ctx, ""), null);
  assert.equal(returnAfterSelection(ctx, undefined), null);
});

test("returnAfterSelection on an already-empty context stays empty", () => {
  assert.equal(returnAfterSelection(null, "jump"), null);
});

/* ---------- P5a: a dock open is not a jump ---------- */

/* The wall map's "Open chat" used to always remember RETURN_MAP, so #chatback
   re-appeared as "‹ Return to Map" (#chatback.hasreturn beats .backbtn's
   desktop display:none). P5a asked "am I docked?" — but map.js calls
   selectNode *before* setMapDock(true), so the flag was still false and the
   pill appeared on every first open. The real question is whether the map
   will still be on screen afterwards, which on the desktop wall it always
   is: full → dock. Hence mapStays, evaluated before the transition. */
import * as returnto from "../js/returnto.js";

test("a wall jump remembers the map only when the map actually left", () => {
  assert.equal(returnto.mapJumpReturnKind({ how: "jump", mapStays: false }), RETURN_MAP);
  assert.equal(returnto.mapJumpReturnKind({ how: "jump", mapStays: true }), null,
    "the map stays on screen, so there is nothing to return to");
});

test("only a jump is remembered — other selections never are", () => {
  for (const how of ["card", "flag", "new", "", undefined]){
    assert.equal(returnto.mapJumpReturnKind({ how, mapStays: false }), null,
      `how=${String(how)} is not a jump`);
    assert.equal(returnto.mapJumpReturnKind({ how, mapStays: true }), null,
      `how=${String(how)} is not a jump (map stays)`);
  }
});

test("mapJumpReturnKind tolerates a missing argument", () => {
  assert.equal(returnto.mapJumpReturnKind(), null);
});

test("app.js decides mapStays before the dock transition, from isFull() alone", () => {
  /* The bug was ordering, so the fix has to be pinned at the call site: if
     this ever consults isDock() again the pill comes back on first open. */
  const appSrc = readFileSync(join(__dirname, "../js/app.js"), "utf8");
  const call = appSrc.match(/mapStays\s*=\s*([^;]+);/);
  assert.ok(call, "app.js computes mapStays");
  assert.match(call[1], /mapFeature\.isFull\(\)/, "asks whether the wall is full-screen");
  assert.doesNotMatch(call[1], /isDock\(\)/,
    "must not consult isDock() — it is still false when selectNode runs");
});

/* ---------- G10F3-U8: the search return names its shortcut ---------- */
test("G10F3-U8 the return to Search names ⌘K on Apple platforms and Ctrl+K elsewhere in its tooltip", () => {
  assert.equal(chatBackState(makeReturnContext(RETURN_SEARCH), { mac: true }).title, "Return to Search (⌘K)");
  assert.equal(chatBackState(makeReturnContext(RETURN_SEARCH)).title, "Return to Search (Ctrl+K)");
  assert.equal(chatBackState(makeReturnContext(RETURN_MAP), { mac: true }).title, "", "no tooltip for the other returns");
  assert.equal(chatBackState(null).title, "");
});

/* ---------- U-17 back to where I was: the in-memory jump history ----------
   Pure decisions only. The shell owns the DOM, the caret, the scroll and the
   toast; nothing here touches history.pushState or any browser storage (R-cache). */

test("U-17 jumpEntry needs a chat id; missing fields take their empty defaults", () => {
  assert.equal(jumpEntry({ title: "Poller timeout" }), null);
  assert.equal(jumpEntry(), null);
  assert.deepEqual(jumpEntry({ id: "aaaa-1", title: " Poller timeout " }), {
    id: "aaaa-1", title: "Poller timeout", scroll: 0, draft: "", caret: null,
  });
  assert.deepEqual(jumpEntry({ id: "team/ben", title: "Ben", scroll: 412, draft: "hi", caret: 2 }), {
    id: "team/ben", title: "Ben", scroll: 412, draft: "hi", caret: 2,
  });
});

test("U-17 pushJumpEntry appends in order, ignores a missing entry and never mutates its input", () => {
  const a = jumpEntry({ id: "aaaa-1", title: "A" });
  const b = jumpEntry({ id: "aaaa-2", title: "B" });
  const first = pushJumpEntry([], a);
  const second = pushJumpEntry(first, b);
  assert.deepEqual(second.map(e => e.id), ["aaaa-1", "aaaa-2"]);
  assert.deepEqual(first.map(e => e.id), ["aaaa-1"], "the input array is untouched");
  assert.equal(pushJumpEntry(second, null), second);
});

test("U-17 the jump history is capped at JUMP_HISTORY_MAX and drops the oldest step", () => {
  let history = [];
  for (let i = 0; i < JUMP_HISTORY_MAX + 3; i++) history = pushJumpEntry(history, jumpEntry({ id: "aaaa-" + i }));
  assert.equal(history.length, JUMP_HISTORY_MAX);
  assert.equal(history[0].id, "aaaa-3");
  assert.equal(history[history.length - 1].id, "aaaa-" + (JUMP_HISTORY_MAX + 2));
});

test("U-17 popJumpEntry is last-in first-out and repeatable: B then A", () => {
  const live = () => true;
  let history = pushJumpEntry(pushJumpEntry([], jumpEntry({ id: "aaaa-A", title: "A" })), jumpEntry({ id: "aaaa-B", title: "B" }));
  let step = popJumpEntry(history, live);
  assert.equal(step.entry.id, "aaaa-B");
  assert.equal(step.skipped, 0);
  history = step.history;
  step = popJumpEntry(history, live);
  assert.equal(step.entry.id, "aaaa-A");
  assert.deepEqual(step.history, []);
});

test("U-17 popJumpEntry on an empty history pops nothing and skips nothing", () => {
  assert.deepEqual(popJumpEntry([], () => true), { entry: null, history: [], skipped: 0 });
});

test("U-17 a People chat (team/ key) is a jump target like any chat", () => {
  const seen = [];
  const history = [jumpEntry({ id: "team/ben-room", title: "Ben" })];
  const step = popJumpEntry(history, id => { seen.push(id); return true; });
  assert.equal(step.entry.id, "team/ben-room");
  assert.deepEqual(seen, ["team/ben-room"], "liveness is asked of the People key itself");
  assert.equal(step.skipped, 0);
});

test("U-17 a removed target (deleted chat or left group) is skipped and counted, and the next live step is used", () => {
  const gone = new Set(["aaaa-B", "team/left-group"]);
  const history = [
    jumpEntry({ id: "aaaa-A", title: "A" }),
    jumpEntry({ id: "team/left-group", title: "Left" }),
    jumpEntry({ id: "aaaa-B", title: "B" }),
  ];
  const step = popJumpEntry(history, id => !gone.has(id));
  assert.equal(step.entry.id, "aaaa-A", "the first live step under the removed ones");
  assert.equal(step.skipped, 2, "both removed steps were skipped");
  assert.deepEqual(step.history, [], "skipped steps leave the history");
});

test("U-17 when every step was removed the history empties and the caller gets no target", () => {
  const step = popJumpEntry([jumpEntry({ id: "aaaa-A" }), jumpEntry({ id: "team/x" })], () => false);
  assert.equal(step.entry, null);
  assert.deepEqual(step.history, []);
  assert.equal(step.skipped, 2);
  assert.match(JUMP_SKIPPED_TOAST, /no longer here/);
});

/* ---- key rules: ⌥← (macOS) / Alt+← (elsewhere, iPad keyboard) ---- */

const KEY = { key: "ArrowLeft", altKey: true, metaKey: false, ctrlKey: false, shiftKey: false, repeat: false,
  editable: false, empty: true, overlay: false, historyLength: 1 };
const keyDecision = patch => jumpKeyDecision({ ...KEY, ...patch });

test("U-17 a fresh Alt/⌥+← outside any field pops one step and always takes the default away", () => {
  assert.deepEqual(keyDecision({}), { pop: true, preventDefault: true });
});

test("U-17 with no history the key still never reaches the browser (no navigation away from scimux)", () => {
  assert.deepEqual(keyDecision({ historyLength: 0 }), { pop: false, preventDefault: true });
});

test("U-17 other keys and other modifiers are not the jump key", () => {
  assert.deepEqual(keyDecision({ key: "ArrowRight" }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ key: "a" }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ altKey: false }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ metaKey: true }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ ctrlKey: true }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ shiftKey: true }), { pop: false, preventDefault: false });
});

test("U-17 held ⌥← (event.repeat) never pops, though it is still kept from the browser", () => {
  assert.deepEqual(keyDecision({ repeat: true }), { pop: false, preventDefault: true });
});

test("U-17 a focused field with text keeps ⌥← as word-left: no pop and no preventDefault", () => {
  assert.deepEqual(keyDecision({ editable: true, empty: false }), { pop: false, preventDefault: false });
});

test("U-17 a held ⌥← in a non-empty prompt never jumps", () => {
  assert.deepEqual(keyDecision({ editable: true, empty: false, repeat: true }), { pop: false, preventDefault: false });
});

test("U-17 an empty focused field pops on a fresh press, and held in an empty field it does not pop", () => {
  assert.deepEqual(keyDecision({ editable: true, empty: true }), { pop: true, preventDefault: true });
  assert.deepEqual(keyDecision({ editable: true, empty: true, repeat: true }), { pop: false, preventDefault: true });
});

test("U-17 inside Find (or a pushed preview) ⌥← stays text editing: never a jump", () => {
  assert.deepEqual(keyDecision({ overlay: true }), { pop: false, preventDefault: false });
  assert.deepEqual(keyDecision({ overlay: true, editable: true, empty: true }), { pop: false, preventDefault: false });
});

/* ---- restore: scroll, draft and caret of the place the user left ---- */

test("U-17 the restore plan puts back the draft only when the prompt differs from it", () => {
  const entry = jumpEntry({ id: "aaaa-A", draft: "Ask the poller about", scroll: 300, caret: 9 });
  assert.deepEqual(jumpRestorePlan(entry, { draft: "Ask the poller about" }),
    { setDraft: null, caret: 9, scroll: 300, focusPrompt: true });
  assert.deepEqual(jumpRestorePlan(entry, { draft: "" }).setDraft, "Ask the poller about");
});

test("U-17 an empty origin draft is restored as empty, and no caret means the prompt is not focused", () => {
  const entry = jumpEntry({ id: "aaaa-A", draft: "", scroll: 0, caret: null });
  assert.deepEqual(jumpRestorePlan(entry, { draft: "typed since" }),
    { setDraft: "", caret: null, scroll: 0, focusPrompt: false });
});

/* ---- touch label: "‹ <previous chat title>" when no Find trail is live ---- */

test("U-17 with no return context the header names the previous chat while the history is not empty", () => {
  const previous = jumpEntry({ id: "aaaa-A", title: "Poller timeout" });
  const st = chatBackState(null, { previous });
  assert.equal(st.hasReturn, false, "no Find-style pill, so the desktop display rule stays as before");
  assert.equal(st.label, "Poller timeout");
  assert.equal(st.html, "&#8249; Poller timeout");
  assert.equal(st.ariaLabel, "back to Poller timeout");
});

test("U-17 the previous-chat label falls back to Activities when the step has no title", () => {
  assert.equal(chatBackState(null, { previous: jumpEntry({ id: "aaaa-A" }) }).label, DEFAULT_BACK_LABEL);
  assert.equal(chatBackState(null, {}).label, DEFAULT_BACK_LABEL);
});

test("U-17 a live Find return still wins: right after a Find jump the header reads Return to Search", () => {
  const ctx = makeReturnContext(RETURN_SEARCH);
  const st = chatBackState(ctx, { previous: jumpEntry({ id: "aaaa-A", title: "Poller timeout" }) });
  assert.equal(st.hasReturn, true);
  assert.equal(st.html, "&#8249; Return to Search");
});

test("U-17 the previous-chat control names its shortcut: ⌥← on Apple platforms, Alt+← elsewhere", () => {
  const previous = jumpEntry({ id: "aaaa-A", title: "Poller timeout" });
  assert.match(chatBackState(null, { previous, mac: true }).title, /⌥←/);
  assert.match(chatBackState(null, { previous, mac: false }).title, /Alt\+←/);
  assert.equal(chatBackState(null, {}).title, "", "no history, no shortcut tooltip");
});
