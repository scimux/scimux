import test from "node:test";
import assert from "node:assert/strict";
import { captureGenieContext, genieContextChip, plainSearchSeed, addContextToVisit, genieAskContext } from "../js/genie-bar.js";

test("context capture labels sources and clips by Unicode characters", () => {
  const context = captureGenieContext({ kind: "selection", text: "é🙂x", note: "Draft plan", section: "Next", limit: 2 });
  assert.deepEqual(context, {
    kind: "selection", text: "é🙂", note: "Draft plan", section: "Next", clipped: true,
    label: "📝 Selection · Draft plan › Next (first 2 characters)",
  });
  assert.equal(genieContextChip(context), context.label);
});

test("context capture names section, message, and draft sources", () => {
  assert.equal(captureGenieContext({ kind: "section", text: "body", note: "Plan", section: "Next" }).label,
    "Section · Plan › Next");
  assert.equal(captureGenieContext({ kind: "message", text: "hello", chat: "Ada" }).label, "Message · Ada");
  assert.equal(captureGenieContext({ kind: "draft", text: "draft" }).label, "Draft");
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
  assert.equal(captureGenieContext().text, "");
  const fallback = captureGenieContext({ kind: "unknown", text: "abc", limit: 0.5 });
  assert.equal(fallback.kind, "draft");
  assert.equal(fallback.text, "abc");
  assert.equal(fallback.label, "Draft");
  assert.equal(genieContextChip(null), "");
  assert.equal(plainSearchSeed(fallback), "");
  assert.equal(addContextToVisit(null, null).context, null);
  assert.equal(genieAskContext(null), undefined);

  const selection = captureGenieContext({
    kind: "selection", text: "xy", note: "Plan", section: "Next", chat: "unused",
    noteId: "note-a", sectionId: "section-a", originalBody: "xyz", start: 0, end: 2, limit: 2,
  });
  assert.equal(selection.clipped, false);
  assert.equal(genieContextChip(selection), "📝 Selection · Plan › Next");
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
