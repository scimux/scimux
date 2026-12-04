import test from "node:test";
import assert from "node:assert/strict";
import { parseGenieCommand } from "../js/genie-bar.js";

test("reserved saved Genie names never shadow built-in Find commands", () => {
  for (const name of ["files", "chats", "messages", "notes", "bookmarks", "people", "groups", "group", "type", "kind", "in", "from", "until", "web", "re", "word", "or", "new"]){
    assert.equal(parseGenieCommand(`${name}: query`, [{ id: `old-${name}`, name }]), null, `${name}: stays owned by Find`);
  }
});

test("ask remains the default Genie alias even though it is reserved", () => {
  assert.deepEqual(parseGenieCommand("ask: query", [{ id: "one", name: "Ada", default: true }]), {
    name: "Ada", question: "query", via: "default",
  });
});
