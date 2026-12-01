import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import {
  EDIT_HINT, acceptedEditEvents, currentEdits, editEligible, projectEditIntent, settledEditKeys,
  editedLabelHTML, editorHTML, editActionHTML, saveState, newEditKey, definiteEditRefusal, editRefusalText,
} from "../js/message-edits.js";

const __dirname = dirname(fileURLToPath(import.meta.url));
const vectors = JSON.parse(readFileSync(join(__dirname, "..", "..", "internal", "team", "testdata", "people-edit-vectors.json"), "utf8"));

const KEY = "e/aaaaaaaaaaaaaaaa";
const OTHER = "e/bbbbbbbbbbbbbbbb";
const COMMENTS = () => new Map([[1, {author:"Ada", valid:true}], [2, {author:"Ben", valid:true}]]);
const edit = (seq, target, text, {author = "Ada", key = KEY, mine} = {}) => {
  const event = {v:1, t:"edit", seq, key, target, text, at:"tick-" + String(seq).padStart(2, "0"), author};
  if (mine !== undefined) event.mine = mine;
  return event;
};

/* The fixture writes generated text as {fill, bytes}; this is the literal text it stands for. */
const literal = text => text !== null && typeof text === "object" ? text.fill.repeat(text.bytes) : text;

/* The browser only receives records the Go replay already validated. A vector therefore becomes the event its record
   carries and the comments entry its target produces: a comment is a valid People comment, and anything else is not. */
function vectorInput(vector) {
  const body = {...vector.record.body};
  if ("text" in body) body.text = literal(body.text);
  const event = {seq:vector.record.seq, key:vector.record.key, at:vector.record.at, author:vector.record.author, ...body};
  const comments = new Map();
  if (vector.target) comments.set(vector.target.seq, {author:vector.target.author, valid:vector.target.body.t === "comment"});
  return {event, comments};
}

/* Browser-side exclusions. The fixture has no go_only tag on these two, but the blank-text rule (D6) lives in Go only:
   the browser never sees a blank text record that Go refused. review-g1 accepted the browser having no blank rule. */
const NO_BROWSER_RULE = new Set([
  "blank text on a text comment is rejected",
  "empty text on a text comment is rejected",
]);
const browserVectors = vectors.filter(vector => !vector.go_only && !NO_BROWSER_RULE.has(vector.name));

test("the shared fixture supplies the browser vectors and names every exclusion", () => {
  for (const name of NO_BROWSER_RULE) assert.ok(vectors.some(vector => vector.name === name), name);
  assert.ok(browserVectors.length >= 30, `${browserVectors.length} browser vectors`);
});

for (const vector of browserVectors) {
  test(`fixture vector (browser): ${vector.name}`, () => {
    const {event, comments} = vectorInput(vector);
    const accepted = acceptedEditEvents([event], comments);
    if (vector.valid) assert.deepEqual(accepted.map(item => item.text), [literal(vector.text)]);
    else assert.deepEqual(accepted, []);
  });
}

test("the browser has no blank-text rule: Go refuses blank text before a record reaches the page", () => {
  assert.equal(acceptedEditEvents([edit(3, 1, " \n\t ")], COMMENTS()).length, 1);
  assert.equal(acceptedEditEvents([edit(3, 1, "")], COMMENTS()).length, 1);
});

test("acceptedEditEvents accepts a well-formed edit and keeps the sequence order", () => {
  assert.deepEqual(acceptedEditEvents([edit(3, 1, "draft v2"), edit(4, 2, "reply", {author:"Ben"})], COMMENTS()).map(item => item.seq), [3, 4]);
});

test("acceptedEditEvents rejects an extra field and a non-string or malformed record", () => {
  const base = edit(3, 1, "draft v2");
  assert.equal(acceptedEditEvents([{...base, actor:"Ben"}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, at:7}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, author:""}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, author:undefined}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, key:["e/aaaaaaaaaaaaaaaa"]}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, key:undefined}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, key:"e/AAAAAAAAAAAAAAAA"}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, key:"e/aaaaaaaaaaaaaaaa0"}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, target:"1"}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, target:0}], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([{...base, target:1.5}], COMMENTS()).length, 0);
});

test("acceptedEditEvents skips a non-object entry and a non-array or non-map input", () => {
  assert.deepEqual(acceptedEditEvents([null, undefined, "text", 7, edit(3, 1, "ok")], COMMENTS()).map(item => item.text), ["ok"]);
  assert.deepEqual(acceptedEditEvents(undefined, COMMENTS()), []);
  assert.deepEqual(acceptedEditEvents([edit(3, 1, "ok")], {1:{author:"Ada", valid:true}}), []);
});

test("acceptedEditEvents requires a strictly increasing safe-integer sequence", () => {
  assert.deepEqual(acceptedEditEvents([edit(3, 1, "one"), edit(3, 1, "two")], COMMENTS()).map(item => item.text), ["one"]);
  assert.deepEqual(acceptedEditEvents([edit(4, 1, "newer"), edit(3, 1, "older")], COMMENTS()).map(item => item.text), ["newer"]);
  assert.deepEqual(acceptedEditEvents([{...edit(3, 1, "x"), seq:3.5}, edit(4, 1, "y")], COMMENTS()).map(item => item.text), ["y"]);
  assert.deepEqual(acceptedEditEvents([{...edit(3, 1, "x"), seq:Number.MAX_SAFE_INTEGER + 2}], COMMENTS()), []);
});

test("acceptedEditEvents bounds the text at 16384 UTF-8 bytes, counting multibyte characters", () => {
  assert.equal(acceptedEditEvents([edit(3, 1, "é".repeat(8192))], COMMENTS()).length, 1);
  assert.equal(acceptedEditEvents([edit(3, 1, "é".repeat(8192) + "a")], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([edit(3, 1, "é".repeat(8193))], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([edit(3, 1, 5)], COMMENTS()).length, 0);
});

test("acceptedEditEvents requires the target to be a valid comment by the edit's own author", () => {
  const invalid = new Map([[1, {author:"Ada", valid:false}]]);
  assert.equal(acceptedEditEvents([edit(3, 1, "x")], invalid).length, 0);
  assert.equal(acceptedEditEvents([edit(3, 1, "x", {author:"Ben"})], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([edit(3, 3, "x")], COMMENTS()).length, 0);
  assert.equal(acceptedEditEvents([edit(3, 2, "x")], COMMENTS()).length, 0);
});

test("currentEdits keeps the latest accepted edit per target and ignores out-of-order records", () => {
  const current = currentEdits([edit(3, 1, "draft v2"), edit(5, 1, "draft v3", {key:OTHER}), edit(4, 1, "stale")], COMMENTS());
  assert.deepEqual(current.get(1), {text:"draft v3", at:"tick-05", seq:5, mine:false, key:OTHER});
  assert.equal(current.size, 1);
});

test("currentEdits keeps unrelated targets independent and reports whether the edit is the viewer's", () => {
  const current = currentEdits([edit(3, 1, "first", {mine:true}), edit(4, 2, "second", {author:"Ben"})], COMMENTS());
  assert.deepEqual(current.get(1), {text:"first", at:"tick-03", seq:3, mine:true, key:KEY});
  assert.deepEqual(current.get(2), {text:"second", at:"tick-04", seq:4, mine:false, key:KEY});
  assert.deepEqual(currentEdits([], COMMENTS()), new Map());
});

test("editEligible requires own, shared, writable, live, online, non-empty People comment", () => {
  const base = {shared:true, type:"people-comment", mine:true, access:"write", state:"live", online:true, text:"draft v2"};
  assert.equal(editEligible(base), true);
  for (const change of [
    {shared:false}, {shared:"yes"}, {type:"agent"}, {type:"mirrored-prompt"}, {mine:false}, {mine:undefined},
    {access:"read"}, {state:"ended"}, {online:false}, {text:""}, {text:undefined},
  ]) assert.equal(editEligible({...base, ...change}), false, JSON.stringify(change));
  assert.equal(editEligible({...base, access:undefined}), true);
  assert.equal(editEligible({...base, text:"", attachments:[{id:"aaaa"}]}), true);
  assert.equal(editEligible({...base, text:"", attachments:[]}), false);
  assert.equal(editEligible({...base, text:"", attachments:null}), false);
  assert.equal(editEligible(), false);
});

test("projectEditIntent shows a pending save as saving over the current text", () => {
  const intent = projectEditIntent(new Map(), [{target:1, text:"draft v2", key:KEY, state:"saving"}]);
  assert.deepEqual(Array.from(intent), [[1, {text:"draft v2", saving:true, edited:false}]]);
});

test("projectEditIntent shows an uncertain save as uncertain, and keeps the time of an earlier edit", () => {
  assert.deepEqual(Array.from(projectEditIntent(new Map(), [{target:1, text:"draft v2", key:KEY, state:"uncertain"}])),
    [[1, {text:"draft v2", uncertain:true, edited:false}]]);
  const current = currentEdits([edit(3, 1, "draft v1", {key:OTHER})], COMMENTS());
  assert.deepEqual(Array.from(projectEditIntent(current, [{target:1, text:"draft v2", key:KEY, state:"saving"}])),
    [[1, {text:"draft v2", at:"tick-03", saving:true, edited:true}]]);
});

test("projectEditIntent drops a pending save only when its exact key is confirmed", () => {
  const current = currentEdits([edit(3, 1, "draft v2")], COMMENTS());
  const pending = [{target:1, text:"draft v2", key:KEY, state:"saving"}];
  assert.deepEqual(Array.from(projectEditIntent(current, pending)), [[1, {text:"draft v2", at:"tick-03", edited:true}]]);
  assert.deepEqual(Array.from(projectEditIntent(new Map(), pending, new Set([KEY]))), []);
});

test("projectEditIntent keeps a pending save when another edit, from another device, is confirmed", () => {
  const current = currentEdits([edit(3, 1, "from the other device", {key:OTHER})], COMMENTS());
  const pending = [{target:1, text:"draft v2", key:KEY, state:"saving"}];
  assert.deepEqual(Array.from(projectEditIntent(current, pending)),
    [[1, {text:"draft v2", at:"tick-03", saving:true, edited:true}]]);
  assert.deepEqual(Array.from(projectEditIntent(current, pending, new Set([OTHER]))),
    [[1, {text:"draft v2", at:"tick-03", saving:true, edited:true}]]);
});

test("projectEditIntent does not modify its inputs", () => {
  const current = currentEdits([edit(3, 1, "draft v2")], COMMENTS());
  const pending = [{target:2, text:"reply", key:KEY, state:"uncertain"}];
  const before = structuredClone({current, pending});
  projectEditIntent(current, pending, new Set([OTHER]));
  assert.deepEqual({current, pending}, before);
});

test("projectEditIntent tolerates an absent pending list", () => {
  assert.deepEqual(Array.from(projectEditIntent(currentEdits([edit(3, 1, "draft v2")], COMMENTS()))), [[1, {text:"draft v2", at:"tick-03", edited:true}]]);
});

test("settledEditKeys reports pending keys that a validated record with the same target confirms", () => {
  const events = [edit(3, 1, "draft v2"), edit(4, 2, "other", {key:OTHER, author:"Ben"})];
  const pending = [{target:1, text:"draft v2", key:KEY, state:"saving"}, {target:2, text:"x", key:OTHER, state:"saving"}];
  assert.deepEqual([...settledEditKeys(pending, events, COMMENTS())].sort(), [KEY, OTHER].sort());
  assert.deepEqual([...settledEditKeys([{target:2, text:"x", key:KEY, state:"saving"}], events, COMMENTS())], []);
  assert.deepEqual([...settledEditKeys(pending, [edit(3, 1, "x", {author:"Ben"})], COMMENTS())], []);
  assert.deepEqual([...settledEditKeys(undefined, events, COMMENTS())], []);
  assert.deepEqual([...settledEditKeys(pending, [], COMMENTS())], []);
});

test("editedLabelHTML is a plain label with the edit time, escaped, and not a control", () => {
  assert.equal(editedLabelHTML({edited:true, at:"tick-03"}, {fmtTime: at => "10:02 " + at}),
    '<span class="edited-label" title="Edited 10:02 tick-03">edited</span>');
  assert.equal(editedLabelHTML({edited:true, at:"tick-03"}), '<span class="edited-label" title="Edited tick-03">edited</span>');
  assert.equal(editedLabelHTML({edited:true, at:"<b>&\"'"}, {fmtTime: at => at}),
    '<span class="edited-label" title="Edited &lt;b&gt;&amp;&quot;\'">edited</span>');
  assert.doesNotMatch(editedLabelHTML({edited:true, at:"tick-03"}), /tabindex|role=|<button|data-edit-act/);
});

test("editedLabelHTML is empty when there is no edit and no pending state", () => {
  assert.equal(editedLabelHTML(undefined), "");
  assert.equal(editedLabelHTML({edited:false}), "");
});

test("editedLabelHTML shows saving as text, and uncertain with retry and discard", () => {
  assert.equal(editedLabelHTML({edited:false, saving:true}), '<span class="edited-label edited-saving">Saving…</span>');
  const uncertain = editedLabelHTML({edited:false, uncertain:true});
  assert.match(uncertain, /Not saved/);
  assert.match(uncertain, /<button type="button" class="edit-act" data-edit-act="retry" aria-label="Retry saving your edit">Retry<\/button>/);
  assert.match(uncertain, /<button type="button" class="edit-act" data-edit-act="discard" aria-label="Discard your edit">Discard<\/button>/);
});

test("editorHTML is form-free, labels its field, escapes the text and shows the hint", () => {
  const html = editorHTML({text:"<a> & \"b\""});
  assert.match(html, /<textarea data-edit-field aria-label="Edit your message" rows="2">&lt;a&gt; &amp; &quot;b&quot;<\/textarea>/);
  assert.match(html, /<p class="message-edit-hint">Earlier text stays in everyone's copy of this chat\.<\/p>/);
  assert.equal(EDIT_HINT, "Earlier text stays in everyone's copy of this chat.");
  assert.doesNotMatch(html, /<form|role="status"|aria-describedby/);
  assert.match(html, /data-edit-act="cancel">Cancel<\/button>/);
  assert.match(html, /<button type="button" class="edit-act edit-primary" data-edit-act="save">Save<\/button>/);
});

test("editorHTML disables Save with a visible reason, and a disabled flag does the same without one", () => {
  const reasoned = editorHTML({text:"draft v2", reason:"Editing is not available: offline."});
  assert.match(reasoned, /<p class="message-edit-reason" id="message-edit-reason" role="status">Editing is not available: offline\.<\/p>/);
  assert.match(reasoned, /data-edit-act="save" disabled aria-describedby="message-edit-reason">Save</);
  assert.match(editorHTML({text:"draft v2", disabled:true}), /data-edit-act="save" disabled>Save</);
  assert.doesNotMatch(editorHTML({text:"draft v2", disabled:false}), /disabled/);
  assert.match(editorHTML({text:"draft v2", reason:"<no>"}), /&lt;no&gt;/);
});

test("editorHTML keeps a leading newline, sizes the field to its lines, and takes a custom hint", () => {
  assert.match(editorHTML({text:"\nab"}), /<textarea[^>]*>\n\nab<\/textarea>/);
  assert.match(editorHTML({text:"a\nb\nc"}), /rows="3"/);
  assert.match(editorHTML({text:Array(20).fill("x").join("\n")}), /rows="8"/);
  assert.match(editorHTML({text:"a", hint:"Custom."}), /<p class="message-edit-hint">Custom\.<\/p>/);
  assert.match(editorHTML(), /<textarea[^>]*rows="2"><\/textarea>/);
});

test("saveState gives every branch: reason, unchanged, blank without files, blank with files, and a change", () => {
  assert.deepEqual(saveState("draft v1", "draft v2", "Access ended."), {disabled:true, reason:"Access ended."});
  assert.deepEqual(saveState("draft v1", "draft v1", "Access ended."), {disabled:true, reason:"Access ended."});
  assert.deepEqual(saveState("draft v1", "draft v1"), {disabled:true, reason:""});
  assert.deepEqual(saveState("draft v1", "  \n "), {disabled:true, reason:""});
  assert.deepEqual(saveState("draft v1", "", "", false), {disabled:true, reason:""});
  assert.deepEqual(saveState("draft v1", "", "", true), {disabled:false, reason:""});
  assert.deepEqual(saveState("draft v1", "draft v2"), {disabled:false, reason:""});
  assert.deepEqual(saveState("draft v1", "draft v2", "", true), {disabled:false, reason:""});
});

test("editActionHTML is the lower-case edit row button with the supplied glyph", () => {
  assert.equal(editActionHTML({icon:"<svg>pen</svg>"}),
    '<button data-gact="edit" aria-label="Edit your message"><span><svg>pen</svg></span>edit</button>');
  assert.equal(editActionHTML(), '<button data-gact="edit" aria-label="Edit your message"><span></span>edit</button>');
});

test("newEditKey returns 16 lowercase hex digits from the injected random source", () => {
  let seen = null;
  const key = newEditKey(bytes => { seen = bytes; bytes.set([0x00, 0x01, 0xab, 0xff, 0x10, 0x7f, 0x80, 0x9c]); });
  assert.equal(key, "0001abff107f809c");
  assert.ok(seen instanceof Uint8Array);
  assert.equal(seen.length, 8);
  assert.match(newEditKey(), /^[0-9a-f]{16}$/);
});

test("only the statuses the relay answers for certain are definite refusals; a dropped or 5xx answer is uncertain", () => {
  for (const status of [400, 403, 404, 409, 413, 507]) assert.equal(definiteEditRefusal(status), true, String(status));
  for (const status of [undefined, 0, 500, 502, 503]) assert.equal(definiteEditRefusal(status), false, String(status));
});

test("each refusal code has plain words for the reader, and an unknown code falls back to a general line", () => {
  assert.equal(editRefusalText("not_author"), "only the author can edit this message");
  assert.equal(editRefusalText("read_only"), "this chat is read-only for you");
  assert.equal(editRefusalText("not_active"), "this chat has ended");
  assert.equal(editRefusalText("copy_changed"), "the chat changed; reopen it");
  assert.equal(editRefusalText("copy_instance_required"), "the chat changed; reopen it");
  assert.equal(editRefusalText("not_found"), "this message is no longer available");
  assert.equal(editRefusalText("too_large"), "the text is too long");
  assert.equal(editRefusalText("server_full"), "the server is full");
  assert.equal(editRefusalText("bad_request"), "the edit was refused");
  assert.equal(editRefusalText("unexpected"), "the server refused the edit");
  assert.equal(editRefusalText(""), "the server refused the edit");
});
