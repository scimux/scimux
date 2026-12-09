/* R3c: a jump records its place as a distance from the bottom. Earlier history
   grows the list at the top, so a saved scrollTop lands on the bottom once
   that history is unloaded. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { jumpEntry, jumpRestorePlan } from "../js/returnto.js";

const here = dirname(fileURLToPath(import.meta.url));
const source = (rel) => readFileSync(join(here, rel), "utf8");
const clientHeight = 700;

function sliceBetween(src, start, end){
  const i = src.indexOf(start);
  if (i < 0) return "";
  const j = src.indexOf(end, i + start.length);
  return j < 0 ? "" : src.slice(i, j);
}

test("R3 a jump captured at scrollTop 3525 with max 4330 stores the distance from the bottom", () => {
  const entry = jumpEntry({
    id: "chat-a", scroll: 3525, scrollHeight: 4330 + clientHeight, clientHeight,
  });
  assert.equal(entry.scroll, 4330 - 3525);
});

test("R3 that distance restores to 889 in a tail window whose max is 1694", () => {
  const entry = jumpEntry({
    id: "chat-a", scroll: 3525, scrollHeight: 4330 + clientHeight, clientHeight,
  });
  assert.equal(jumpRestorePlan(entry, {
    scrollHeight: 1694 + clientHeight, clientHeight,
  }).scroll, 1694 - (4330 - 3525));
});

test("R3 a jump from the bottom of a long list returns to the bottom of the tail", () => {
  const entry = jumpEntry({
    id: "chat-a", scroll: 4330, scrollHeight: 4330 + clientHeight, clientHeight,
  });
  assert.equal(entry.scroll, 0);
  assert.equal(jumpRestorePlan(entry, {
    scrollHeight: 1694 + clientHeight, clientHeight,
  }).scroll, 1694);
});

test("R3 a place that sat in unloaded history clamps to the top of the tail", () => {
  const entry = jumpEntry({
    id: "chat-a", scroll: 3525, scrollHeight: 4330 + clientHeight, clientHeight,
  });
  assert.equal(jumpRestorePlan(entry, {
    scrollHeight: 400 + clientHeight, clientHeight,
  }).scroll, 0);
});

test("R3 a jump with no scroll offset records the whole distance from the bottom", () => {
  assert.equal(jumpEntry({ id: "chat-a", scrollHeight: 1694 + clientHeight, clientHeight }).scroll, 1694);
});

test("R3 a jump past the bottom records no distance", () => {
  assert.equal(jumpEntry({
    id: "chat-a", scroll: 5000, scrollHeight: 4330 + clientHeight, clientHeight,
  }).scroll, 0);
});

test("R3 a jump without both box edges keeps the scroll number it was given", () => {
  assert.equal(jumpEntry({ id: "chat-a", scroll: 412, scrollHeight: 1000 }).scroll, 412);
  const entry = jumpEntry({ id: "chat-a", scroll: 300 });
  assert.equal(jumpRestorePlan(entry, { scrollHeight: 1000 }).scroll, 300);
  assert.equal(jumpRestorePlan(entry, { clientHeight: 700 }).scroll, 300);
});

test("R3 the shell reads the list geometry and lets the plan place the offset", () => {
  const app = source("../js/app.js");
  const capture = sliceBetween(app, "function captureJumpStep(){", "function jumpBack");
  const restore = sliceBetween(app, "function applyJumpRestore(){", "function returnFromChat");
  assert.match(capture, /scrollHeight/);
  assert.match(capture, /clientHeight/);
  assert.match(restore, /scrollHeight/);
  assert.match(restore, /clientHeight/);
  assert.match(restore, /preventScroll/);
  assert.doesNotMatch(restore, /afterFrame/);
});
