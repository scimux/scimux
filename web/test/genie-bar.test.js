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
    name: "Ada", prompt: "summarize files", via: "name",
  });
  assert.deepEqual(parseGenieCommand("Peter:", genies), {
    name: "Peter", prompt: "", via: "name",
  });
});

test("ask: resolves only to the configured default Genie", () => {
  assert.deepEqual(parseGenieCommand("ask: check this", genies), {
    name: "Peter", prompt: "check this", via: "default",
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
