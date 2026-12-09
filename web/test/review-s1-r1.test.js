/* R1: prompt text is never a Find draft. A selection inside a prompt field
   becomes ordinary Find text. Note and message selections keep their chips. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { captureGenieContext, captureGenieContextFromSources } from "../js/genie-bar.js";
import * as genie from "../js/genie-bar.js";
import { findHarness, settle, press } from "./review-s1-dom.js";

const here = dirname(fileURLToPath(import.meta.url));
const source = (rel) => readFileSync(join(here, rel), "utf8");
const promptFieldSelection = genie.promptFieldSelection || (() => "missing");
const findCapturePlan = genie.findCapturePlan || (() => ({ context: "missing", fieldText: null, fresh: false }));

const collapsed = { isCollapsed: true, toString: () => "" };

function textNode(parent){
  return { nodeType: 3, parentElement: parent };
}

function contentEditable(id, parent){
  const field = {
    id, isContentEditable: true, parentElement: parent || null,
    contains(n){ return n === field || n === field._text; },
    closest(sel){
      if (sel === "#" + id) return field;
      return parent && parent.closest ? parent.closest(sel) : null;
    },
  };
  field._text = textNode(field);
  return field;
}

function selectionIn(field, text, { rangeThrows = false } = {}){
  const anchor = field._text;
  return {
    isCollapsed: false,
    anchorNode: anchor,
    toString(){ return text; },
    getRangeAt(){
      if (rangeThrows) throw new Error("no range");
      return { commonAncestorContainer: anchor };
    },
  };
}

function textarea(id, value, start, end, parent){
  return {
    id, tagName: "TEXTAREA", value, selectionStart: start, selectionEnd: end,
    parentElement: parent || null,
    closest(sel){ return parent && parent.closest ? parent.closest(sel) : null; },
  };
}

const FIND_ROW = {
  status: "ok", generation: 1, zone: "UTC", tokens: [], corrections: [],
  total: 1, partial: false, next: "", rows: [],
  sections: [{
    name: "other_chats", total: 1, more: 0, next: "",
    rows: [{
      kind: "message", id: "message|c1|0|1", field: "text", time: "2026-11-01T08:00:00Z",
      excerpt: { before: "", match: "poller", after: "" },
      chat: { kind: "live", node: "chat-a", uid: "uid-a", title: "Chat A", archived: false },
      address: { segment: 0, record: 1 }, bookmarked: false,
    }],
  }],
};

function searched(h, q){
  const needle = "q=" + encodeURIComponent(q);
  return h.requests.some((u) => u.includes("/api/search") && u.includes(needle));
}

async function openFind(captured, { preset = "", find } = {}){
  const h = findHarness({ find, deps: { captureContext: () => captured } });
  if (preset) h.roots.searchinput.value = preset;
  h.feature.open();
  await settle();
  h.flush(0);
  await settle();
  return h;
}

test("R1 unselected prompt text is not a Find context and leaves the field unchanged", async () => {
  const prompt = contentEditable("prompt");
  const captured = captureGenieContextFromSources({
    activeElement: prompt, selection: collapsed, draft: "unsent words",
  });
  const h = await openFind(captured, { preset: "kept query" });
  assert.deepEqual({
    captured, value: h.roots.searchinput.value, chip: h.roots.searchcontext.innerHTML,
  }, { captured: null, value: "kept query", chip: "" });
  h.feature.destroy();
});

test("R1 a returning Find visit is restored when the prompt has no selection", async () => {
  let captured = null;
  const h = findHarness({ find: FIND_ROW, deps: { captureContext: () => captured } });
  h.feature.open();
  await settle();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  press(h, "ArrowDown");
  press(h, "Enter");
  assert.equal(h.roots.searchoverlay.hidden, true);
  assert.equal(h.jumps.length, 1);
  captured = captureGenieContextFromSources({
    activeElement: contentEditable("prompt"), selection: collapsed, draft: "unsent words",
  });
  h.feature.open();
  await settle();
  assert.equal(h.roots.searchinput.value, "poller");
  assert.equal(h.roots.searchcontext.innerHTML, "");
  h.feature.destroy();
});

test("R1 a partial selection in #prompt is the Find field and a search runs", async () => {
  const prompt = contentEditable("prompt");
  const captured = captureGenieContextFromSources({
    activeElement: prompt, selection: selectionIn(prompt, "beta"), draft: "alpha beta",
  });
  assert.deepEqual(captured, { promptText: "beta" });
  const h = await openFind(captured);
  assert.deepEqual({
    value: h.roots.searchinput.value,
    chip: h.roots.searchcontext.innerHTML,
    searched: searched(h, "beta"),
  }, { value: "beta", chip: "", searched: true });
  h.feature.destroy();
});

test("R1 a full selection in #prompt is the Find field and a search runs", async () => {
  const prompt = contentEditable("prompt");
  const captured = captureGenieContextFromSources({
    activeElement: prompt, selection: selectionIn(prompt, "alpha beta"), draft: "alpha beta",
  });
  assert.deepEqual(captured, { promptText: "alpha beta" });
  const h = await openFind(captured);
  assert.equal(h.roots.searchinput.value, "alpha beta");
  assert.equal(searched(h, "alpha beta"), true);
  assert.equal(h.roots.searchcontext.innerHTML, "");
  h.feature.destroy();
});

test("R1 a partial selection in a textarea prompt is the Find field and a search runs", async () => {
  const field = textarea("nc_prompt", "alpha beta gamma", 6, 10);
  const captured = captureGenieContextFromSources({
    activeElement: field, selection: collapsed, draft: "alpha beta gamma",
  });
  assert.deepEqual(captured, { promptText: "beta" });
  const h = await openFind(captured);
  assert.equal(h.roots.searchinput.value, "beta");
  assert.equal(searched(h, "beta"), true);
  assert.equal(h.roots.searchcontext.innerHTML, "");
  h.feature.destroy();
});

test("R1 a full selection in a textarea prompt is the Find field and a search runs", async () => {
  const value = "alpha beta gamma";
  const field = textarea("nc_prompt", value, 0, value.length);
  const captured = captureGenieContextFromSources({
    activeElement: field, selection: collapsed, draft: value,
  });
  assert.deepEqual(captured, { promptText: value });
  const h = await openFind(captured);
  assert.equal(h.roots.searchinput.value, value);
  assert.equal(searched(h, value), true);
  h.feature.destroy();
});

test("R1 a selection in #bookmarkprompt is the Find field and a search runs", async () => {
  const field = contentEditable("bookmarkprompt");
  const captured = captureGenieContextFromSources({
    activeElement: field, selection: selectionIn(field, "beta"), draft: "alpha beta",
  });
  assert.deepEqual(captured, { promptText: "beta" });
  const h = await openFind(captured);
  assert.equal(h.roots.searchinput.value, "beta");
  assert.equal(searched(h, "beta"), true);
  assert.equal(h.roots.searchcontext.innerHTML, "");
  h.feature.destroy();
});

test("R1 a selection inside a prompt-bar field is prompt text", () => {
  const bar = { id: "promptbar", parentElement: null, closest(){ return null; } };
  const field = contentEditable("", bar);
  bar.contains = (n) => n === bar || field.contains(n);
  const captured = captureGenieContextFromSources({
    activeElement: field, selection: selectionIn(field, "beta"),
  });
  assert.deepEqual(captured, { promptText: "beta" });
});

test("R1 a selection whose range is inside #prompt is prompt text when focus is elsewhere", () => {
  const prompt = contentEditable("prompt");
  const captured = captureGenieContextFromSources({
    activeElement: null, selection: selectionIn(prompt, "beta"),
  });
  assert.deepEqual(captured, { promptText: "beta" });
});

test("R1 a selection outside the focused prompt is not prompt text", () => {
  const prompt = contentEditable("prompt");
  const outside = textNode({ id: "other", parentElement: null });
  const captured = captureGenieContextFromSources({
    activeElement: prompt,
    selection: {
      isCollapsed: false, anchorNode: outside, toString: () => "beta",
      getRangeAt: () => ({ commonAncestorContainer: outside }),
    },
  });
  assert.equal(captured, null);
});

test("R1 a textarea prompt ignores window selection text and reads selectionStart", () => {
  const field = textarea("nc_prompt", "alpha beta gamma", 6, 10);
  const captured = captureGenieContextFromSources({
    activeElement: field,
    selection: { isCollapsed: false, toString: () => "window text", anchorNode: null },
  });
  assert.deepEqual(captured, { promptText: "beta" });
});

test("R1 a collapsed textarea prompt carries nothing", () => {
  const field = textarea("nc_prompt", "alpha beta gamma", 4, 4);
  assert.equal(captureGenieContextFromSources({
    activeElement: field, selection: { isCollapsed: false, toString: () => "window text" }, draft: "alpha beta gamma",
  }), null);
});

test("R1 promptFieldSelection reads a contenteditable range and a textarea range", () => {
  const prompt = contentEditable("prompt");
  assert.equal(promptFieldSelection({ activeElement: prompt, selection: selectionIn(prompt, "beta") }), "beta");
  const field = textarea("bookmarkprompt", "alpha beta", 6, 10);
  assert.equal(promptFieldSelection({ activeElement: field, selection: collapsed }), "beta");
  assert.equal(promptFieldSelection({
    activeElement: prompt, selection: selectionIn(prompt, "beta", { rangeThrows: true }),
  }), "beta");
  assert.equal(promptFieldSelection({ activeElement: null, selection: collapsed }), "");
  assert.equal(promptFieldSelection({}), "");
  const host = contentEditable("prompt");
  const span = { id: "", parentElement: host };
  const nested = { nodeType: 3, parentElement: span };
  host.contains = (n) => n === host || n === span || n === nested;
  assert.equal(promptFieldSelection({
    activeElement: null,
    selection: {
      isCollapsed: false, anchorNode: nested, toString: () => "beta",
      getRangeAt: () => ({ commonAncestorContainer: nested }),
    },
  }), "beta");
  const inner = contentEditable("", host);
  assert.equal(promptFieldSelection({ activeElement: inner, selection: selectionIn(inner, "beta") }), "beta");
  const bookmarkBar = { id: "bookmarkbar", parentElement: null };
  const bookmarkField = contentEditable("", bookmarkBar);
  assert.equal(promptFieldSelection({
    activeElement: bookmarkField, selection: selectionIn(bookmarkField, "beta"),
  }), "beta");
});

test("R1 a non-prompt field selection is not carried", () => {
  const chatdesc = textarea("chatdescinput", "secret words", 0, 12);
  assert.equal(captureGenieContextFromSources({ activeElement: chatdesc, selection: collapsed, draft: "unsent words" }), null);
  const note = textarea("", "note words here", 0, 10, { id: "workspace", parentElement: null, closest(){ return null; } });
  note.className = "wssecedit";
  assert.equal(captureGenieContextFromSources({ activeElement: note, selection: collapsed, draft: "unsent words" }), null);
  assert.equal(promptFieldSelection({ activeElement: chatdesc, selection: collapsed }), "");
});

test("R1 the draft context kind is gone", () => {
  assert.equal(captureGenieContext({ kind: "draft", text: "words" }), null);
  assert.equal(captureGenieContext({ kind: "unknown", text: "words" }), null);
  assert.equal(captureGenieContext(), null);
  const src = source("../js/genie-bar.js");
  assert.doesNotMatch(src, /"draft"/);
  assert.doesNotMatch(src, /`Draft/);
});

test("R1 a note selection and a message selection still capture their chips", () => {
  const note = { kind: "selection", text: "chosen words", note: "Plan", section: "Next", selected: true };
  assert.equal(captureGenieContextFromSources({
    noteContext: note, draft: "unsent words",
    activeElement: contentEditable("prompt"),
    selection: selectionIn(contentEditable("prompt"), "beta"),
  }), note);
  const chip = captureGenieContext(note);
  assert.equal(chip.kind, "selection");
  assert.match(chip.label, /Selection/);
  assert.match(chip.label, /Plan/);
  const selectedInChat = {
    isCollapsed: false, toString: () => "chosen message",
    anchorNode: { nodeType: 1, closest: (sel) => sel === ".turn" ? {} : null },
  };
  const message = captureGenieContextFromSources({ selection: selectedInChat, chat: "Chat A", draft: "unsent words" });
  assert.deepEqual(message, { kind: "message", text: "chosen message", chat: "Chat A", selected: true });
  assert.match(captureGenieContext(message).label, /Message/);
  const tapped = { kind: "message", text: "tapped", chat: "Chat A" };
  assert.equal(captureGenieContextFromSources({ selection: collapsed, messageContext: tapped, draft: "unsent words" }), tapped);
  assert.match(captureGenieContext({ kind: "section", text: "body", note: "Plan", section: "Next" }).label, /Section/);
});

test("R1 findCapturePlan puts prompt text in the field and drops a draft", () => {
  assert.deepEqual(findCapturePlan({ promptText: "beta" }), { context: null, fieldText: "beta", fresh: true });
  assert.deepEqual(findCapturePlan({ promptText: "" }), { context: null, fieldText: null, fresh: false });
  assert.deepEqual(findCapturePlan({ kind: "draft", text: "words", selected: true }), { context: null, fieldText: null, fresh: false });
  assert.deepEqual(findCapturePlan(null), { context: null, fieldText: null, fresh: false });
  assert.deepEqual(findCapturePlan("beta"), { context: null, fieldText: null, fresh: false });
  const sel = { kind: "selection", text: "needle", note: "Plan", section: "Next" };
  assert.deepEqual(findCapturePlan(sel), { context: sel, fieldText: null, fresh: true });
  const sec = { kind: "section", text: "body" };
  assert.deepEqual(findCapturePlan(sec), { context: sec, fieldText: null, fresh: true });
  const msgSel = { kind: "message", text: "hello", selected: true };
  assert.deepEqual(findCapturePlan(msgSel), { context: msgSel, fieldText: null, fresh: true });
  const msg = { kind: "message", text: "hello" };
  assert.deepEqual(findCapturePlan(msg), { context: msg, fieldText: null, fresh: false });
});

test("R1 a selection chip still clears the field and a section chip stays a chip", async () => {
  const selection = { kind: "selection", text: "chosen words", note: "Plan", section: "Next", selected: true };
  const selected = await openFind(selection);
  assert.equal(selected.roots.searchinput.value, "");
  assert.match(selected.roots.searchcontext.innerHTML, /Selection/);
  assert.equal(searched(selected, "chosen words"), true);
  selected.feature.destroy();
  const section = { kind: "section", text: "body", note: "Plan", section: "Next" };
  const quiet = await openFind(section, { preset: "kept query" });
  assert.equal(quiet.roots.searchinput.value, "");
  assert.match(quiet.roots.searchcontext.innerHTML, /Section/);
  assert.equal(searched(quiet, "body"), false);
  quiet.feature.destroy();
});

test("R1 a prompt selection starts a new visit instead of restoring the previous query", async () => {
  const prompt = contentEditable("prompt");
  let captured = null;
  const h = findHarness({ find: FIND_ROW, deps: { captureContext: () => captured } });
  h.feature.open();
  await settle();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  press(h, "ArrowDown");
  press(h, "Enter");
  assert.equal(h.jumps.length, 1);
  captured = captureGenieContextFromSources({
    activeElement: prompt, selection: selectionIn(prompt, "beta"), draft: "alpha beta",
  });
  h.feature.open();
  await settle();
  h.flush(0);
  await settle();
  assert.equal(h.roots.searchinput.value, "beta");
  assert.equal(h.roots.searchcontext.innerHTML, "");
  assert.equal(searched(h, "beta"), true);
  h.feature.destroy();
});

test("R1 captureSearchContext does not pass the composer draft", () => {
  const app = source("../js/app.js");
  const start = app.indexOf("function captureSearchContext");
  const end = app.indexOf("function searchOpen");
  assert.ok(start >= 0 && end > start);
  assert.doesNotMatch(app.slice(start, end), /draft:/);
});

test("R1 Find open applies findCapturePlan instead of clearing every captured context", () => {
  const search = source("../js/search.js");
  const start = search.indexOf("function open(opts)");
  const end = search.indexOf("function clearField");
  assert.ok(start >= 0 && end > start);
  const body = search.slice(start, end);
  assert.match(body, /findCapturePlan\(/);
  assert.doesNotMatch(body, /if \(capturedContext\) input\.value = ""/);
});
