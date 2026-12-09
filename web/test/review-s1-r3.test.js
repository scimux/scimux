/* R3: ⌥←/Alt+← steps back after every Find jump. A note workspace and a
   chat preview each record one origin and close on that key. Find itself
   stays a no-op. A preview followed by Open is one hop. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { jumpKeyDecision, jumpEntry, pushJumpEntry, chatBackState } from "../js/returnto.js";
import * as returnto from "../js/returnto.js";

const here = dirname(fileURLToPath(import.meta.url));
const source = (rel) => readFileSync(join(here, rel), "utf8");
const findJumpSurface = returnto.findJumpSurface || (() => "");
const jumpBackTitle = returnto.jumpBackTitle || (() => "");
const jumpShortcutTitle = returnto.jumpShortcutTitle || (() => "");

const KEY = {
  key: "ArrowLeft", altKey: true, metaKey: false, ctrlKey: false, shiftKey: false, repeat: false,
  editable: false, empty: true, overlay: false, historyLength: 1,
};
const keyDecision = (patch) => jumpKeyDecision({ ...KEY, ...patch });
const NONE = { pop: false, preventDefault: false };

function sliceBetween(src, start, end){
  const i = src.indexOf(start);
  if (i < 0) return "";
  const j = src.indexOf(end, i + start.length);
  return j < 0 ? "" : src.slice(i, j);
}

test("R3 Alt+Left in an open note workspace closes it and steps back", () => {
  assert.deepEqual(keyDecision({ note: true }), { pop: true, preventDefault: true, close: "note" });
});

test("R3 Alt+Left in an open preview closes it and steps back", () => {
  assert.deepEqual(keyDecision({ preview: true }), { pop: true, preventDefault: true, close: "preview" });
});

test("R3 Alt+Left inside Find does nothing even when a preview is also open", () => {
  assert.deepEqual(keyDecision({ overlay: true, preview: true, note: true }), NONE);
});

test("R3 Alt+Left with the caret in a non-empty note field does nothing", () => {
  assert.deepEqual(keyDecision({ note: true, editable: true, empty: false }), NONE);
});

test("R3 a held Alt+Left in a preview never closes it and never pops", () => {
  assert.deepEqual(keyDecision({ preview: true, repeat: true }), { pop: false, preventDefault: true });
});

test("R3 Alt+Left closes a preview even when there is no step to restore", () => {
  assert.deepEqual(keyDecision({ preview: true, historyLength: 0 }),
    { pop: false, preventDefault: true, close: "preview" });
});

test("R3 Alt+Left in a note opened with no step does not dismiss it", () => {
  assert.deepEqual(keyDecision({ note: true, historyLength: 0 }), { pop: false, preventDefault: true });
});

test("R3 Alt+Left in an empty note field still closes the workspace and steps back", () => {
  assert.deepEqual(keyDecision({ note: true, editable: true, empty: true }),
    { pop: true, preventDefault: true, close: "note" });
});

test("R3 an open preview wins over an open note, one close", () => {
  assert.deepEqual(keyDecision({ preview: true, note: true }),
    { pop: true, preventDefault: true, close: "preview" });
});

test("R3 a repeated Find step for the same origin is one hop", () => {
  const origin = jumpEntry({ id: "chat-a", title: "Chat A", scroll: 12, draft: "beta", caret: 2 });
  const again = jumpEntry({ id: "chat-a", title: "Renamed", scroll: 12, draft: "beta", caret: 2 });
  const history = pushJumpEntry([], origin);
  const next = pushJumpEntry(history, again, { sameOrigin: true, surface: "preview" });
  assert.equal(next.length, 1);
  assert.equal(next[0].title, "Chat A");
});

test("R3 a live chat Find jump does not record a second step for the same opening", () => {
  const origin = jumpEntry({ id: "chat-a", scroll: 12, draft: "beta", caret: 2 });
  const history = pushJumpEntry([], origin);
  const next = pushJumpEntry(history, jumpEntry({ id: "chat-b", scroll: 1, draft: "z", caret: 0 }), { sameOrigin: true, surface: "" });
  assert.equal(next.length, 1);
  assert.equal(next[0].id, "chat-a");
});

test("R3 a Find step with a different id, scroll, draft, or caret is kept", () => {
  const origin = jumpEntry({ id: "chat-a", scroll: 12, draft: "beta", caret: 2 });
  const history = pushJumpEntry([], origin);
  const opts = { sameOrigin: true };
  assert.equal(pushJumpEntry(history, jumpEntry({ id: "chat-b", scroll: 12, draft: "beta", caret: 2 }), opts).length, 2);
  assert.equal(pushJumpEntry(history, jumpEntry({ id: "chat-a", scroll: 40, draft: "beta", caret: 2 }), opts).length, 2);
  assert.equal(pushJumpEntry(history, jumpEntry({ id: "chat-a", scroll: 12, draft: "gamma", caret: 2 }), opts).length, 2);
  assert.equal(pushJumpEntry(history, jumpEntry({ id: "chat-a", scroll: 12, draft: "beta", caret: 4 }), opts).length, 2);
  assert.equal(pushJumpEntry([], origin, opts).length, 1);
  assert.equal(pushJumpEntry([], origin, { sameOrigin: true, surface: "note" }).length, 1);
});

test("R3 a Find jump to a note or a preview records a step and a live chat does not record twice", () => {
  assert.equal(findJumpSurface({ kind: "note", noteId: "n-1" }), "note");
  assert.equal(findJumpSurface({ kind: "bookmark", sourceUid: "uid-a" }), "preview");
  assert.equal(findJumpSurface({ kind: "message", uid: "uid-a" }, { jumpTarget: "preview" }), "preview");
  assert.equal(findJumpSurface({ kind: "message", uid: "uid-a" }), "preview");
  assert.equal(findJumpSurface({ kind: "message", uid: "uid-a" }, { jumpTarget: "unavailable" }), "preview");
  assert.equal(findJumpSurface({ kind: "message", node: "chat-a" }, { jumpTarget: "chat" }), "");
  assert.equal(findJumpSurface({ kind: "message", node: "chat-a", uid: "uid-a" }), "preview");
  assert.equal(findJumpSurface({ people: true }), "");
  assert.equal(findJumpSurface(null), "");
  assert.equal(findJumpSurface({ kind: "message", node: "chat-a" }, { jumpTarget: "unavailable" }), "");
  assert.equal(findJumpSurface({ kind: "bookmark" }), "");
  assert.equal(findJumpSurface({ kind: "message" }), "");
});

test("R3 the visible back control names the jump key from one helper", () => {
  const previous = jumpEntry({ id: "chat-a", title: "Chat A" });
  assert.equal(jumpBackTitle(true), chatBackState(null, { previous, mac: true }).title);
  assert.equal(jumpBackTitle(false), chatBackState(null, { previous, mac: false }).title);
  assert.equal(jumpShortcutTitle(true, true), "Back (⌥←)");
  assert.equal(jumpShortcutTitle(false, true), "Back (Alt+←)");
  assert.equal(jumpShortcutTitle(true, false), "");
  assert.equal(jumpShortcutTitle(false, false), "");
});

test("R3 Find records a jump step and Alt+Left closes the surface it opened", () => {
  const app = source("../js/app.js");
  const findJump = sliceBetween(app, "function findJump(t){", "function findJumpPeople");
  const selectFn = sliceBetween(app, "function select(id, how){", "/* U-17: ⌥←");
  const jumpKey = sliceBetween(app, "/* U-17: ⌥←", "const titleInput");
  const back = sliceBetween(app, "function renderChatBack(){", "function draftTextOf");
  assert.match(findJump, /findJumpSurface\(/);
  assert.match(findJump, /sameOrigin:\s*true/);
  assert.match(selectFn, /sameOrigin:\s*true/);
  assert.match(jumpKey, /preview:\s*previewOpen\(\)/);
  assert.match(jumpKey, /note:\s*wsOpen\(\)/);
  assert.match(jumpKey, /overlay:\s*!!searchFeature\?\.isOpen\(\)/);
  assert.doesNotMatch(jumpKey, /overlay:[^\n]*previewOpen/);
  const closeAt = jumpKey.indexOf('d.close === "preview"');
  const nullAt = jumpKey.indexOf("previewReturn = null", closeAt);
  const closePreviewAt = jumpKey.indexOf("closePreview()", nullAt);
  assert.ok(closeAt >= 0 && nullAt > closeAt && closePreviewAt > nullAt);
  assert.match(jumpKey, /d\.close === "note"/);
  assert.match(jumpKey, /closeWorkspace\(\)/);
  assert.match(back, /jumpShortcutTitle\(isApplePlatform\(\), jumpHistory\.length > 0\)/);
  assert.match(back, /#wsclose/);
  assert.match(back, /#previewclose/);
  assert.doesNotMatch(back, /#previewback/);
});
