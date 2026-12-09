import test from "node:test";
import assert from "node:assert/strict";
import { captureGenieContext, genieContextChip, plainSearchSeed, addContextToVisit, genieAskContext,
  captureGenieContextFromSources } from "../js/genie-bar.js";

test("context capture labels sources and clips by Unicode characters", () => {
  const context = captureGenieContext({ kind: "selection", text: "é🙂x", note: "Draft plan", section: "Next", limit: 2 });
  assert.deepEqual(context, {
    kind: "selection", text: "é🙂", snapshotText: "é🙂x", note: "Draft plan", section: "Next", clipped: true,
    selected: true,
    label: "📝 Selection · Draft plan › Next (first 2 characters)",
    displayLabel: "📝 Selection · Draft plan › Next",
  });
  assert.equal(genieContextChip(context), context.label);
  assert.equal(context.displayLabel, "📝 Selection · Draft plan › Next");
});

test("context capture names section, message, and draft sources", () => {
  assert.equal(captureGenieContext({ kind: "section", text: "body", note: "Plan", section: "Next" }).label,
    "Section · Plan › Next");
  assert.equal(captureGenieContext({ kind: "message", text: "hello", chat: "Ada" }).label, "Message · Ada");
  assert.equal(captureGenieContext({ kind: "draft", text: "draft" }), null);
});

test("selection seeds plain search and survives replacing the query in a visit", () => {
  const context = captureGenieContext({ kind: "selection", text: "needle", note: "Plan", section: "Next" });
  assert.equal(plainSearchSeed(context), "needle");
  assert.deepEqual(addContextToVisit({ origin: null, text: "needle", chips: [] }, context), {
    origin: null, text: "needle", chips: [], context,
  });
  assert.equal(addContextToVisit({ text: "own words", chips: [] }, context).text, "own words");
});

test("context helper fallbacks and ask metadata are bounded and serializable", () => {
  assert.equal(captureGenieContext(), null);
  assert.equal(captureGenieContext({ kind: "unknown", text: "abc", limit: 0.5 }), null);
  assert.equal(captureGenieContext({ kind: "section" }).text, "");
  assert.equal(genieContextChip(null), "");
  assert.equal(plainSearchSeed(null), "");
  assert.equal(addContextToVisit(null, null).context, null);
  assert.equal(genieAskContext(null), undefined);

  const selection = captureGenieContext({
    kind: "selection", text: "xyz", note: "Plan", section: "Next", chat: "unused",
    noteId: "note-a", sectionId: "section-a", originalBody: "xyz", start: 0, end: 2, limit: 2,
  });
  assert.equal(selection.snapshotText, "xyz", "the visit keeps the full captured source separately from the bounded projection");
  assert.equal(selection.clipped, true);
  assert.equal(genieContextChip(selection), "📝 Selection · Plan › Next (first 2 characters)");
  assert.deepEqual(genieAskContext(selection), {
    kind: "selection", text: "xy", note: "Plan", section: "Next", chat: "unused",
  });
  assert.equal(captureGenieContext({ kind: "selection", text: "x" }).label, "📝 Selection · Note › Section");
  const message = captureGenieContext({ kind: "message", text: "hello", chat: "Ada", limit: 2 });
  assert.equal(message.label, "Message · Ada (first 2 characters)");
  assert.deepEqual(genieAskContext(message), { kind: "message", text: "he", chat: "Ada" });
  const section = captureGenieContext({ kind: "section", text: "body", limit: 0 });
  assert.equal(section.label, "Section · Note › Section (first 0 characters)");
  assert.deepEqual(genieAskContext(section), { kind: "section", text: "" });
  assert.equal(captureGenieContext({ kind: "message", text: "x" }).label, "Message · Chat");
  assert.equal(plainSearchSeed(undefined), "");
  assert.equal(plainSearchSeed({ kind: "selection", text: "" }), "");
});

test("context source priority preserves note, selection, message, and draft semantics", () => {
  const note = { kind: "section", text: "note" };
  assert.equal(captureGenieContextFromSources({ noteContext: note, draft: "draft" }), note);
  const selectedInChat = {
    isCollapsed: false, toString: () => "chosen message",
    anchorNode: { nodeType: 1, closest: selector => selector === ".turn" ? {} : null },
  };
  assert.deepEqual(captureGenieContextFromSources({ selection: selectedInChat, chat: "Ada" }), {
    kind: "message", text: "chosen message", chat: "Ada", selected: true,
  });
  assert.equal(plainSearchSeed(captureGenieContext(captureGenieContextFromSources({ selection: selectedInChat, chat: "Ada" }))), "chosen message");
  const prompt = {
    id: "prompt", isContentEditable: true,
    contains(n){ return n === prompt || n === promptText || n === child; },
  };
  const promptText = { nodeType: 3, parentElement: prompt };
  const child = { id: "", isContentEditable: true, parentElement: prompt, contains(n){ return n === child || n === promptText; } };
  const selectedInComposer = {
    isCollapsed: false, toString: () => "selected draft", anchorNode: promptText,
    getRangeAt: () => ({ commonAncestorContainer: promptText }),
  };
  assert.deepEqual(captureGenieContextFromSources({
    activeElement: prompt, selection: selectedInComposer,
  }), { promptText: "selected draft" });
  assert.deepEqual(captureGenieContextFromSources({
    activeElement: child, selection: selectedInComposer,
  }), { promptText: "selected draft" });
  const collapsed = { isCollapsed: true, toString: () => "ignored" };
  const message = { kind: "message", text: "tapped", chat: "Ada" };
  assert.equal(captureGenieContextFromSources({ selection: collapsed, messageContext: message }), message);
  assert.equal(captureGenieContextFromSources({
    selection: { isCollapsed: false, toString: () => "" }, draft: "composer draft",
  }), null);
  assert.equal(captureGenieContextFromSources({ draft: "composer draft" }), null);
  assert.equal(captureGenieContextFromSources({}), null);
});
