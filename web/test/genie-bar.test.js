import test from "node:test";
import assert from "node:assert/strict";
import { genieNameCompletion, parseGenieCommand, genieBarAction, genieFeedHTML } from "../js/genie-bar.js";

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

test("Genie answer feed places each submitted question above its answer", () => {
  const html = genieFeedHTML({ answers: [{ seq: 4, question: "Summarize files", text: "Synthetic answer" }] });
  assert.match(html, /class="geniequestion"[^>]*>Summarize files<\/div>[\s\S]*class="genieanswer/);
});

test("Genie answer feed trims whitespace from the shown question", () => {
  const html = genieFeedHTML({ answers: [{ seq: 4, question: "  Summarize files  ", text: "Synthetic answer" }] });
  assert.match(html, /class="geniequestion"[^>]*>Summarize files<\/div>/);
  assert.doesNotMatch(html, /class="geniequestion"[^>]*>\s/);
});

test("Genie re-warm shows its named starting status and progress slider", () => {
  const html = genieFeedHTML({ name: "Ada", warming: true, status: "Ada is starting…" });
  assert.match(html, /class="genieprogress"/);
  assert.match(html, /role="status">Ada is starting…<\/div>/);
});

test("Genie command edge inputs cover unavailable and ambiguous configuration", () => {
  assert.equal(parseGenieCommand(null, null), null);
  assert.equal(parseGenieCommand("ask: check", [{ name: "Ada", default: true }, { name: "Ben", default: true }]), null);
  assert.equal(genieNameCompletion(null, genies), null);
  assert.equal(genieNameCompletion('"as', genies), null, "quoted text is not a command completion");
  assert.equal(genieNameCompletion('text " as', genies), null, "a completion inside quotes is not a command");
  assert.equal(genieNameCompletion("ad", null), null, "missing Genie data is not a completion source");
  assert.equal(genieNameCompletion("as", []), null, "ask requires exactly one default");
  assert.equal(genieNameCompletion("Ada:", genies), null, "a completed key has no ghost");
  assert.equal(genieNameCompletion("ad", [{ name: "Ada" }, null, { name: 7 }]).key, "Ada:");
  assert.equal(genieNameCompletion("ad", [{ name: "Ada" }, { name: "" }, {}]).key, "Ada:");
});

test("Genie action guards cover composition, empty copy, modifier variants, and unknown rows", () => {
  const rows = [{ kind: "answer" }, { kind: "other" }];
  assert.equal(genieBarAction({ question: "x" }, { key: "Enter", isComposing: true }), null);
  assert.equal(genieBarAction({ question: "x", composing: true }, { key: "Enter" }), null);
  assert.equal(genieBarAction({ zone: "field", question: " " }, { key: "Enter" }), null);
  assert.equal(genieBarAction({ zone: "field" }, { key: "Enter" }), null);
  assert.equal(genieBarAction({ zone: "field", question: "x" }, { key: "ArrowDown" }), null);
  assert.equal(genieBarAction({ zone: "field", rows: [] }, { key: "c", ctrlKey: true }), null);
  assert.equal(genieBarAction({ zone: "field", rows }, { key: "C", ctrlKey: true, altKey: true }), null);
  assert.equal(genieBarAction({ zone: "list", selected: 8, rows }, { key: "Enter" }), null);
  assert.equal(genieBarAction({ zone: "list", selected: 1, rows }, { key: "Enter" }), null);
});

test("Genie feed handles empty steps, absent choices, fallback labels, and unavailable rows", () => {
  const empty = genieFeedHTML({ answers: null, steps: 2, step_list: null, pending_permission: {
    options: null,
  }, trust_needed: true, status: "<waiting>" });
  assert.match(empty, /Show steps \(2\)/);
  assert.doesNotMatch(empty, /<ol>/);
  assert.match(empty, /data-genie-allow="" disabled/);
  assert.match(empty, /data-genie-deny="" disabled/);
  assert.match(empty, /Genie wants to use a tool/);
  assert.match(empty, /Claude asks to trust the Genie/);
  assert.match(empty, /&lt;waiting&gt;/);
  assert.doesNotMatch(empty, /genieprogress/);
  const defaults = genieFeedHTML({
    answers: [{}, { text: "chosen" }], zone: "list", selected: 0,
    steps: 1, step_list: [{ kind: "read" }, {}],
    pending_permission: { title: "", options: [
      { kind: "allow_always", key: "A" }, { kind: "reject_always", key: "D" },
    ] },
  }, text => `!${text}!`);
  assert.match(defaults, /class="genieanswer bubble selected"/);
  assert.match(defaults, /class="genieanswer bubble"/);
  assert.match(defaults, /!Step!/);
  assert.match(defaults, /data-genie-allow="!A!"/);
  assert.match(defaults, /data-genie-deny="!D!"/);
});

test("Genie permission and trust rows expose their selected action state", () => {
  const permissionSelected = genieFeedHTML({
    zone: "list", selected: 0,
    pending_permission: { title: "Run", options: [] }, trust_needed: true,
  });
  assert.match(permissionSelected, /geniepermission selected/);
  const trustSelected = genieFeedHTML({
    zone: "list", selected: 1,
    pending_permission: { title: "Run", options: [] }, trust_needed: true,
  });
  assert.match(trustSelected, /genietrust selected/);
});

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


test("Genie answers render supported Markdown in a focusable block row", () => {
  const html = genieFeedHTML({ answers: [{ seq: 9, text: "# Heading\n\n**bold** and *italic* with `code`\n\n- one\n- two\n\n> quoted\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n```\n<x>\n```\n\n[site](https://example.test/path)" }], zone: "list", selected: 0 });
  assert.match(html, /<div[^>]*role="option"[^>]*id="genie-answer-0"[^>]*tabindex="-1"[^>]*aria-selected="true"/);
  assert.match(html, /<h1>Heading<\/h1>[\s\S]*<strong>bold<\/strong>[\s\S]*<em>italic<\/em>[\s\S]*<code>code<\/code>/);
  assert.match(html, /<ul><li>one<\/li><li>two<\/li><\/ul>[\s\S]*<blockquote>quoted<\/blockquote>[\s\S]*<table>/);
  assert.match(html, /<pre><code>&lt;x&gt;<\/code><\/pre>[\s\S]*<a href="https:\/\/example\.test\/path" target="_blank" rel="noopener">site<\/a>/);
  assert.doesNotMatch(html, /<button[^>]*class="genieanswer/);
});

test("Genie answer Markdown escapes hostile markup and leaves active schemes unlinked", () => {
  const html = genieFeedHTML({ answers: [{ text: "<img src=x onerror=alert(1)> [bad](javascript:alert(1))" }] });
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/);
  assert.doesNotMatch(html, /<img\b|href="javascript:/i);
  assert.match(html, /\[bad\]\(javascript:alert\(1\)\)/);
});

test("Genie answer rows preserve plain and empty Markdown bodies", () => {
  const html = genieFeedHTML({ answers: [{ text: "Plain answer" }, { text: "" }] });
  assert.match(html, /<p>Plain answer<\/p>/);
  assert.match(html, /data-genie-row="1" tabindex="-1" aria-selected="false"><\/div>/);
});
