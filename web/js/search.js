/* Find overlay (search.js): the field, its token strip and chooser, the grouped
 * answer, the keys and zones, and the preview pane. The answer is GET /api/search
 * with a find object; an answer without one (an older server) renders its groups
 * through the legacy renderer, unchanged.
 *
 * Ownership
 *   - #searchoverlay (dialog; hidden toggle), #searchscrim, #searchpanel (data-zone),
 *     #searchbar, #searchcat (category icon), #searchfield, #searchinput,
 *     #searchtokens (token strip), #searchchooser (suggestions), #searchfeed
 *     (results; delegated clicks), #searchpreview (wide layout only), #searchclose,
 *     #searchbtn (trigger).
 *   - The focus, selection and visit state is find-nav.js (pure); the query grammar
 *     and tokens are find-query.js (pure); the file preview is asset-preview.js.
 *
 * Ephemeral state (never ui.json, never storage except the recents key):
 *   - the answer on screen, the frozen origin of the visit, the query last sent,
 *     searchSeq (stale responses), searchAbort, typedFrame (a typed query waiting for its frame)
 *
 * Persistent state (localStorage, exact key): "scimux-search-recents" — written on
 * a jump only, never per keystroke or per answer (R-cache).
 *
 * Server calls (via injected fetch): GET /api/search?q=&origin=&tz=&now=, and the
 * same with &cursor= for a page. Bare category keys ask at once; typed text waits
 * the debounce.
 *
 * Injected effects: nodeById, laneColor, agentLogo, select, setPendingJump,
 * invalidateChat, setBookmarksOpen, openPreview, toast, isDesktop, now, storage,
 * fetch, AbortController, setTimeout, clearTimeout, requestAnimationFrame,
 * document, activeElement, contains, esc, origin (the visit's chat), wide (the
 * layout), zone (the time zone), chats (chooser titles), onJump (a result's target),
 * download (a file's target), assetURL and resolveFile (a file route's URL through the asset
 * transport, DP-4), readURL (a local route's read), readText (a remote file's first bytes from the transport, DP-4b),
 * getComputedStyle (the ghost's
 * type, DP-2), IntersectionObserver (a remote thumbnail is asked for near the viewport, DP-4c).
 *
 * Reuses: format.js esc; find-query.js (lexer, tokens, chooser, intervals,
 * corrections); find-nav.js (zones, selection, paging, the visit); asset-preview.js
 * (assetInlineHTML, isImageName); chat.js nearBottom for the shared scroll tolerance.
 * Does not import sheets.js, polling.js or app.js.
 */

import { esc as escDefault, fmtWhen } from "./format.js";
import {
  lexFind, categoryOf, chooserOptions, chooserRequest, chooserReplace, correctionText, intervalLabel,
  closeTokens, MAX_INPUT, keyCompletion, completionKeyAction, newCommand,
} from "./find-query.js";
import * as nav from "./find-nav.js";
import { parseGenieCommand, genieNameCompletion, genieBarAction, genieFeedHTML,
  captureGenieContext, plainSearchSeed, addContextToVisit, genieAskContext, findCapturePlan } from "./genie-bar.js";
import { assetInlineHTML, isImageName, isTextName, fileFormatLabel } from "./asset-preview.js";
import { sha256Hex } from "./people-preparation.js";
import { activateBubble } from "./menu.js";
import { nearBottom } from "./chat.js";

/* ---------- public constants ---------- */

export const SEARCH_MIN = 2;
export const SEARCH_MAX = 128;
export const RECENTS_KEY = "scimux-search-recents";
export const RECENTS_CAP = 8;
export const RECENTS_SHOW = 5;
/* the results' scroll asks for the next page this many px before its end (G10F-F3) */
export const FEED_PREFETCH_PX = 240;

/* ---------- pure: query ---------- */

export function normalizeSearchQuery(q){
  return (q || "").trim().slice(0, SEARCH_MAX);
}

export function isSearchQueryReady(q){
  return normalizeSearchQuery(q).length >= SEARCH_MIN;
}

/* ---------- pure: recents ---------- */

/* loadRecents reads storage; corrupt JSON / non-array / getItem throw → []. */
export function loadRecents(storage){
  try {
    const raw = storage && typeof storage.getItem === "function"
      ? storage.getItem(RECENTS_KEY) : null;
    const a = JSON.parse(raw || "[]");
    return Array.isArray(a) ? a.filter(s => typeof s === "string") : [];
  } catch { return []; }
}

/* recordRecent: clamp, gate, move-to-front dedupe, hard-cap; silent setItem fail. */
export function recordRecent(q, storage){
  const query = normalizeSearchQuery(q);
  if (query.length < SEARCH_MIN) return;
  const list = loadRecents(storage).filter(s => s !== query);
  list.unshift(query);
  try {
    if (storage && typeof storage.setItem === "function")
      storage.setItem(RECENTS_KEY, JSON.stringify(list.slice(0, RECENTS_CAP)));
  } catch {}
}

export function clearRecents(storage){
  try {
    if (storage && typeof storage.removeItem === "function")
      storage.removeItem(RECENTS_KEY);
  } catch {}
}

export function recentsHTML(storage, esc){
  const e = esc || escDefault;
  const list = loadRecents(storage).slice(0, RECENTS_SHOW);
  if (!list.length) return "";
  return `<div class="recents"><div class="recentshead">Recent searches` +
    `<button id="recentsclear" type="button">Clear</button></div>` +
    list.map(q => `<button class="recent" type="button" data-recent="${e(q)}">${e(q)}</button>`).join("") +
    `</div>`;
}

export function searchBlankHTML(storage, esc){
  return recentsHTML(storage, esc)
    || `<div class="empty">Search your current and past chats and notes.</div>`;
}

/* ---------- pure: hit / group HTML ---------- */

export function searchHitHTML(h, esc){
  const e = esc || escDefault;
  const before = e(h.before || ""), match = e(h.match || ""), after = e(h.after || "");
  const when = h.turn_time || h.time || "";
  return `<div class="searchhit" data-kind="${e(h._kind || "")}" data-id="${e(h._id || "")}"` +
    ` data-uid="${e(h._uid || "")}" data-segment="${h.segment || 0}" data-record="${h.record || 0}"` +
    ` data-role="${e(h.role || "")}" data-bookmark-id="${e(h.bookmark_id || "")}"` +
    ` data-lane="${e(h._lane || "")}" data-turn="${e(h.turn_time || h.time || "")}">` +
    `<span class="ex">${before}<mark>${match}</mark>${after}</span>` +
    (when ? `<span class="when">${e(when)}</span>` : "") +
    `</div>`;
}

export function searchGroupHTML(g, deps){
  const d = deps || {};
  const e = d.esc || escDefault;
  const laneColor = typeof d.laneColor === "function" ? d.laneColor : () => "";
  const agentLogo = typeof d.agentLogo === "function" ? d.agentLogo : () => "";
  const swatch = g.lane_id ? `<span class="tabdot" style="background:${e(laneColor(g.lane_id))}"></span>` : "";
  const kind = g.kind === "bookmarks" ? "bookmarks" : g.kind === "archived" ? "past" : "";
  /* A bookmark carries its own stamped address and the Bookmarks bucket has no
     group address to lend, so the hit's uid wins where it has one. */
  const hits = (g.hits || []).map(h =>
    searchHitHTML(Object.assign({ _kind: g.kind, _id: g.id, _uid: h.uid || g.uid,
      _lane: g.lane_id }, h), e)).join("");
  return `<div class="searchgroup">` +
    `<div class="sghead">` +
      `<span class="agent-logo" title="${e(g.agent || "agent")}">${agentLogo(g.agent)}</span>` +
      swatch +
      `<span class="sgtitle">${e(g.title || "Untitled")}</span>` +
      (kind ? `<span class="sgkind">${kind}</span>` : "") +
    `</div>${hits}</div>`;
}

export function searchFeedHTML(resp, deps){
  const groups = (resp && resp.groups) || [];
  if (!groups.length)
    return `<div class="empty">No matches.</div>`;
  return groups.map(g => searchGroupHTML(g, deps)).join("")
    + (resp.partial ? `<div class="searchmore">Showing the most recent matches — refine to narrow.</div>` : "");
}

/* ---------- pure: the jump address ---------- */

export function buildPendingJump(id, turn, addr, now){
  return {
    node: id,
    turnTime: turn || "",
    text: "",
    ts: now,
    uid: (addr && addr.uid) || "",
    segment: addr && +addr.segment,
    record: addr && +addr.record,
  };
}

/* ---------- Find (G7): category icons, verbatim Font Awesome Free ---------- */

/* FA_USERS is the app's own users glyph (app.js ICON_USERS reads it, so the two cannot drift). P2. */
export const FA_USERS = Object.freeze({ name: "users", viewBox: "0 0 640 512", d: "M144 0a80 80 0 1 1 0 160A80 80 0 1 1 144 0zM512 0a80 80 0 1 1 0 160A80 80 0 1 1 512 0zM0 298.7C0 239.8 47.8 192 106.7 192l42.7 0c15.9 0 31 3.5 44.6 9.7c-1.3 7.2-1.9 14.7-1.9 22.3c0 38.2 16.8 72.5 43.3 96c-.2 0-.4 0-.7 0L21.3 320C9.6 320 0 310.4 0 298.7zM405.3 320c-.2 0-.4 0-.7 0c26.6-23.5 43.3-57.8 43.3-96c0-7.6-.7-15-1.9-22.3c13.6-6.3 28.7-9.7 44.6-9.7l42.7 0C592.2 192 640 239.8 640 298.7c0 11.8-9.6 21.3-21.3 21.3l-213.3 0zM224 224a96 96 0 1 1 192 0 96 96 0 1 1 -192 0zM128 485.3C128 411.7 187.7 352 261.3 352l117.3 0C452.3 352 512 411.7 512 485.3c0 14.7-11.9 26.7-26.7 26.7l-330.7 0c-14.7 0-26.7-11.9-26.7-26.7z" });

const FIND_ICONS = Object.freeze({
  people: FA_USERS,
  groups: Object.freeze({ name: "user-group", viewBox: "0 0 576 512", d: "M64 128a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zM0 464c0-97.2 78.8-176 176-176s176 78.8 176 176l0 6c0 23.2-18.8 42-42 42L42 512c-23.2 0-42-18.8-42-42l0-6zM432 64a96 96 0 1 1 0 192 96 96 0 1 1 0-192zm0 240c79.5 0 144 64.5 144 144l0 22.4c0 23-18.6 41.6-41.6 41.6l-144.8 0c6.6-12.5 10.4-26.8 10.4-42l0-6c0-51.5-17.4-98.9-46.5-136.7 22.6-14.7 49.6-23.3 78.5-23.3z" }),
  file: Object.freeze({ name: "file", viewBox: "0 0 384 512", d: "M176 48L64 48c-8.8 0-16 7.2-16 16l0 384c0 8.8 7.2 16 16 16l256 0c8.8 0 16-7.2 16-16l0-240-88 0c-39.8 0-72-32.2-72-72l0-88zM316.1 160L224 67.9 224 136c0 13.3 10.7 24 24 24l68.1 0zM0 64C0 28.7 28.7 0 64 0L197.5 0c17 0 33.3 6.7 45.3 18.7L365.3 141.3c12 12 18.7 28.3 18.7 45.3L384 448c0 35.3-28.7 64-64 64L64 512c-35.3 0-64-28.7-64-64L0 64z" }),
  chat: Object.freeze({ name: "rectangle-list", viewBox: "0 0 512 512", d: "M64 112c-8.8 0-16 7.2-16 16l0 256c0 8.8 7.2 16 16 16l384 0c8.8 0 16-7.2 16-16l0-256c0-8.8-7.2-16-16-16L64 112zM0 128C0 92.7 28.7 64 64 64l384 0c35.3 0 64 28.7 64 64l0 256c0 35.3-28.7 64-64 64L64 448c-35.3 0-64-28.7-64-64L0 128zM160 320a32 32 0 1 1 -64 0 32 32 0 1 1 64 0zm-32-96a32 32 0 1 1 0-64 32 32 0 1 1 0 64zm104-56l160 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-160 0c-13.3 0-24-10.7-24-24s10.7-24 24-24zm0 128l160 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-160 0c-13.3 0-24-10.7-24-24s10.7-24 24-24z" }),
  message: Object.freeze({ name: "comments", viewBox: "0 0 576 512", d: "M76.2 258.7c6.1-15.2 4-32.6-5.6-45.9-14.5-20.1-22.6-43.7-22.6-68.8 0-66.8 60.5-128 144-128s144 61.2 144 128-60.5 128-144 128c-15.9 0-31.1-2.3-45.3-6.5-10.3-3.1-21.4-2.5-31.4 1.5l-50.4 20.2 11.4-28.5zM0 144c0 35.8 11.6 69.1 31.7 96.8L1.9 315.2c-1.3 3.2-1.9 6.6-1.9 10 0 14.8 12 26.8 26.8 26.8 3.4 0 6.8-.7 10-1.9l96.3-38.5c18.6 5.5 38.4 8.4 58.9 8.4 106 0 192-78.8 192-176S298-32 192-32 0 46.8 0 144zM384 512c20.6 0 40.3-3 58.9-8.4l96.3 38.5c3.2 1.3 6.6 1.9 10 1.9 14.8 0 26.8-12 26.8-26.8 0-3.4-.7-6.8-1.9-10l-29.7-74.4c20-27.8 31.7-61.1 31.7-96.8 0-82.4-61.7-151.5-145-170.7-1.6 16.3-5.1 31.9-10.1 46.9 63.9 14.8 107.2 67.3 107.2 123.9 0 25.1-8.1 48.7-22.6 68.8-9.6 13.3-11.7 30.6-5.6 45.9l11.4 28.5-50.4-20.2c-10-4-21.1-4.5-31.4-1.5-14.2 4.2-29.4 6.5-45.3 6.5-72.2 0-127.1-45.7-140.7-101.2-15.6 3.2-31.7 5-48.1 5.2 16.4 81.9 94.7 144 188.8 144z" }),
  bookmark: Object.freeze({ name: "bookmark", viewBox: "0 0 384 512", d: "M64 0C28.7 0 0 28.7 0 64L0 480c0 11.5 6.2 22.2 16.2 27.8s22.3 5.5 32.2-.4L192 421.3 335.5 507.4c9.9 5.9 22.2 6.1 32.2 .4S384 491.5 384 480l0-416c0-35.3-28.7-64-64-64L64 0z" }),
  note: Object.freeze({ name: "file-lines", viewBox: "0 0 384 512", d: "M64 48l112 0 0 88c0 39.8 32.2 72 72 72l88 0 0 240c0 8.8-7.2 16-16 16L64 464c-8.8 0-16-7.2-16-16L48 64c0-8.8 7.2-16 16-16zM224 67.9l92.1 92.1-68.1 0c-13.3 0-24-10.7-24-24l0-68.1zM64 0C28.7 0 0 28.7 0 64L0 448c0 35.3 28.7 64 64 64l256 0c35.3 0 64-28.7 64-64l0-261.5c0-17-6.7-33.3-18.7-45.3L242.7 18.7C230.7 6.7 214.5 0 197.5 0L64 0zm56 256c-13.3 0-24 10.7-24 24s10.7 24 24 24l144 0c13.3 0 24-10.7 24-24s-10.7-24-24-24l-144 0zm0 96c-13.3 0-24 10.7-24 24s10.7 24 24 24l144 0c13.3 0 24-10.7 24-24s-10.7-24-24-24l-144 0z" }),
});

/* findIconSVG is the glyph of one kind (the category categoryOf names), hidden from assistive
   technology: the field's text label says the category instead. */
/* A People comment is a human message, so it carries the message glyph (G13c S6). */
const FIND_ICON_OF = Object.freeze({ comment: "message" });
export function findIconSVG(category) {
  const key = Object.prototype.hasOwnProperty.call(FIND_ICON_OF, category) ? FIND_ICON_OF[category] : category;
  if (!Object.prototype.hasOwnProperty.call(FIND_ICONS, key)) return "";
  const g = FIND_ICONS[key];
  return `<svg class="findcat" viewBox="${g.viewBox}" fill="currentColor" aria-hidden="true" ` +
    `focusable="false" data-icon="${g.name}"><path d="${g.d}"/></svg>`;
}

/* ---------- Find (G7): the answer, normalised ---------- */

/* PRIMARY_FIELD is the field a kind's primary line names; EVIDENCE is the phrase
   a match names, in the user's words (G7-4). A bare browse names no evidence, and
   a phrase that would only repeat the kind or the primary line is not shown
   (G7-16c): "Message in message", "Bookmark in bookmark", a chat's title. */
const PRIMARY_FIELD = { chat: "title", file: "filename", note: "title", message: "text", bookmark: "text" };
const EVIDENCE = {
  "note|title": "in title", "note|text": "in note section",
  "file|filename": "in file name", "file|source": "in its message", "file|text": "in file text",
};
const KIND_LABEL = { chat: "Chat", message: "Message", note: "Note", bookmark: "Bookmark", file: "File", comment: "Comment" };

/* kindLabelOf is a row's kind in the user's words. A People chat is a room or a People chat
   by its scope (U-15); every other kind has its KIND_LABEL. */
function kindLabelOf(row) {
  if (row.kind === "chat" && row.people) return row.people.scope === "group" ? "Group" : "People chat";
  return KIND_LABEL[row.kind] ?? "";
}

/* peopleSpeaker names who wrote a People row (U-15, provenance): a person by name, an unknown
   person for a writer the roster does not name, and nobody for a row with no writer. Forwarded
   AI text is never a person's words; agent output names its agent. */
export function peopleSpeaker(p) {
  if (!p) return "";
  if (p.provenance === "forwarded") return "Forwarded AI text";
  if (p.provenance === "agent") return `${p.agent || "Agent"} · agent`;
  if (!p.author) return "";
  return p.author_name || "Unknown person";
}

/* peopleAttachmentPath is the People attachment route of one file (the copy's identity, the
   comment's sequence number and the asset id); the route refuses a request without the copy's
   instance (G13c S6). */
function peopleAttachmentPath(p, addr, asset) {
  const key = [p.server, p.owner, p.chat, p.generation].map(encodeURIComponent).join("/");
  return `/api/team/subscriptions/${key}/attachments/${addr.seq || 0}/${encodeURIComponent(asset || "")}` +
    `?copy_instance=${encodeURIComponent(p.copy_instance || "")}`;
}

/* bookmarkGoneMessage: the sentence to say when a bookmark that Find lists is no longer
   among the saved bookmarks, "" while it is or when the row names no source to match
   (G9, G8-4). Other kinds are never gone by this test. */
export function bookmarkGoneMessage(t, bookmarks) {
  if (t.kind !== "bookmark" || !t.sourceUid) return "";
  const here = (bookmarks || []).some((b) => b.uid === t.sourceUid && b.segment === t.segment && b.record === t.record);
  if (here) return "";
  return "This bookmark was removed.";
}

/* noteGoneMessage: a note whose read answered 404 is removed; any other failure is no
   verdict, so the open goes on as it did before (G9, G8-4). */
export function noteGoneMessage(status) {
  if (status === 404) return "This note was removed.";
  return "";
}

/* CLAMP_CHARS: a neighbour turn longer than this is clamped to three lines and offers
   Show more (G9). The matched turn is never clamped. */
const CLAMP_CHARS = 200;
const SECTION_LABEL = { this_chat: "This chat", other_chats: "Other chats" };

/* normalizeFindAnswer reads a find object (GET /api/search `find`) into the shape
   the view uses. A missing object is the legacy path and stays null. */
export function normalizeFindAnswer(f) {
  if (!f) return null;
  return {
    status: f.status || "ok",
    generation: f.generation || 0,
    tokens: f.tokens || null,
    corrections: f.corrections || [],
    candidates: f.candidates || [],
    partial: !!f.partial,
    next: f.next || "",
    newer: f.newer || 0,
    rows: f.rows || [],
    sections: (f.sections || []).map((s) => ({
      name: s.name, total: s.total || 0, more: s.more || 0, next: s.next || "", rows: s.rows || [],
    })),
  };
}

/* flatOf is the answer's rows in display order: the sections, else the flat list. */
export function flatOf(m) {
  return m.sections.length ? m.sections.flatMap((s) => s.rows) : m.rows;
}

/* mergeFindTokens: once an answer for the text arrives, its token statuses win over
   the lexer's; until then the lexer's stand (G6-2). */
export function mergeFindTokens(local, server) {
  return server ? server : local;
}

/* findTarget is what Enter opens for a row: the owning chat, the address and, for
   a file, the asset and its availability. */
export function findTarget(row) {
  const chat = row.chat || {};
  const addr = row.address || {};
  const t = {
    kind: row.kind, node: chat.node || "", uid: chat.uid || "",
    segment: addr.segment || 0, record: addr.record || 0, time: row.time || "",
    noteId: addr.note_id || "", sectionId: addr.section_id || "",
    assetId: row.file ? row.file.asset_id : "", availability: row.file ? row.file.availability : "",
  };
  if (addr.source_uid) t.sourceUid = addr.source_uid;
  /* a People row names its copy (the attachment and jump routes need it) and its address (G13c S6) */
  if (row.people) t.people = { server: row.people.server, owner: row.people.owner, chat: row.people.chat,
    generation: row.people.generation, copy_instance: row.people.copy_instance || "", log: addr.log || "", seq: addr.seq || 0 };
  if (row.kind === "file"){ t.path = assetPath(row); t.name = row.title || ""; }
  /* a file names the turn that owns it (F9): the jump goes to that turn by its address */
  if (row.owner){ t.segment = row.owner.segment; t.record = row.owner.record; t.owned = true; }
  return t;
}

/* previewURL is GET /api/preview for one turn window. Find asks with live=1 (U-6): a
   deleted chat is refused there with 410. Any other caller keeps the base window. */
/* A text file's preview is its first bytes, shown in at most this many lines and characters
   (F8). The read is in memory only (R-cache). */
export const FILE_PREVIEW_BYTES = 4096;
export const FILE_PREVIEW_CHARS = 4000;
export const FILE_PREVIEW_LINES = 60;

/* boundPreviewText keeps the first lines and characters of a text preview and says when it
   cut. */
export function boundPreviewText(text) {
  const lines = String(text || "").split("\n");
  let out = lines.slice(0, FILE_PREVIEW_LINES).join("\n");
  let truncated = lines.length > FILE_PREVIEW_LINES;
  if (out.length > FILE_PREVIEW_CHARS) {
    out = out.slice(0, FILE_PREVIEW_CHARS);
    truncated = true;
  }
  return { text: out, truncated };
}

/* NON_TEXT matches what a text preview must not draw (G10F4-3): a control character other than
   tab, newline and carriage return, and the replacement character a browser writes for a byte
   that is not UTF-8. */
const NON_TEXT = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F\uFFFD]/;

/* textPreviewState decides what a text file's bounded preview shows: its text, or no text when
   the bytes are not text. A range that ends inside a multi-byte character decodes that last
   character as one replacement character; the cut is not a fault, so one trailing replacement
   character is dropped before the check. */
function textPreviewState(raw) {
  const b = boundPreviewText(String(raw).replace(/\uFFFD$/, ""));
  return NON_TEXT.test(b.text) ? { status: "binary" } : { status: "ready", ...b };
}

export function previewURL(uid, addr, live) {
  return "/api/preview?uid=" + encodeURIComponent(uid) + "&seg=" + (addr.segment || 0) +
    "&rec=" + (addr.record || 0) + "&at=" + encodeURIComponent(addr.time || "") +
    (live ? "&live=1" : "");
}

/* chatTarget opens a chat by its identity alone (a chooser candidate). */
export function chatTarget(uid) {
  return { kind: "chat", node: "", uid, segment: 0, record: 0, time: "", noteId: "", sectionId: "",
    assetId: "", availability: "" };
}

/* ---------- Find (G7): rendering, every history string escaped ---------- */

function statusHTML(m, e) {
  switch (m.status) {
    case "indexing":
      return `<div class="findstatus" role="status">Indexing this history. Results may be incomplete.</div>`;
    case "ambiguous_chat":
      return `<div class="findstatus" role="status">More than one chat has that title. Pick the one you mean.</div>` +
        `<div class="findcands" role="group">` + m.candidates.map((c) =>
          `<button class="findcand" type="button" data-key="${e(c.key)}" data-title="${e(c.title)}" ` +
          `data-time="${e(c.time)}" data-activity="${e(c.last_activity || "")}">${e(c.title)} ` +
          `<span class="findcandtime" title="${e(c.time)}">${e(fmtWhen(c.time))}</span>` +
          (c.last_activity ? ` <span class="findcandtime">active ${e(fmtWhen(c.last_activity))}</span>` : "") +
          (c.archived ? ` <span class="findtag findarchived">Archived</span>` : "") + `</button>`).join("") +
        `</div>`;
    case "unknown_chat":
      return `<div class="findstatus" role="status">No chat matches that title.</div>`;
    case "no_current_chat":
      return `<div class="findstatus" role="status">No current chat: open a chat to use in:here.</div>`;
    case "invalid":
      return `<div class="findstatus" role="status">This page is out of date. Search again.</div>`;
    default:
      return "";
  }
}

/* excerptHTML is the raw excerpt with its match marked; every piece is escaped and
   keeps the spaces the server put on it (G7-1). */
function excerptHTML(ex, e) {
  const mark = ex.match ? `<mark>${e(ex.match)}</mark>` : "";
  return `${e(ex.before || "")}${mark}${e(ex.after || "")}`;
}

/* formatLabel is a file's format from its name: the extension in capitals, or "". */
export function formatLabel(name) {
  const n = String(name || "");
  const dot = n.lastIndexOf(".");
  return dot > 0 && dot < n.length - 1 ? n.slice(dot + 1).toUpperCase() : "";
}

/* thumbFallbackHTML is what a thumbnail becomes when its bytes fail to load: the
   file icon in the same box, never a broken-image glyph (G7-16e). */
export function thumbFallbackHTML() {
  return `<span class="findthumb findthumbfallback">${findIconSVG("file")}</span>`;
}

/* findRowHTML is one result row, the same markup in both layouts; CSS decides what
   the wide and the compact layout show (G7-3, G7-4). The head names the kind with
   its icon and the evidence in the user's words; the primary line is the thing
   itself (a title, a filename, a turn); a second line carries the match when the
   match is elsewhere; the meta line names the owning chat and the local time. */
export function findRowHTML(row, opts = {}) {
  const e = opts.esc || escDefault;
  const i = opts.index ?? 0;
  const kind = row.kind || "";
  const chat = row.chat || {};
  const ex = row.excerpt || {};
  const f = row.file || null;
  const title = row.title || (kind === "chat" ? chat.title || "" : "");
  const hasEx = !!(ex.match || ex.before || ex.after);
  const onPrimary = !row.field || row.field === PRIMARY_FIELD[kind];
  const primary = onPrimary && hasEx ? excerptHTML(ex, e) : e(title);
  const snippet = !onPrimary && hasEx ? excerptHTML(ex, e) : "";
  const tags = [];
  if (chat.archived) tags.push(`<span class="findtag findarchived">Archived</span>`);
  if (row.bookmarked) tags.push(`<span class="findtag findbookmarked">Bookmarked</span>`);
  if (f && f.availability === "missing") tags.push(`<span class="findtag findmissing">Missing</span>`);
  if (f && f.availability === "archived") tags.push(`<span class="findtag findunavailable">Unavailable</span>`);
  const head = `<div class="findhead">${findIconSVG(kind)}<span class="findkind">${e(kindLabelOf(row))}</span>` +
    (kind === "file" && formatLabel(title) ? `<span class="findformat">${e(formatLabel(title))}</span>` : "") +
    (row.field && EVIDENCE[kind + "|" + row.field] ? `<span class="findevidence">${e(EVIDENCE[kind + "|" + row.field])}</span>` : "") +
    tags.join("") + `</div>`;
  const meta = [];
  const who = peopleSpeaker(row.people);
  if (who) meta.push(`<span class="findwho">${e(who)}</span>`);
  if (kind !== "chat" && chat.title) meta.push(`<span class="findchat">${e(chat.title)}</span>`);
  if (row.section) meta.push(`<span class="findsection">${e(row.section)}</span>`);
  if (row.time) meta.push(`<time class="findwhen" datetime="${e(row.time)}" title="${e(row.time)}">${e(fmtWhen(row.time))}</time>`);
  /* the thumbnail's source is the transport's URL for the file's route (DP-4); the route itself
     when the shell gives no source */
  const thumb = opts.compact && f && isImageName(title)
    ? assetInlineHTML({ name: title, src: opts.source ? opts.source(assetPath(row)) : assetPath(row), availability: f.availability,
      path: assetPath(row) })
    : "";
  const dl = kind === "file" && f && f.availability === "present"
    ? `<button class="findrowdl" type="button" data-download="${i}" aria-label="Download ${e(title)}">Download</button>`
    : "";
  const pv = opts.compact ? ""
    : `<button class="findrowpv" type="button" data-preview="${i}" aria-label="Preview ${e(title || kind)}">Preview</button>`;
  const sel = !!opts.selected;
  return `<div class="findrow${sel ? " selected" : ""}${opts.previewed ? " previewed" : ""}" role="option" ` +
    `id="find-row-${i}" tabindex="-1" data-row="${i}" data-kind="${e(kind)}" data-id="${e(row.id)}" aria-selected="${sel}">` +
    head + `<span class="findex">${primary}</span>` +
    (snippet ? `<span class="findsnippet">${snippet}</span>` : "") +
    (meta.length ? `<span class="findmeta">${meta.join(`<span class="findsep" aria-hidden="true"> · </span>`)}</span>` : "") +
    thumb + dl + pv + `</div>`;
}

function rowsHTML(rows, ctx) {
  let out = "";
  for (const r of rows) {
    const i = ctx.n++;
    out += findRowHTML(r, { esc: ctx.esc, index: i, compact: ctx.compact, selected: i === ctx.selected,
      previewed: i === ctx.previewed, source: ctx.source });
  }
  return out;
}

/* findSectionsHTML is the result panel under the field: the status of the answer,
   its corrections (the server's and the field's own, never a zero result), the
   sections or the flat rows in one listbox, and the "more" controls. */
/* boundHTML says which chat a scoped answer is bound to, and its times (G10F-2). */
function boundHTML(b, e){
  const created = b.time ? ` · created ${fmtWhen(b.time)}` : "";
  const active = b.activity ? ` · last activity ${fmtWhen(b.activity)}` : "";
  return `<div class="findstatus findbound" role="status">Only in <strong>${e(b.title)}</strong>` +
    `${e(created)}${e(active)}</div>`;
}

export function findSectionsHTML(model, opts = {}) {
  const e = opts.esc || escDefault;
  const m = model;
  const ctx = { esc: e, n: 0, compact: !!opts.compact, source: opts.source, selected: opts.selected ?? -1,
    previewed: opts.previewed ?? -1 };
  const corrections = [...m.corrections, ...(opts.localCorrections || [])];
  let out = (opts.bound && m.status === "ok" ? boundHTML(opts.bound, e) : "") + statusHTML(m, e);
  out += corrections.map((c) => `<div class="findcorrection" role="status"><strong>Check the filter.</strong> ` +
    `${e(correctionText(c.code))}</div>`).join("");
  if (m.partial) out += `<div class="findstatus">Results are not all shown. Refine the search to narrow them.</div>`;
  let list = newerHTML(m.newer, e);
  if (m.sections.length) {
    for (const sec of m.sections) {
      const label = SECTION_LABEL[sec.name] || sec.name;
      const more = !opts.browse && sec.more > 0
        ? `<button class="findmore" type="button" data-section="${e(sec.name)}">Show ${sec.more} more</button>` : "";
      list += `<div class="findsection" role="group" aria-label="${e(label)}">` +
        `<h3 class="findsectionhead">${e(label)} <span class="findcount">(${sec.total})</span></h3>` +
        rowsHTML(sec.rows, ctx) + more + `</div>`;
    }
  } else {
    list += rowsHTML(m.rows, ctx);
  }
  if (!list && m.status === "ok" && !corrections.length && !opts.chooserOpen) out += `<div class="empty">No matches.</div>`;
  return out + `<div role="listbox" id="searchlist" aria-label="Results">${list}</div>`;
}

/* findTokensHTML is the token strip above the field: one removable chip per
   token, its status, and the interval a from:/until: token resolves to. */
export function findTokensHTML(tokens, opts = {}) {
  const e = opts.esc || escDefault;
  return (tokens || []).map((t, i) => {
    const label = t.resolved
      ? intervalLabel(t.resolved, { zone: opts.zone || "UTC", locale: opts.locale || "en-GB", isUntil: t.key === "until" })
      : "";
    return `<span class="findtoken" data-chip="${i}" data-status="${e(t.status)}" data-start="${t.start}" data-end="${t.end}"` +
      (t.code ? ` title="${e(t.code)}"` : "") + `>` +
      `<span class="findtokenkey">${e(t.key)}:</span><span class="findtokenvalue">${e(t.value)}</span>` +
      (label ? `<span class="findtokenlabel">${e(label)}</span>` : "") +
      `<button class="findtokenx" type="button" data-remove="${i}" aria-label="Remove ${e(t.key)} filter">&times;</button>` +
      `</span>`;
  }).join("");
}

/* findChooserHTML is the suggestion listbox of a key (type:, in:, from:, until:). */
export function findChooserHTML(ch, opts = {}) {
  if (!ch || !ch.values.length) return "";
  const e = opts.esc || escDefault;
  const head = `<div class="findchooser" role="listbox" aria-label="Suggestions for ${e(ch.key)}">`;
  return head + ch.values.map((v, i) =>
    `<div class="findchoice${i === ch.index ? " selected" : ""}" role="option" id="find-choice-${i}" ` +
    `data-value="${e(v.value)}" aria-selected="${i === ch.index}">${e(v.label)}</div>`).join("") + `</div>`;
}

/* windowHTML is a message or bookmark preview's turn window (G8 f): the anchor
   turn in full with its match marked, and the turn before and after it dimmed.
   A long neighbour is clamped to three lines until its Show more control expands
   it (G9; expanded holds the turn indexes the reader opened). A window that failed
   says so and offers no Open. */
function windowHTML(win, match, e, expanded) {
  if (win.error) return `<p class="findpreviewturn findpreviewerror" role="status">${e(win.error)}</p>`;
  const turns = win.turns;
  const a = win.anchor | 0;
  let out = "";
  for (let i = Math.max(0, a - 1); i <= Math.min(turns.length - 1, a + 1); i++) {
    const t = turns[i], text = t.text || "", cls = i === a ? "anchor" : "dim";
    let body = e(text);
    const at = match && text.length === text.toLowerCase().length ? text.toLowerCase().indexOf(match.toLowerCase()) : -1;
    if (cls === "anchor" && at >= 0)
      body = e(text.slice(0, at)) + `<mark>${e(text.slice(at, at + match.length))}</mark>` + e(text.slice(at + match.length));
    const long = cls !== "anchor" && text.length > CLAMP_CHARS, open = expanded.has(i);
    out += `<p class="findpreviewturn ${cls}${long && !open ? " clamp" : ""}" data-role="${e(t.role || "")}">${body}</p>`;
    if (long)
      out += `<button class="findturnmore" type="button" data-expand="${i}" aria-expanded="${open}">${open ? "Show less" : "Show more"}</button>`;
  }
  return out + `<button class="findprimary" type="button" data-action="jump">Open</button>`;
}

/* findPreviewHTML is the preview pane (wide layouts): a turn with its context, the
   matching note section, the chat's created time, or a file with its own bytes and
   Download as the primary action when the bytes are present. A message or bookmark
   shows its window (opts.win) when it has arrived, else its excerpt. */
export function findPreviewHTML(row, opts = {}) {
  const e = opts.esc || escDefault;
  if (row.kind === "file") return filePreviewHTML(row, opts, e);
  const chat = row.chat || {};
  const ex = row.excerpt || {};
  const head = `<p class="findpreviewkind">${e(kindLabelOf(row))}</p>` +
    `<h3 class="findpreviewtitle">${e(chat.title || "")}</h3>` +
    (row.people && peopleSpeaker(row.people) ? `<p class="findpreviewmeta">${e(peopleSpeaker(row.people))}</p>` : "");
  let body;
  if (row.kind === "chat") {
    body = `<p class="findpreviewmeta">Created ${e(fmtWhen(row.time || ""))}</p>` +
      (row.activity ? `<p class="findpreviewmeta">Last activity ${e(fmtWhen(row.activity))}</p>` : "");
  } else if (opts.win && (opts.win.error || (opts.win.turns && opts.win.turns.length))) {
    body = windowHTML(opts.win, ex.match || "", e, opts.expanded || new Set());
  } else {
    body = `<p class="findpreviewturn">${e(ex.before || "")}<mark>${e(ex.match || "")}</mark>${e(ex.after || "")}</p>` +
      `<button class="findprimary" type="button" data-action="jump">Open</button>`;
  }
  return head + body + (row.kind === "chat" ? "" : rowActionsHTML(shortcutKeys(opts.apple ?? true)));
}

/* shortcutKeys names a shortcut's modifiers in the platform's words (F13): ⌘ ⌥ ⇧ on Apple
   platforms, Ctrl Alt Shift elsewhere. The labels say what the key does, not the glyph. */
export function shortcutKeys(apple) {
  return apple ? { mod: "⌘", alt: "⌥", shift: "⇧" } : { mod: "Ctrl+", alt: "Alt+", shift: "Shift+" };
}

/* rowActionsHTML lists a message's, bookmark's or note's keyboard actions as buttons, each with
   its shortcut (U-13b), so the pane shows them to a pointer and touch user too. */
function rowActionsHTML(k) {
  return `<div class="findactions">` +
    `<button type="button" data-action="copy">Copy text <kbd>${k.alt}Enter</kbd></button>` +
    `<button type="button" data-action="window">Preview <kbd>${k.shift}Enter</kbd></button></div>`;
}

/* filePreviewHTML is a file's pane (F8): its filename and format as the heading, the chat
   and the local time beneath. An image is shown through the asset route; a text file shows
   its bounded text once read (opts.file); another type says it has no preview. Download is
   offered only when the bytes are present, and an unavailable file says so (assetInlineHTML). */
function filePreviewHTML(row, opts, e) {
  const k = shortcutKeys(opts.apple ?? true);
  const chat = row.chat || {};
  const f = row.file || null;
  const name = row.title || (row.excerpt && row.excerpt.match) || "";
  const avail = f ? f.availability : "";
  const present = avail === "present";
  const fmt = fileFormatLabel(name);
  const head = `<p class="findpreviewkind">${e(KIND_LABEL.file)}</p>` +
    `<h3 class="findpreviewtitle">${e(name)}${fmt ? ` <span class="findpreviewformat">${e(fmt)}</span>` : ""}</h3>` +
    `<p class="findpreviewmeta" title="${e(row.time || "")}">${e(chat.title || "")} · ${e(fmtWhen(row.time || ""))}</p>`;
  const src = opts.assetHref ? opts.assetHref(assetPath(row)) : assetPath(row);
  let body;
  if (!present || isImageName(name)) body = assetInlineHTML({ name, src, availability: avail, pane: true });
  else if (isTextName(name)) body = textPreviewHTML(opts.file, e);
  else body = `<div class="findasset"><span class="findassetname">${e(name)}</span>` +
    `<span class="findstatus">No preview for this file type.</span></div>`;
  return head + `<div class="findpreviewfile">${body}</div>` +
    (present ? `<button class="findprimary" type="button" data-action="download">Download <kbd>${k.mod}Enter</kbd></button>` : "") +
    `<div class="findactions"><button type="button" data-action="window">Preview <kbd>${k.shift}Enter</kbd></button></div>`;
}

/* newerHTML is the one quiet line at the top of a result list, flat or
   grouped, when the current generation has matches the snapshot does not.
   It is the answer's total, not a section's. Activating it starts a new
   query. Zero draws nothing. */
function newerHTML(n, e) {
  const count = n | 0;
  if (count <= 0) return "";
  const label = count === 1 ? "1 newer result" : count + " newer results";
  return `<button class="findnewer" type="button" data-newer="1">${e(label)}</button>`;
}

/* findRowKey is the address a visit already shows a row by, so a restarted
   snapshot appends a row only once. row.id is the server's stable id and
   assetPath is a file's route; a message, a note, a chat and a People row are
   named from the address fields those ids are built from. */
export function findRowKey(row) {
  if (!row) return "";
  const addr = row.address || {};
  const chat = row.chat || {};
  if (row.people) {
    const p = row.people;
    const base = ["people", p.server || "", p.owner || "", p.chat || "", String(p.generation ?? ""),
      addr.log || "", String(addr.seq || 0)].join("|");
    if (row.kind === "file") return base + "|file|" + ((row.file && row.file.asset_id) || "");
    return base;
  }
  switch (row.kind) {
    case "message":
      return ["message", chat.uid || "", String(addr.segment || 0), String(addr.record || 0)].join("|");
    case "note":
      return ["note", addr.note_id || "", addr.section_id || ""].join("|");
    case "bookmark":
      return row.id || "";
    case "file":
      return assetPath(row);
    case "chat":
      return ["chat", chat.uid || chat.node || ""].join("|");
    default:
      return row.id || "";
  }
}

/* mergeFindRows keeps shown rows in order and appends incoming rows whose
   findRowKey is new. added is how many were appended. */
export function mergeFindRows(shown, incoming) {
  const seen = new Set();
  const out = [];
  for (const row of shown || []) {
    seen.add(findRowKey(row));
    out.push(row);
  }
  let added = 0;
  for (const row of incoming || []) {
    const key = findRowKey(row);
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(row);
    added++;
  }
  return { rows: out, added };
}

/* mergeFindAnswer keeps every row model already shows and appends rows from
   page whose findRowKey is new. A grouped page appends into the section it
   names. cursor is that section's continuation when sectionName is set, else
   the flat next. */
export function mergeFindAnswer(model, page, sectionName) {
  const base = {
    ...model,
    newer: page.newer || 0,
    rows: (model.rows || []).slice(),
    sections: (model.sections || []).map((s) => ({ ...s, rows: (s.rows || []).slice() })),
  };
  const seen = new Set(flatOf(base).map(findRowKey));
  let added = 0;
  if (base.sections.length && (page.sections || []).length) {
    for (const got of page.sections) {
      let sec = base.sections.find((s) => s.name === got.name);
      if (!sec) {
        sec = { name: got.name, total: 0, more: 0, next: "", rows: [] };
        base.sections.push(sec);
      }
      if (got.total) sec.total = got.total;
      for (const row of got.rows || []) {
        const key = findRowKey(row);
        if (seen.has(key)) continue;
        seen.add(key);
        sec.rows.push(row);
        added++;
      }
      sec.next = got.next || "";
      sec.more = Math.max(0, (sec.total || 0) - sec.rows.length);
    }
  } else {
    const merged = mergeFindRows(base.rows, page.rows);
    base.rows = merged.rows;
    added = merged.added;
    base.next = page.next || "";
  }
  const named = sectionName ? base.sections.find((s) => s.name === sectionName) : null;
  /* A page that never mentions the section being paged has not moved its
     cursor. Following the cursor already on screen would ask for that same
     page again. */
  const touched = !sectionName || (page.sections || []).some((s) => s.name === sectionName);
  const cursor = touched ? (named ? (named.next || "") : (base.next || "")) : "";
  return { model: base, added, cursor };
}

/* findSelectedIndex is where key still sits in rows, so a page that inserts
   rows above the selection keeps that row. A missing key clamps fallback
   into the list. findRowKey is the address; row.id and assetPath are the
   existing names it is built from. */
export function findSelectedIndex(rows, key, fallback) {
  const list = rows || [];
  const last = Math.max(0, list.length - 1);
  if (key) {
    for (let i = 0; i < list.length; i++) {
      if (findRowKey(list[i]) === key) return i;
    }
  }
  return Math.max(0, Math.min(fallback | 0, last));
}

/* assetPath is the asset route of a file row: the bytes of one version, from its chat. */
function assetPath(row) {
  const chat = row.chat || {};
  const f = row.file || {};
  if (row.people) return peopleAttachmentPath(row.people, row.address || {}, f.asset_id);
  return "/api/nodes/" + (chat.node || "") + "/assets/" + (f.asset_id || "");
}

/* textPreviewHTML is a text file's preview while its bytes are read, once read, or when the
   read failed. */
function textPreviewHTML(file, e) {
  if (!file) return `<p class="findstatus">Loading preview…</p>`;
  if (file.status === "failed") return `<p class="findstatus">The preview could not be loaded.</p>`;
  if (file.status === "binary") return `<p class="findstatus">No text preview for this file</p>`;
  return `<pre class="findpreviewtext">${e(file.text)}</pre>` +
    (file.truncated ? `<p class="findstatus">Preview shortened.</p>` : "");
}

/* jumpFocusPlan says where the keyboard goes after a jump (U-8): a keyboard jump puts the caret
   in the chat's composer, at the end of its draft (the shell checks the chat takes a message),
   and a note's jump focuses the note's section. A tap focuses nothing, so no soft keyboard covers
   the target. Null when there is no focus to move. */
export function jumpFocusPlan(t) {
  if (!t || t.via !== "key") return null;
  return t.kind === "note" ? "section" : "composer";
}

/* newCommandHTML is the one row of the `new:` command (U-11): it starts a new activity with the
   text as its first message. */
export function newCommandHTML(text, e = escDefault) {
  const label = text ? `Start a new activity: ${e(text)}` : "Start a new activity";
  return `<div class="findrow findcommand selected" role="option" tabindex="-1" id="find-row-0" ` +
    `data-row="0" data-kind="command" aria-selected="true"><span class="findex">${label}</span></div>`;
}

/* rowText is the text a row copies (U-13b): the excerpt it shows, else its title. */
export function rowText(row) {
  const ex = row.excerpt || {};
  return `${ex.before || ""}${ex.match || ""}${ex.after || ""}`.trim() || row.title || "";
}

/* jumpLanding says which element takes the keyboard after a keyboard jump (R2): a note's
   section; else the chat's composer when it is editable (the caret goes to the end of its
   draft); else the chat title. The body never takes it. */
export function jumpLanding(plan, host = {}) {
  if (plan === "section") return "section";
  return host.composerEditable ? "composer" : "title";
}

/* captureEditableCaret reads the caret of a contenteditable host (the composer) as text
   offsets, so it survives the host losing and regaining focus (G10F3-F5b). The offsets
   count the host's text in document order, as a Range does; null when the selection is
   not inside the host or there is none. */
export function captureEditableCaret(host, doc) {
  const sel = doc && typeof doc.getSelection === "function" ? doc.getSelection() : null;
  if (!sel || !sel.rangeCount || typeof doc.createRange !== "function") return null;
  const r = sel.getRangeAt(0);
  if (!within(host, r.startContainer) || !within(host, r.endContainer)) return null;
  return { editable: true, start: textOffset(host, r.startContainer, r.startOffset, doc),
    end: textOffset(host, r.endContainer, r.endOffset, doc) };
}

/* restoreEditableCaret selects the saved text offsets of a host again; an offset past the
   host's text lands at its end. */
export function restoreEditableCaret(host, doc, saved) {
  const sel = typeof doc.getSelection === "function" ? doc.getSelection() : null;
  if (!sel || typeof doc.createRange !== "function") return;
  const a = pointAt(host, saved.start), b = pointAt(host, saved.end);
  const r = doc.createRange();
  r.setStart(a.node, a.offset);
  r.setEnd(b.node, b.offset);
  sel.removeAllRanges();
  sel.addRange(r);
}

function within(host, node) {
  for (let n = node; n; n = n.parentNode) if (n === host) return true;
  return false;
}

function textOffset(host, node, offset, doc) {
  const r = doc.createRange();
  r.selectNodeContents(host);
  r.setEnd(node, offset);
  return r.toString().length;
}

/* pointAt is the text node and offset of the at-th character of host's text. */
function pointAt(host, at) {
  let left = Math.max(0, at);
  const walk = (n) => {
    if (n.nodeType === 3) {
      if (left <= n.data.length) return { node: n, offset: left };
      left -= n.data.length;
      return null;
    }
    for (const c of n.childNodes || []) {
      const p = walk(c);
      if (p) return p;
    }
    return null;
  };
  return walk(host) || { node: host, offset: host.childNodes ? host.childNodes.length : 0 };
}

/* chooserContext: the key whose suggestions the caret is in, and what is typed
   after its colon. A key is recognised only where the grammar would read it. */
export function chooserContext(q, caret) {
  const r = Array.from(String(q)).slice(0, caret);
  const colon = r.lastIndexOf(":");
  if (colon < 0) return null;
  const partial = r.slice(colon + 1).join("");
  if (/\s/.test(partial)) return null;
  const req = chooserRequest(String(q), colon + 1);
  return req ? { key: req.key, partial, at: colon + 1 } : null;
}

/* exactChoice: the value typed after a key is exactly the one suggestion the chooser
   would offer; the chooser then has no choice left and closes (G10F-F6). Null while
   it has a choice to make, or where no key is being typed. */
export function exactChoice(q, caret, ctx) {
  const at = chooserContext(q, caret);
  if (!at) return null;
  const opts = chooserOptions(at.key, { filter: at.partial, hasOrigin: !!ctx.hasOrigin, chats: ctx.chats });
  if (opts.length !== 1 || opts[0].value.toLowerCase() !== at.partial.toLowerCase()) return null;
  return { key: at.key, value: opts[0].value };
}

/* bareCategory: the query is one category key and nothing else (U-4). */
export function bareCategory(q) {
  const lx = lexFind(q);
  return lx.tokens.length === 1 && lx.terms === "" && lx.kinds.length === 1;
}

/* ---------- ghost style (DP-2) ---------- */

/* the input's computed type and box, which the ghost takes so that its text sits where the
   typed text does: the same font, padding and border, and a one-line flex box that centres
   its text vertically as an input does (WebKit centres input text). */
const GHOST_TYPE = ["fontFamily", "fontSize", "fontWeight", "fontStyle", "fontVariant", "letterSpacing",
  "wordSpacing", "lineHeight", "boxSizing", "paddingTop", "paddingRight", "paddingBottom", "paddingLeft",
  "borderTopWidth", "borderRightWidth", "borderBottomWidth", "borderLeftWidth"];
export function ghostTypography(computed){
  const style = { display: "flex", alignItems: "center", borderStyle: "solid", borderColor: "transparent" };
  for (const k of GHOST_TYPE) style[k] = computed[k];
  return style;
}

/* ---------- factory ---------- */

export function createSearchFeature(deps){
  const d = deps || {};
  const roots = d.roots || {};
  const doc = d.document || (typeof document !== "undefined" ? document : null);
  /* the input's computed style (the shell passes the window's); without it the ghost keeps its
     placement and takes no typography (DP-2) */
  const computedOf = d.getComputedStyle || (() => ({}));
  const storage = d.storage || null;
  const esc = d.esc || escDefault;
  const setTimeoutFn = d.setTimeout || setTimeout;
  const clearTimeoutFn = d.clearTimeout || clearTimeout;
  const rAF = d.requestAnimationFrame || (typeof requestAnimationFrame !== "undefined"
    ? requestAnimationFrame : fn => setTimeoutFn(fn, 0));
  const fetchFn = typeof d.fetch === "function" ? d.fetch
    : (typeof fetch !== "undefined" ? fetch.bind(globalThis) : null);
  const AbortCtrl = d.AbortController || (typeof AbortController !== "undefined" ? AbortController : null);
  const zoneName = d.zone || "UTC";
  /* assetHref is an asset route through the shell's transport seam (FR-42); the bare path when
     the shell gives none. */
  const assetHref = (path) => (typeof d.assetURL === "function" ? d.assetURL(path) : path);
  /* sourceOf is the URL a file route is read from (DP-4): the transport's URL once the bytes are on the
     page. Until then the transport is asked once for them, and Find draws again when they arrive; a
     failed ask is asked again at the next draw. */
  const asked = new Set();
  function sourceOf(path){
    const now = assetHref(path);
    if (now || typeof d.resolveFile !== "function" || asked.has(path)) return now;
    asked.add(path);
    Promise.resolve(d.resolveFile(path)).then((url) => {
      asked.delete(path);
      if (url && isOpen()) renderAll();
    }, () => asked.delete(path));
    return "";
  }
  /* A pending remote thumbnail is asked for only when its placeholder comes within FEED_PREFETCH_PX of the
     viewport (DP-4c): one observer serves the list, and each render watches the placeholders it drew. With
     no observer, nothing is asked: the list keeps its placeholders rather than asking for every row. */
  const Observer = d.IntersectionObserver;
  let thumbWatch = null;
  function askNear(entries){
    for (const en of entries) if (en.isIntersecting) sourceOf(en.target.dataset.thumb);
  }
  function watchThumbs(feed){
    if (typeof Observer !== "function") return;
    if (!thumbWatch) thumbWatch = new Observer(askNear, { rootMargin: FEED_PREFETCH_PX + "px 0px" });
    thumbWatch.disconnect();
    for (const t of feed.querySelectorAll("[data-thumb]")) thumbWatch.observe(t);
  }
  /* a local shell's file is read from its route by the shell's fetch, as before. A remote shell's file is
     read by readText from the bytes the transport holds (DP-4b): its object URL is never fetched. */
  const readURL = d.readURL || fetchFn;

  let searchReturnFocus = null;
  /* the selection of that element when Find opened, given back on close (G10F-F5) */
  let searchReturnSel = null;
  let searchSeq = 0;
  let searchAbort = null;
  let typedFrame = null;
  let bound = false;
  const cleanups = [];

  /* Find state (G7). fnav is the focus, selection and visit machine (find-nav.js);
     model is the answer on screen, flat its rows in display order. origin is the
     visit's frozen origin; sent is the query text last asked; bare marks a
     category-only query; localTokens is the lexer's view of the field. Nothing
     here is persisted: the only stored state stays the recents list. */
  let fnav = nav.createNav({ wide: false });
  let model = null;
  let flat = [];
  let localTokens = [];
  let chips = [];
  let origin = null;
  /* the clock snapshot of the visit: taken when a new visit opens, kept by a left visit
     that comes back, sent with every request of the visit (G10F-F4) */
  let visitNow = 0;
  /* the chat a candidate's click chose, and the query text it was chosen for (G10F-2):
     the request carries the chat's key only while the query text is that one */
  let pin = null;
  let sent = "";
  let bare = false;
  /* The preview window of the previewed row (G8 f): pvKey is the row it belongs to,
     pvSeq the request that may still write it (a stale answer is dropped, E66). */
  let pvKey = "";
  let pvWin = null;
  let pvSeq = 0;
  let pvAbort = null;
  /* pvOpen: the neighbour turns the reader expanded; pvShown: the row the pane shows;
     pvAnchored: the window whose matched turn has been brought into view (G9). */
  let pvOpen = new Set();
  let pvShown = "";
  let pvAnchored = null;
  /* the text of the previewed file (F8): ftKey is its row, ftState what was read, ftAbort the
     read still in flight */
  let ftKey = "";
  let ftState = null;
  let ftAbort = null;
  /* command: the `new:` command the field holds (U-11), or null. recentAt: the recent search
     the field shows while ↑/↓ cycle them (U-13a), -1 for none. */
  let command = null;
  let recentAt = -1;
  let genies = [];
  let geniesLoaded = false;
  let geniesSeq = 0;
  let genieState = null;
  let genieProgressNode = null;
  let genieRenderedMode = null;
  let genieRenderedHTML = null;
  let tokenRenderedHTML = null;
  let contextRenderedHTML = null;
  let contextState = null;
  let contextSeed = "";
  let contextUndo = null;
  let contextUndoTimer = null;
  let geniePollSeq = 0;
  let geniePollTimer = null;
  const genieResetRequired = new Set();

  function root(name){
    if (roots[name]) return roots[name];
    if (roots["#" + name]) return roots["#" + name];
    if (doc && typeof doc.getElementById === "function") return doc.getElementById(name);
    if (doc && typeof doc.querySelector === "function") return doc.querySelector("#" + name);
    return null;
  }

  function activeEl(){
    if (typeof d.activeElement === "function") return d.activeElement();
    return doc && doc.activeElement;
  }

  function docContains(el){
    if (typeof d.contains === "function") return d.contains(el);
    if (doc && typeof doc.contains === "function") return doc.contains(el);
    return !!el;
  }

  function now(){
    if (typeof d.now === "function") return d.now();
    return Date.now();
  }

  function nodeById(id){
    return typeof d.nodeById === "function" ? d.nodeById(id) : null;
  }
  function laneColor(id){
    return typeof d.laneColor === "function" ? d.laneColor(id) : "";
  }
  function agentLogo(agent){
    return typeof d.agentLogo === "function" ? d.agentLogo(agent) : "";
  }
  function htmlDeps(){
    return { esc, laneColor, agentLogo };
  }
  function isWide(){
    return typeof d.wide === "function" ? !!d.wide() : false;
  }
  /* syncWide applies a layout change: leaving the wide layout while previewing
     lands in the list on the same row (find-nav setWide). */
  function syncWide(){
    const w = isWide();
    if (w !== fnav.wide) fnav = nav.setWide(fnav, w).state;
  }
  function fieldText(){
    return root("searchinput").value;
  }
  function chatList(){
    return typeof d.chats === "function" ? d.chats() : [];
  }

  function isOpen(){
    const ov = root("searchoverlay");
    return !!(ov && !ov.hidden);
  }

  function genieAPI(path, opts = {}){
    return d.api(path, opts);
  }

  function fetchGenies(){
    if (typeof d.api !== "function") return;
    const seq = ++geniesSeq;
    Promise.resolve(genieAPI("/api/genies", { method: "GET" })).then((data) => {
      if (seq !== geniesSeq) return;
      genies = Array.isArray(data?.genies) ? data.genies : [];
      geniesLoaded = true;
      if (genieState) {
        const current = genies.find((item) => item.name.toLowerCase() === genieState.name.toLowerCase());
        if (current) {
          genieState.genie = current;
          if (!genieState.preparing) genieState.ownerNodeID = current.node_id || "";
        }
      }
      if (isOpen() && !genieState) {
        const parsed = parseGenieCommand(fieldText(), genies);
        if (parsed) enterGenie(parsed);
        else renderGhost();
      }
    }).catch(() => {
      if (seq === geniesSeq) { genies = []; geniesLoaded = true; renderGhost(); }
    });
  }

  function enterGenie(parsed){
    const g = genies.find((item) => item.name.toLowerCase() === parsed.name.toLowerCase());
    const input = root("searchinput");
    typedFrame = null;
    searchSeq++;
    if (searchAbort) { searchAbort.abort(); searchAbort = null; }
    input.value = parsed.question;
    chips = [];
    pin = null;
    model = null;
    flat = [];
    localTokens = [];
    command = null;
    genieState = { name: g.name, genie: g, via: parsed.via, question: parsed.question,
      context: contextState,
      defaultPlaceholder: input.dataset?.defaultPlaceholder || input.placeholder || "Search, or type type: in: from:",
      answers: [], steps: 0, step_list: [], next: 0, pending_permission: null, trust_needed: false,
      busy: false, warming: false, accepted: false, cursorReady: false, cursorPromise: null,
      status: "", statusSource: "", zone: nav.ZONE_FIELD, selected: 0,
      ownerNodeID: g.node_id || "", hasAsked: false,
      resetRequired: genieResetRequired.has(g.name.toLowerCase()), askEpoch: 0,
      pollTail: null, pollRevision: 0 };
    fnav = { ...fnav, zone: nav.ZONE_FIELD, chooser: null, rows: [], selected: 0, cursor: "", pending: 0 };
    root("searchpanel").dataset.mode = "genie";
    renderAll();
    warmGenie(genieState);
    return true;
  }

  function warmGenie(mode, { keepStatus = false } = {}){
    const seq = ++geniePollSeq;
    mode.warming = true;
    mode.status = `${mode.name} is starting…`;
    renderAll();
    mode.warmPromise = Promise.resolve(genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/warm`, { method: "POST" }));
    mode.warmPromise.then(() => {
      if (genieState !== mode || seq !== geniePollSeq) return;
      mode.cursorPromise = primeGenieCursor(mode, seq);
      mode.cursorPromise.then((ready) => {
        if (genieState !== mode || seq !== geniePollSeq) return;
        mode.warming = false;
        if (!ready) { renderAll(); return; }
        if (!keepStatus) mode.status = "";
        fetchGenies();
        if (keepStatus) renderAll();
        else pollGenieAnswers(mode, seq);
      });
    }).catch(() => {
      if (genieState !== mode || seq !== geniePollSeq) return;
      mode.warming = false;
      mode.status = `Could not prepare ${mode.name}. Try again.`;
      renderAll();
    });
  }

  function primeGenieCursor(mode, seq, { resetTurn = true } = {}){
    const path = `/api/genies/${encodeURIComponent(mode.name)}/answers?after=0&steps=1`;
    mode.cursorPromise = Promise.resolve(genieAPI(path, { method: "GET" })).then((data) => {
      if (genieState !== mode || seq !== geniePollSeq) return false;
      mode.next = Number.isInteger(data?.next) ? data.next : 0;
      if (resetTurn) {
        mode.answers = [];
        mode.steps = 0;
        mode.step_list = [];
        mode.pending_permission = data?.pending_permission || null;
        mode.trust_needed = data?.trust_needed === true;
        mode.busy = data?.busy === true;
      }
      mode.cursorReady = true;
      return true;
    }).catch(() => {
      if (genieState === mode && seq === geniePollSeq) {
        mode.cursorReady = false;
        mode.cursorPromise = null;
        mode.status = `${mode.name}: Answers are temporarily unavailable. Try again.`;
        renderAll();
      }
      return false;
    });
    return mode.cursorPromise;
  }

  function genieRows(mode = genieState){
    const rows = mode.answers.map((answer) => ({ kind: "answer", answer }));
    if (mode.pending_permission) rows.push({ kind: "permission", permission: mode.pending_permission });
    if (mode.trust_needed) rows.push({ kind: "trust" });
    return rows;
  }

  function clearGenieProgress(){
    genieProgressNode?.remove();
    genieProgressNode = null;
  }

  function invalidateGenieFeedRender(){
    genieRenderedMode = null;
    genieRenderedHTML = null;
  }

  function renderGenieFeed(){
    const feed = root("searchfeed");
    if (!feed) return;
    const progressHost = root("searchfield");
    const savedScrollTop = feed.scrollTop || 0;
    const followBottom = nearBottom(feed.scrollHeight || 0, savedScrollTop, feed.clientHeight || 0);
    const stepsOpen = feed.querySelector(".geniesteps")?.open === true;
    const keepFocusedRow = fnav.zone === nav.ZONE_LIST && activeEl()?.dataset?.genieRow !== undefined;
    const rows = genieRows();
    const priorZone = fnav.zone;
    fnav = nav.reRows(fnav, rows.map(() => "message")).state;
    if (!rows.length && priorZone === nav.ZONE_LIST) fnav = { ...fnav, zone: nav.ZONE_FIELD };
    const working = genieState.busy || genieState.warming;
    const html = genieFeedHTML({ ...genieState, busy: false, warming: false,
      rows, selected: fnav.selected, zone: fnav.zone }, esc);
    const unchanged = genieRenderedMode === genieState && genieRenderedHTML === html;
    if (!working || !progressHost) {
      clearGenieProgress();
      if (!unchanged) feed.innerHTML = html;
    } else {
      if (!genieProgressNode) {
        genieProgressNode = doc.createElement("div");
        genieProgressNode.className = "genieprogress";
        genieProgressNode.setAttribute("aria-label", "Working");
      }
      if (genieProgressNode.parentNode !== progressHost) progressHost.appendChild(genieProgressNode);
      if (!unchanged) feed.innerHTML = html;
    }
    genieRenderedMode = genieState;
    genieRenderedHTML = html;
    const steps = feed.querySelector(".geniesteps");
    if (steps) steps.open = stepsOpen;
    if (!unchanged && feed.scrollHeight !== undefined)
      feed.scrollTop = followBottom ? feed.scrollHeight : savedScrollTop;
    root("searchpanel").dataset.zone = fnav.zone;
    if (keepFocusedRow) focusZone();
  }

  function scheduleGeniePoll(mode, seq, delay = 700){
    if (geniePollTimer) clearTimeoutFn(geniePollTimer);
    geniePollTimer = setTimeoutFn(() => {
      geniePollTimer = null;
      pollGenieAnswers(mode, seq);
    }, delay);
  }

  function pollGenieAnswers(mode, seq){
    if (genieState !== mode || seq !== geniePollSeq || !isOpen()) return Promise.resolve();
    const revision = ++mode.pollRevision;
    // Timer polls and permission/trust actions share this per-visit queue. A
    // slower response from the same question can never land after a newer one.
    const request = () => {
      if (genieState !== mode || seq !== geniePollSeq || !isOpen()) return null;
      const path = `/api/genies/${encodeURIComponent(mode.name)}/answers?after=${encodeURIComponent(mode.next)}&steps=1`;
      return genieAPI(path, { method: "GET" });
    };
    const previous = mode.pollTail;
    const poll = previous ? Promise.resolve(previous).catch(() => {}).then(request) : Promise.resolve(request());
    const handled = poll.then((data) => {
      if (!data) return;
      if (genieState !== mode || seq !== geniePollSeq) return;
      const terminalError = mode.accepted && data?.terminal_error === "rate_limit" ? data.terminal_error : "";
      if (terminalError) {
        // A terminal API error may be mirrored as an assistant record for
        // history. It is never a successful answer action, even if a stale
        // or repeated poll also includes its text in `answers`.
        mode.answers = mode.answers.filter((answer) => answer.turnEpoch !== mode.askEpoch);
      } else {
        const existing = new Set(mode.answers.map((answer) => `${answer.turnEpoch}:${answer.seq}`));
        for (const answer of Array.isArray(data?.answers) ? data.answers : []) {
          const answerKey = `${mode.askEpoch}:${answer.seq}`;
          if (mode.accepted && !existing.has(answerKey)) mode.answers.push({
            ...answer,
            ownerNodeID: mode.ownerNodeID,
            turnEpoch: mode.askEpoch,
            question: answer.question || mode.pendingQuestion,
          });
        }
      }
      // Older same-question replies may add a late final answer, but they no
      // longer own cursor, permissions, progress, or the input lock once a
      // newer poll has been requested (including after Allow/Trust).
      if (revision !== mode.pollRevision) {
        renderAll();
        return;
      }
      if (Number.isInteger(data?.next)) mode.next = Math.max(mode.next, data.next);
      mode.steps = Number(data?.steps) || 0;
      const earlierSteps = mode.step_list;
      const newSteps = Array.isArray(data?.step_list) ? data.step_list : [];
      mode.step_list = [...new Map([...earlierSteps, ...newSteps].map(step => [step.seq, step])).values()]
        .sort((a, b) => a.seq - b.seq);
      mode.pending_permission = data?.pending_permission || null;
      mode.trust_needed = data?.trust_needed === true;
      if (terminalError) {
        mode.terminalError = terminalError;
        mode.status = `${mode.name}: Claude hit a provider limit. Try again.`;
        mode.statusSource = "terminal";
      }
      const wasBusy = mode.busy;
      mode.busy = data?.busy === true;
      if (wasBusy && !mode.busy && mode.accepted && !terminalError) {
        // A provider can publish another final row shortly after the first
        // one ends the busy period. Keep accepting rows for this question
        // until the user explicitly starts the next question.
        root("searchinput").value = "";
      }
      if (mode.statusSource === "poll") {
        mode.status = "";
        mode.statusSource = "";
      }
      renderAll();
      scheduleGeniePoll(mode, seq, mode.busy ? 450 : 1000);
    }).catch(() => {
      if (genieState !== mode || seq !== geniePollSeq || revision !== mode.pollRevision) return;
      mode.status = "Answers are temporarily unavailable.";
      mode.statusSource = "poll";
      renderAll();
      scheduleGeniePoll(mode, seq, 1200);
    });
    const tail = handled.catch(() => {});
    mode.pollTail = tail;
    return handled.finally(() => { if (mode.pollTail === tail) mode.pollTail = null; });
  }

  async function sendGenieQuestion(){
    const mode = genieState;
    const question = fieldText().trim();
    const context = mode.context ? { ...mode.context } : null;
    const contextPayload = genieAskContext(context);
    const askEpoch = ++mode.askEpoch;
    const seq = ++geniePollSeq;
    if (geniePollTimer) { clearTimeoutFn(geniePollTimer); geniePollTimer = null; }
    mode.preparing = true;
    mode.pendingQuestion = question;
    mode.pendingContext = context;
    mode.question = question;
    mode.accepted = false;
    mode.askDispatched = false;
    mode.steps = 0;
    mode.step_list = [];
    mode.busy = true;
    mode.terminalError = "";
    mode.status = "";
    mode.statusSource = "";
    root("searchinput").value = question;
    renderAll();
    const stillCurrent = () => genieState === mode && mode.askEpoch === askEpoch &&
      !mode.closing && !mode.stopping && isOpen();
    if (!mode.cursorReady && mode.warmPromise) {
      try { await mode.warmPromise; } catch {}
    }
    if (!stillCurrent()) return;
    // Enter now owns this preparation even if it superseded the chip's warm
    // callback. Keep the indicator alive through mode.busy, not warming.
    mode.warming = false;
    renderAll();
    try {
      if (mode.resetRequired || genieResetRequired.has(mode.name.toLowerCase())) {
        try { await genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/reset`, { method: "POST" }); }
        catch (cause) { throw Object.assign(new Error("reset"), { stage: "reset", cause }); }
        if (!stillCurrent()) return;
        mode.resetRequired = false;
        genieResetRequired.delete(mode.name.toLowerCase());
      }
      if (mode.hasAsked) {
        // A visit can outlive eviction after its first turn, so only a new
        // explicit follow-up retouches the MRU owner and primes its log cursor.
        await genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/warm`, { method: "POST" });
        if (!stillCurrent()) return;
        const list = await genieAPI("/api/genies", { method: "GET" });
        if (!stillCurrent()) return;
        const current = (Array.isArray(list?.genies) ? list.genies : [])
          .find(item => item.name.toLowerCase() === mode.name.toLowerCase());
        if (!current) throw new Error("genie_unavailable");
        const ownerNodeID = current?.node_id || "";
        if (ownerNodeID !== mode.ownerNodeID) {
          mode.ownerNodeID = ownerNodeID;
          mode.next = 0;
        }
        mode.genie = current;
        const ready = await primeGenieCursor(mode, seq, { resetTurn: false });
        if (!stillCurrent()) return;
        if (!ready) throw new Error("answers_unavailable");
      } else {
        const list = await genieAPI("/api/genies", { method: "GET" });
        if (!stillCurrent()) return;
        const current = (Array.isArray(list?.genies) ? list.genies : [])
          .find(item => item.name.toLowerCase() === mode.name.toLowerCase());
        if (!current) throw new Error("genie_unavailable");
        const ownerNodeID = current?.node_id || "";
        const ownerChanged = ownerNodeID !== mode.ownerNodeID;
        mode.genie = current;
        if (ownerChanged) {
          mode.ownerNodeID = ownerNodeID;
          mode.next = 0;
          mode.cursorReady = false;
        }
        if (!mode.cursorReady) {
          // Enter may have superseded the chip's initial cursor read while it
          // was in flight. Prime once under this accepted question's epoch.
          const ready = await primeGenieCursor(mode, seq);
          if (!stillCurrent()) return;
          if (!ready) throw new Error("answers_unavailable");
        }
        mode.busy = true;
      }
      mode.preparing = false;
      mode.askDispatched = true;
      mode.askPromise = Promise.resolve(genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/ask`, {
        method: "POST", body: JSON.stringify({ text: question, ...(contextPayload ? { context: contextPayload } : {}) }),
      }));
      await mode.askPromise;
      if (!stillCurrent()) return;
      mode.accepted = true;
      mode.hasAsked = true;
      pollGenieAnswers(mode, seq);
    } catch (err) {
      if (!stillCurrent()) return;
      mode.preparing = false;
      mode.warming = false;
      mode.busy = false;
      const reason = parseGenieReason(err);
      if (err?.message === "answers_unavailable") {
        mode.cursorReady = false;
        mode.status = `${mode.name}: Answers are temporarily unavailable. Try again.`;
      }
      else if (err?.stage === "reset") {
        mode.resetRequired = true;
        genieResetRequired.add(mode.name.toLowerCase());
        mode.status = `Could not reset ${mode.name}. Try again.`;
      }
      else if (err?.message === "genie_unavailable") mode.status = `${mode.name} is unavailable. Try again.`;
      else if (reason === "trust_needed") { mode.trust_needed = true; mode.status = `Claude needs workspace trust for ${mode.name}.`; }
      else if (reason === "not_ready") {
        mode.status = `${mode.name} is starting…`;
        warmGenie(mode, { keepStatus: true });
        return;
      }
      else if (err?.status === 409) mode.status = `${mode.name} is still answering.`;
      else mode.status = `Could not ask ${mode.name}. Try again.`;
      renderAll();
    }
  }

  function parseGenieReason(err){
    try { return JSON.parse(err?.message || "{}").reason || ""; } catch { return ""; }
  }

  async function endGenieSession(mode){
    ++geniePollSeq;
    if (geniePollTimer) { clearTimeoutFn(geniePollTimer); geniePollTimer = null; }
    if (mode.warmPromise) await mode.warmPromise.catch(() => {});
    if (mode.askPromise) await mode.askPromise.catch(() => {});
    mode.warming = false;
    let current = await currentGenieDefinition(mode);
    if (!current) {
      // DELETE already stopped the owned session before removing the stable
      // definition. Its absence is the only name-independent proof of stop.
      mode.busy = false;
      mode.askDispatched = false;
      mode.terminalError = "";
      mode.resetRequired = false;
      genieResetRequired.delete(mode.name.toLowerCase());
      return;
    }
    mode.genie = current;
    mode.name = current.name;
    if (mode.busy && (!mode.preparing || mode.askDispatched)) {
      try { await genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/stop`, { method: "POST" }); }
      catch (cause) {
        if (await currentGenieDefinition(mode) === null) {
          mode.busy = false;
          mode.askDispatched = false;
          return;
        }
        throw Object.assign(new Error("stop"), { stage: "stop", cause });
      }
      mode.busy = false;
      mode.askDispatched = false;
    }
    try { await genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/reset`, { method: "POST" }); }
    catch (cause) {
      if (await currentGenieDefinition(mode) === null) {
        mode.resetRequired = false;
        genieResetRequired.delete(mode.name.toLowerCase());
        return;
      }
      mode.resetRequired = true;
      genieResetRequired.add(mode.name.toLowerCase());
      throw Object.assign(new Error("reset"), { stage: "reset", cause });
    }
    mode.resetRequired = false;
    mode.askDispatched = false;
    genieResetRequired.delete(mode.name.toLowerCase());
  }

  async function currentGenieDefinition(mode){
    let data;
    try { data = await genieAPI("/api/genies", { method: "GET" }); }
    catch (cause) { throw Object.assign(new Error("lookup"), { stage: "lookup", cause }); }
    const list = Array.isArray(data?.genies) ? data.genies : null;
    if (!list) throw Object.assign(new Error("lookup"), { stage: "lookup" });
    if (mode.genie?.id) return list.find(item => item?.id === mode.genie.id) || null;
    return list.find(item => item?.name?.toLowerCase() === mode.name.toLowerCase()) || null;
  }

  async function stopGenieAndClose(){
    const mode = genieState;
    if (!mode || mode.stopping) return;
    close(true);
  }

  function removeGenieChip(){
    if (!genieState) return;
    const mode = genieState;
    const question = mode.question || "";
    if (mode.stopping || mode.closing) return;
    mode.stopping = true;
    endGenieSession(mode).then(() => {
      genieState = null;
      clearGenieProgress();
      mode.stopping = false;
      root("searchpanel").dataset.mode = "";
      const input = root("searchinput");
      input.disabled = false;
      input.value = question;
      fieldEdited(question.length, true);
    }).catch(err => {
      mode.stopping = false;
      mode.status = err?.stage === "stop" ? `Could not stop ${mode.name}. Try again.`
        : err?.stage === "lookup" ? `Could not check ${mode.name}. Try again.`
          : `Could not reset ${mode.name}. Try again.`;
      mode.statusSource = "action";
      renderAll();
    });
  }

  function copyGenieAnswer(forceCopy = false){
    const rows = genieRows();
    const selected = fnav.zone === nav.ZONE_LIST ? rows[fnav.selected] : null;
    const answer = selected?.kind === "answer" ? selected.answer : [...genieState.answers].at(-1);
    if (!forceCopy && answer && (genieState.context?.kind === "selection" || genieState.context?.kind === "section") &&
        genieState.context.noteId && genieState.context.sectionId)
      return replaceNoteContext(genieState.context, answer.text);
    if (typeof d.copyText !== "function" || !answer) return;
    const result = d.copyText(answer.text);
    const confirm = () => d.toast("Copied.");
    const refuse = () => d.toast("Could not copy.");
    if (result && typeof result.then === "function") result.then(confirm, refuse);
    else confirm();
  }

  async function replaceNoteContext(context, answer){
    const mode = genieState;
    const originalBody = String(context.originalBody || "");
    const start = context.kind === "selection" ? Number(context.start) : 0;
    const end = context.kind === "selection" ? Number(context.end) : originalBody.length;
    const nextBody = originalBody.slice(0, start) + String(answer || "") + originalBody.slice(end);
    try {
      const expectedHash = await digestText(originalBody);
      if (genieState !== mode) return;
      const snapshotNodeID = mode.genie.node_id;
      if (!snapshotNodeID) { if (typeof d.toast === "function") d.toast("Could not replace the note."); return; }
      await d.replaceNoteContext(context.noteId, context.sectionId, nextBody, expectedHash, snapshotNodeID);
      contextUndo = { ...context, originalBody: nextBody, undoBody: originalBody, kind: "section" };
      if (contextUndoTimer) clearTimeoutFn(contextUndoTimer);
      contextUndoTimer = setTimeoutFn(() => { contextUndo = null; contextUndoTimer = null; }, 3000);
      if (typeof d.toast === "function") d.toast("Replaced · ", { label: "Undo", onClick: undoNoteContext });
    } catch (err) {
      if (genieState !== mode) return;
      if (err?.status === 409) {
        mode.status = "The note changed — copy instead";
        mode.statusSource = "action";
        renderAll();
      } else if (typeof d.toast === "function") d.toast("Could not replace the note.");
    }
  }

  async function undoNoteContext(){
    const undo = contextUndo;
    if (!undo) return;
    contextUndo = null;
    if (contextUndoTimer) { clearTimeoutFn(contextUndoTimer); contextUndoTimer = null; }
    try {
      const expectedHash = await digestText(undo.originalBody);
      await d.replaceNoteContext(undo.noteId, undo.sectionId, undo.undoBody, expectedHash);
      if (typeof d.toast === "function") d.toast("Replacement undone.");
    } catch (err) {
      if (err?.status === 409 && typeof d.toast === "function") d.toast("The note changed — copy instead");
      else if (typeof d.toast === "function") d.toast("Could not undo the replacement.");
    }
  }

  async function digestText(text){
    const subtle = globalThis.crypto?.subtle;
    if (!subtle || typeof TextEncoder !== "function") throw new Error("SHA-256 unavailable");
    return sha256Hex(new TextEncoder().encode(text), subtle);
  }

  async function decideGeniePermission(allow){
    const mode = genieState;
    const permission = mode?.pending_permission;
    if (!permission || !mode.genie?.node_id) return;
    const options = Array.isArray(permission.options) ? permission.options : [];
    const wanted = allow ? ["allow", "allow_always"] : ["reject", "reject_always"];
    const option = options.find((item) => wanted.includes(item.kind));
    if (!option) { mode.status = "Permission choice unavailable."; renderAll(); return; }
    try {
      await genieAPI(`/api/nodes/${encodeURIComponent(mode.genie.node_id)}/key`, {
        method: "POST", body: JSON.stringify({ key: option.key, request_id: permission.request_id }),
      });
      mode.pending_permission = null;
      mode.status = "";
      pollGenieAnswers(mode, geniePollSeq);
    } catch {
      mode.status = "Permission could not be answered.";
      renderAll();
    }
  }

  async function trustGenie(){
    const mode = genieState;
    if (!mode.trust_needed) return;
    try {
      await genieAPI(`/api/genies/${encodeURIComponent(mode.name)}/trust`, { method: "POST" });
      mode.trust_needed = false;
      mode.status = "";
      pollGenieAnswers(mode, geniePollSeq);
    } catch {
      mode.status = "Trust could not be confirmed.";
      renderAll();
    }
  }

  function performGenieAction(action){
    if (action === "ask") return sendGenieQuestion();
    if (action === "copy") return copyGenieAnswer();
    if (action === "allow") return decideGeniePermission(true);
    if (action === "deny") return decideGeniePermission(false);
    if (action === "trust") return trustGenie();
    if (action === "stop-close") return stopGenieAndClose();
    if (action === "close") return close(true);
  }

  function genieActionState(){
    return { zone: fnav.zone, selected: fnav.selected, rows: genieRows(), busy: !!genieState?.busy,
      question: fieldText(), composing: fnav.composing };
  }

  function genieArrowKey(e){
    const ev = { key: e.key, isComposing: !!e.isComposing, ctrlKey: !!e.ctrlKey, metaKey: !!e.metaKey,
      altKey: !!e.altKey, shiftKey: !!e.shiftKey };
    const res = nav.onKey(fnav, ev);
    fnav = res.state;
    e.preventDefault();
    renderAll();
    focusZone();
  }

  function searchBlank(){
    invalidateGenieFeedRender();
    const feed = root("searchfeed");
    if (feed) feed.innerHTML = searchBlankHTML(storage, esc);
  }

  function renderSearchFeed(resp){
    invalidateGenieFeedRender();
    const feed = root("searchfeed");
    if (!feed) return;
    feed.innerHTML = searchFeedHTML(resp, htmlDeps());
  }

  /* selectionOf is the caret of the element Find was opened from, so the composer keeps
     its caret through a visit of Find (G10F-F5): a text field's selection, or a
     contenteditable composer's text offsets (G10F3-F5b); null for anything else. */
  function selectionOf(target){
    if (!target) return null;
    if (typeof target.selectionStart === "number") return { start: target.selectionStart, end: target.selectionEnd };
    if (target.isContentEditable === true) return captureEditableCaret(target, docOf(target));
    return null;
  }
  function docOf(el){ return el.ownerDocument || doc; }
  /* restoreSelection puts a caret saved by selectionOf back on the element that was focused. */
  function restoreSelection(target, sel){
    if (sel.editable) return restoreEditableCaret(target, docOf(target), sel);
    if (typeof target.setSelectionRange === "function") target.setSelectionRange(sel.start, sel.end);
  }

  function focusInput(){
    const input = root("searchinput");
    if (input && typeof input.focus === "function") input.focus();
  }

  function firstPrefixControl(){
    const tokens = root("searchtokens");
    return tokens && typeof tokens.querySelector === "function" ? tokens.querySelector("button") : null;
  }

  /* opts.nopop opens the overlay without its entry animations. The chat preview
     is drawn in this panel's own geometry, so returning from it reveals a
     surface that never moved: replaying searchpop would re-pop a stationary
     panel, and replaying searchfade would fade the backdrop blur up from
     transparent while the preview's identical scrim vanishes in the same frame
     — together they read as the whole overlay blinking out and back.

     The flag is applied on every open, while the overlay is still hidden, and
     that timing is the point. Clearing the class on a live, on-screen overlay
     would give the element a brand-new animation and play the very pop this
     suppressed, one frame late. */
  function open(opts){
    if (isOpen()){ focusInput(); return; }
    searchReturnFocus = activeEl();
    searchReturnSel = selectionOf(searchReturnFocus);
    const capturedContext = typeof d.captureContext === "function" ? d.captureContext() : null;
    const plan = findCapturePlan(capturedContext);
    const quiet = !!(opts && opts.nopop);
    for (const name of ["searchpanel", "searchscrim"]){
      const el = root(name);
      if (el && el.classList) el.classList.toggle("nopop", quiet);
    }
    const ov = root("searchoverlay");
    if (ov) ov.hidden = false;
    fetchGenies();
    /* The focus starts in the field. A visit that was left comes back as it was (U-7);
       any other open is a new visit with its own frozen origin. */
    const visit = fnav.returnTo;
    const freshSelection = plan.fresh;
    fnav = { ...fnav, zone: nav.ZONE_FIELD, chooser: null };
    syncWide();
    if (visit && !freshSelection) restoreVisit(visit);
    else {
      /* a new visit: its origin is frozen now (a dismissed visit already left the field empty) */
      if (freshSelection) {
        fnav = { ...nav.reRows(fnav, []).state, returnTo: null, chooser: null };
        chips = []; localTokens = []; model = null; flat = [];
      }
      origin = typeof d.origin === "function" ? d.origin() : null;
      visitNow = now();
      contextState = plan.context ? captureGenieContext(plan.context) : null;
      contextSeed = plainSearchSeed(contextState);
      const input = root("searchinput");
      if (typeof plan.fieldText === "string") input.value = plan.fieldText;
      else if (plan.context) input.value = "";
      const val = composed();
      if (freshSelection && val) { renderAll(); runFind(val, false); }
      else if (normalizeSearchQuery(val).length < SEARCH_MIN && !bareCategory(val)) {
        searchBlank();
        renderAll();
      } else runFind(val, !!bareCategory(val));
    }
    rAF(() => focusZone());
  }

  /* clearField empties Find for its next visit: the field, its chips and the answer on
     screen. Nothing of an ended visit is asked again (U-7). */
  function clearField(){
    if (genieState) {
      ++geniePollSeq;
      if (geniePollTimer) { clearTimeoutFn(geniePollTimer); geniePollTimer = null; }
    }
    clearGenieProgress();
    genieState = null;
    contextState = null;
    contextSeed = "";
    geniesLoaded = false;
    pin = null;
    chips = [];
    localTokens = [];
    root("searchinput").value = "";
    recentAt = -1;
    model = null;
    flat = [];
    fnav = { ...nav.reRows(fnav, []).state, query: "", chooser: null };
    searchBlank();
  }

  /* restoreVisit brings a left visit back: its frozen origin, its query text and chips,
     and its selected row and scroll, which apply to the first answer of that query. */
  function restoreVisit(visit){
    origin = visit.origin;
    chips = visit.chips.slice();
    contextState = visit.context || null;
    const input = root("searchinput");
    input.value = visit.text;
    setCaretEnd(input);
    const q = composed();
    localTokens = lexFind(q, { hasOrigin: !!origin }).tokens;
    renderField(q);
    runFind(q, !!bareCategory(q), visit);
    /* a visit that was in the list comes back in the list, on its row (a preview is
       not restored: it is one step further in) */
    fnav = { ...fnav, zone: visit.zone === nav.ZONE_FIELD ? nav.ZONE_FIELD : nav.ZONE_LIST };
    renderAll();
  }

  /* leaveVisit freezes what the visit started from, as it is when Find is left: the
     origin, the field's text and chips, the selection and the list's scroll (px). */
  function leaveVisit(){
    fnav = { ...fnav, scroll: root("searchfeed").scrollTop || 0 };
    return addContextToVisit({ ...nav.captureVisit(fnav, { origin }), text: fieldText(), chips: chips.slice() }, contextState);
  }

  /* close leaves Find. Leaving for a jump or a preview keeps the visit, so ‹ Search,
     ⌘K and the magnifier reopen it as it was. A dismissal (Esc, ✕, the scrim) ends the
     visit. Either way an answer or a window still in flight is abandoned, so it cannot
     land in a later visit (E66). */
  function close(dismissal){
    if (!isOpen()) return;
    if (genieState) {
      const mode = genieState;
      if (mode.closing || mode.stopping) return;
      mode.closing = true;
      ++geniePollSeq;
      if (geniePollTimer) { clearTimeoutFn(geniePollTimer); geniePollTimer = null; }
      endGenieSession(mode).then(() => {
        mode.closing = false;
        finishClose(dismissal);
      }).catch(err => {
        mode.closing = false;
        mode.status = err?.stage === "stop" ? `Could not stop ${mode.name}. Try again.`
          : err?.stage === "lookup" ? `Could not check ${mode.name}. Try again.`
            : `Could not reset ${mode.name}. Try again.`;
        mode.statusSource = "action";
        if (err?.stage === "reset") {
          mode.resetRequired = true;
          genieResetRequired.add(mode.name.toLowerCase());
        }
        renderAll();
      });
      return;
    }
    finishClose(dismissal);
  }

  function finishClose(dismissal){
    fnav = { ...fnav, returnTo: dismissal === true ? null : leaveVisit() };
    if (dismissal === true) clearField();
    searchSeq++;
    if (searchAbort){ searchAbort.abort(); searchAbort = null; }
    pvSeq++;
    if (pvAbort){ pvAbort.abort(); pvAbort = null; }
    const ov = root("searchoverlay");
    if (ov) ov.hidden = true;
    const back = searchReturnFocus;
    const sel = searchReturnSel;
    searchReturnFocus = null;
    searchReturnSel = null;
    if (back && docContains(back) && typeof back.focus === "function"){
      back.focus();
      if (sel) restoreSelection(back, sel);
    } else {
      const btn = root("searchbtn");
      if (btn && typeof btn.focus === "function") btn.focus();
    }
  }

  /* ---- the request ---- */

  function urlFor(q){
    const o = origin ? (origin.uid || origin.node) : "";
    const chat = pin && pin.q === q ? pin.chat : "";
    return "/api/search?q=" + encodeURIComponent(q) +
      (o ? "&origin=" + encodeURIComponent(o) : "") +
      (chat ? "&chat=" + encodeURIComponent(chat) : "") +
      "&tz=" + encodeURIComponent(zoneName) +
      "&now=" + encodeURIComponent(new Date(visitNow).toISOString());
  }

  function unavailable(){
    invalidateGenieFeedRender();
    const feed = root("searchfeed");
    if (feed) feed.innerHTML = `<div class="empty">Search is unavailable right now.</div>`;
  }

  /* runFind asks the query. A restored visit (visit) passes its selected row and scroll,
     which the first answer of this query applies; any other query clears them. */
  /* queryKey is the query text as it is asked and as a pin records it */
  function queryKey(raw){
    return String(raw).trim().slice(0, MAX_INPUT);
  }

  async function runFind(raw, isBare, visit = null){
    const q = queryKey(raw);
    command = newCommand(q);
    if (command) return showCommand();
    if (!isBare && normalizeSearchQuery(q).length < SEARCH_MIN){
      searchSeq++;
      if (searchAbort){ searchAbort.abort(); searchAbort = null; }
      model = null;
      flat = [];
      fnav = nav.reRows(fnav, []).state;
      searchBlank();
      renderAll();
      return;
    }
    const seq = ++searchSeq;
    if (searchAbort) searchAbort.abort();
    if (!AbortCtrl || !fetchFn){ unavailable(); return; }
    searchAbort = new AbortCtrl();
    sent = q;
    bare = !!isBare;
    fnav = { ...nav.startQuery(fnav, q).state,
      wantSelected: visit ? visit.selected : null, wantScroll: visit ? visit.scroll : null };
    try {
      const r = await fetchFn(urlFor(q), { signal: searchAbort.signal });
      if (!r.ok) throw new Error("search " + r.status);
      const resp = await r.json();
      if (seq !== searchSeq) return;
      applyFirstPage(resp);
    } catch (err) {
      if (err && err.name === "AbortError") return;
      if (seq === searchSeq) unavailable();
    }
  }

  /* applyFirstPage shows an answer to the query on screen. An answer without a
     find object comes from an older server: its groups render through the legacy
     renderer, and nothing else changes (R-updown). */
  function applyFirstPage(resp){
    if (!resp || !resp.find){
      model = null;
      flat = [];
      fnav = nav.reRows(fnav, []).state;
      renderSearchFeed(resp || {});
      renderAll();
      return;
    }
    const m = normalizeFindAnswer(resp.find);
    m.q = sent;
    const res = nav.answer(fnav, { req: fnav.pending, gen: m.generation, status: m.status,
      kinds: flatOf(m).map((r) => r.kind), next: m.next });
    fnav = res.state;
    model = m;
    flat = flatOf(m);
    if (m.status !== "results_changed") fnav = { ...fnav, cursor: cursorOf(m) };
    renderAll();
    const feed = root("searchfeed");
    if (feed) feed.scrollTop = fnav.scroll;
    if (fnav.zone === nav.ZONE_LIST) focusZone();
    applyEffects(res.effects);
  }

  /* cursorOf is the cursor the list pages next: the answer's own, else the last
     section that has more. The list grows at its bottom, so Other chats (after This
     chat) takes the next page once it has more (G10F-F3). */
  function cursorOf(m){
    if (m.next) return m.next;
    const withMore = m.sections.filter((s) => s.next);
    const last = withMore[withMore.length - 1];
    return last ? last.next : "";
  }

  /* onFeedScroll asks for the next page once the scroll is near the end of the
     results, as the selection does near the end of the list (G10F-F3). */
  function onFeedScroll(){
    const feed = root("searchfeed");
    if (feed.scrollHeight - feed.scrollTop - feed.clientHeight > FEED_PREFETCH_PX) return;
    const res = nav.fetchPage(fnav);
    fnav = res.state;
    applyEffects(res.effects);
  }

  /* pageReply merges one page into the answer. A page names its section by its
     cursor (gen.section.offset.hash, epoch last); a flat page extends the flat
     list. A snapshot that is gone keeps the rows already shown and appends only
     rows the fresh generation has not shown yet. A page that appends nothing
     and still has a cursor is followed, the same way, up to FIND_RESUME_PAGES. */
  const FIND_RESUME_PAGES = 8;
  async function pageReply(ef, resp){
    const st = nav.settle(fnav, ef.req);
    if (st.stale || ef.qreq !== fnav.qreq || !model) return;
    fnav = st.state;
    if (!resp || !resp.find) return;
    const page = normalizeFindAnswer(resp.find);
    const feed = root("searchfeed");
    const key = flat[fnav.selected] ? findRowKey(flat[fnav.selected]) : "";
    const name = ef.cursor.split(".")[1];
    if (page.status === "results_changed"){
      await resumeVisit(searchSeq, name, feed.scrollTop, key);
      return;
    }
    await resumeVisit(searchSeq, name, feed.scrollTop, key, page);
  }

  /* resumeVisit keeps the rows this visit already shows and appends rows the
     page has not shown yet. firstPage is a Show more reply already in hand;
     without it the current generation is asked from the start. A page that
     adds nothing is followed while it has a cursor, up to FIND_RESUME_PAGES,
     so a restart between Show more clicks still reaches a row that is not on
     screen. The same loop serves both. A newer query supersedes it. The
     selected row stays the row it was, by findRowKey. */
  async function resumeVisit(seq, sectionName, scroll, selectedKey, firstPage) {
    let cursor = "";
    let nextModel = model;
    let page = firstPage || null;
    for (let step = 0; step < FIND_RESUME_PAGES; step++) {
      if (!page) {
        const url = cursor ? urlFor(sent) + "&cursor=" + encodeURIComponent(cursor) : urlFor(sent);
        const r = await fetchFn(url, {});
        const resp = await r.json();
        if (seq !== searchSeq) return;
        if (!resp || !resp.find) return;
        page = normalizeFindAnswer(resp.find);
        if (page.status === "results_changed") return;
      }
      const merged = mergeFindAnswer(nextModel, page, sectionName);
      nextModel = merged.model;
      if (merged.added > 0 || !merged.cursor) break;
      cursor = merged.cursor;
      page = null;
    }
    model = nextModel;
    flat = flatOf(model);
    fnav = nav.reRows(fnav, flat.map((r) => r.kind)).state;
    fnav = { ...fnav, cursor: cursorOf(model), selected: findSelectedIndex(flat, selectedKey, fnav.selected) };
    renderAll();
    root("searchfeed").scrollTop = scroll;
  }

  async function requestPage(ef){
    try {
      const r = await fetchFn(urlFor(sent) + "&cursor=" + encodeURIComponent(ef.cursor), {});
      const resp = await r.json();
      await pageReply(ef, resp);
    } catch (_err) {
      fnav = nav.settle(fnav, ef.req).state;
    }
  }

  /* ---- the field ---- */

  function caretOf(input){
    return typeof input.selectionStart === "number" ? input.selectionStart : input.value.length;
  }

  function setCaretAt(input, at){
    if (typeof input.setSelectionRange === "function") input.setSelectionRange(at, at);
    else input.selectionStart = at;
  }

  function setCaretEnd(input){
    setCaretAt(input, input.value.length);
  }

  /* composed is the whole query text: the chips in order, then what the field
     holds. The server reads this; the field shows only the second part (G7-2). */
  function composed(){
    const typed = [...chips, fieldText()].map((s) => s.trim()).filter((s) => s !== "").join(" ");
    return typed || (contextState ? contextSeed : "");
  }

  /* fieldEdited reads what the field now says: the lexer's tokens, the chooser,
     the category icon, and the request. A bare category asks at once; typed text
     waits the debounce. */
  function fieldEdited(caret, immediate, opts = {}){
    const input = root("searchinput");
    if (genieState) {
      genieState.question = fieldText();
      genieState.status = "";
      fnav = { ...fnav, zone: nav.ZONE_FIELD };
      renderAll();
      return;
    }
    if (geniesLoaded) {
      const parsed = parseGenieCommand(fieldText(), genies);
      if (parsed && enterGenie(parsed)) return;
    }
    if (input && !opts.keepOpen){
      const cut = closeTokens(input.value, caret, !!opts.closeAll);
      if (cut.closed.length){
        chips.push(...cut.closed);
        input.value = cut.text;
        setCaretAt(input, cut.caret);
        caret = cut.caret;
      }
    }
    const q = composed();
    typedFrame = null;
    localTokens = lexFind(q, { hasOrigin: !!origin }).tokens;
    chooserAt(fieldText(), caret, !!opts.closeChooser);
    renderField(q);
    renderAll();
    if (!q.trim()){ runFind("", false); return; }
    const isBare = bareCategory(q);
    if (immediate || isBare){ runFind(q, isBare); return; }
    sendTyped();
  }

  /* sendTyped sends a typed query in the next animation frame (F11): the keystrokes of one frame
     make one request, for the text as it is then, and each send aborts the one before it (runFind).
     A keystroke that is not typed, or a close, drops the frame's send (typedFrame). */
  function sendTyped(){
    const token = {};
    typedFrame = token;
    rAF(() => {
      if (typedFrame !== token) return;
      typedFrame = null;
      runFind(composed(), false);
    });
  }

  /* chooserAt opens the suggestions for the caret's key. A value typed out exactly as
     the one suggestion has nothing left to choose: the chooser closes, the value stays
     as typed until a space or a paste closes it (G7-14), and ↓ enters the results (G10F-F6). */
  function chooserAt(q, caret, closed){
    const ctx = closed ? null : chooserContext(q, caret);
    const spelled = closed ? null : exactChoice(q, caret, { hasOrigin: !!origin, chats: chatList() });
    /* a key with nothing to choose (files:) opens no chooser: its arrows and Enter go to the list (DP-3) */
    const values = ctx && !spelled
      ? chooserOptions(ctx.key, { filter: ctx.partial, hasOrigin: !!origin, chats: chatList() }) : [];
    fnav = { ...fnav, chooser: values.length ? { key: ctx.key, at: ctx.at, index: 0, values } : null };
  }

  function renderField(q){
    const cat = root("searchcat");
    if (cat) cat.innerHTML = findIconSVG(categoryOf(q));
  }

  /* commitChoice writes a chosen value over the partial key; the finished token
     becomes a chip, and the query is asked at once. */
  function commitChoice(key, value){
    pin = null;
    const input = root("searchinput");
    input.value = chooserReplace(input.value, caretOf(input), key, value);
    fnav = { ...fnav, chooser: null };
    setCaretEnd(input);
    fieldEdited(input.value.length, true, { closeChooser: true, closeAll: true });
  }

  /* removeChip takes one chip out of the query, the rest kept, and asks again. */
  function removeChip(i){
    if (!(i >= 0 && i < chips.length)) return;
    pin = null;
    chips.splice(i, 1);
    fieldEdited(caretOf(root("searchinput")), true);
  }

  /* restoreChip puts a chip's raw text back into the field for editing, before
     what the field holds, with the caret at the end of the restored text (G7-2). */
  function restoreChip(i){
    if (!(i >= 0 && i < chips.length)) return;
    pin = null;
    const raw = chips.splice(i, 1)[0];
    const input = root("searchinput");
    input.value = input.value.trim() ? raw + " " + input.value : raw;
    setCaretAt(input, raw.length);
    fieldEdited(raw.length, true, { keepOpen: true });
  }

  /* ---- the list, the preview, the focus ---- */

  /* renderTokens shows the chips: the first tokens of the query, which are the
     closed ones (the field's own open token is not a chip). */
  function renderTokens(){
    const el = root("searchtokens");
    if (!el) return;
    if (genieState) {
      const html = `<button type="button" class="geniechip" data-genie-remove aria-label="Remove ${esc(genieState.name)} Genie">${esc(genieState.name)}:<span aria-hidden="true"> ×</span></button>`;
      if (tokenRenderedHTML !== html) el.innerHTML = html;
      tokenRenderedHTML = html;
      return;
    }
    const q = composed();
    const current = model && model.q === q ? model.tokens : null;
    const html = findTokensHTML(mergeFindTokens(localTokens, current).slice(0, chips.length), { zone: zoneName, esc });
    if (tokenRenderedHTML !== html) el.innerHTML = html;
    tokenRenderedHTML = html;
  }

  function renderContext(){
    const el = root("searchcontext");
    if (!el) return;
    let html = "";
    if (contextState){
      const src = contextState.label;
      const expandable = contextState.kind === "selection" || contextState.selected === true;
      const snapshot = String(contextState.snapshotText ?? contextState.text ?? "");
      const chars = Array.from(snapshot);
      const preview = expandable
        ? chars.slice(0, 40).join("") + (chars.length > 40 ? "…" : "")
        : contextState.displayLabel;
      const cutNotice = contextState.clipped ? `<span class="geniecontextcut">Cut · 8,000</span>` : "";
      const disabled = genieState?.busy ? " disabled" : "";
      const body = expandable
        ? `<button type="button" class="geniecontext-expand" data-context-expand aria-label="Paste context: ${esc(src)}" aria-description="${esc(src)}" title="${esc(src)}"${disabled}><span class="geniecontext-preview">${esc(preview)}</span>${cutNotice}</button>`
        : `<span class="geniecontext-static" title="${esc(src)}"><span class="geniecontext-preview">${esc(preview)}</span>${cutNotice}</span>`;
      html = `<span class="findtoken geniecontext">${body}<button type="button" class="findtokenx" data-context-remove aria-label="Remove context ${esc(src)}">&times;</button></span>`;
    }
    if (contextRenderedHTML !== html) el.innerHTML = html;
    contextRenderedHTML = html;
  }

  function renderChooser(){
    const el = root("searchchooser");
    if (el) el.innerHTML = findChooserHTML(fnav.chooser, { esc });
  }

  /* appleKeys: the shell names the platform (F13); without it the Apple labels stand. */
  function appleKeys(){ return typeof d.isApple === "function" ? !!d.isApple() : true; }

  /* loadPreview prepares the preview of the previewed row. A note or a bookmark first
     asks the shell whether it is still there (G9); a message or a bookmark then gets
     its turn window from GET /api/preview (G8 f). A new row supersedes the request in
     flight: its answer is ignored, whenever it arrives (E66). Nothing is stored (R-cache). */
  /* appleKeys: the shell names the platform (F13); without it the Apple labels stand. */
  function appleKeys(){ return typeof d.isApple === "function" ? !!d.isApple() : true; }

  function loadPreview(row){
    const t = findTarget(row);
    /* a bookmark's window is its source chat's, addressed by the source uid (as findJump) */
    const uid = row.kind === "bookmark" && t.sourceUid ? t.sourceUid : t.uid;
    /* a People chat has no local turn window: its text is the row's excerpt (G13c S6) */
    const local = !!uid && !uid.startsWith("team:");
    const windowed = (row.kind === "message" || row.kind === "bookmark") && local;
    const checked = row.kind === "note" || row.kind === "bookmark";
    const key = windowed || checked ? row.id : "";
    if (key === pvKey) return;
    pvKey = key;
    pvWin = null;
    pvOpen = new Set();
    pvSeq++;
    if (pvAbort){ pvAbort.abort(); pvAbort = null; }
    if (!key) return;
    const seq = pvSeq;
    const ctl = new AbortCtrl();
    pvAbort = ctl;
    const done = (win) => {
      if (seq !== pvSeq) return;
      pvWin = win;
      pvAbort = null;
      renderPreview();
    };
    const show = (gone) => {
      if (seq !== pvSeq) return;
      if (gone) return done({ error: gone });
      if (!windowed) return done({});
      return fetchFn(previewURL(uid, t, true), { signal: ctl.signal }).then(async (r) => {
        if (r.status === 410) return done({ error: "This chat was deleted." });
        if (!r.ok) return done({ error: "This chat could not be loaded." });
        return done(await r.json());
      }, () => done({ error: "This chat could not be loaded." }));
    };
    /* only a note or a bookmark is asked of the shell (G10F-F1) */
    if (checked) checkGone(t, show);
    else show("");
  }

  /* toggleTurn expands or clamps one neighbour turn of the pane in place (G9). */
  function toggleTurn(i){
    if (pvOpen.has(i)) pvOpen.delete(i);
    else pvOpen.add(i);
    renderPreview();
  }

  /* loadFileText reads the first bytes of the previewed text file (F8) from its asset route,
     once per row, and holds them in memory for the visit only (R-cache). A new row
     supersedes the read; a read that is superseded writes nothing. */
  function loadFileText(row){
    const want = !!row && row.kind === "file" && !!row.file && row.file.availability === "present" &&
      isTextName(row.title || "");
    const key = want ? row.id : "";
    if (key === ftKey) return;
    /* the bytes come through the asset transport (DP-4): until its URL is there, sourceOf asks for
       them and Find draws again, so this read starts then */
    const url = want ? sourceOf(assetPath(row)) : "";
    if (want && !url) return;
    ftKey = key;
    ftState = null;
    if (ftAbort){ ftAbort.abort(); ftAbort = null; }
    if (!key) return;
    const ctl = new AbortCtrl();
    ftAbort = ctl;
    const finish = (state) => {
      if (key !== ftKey) return;
      ftState = state;
      ftAbort = null;
      renderPreview();
    };
    if (d.readText) {
      Promise.resolve(d.readText(assetPath(row), FILE_PREVIEW_BYTES)).then((raw) => (raw === null
        ? finish({ status: "failed" }) : finish(textPreviewState(raw))), () => finish({ status: "failed" }));
      return;
    }
    readURL(url, { signal: ctl.signal, headers: { Range: "bytes=0-" + (FILE_PREVIEW_BYTES - 1) } }).then(async (r) => {
      if (!r.ok) return finish({ status: "failed" });
      return finish(textPreviewState(await r.text()));
    }).catch(() => finish({ status: "failed" }));
  }

  function renderPreview(){
    const el = root("searchpreview");
    if (!el) return;
    const row = fnav.zone === nav.ZONE_PREVIEW ? flat[fnav.selected] : null;
    el.hidden = !row;
    if (row) loadPreview(row);
    loadFileText(row);
    el.innerHTML = row ? findPreviewHTML(row, { esc, win: pvKey === row.id ? pvWin : null, expanded: pvOpen,
      file: ftKey === row.id ? ftState : null, assetHref: sourceOf, apple: appleKeys() }) : "";
    followAnchor(el, row);
    /* the zone holds the focus while Find is open (G10F5): the pane was hidden when the zone
       changed, so that focus did not land, and a re-render drops a focused row or pane control to
       the body. Focus still inside Find is left where it is; a closed Find takes none. */
    if (row && isOpen() && !within(root("searchoverlay"), activeEl())) focusZone();
  }

  /* followAnchor sets where the pane shows: a row starts at its top, and a window that
     arrives brings its matched turn into view (G9, G8-3). A re-render of the same
     window keeps the reader's own scroll. */
  function followAnchor(el, row){
    const id = row ? row.id : "";
    if (id !== pvShown){ pvShown = id; el.scrollTop = 0; }
    if (!row || !pvWin || pvWin === pvAnchored) return;
    pvAnchored = pvWin;
    let a = null;
    if (el.querySelector) a = el.querySelector(".findpreviewturn.anchor");
    if (a) el.scrollTop = nav.anchorScrollTop({ top: a.offsetTop, height: a.offsetHeight, view: el.clientHeight, current: el.scrollTop });
  }

  /* renderGhost shows the ghost text of the key being typed after the caret (U-10): the
     field's own text, hidden, then the rest of the key, which a tap accepts. Nothing with the
     caret away from the end, during composition, or outside the field. */
  function renderGhost(){
    const g = root("searchghost");
    if (!g) return;
    const input = root("searchinput");
    const text = fieldText();
    const comp = fnav.zone === nav.ZONE_FIELD && caretOf(input) === text.length
      ? (keyCompletion(text, { composing: fnav.composing }) || genieNameCompletion(text, genies)) : null;
    g.innerHTML = comp ? `<span class="findghosttyped">${esc(text)}</span><span class="findghosttail">${esc(comp.ghost)}</span>` : "";
    g.hidden = !comp;
    /* laid over the input's own text: the input's place in its field and its typography (DP-2) */
    if (comp && input.offsetLeft !== undefined){
      Object.assign(g.style, ghostTypography(computedOf(input)));
      g.style.left = input.offsetLeft + "px";
      g.style.top = input.offsetTop + "px";
      g.style.height = input.offsetHeight + "px";
    }
  }

  /* acceptGhost completes the key being typed: the field now holds the whole key, as if it had
     been typed, so a bare key lists at once (U-10). */
  function acceptGhost(){
    const input = root("searchinput");
    const text = fieldText();
    const comp = keyCompletion(text) || genieNameCompletion(text, genies);
    if (!comp) return;
    input.value = fieldText() + comp.ghost;
    setCaretEnd(input);
    pin = null;
    fieldEdited(caretOf(input), true);
  }

  /* completionKey takes Tab or → for the suggestion in the field (U-10): Tab takes the chooser's
     highlighted option while the chooser is open, else the ghost. True when it did. */
  function completionKey(e){
    if (fnav.zone !== nav.ZONE_FIELD) return false;
    const input = root("searchinput");
    const text = fieldText();
    const comp = keyCompletion(text, { composing: fnav.composing }) || genieNameCompletion(text, genies);
    const act = completionKeyAction(e.key, { ghost: comp ? comp.ghost : "", atEnd: caretOf(input) === text.length,
      chooserOpen: !!fnav.chooser });
    if (act === "chooser"){
      e.preventDefault();
      commitChoice(fnav.chooser.key, fnav.chooser.values[fnav.chooser.index].value);
      return true;
    }
    if (act === "ghost"){
      e.preventDefault();
      acceptGhost();
      return true;
    }
    return false;
  }

  /* renderAll paints the state: the zone on the panel, the token strip, the chooser,
     the result list with its selection and preview mark, and the preview pane. */
  function renderAll(){
    const keepRow = fnav.zone === nav.ZONE_LIST && isOpen() && rowFocused();
    syncWide();
    const panel = root("searchpanel");
    if (panel) panel.dataset.zone = fnav.zone;
    renderTokens();
    renderContext();
    renderChooser();
    renderGhost();
    const input = root("searchinput");
    if (genieState) {
      if (panel) panel.dataset.mode = "genie";
      if (input) {
        if (input.dataset && !input.dataset.defaultPlaceholder)
          input.dataset.defaultPlaceholder = genieState.defaultPlaceholder;
        input.disabled = false;
        input.readOnly = !!genieState.busy;
        if (input.setAttribute) input.setAttribute("aria-busy", String(!!genieState.busy));
        input.placeholder = `Ask ${genieState.name}…`;
      }
      renderGenieFeed();
      renderPreview();
      return;
    }
    invalidateGenieFeedRender();
    if (panel) panel.dataset.mode = "";
    if (input) {
      input.disabled = false;
      input.readOnly = false;
      if (input.setAttribute) input.setAttribute("aria-busy", "false");
      if (input.dataset?.defaultPlaceholder) input.placeholder = input.dataset.defaultPlaceholder;
    }
    const feed = root("searchfeed");
    if (feed && command) feed.innerHTML = newCommandHTML(command.text, esc);
    else if (feed && model){
      const previewed = fnav.zone === nav.ZONE_PREVIEW ? fnav.selected : -1;
      /* a row's thumbnail shows only the source the page has now: asking is left to watchThumbs (DP-4c) */
      feed.innerHTML = findSectionsHTML(model, { esc, bound: boundOf(), browse: bare, compact: !fnav.wide,
        source: assetHref,
        selected: fnav.zone === nav.ZONE_LIST || fnav.zone === nav.ZONE_PREVIEW ? fnav.selected : -1,
        previewed, chooserOpen: !!fnav.chooser, localCorrections: lexFind(composed()).corrections });
      watchThumbs(feed);
    }
    if (input && input.setAttribute && flat.length)
      input.setAttribute("aria-activedescendant", "find-row-" + fnav.selected);
    renderPreview();
    /* the rows are rebuilt above: a row that had the focus gets it back on the new row (R1) */
    if (keepRow) focusZone();
  }

  /* rowFocused: the focus is on a result row of the list (R1). */
  function rowFocused(){
    const a = activeEl();
    return !!(a && typeof a.id === "string" && a.id.indexOf("find-row-") === 0);
  }

  /* focusZone moves the focus to the zone's element: the selected row of the list (a row that
     is not on the page yet takes the field instead, so the focus never leaves Find), the
     field, or the preview's action. */
  function focusZone(){
    if (fnav.zone === nav.ZONE_FIELD) return focusInput();
    if (fnav.zone === nav.ZONE_LIST){
      if (genieState) {
        const row = root("searchfeed")?.querySelector(`[data-genie-row="${fnav.selected}"]`);
        if (row && typeof row.focus === "function") row.focus({ preventScroll: true });
        else focusInput();
        return;
      }
      const row = doc.getElementById("find-row-" + fnav.selected);
      if (row && typeof row.focus === "function") row.focus({ preventScroll: true });
      else focusInput();
      return;
    }
    const act = root("searchpreview");
    if (act && typeof act.focus === "function") act.focus();
  }

  /* showCommand shows the `new:` command as its one row. No search is asked (U-11). */
  function showCommand(){
    searchSeq++;
    if (searchAbort){ searchAbort.abort(); searchAbort = null; }
    model = null;
    flat = [{ kind: "command", text: command.text }];
    fnav = nav.reRows(fnav, ["command"]).state;
    renderAll();
  }

  /* startNew opens the New Activity dialog with the text as its first message (U-11). Nothing
     starts until the dialog's Start; Find closes, as the command is spent. */
  function startNew(text){
    close(true);
    if (typeof d.startNewActivity === "function") d.startNewActivity(text);
  }

  /* copyRow copies a row's text and confirms it; a clipboard that refuses says so (U-13b). */
  function copyRow(i){
    const row = flat[i];
    if (typeof d.copyText !== "function") return;
    const copied = () => d.toast("Copied.");
    const refused = () => d.toast("Could not copy.");
    const r = d.copyText(rowText(row));
    if (r && typeof r.then === "function") return r.then(copied, refused);
    copied();
  }

  /* viewRow opens a message's, file's or bookmark's turn in the read-only preview window (U-13b).
     Find's visit is kept, as for any other preview. A chat or a note has no turn to show. */
  function viewRow(i){
    const row = flat[i];
    const t = findTarget(row);
    if (!t.uid || row.kind === "chat"){ d.toast("This item has no preview."); return; }
    close();
    d.openPreview(t.uid, t.segment, t.record, t.time);
  }

  /* recentCycling: ↑/↓ cycle the recent searches while the field is empty or still shows the
     recent search the cycle put there (U-13a). Nothing is cycled when there is no recent search. */
  function recentCycling(){
    const list = loadRecents(storage);
    if (!list.length) return false;
    return fieldText() === "" || (recentAt >= 0 && list[recentAt] === fieldText());
  }

  /* recentStep moves the cycle: ↑ to an older recent search, ↓ to a newer one; past the newest
     the field is empty again. The text is asked at once, as a recent is chosen (U-13a). */
  function recentStep(dir){
    const list = loadRecents(storage);
    recentAt = Math.max(-1, Math.min(recentAt + dir, list.length - 1));
    const q = recentAt < 0 ? "" : list[recentAt];
    pin = null;
    chips = [];
    const input = root("searchinput");
    input.value = q;
    setCaretEnd(input);
    fieldEdited(q.length, true, { closeAll: true });
  }

  /* jumpRow opens a row. via is "key" for Enter (list or preview) and "tap" for a click: only
     a keyboard jump takes the keyboard on (U-8). */
  function jumpRow(i, via){
    const row = flat[i];
    if (!row) return;
    if (row.kind === "command") return startNew(row.text);
    const implicitSelectionQuery = !!contextSeed && !fieldText().trim() && chips.length === 0;
    if (!implicitSelectionQuery) recordRecent(sent, storage);
    close();
    const t = findTarget(row);
    t.via = via;
    jumpTo(t);
  }

  /* jumpTo hands a result to the shell. When the shell says its target is gone (removed
     since the answer), Find opens again as it was, with the same visit, and the shell
     says why (contract item 5). */
  function jumpTo(target){
    if (target.kind === "file") return handOffFile(target);
    if (target.kind !== "note" && target.kind !== "bookmark") return handOff(target);
    return checkGone(target, gone => gone ? stepBack(gone) : handOff(target));
  }

  /* handOffFile hands a file's jump on at once, as its own address (the base behaviour), and
     then names the turn that owns the file to the shell (F9): the shell moves the chat to it
     when it is read. A failed read names nothing, and the jump stays where it landed. */
  function handOffFile(target){
    const r = handOff(target);
    /* an owner address already names the turn (F9): nothing more to read */
    if (target.owned) return r;
    ownerOf(target).then((owner) => {
      if (owner !== target && typeof d.onOwnerTurn === "function") d.onOwnerTurn(owner);
    });
    return r;
  }

  /* ownerOf resolves the turn a file belongs to (F9). GET /api/preview at the file's own
     address anchors its window on the owning turn, and that turn's time names it. The file's
     record is not a turn's address, so the owner carries no uid or record and the chat matches
     the turn by its time. A failed read keeps the file's own time: no dead end. */
  function ownerOf(target){
    const keep = () => target;
    if (!target.uid) return Promise.resolve(target);
    return fetchFn(previewURL(target.uid, { segment: target.segment, record: target.record }, true))
      .then(async (r) => {
        const win = r && r.ok ? await r.json() : null;
        const turn = win && win.turns ? win.turns[win.anchor] : null;
        return turn && turn.time ? { ...target, uid: "", segment: 0, record: 0, time: turn.time } : target;
      })
      .catch(keep);
  }

  /* handOff hands the target to the shell; a keyboard jump that lands also asks the shell
     where the keyboard goes (U-8). */
  function handOff(target){
    if (typeof d.onJump === "function" && d.onJump(target) === false) return open({ nopop: true });
    const plan = jumpFocusPlan(target);
    if (plan && typeof d.focusJump === "function") d.focusJump(plan, target);
  }

  /* stepBack: the target was removed since the answer. Find reopens as it was, and the
     shell says what is gone (G9, G8-4). */
  function stepBack(msg){
    d.toast(msg);
    open({ nopop: true });
  }

  /* checkGone asks the shell whether a note or a bookmark is still there and passes its
     answer on: "" when it is, else the sentence to say. With no shell check the answer
     is "" at once, so a jump stays synchronous. */
  function checkGone(t, then){
    if (typeof d.checkTarget !== "function") return then("");
    const answer = d.checkTarget(t);
    if (answer && typeof answer.then === "function") return answer.then(then);
    return then(answer);
  }

  /* dropVisit ends the visit when the chat is chosen some other way than a jump (U-7);
     the shell calls it, so a reopened Find starts clean. */
  function dropVisit(){
    fnav = { ...fnav, returnTo: null };
    clearField();
  }

  function downloadRow(i){
    const row = flat[i];
    if (!row) return;
    const t = findTarget(row);
    if (t.availability === "present" && typeof d.download === "function") d.download(t);
  }

  function applyEffects(effects){
    for (const ef of effects){
      switch (ef.type){
        case "focus": focusZone(); break;
        case "jump": jumpRow(ef.row, "key"); break;
        case "download": downloadRow(ef.row); break;
        case "copy": copyRow(ef.row); break;
        case "viewer": viewRow(ef.row); break;
        case "close": close(true); break;
        case "append": {
          const input = root("searchinput");
          input.value += ef.text;
          setCaretEnd(input);
          fieldEdited(input.value.length, false);
          break;
        }
        case "caret": { const input = root("searchinput"); if (input) setCaretEnd(input); break; }
        case "search": runFind(ef.query, bare); break;
        case "page": requestPage(ef); break;
        case "chooser": commitChoice(ef.key, ef.value.value); break;
        default: break;
      }
    }
  }

  /* dispatch applies one nav result: its state, its effects, then the paint. A selection
     change (a show effect) then brings its row into view (DP-1): only a key or a tap moves
     the view, never a page that arrives on its own. */
  function dispatch(res, ev){
    fnav = res.state;
    if (ev && res.effects.length && typeof ev.preventDefault === "function") ev.preventDefault();
    applyEffects(res.effects);
    renderAll();
    const shown = res.effects.find((ef) => ef.type === "show");
    if (shown) revealRow(shown.row);
  }

  /* revealRow scrolls the list row with the given index to the nearest edge that hides it,
     so ↑/↓ keep the selection on screen, also for rows that a page has just added (DP-1). */
  function revealRow(i){
    const row = doc.getElementById("find-row-" + i);
    if (row && typeof row.scrollIntoView === "function") row.scrollIntoView({ block: "nearest" });
  }

  function onOverlayKeydown(e){
    if ((e.key === "Enter" || e.key === " ") && e.target && typeof e.target.closest === "function" &&
        (e.target.closest("[data-context-expand]") || e.target.closest("[data-context-remove]"))) return;
    if (!genieState && completionKey(e)) return;
    if (e.key === "Tab"){
      const first = root("searchinput"), last = root("searchclose");
      const cur = activeEl();
      const prefix = firstPrefixControl();
      if (e.shiftKey && cur === prefix){ e.preventDefault(); if (typeof last.focus === "function") last.focus(); }
      else if (e.shiftKey && cur === first && !prefix){ e.preventDefault(); if (typeof last.focus === "function") last.focus(); }
      else if (!e.shiftKey && cur === last){ e.preventDefault(); const target = prefix || first; if (typeof target.focus === "function") target.focus(); }
      return;
    }
    if (!isOpen()) return;
    if (genieState && e.target && typeof e.target.closest === "function" && e.target.closest("a") &&
        (e.key === "Enter" || e.key === " ")) return;
    if (genieState) {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && /^(c|C)$/.test(e.key)){
        e.preventDefault(); e.stopPropagation(); copyGenieAnswer(true); return;
      }
      if (e.key === "Backspace" && fnav.zone === nav.ZONE_FIELD && fieldText() === ""){
        e.preventDefault(); removeGenieChip(); return;
      }
      const ev = { key: e.key, isComposing: !!e.isComposing, ctrlKey: !!e.ctrlKey, metaKey: !!e.metaKey,
        altKey: !!e.altKey, shiftKey: !!e.shiftKey };
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { genieArrowKey(e); return; }
      const action = genieBarAction(genieActionState(), ev);
      if (action) { e.preventDefault(); if (e.key === "Escape") e.stopPropagation(); performGenieAction(action); return; }
      if (e.key === "Escape") e.stopPropagation();
      return;
    }
    if (e.key === "Backspace" && fnav.zone === nav.ZONE_FIELD && chips.length && fieldText() === ""){
      e.preventDefault(); restoreChip(chips.length - 1); return;
    }
    if (e.key === "Enter" && !e.isComposing && command && fnav.zone === nav.ZONE_FIELD && !fnav.chooser){
      e.preventDefault(); return startNew(command.text);
    }
    if ((e.key === "ArrowUp" || e.key === "ArrowDown") && fnav.zone === nav.ZONE_FIELD && !fnav.chooser && recentCycling()){
      e.preventDefault(); return recentStep(e.key === "ArrowUp" ? 1 : -1);
    }
    const ev = { key: e.key, isComposing: !!e.isComposing, ctrlKey: !!e.ctrlKey, metaKey: !!e.metaKey,
      altKey: !!e.altKey, shiftKey: !!e.shiftKey };
    if (e.key === "Escape") e.stopPropagation();
    dispatch(nav.onKey(fnav, ev), e);
  }

  /* isPaste: a paste or a drop finishes every token it holds, even the last one. */
  function isPaste(e){
    return /^insertFrom(Paste|Drop)/.test((e && e.inputType) || "");
  }

  function onInput(e){
    pin = null;
    recentAt = -1;
    const input = root("searchinput");
    fieldEdited(caretOf(input), false, { closeAll: isPaste(e) });
  }

  function onComposition(e){
    dispatch(nav.onComposition(fnav, { type: e.type === "compositionstart" ? "start" : "end", data: e.data || "" }), null);
  }

  function onChooserClick(e){
    const v = closest(e.target, "[data-value]");
    if (v && fnav.chooser) commitChoice(fnav.chooser.key, v.dataset.value);
  }

  function onTokensClick(e){
    if (closest(e.target, "[data-context-remove]")) {
      contextState = null; contextSeed = "";
      if (genieState) genieState.context = null;
      if (!genieState) fieldEdited(caretOf(root("searchinput")), true, { keepOpen: true });
      else renderAll();
      return;
    }
    if (closest(e.target, "[data-genie-remove]")) { removeGenieChip(); return; }
    const x = closest(e.target, "[data-remove]");
    if (x){ removeChip(Number(x.dataset.remove)); return; }
    const c = closest(e.target, "[data-chip]");
    if (c) restoreChip(Number(c.dataset.chip));
  }

  function onContextClick(e){
    if (closest(e.target, "[data-context-remove]")) return onTokensClick(e);
    if (!closest(e.target, "[data-context-expand]") || genieState?.busy || !contextState) return;
    const input = root("searchinput");
    const snapshot = String(contextState.snapshotText ?? contextState.text ?? "").replace(/\r\n?|\n/g, " ");
    const before = String(input.value || "").replace(/\s+$/u, "");
    input.value = before ? `${before} ${snapshot}` : snapshot;
    contextState = null;
    contextSeed = "";
    if (genieState) genieState.context = null;
    setCaretEnd(input);
    focusInput();
    fieldEdited(input.value.length, true, { keepOpen: true });
  }

  function onPreviewClick(e){
    const x = closest(e.target, "[data-expand]");
    if (x){ toggleTurn(Number(x.dataset.expand)); return; }
    const a = closest(e.target, "[data-action]");
    if (!a) return;
    const act = a.dataset.action;
    if (act === "download") downloadRow(fnav.selected);
    else if (act === "copy") copyRow(fnav.selected);
    else if (act === "window") viewRow(fnav.selected);
    else jumpRow(fnav.selected);
  }

  /* openHitPreview is the legacy answer's tap: the preview of a groups hit. */
  function openHitPreview(hit){
    if (!hit) return;
    const input = root("searchinput");
    recordRecent(input ? input.value : "", storage);
    const uid = hit.dataset.uid;
    const id = hit.dataset.id;
    const turn = hit.dataset.turn;
    if (uid){
      close();
      if (typeof d.openPreview === "function")
        d.openPreview(uid, hit.dataset.segment, hit.dataset.record, turn);
      return;
    }
    if (hit.dataset.kind === "bookmarks"){
      close();
      if (typeof d.setBookmarksOpen === "function") d.setBookmarksOpen(true);
      return;
    }
    if (id && nodeById(id)){
      jumpToHitChat(id, turn, { uid: "", segment: hit.dataset.segment, record: hit.dataset.record });
      return;
    }
    if (typeof d.toast === "function") d.toast("This chat is unavailable.");
  }

  function jumpToHitChat(id, turn, addr){
    close();
    if (typeof d.setPendingJump === "function")
      d.setPendingJump(buildPendingJump(id, turn, addr, now()));
    if (typeof d.invalidateChat === "function") d.invalidateChat();
    const desktop = typeof d.isDesktop === "function" ? d.isDesktop() : false;
    if (!desktop && typeof d.setBookmarksOpen === "function") d.setBookmarksOpen(false);
    if (typeof d.select === "function") d.select(id);
  }

  function closest(t, sel){
    return t.closest(sel);
  }

  /* onFeedError: a thumbnail whose bytes failed becomes the file icon (G7-16e). The
     error event does not bubble, so the feed listens in the capture phase. */
  function onFeedError(e){
    const t = e && e.target;
    if (!t || t.tagName !== "IMG" || !t.classList.contains("findthumb")) return;
    t.outerHTML = thumbFallbackHTML();
  }

  function onFeedClick(e){
    const t = e.target;
    if (!t) return;
    if (genieState) {
      const allow = closest(t, "[data-genie-allow]");
      if (allow) { decideGeniePermission(true); return; }
      const deny = closest(t, "[data-genie-deny]");
      if (deny) { decideGeniePermission(false); return; }
      const trust = closest(t, "[data-genie-trust]");
      if (trust) { trustGenie(); return; }
      if (closest(t, "pre") || closest(t, "table")) return;
      const genieRow = closest(t, "[data-genie-row]");
      if (genieRow) {
        const index = Number(genieRow.dataset.genieRow);
        const row = genieRows()[index];
        const selectRow = () => {
          fnav = { ...fnav, zone: nav.ZONE_LIST, selected: index };
          renderAll();
        };
        if (row?.kind === "answer") {
          activateBubble({ target: t, doc, win: d.window, activate: () => {
            selectRow();
            performGenieAction("copy");
          } });
        } else selectRow();
      }
      return;
    }
    if (closest(t, "#recentsclear")){
      clearRecents(storage); searchBlank(); return;
    }
    const rc = closest(t, "[data-recent]");
    if (rc){
      const q = rc.dataset.recent;
      const input = root("searchinput");
      chips = [];
      if (input) input.value = q;
      fieldEdited(q.length, true, { closeAll: true });
      return;
    }
    const dl = closest(t, "[data-download]");
    if (dl){ downloadRow(Number(dl.dataset.download)); return; }
    const pv = closest(t, "[data-preview]");
    if (pv){
      /* the disclosure control: the same gesture as → on that row (G7-9) */
      dispatch(nav.onKey({ ...fnav, selected: Number(pv.dataset.preview), zone: nav.ZONE_LIST }, { key: "ArrowRight" }), null);
      return;
    }
    const newerBtn = closest(t, "[data-newer]");
    if (newerBtn){ visitNow = now(); runFind(sent, bare); return; }
    const more = closest(t, ".findmore");
    if (more){ pageSection(more.dataset.section); return; }
    const cand = closest(t, "[data-key]");
    if (cand){
      chooseCandidate(cand.dataset);
      return;
    }
    const row = closest(t, "[data-row]");
    if (row){
      const i = Number(row.dataset.row);
      fnav = { ...fnav, selected: i };
      jumpRow(i, "tap");
      return;
    }
    const hit = closest(t, ".searchhit");
    if (hit) openHitPreview(hit);
  }

  /* chooseCandidate asks the query the field holds again, scoped to the chat the candidate
     names (G10F-2). Find stays open and the token stays as typed; the binding lasts while
     the query text is the one it was made for, and a dismissal or an edit ends it. */
  function chooseCandidate(ds){
    pin = { chat: ds.key, title: ds.title, time: ds.time, activity: ds.activity, q: queryKey(composed()) };
    runFind(composed(), false);
  }

  /* boundOf is the pin the answer on screen is scoped by, else null. */
  function boundOf(){
    return pin && pin.q === sent ? pin : null;
  }

  /* pageSection asks for the next page of one section ("more"), through the list's
     own page machinery so only one request is ever outstanding. */
  function pageSection(name){
    const sec = model && model.sections.find((s) => s.name === name);
    if (!sec || !sec.next) return;
    const res = nav.fetchPage({ ...fnav, cursor: sec.next });
    fnav = res.state;
    applyEffects(res.effects);
  }

  function on(el, type, fn, opts){
    if (!el || typeof el.addEventListener !== "function") return;
    el.addEventListener(type, fn, opts);
    cleanups.push(() => {
      if (typeof el.removeEventListener === "function") el.removeEventListener(type, fn, opts);
    });
  }

  function onDocumentKeydown(e){
    if (contextUndo && (e.metaKey || e.ctrlKey) && !e.altKey && /^(z|Z)$/.test(e.key)){
      e.preventDefault(); e.stopPropagation(); undoNoteContext(); return;
    }
    if ((e.metaKey || e.ctrlKey) && !e.altKey && (e.key === "k" || e.key === "K")){
      e.preventDefault(); open();
      return;
    }
    if (e.key === "Escape" && isOpen() && !root("searchoverlay").contains(activeEl())) onOverlayKeydown(e);
    if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !isOpen() &&
        !/^(INPUT|TEXTAREA|SELECT)$/.test(e.target && e.target.tagName) &&
        !(e.target && e.target.isContentEditable)){
      e.preventDefault(); open();
    }
  }

  /* ensureGhost makes the ghost text's element when the page has none: it sits in the field
     beside the input, hidden until a suggestion shows (U-10). */
  function ensureGhost(){
    if (root("searchghost")) return;
    const parent = root("searchinput") && root("searchinput").parentNode;
    if (!parent || !doc || typeof doc.createElement !== "function") return;
    const g = doc.createElement("span");
    g.id = "searchghost";
    g.hidden = true;
    g.setAttribute("aria-hidden", "true");
    parent.appendChild(g);
    roots.searchghost = g;
  }

  function bind(){
    if (bound) return;
    bound = true;
    ensureGhost();
    on(root("searchbtn"), "click", open);
    on(root("searchclose"), "click", () => close(true));
    on(root("searchscrim"), "click", () => close(true));
    on(doc, "keydown", onDocumentKeydown);
    on(root("searchoverlay"), "keydown", onOverlayKeydown);
    on(root("searchinput"), "input", onInput);
    on(root("searchinput"), "compositionstart", onComposition);
    on(root("searchinput"), "compositionend", onComposition);
    on(root("searchghost"), "click", () => acceptGhost());
    on(root("searchfeed"), "click", onFeedClick);
    on(root("searchfeed"), "scroll", onFeedScroll);
    on(root("searchfeed"), "error", onFeedError, true);
    on(root("searchchooser"), "click", onChooserClick);
    on(root("searchtokens"), "click", onTokensClick);
    on(root("searchcontext"), "click", onContextClick);
    if (root("searchpreview")) root("searchpreview").setAttribute("tabindex", "-1");
    on(root("searchpreview"), "click", onPreviewClick);
  }

  function destroy(){
    if (!bound) return;
    bound = false;
    for (const c of cleanups.splice(0)) c();
    typedFrame = null;
    ++geniesSeq;
    ++geniePollSeq;
    if (geniePollTimer) { clearTimeoutFn(geniePollTimer); geniePollTimer = null; }
    searchSeq++; /* invalidate a response even when an injected fetch ignores abort */
    if (searchAbort){ try { searchAbort.abort(); } catch {} searchAbort = null; }
    searchReturnFocus = null;
    pvSeq++;
    if (pvAbort){ pvAbort.abort(); pvAbort = null; }
    clearGenieProgress();
  }

  return {
    bind,
    destroy,
    open,
    /* the public close is a dismissal (Esc, ✕, the scrim): the visit ends (U-7) */
    close: () => close(true),
    isOpen,
    dropVisit,
  };
}
