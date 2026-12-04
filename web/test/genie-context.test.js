import test from "node:test";
import assert from "node:assert/strict";
import { captureGenieContext, genieContextChip, plainSearchSeed, addContextToVisit } from "../js/genie-context.js";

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
