/* R4: the selection chip's remove control sits inside the pill. */
import test from "node:test";
import assert from "node:assert/strict";
import { findHarness, settle } from "./review-s1-dom.js";

async function openContext(captured){
  const h = findHarness({ deps: { captureContext: () => captured } });
  h.feature.open();
  await settle();
  return h;
}

function pillWrapsRemove(html){
  return /<span class="findtoken geniecontext">[\s\S]*data-context-remove[\s\S]*<\/span>/.test(html)
    && /class="findtokenx"/.test(html)
    && !/<\/span>\s*<button\b[^>]*data-context-remove/.test(html);
}

test("R4 a selection chip's remove control sits inside the pill", async () => {
  const h = await openContext({
    kind: "selection", text: "chosen words", note: "Plan", section: "Next", selected: true,
  });
  const html = h.roots.searchcontext.innerHTML;
  assert.equal(pillWrapsRemove(html), true);
  assert.match(html, /class="geniecontext-expand"/);
  assert.match(html, /data-context-expand/);
  assert.match(html, /aria-label="Paste context: /);
  assert.match(html, /aria-label="Remove context /);
  assert.equal((html.match(/<button\b/g) || []).length, 2);
  h.feature.destroy();
});

test("R4 a section chip's remove control sits inside the pill", async () => {
  const h = await openContext({ kind: "section", text: "body", note: "Plan", section: "Next" });
  const html = h.roots.searchcontext.innerHTML;
  assert.equal(pillWrapsRemove(html), true);
  assert.match(html, /class="geniecontext-static"/);
  assert.equal((html.match(/<button\b/g) || []).length, 1);
  h.feature.destroy();
});
