/* Parity of web/js/find-query.js with the shared Find key table
 * internal/findquery/testdata/keys.json (Genie G1, DECISIONS GN-10). The Go
 * side reads the same file in internal/findquery/keys_fixture_test.go. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

import { lexFind, newCommand, reservedFindWord } from "../js/find-query.js";

const here = dirname(fileURLToPath(import.meta.url));
const fixture = JSON.parse(
  readFileSync(join(here, "..", "..", "internal", "findquery", "testdata", "keys.json"), "utf8"),
);

/* keyRead reads "<word>: x" the way the bar does. It returns the key token and
   the People scope when the browser reads a key, or null when the word is text. */
function keyRead(word) {
  const r = lexFind(`${word}: x`, {});
  return r.tokens.length === 1 ? { key: r.tokens[0].key, people: r.people } : null;
}

test("every listed Find key is read as a key by find-query.js", () => {
  for (const k of fixture.keys) {
    const read = keyRead(k.key);
    assert.ok(read, `${k.key}: is text in the browser, the fixture lists it as a key`);
    assert.equal(read.key, k.key);
    if (k.class === "people") {
      assert.equal(read.people, k.scope, `${k.key}: scope`);
    }
  }
});

test("key recognition is case-insensitive, as the server's is", () => {
  assert.equal(keyRead("PEOPLE")?.key, "people");
  assert.equal(keyRead("Groups")?.people, "group");
});

test("reserved words are text to the browser's Find, and new: is its own command", () => {
  for (const w of fixture.reserved) {
    assert.equal(reservedFindWord(w), true, `${w} is reserved for Genie names`);
    if (w === "new") {
      assert.equal(keyRead(w), null, "new: is not a Find key");
      assert.deepEqual(newCommand("new: x"), { text: "x" });
      continue;
    }
    assert.equal(keyRead(w), null, `${w}: must stay literal text`);
    assert.equal(lexFind(`${w}: x`, {}).terms, `${w}: x`);
  }
});

test("words the fixture does not reserve are not read as keys", () => {
  for (const w of fixture.not_reserved) {
    assert.equal(reservedFindWord(w), false, `${w} remains available for Genie names`);
    assert.equal(keyRead(w), null, `${w}: is not a key`);
  }
});
