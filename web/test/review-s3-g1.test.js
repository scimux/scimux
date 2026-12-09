/* G1: a Genie context taken from an assistant turn is marked as AI output. */
import test from "node:test";
import assert from "node:assert/strict";
import { AI_DISCLOSURE } from "../js/bookmarks.js";
import { captureGenieContext, captureGenieContextFromSources, genieAskContext } from "../js/genie-bar.js";

function classList(names){
  const set = new Set(names);
  return { contains: (name) => set.has(name) };
}

function turnSelection(text, turn){
  return {
    isCollapsed: false,
    toString: () => text,
    anchorNode: { nodeType: 1, closest: (sel) => (sel === ".turn" ? turn : null) },
  };
}

test("G1 genieAskContext marks an assistant message and leaves a user's own message plain", () => {
  const assistant = captureGenieContext({
    kind: "message", role: "assistant", text: "synthetic answer", chat: "Chat A",
  });
  const asked = genieAskContext(assistant);
  assert.equal(assistant.text, "synthetic answer");
  assert.equal(assistant.text.includes(AI_DISCLOSURE), false);
  assert.equal(asked.text.indexOf(AI_DISCLOSURE), 0);
  assert.equal(asked.text.indexOf(AI_DISCLOSURE, AI_DISCLOSURE.length), -1);
  assert.equal(asked.text.endsWith("synthetic answer"), true);
  assert.equal(asked.role, "assistant");

  const user = genieAskContext(captureGenieContext({
    kind: "message", role: "user", text: "my own words", chat: "Chat A",
  }));
  assert.equal(user.text, "my own words");
  assert.equal(user.text.includes(AI_DISCLOSURE), false);
  assert.equal(user.role, "user");
});

test("G1 a selection inside an assistant turn carries role assistant", () => {
  const assistant = captureGenieContextFromSources({
    selection: turnSelection("quoted answer", { classList: classList(["turn", "assistant"]) }),
    chat: "Chat A",
  });
  assert.equal(assistant.role, "assistant");
  assert.equal(assistant.kind, "message");
  assert.equal(assistant.text, "quoted answer");
  const asked = genieAskContext(captureGenieContext(assistant));
  assert.equal(asked.text.indexOf(AI_DISCLOSURE), 0);
  assert.equal(asked.text.endsWith("quoted answer"), true);

  const user = captureGenieContextFromSources({
    selection: turnSelection("my words", { classList: classList(["turn", "user"]) }),
    chat: "Chat A",
  });
  assert.equal(user.role, "user");

  const person = captureGenieContextFromSources({
    selection: turnSelection("from Blue", {
      classList: classList(["turn", "assistant", "gmsg"]),
      querySelector: (sel) => (sel === ".gwho" ? { textContent: "Blue" } : null),
    }),
    chat: "Chat A",
  });
  assert.equal(person.role, "person");
  assert.equal(person.who, "Blue");
  const quoted = genieAskContext(captureGenieContext(person));
  assert.match(quoted.text, /^\[Written by Blue, quoted from a shared chat — not written by me:\]\n\nfrom Blue$/);
  assert.equal(quoted.text.includes(AI_DISCLOSURE), false);

  const forwarded = genieAskContext(captureGenieContext({
    kind: "message", role: "user", prov: true, text: "forwarded", chat: "Chat A",
  }));
  assert.equal(forwarded.text.indexOf(AI_DISCLOSURE), 0);
  assert.equal(forwarded.text.endsWith("forwarded"), true);
  assert.equal(forwarded.role, "user");

  const other = captureGenieContext({ kind: "message", role: "other", text: "plain", chat: "Chat A" });
  assert.equal(other.role, undefined);
  assert.equal(genieAskContext(other).text, "plain");

  const unnamed = captureGenieContextFromSources({
    selection: turnSelection("anon", { classList: classList(["gmsg"]) }),
    chat: "Chat A",
  });
  assert.equal(unnamed.role, "person");
  assert.equal(unnamed.who, undefined);

  const nameless = captureGenieContextFromSources({
    selection: turnSelection("anon", {
      classList: classList(["gmsg"]),
      querySelector: () => ({ textContent: null }),
    }),
    chat: "Chat A",
  });
  assert.equal(nameless.role, "person");
  assert.equal(nameless.who, undefined);

  const blank = captureGenieContextFromSources({
    selection: turnSelection("words", { classList: classList([]) }),
    chat: "Chat A",
  });
  assert.equal(blank.role, undefined);
  assert.equal(blank.text, "words");
});
