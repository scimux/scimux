/* Tests for web/js/find-query.js — the Universal Find presentation lexer.
 *
 * The shared fixture web/test/testdata/find-query-cases.json is the conformance
 * contract that internal/findquery also reads. Keys, spans, statuses,
 * corrections, terms, kinds, formats and scope must match it case by case.
 * The one deviation is named in SERVER_OWNED: a nonexistent local clock time
 * in a zone's spring-forward gap needs zone rules, so the server answers it. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

import {
  CODES, MAX_INPUT, MAX_TOKENS, MAX_TERMS, MAX_RELATIVE, MAX_SUGGESTIONS,
  classifyTime, lexFind, buildToken, chooserCommit,
  chooserRequest, chooserOptions, intervalLabel, keyCompletion,
} from "../js/find-query.js";

const here = dirname(fileURLToPath(import.meta.url));
const cases = JSON.parse(readFileSync(join(here, "testdata", "find-query-cases.json"), "utf8"));

/* Fixture case -> the reason the browser does not decide its status. */
const SERVER_OWNED = {
  "berlin-spring-gap-invalid": "a nonexistent local time needs zone rules; the server answers it",
};

const env = (c) => ({ hasOrigin: c.has_origin });
const lex = (input, hasOrigin = false) => lexFind(input, { hasOrigin });
const shape = (tokens) => tokens.map((t) => ({ key: t.key, start: t.start, end: t.end, status: t.status }));

/* ---- 1. The shared fixture is the contract ------------------------------ */

for (const c of cases) {
  test(`fixture ${c.name}: keys, spans, statuses, corrections, terms, kinds, formats, scope`, () => {
    const got = lexFind(c.input, env(c));
    const want = c.expect;
    if (SERVER_OWNED[c.name]) {
      assert.deepEqual(shape(got.tokens).map((t) => [t.key, t.start, t.end]),
        want.tokens.map((t) => [t.key, t.start, t.end]));
      return;
    }
    assert.deepEqual(shape(got.tokens), want.tokens.map((t) => ({ key: t.key, start: t.start, end: t.end, status: t.status })));
    assert.deepEqual(got.corrections.map((x) => x.code), want.corrections.map((x) => (typeof x === "string" ? x : x.code)));
    assert.equal(got.terms, want.terms);
    assert.deepEqual(got.kinds, want.kinds);
    assert.deepEqual(got.formats, want.formats);
    assert.deepEqual(got.scope, want.scope);
    assert.equal(got.people ?? "", want.people ?? "", "the People scope key");
  });
}

/* ---- 2. Input shape, limits and defaults -------------------------------- */

test("undefined input and a missing env read as empty", () => {
  const got = lexFind(undefined);
  assert.equal(got.terms, "");
  assert.deepEqual(got.tokens, []);
  assert.equal(lexFind(null, {}).terms, "");
});

test("an input over the rune limit is cut with a correction at the limit", () => {
  const got = lex("a".repeat(MAX_INPUT + 40));
  assert.equal(got.corrections[0].code, CODES.inputTooLong);
  assert.equal(got.corrections[0].start, MAX_INPUT);
  assert.equal(got.corrections[0].end, MAX_INPUT + 40);
  assert.equal(got.terms.length, MAX_TERMS, "the terms are cut to the legacy cap");
});

test("terms over the legacy 128-rune cap are cut, with a correction", () => {
  const got = lex("b".repeat(MAX_TERMS + 5));
  assert.equal(got.terms.length, MAX_TERMS);
  assert.equal(got.corrections.at(-1).code, CODES.termsTooLong);
});

test("an empty double-quoted phrase is no text and no correction", () => {
  const got = lex('""');
  assert.equal(got.terms, "");
  assert.deepEqual(got.corrections, []);
});

test("a key at the token limit becomes text, with too_many_tokens", () => {
  const got = lex("type:file ".repeat(MAX_TOKENS + 1));
  assert.equal(got.tokens.length, MAX_TOKENS);
  assert.ok(got.corrections.some((c) => c.code === CODES.tooManyTokens));
});

test("a bare value with a space after the colon is incomplete", () => {
  const got = lex("type: poller");
  assert.equal(got.tokens[0].status, "incomplete");
  assert.equal(got.terms, "poller");
});

test("an unterminated quote in a value is incomplete to the end", () => {
  const got = lex('in:"Chat title');
  assert.equal(got.tokens[0].status, "incomplete");
  assert.equal(got.tokens[0].end, 14);
});

test("a spelled amount followed by a non-space is not one value", () => {
  const got = lex("from:10 seconds agone");
  assert.equal(got.tokens[0].status, "invalid");
  assert.equal(got.tokens[0].value, "10");
});

test("a spelled amount at the end of input is one value", () => {
  const got = lex("from:5 minutes ago");
  assert.equal(got.tokens[0].status, "ok");
  assert.equal(got.tokens[0].end, 18);
});

test("a key with no letters or no colon is free text", () => {
  assert.deepEqual(lex(":poller").tokens, []);
  assert.deepEqual(lex("type").tokens, []);
});

test("a quoted operator-like phrase in free text stays literal", () => {
  const got = lex('"in:here" poller');
  assert.deepEqual(got.tokens, []);
  assert.equal(got.terms, "in:here poller");
});

test("an unbalanced opener in free text is a literal word", () => {
  assert.equal(lex('"poller').terms, '"poller');
});

test("an empty type value reads as incomplete and no kind", () => {
  const got = lex('type:""');
  assert.equal(got.tokens[0].status, "incomplete");
  assert.deepEqual(got.kinds, []);
});

test("a shortcut key with a value adds the value as text", () => {
  assert.equal(lex("chats:poller").terms, "poller");
  assert.deepEqual(lex("chats:poller").kinds, ["chat"]);
  assert.equal(lex("notes:").terms, "");
});

test("a single-quoted in: title is a scope; a single-quoted free phrase is not", () => {
  assert.deepEqual(lex("in:'harbor sync'").scope, { kind: "title", title: "harbor sync", quoted: true });
  assert.equal(lex("'harbor sync'").terms, "'harbor sync'");
});

test("an in: value that trims to empty is incomplete", () => {
  assert.equal(lex('in:"   "').tokens[0].status, "incomplete");
});

test("an in: value that is the bare word here is the origin when there is one", () => {
  assert.deepEqual(lex("in:HERE", true).scope, { kind: "here", title: "", quoted: false });
});

test("a quoted here is a title, never the origin", () => {
  assert.deepEqual(lex('in:"here"', true).scope, { kind: "title", title: "here", quoted: true });
});

/* ---- 3. Times: classification without resolving an instant -------------- */

test("classifyTime reads day, clock and other forms without an instant", () => {
  assert.deepEqual(classifyTime("today"), { cat: "day", prec: "day", frame: "rel", start: 0, end: 1 });
  assert.deepEqual(classifyTime("YESTERDAY"), { cat: "day", prec: "day", frame: "rel", start: -1, end: 0 });
  assert.equal(classifyTime("2026-11-01").cat, "day");
  assert.equal(classifyTime("10:00").cat, "clock");
  assert.equal(classifyTime("2026-11-01T10:00").frame, "local");
  assert.equal(classifyTime("2026-11-01T10:00:30").prec, "second");
  assert.equal(classifyTime("2026-11-01T10:00Z").frame, "utc");
});

test("classifyTime reports invalid calendar, clock and offset values", () => {
  assert.equal(classifyTime("2026-04-31").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-11-01T10:00:60").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-11-01T10:00+24:00").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-11-01T10:00+02:60").code, CODES.invalidDate);
  assert.equal(classifyTime("24:00").code, CODES.invalidDate);
  assert.equal(classifyTime("soon").code, CODES.unsupportedValue);
});

test("calendar rules cover month and day ranges and leap years", () => {
  assert.equal(classifyTime("2026-00-10").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-11-00").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-11-31").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-04-31").code, CODES.invalidDate);
  assert.equal(classifyTime("2026-04-30").cat, "day");
  assert.equal(classifyTime("2026-07-31").cat, "day");
  assert.equal(classifyTime("2000-02-29").cat, "day");
  assert.equal(classifyTime("2100-02-29").code, CODES.invalidDate);
  assert.equal(classifyTime("2028-02-29").cat, "day");
});

test("offsets with a minus sign and with seconds are read", () => {
  const minus = classifyTime("2026-11-01T10:00-05:00");
  assert.equal(minus.start, Date.UTC(2026, 10, 1, 15, 0, 0));
  const withSeconds = classifyTime("2026-11-01T10:00+02:00:30");
  assert.equal(withSeconds.start, Date.UTC(2026, 10, 1, 10, 0, 0) - (2 * 3600 + 30) * 1000);
});

test("relative amounts are bounded and each unit is read", () => {
  assert.equal(classifyTime("0h").code, CODES.outOfRange);
  assert.equal(classifyTime(`${MAX_RELATIVE + 1}s`).code, CODES.outOfRange);
  assert.equal(classifyTime(`${MAX_RELATIVE}d`).cat, "other");
  assert.equal(classifyTime("1s").frame, "server");
  assert.equal(classifyTime("2 weeks ago").frame, "server");
  assert.equal(classifyTime("1 hour ago").cat, "other");
  assert.equal(classifyTime("1 day ago").cat, "other");
  assert.equal(classifyTime("3 minutes ago").cat, "other");
  assert.equal(classifyTime("1 second ago").cat, "other");
  assert.equal(classifyTime("1 week ago").cat, "other");
});

test("a range across two frames, or with a server-owned end, is not called reversed", () => {
  const utc = lex("from:2026-11-01T10:00Z until:2026-11-02");
  assert.equal(utc.tokens[1].status, "ok");
  const rel = lex("from:2h until:2026-11-02");
  assert.equal(rel.tokens[1].status, "ok");
});

test("a reversed range is detected for two days, two clocks and two local times", () => {
  assert.equal(lex("from:2026-11-12 until:2026-11-11").tokens[1].code, CODES.reversedRange);
  assert.equal(lex("from:2026-11-12 until:2026-11-12").tokens[1].status, "ok");
  assert.equal(lex("from:10:00 until:10:00").tokens[1].code, CODES.reversedRange);
  assert.equal(lex("from:2026-11-01T10:00 until:2026-11-01T09:59").tokens[1].code, CODES.reversedRange);
  assert.equal(lex("from:today until:yesterday").tokens[1].code, CODES.reversedRange);
  assert.equal(lex("from:yesterday until:yesterday").tokens[1].status, "ok");
});

test("a second bound after a valid pair is checked against the first", () => {
  const got = lex("until:2026-11-12 from:2026-11-01 until:2026-11-02");
  assert.equal(got.tokens[2].code, CODES.duplicateBound);
});

test("a bound whose value is incomplete is not applied", () => {
  assert.equal(lex("until:  ").tokens[0].status, "incomplete");
});

test("the ambiguous pairs are caught in both orders", () => {
  assert.equal(lex("from:2026-11-01 until:10:00").tokens[1].code, CODES.ambiguousPrecision);
  assert.equal(lex("from:10:00 until:2026-11-12").tokens[1].code, CODES.ambiguousPrecision);
  assert.equal(lex("until:10:00 from:2026-11-01").tokens[1].code, CODES.ambiguousPrecision);
});

test("a bound with the other bound unset and of the other category is fine", () => {
  assert.equal(lex("from:10:00").tokens[0].status, "ok");
  assert.equal(lex("until:2026-11-12 from:10:00").tokens[1].status, "invalid");
});

/* ---- 4. Colon feedback: where the chooser opens ------------------------- */

test("a colon after a recognised key opens its chooser at the caret", () => {
  assert.deepEqual(chooserRequest("type:", 5), { key: "type", at: 5 });
  assert.deepEqual(chooserRequest("poller in:", 10), { key: "in", at: 10 });
  assert.deepEqual(chooserRequest("kind:", 5), { key: "type", at: 5 });
  assert.deepEqual(chooserRequest("files:", 6), { key: "files", at: 6 });
  assert.deepEqual(chooserRequest("from:", 5), { key: "from", at: 5 });
});

test("a glued or unrecognised key, or a caret that is not after a colon, opens nothing", () => {
  assert.equal(chooserRequest("xtype:", 6), null);
  assert.equal(chooserRequest("poller,type:", 12), null);
  assert.equal(chooserRequest("foo:", 4), null);
  assert.equal(chooserRequest("type", 4), null);
  assert.equal(chooserRequest("type:", 0), null);
  assert.equal(chooserRequest("type:", 9), null);
  assert.equal(chooserRequest(":", 1), null);
  assert.equal(chooserRequest(undefined, 1), null);
});

/* ---- 5. Token edit and remove keep the rest ----------------------------- */

test("buildToken quotes what the grammar reads back as one value", () => {
  assert.equal(buildToken("from", "2026-11-01"), "from:2026-11-01");
  assert.equal(buildToken("in", "poller timeout"), 'in:"poller timeout"');
  assert.equal(buildToken("in", 'say "hi"'), "in:“say \"hi\"”");
  assert.equal(buildToken("in", ""), 'in:""');
});

test("a chooser-built filter serialises to the text that was typed", () => {
  const built = chooserCommit(chooserCommit("", "files", "README.md"), "in", "here");
  assert.equal(built, "files:README.md in:here");
  assert.equal(chooserCommit("  ", "type", "file"), "type:file");
  assert.equal(chooserCommit(undefined, "type", "file"), "type:file", "an absent input is empty");
  const typed = lex("files:README.md in:here", true);
  assert.deepEqual(shape(lex(built, true).tokens), shape(typed.tokens));
});

test("a pasted full expression becomes the same tokens as typing it", () => {
  const pasted = "files:README.md in:here from:2026-11-01 until:2026-11-12";
  const got = lex(pasted, true);
  assert.equal(got.tokens.length, 4);
  assert.deepEqual(got.tokens.map((t) => t.key), ["files", "in", "from", "until"]);
  assert.deepEqual(got, lex(pasted, true));
});

/* ---- 6. Chooser options: bounded, grammar-only -------------------------- */

test("type and kind offer the kinds, their plurals and the file subsets", () => {
  const all = chooserOptions("type", { max: 20 });
  assert.equal(all.length, 10, "six kinds (comment among them) and four file subsets");
  const values = chooserOptions("kind", { max: 20 }).map((o) => o.value);
  assert.ok(values.includes("file") && values.includes("pdf") && values.includes("csv"));
  assert.equal(chooserOptions("type", { filter: "bo" })[0].value, "bookmark");
  assert.equal(chooserOptions("type", { filter: "BOOK" })[0].plural, "bookmarks");
});

test("the suggestion count is bounded by the caller's max and the hard cap", () => {
  assert.equal(chooserOptions("type", { max: 3 }).length, 3);
  assert.equal(chooserOptions("type").length, 10, "the full set fits the default bound");
  assert.equal(chooserOptions("type", { max: 100 }).length, 10);
  const many = Array.from({ length: 12 }, (_, i) => ({ title: `chat ${i}` }));
  assert.equal(chooserOptions("in", { chats: many, max: 100 }).length, MAX_SUGGESTIONS, "capped at the hard bound");
});

test("in: offers This chat only with an origin, and completes titles by prefix", () => {
  const chats = [{ title: "poller timeout" }, { title: "harbor sync" }];
  assert.equal(chooserOptions("in", { chats, hasOrigin: true })[0].label, "This chat");
  assert.equal(chooserOptions("in", { chats, hasOrigin: false }).some((o) => o.value === "here"), false);
  assert.deepEqual(chooserOptions("in", { chats, filter: "POLL" }).map((o) => o.value), ["poller timeout"]);
  assert.deepEqual(chooserOptions("in", { filter: "x" }), []);
});

test("duplicate titles are disambiguated by the caller's detail", () => {
  const chats = [
    { title: "poller timeout", detail: "2026-08-01" },
    { title: "poller timeout", detail: "2026-09-02" },
    { title: "harbor sync" },
  ];
  assert.deepEqual(chooserOptions("in", { chats }).map((o) => o.label),
    ["poller timeout (2026-08-01)", "poller timeout (2026-09-02)", "harbor sync"]);
  const bare = [{ title: "dup" }, { title: "dup" }];
  assert.equal(chooserOptions("in", { chats: bare })[0].label, "dup ()");
});

test("from: and until: offer the relative choices and a date entry", () => {
  const values = chooserOptions("until").map((o) => o.value);
  assert.deepEqual(values, ["today", "yesterday", "1h", "1d", "1w", "date"]);
  assert.deepEqual(chooserOptions("from", { filter: "date" }).map((o) => o.value), ["date"]);
});

test("an unknown key offers nothing", () => {
  assert.deepEqual(chooserOptions("files"), []);
});

/* ---- 7. Interval labels: the server's instant, in the caller's zone ----- */

test("a day label names the local day, and an until day names its last day", () => {
  assert.equal(intervalLabel({ time: "2026-11-01T00:00:00Z", precision: "day" }, { zone: "UTC" }), "1 Nov 2026");
  assert.equal(intervalLabel({ time: "2026-11-01T00:00:00Z", precision: "day" }, { zone: "Europe/Berlin" }), "1 Nov 2026");
  assert.equal(intervalLabel({ time: "2026-11-13T00:00:00Z", precision: "day" }, { zone: "UTC", isUntil: true }), "12 Nov 2026");
});

test("a day label in Berlin across both DST changes keeps the named day", () => {
  const spring = { time: "2026-03-28T23:00:00Z", precision: "day" };
  assert.equal(intervalLabel(spring, { zone: "Europe/Berlin" }), "29 Mar 2026");
  const until = { time: "2026-03-29T22:00:00Z", precision: "day" };
  assert.equal(intervalLabel(until, { zone: "Europe/Berlin", isUntil: true }), "29 Mar 2026");
  const autumn = { time: "2026-10-24T22:00:00Z", precision: "day" };
  assert.equal(intervalLabel(autumn, { zone: "Europe/Berlin" }), "25 Oct 2026");
});

test("a minute or second label is in the caller's zone and shows its seconds", () => {
  const label = intervalLabel({ time: "2026-03-29T01:30:00Z", precision: "minute" }, { zone: "Europe/Berlin" });
  assert.ok(label.includes("03:30") && label.includes("29 Mar 2026"), label);
  const sec = intervalLabel({ time: "2026-11-12T10:00:30Z", precision: "second" }, { zone: "UTC" });
  assert.ok(sec.includes("10:00:30"), sec);
});

test("the leap day is labelled as a real day", () => {
  assert.equal(intervalLabel({ time: "2028-02-29T00:00:00Z", precision: "day" }, { zone: "UTC" }), "29 Feb 2028");
});

test("a missing bound or time has no label, and the defaults are UTC and en-GB", () => {
  assert.equal(intervalLabel(undefined), "");
  assert.equal(intervalLabel({ precision: "day" }), "");
  assert.equal(intervalLabel({ time: "2026-11-01T00:00:00Z", precision: "day" }), "1 Nov 2026");
});

/* ---- 8. R-cache: the lexer touches no storage --------------------------- */

test("the lexer touches no browser storage, network or timers", () => {
  const src = readFileSync(join(here, "..", "js", "find-query.js"), "utf8");
  for (const word of ["localStorage", "sessionStorage", "indexedDB", "caches", "fetch(", "setTimeout", "setInterval", "document", "window"]) {
    assert.equal(src.includes(word), false, `find-query.js must not reference ${word}`);
  }
});

test("the lexer runs with storage and the network made to throw", () => {
  const saved = { ls: globalThis.localStorage, ss: globalThis.sessionStorage, fetch: globalThis.fetch };
  const touched = [];
  const trap = (name) => ({ configurable: true, get() { touched.push(name); throw new Error(`${name} touched`); } });
  Object.defineProperty(globalThis, "localStorage", trap("localStorage"));
  Object.defineProperty(globalThis, "sessionStorage", trap("sessionStorage"));
  globalThis.fetch = () => { touched.push("fetch"); throw new Error("fetch touched"); };
  try {
    lex("files:README.md in:here from:2026-11-01 until:2026-11-12", true);
    intervalLabel({ time: "2026-11-01T00:00:00Z", precision: "day" });
    chooserOptions("type", { filter: "f" });
    assert.deepEqual(touched, []);
  } finally {
    delete globalThis.localStorage;
    delete globalThis.sessionStorage;
    if (saved.ls !== undefined) globalThis.localStorage = saved.ls;
    if (saved.ss !== undefined) globalThis.sessionStorage = saved.ss;
    globalThis.fetch = saved.fetch;
  }
});

/* ---------- G7: the category icon key, the chooser replacement, correction text ---------- */

import * as fq from "../js/find-query.js";

test("categoryOf: the one kind filter a field shows an icon for (bare or with terms)", () => {
  assert.equal(fq.categoryOf("files:"), "file");
  assert.equal(fq.categoryOf("chats: retry"), "chat");
  assert.equal(fq.categoryOf("type:note"), "note");
  assert.equal(fq.categoryOf("bookmarks:"), "bookmark");
  assert.equal(fq.categoryOf("messages: retry"), "message");
  assert.equal(fq.categoryOf("retry"), "", "no kind filter: no category icon");
  assert.equal(fq.categoryOf("type:file type:chat"), "", "two kinds: no single category");
  assert.equal(fq.categoryOf(""), "");
});

test("P2: a People scope with no kind filter is its own category (people:, groups:, group: alias)", () => {
  assert.equal(fq.categoryOf("people:"), "people");
  assert.equal(fq.categoryOf("people: Ada"), "people");
  assert.equal(fq.categoryOf("groups:"), "groups");
  assert.equal(fq.categoryOf("group: retry"), "groups", "group: is the alias of groups:");
  assert.equal(fq.categoryOf("groups: people:"), "groups", "groups: wins over people:");
  assert.equal(fq.categoryOf("people: type:file"), "file", "one kind filter names the category");
});

test("chooserReplace: the partial key at the caret becomes the chosen token, the rest kept", () => {
  assert.equal(fq.chooserReplace("poller in:", 11, "in", "here"), "poller in:here");
  assert.equal(fq.chooserReplace("poller in:her tail", 13, "in", "here"), "poller in:here tail");
  assert.equal(fq.chooserReplace("in:", 3, "in", "poller timeout"), 'in:"poller timeout"');
  assert.equal(fq.chooserReplace("poller", 6, "in", "here"), "poller in:here", "no partial key: appended");
});

test("correctionText: each correction code has a plain sentence; an unknown code is still said", () => {
  assert.match(fq.correctionText(fq.CODES.reversedRange), /ends before it starts/);
  assert.match(fq.correctionText(fq.CODES.invalidDate), /not a date/);
  assert.match(fq.correctionText(fq.CODES.duplicateBound), /already set/);
  assert.match(fq.correctionText("something_new"), /Check the filter/);
});

test("chooserReplace: a missing input is empty; another key's partial, or a key glued to other text, is appended", () => {
  assert.equal(fq.chooserReplace(undefined, 0, "in", "here"), "in:here");
  assert.equal(fq.chooserReplace("poller from:", 12, "in", "here"), "poller from: in:here", "the partial names another key");
  assert.equal(fq.chooserReplace("x-in:", 5, "in", "here"), "x-in: in:here", "no space before the key");
});

/* G7-2: a token followed by white space becomes a chip and leaves the field. */
import { closeTokens } from "../js/find-query.js";

test("closeTokens: finished tokens become chips, the rest stays in the field (G7-2)", () => {
  const r = closeTokens("files:README.md in:here retry", 29, false);
  assert.deepEqual(r.closed, ["files:README.md", "in:here"]);
  assert.equal(r.text, "retry");
  assert.equal(r.caret, 5);
});

test("closeTokens: an open token (no space yet) stays in the field; closeAll takes the last one too", () => {
  assert.deepEqual(closeTokens("files:READ", 10, false), { text: "files:READ", caret: 10, closed: [] });
  const all = closeTokens("until:2026-11-12", 16, true);
  assert.deepEqual(all, { text: "", caret: 0, closed: ["until:2026-11-12"] });
});

test("closeTokens: a caret inside a closed token moves to where its text was cut", () => {
  assert.deepEqual(closeTokens("in:here retry", 2, false), { text: "retry", caret: 0, closed: ["in:here"] });
});

test("closeTokens: a caret before a closed token keeps its place", () => {
  assert.deepEqual(closeTokens("files:README.md retry", 0, false), { text: "retry", caret: 0, closed: ["files:README.md"] });
});

test("closeTokens: a missing input is the empty field", () => {
  assert.deepEqual(closeTokens(null, 0), { text: "", caret: 0, closed: [] });
});

/* ---------- G10F3-U10: inline completion of the filter keys ---------- */
test("G10F3-U10 the first letter of a key at the start of the field completes it, with the fixed preference", () => {
  const cases = { f: "files:", fr: "from:", fi: "files:", c: "chats:", m: "messages:", n: "notes:",
    b: "bookmarks:", t: "type:", k: "kind:", i: "in:", u: "until:" };
  for (const [typed, key] of Object.entries(cases)) {
    assert.deepEqual(fq.keyCompletion(typed), { key, ghost: key.slice(typed.length) }, typed);
  }
});

test("G10F3-U10 completion is case-insensitive and refines with each letter", () => {
  assert.deepEqual(fq.keyCompletion("F"), { key: "files:", ghost: "iles:" });
  assert.deepEqual(fq.keyCompletion("MES"), { key: "messages:", ghost: "sages:" });
  assert.deepEqual(fq.keyCompletion("bookmarks"), { key: "bookmarks:", ghost: ":" });
});

test("G10F3-U10 completion works after whitespace only, never inside a word or after a colon", () => {
  assert.deepEqual(fq.keyCompletion("poller f"), { key: "files:", ghost: "iles:" });
  assert.deepEqual(fq.keyCompletion("poller\tc"), { key: "chats:", ghost: "hats:" });
  assert.equal(fq.keyCompletion("xf"), null, "the letter is inside a word");
  assert.equal(fq.keyCompletion("files:"), null, "a key with its colon is complete");
  assert.equal(fq.keyCompletion("type:im"), null, "a value is not a key");
});

test("G10F3-U10 no suggestion for a prefix no key has, an empty field, or a space", () => {
  assert.equal(fq.keyCompletion("x"), null);
  assert.equal(fq.keyCompletion("q"), null);
  assert.equal(fq.keyCompletion(""), null);
  assert.equal(fq.keyCompletion("poller "), null, "after a space there is no word yet");
});

test("G10F3-U10 never inside quotes: a straight or curly double quote that is still open suppresses it", () => {
  assert.equal(fq.keyCompletion('"quoted f'), null);
  assert.equal(fq.keyCompletion("“quoted f"), null);
  assert.deepEqual(fq.keyCompletion('"quoted" f'), { key: "files:", ghost: "iles:" }, "a closed quote does not");
  assert.deepEqual(fq.keyCompletion("“quoted” f"), { key: "files:", ghost: "iles:" });
  assert.equal(fq.keyCompletion('"f'), null, "the word itself is inside the quote");
});

test("G10F3-U10 never during IME composition", () => {
  assert.equal(fq.keyCompletion("f", { composing: true }), null);
  assert.deepEqual(fq.keyCompletion("f", { composing: false }), { key: "files:", ghost: "iles:" });
});

test("G10F3-U10 Tab takes the chooser's highlighted option first, then the ghost; → takes the ghost only at the end", () => {
  assert.equal(fq.completionKeyAction("Tab", { ghost: "iles:", atEnd: true, chooserOpen: true }), "chooser");
  assert.equal(fq.completionKeyAction("Tab", { ghost: "iles:", atEnd: false, chooserOpen: false }), "ghost");
  assert.equal(fq.completionKeyAction("Tab", { ghost: "", atEnd: true, chooserOpen: false }), null, "nothing suggested: Tab keeps its role");
  assert.equal(fq.completionKeyAction("ArrowRight", { ghost: "iles:", atEnd: true, chooserOpen: false }), "ghost");
  assert.equal(fq.completionKeyAction("ArrowRight", { ghost: "iles:", atEnd: false, chooserOpen: false }), null, "→ mid-text moves the caret");
  assert.equal(fq.completionKeyAction("ArrowRight", { ghost: "", atEnd: true, chooserOpen: false }), null);
  assert.equal(fq.completionKeyAction("Enter", { ghost: "iles:", atEnd: true, chooserOpen: true }), null, "Enter is not completion");
});

test("G10F3-U10 coverage: no text at all is no completion (the empty fallback)", () => {
  assert.equal(fq.keyCompletion(null), null);
  assert.equal(fq.keyCompletion(undefined), null);
});

/* ---------- G10F4 U-11: the new: command and its completion ---------- */
test("G10F4 U-11: newCommand reads the new: key at the start of the field, case-insensitively, and keeps its text", () => {

  assert.deepEqual(fq.newCommand("NEW:"), { text: "" });
  assert.deepEqual(fq.newCommand("  new:x"), { text: "x" });
  assert.equal(fq.newCommand("poller new: x"), null, "not at the start: a plain search");
  assert.equal(fq.newCommand("newer"), null);
  assert.equal(fq.newCommand(undefined), null);
});

test("G10F4 U-11: ne completes to new:; a bare n stays notes:", () => {
  assert.deepEqual(fq.keyCompletion("ne"), { key: "new:", ghost: "w:" });
  assert.deepEqual(fq.keyCompletion("n"), { key: "notes:", ghost: "otes:" });
});

/* G13c S6 (U-15, U-10): the People scope keys and the comment kind. */
test("U-15/U-16a: p completes to people: and g to groups: from the first letter; rooms: is no key", () => {
  assert.deepEqual(keyCompletion("p"), { key: "people:", ghost: "eople:" });
  assert.deepEqual(keyCompletion("g"), { key: "groups:", ghost: "roups:" });
  assert.deepEqual(keyCompletion("gr"), { key: "groups:", ghost: "oups:" });
  assert.deepEqual(keyCompletion("group"), { key: "groups:", ghost: "s:" }, "the alias is never offered");
  assert.equal(keyCompletion("r"), null);
  assert.equal(keyCompletion("ro"), null);
});

test("U-15: the chooser bound is 12, and the ten type: choices (comment among them) all fit it", () => {
  assert.equal(MAX_SUGGESTIONS, 12);
  const values = chooserOptions("type", { max: 100 }).map((o) => o.value);
  assert.equal(values.length, 10);
  assert.ok(values.includes("comment"), "comment is a kind value of type:");
});
