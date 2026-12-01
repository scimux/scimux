/* People message edits: pure logic and markup for the edited text of an own bubble.
   The Go replay (internal/team/edits.go) validates the raw records and the comments
   read carries only validated edits; the checks here repeat its structural rules so a
   browser never trusts an edit that did not come through that path. Pure: no DOM
   access and no argument is mutated. */
import { esc } from "./format.js";

const EDIT_FIELDS = new Set(["v", "t", "seq", "key", "target", "text", "at", "author", "mine"]);
const EDIT_KEY = /^e\/[0-9a-f]{16}$/;
const MAX_TEXT_BYTES = 16384;
export const EDIT_HINT = "Earlier text stays in everyone's copy of this chat.";

/* Accepted edits in sequence order. A record is kept only when its shape, its key and its
   target match, and its author is the target comment's author. The sequence advances even for
   a record that is then rejected, as in the Go replay. comments maps seq to {author, valid}. */
export function acceptedEditEvents(events, comments) {
  if (!Array.isArray(events) || !(comments instanceof Map)) return [];
  const accepted = [];
  let previous = 0;
  for (const event of events) {
    if (!event || !Number.isSafeInteger(event.seq) || event.seq <= previous) continue;
    previous = event.seq;
    if (Object.keys(event).some(key => !EDIT_FIELDS.has(key))) continue;
    if (event.v !== 1 || event.t !== "edit" || typeof event.key !== "string" || !EDIT_KEY.test(event.key) ||
        !Number.isSafeInteger(event.target) || event.target < 1 || event.target >= event.seq ||
        typeof event.text !== "string" || new TextEncoder().encode(event.text).length > MAX_TEXT_BYTES ||
        typeof event.at !== "string" || typeof event.author !== "string" || !event.author) continue;
    const target = comments.get(event.target);
    if (!target || target.valid !== true || target.author !== event.author) continue;
    accepted.push(event);
  }
  return accepted;
}

/* The current text of each edited comment: the accepted edit with the latest sequence number. */
export function currentEdits(events, comments) {
  const current = new Map();
  for (const event of acceptedEditEvents(events, comments)) {
    current.set(event.target, {text:event.text, at:event.at, seq:event.seq, mine:event.mine === true, key:event.key});
  }
  return current;
}

/* The pending keys that an accepted record confirms by read-back: same key, same target. */
export function settledEditKeys(pending, events, comments) {
  const wanted = new Set((Array.isArray(pending) ? pending : []).map(item => `${item.target}\0${item.key}`));
  return new Set(acceptedEditEvents(events, comments).filter(event => wanted.has(`${event.target}\0${event.key}`)).map(event => event.key));
}

/* The display state of each edited comment: the current text with this client's pending edits on top. A
   pending edit leaves the overlay only when its own key is settled (in `settled`, or current for that
   target). Another edit being confirmed never removes it. */
export function projectEditIntent(current, pending = [], settled = new Set()) {
  const intent = new Map();
  for (const [target, edit] of current) intent.set(target, {text:edit.text, at:edit.at, edited:true});
  for (const item of pending) {
    const base = current.get(item.target);
    if (settled.has(item.key) || base?.key === item.key) continue;
    const state = item.state === "uncertain" ? {uncertain:true} : {saving:true};
    intent.set(item.target, {text:item.text, ...(base ? {at:base.at} : {}), edited:Boolean(base), ...state});
  }
  return intent;
}

/* Whether this viewer may edit a message: their own People comment in a live share they can write to, while online. */
export function editEligible({shared, type, mine, access, state, online, text, attachments} = {}) {
  return shared === true && type === "people-comment" && mine === true && access !== "read" && state === "live" && online === true &&
    ((typeof text === "string" && text !== "") || (Array.isArray(attachments) && attachments.length > 0));
}

/* The "edited" label beside the time, or the state of this client's own edit. The label is text, not a control. */
export function editedLabelHTML(edit, {fmtTime = value => value} = {}) {
  if (!edit) return "";
  if (edit.uncertain) return '<span class="edited-label">Not saved</span> <button type="button" class="edit-act" data-edit-act="retry" aria-label="Retry saving your edit">Retry</button><button type="button" class="edit-act" data-edit-act="discard" aria-label="Discard your edit">Discard</button>';
  if (edit.saving) return '<span class="edited-label edited-saving">Saving…</span>';
  if (!edit.edited) return "";
  return `<span class="edited-label" title="${esc(`Edited ${fmtTime(edit.at)}`)}">edited</span>`;
}

/* Save is available unless a reason stops it, the text is unchanged, or a blank text would leave no content (D6: blank is
   allowed only when files remain). A reason is always shown, even when the text is unchanged. */
export function saveState(original, draft, reason = "", files = false) {
  if (reason !== "") return {disabled:true, reason};
  if (draft === original) return {disabled:true, reason:""};
  if (draft.trim() === "" && !files) return {disabled:true, reason:""};
  return {disabled:false, reason:""};
}

/* The form-free editor that replaces a bubble's text. Save and Cancel are buttons the bubble handles. */
export function editorHTML({text = "", reason = "", disabled = false, hint = EDIT_HINT} = {}) {
  const off = reason !== "" ? true : disabled === true;
  const lead = text.startsWith("\n") ? "\n" : "";
  const rows = Math.min(8, Math.max(2, text.split("\n").length));
  const status = reason !== "" ? `<p class="message-edit-reason" id="message-edit-reason" role="status">${esc(reason)}</p>` : "";
  const describedBy = reason !== "" ? ' aria-describedby="message-edit-reason"' : "";
  return `<div class="message-editor"><textarea data-edit-field aria-label="Edit your message" rows="${rows}">${lead}${esc(text)}</textarea>` +
    `<p class="message-edit-hint">${esc(hint)}</p>${status}` +
    '<div class="message-edit-actions"><button type="button" class="edit-act" data-edit-act="cancel">Cancel</button>' +
    `<button type="button" class="edit-act edit-primary" data-edit-act="save"${off ? " disabled" : ""}${describedBy}>Save</button></div></div>`;
}

/* The row's edit action, a lower-case verb like "copy". The glyph is supplied by the caller. */
export function editActionHTML({icon = ""} = {}) {
  return `<button data-gact="edit" aria-label="Edit your message"><span>${icon}</span>edit</button>`;
}

/* A new idempotency key body: 16 lowercase hex digits from 8 random bytes. The relay record key adds the "e/" prefix. */
export function newEditKey(random = bytes => globalThis.crypto.getRandomValues(bytes)) {
  const bytes = new Uint8Array(8);
  random(bytes);
  return Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
}

/* Only the statuses the relay answers for certain mean the edit was not stored. A dropped answer, a 502 or any other
   5xx may have been stored, so the edit stays uncertain and is never replayed on its own. */
const DEFINITE_EDIT_REFUSALS = new Set([400, 403, 404, 409, 413, 507]);
export function definiteEditRefusal(status) {
  return DEFINITE_EDIT_REFUSALS.has(status);
}

/* The reason shown after a definite refusal, in plain words. The Map keeps unknown codes, including prototype names, out. */
const EDIT_REFUSAL_TEXT = new Map([
  ["not_author", "only the author can edit this message"],
  ["read_only", "this chat is read-only for you"],
  ["not_active", "this chat has ended"],
  ["copy_changed", "the chat changed; reopen it"],
  ["copy_instance_required", "the chat changed; reopen it"],
  ["not_found", "this message is no longer available"],
  ["too_large", "the text is too long"],
  ["server_full", "the server is full"],
  ["bad_request", "the edit was refused"],
]);
export function editRefusalText(code) {
  return EDIT_REFUSAL_TEXT.get(code) ?? "the server refused the edit";
}
