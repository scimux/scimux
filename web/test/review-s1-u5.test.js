/* U5: a click on a permission or trust row selects it. Only the buttons and Enter approve. */
import test from "node:test";
import assert from "node:assert/strict";
import { findHarness, settle, press } from "./review-s1-dom.js";

function genieHarness(answer){
  const calls = [];
  const h = findHarness({
    deps: {
      api: async (path) => {
        calls.push(String(path));
        if (path === "/api/genies") return { genies: [{ name: "G1", node_id: "n-1", default: true }] };
        if (String(path).includes("/answers?")) return answer;
        return {};
      },
    },
  });
  return { h, calls };
}

const PERMISSION = {
  answers: [], busy: false, next: 0, trust_needed: false,
  pending_permission: {
    request_id: "request-1", title: "read files",
    options: [{ key: "y", kind: "allow" }, { key: "n", kind: "reject" }],
  },
};

const TRUST = { answers: [], busy: false, next: 0, trust_needed: true, pending_permission: null };

async function showGenie(answer){
  const { h, calls } = genieHarness(answer);
  h.feature.open();
  await settle();
  h.roots.searchinput.value = "G1: look here";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  h.flush(800);
  await settle();
  return { h, calls };
}

function rowTarget(index){
  const row = {
    dataset: { genieRow: String(index) },
    closest(sel){ return sel === "[data-genie-row]" ? row : null; },
  };
  return row;
}

function buttonTarget(sel){
  const button = { closest(s){ return s === sel ? button : null; } };
  return button;
}

function decisions(calls){
  return calls.filter((path) => path.endsWith("/key") || path.endsWith("/trust"));
}

test("U5 clicking a permission row selects it and does not allow", async () => {
  const { h, calls } = await showGenie(PERMISSION);
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-allow="y"/);
  const before = decisions(calls).length;
  h.roots.searchfeed.dispatch("click", { target: rowTarget(0) });
  await settle();
  assert.deepEqual({
    decisions: decisions(calls).length - before,
    selected: /geniepermission selected/.test(h.roots.searchfeed.innerHTML),
  }, { decisions: 0, selected: true });
  h.feature.destroy();
});

test("U5 clicking a trust row selects it and does not trust", async () => {
  const { h, calls } = await showGenie(TRUST);
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-trust/);
  const before = decisions(calls).length;
  h.roots.searchfeed.dispatch("click", { target: rowTarget(0) });
  await settle();
  assert.deepEqual({
    decisions: decisions(calls).length - before,
    selected: /genietrust selected/.test(h.roots.searchfeed.innerHTML),
  }, { decisions: 0, selected: true });
  h.feature.destroy();
});

test("U5 the Allow button and Enter still approve a permission", async () => {
  const { h, calls } = await showGenie(PERMISSION);
  h.roots.searchfeed.dispatch("click", { target: buttonTarget("[data-genie-allow]") });
  await settle();
  assert.ok(decisions(calls).some((path) => path.endsWith("/key")));
  const again = await showGenie(PERMISSION);
  press(again.h, "ArrowDown");
  press(again.h, "Enter");
  await settle();
  assert.ok(decisions(again.calls).some((path) => path.endsWith("/key")));
  again.h.feature.destroy();
  h.feature.destroy();
});

test("U5 the Trust button and Enter still approve trust", async () => {
  const { h, calls } = await showGenie(TRUST);
  h.roots.searchfeed.dispatch("click", { target: buttonTarget("[data-genie-trust]") });
  await settle();
  assert.ok(decisions(calls).some((path) => path.endsWith("/trust")));
  const again = await showGenie(TRUST);
  press(again.h, "ArrowDown");
  press(again.h, "Enter");
  await settle();
  assert.ok(decisions(again.calls).some((path) => path.endsWith("/trust")));
  again.h.feature.destroy();
  h.feature.destroy();
});
