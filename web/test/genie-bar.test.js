/* Pure Genie command parsing and dynamic Find completion. */
import test from "node:test";
import assert from "node:assert/strict";
import { genieNameCompletion, parseGenieCommand } from "../js/genie-bar.js";

const genies = [
  { name: "Ada", default: false },
  { name: "Peter", default: true },
  { name: "Perry", default: false },
];

test("Genie command recognizes a name at the start, case-insensitively", () => {
  assert.deepEqual(parseGenieCommand("aDA: summarize files", genies), {
    name: "Ada", question: "summarize files", via: "name",
  });
  assert.deepEqual(parseGenieCommand("Peter:", genies), {
    name: "Peter", question: "", via: "name",
  });
});

test("ask: resolves only to the configured default Genie", () => {
  assert.deepEqual(parseGenieCommand("ask: check this", genies), {
    name: "Peter", question: "check this", via: "default",
  });
  assert.equal(parseGenieCommand("ask: check", genies.filter((g) => !g.default)), null);
});

test("ordinary text, unknown names, and later colons remain search text", () => {
  assert.equal(parseGenieCommand("ask about Ada", genies), null);
  assert.equal(parseGenieCommand("Unknown: question", genies), null);
  assert.equal(parseGenieCommand("find: Ada:", genies), null);
});

test("Genie completion follows U-10: default alias, unique prefix, and built-in priority", () => {
  assert.deepEqual(genieNameCompletion("as", genies), { key: "ask:", ghost: "k:", name: "Peter", via: "default" });
  assert.deepEqual(genieNameCompletion("ad", genies), { key: "Ada:", ghost: "a:", name: "Ada", via: "name" });
  assert.equal(genieNameCompletion("pe", genies), null, "ambiguous Genie prefixes are not completed");
  assert.equal(genieNameCompletion("f", [{ name: "Fargo" }]), null, "the existing files: completion wins");
  assert.equal(genieNameCompletion("z", genies), null);
});

import { genieBarAction, genieFeedHTML } from "../js/genie-bar.js";

test("Genie bar keys only produce ask on Enter and map rows to primary actions", () => {
  const rows = [{ kind: "answer", text: "Twelve docs." }, { kind: "permission" }, { kind: "trust" }];
  assert.equal(genieBarAction({ zone: "field", question: "count files", rows }, { key: "Enter" }), "ask");
  assert.equal(genieBarAction({ zone: "field", question: "count files", rows, busy: true }, { key: "Enter" }), null);
  assert.equal(genieBarAction({ zone: "list", selected: 0, rows }, { key: "Enter" }), "copy");
  assert.equal(genieBarAction({ zone: "list", selected: 1, rows }, { key: "Enter" }), "allow");
  assert.equal(genieBarAction({ zone: "list", selected: 2, rows }, { key: "Enter" }), "trust");
  assert.equal(genieBarAction({ zone: "list", selected: 1, rows }, { key: "Escape" }), "deny");
  assert.equal(genieBarAction({ zone: "field", rows: [rows[0]], busy: true }, { key: "Escape" }), "stop-close");
  assert.equal(genieBarAction({ zone: "field", rows: [rows[0]] }, { key: "Escape" }), "close");
  assert.equal(genieBarAction({ zone: "field", rows }, { key: "c", metaKey: true }), "copy");
});

test("Genie answer feed escapes rows, collapses steps, and exposes permission/trust actions", () => {
  const html = genieFeedHTML({
    busy: true, answers: [{ seq: 4, text: "<twelve>" }], steps: 2,
    step_list: [{ title: "Read docs", kind: "read" }], selected: 0, zone: "list",
    pending_permission: { request_id: "req-1", title: "Write docs", options: [
      { key: "1", name: "Allow once", kind: "allow" }, { key: "2", name: "Deny", kind: "reject" },
    ] },
    trust_needed: true,
  });
  assert.match(html, /class="genieprogress"/);
  assert.match(html, /&lt;twelve&gt;/);
  assert.match(html, /<details/);
  assert.match(html, /Show steps/);
  assert.match(html, /data-genie-allow="1"/);
  assert.match(html, /data-genie-deny="2"/);
  assert.match(html, /data-genie-trust/);
});
