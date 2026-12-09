/* R3b: a field behind an open preview or note does not eat ⌥←, and a keyboard
   jump restore puts the scroll back after focus so a touch browser cannot
   leave the list at the bottom. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { jumpKeyDecision, jumpEntry } from "../js/returnto.js";
import * as returnto from "../js/returnto.js";

const here = dirname(fileURLToPath(import.meta.url));
const source = (rel) => readFileSync(join(here, rel), "utf8");
const jumpRestoreActions = returnto.jumpRestoreActions || (() => []);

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

test("R3 Alt+Left closes a preview when a non-empty prompt behind it has focus", () => {
  assert.deepEqual(keyDecision({
    preview: true, editable: true, empty: false, inPreview: false,
  }), { pop: true, preventDefault: true, close: "preview" });
});

test("R3 Alt+Left in a non-empty field inside the open note still does nothing", () => {
  assert.deepEqual(keyDecision({
    note: true, editable: true, empty: false, inNote: true,
  }), NONE);
});

test("R3 Alt+Left closes a note when the non-empty field is outside the workspace", () => {
  assert.deepEqual(keyDecision({
    note: true, editable: true, empty: false, inNote: false,
  }), { pop: true, preventDefault: true, close: "note" });
});

test("R3 a non-empty prompt still keeps Alt+Left when no surface is open", () => {
  assert.deepEqual(keyDecision({ editable: true, empty: false }), NONE);
});

test("R3 a field inside the preview still keeps Alt+Left", () => {
  assert.deepEqual(keyDecision({
    preview: true, editable: true, empty: false, inPreview: true,
  }), NONE);
});

test("R3 a keyboard jump restore focuses without scrolling, then restores the offset, then again next frame", () => {
  const entry = jumpEntry({ id: "chat-a", scroll: 890, draft: "origin draft words", caret: 4 });
  assert.deepEqual(jumpRestoreActions(entry, { draft: "", focus: true }), [
    { type: "draft", text: "origin draft words" },
    { type: "focus", caret: 4, preventScroll: true },
    { type: "scroll", top: 890 },
    { type: "scroll", top: 890, afterFrame: true },
  ]);
});

test("R3 a jump restore with no caret and a matching draft only restores the offset", () => {
  const entry = jumpEntry({ id: "chat-a", scroll: 890, draft: "origin draft words", caret: null });
  assert.deepEqual(jumpRestoreActions(entry, { draft: "origin draft words", focus: true }), [
    { type: "scroll", top: 890 },
    { type: "scroll", top: 890, afterFrame: true },
  ]);
  assert.deepEqual(jumpRestoreActions(entry, { draft: "other words", focus: false }), [
    { type: "draft", text: "origin draft words" },
    { type: "scroll", top: 890 },
    { type: "scroll", top: 890, afterFrame: true },
  ]);
});

test("R3 the shell measures the field against the open surface and applies the restore order", () => {
  const app = source("../js/app.js");
  const jumpKey = sliceBetween(app, "/* U-17: ⌥←", "const titleInput");
  const restore = sliceBetween(app, "function applyJumpRestore(){", "function returnFromChat");
  assert.match(jumpKey, /closest\("#previewview"\)/);
  assert.match(jumpKey, /closest\("#notesworkspace"\)/);
  assert.match(jumpKey, /inPreview/);
  assert.match(jumpKey, /inNote/);
  assert.match(restore, /jumpRestoreActions\(/);
  assert.match(restore, /preventScroll/);
  assert.match(restore, /afterFrame/);
});
