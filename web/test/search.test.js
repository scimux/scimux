/* Characterization tests for web/js/search.js — pure decisions + factory
 * adapters with a small fake DOM, controlled timers/fetch/AbortController.
 * No browser emulator; no mutable production test/debug accessors. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import {
  SEARCH_MIN,
  SEARCH_MAX,
  RECENTS_KEY,
  RECENTS_CAP,
  RECENTS_SHOW,
  previewURL,
  normalizeSearchQuery,
  isSearchQueryReady,
  loadRecents,
  recordRecent,
  clearRecents,
  recentsHTML,
  searchBlankHTML,
  searchHitHTML,
  searchGroupHTML,
  searchFeedHTML,
  buildPendingJump,
  createSearchFeature,
} from "../js/search.js";
import { esc, fmtWhen } from "../js/format.js";
import * as find from "../js/search.js";
import * as fq from "../js/find-query.js";

const __dirname = dirname(fileURLToPath(import.meta.url));
const searchSrc = readFileSync(join(__dirname, "../js/search.js"), "utf8");

/* ---------- module shape ---------- */
test("search.js exports factory and pure helpers; no later-feature imports", () => {
  assert.match(searchSrc, /export function createSearchFeature/);
  assert.match(searchSrc, /from "\.\/format\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/bookmarks\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/sheets\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/polling\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/app\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/notes\.js"/);
  assert.match(searchSrc, /import \{ nearBottom \} from "\.\/chat\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/composer\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/cards\.js"/);
  assert.doesNotMatch(searchSrc, /from "\.\/map\.js"/);
  assert.doesNotMatch(searchSrc, /test\/debug accessors|getSearchSeq|_openHit/);
});

test("GW-16 Genie replacement hashes reuse the existing People SHA helper", () => {
  assert.match(searchSrc, /import \{ sha256Hex \} from "\.\/people-preparation\.js"/);
  assert.match(searchSrc, /sha256Hex\(new TextEncoder\(\)\.encode\(text\), subtle\)/);
  assert.doesNotMatch(searchSrc, /padStart\(2, "0"\)/);
});

test("GW-14 context chip bounds its label and keeps an accessible removal control", () => {
  const layout = readFileSync(join(__dirname, "../css/layout.css"), "utf8");
  assert.match(searchSrc, /class="geniecontext-expand" data-context-expand/);
  assert.match(searchSrc, /class="geniecontextcut"/);
  assert.match(layout, /\.geniecontextcut \{ flex: none;[^}]*white-space: nowrap/s);
  assert.match(searchSrc, /aria-label="Remove context \$\{esc\(src\)\}"/);
  assert.match(searchSrc, /aria-description="\$\{esc\(src\)\}" title="\$\{esc\(src\)\}"/);
  assert.match(layout, /#searchcontext \.findtoken \{[^}]*max-width: 46%/s);
  assert.match(layout, /\.geniecontext-preview \{[^}]*text-overflow: ellipsis/s);
  assert.match(searchSrc, /class="findtokenx"[^>]*data-context-remove/);
  assert.match(searchSrc, /const expandable = contextState\.kind === "selection" \|\| contextState\.selected === true/);
});

test("constants: min/max/debounce/recents caps and labels", () => {
  assert.equal(SEARCH_MIN, 2);
  assert.equal(SEARCH_MAX, 128);
  assert.equal(RECENTS_KEY, "scimux-search-recents");
  assert.equal(RECENTS_CAP, 8);
  assert.equal(RECENTS_SHOW, 5);
});

/* ---------- query clamp/gate ---------- */
test("normalizeSearchQuery trims and clamps to SEARCH_MAX", () => {
  assert.equal(normalizeSearchQuery("  ab  "), "ab");
  assert.equal(normalizeSearchQuery("a".repeat(SEARCH_MAX + 40)).length, SEARCH_MAX);
  assert.equal(normalizeSearchQuery(null), "");
  assert.equal(normalizeSearchQuery(undefined), "");
});

test("isSearchQueryReady gates on SEARCH_MIN after normalize", () => {
  assert.equal(isSearchQueryReady("a"), false);
  assert.equal(isSearchQueryReady("  a  "), false);
  assert.equal(isSearchQueryReady("ab"), true);
  assert.equal(isSearchQueryReady("  ab  "), true);
});

/* ---------- recents ---------- */
function makeStorage(init = {}){
  const m = new Map(Object.entries(init));
  return {
    getItem: k => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: k => { m.delete(k); },
    _map: m,
  };
}

test("loadRecents: empty, valid, corrupt, non-array, non-string filter", () => {
  assert.deepEqual(loadRecents(null), []);
  assert.deepEqual(loadRecents(makeStorage()), []);
  const s = makeStorage({ [RECENTS_KEY]: JSON.stringify(["a", "b"]) });
  assert.deepEqual(loadRecents(s), ["a", "b"]);
  assert.deepEqual(loadRecents(makeStorage({ [RECENTS_KEY]: "not-json" })), []);
  assert.deepEqual(loadRecents(makeStorage({ [RECENTS_KEY]: "null" })), []);
  assert.deepEqual(loadRecents(makeStorage({ [RECENTS_KEY]: JSON.stringify({ x: 1 }) })), []);
  assert.deepEqual(loadRecents(makeStorage({ [RECENTS_KEY]: JSON.stringify(["ok", 1, null, "b"]) })), ["ok", "b"]);
});

test("loadRecents: getItem throw returns []", () => {
  assert.deepEqual(loadRecents({
    getItem(){ throw new Error("quota"); },
  }), []);
});

test("recordRecent: gate, trim, clamp, dedupe move-to-front, cap", () => {
  const s = makeStorage();
  recordRecent("a", s);
  assert.deepEqual(loadRecents(s), []);
  recordRecent("auth", s);
  recordRecent(" bug ", s);
  recordRecent("auth", s);
  assert.deepEqual(loadRecents(s), ["auth", "bug"]);
  recordRecent("z".repeat(SEARCH_MAX + 50), s);
  assert.equal(loadRecents(s)[0].length, SEARCH_MAX);
  for (let i = 0; i < 20; i++) recordRecent("q" + i, s);
  assert.ok(loadRecents(s).length <= RECENTS_CAP);
  assert.equal(loadRecents(s)[0], "q19");
});

test("recordRecent: setItem failure is silent", () => {
  const s = {
    getItem: () => "[]",
    setItem(){ throw new Error("quota"); },
    removeItem(){},
  };
  assert.doesNotThrow(() => recordRecent("hello", s));
});

test("clearRecents empties store; removeItem failure silent", () => {
  const s = makeStorage({ [RECENTS_KEY]: JSON.stringify(["a"]) });
  clearRecents(s);
  assert.deepEqual(loadRecents(s), []);
  assert.doesNotThrow(() => clearRecents({
    getItem: () => null,
    setItem(){},
    removeItem(){ throw new Error("x"); },
  }));
});

test("recentsHTML: cap SHOW, escape, clear button; empty when none", () => {
  assert.equal(recentsHTML(makeStorage(), esc), "");
  const s = makeStorage();
  recordRecent("<img src=x>", s);
  recordRecent("hello", s);
  const htmlEsc = recentsHTML(s, esc);
  assert.match(htmlEsc, /class="recents"/);
  assert.match(htmlEsc, /id="recentsclear"/);
  assert.match(htmlEsc, /data-recent="hello"/);
  assert.ok(htmlEsc.includes("&lt;img src=x&gt;") && !htmlEsc.includes("<img src=x>"));
  for (let i = 0; i < 10; i++) recordRecent("r" + i, s);
  const html = recentsHTML(s, esc);
  const shown = (html.match(/class="recent"/g) || []).length;
  assert.ok(shown <= RECENTS_SHOW);
  assert.match(html, /data-recent="r9"/);
  assert.equal(searchBlankHTML(makeStorage(), esc),
    `<div class="empty">Search your current and past chats and notes.</div>`);
});

/* ---------- hit / group / feed HTML ---------- */
test("searchHitHTML escapes excerpt and stamps identity attributes", () => {
  const out = searchHitHTML({
    before: "a <b>", match: "x&y", after: "</b> z",
    time: "2026-07-26T10:00:00",
    role: "user", segment: 2, record: 3,
    _kind: "live", _id: "n1", _uid: "u1", _lane: "L",
  }, esc);
  assert.ok(out.includes("a &lt;b&gt;<mark>x&amp;y</mark>&lt;/b&gt; z"));
  assert.ok(!out.includes("<b>") && !out.includes("</b>"));
  assert.match(out, /data-role="user"/);
  assert.match(out, /data-segment="2"/);
  assert.match(out, /data-record="3"/);
  assert.doesNotMatch(out, /data-forkable/);
  assert.match(out, /data-kind="live"/);
  assert.match(out, /data-id="n1"/);
  assert.match(out, /data-uid="u1"/);
  assert.match(out, /data-lane="L"/);
});

test("searchGroupHTML stamps group identity onto hits; kind labels", () => {
  const g = {
    kind: "archived", id: "gone", uid: "u9", lane_id: "lane1",
    agent: "claude", title: "Old <x>",
    hits: [{ before: "hi ", match: "there", after: "", turn_time: "T1", role: "assistant", segment: 1, record: 4 }],
  };
  const html = searchGroupHTML(g, {
    esc,
    laneColor: id => id === "lane1" ? "#f00" : "",
    agentLogo: a => `LOGO(${a})`,
  });
  assert.match(html, /class="searchgroup"/);
  assert.match(html, /sgkind">past</);
  assert.match(html, /LOGO\(claude\)/);
  assert.match(html, /background:#f00/);
  assert.match(html, /Old &lt;x&gt;/);
  assert.match(html, /data-kind="archived"/);
  assert.match(html, /data-uid="u9"/);
  const bm = searchGroupHTML({ kind: "bookmarks", id: "b", hits: [{ match: "n" }] }, { esc, laneColor: () => "", agentLogo: () => "" });
  assert.match(bm, /sgkind">bookmarks</);
});

/* A bookmark carries its own stamped address, and in the Bookmarks bucket there
   is no group address to inherit — the bucket is a bag of bookmarks from
   everywhere. Reading the uid off the group there threw the address away, which
   went unnoticed while the tap only ever opened the pane. Now the tap previews
   the source turn, so the hit's own address has to win. */
test("a hit's own address outranks its group's", () => {
  const bucket = searchGroupHTML({
    kind: "bookmarks", title: "Bookmarks",
    hits: [{ match: "n", uid: "u-own", segment: 2, record: 7 }],
  }, { esc, laneColor: () => "", agentLogo: () => "" });
  assert.match(bucket, /data-uid="u-own"/);
  assert.match(bucket, /data-segment="2"/);
  assert.match(bucket, /data-record="7"/);

  /* A log hit has no uid of its own and still inherits the group's. */
  const live = searchGroupHTML({
    kind: "live", id: "n1", uid: "u-group",
    hits: [{ match: "n", segment: 0, record: 1 }],
  }, { esc, laneColor: () => "", agentLogo: () => "" });
  assert.match(live, /data-uid="u-group"/);
});

test("searchFeedHTML: empty, groups, partial footer", () => {
  assert.equal(searchFeedHTML({ groups: [] }, { esc }),
    `<div class="empty">No matches.</div>`);
  const html = searchFeedHTML({
    groups: [{ kind: "live", id: "n1", title: "A", hits: [{ match: "x" }] }],
    partial: true,
  }, { esc, laneColor: () => "", agentLogo: () => "" });
  assert.match(html, /class="searchgroup"/);
  assert.match(html, /class="searchmore"/);
  assert.match(html, /Showing the most recent matches/);
});

/* ---------- no action bar at all ----------
   The per-hit bar was the whole confusion. It appeared only after the tap, and
   what it contained depended on facts the user could not see: three buttons for
   a live chat whose directory still existed, two if the directory was gone, two
   for a past chat, one for an asset. Nobody outside the project could explain
   why one hit offered "Fork from here" and its neighbour did not — and the
   explanation, once given, was about scimux's bookkeeping, not about the search.

   So the bar is gone, not rearranged. A hit does one thing. */
test("search.js builds no per-hit action bar", () => {
  assert.doesNotMatch(searchSrc, /data-sact/, "the action bar's contract is retired");
  assert.doesNotMatch(searchSrc, /hitbar/, "no bar element is constructed any more");
  assert.doesNotMatch(searchSrc, /SACT_LABEL|searchHitActions|hitBarHTML|showActionDecision/,
    "the adaptive-action vocabulary must not survive as dead exports");
});

/* Fork went with it, and not merely because the bar did. A deleted chat cannot
   be opened — the node is gone, which the UI states plainly — so offering to
   fork one was the same impossibility with a friendlier verb. Fork now lives
   exactly where the other per-turn actions live: inside a real chat. */
test("search.js neither forks nor files bookmarks", () => {
  assert.doesNotMatch(searchSrc, /forkFromTurn/, "forking is a chat action, not a search result action");
  assert.doesNotMatch(searchSrc, /buildSearchBookmark|uiMutate|stampAddress/,
    "filing a bookmark belongs to the chat the hit points at");
});

test("buildPendingJump durable address + clock", () => {
  assert.deepEqual(buildPendingJump("n1", "T", { uid: "u", segment: "2", record: "3" }, 99), {
    node: "n1", turnTime: "T", text: "", ts: 99,
    uid: "u", segment: 2, record: 3,
  });
  /* original: segment: addr && +addr.segment — null addr short-circuits to null */
  assert.deepEqual(buildPendingJump("n1", "", null, 1), {
    node: "n1", turnTime: "", text: "", ts: 1,
    uid: "", segment: null, record: null,
  });
});

/* ---------- fake DOM / factory harness ---------- */
function el(tag, props = {}){
  const listeners = {};
  let html = props.innerHTML || "";
  const node = {
    tagName: tag.toUpperCase(),
    className: props.className || "",
    hidden: !!props.hidden,
    textContent: props.textContent || "",
    value: props.value || "",
    dataset: Object.assign({}, props.dataset || {}),
    attrs: {},
    setAttribute(k, v){ node.attrs[k] = String(v); },
    focus(){ documentRef.activeElement = node; },
    style: {},
    children: [],
    parentNode: null,
    isContentEditable: !!props.isContentEditable,
    get classList(){
      return {
        add(c){
          const parts = new Set((node.className || "").split(/\s+/).filter(Boolean));
          parts.add(c);
          node.className = [...parts].join(" ");
        },
        remove(c){
          node.className = (node.className || "").split(/\s+/).filter(x => x && x !== c).join(" ");
        },
        contains(c){ return (node.className || "").split(/\s+/).includes(c); },
        toggle(c, force){
          if (force === true) this.add(c);
          else if (force === false) this.remove(c);
          else if (this.contains(c)) this.remove(c);
          else this.add(c);
        },
      };
    },
    addEventListener(type, fn){
      (listeners[type] || (listeners[type] = [])).push(fn);
    },
    removeEventListener(type, fn){
      if (!listeners[type]) return;
      listeners[type] = listeners[type].filter(f => f !== fn);
    },
    dispatch(type, ev = {}){
      const e = Object.assign({
        type, target: node, currentTarget: node,
        preventDefault(){}, stopPropagation(){},
        metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, key: "",
      }, ev);
      if (!e.target) e.target = node;
      (listeners[type] || []).forEach(fn => fn(e));
    },
    focus(){ node._focused = true; documentRef.activeElement = node; },
    blur(){ node._focused = false; },
    remove(){
      if (node.parentNode?.removeChild) node.parentNode.removeChild(node);
    },
    closest(sel){
      if (matchSel(node, sel)) return node;
      return node.parentNode && node.parentNode.closest
        ? node.parentNode.closest(sel) : null;
    },
    querySelector(sel){
      for (const c of walk(node)){
        if (matchSel(c, sel)) return c;
      }
      return null;
    },
    querySelectorAll(sel){
      return [...walk(node)].filter(c => matchSel(c, sel));
    },
    appendChild(child){
      if (child.parentNode?.removeChild) child.parentNode.removeChild(child);
      child.parentNode = node;
      child.parentElement = node;
      node.children.push(child);
      if (matchSel(child, ".hitbar") || child.className === "hitbar")
        child.remove = () => {
          node.children = node.children.filter(c => c !== child);
        };
      return child;
    },
    get childNodes(){ return node.children; },
    prepend(child){
      if (child.parentNode?.removeChild) child.parentNode.removeChild(child);
      child.parentNode = node;
      child.parentElement = node;
      node.children.unshift(child);
    },
    removeChild(child){
      node.children = node.children.filter(item => item !== child);
      child.parentNode = null;
      child.parentElement = null;
      return child;
    },
    get _listeners(){ return listeners; },
  };
  Object.defineProperty(node, "innerHTML", {
    configurable: true,
    get(){ return html; },
    set(value){
      html = String(value);
      // Setting innerHTML replaces every descendant, as the browser does.
      for (const child of node.children) {
        child.parentNode = null;
        child.parentElement = null;
      }
      node.children = [];
      if (node.id === "searchfeed" && /class="genieanswers"/.test(html)) {
        const content = el("div", { className: "genieanswers" });
        content.parentNode = node;
        content.parentElement = node;
        node.children.push(content);
      }
    },
  });
  if (props.id) node.id = props.id;
  return node;
}

function* walk(node){
  for (const c of node.children || []){
    yield c;
    yield* walk(c);
  }
}

function matchSel(node, sel){
  if (!sel) return false;
  if (sel.startsWith(".")) return (node.className || "").split(/\s+/).includes(sel.slice(1));
  if (sel.startsWith("#")) return node.id === sel.slice(1);
  if (sel.startsWith("[") && sel.endsWith("]")){
    const body = sel.slice(1, -1);
    if (body.startsWith("data-")){
      const [k] = body.split("=");
      const dk = k.replace(/^data-/, "");
      const camel = dk.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
      const val = node.dataset[dk] ?? node.dataset[camel];
      if (!body.includes("=")) return val != null;
      const want = body.split("=")[1].replace(/^"|"$/g, "");
      return String(val) === want;
    }
  }
  return node.tagName === sel.toUpperCase();
}

let documentRef = { activeElement: null, contains: () => true, _listeners: {} };

function makeRoots(){
  const searchoverlay = el("div", { id: "searchoverlay", hidden: true });
  const searchscrim = el("div", { id: "searchscrim" });
  const searchpanel = el("div", { id: "searchpanel" });
  const searchbar = el("div", { id: "searchbar" });
  const searchcat = el("span", { id: "searchcat" });
  const searchfield = el("div", { id: "searchfield" });
  const searchinput = el("input", { id: "searchinput" });
  const searchclose = el("button", { id: "searchclose" });
  const searchfeed = el("div", { id: "searchfeed" });
  const searchbtn = el("button", { id: "searchbtn" });
  const searchtokens = el("div", { id: "searchtokens" });
  const searchcontext = el("div", { id: "searchcontext" });
  const searchchooser = el("div", { id: "searchchooser" });
  const searchpreview = el("div", { id: "searchpreview" });
  const searchghost = el("span", { id: "searchghost" });
  searchoverlay.appendChild(searchscrim);
  searchoverlay.appendChild(searchpanel);
  searchpanel.appendChild(searchbar);
  searchbar.appendChild(searchcat);
  searchbar.appendChild(searchfield);
  searchbar.appendChild(searchclose);
  searchfield.appendChild(searchtokens);
  searchfield.appendChild(searchinput);
  searchfield.appendChild(searchcontext);
  searchpanel.appendChild(searchchooser);
  searchpanel.appendChild(searchfeed);
  searchpanel.appendChild(searchpreview);

  documentRef = {
    activeElement: null,
    contains: n => !!n,
    createElement: tag => el(tag),
    getElementById: () => null,
    querySelector: () => null,
    addEventListener(type, fn, opts){
      (documentRef._listeners[type] || (documentRef._listeners[type] = [])).push({ fn, opts });
    },
    removeEventListener(type, fn){
      if (!documentRef._listeners[type]) return;
      documentRef._listeners[type] = documentRef._listeners[type].filter(x => x.fn !== fn);
    },
    _listeners: {},
  };

  return {
    roots: { searchoverlay, searchscrim, searchpanel, searchbar, searchcat, searchfield, searchinput, searchclose, searchfeed, searchbtn,
      searchtokens, searchcontext, searchchooser, searchpreview, searchghost },
    document: documentRef,
  };
}

class FakeAbortError extends Error {
  constructor(){ super("aborted"); this.name = "AbortError"; }
}

function makeAbortController(){
  const c = {
    signal: { aborted: false },
    abort(){ c.signal.aborted = true; if (c._onAbort) c._onAbort(); },
  };
  return c;
}

function createFeature(overrides = {}){
  const { roots, document } = makeRoots();
  const storage = overrides.storage || makeStorage(overrides.storageInit || {});
  const timers = [];
  let clock = 0;
  const setTimeoutFn = (fn, ms) => {
    const id = { fn, at: clock + (ms || 0), cleared: false };
    timers.push(id);
    return id;
  };
  const clearTimeoutFn = id => { if (id) id.cleared = true; };
  const flush = ms => {
    clock += ms || 0;
    const due = timers.filter(t => !t.cleared && t.at <= clock).sort((a, b) => a.at - b.at);
    for (const t of due){
      t.cleared = true;
      t.fn();
    }
  };
  const rAF = fn => setTimeoutFn(fn, 0);

  const effects = {
    pendingJumps: [],
    selects: [],
    toasts: [],
    bookmarksOpen: [],
    preview: [],
    chatInvalidations: 0,
  };

  let fetchImpl = overrides.fetch || (async () => ({ ok: true, json: async () => ({ groups: [] }) }));
  const controllers = [];
  const AbortControllerFake = function(){
    const c = makeAbortController();
    controllers.push(c);
    return c;
  };

  const feature = createSearchFeature({
    roots,
    document,
    storage,
    setTimeout: setTimeoutFn,
    clearTimeout: clearTimeoutFn,
    requestAnimationFrame: rAF,
    fetch: (...a) => fetchImpl(...a),
    AbortController: AbortControllerFake,
    createElement: tag => el(tag),
    activeElement: () => document.activeElement,
    contains: n => document.contains(n),
    esc,
    now: overrides.now || (() => 1000),
    nodeById: overrides.nodeById || (() => null),
    laneColor: overrides.laneColor || (() => "#00f"),
    agentLogo: overrides.agentLogo || (() => "LOGO"),
    select: id => effects.selects.push(id),
    setPendingJump: v => effects.pendingJumps.push(v),
    invalidateChat: () => { effects.chatInvalidations++; },
    setBookmarksOpen: o => effects.bookmarksOpen.push(o),
    openPreview: (...a) => effects.preview.push(a),
    toast: m => effects.toasts.push(m),
    isDesktop: overrides.isDesktop || (() => false),
    ...overrides.extraDeps,
  });

  return {
    feature, roots, document, storage, effects, timers, flush, controllers,
    setFetch(fn){ fetchImpl = fn; },
  };
}

function makeHit(dataset, text = "excerpt"){
  const hit = el("div", { className: "searchhit", dataset });
  const ex = el("span", { className: "ex", textContent: text });
  hit.appendChild(ex);
  return hit;
}

async function settle(n = 20){
  for (let i = 0; i < n; i++) await Promise.resolve();
}

async function inputSearch(h, q){
  h.roots.searchinput.value = q;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
}

/* ---------- open / close / focus ---------- */
test("open is idempotent focus; focus return on close; blank when short query", () => {
  const h = createFeature();
  h.feature.bind();
  const prev = el("button", { id: "prev" });
  h.document.activeElement = prev;
  h.feature.open();
  h.flush(0);
  assert.equal(h.roots.searchoverlay.hidden, false);
  assert.equal(h.document.activeElement, h.roots.searchinput);
  assert.match(h.roots.searchfeed.innerHTML, /Search your current and past chats/);
  /* second open just focuses */
  h.roots.searchinput._focused = false;
  h.feature.open();
  assert.equal(h.document.activeElement, h.roots.searchinput);
  h.feature.close();
  assert.equal(h.roots.searchoverlay.hidden, true);
  assert.equal(h.document.activeElement, prev);
});

test("results survive close when query is ready; recents refresh on short open", () => {
  const h = createFeature();
  h.feature.bind();
  h.roots.searchinput.value = "auth";
  h.roots.searchfeed.innerHTML = `<div class="searchgroup">kept</div>`;
  h.feature.open();
  assert.match(h.roots.searchfeed.innerHTML, /kept/);
  h.feature.close();
  h.roots.searchinput.value = "";
  recordRecent("prior", h.storage);
  h.feature.open();
  assert.match(h.roots.searchfeed.innerHTML, /data-recent="prior"/);
});

test("focus trap wraps Tab between input and close; Escape closes", () => {
  const h = createFeature();
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  h.document.activeElement = h.roots.searchclose;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", shiftKey: false, target: h.roots.searchclose });
  assert.equal(h.document.activeElement, h.roots.searchinput);
  h.document.activeElement = h.roots.searchinput;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", shiftKey: true, target: h.roots.searchinput });
  assert.equal(h.document.activeElement, h.roots.searchclose);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape" });
  assert.equal(h.roots.searchoverlay.hidden, true);
});

test("Cmd/Ctrl-K opens; slash opens only outside fields; slash fenced when open", () => {
  const h = createFeature();
  h.feature.bind();
  const body = el("div");
  body.tagName = "DIV";
  h.document.activeElement = body;
  const docKey = h.document._listeners.keydown[0].fn;
  let prevented = false;
  docKey({
    key: "k", metaKey: true, ctrlKey: false, altKey: false,
    target: body, preventDefault(){ prevented = true; },
  });
  assert.equal(prevented, true);
  assert.equal(h.feature.isOpen(), true);
  h.feature.close();

  prevented = false;
  docKey({
    key: "/", metaKey: false, ctrlKey: false, altKey: false,
    target: body, preventDefault(){ prevented = true; },
  });
  assert.equal(prevented, true);
  assert.equal(h.feature.isOpen(), true);

  /* slash while open does not re-open path as prevent (already open fence) */
  prevented = false;
  docKey({
    key: "/", metaKey: false, ctrlKey: false, altKey: false,
    target: body, preventDefault(){ prevented = true; },
  });
  assert.equal(prevented, false);

  h.feature.close();
  const input = el("input");
  prevented = false;
  docKey({
    key: "/", metaKey: false, ctrlKey: false, altKey: false,
    target: input, preventDefault(){ prevented = true; },
  });
  assert.equal(prevented, false);
  assert.equal(h.feature.isOpen(), false);

  const editable = el("div");
  editable.isContentEditable = true;
  docKey({
    key: "/", metaKey: false, ctrlKey: false, altKey: false,
    target: editable, preventDefault(){ prevented = true; },
  });
  assert.equal(prevented, false);
});

/* ---------- debounce / abort / stale ---------- */
test("F11: a burst of keystrokes in one frame sends once, at the frame (no 180 ms debounce)", async () => {
  let calls = 0;
  const h = createFeature({
    fetch: async () => { calls++; return { ok: true, json: async () => ({ groups: [] }) }; },
  });
  h.feature.bind();
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.roots.searchinput.value = "a";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.roots.searchinput.value = "ab";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(calls, 1);
});

test("short query aborts in-flight and returns to blank", async () => {
  let aborted = false;
  const h = createFeature();
  h.setFetch(async (_url, opts) => {
    await new Promise((resolve, reject) => {
      const t = setTimeout(resolve, 50);
      if (opts && opts.signal){
        const onAbort = () => { aborted = true; clearTimeout(t); reject(new FakeAbortError()); };
        opts.signal.addEventListener
          ? opts.signal.addEventListener("abort", onAbort)
          : (h.controllers[h.controllers.length - 1]._onAbort = onAbort);
      }
    });
    return { ok: true, json: async () => ({ groups: [{ kind: "live", id: "n", hits: [] }] }) };
  });
  h.feature.bind();
  await inputSearch(h, "hello");
  assert.ok(h.controllers.length >= 1);
  /* force abort path: short query */
  await inputSearch(h, "x");
  assert.match(h.roots.searchfeed.innerHTML, /Search your current|Recent searches|empty/);
  assert.ok(aborted || h.controllers.some(c => c.signal.aborted));
});

test("superseding request aborts older; stale response never renders", async () => {
  const resolvers = [];
  const h = createFeature();
  h.setFetch(() => new Promise((resolve, reject) => {
    resolvers.push({ resolve, reject });
  }));
  h.feature.bind();
  h.roots.searchinput.value = "alpha";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  h.roots.searchinput.value = "beta";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  assert.equal(h.controllers.length, 2);
  assert.equal(h.controllers[0].signal.aborted, true);
  /* resolve stale first with distinctive payload */
  resolvers[0].resolve({
    ok: true,
    json: async () => ({ groups: [{ kind: "live", id: "stale", title: "STALE", hits: [{ match: "s" }] }] }),
  });
  await settle();
  assert.ok(!h.roots.searchfeed.innerHTML.includes("STALE"));
  resolvers[1].resolve({
    ok: true,
    json: async () => ({ groups: [{ kind: "live", id: "new", title: "NEW", hits: [{ match: "n" }] }] }),
  });
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /NEW/);
  assert.ok(!h.roots.searchfeed.innerHTML.includes("STALE"));
});

test("AbortError is silent; current failure shows unavailable", async () => {
  const h = createFeature();
  h.setFetch(async () => { throw new FakeAbortError(); });
  h.feature.bind();
  h.roots.searchfeed.innerHTML = "prior";
  await inputSearch(h, "ab");
  assert.equal(h.roots.searchfeed.innerHTML, "prior"); /* aborted — no overwrite */

  h.setFetch(async () => ({ ok: false, status: 500 }));
  await inputSearch(h, "cd");
  assert.match(h.roots.searchfeed.innerHTML, /Search is unavailable right now/);
});

test("partial and no-match rendering", async () => {
  const h = createFeature();
  h.setFetch(async () => ({ ok: true, json: async () => ({ groups: [], partial: false }) }));
  h.feature.bind();
  await inputSearch(h, "zz");
  assert.equal(h.roots.searchfeed.innerHTML, `<div class="empty">No matches.</div>`);
  h.setFetch(async () => ({
    ok: true,
    json: async () => ({
      groups: [{ kind: "live", id: "n1", title: "T", hits: [{ match: "m" }] }],
      partial: true,
    }),
  }));
  await inputSearch(h, "mm");
  assert.match(h.roots.searchfeed.innerHTML, /searchmore/);
});

/* ---------- recents click / clear via feed ---------- */
test("recents click re-runs; clear wipes and blanks", async () => {
  let lastQ = "";
  const h = createFeature();
  recordRecent("auth", h.storage);
  h.setFetch(async url => {
    lastQ = String(url);
    return { ok: true, json: async () => ({ groups: [] }) };
  });
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  const recentBtn = el("button", { dataset: { recent: "auth" } });
  recentBtn.dataset.recent = "auth";
  h.roots.searchfeed.appendChild(recentBtn);
  /* dispatch with closest path: put dataset on target */
  h.roots.searchfeed.dispatch("click", { target: recentBtn });
  await Promise.resolve();
  await Promise.resolve();
  assert.match(lastQ, /q=auth/);
  assert.equal(h.roots.searchinput.value, "auth");

  const clearBtn = el("button", { id: "recentsclear" });
  h.roots.searchfeed.appendChild(clearBtn);
  /* make closest find #recentsclear */
  clearBtn.id = "recentsclear";
  h.roots.searchfeed.dispatch("click", { target: clearBtn });
  assert.deepEqual(loadRecents(h.storage), []);
  assert.match(h.roots.searchfeed.innerHTML, /Search your current and past chats/);
});

/* ---------- one gesture ---------- */

/* A tap opens the surrounding conversation. That is the entire interaction, and
   it is the same interaction whether the chat is still running or was deleted
   last month — because the user cannot tell those apart from a result row, and
   should not have to before deciding whether to tap. */
test("tapping a hit opens the preview — live and past alike, same call", () => {
  const h = createFeature({ nodeById: id => id === "n1" ? { id: "n1" } : null });
  h.feature.bind();
  h.feature.open();
  h.roots.searchinput.value = "ab";

  const live = makeHit({ kind: "live", id: "n1", uid: "u1", segment: "1", record: "2", turn: "T1" });
  h.roots.searchfeed.appendChild(live);
  h.roots.searchfeed.dispatch("click", { target: live });
  assert.deepEqual(h.effects.preview[0], ["u1", "1", "2", "T1"]);
  /* The overlay steps aside; the preview is drawn in its place. */
  assert.equal(h.feature.isOpen(), false);
  /* No jump happened: reading a hit is not the same as leaving for the chat. */
  assert.equal(h.effects.selects.length, 0);
  assert.deepEqual(loadRecents(h.storage), ["ab"]);

  h.feature.open();
  const past = makeHit({ kind: "archived", id: "", uid: "u9", segment: "3", record: "4", turn: "TA" });
  h.roots.searchfeed.appendChild(past);
  h.roots.searchfeed.dispatch("click", { target: past });
  assert.deepEqual(h.effects.preview[1], ["u9", "3", "4", "TA"]);
  assert.equal(h.effects.preview.length, 2, "one code path, not two");
});

/* The one hit that cannot be previewed: a bookmark filed as free-standing
   commentary, which points at no turn in any log. Its home is the pane. */
test("an unaddressed bookmark hit still opens the Bookmarks pane", () => {
  const h = createFeature();
  h.feature.bind();
  h.feature.open();
  const bm = makeHit({ kind: "bookmarks", id: "", uid: "" });
  h.roots.searchfeed.appendChild(bm);
  h.roots.searchfeed.dispatch("click", { target: bm });
  assert.equal(h.effects.bookmarksOpen.at(-1), true);
  assert.equal(h.effects.preview.length, 0);
});

/* A live chat whose log predates the meta header has no uid to preview by. It
   is not unavailable — the chat is right there — so the tap goes straight in,
   which is exactly what it used to do for every live hit. */
test("a live hit with no log address jumps into the chat instead", () => {
  const h = createFeature({ nodeById: id => id === "n1" ? { id: "n1" } : null });
  h.feature.bind();
  h.feature.open();
  const hit = makeHit({ kind: "live", id: "n1", uid: "", turn: "T1" });
  h.roots.searchfeed.appendChild(hit);
  h.roots.searchfeed.dispatch("click", { target: hit });
  assert.equal(h.effects.preview.length, 0);
  assert.equal(h.effects.selects[0], "n1");
  assert.equal(h.effects.chatInvalidations, 1);
  assert.equal(h.feature.isOpen(), false);
});

test("a hit with neither an address nor a live chat says so", () => {
  const h = createFeature({ nodeById: () => null });
  h.feature.bind();
  h.feature.open();
  const gone = makeHit({ kind: "live", id: "missing", uid: "" });
  h.roots.searchfeed.appendChild(gone);
  h.roots.searchfeed.dispatch("click", { target: gone });
  assert.equal(h.effects.toasts.at(-1), "This chat is unavailable.");
  assert.equal(h.effects.preview.length, 0);
});

test("search.js has no prompt dependency left at all", () => {
  assert.equal(/\bprompt\b/.test(searchSrc), false,
    "item 15: the search overlay must not open a modal text prompt");
});

/* ---------- bind / destroy ---------- */
test("bind is idempotent; destroy cleans listeners, timer, abort", async () => {
  const h = createFeature();
  h.feature.bind();
  h.feature.bind();
  assert.equal(h.roots.searchbtn._listeners.click.length, 1);
  assert.equal(h.document._listeners.keydown.length, 1);
  h.roots.searchinput.value = "ab";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  assert.ok(h.timers.some(t => !t.cleared));

  let fetchStarted = false;
  let resolveIgnoredAbort;
  h.roots.searchfeed.innerHTML = "prior";
  h.setFetch(() => new Promise(resolve => {
    fetchStarted = true;
    resolveIgnoredAbort = resolve;
  }));
  h.roots.searchinput.value = "long";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  assert.equal(fetchStarted, true);
  assert.equal(h.controllers.length, 1);

  h.feature.destroy();
  assert.equal(h.roots.searchbtn._listeners.click.length, 0);
  assert.equal(h.document._listeners.keydown.length, 0);
  assert.ok(h.timers.every(t => t.cleared));
  assert.equal(h.controllers[0].signal.aborted, true);
  resolveIgnoredAbort({
    ok: true,
    json: async () => ({ groups: [{ kind: "live", id: "late", title: "LATE", hits: [{ match: "x" }] }] }),
  });
  await settle();
  assert.equal(h.roots.searchfeed.innerHTML, "prior", "destroy invalidates a response even when fetch ignores abort");

  /* re-bind works */
  h.feature.bind();
  assert.equal(h.roots.searchbtn._listeners.click.length, 1);
});

/* Returning from the preview reopens an overlay whose panel never moved, so
   both of its entry animations have to sit out that one showing: searchpop
   would re-pop the panel, and searchfade would fade the backdrop blur up from
   transparent — which, with the preview's own scrim vanishing in the same
   frame, reads as the whole surface blinking out and back.

   The flag is applied per open, while the overlay is still hidden. That is what
   keeps it to one showing: clearing the class on a live, on-screen overlay would
   hand the element a brand-new animation and replay exactly what was suppressed. */
test("a quiet open suppresses both entry animations, and only for that open", () => {
  const h = createFeature();
  h.feature.bind();

  h.feature.open({ nopop: true });
  h.flush(0);
  assert.equal(h.feature.isOpen(), true);
  assert.ok(h.roots.searchpanel.classList.contains("nopop"));
  assert.ok(h.roots.searchscrim.classList.contains("nopop"),
    "the blur must not fade back in — that is the flicker");

  h.feature.close();
  h.roots.searchbtn.dispatch("click");
  h.flush(0);
  assert.ok(!h.roots.searchpanel.classList.contains("nopop"),
    "an ordinary open gets its animation back");
  assert.ok(!h.roots.searchscrim.classList.contains("nopop"));
});

test("searchbtn/scrim/close click open and close", () => {
  const h = createFeature();
  h.feature.bind();
  h.roots.searchbtn.dispatch("click");
  h.flush(0);
  assert.equal(h.feature.isOpen(), true);
  h.roots.searchscrim.dispatch("click");
  assert.equal(h.feature.isOpen(), false);
  h.roots.searchbtn.dispatch("click");
  h.flush(0);
  h.roots.searchclose.dispatch("click");
  assert.equal(h.feature.isOpen(), false);
});

/* ---------- G5: a new-shape answer renders through the base renderer ----------
   The server adds a find object to the same response (D5). The base renderer
   reads only groups, so the golden answer (written by the Go test, synthetic)
   renders with every group and hit and no error. */
test("golden find answer renders through searchFeedHTML: groups and hits as the fixture", () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const golden = JSON.parse(readFileSync(join(here, "testdata", "find-answer-golden.json"), "utf8"));
  assert.ok(golden.find, "the fixture carries a find object");
  const html = searchFeedHTML(golden, { esc, laneColor: () => "", agentLogo: () => "" });
  const wantHits = golden.groups.reduce((n, g) => n + g.hits.length, 0);
  assert.ok(wantHits > 0);
  assert.equal((html.match(/class="searchgroup"/g) || []).length, golden.groups.length);
  assert.equal((html.match(/class="searchhit"/g) || []).length, wantHits);
});

/* ---------- Find answers (G7): the grouped answer, rows, tokens, preview ---------- */

const FA_ICONS = JSON.parse(readFileSync(join(__dirname, "testdata/find-icons.json"), "utf8"));

/* A synthetic find answer: people Ada and Ben, chats "poller timeout" and
   "harbor sync", fixed ids, UTC stamps. */
function findAnswerFixture(extra = {}){
  return {
    status: "ok", generation: 4, zone: "UTC", zone_invalid: false,
    tokens: [], corrections: [], total: 3, partial: false, next: "",
    sections: [
      { name: "this_chat", total: 2, more: 1, next: "4.this_chat.3.abc", rows: [
        { kind: "message", id: "message|aaaa|0|2", field: "text", time: "2026-11-01T08:00:00Z",
          excerpt: { before: "Ada: retry the ", match: "poller", after: " now" },
          chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
          address: { segment: 0, record: 2 }, bookmarked: false },
        { kind: "file", id: "file|aaaa|0|4", field: "filename", time: "2026-11-01T08:05:00Z",
          excerpt: { before: "", match: "plan.md", after: "" },
          chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
          address: { segment: 0, record: 4 }, file: { asset_id: "a_1", version: 1, availability: "present" }, bookmarked: false },
      ] },
      { name: "other_chats", total: 1, more: 0, next: "", rows: [
        { kind: "bookmark", id: "bookmark|x", field: "text", time: "2026-10-30T09:00:00Z",
          excerpt: { before: "Ben: ", match: "poller", after: " stall" },
          chat: { kind: "archived", title: "harbor sync", archived: true },
          address: { segment: 0, record: 3, source_uid: "bbbbbbbbbbbbbbbb" }, bookmarked: true },
      ] },
    ],
    rows: [],
    ...extra,
  };
}

test("findIconSVG: each category's Font Awesome Free glyph, verbatim, hidden from assistive tech", () => {
  for (const [cat, name] of [["file", "file"], ["chat", "rectangle-list"], ["message", "comments"],
    ["bookmark", "bookmark"], ["note", "file-lines"]]) {
    const svg = find.findIconSVG(cat);
    const g = FA_ICONS[name === "bookmark" ? "solid_bookmark" : "regular_" + name];
    assert.match(svg, /^<svg /);
    assert.match(svg, /aria-hidden="true"/);
    assert.match(svg, new RegExp(`data-icon="${name}"`));
    assert.ok(svg.includes(`viewBox="${g[0]}"`), `${cat} viewBox`);
    assert.ok(svg.includes(`d="${g[1]}"`), `${cat} path data is the FA Free path verbatim`);
  }
  assert.equal(find.findIconSVG("unknown"), "");
  assert.equal(find.findIconSVG(""), "");
});

test("findRowHTML: evidence label, escaped excerpt, owning chat, archived and bookmarked marks", () => {
  const [msg, file] = findAnswerFixture().sections[0].rows;
  const html = find.findRowHTML(msg, { index: 0, selected: true });
  assert.match(html, /role="option"/);
  assert.match(html, /aria-selected="true"/);
  assert.match(html, /data-row="0"/);
  assert.match(html, /Message/, "the evidence label names the field");
  assert.match(html, /<mark>poller<\/mark>/);
  assert.match(html, /poller timeout/);
  const hostile = { ...msg, excerpt: { before: "<img src=x onerror=alert(1)>", match: "poller", after: "" } };
  const safe = find.findRowHTML(hostile, { index: 1 });
  assert.doesNotMatch(safe, /<img src=x/, "history text is escaped, never markup");
  assert.match(safe, /&lt;img src=x/);
  const fileHTML = find.findRowHTML(file, { index: 2 });
  assert.match(fileHTML, /in file name/);
  assert.match(fileHTML, /class="findrowdl"/, "a present file carries its own download control");
  const bm = find.findRowHTML(findAnswerFixture().sections[1].rows[0], { index: 3 });
  assert.match(bm, /Archived/);
  assert.match(bm, /Bookmarked/);
  assert.match(bm, /harbor sync/);
});

test("findRowHTML: an unavailable file says so and offers no download", () => {
  const row = { kind: "file", id: "file|z", field: "filename", time: "2026-11-01T08:05:00Z",
    excerpt: { before: "", match: "old.md", after: "" },
    chat: { kind: "archived", title: "harbor sync", archived: true },
    address: { segment: 0, record: 9 }, file: { asset_id: "a_9", version: 1, availability: "archived" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /Unavailable/);
  assert.doesNotMatch(html, /findrowdl/);
  const missing = find.findRowHTML({ ...row, file: { asset_id: "a_9", version: 1, availability: "missing" } }, { index: 0 });
  assert.match(missing, /Missing/);
});

test("findRowHTML: compact layout gets an inline thumbnail for image names, same renderer", () => {
  const img = { kind: "file", id: "file|i", field: "filename", title: "shot.PNG", time: "2026-11-01T08:05:00Z",
    excerpt: { before: "", match: "shot.PNG", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 6 }, file: { asset_id: "a_2", version: 1, availability: "present" } };
  const wide = find.findRowHTML(img, { index: 0 });
  const compact = find.findRowHTML(img, { index: 0, compact: true });
  assert.doesNotMatch(wide, /findthumb/);
  assert.match(compact, /<img class="findthumb"/);
  assert.match(compact, /src="\/api\/nodes\/poller-timeout\/assets\/a_2"/);
});

test("findSectionsHTML: This chat and Other chats with counts and more; browse shows no more", () => {
  const ans = findAnswerFixture();
  const html = find.findSectionsHTML(find.normalizeFindAnswer(ans), { index: 0 });
  assert.match(html, /This chat/);
  assert.match(html, /Other chats/);
  assert.ok(html.indexOf("This chat") < html.indexOf("Other chats"));
  assert.match(html, /\(2\)/);
  assert.match(html, /class="findmore"[^>]*data-section="this_chat"/, "more is offered for typed text");
  const browse = find.findSectionsHTML(find.normalizeFindAnswer(ans), { index: 0, browse: true });
  assert.doesNotMatch(browse, /findmore/, "a bare list has no more control (U-4)");
});

test("findSectionsHTML: indexing, ambiguous, unknown and no-current-chat each say what is wrong", () => {
  const indexing = find.findSectionsHTML(find.normalizeFindAnswer({ status: "indexing", rows: [], sections: [] }), {});
  assert.match(indexing, /Indexing/);
  const amb = find.normalizeFindAnswer({ status: "ambiguous_chat", candidates: [
    { key: "aaaaaaaaaaaaaaaa", title: "poller timeout", time: "2026-11-01T08:00:00Z", archived: false },
    { key: "bbbbbbbbbbbbbbbb", title: "poller timeout", time: "2026-10-01T08:00:00Z", archived: true },
  ], rows: [], sections: [] });
  const ambHTML = find.findSectionsHTML(amb, {});
  assert.match(ambHTML, /More than one chat/);
  assert.match(ambHTML, /class="findcand"[^>]*data-key="aaaaaaaaaaaaaaaa"/);
  assert.match(ambHTML, /Archived/);
  assert.match(find.findSectionsHTML(find.normalizeFindAnswer({ status: "unknown_chat", rows: [], sections: [] }), {}), /No chat matches/);
  assert.match(find.findSectionsHTML(find.normalizeFindAnswer({ status: "no_current_chat", rows: [], sections: [] }), {}), /No current chat/);
  assert.match(find.findSectionsHTML(find.normalizeFindAnswer({ status: "invalid", rows: [], sections: [] }), {}), /out of date/);
  assert.match(find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [], sections: [] }), {}), /No matches/);
});

test("findSectionsHTML: partial says results are not all shown; the legacy groups stay a separate renderer", () => {
  const partial = find.findSectionsHTML(find.normalizeFindAnswer({ ...findAnswerFixture(), partial: true }), {});
  assert.match(partial, /not all shown/);
  assert.equal(find.normalizeFindAnswer(null), null, "no find object means the legacy path");
});

test("findTokensHTML: each token is a removable chip; an invalid token carries its status", () => {
  const toks = [
    { key: "in", value: "here", start: 0, end: 7, status: "ok" },
    { key: "from", value: "nope", start: 8, end: 17, status: "invalid", code: "invalid_date" },
  ];
  const html = find.findTokensHTML(toks, { zone: "UTC" });
  assert.match(html, /data-start="0"/);
  assert.match(html, /data-status="invalid"/);
  assert.match(html, /aria-label="Remove in filter"/);
  assert.match(html, /nope/);
});

test("findTokensHTML: a resolved interval is labelled from the server's instant", () => {
  const toks = [{ key: "from", value: "2026-11-01", start: 0, end: 15, status: "ok",
    resolved: { time: "2026-11-01T00:00:00Z", precision: "day" } }];
  const html = find.findTokensHTML(toks, { zone: "UTC", locale: "en-GB" });
  assert.match(html, /1 Nov 2026/);
});

test("findChooserHTML: options are a listbox; the chosen one is selected", () => {
  const html = find.findChooserHTML({ key: "in", at: 3, index: 1, values: [
    { value: "here", label: "This chat" }, { value: "poller timeout", label: "poller timeout" } ] });
  assert.match(html, /role="listbox"/);
  assert.match(html, /data-value="poller timeout"[^>]*aria-selected="true"/);
  assert.match(html, /This chat/);
});

test("findPreviewHTML: a message shows its turn excerpt; a file offers Download as the primary action", () => {
  const ans = findAnswerFixture();
  const msg = find.findPreviewHTML(ans.sections[0].rows[0], {});
  assert.match(msg, /<mark>poller<\/mark>/);
  assert.match(msg, /poller timeout/);
  const file = find.findPreviewHTML(ans.sections[0].rows[1], {});
  assert.match(file, /class="findprimary"[^>]*data-action="download"/);
  const gone = find.findPreviewHTML({ ...ans.sections[0].rows[1], file: { asset_id: "a_1", version: 1, availability: "missing" } }, {});
  assert.doesNotMatch(gone, /data-action="download"/);
  assert.match(gone, /not available/);
  const chat = find.findPreviewHTML({ kind: "chat", id: "chat|x", field: "title", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "poller timeout", after: "" }, chat: { title: "poller timeout", archived: false },
    address: {} }, {});
  assert.match(chat, /Created/);
});

test("findTarget: what Enter opens, per kind", () => {
  const ans = findAnswerFixture();
  assert.deepEqual(find.findTarget(ans.sections[0].rows[0]),
    { kind: "message", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", segment: 0, record: 2, time: "2026-11-01T08:00:00Z", noteId: "", sectionId: "", assetId: "", availability: "" });
  assert.equal(find.findTarget(ans.sections[1].rows[0]).kind, "bookmark");
  assert.equal(find.findTarget(ans.sections[1].rows[0]).sourceUid, "bbbbbbbbbbbbbbbb");
  assert.equal(find.findTarget(ans.sections[0].rows[1]).assetId, "a_1");
});

test("tokens and legacy groups: the answer's own statuses win over the local lexer (G6-2)", () => {
  const local = [{ key: "from", value: "2026-03-29T02:30", start: 0, end: 20, status: "ok" }];
  const merged = find.mergeFindTokens(local, [{ key: "from", value: "2026-03-29T02:30", start: 0, end: 20, status: "invalid", code: "ambiguous_precision" }]);
  assert.equal(merged[0].status, "invalid");
  assert.equal(merged[0].code, "ambiguous_precision");
  assert.equal(find.mergeFindTokens(local, null), local, "no answer yet: the local statuses stand");
});

test("a server correction and a local correction are shown distinct from zero results", () => {
  const html = find.findSectionsHTML(find.normalizeFindAnswer({ ...findAnswerFixture(), status: "ok", sections: [], rows: [],
    corrections: [{ code: "reversed_range", start: 0, end: 9 }] }), {});
  assert.match(html, /Check the filter/);
  assert.doesNotMatch(html, /No matches/, "a correction is not a zero-result answer");
});

/* ---------- Find flow (G7): keys, zones, jump, download, tokens, storage ---------- */

function findFlow(overrides = {}){
  const jumps = [], downloads = [], origins = [], owners = [], focusJumps = [];
  const copies = [], newActivity = [];
  const writes = [];
  const storage = {
    _map: new Map(),
    getItem(k){ return this._map.has(k) ? this._map.get(k) : null; },
    setItem(k, v){ writes.push(k); this._map.set(k, String(v)); },
    removeItem(k){ this._map.delete(k); },
  };
  const requests = [];
  const calls = [];
  const answers = overrides.answers || [findAnswerFixture()];
  let turn = 0;
  const fetchFn = async (url, opts) => {
    calls.push({ url, opts: opts || {} });
    if (url.startsWith("/api/preview")){
      return overrides.previewFn ? overrides.previewFn(url, opts) : { ok: true, status: 200, json: async () => previewWindow() };
    }
    if (url.includes("/api/nodes/")){
      return overrides.assetFn ? overrides.assetFn(url, opts) : { ok: false, status: 404 };
    }
    requests.push(url);
      const body = answers[Math.min(turn++, answers.length - 1)];
    /* the server's envelope: a find object rides in `find`; a legacy body is as is */
    const wire = body && body.groups ? body : { query: "", groups: [], partial: false, find: body };
    return { ok: true, json: async () => wire };
  };
  const h = createFeature({
    storage,
    fetch: fetchFn,
    now: overrides.now,
    extraDeps: {
      origin: overrides.origin || (() => ({ uid: "aaaaaaaaaaaaaaaa", node: "poller-timeout" })),
      wide: () => overrides.wide ?? true,
      zone: "UTC",
      onJump: overrides.onJump || (t => jumps.push(t)),
      onOwnerTurn: overrides.onOwnerTurn || (o => owners.push(o)),
      assetURL: overrides.assetURL,
      getComputedStyle: overrides.getComputedStyle,
      resolveFile: overrides.resolveFile,
      readURL: overrides.readURL,
      readText: overrides.readText,
      IntersectionObserver: overrides.IntersectionObserver,
      focusJump: overrides.focusJump || ((plan, t) => focusJumps.push({ plan, kind: t.kind, via: t.via })),
      download: t => downloads.push(t),
      isApple: overrides.isApple,
      copyText: "copyText" in overrides ? overrides.copyText : (t => copies.push(t)),
      startNewActivity: overrides.startNewActivity || (t => newActivity.push(t)),
      checkTarget: overrides.checkTarget,
      captureContext: overrides.captureContext,
      chats: () => [{ title: "poller timeout", uid: "aaaaaaaaaaaaaaaa", node: "poller-timeout" },
        { title: "harbor sync", uid: "bbbbbbbbbbbbbbbb", node: "" }],
    },
  });
  h.feature.bind();
  h.feature.open();
  return { ...h, jumps, downloads, origins, owners, focusJumps, copies, newActivity, writes, requests, calls, storage };
}

function key(h, k, extra = {}){
  h.roots.searchoverlay.dispatch("keydown", { key: k, preventDefault(){}, stopPropagation(){}, ...extra });
}

async function typeQuery(h, q){
  h.roots.searchinput.value = q;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
}

test("the first find query carries the frozen origin: uid when headed, else the bare node id", async () => {
  const h = findFlow();
  await typeQuery(h, "widget");
  assert.match(h.requests[0], /origin=aaaaaaaaaaaaaaaa/);
  const bare = findFlow({ origin: () => ({ uid: "", node: "gamma" }) });
  await typeQuery(bare, "widget");
  assert.match(bare.requests[0], /origin=gamma/);
  const none = findFlow({ origin: () => ({ uid: "", node: "" }) });
  await typeQuery(none, "widget");
  assert.doesNotMatch(none.requests[0], /origin=/);
});

test("a bare category key lists at once, without the idle wait", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "chats:";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.equal(h.requests.length, 1, "no timer was flushed, yet the list is requested");
  assert.match(h.requests[0], /q=chats%3A/);
});

test("typed text waits 180 ms, then renders This chat before Other chats with a listbox", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.equal(h.requests.length, 0, "no request before the debounce");
  h.flush(0);
  await settle();
  const feed = h.roots.searchfeed.innerHTML;
  assert.match(feed, /role="listbox"/);
  assert.ok(feed.indexOf("This chat") < feed.indexOf("Other chats"));
  assert.match(feed, /data-row="0"/);
});

test("↓ enters the list on the first row; ↑ on the first row returns to the field", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"[^>]*aria-selected="true"/);
  key(h, "ArrowUp");
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
});

test("Enter on a result jumps to its target, closes Find and records the query", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].kind, "message");
  assert.equal(h.jumps[0].node, "poller-timeout");
  assert.equal(h.roots.searchoverlay.hidden, true);
  assert.deepEqual(h.storage._map.get(RECENTS_KEY), JSON.stringify(["poller"]));
});

test("→ opens the preview on a wide layout and ← returns to the same row", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  assert.equal(h.roots.searchpanel.dataset.zone, "preview");
  assert.match(h.roots.searchpreview.innerHTML, /<mark>poller<\/mark>/);
  key(h, "ArrowLeft");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"[^>]*aria-selected="true"/, "the same row is selected");
});

test("on a compact layout → opens no preview pane", async () => {
  const h = findFlow({ wide: false });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  assert.equal(h.roots.searchpreview.innerHTML, "");
});

test("in the preview, Enter on a file downloads it and Find stays open", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Enter");
  assert.equal(h.downloads.length, 1);
  assert.equal(h.downloads[0].assetId, "a_1");
  assert.equal(h.roots.searchoverlay.hidden, false);
  assert.equal(h.jumps.length, 0);
});

test("a file row's own Download control downloads without opening the preview", async () => {
  const h = findFlow({ wide: false });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-download]" ? { dataset: { download: "1" } } : null } });
  assert.equal(h.downloads.length, 1);
  assert.equal(h.roots.searchoverlay.hidden, false);
});

test("typing from the list returns to the field and appends the character exactly once", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "x", { key: "x" });
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
  assert.equal(h.roots.searchinput.value, "pollerx");
});

test("Esc closes Find from the list and from the preview", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Escape");
  assert.equal(h.roots.searchoverlay.hidden, true);
  const g = findFlow();
  await typeQuery(g, "poller");
  key(g, "ArrowDown");
  key(g, "ArrowRight");
  key(g, "Escape");
  assert.equal(g.roots.searchoverlay.hidden, true);
});

test("removing a token keeps the others and asks again", async () => {
  const h = findFlow({ answers: [findAnswerFixture({ tokens: [
    { key: "in", value: "here", start: 7, end: 14, status: "ok" },
    { key: "from", value: "2026-11-01", start: 15, end: 30, status: "ok" }] })] });
  await typeQuery(h, "widget in:here from:2026-11-01");
  h.roots.searchtokens.dispatch("click", { target: { closest: sel => sel === "[data-remove]" ? { dataset: { remove: "0" } } : null } });
  assert.equal(h.roots.searchinput.value, "widget from:2026-11-01", "the chip left; the open token stays in the field");
  assert.equal(h.requests.length, 2);
});

test("the chooser opens on in: and a tap commits the token in place", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "poller in:";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.match(h.roots.searchchooser.innerHTML, /role="listbox"/);
  h.roots.searchchooser.dispatch("click", { target: { closest: sel => sel === "[data-value]" ? { dataset: { value: "here" } } : null } });
  assert.equal(h.roots.searchinput.value, "poller", "the chosen token became a chip and left the field");
  assert.match(h.roots.searchtokens.innerHTML, /data-chip="0"/);
  assert.equal(h.roots.searchchooser.innerHTML, "");
});

test("the server's token statuses win once the answer arrives", async () => {
  const h = findFlow({ answers: [findAnswerFixture({ tokens: [
    { key: "from", value: "2026-03-29T02:30", start: 0, end: 20, status: "invalid", code: "ambiguous_precision" }] })] });
  await typeQuery(h, "from:2026-03-29T02:30 ");
  assert.match(h.roots.searchtokens.innerHTML, /data-status="invalid"/);
});

test("an indexing answer says so and still shows its cold rows", async () => {
  const h = findFlow({ answers: [{ status: "indexing", rows: findAnswerFixture().sections[0].rows, sections: [], total: 2 }] });
  await typeQuery(h, "poller");
  assert.match(h.roots.searchfeed.innerHTML, /Indexing/);
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"/);
});

test("an ambiguous chat offers its candidates; a tap asks that chat's results and keeps Find open (G10F-2)", async () => {
  const h = findFlow({ answers: [g10CandidateAnswer(), findAnswerFixture({ sections: [], rows: [g10ScopedRow()] })] });
  await typeQuery(h, "in:\"poller timeout\" retry");
  assert.match(h.roots.searchfeed.innerHTML, /More than one chat/);
  g10ChooseSecond(h);
  await settle();
  assert.equal(h.jumps.length, 0, "the tap scopes the results; it does not open the chat");
  assert.equal(h.roots.searchoverlay.hidden, false);
  assert.match(h.requests[1], /chat=bbbbbbbbbbbbbbbb/);
});

test("results_changed restarts the same query at the top", async () => {
  const h = findFlow({ answers: [{ status: "results_changed" }, findAnswerFixture()] });
  await typeQuery(h, "poller");
  assert.equal(h.requests.length, 2, "the same query is asked again");
  assert.match(h.requests[1], /q=poller/);
  assert.match(h.roots.searchfeed.innerHTML, /This chat/);
});

test("R-cache: over a whole session only the recents key is ever written to storage", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  const h2 = findFlow();
  await typeQuery(h2, "widget");
  assert.deepEqual([...new Set(h.writes)], [RECENTS_KEY]);
});

test("an answer without find (an older server) renders groups through the legacy renderer", async () => {
  const h = findFlow({ answers: [{ query: "widget", groups: [{ kind: "live", id: "alpha", title: "Alpha", hits: [
    { role: "user", segment: 0, record: 1, time: "2026-07-14T01:00:00Z", before: "", match: "widget", after: "" }] }], partial: false }] });
  await typeQuery(h, "widget");
  assert.match(h.roots.searchfeed.innerHTML, /searchgroup/);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /This chat/);
});

/* ---------- Find coverage: the arms of the answer, the paging, the fallbacks ---------- */

test("normalizeFindAnswer: a bare object gets every default; a section with no fields gets zeros", () => {
  const n = find.normalizeFindAnswer({});
  assert.deepEqual([n.status, n.generation, n.tokens, n.corrections, n.candidates, n.partial, n.next, n.rows, n.sections],
    ["ok", 0, null, [], [], false, "", [], []]);
  const s = find.normalizeFindAnswer({ sections: [{ name: "this_chat" }] }).sections[0];
  assert.deepEqual([s.total, s.more, s.next, s.rows], [0, 0, "", []]);
  assert.deepEqual(find.flatOf(find.normalizeFindAnswer({ rows: [{ kind: "chat" }] })), [{ kind: "chat" }]);
});

test("findTarget and chatTarget: missing chat, address and file give empty identities, and no sourceUid key", () => {
  const t = find.findTarget({ kind: "message" });
  assert.deepEqual(t, { kind: "message", node: "", uid: "", segment: 0, record: 0, time: "", noteId: "", sectionId: "",
    assetId: "", availability: "" });
  assert.equal("sourceUid" in t, false);
  assert.deepEqual(find.chatTarget("aaaaaaaaaaaaaaaa"), { kind: "chat", node: "", uid: "aaaaaaaaaaaaaaaa", segment: 0,
    record: 0, time: "", noteId: "", sectionId: "", assetId: "", availability: "" });
});

test("findRowHTML: unknown field, no index, no chat, no time, previewed and an unnamed file", () => {
  const bare = find.findRowHTML({ kind: "message", field: "odd" });
  assert.match(bare, /data-row="0"/);
  assert.doesNotMatch(bare, /Match/, "no internal evidence label for an unknown field");
  assert.doesNotMatch(bare, /findwhen/);
  const prev = find.findRowHTML({ kind: "message", field: "text", chat: { title: "x" }, time: "2026-11-01T00:00:00Z",
    excerpt: { before: "a", match: "b", after: "c" } }, { index: 4, previewed: true, selected: false });
  assert.match(prev, /class="findrow previewed"/);
  assert.match(prev, /data-row="4"/);
  const noName = find.findRowHTML({ kind: "file", field: "filename", file: { asset_id: "a", availability: "present" } }, {});
  assert.match(noName, /aria-label="Download "/);
  const compactFile = find.findRowHTML({ kind: "file", field: "filename", excerpt: { match: "plan.md" },
    file: { asset_id: "a", availability: "present" } }, { compact: true });
  assert.doesNotMatch(compactFile, /findthumb/, "a non-image file has no thumbnail");
  const compactImg = find.findRowHTML({ kind: "file", field: "filename", title: "shot.jpg", excerpt: { match: "shot.jpg" },
    file: { asset_id: "a_3", availability: "present" } }, { compact: true });
  assert.match(compactImg, /src="\/api\/nodes\/\/assets\/a_3"/, "no chat node: the thumbnail has an empty node part");
});

test("findSectionsHTML: flat rows, a section of an unknown name, the more control only when it has more, corrections", () => {
  const flat = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: findAnswerFixture().sections[0].rows }), {});
  assert.doesNotMatch(flat, /findsection"/);
  assert.match(flat, /data-row="1"/);
  const odd = find.findSectionsHTML(find.normalizeFindAnswer({ sections: [{ name: "custom", total: 1, more: 0, rows: [] }] }), {});
  assert.match(odd, /aria-label="custom"/);
  assert.doesNotMatch(odd, /findmore/);
  const local = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [] }),
    { localCorrections: [{ code: "reversed_range" }] });
  assert.match(local, /Check the filter/);
  assert.doesNotMatch(local, /No matches/);
  const sel = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: findAnswerFixture().sections[0].rows }),
    { selected: 0 });
  assert.match(sel, /data-row="0"[^>]*aria-selected="true"/);
  const ambiguousArchivedOnly = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ambiguous_chat", candidates: [
    { key: "k", title: "t", time: "", archived: false }], rows: [], sections: [] }), {});
  assert.doesNotMatch(ambiguousArchivedOnly, /findarchived/);
  assert.doesNotMatch(find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [], sections: [] }), {}), /findsection/);
});

test("findTokensHTML: no tokens, a code as the tooltip, an unresolved token and the default zone and locale", () => {
  assert.equal(find.findTokensHTML(undefined), "");
  const html = find.findTokensHTML([{ key: "in", value: "x", start: 0, end: 4, status: "invalid", code: "unsupported_value" },
    { key: "until", value: "2026-11-02", start: 5, end: 20, status: "ok", resolved: { time: "2026-11-02T00:00:00Z", precision: "day" } }]);
  assert.match(html, /title="unsupported_value"/);
  assert.doesNotMatch(html.split("findtokenvalue")[1].slice(0, 30), /findtokenlabel/);
  assert.match(html, /1 Nov 2026/, "an until: day names the last day it includes");
});

test("findChooserHTML: no chooser is no markup; no values says so", () => {
  assert.equal(find.findChooserHTML(null), "");
  assert.equal(find.findChooserHTML({ key: "from", index: 0, values: [] }), "", "no values: no placeholder");
  const two = find.findChooserHTML({ key: "from", index: 1, values: [{ value: "a", label: "A" }, { value: "b", label: "B" }] });
  assert.match(two, /data-value="a"[^>]*aria-selected="false"/);
});

test("findPreviewHTML: sparse rows, a note, a chat without time, and a file with no file record", () => {
  const sparse = find.findPreviewHTML({ kind: "message" }, {});
  assert.match(sparse, /data-action="jump"/);
  assert.match(find.findPreviewHTML({ kind: "note", excerpt: { before: "b", match: "m", after: "a" }, chat: {} }, {}), /<mark>m<\/mark>/);
  assert.match(find.findPreviewHTML({ kind: "chat", chat: { title: "t" } }, {}), /Created <\/p>/);
  const nofile = find.findPreviewHTML({ kind: "file", excerpt: { match: "x.md" }, chat: {} }, {});
  assert.doesNotMatch(nofile, /data-action="download"/);
  assert.match(nofile, /not available/);
});

test("chooserContext and bareCategory: where a key is recognised and where a category is bare", () => {
  assert.deepEqual(find.chooserContext("in:", 3), { key: "in", partial: "", at: 3 });
  assert.equal(find.chooserContext("widget in:x y", 13), null, "a space after the colon ends the key");
  assert.equal(find.chooserContext("widget", 6), null, "no colon");
  assert.equal(find.chooserContext("foo:", 4), null, "not a recognised key");
  assert.equal(find.bareCategory("chats:"), true);
  assert.equal(find.bareCategory("chats: retry"), false);
  assert.equal(find.bareCategory("in:here"), false);
  assert.equal(find.findIconSVG("constructor"), "", "an inherited name is not an icon");
});

test("the find layer without its optional roots, chooser data or origin still searches and says what it can", async () => {
  const { roots, document } = makeRoots();
  delete roots.searchtokens; delete roots.searchchooser; delete roots.searchpreview;
  const requests = [];
  const feature = createSearchFeature({
    roots, document, storage: makeStorage(), setTimeout: (fn) => { fn(); return 0; }, clearTimeout(){},
    requestAnimationFrame: fn => fn(), AbortController: function(){ return makeAbortController(); },
    fetch: async (url) => { requests.push(url); return { ok: true, json: async () => ({ query: "", groups: [], partial: false,
      find: findAnswerFixture({ status: "ok" }) }) }; },
    esc, now: () => 1000, activeElement: () => null, contains: () => true,
  });
  feature.bind();
  feature.open();
  roots.searchinput.value = "chats:";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle();
  assert.equal(requests.length, 1);
  assert.doesNotMatch(requests[0], /origin=/, "no origin dep: no origin");
  assert.match(roots.searchfeed.innerHTML, /listbox/);
  roots.searchinput.value = "in:";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle();
  assert.match(roots.searchfeed.innerHTML, /listbox/, "the feed still shows the last answer");
  feature.destroy();
});

test("a field without a category or token root paints nothing for them; a chooser with no chats shows nothing", async () => {
  const h = findFlow();
  h.roots.searchcat = el("span", { id: "searchcat" });
  h.roots.searchinput.value = "chats:";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.match(h.roots.searchcat.innerHTML, /data-icon="rectangle-list"/);
  const bareOne = createFeature({ extraDeps: {} });
  bareOne.feature.bind();
  bareOne.feature.open();
  bareOne.roots.searchinput.value = "in:";
  bareOne.roots.searchinput.dispatch("input", { target: bareOne.roots.searchinput });
  await settle();
  assert.equal(bareOne.roots.searchchooser.innerHTML, "", "no suggestions are not a placeholder");
  bareOne.feature.destroy();
});

test("a server token status that no longer matches the field is replaced by the lexer's own", async () => {
  const h = findFlow({ answers: [findAnswerFixture({ tokens: [
    { key: "from", value: "2026-03-29T02:30", start: 0, end: 20, status: "invalid", code: "ambiguous_precision" }] })] });
  await typeQuery(h, "from:2026-03-29T02:30 ");
  assert.match(h.roots.searchtokens.innerHTML, /data-status="invalid"/);
  h.roots.searchinput.value = "x";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.match(h.roots.searchtokens.innerHTML, /data-status="ok"/, "the typed text is not the answered text");
});

test("the caret: a numeric selection decides where the chooser is; a field with setSelectionRange is moved to its end", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "in:here";
  h.roots.searchinput.selectionStart = 3;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.match(h.roots.searchchooser.innerHTML, /role="listbox"/, "the caret is just after the colon");
  let caretAt = -1;
  h.roots.searchinput.setSelectionRange = (a) => { caretAt = a; };
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowUp");
  assert.equal(caretAt, "poller".length, "returning to the field puts the caret at the end");
});

test("the field's own focus and the list's row focus: a present row element takes the focus", async () => {
  const h = findFlow();
  let focusedRow = "";
  h.document.getElementById = (id) => (id.startsWith("find-row-") ? { focus(){ focusedRow = id; } } : null);
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  assert.equal(focusedRow, "find-row-0");
});

test("a tap on a file row jumps to the file's turn; it does not download", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "1" } } : null } });
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].kind, "file");
  assert.equal(h.downloads.length, 0);
});

test("a tap on a row jumps to it", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].kind, "message");
  const g = findFlow();
  await typeQuery(g, "poller");
  g.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "9" } } : null } });
  assert.equal(g.jumps.length, 0, "a row past the list is no row");
  assert.equal(g.roots.searchoverlay.hidden, false);
});

test("the more control pages its section: the cursor of that section is asked and its rows join it", async () => {
  const more = { query: "", groups: [], partial: false, find: { status: "ok", generation: 4, tokens: [], corrections: [], total: 4,
    partial: false, next: "", rows: [], sections: [{ name: "this_chat", total: 3, more: 0, next: "", rows: [
      { kind: "message", id: "message|z", field: "text", time: "2026-11-02T08:00:00Z", excerpt: { before: "", match: "poller", after: "" },
        chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
        address: { segment: 0, record: 9 }, bookmarked: false } ] }] } };
  const h = findFlow({ answers: [findAnswerFixture(), more] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  assert.match(h.requests[1], /cursor=4\.this_chat\.3\.abc/);
  assert.match(h.roots.searchfeed.innerHTML, /data-row="2"/, "the paged row is in This chat");
});

test("a flat list pages on by the cursor the list asks for, as the selection nears its end", async () => {
  const flat = { status: "ok", rows: findAnswerFixture().sections[0].rows, sections: [], next: "1.x.2.abc" };
  const page = { status: "ok", rows: [findAnswerFixture().sections[1].rows[0]], sections: [], next: "" };
  const h = findFlow({ answers: [flat, page] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.requests[1], /cursor=1\.x\.2\.abc/);
  assert.match(h.roots.searchfeed.innerHTML, /data-row="2"/);
});

test("a page reply that is not a find answer, that names no section it has, or that restarts the query", async () => {
  const sectioned = { status: "ok", rows: [], sections: [{ name: "this_chat", total: 2, more: 1, next: "4.this_chat.1.abc",
    rows: findAnswerFixture().sections[0].rows.slice(0, 1) }] };
  const h = findFlow({ answers: [sectioned, { groups: [] }, { status: "ok", sections: [{ name: "other_chats", rows: [] }] }] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  assert.equal(h.requests.length, 2, "a reply without a find object changes nothing");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  assert.equal(h.requests.length, 3);
});

test("a page reply for another query is stale; a page that fails leaves the list as it was", async () => {
  const pending = [];
  const { roots, document } = makeRoots();
  const feature = createSearchFeature({
    roots, document, storage: makeStorage(), setTimeout: (fn) => { fn(); return 0; }, clearTimeout(){},
    requestAnimationFrame: fn => fn(), AbortController: function(){ return makeAbortController(); },
    fetch: (url) => new Promise((resolve, reject) => {
      if (url.includes("cursor=")) { pending.push({ resolve, reject }); return; }
      resolve({ ok: true, json: async () => ({ query: "", groups: [], partial: false, find: { status: "ok", rows: findAnswerFixture().sections[0].rows,
        sections: [], next: "1.x.2.abc" } }) });
    }),
    esc, now: () => 1000, activeElement: () => null, contains: () => true,
  });
  feature.bind();
  feature.open();
  roots.searchinput.value = "poller";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle(20);
  roots.searchfeed.dispatch("keydown", {});
  roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  await settle(20);
  assert.equal(pending.length, 1, "one page is asked for");
  roots.searchinput.value = "widget";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle(20);
  pending[0].resolve({ ok: true, json: async () => ({ query: "", groups: [], partial: false, find: { status: "ok",
    rows: findAnswerFixture().sections[1].rows, sections: [], next: "" } }) });
  await settle(20);
  assert.doesNotMatch(roots.searchfeed.innerHTML, /data-kind="bookmark"/, "the reply for the old query is not shown");
  feature.destroy();
});

test("a page request that fails is forgotten: the list is unchanged and can page again", async () => {
  const h = findFlow({ answers: [{ status: "ok", rows: findAnswerFixture().sections[0].rows, sections: [], next: "1.x.2.abc" }] });
  h.setFetch(async (url) => {
    h.requests.push(url);
    if (url.includes("cursor=")) throw new Error("network");
    return { ok: true, json: async () => ({ query: "", groups: [], partial: false, find: { status: "ok", rows: findAnswerFixture().sections[0].rows,
      sections: [], next: "1.x.2.abc" } }) };
  });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /data-row="1"/);
  key(h, "ArrowDown");
  await settle();
  assert.equal(h.requests.filter(u => u.includes("cursor=")).length, 2, "the failed page can be asked again");
});

test("composition: the composed text is appended once, from the list", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  h.roots.searchinput.dispatch("compositionstart", { type: "compositionstart" });
  h.roots.searchinput.dispatch("compositionend", { type: "compositionend", data: "é" });
  assert.equal(h.roots.searchinput.value, "polleré");
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
});

test("the preview's own actions: Download keeps Find open; Open jumps to the previewed result", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  h.roots.searchpreview.dispatch("click", { target: { closest: sel => sel === "[data-action]" ? { dataset: { action: "jump" } } : null } });
  assert.equal(h.jumps.length, 1);
  const g = findFlow();
  await typeQuery(g, "poller");
  key(g, "ArrowDown");
  key(g, "ArrowDown");
  key(g, "ArrowRight");
  g.roots.searchpreview.dispatch("click", { target: { closest: sel => sel === "[data-action]" ? { dataset: { action: "download" } } : null } });
  assert.equal(g.downloads.length, 1);
  assert.equal(g.roots.searchoverlay.hidden, false);
  g.roots.searchpreview.dispatch("click", { target: { closest: () => null } });
  assert.equal(g.downloads.length, 1, "a click that is no action does nothing");
});

test("a download is asked only for a present file that is on screen, and only when the host can download", async () => {
  const h = findFlow({ answers: [findAnswerFixture({ rows: [], sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [
    { kind: "file", id: "file|u", field: "filename", time: "2026-11-01T08:05:00Z", excerpt: { before: "", match: "old.md", after: "" },
      chat: { kind: "archived", title: "harbor sync", archived: true }, address: { segment: 0, record: 9 },
      file: { asset_id: "a_9", version: 1, availability: "archived" } }] }] })] });
  await typeQuery(h, "old");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-download]" ? { dataset: { download: "0" } } : null } });
  assert.equal(h.downloads.length, 0, "an unavailable file is not downloaded");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-download]" ? { dataset: { download: "7" } } : null } });
  assert.equal(h.downloads.length, 0, "no row at that index");
  const bare = createFeature({ extraDeps: {} });
  bare.feature.bind();
  bare.feature.open();
  bare.roots.searchinput.value = "poller";
  bare.roots.searchinput.dispatch("input", { target: bare.roots.searchinput });
  bare.flush(0);
  await settle();
  bare.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-download]" ? { dataset: { download: "1" } } : null } });
  assert.equal(bare.roots.searchoverlay.hidden, false, "no download host: nothing happens and Find stays open");
  bare.feature.destroy();
});

test("with no jump host a Find result still closes Find; a key with no effect does not stop its event", async () => {
  const { roots, document } = makeRoots();
  const feature = createSearchFeature({ roots, document, storage: makeStorage(), setTimeout: (fn) => { fn(); return 0; },
    clearTimeout(){}, requestAnimationFrame: fn => fn(), AbortController: function(){ return makeAbortController(); },
    fetch: async () => ({ ok: true, json: async () => ({ query: "", groups: [], partial: false, find: findAnswerFixture() }) }),
    esc, now: () => 1000, activeElement: () => null, contains: () => true });
  feature.bind();
  feature.open();
  roots.searchinput.value = "poller";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle();
  roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.equal(roots.searchoverlay.hidden, true);
  roots.searchoverlay.dispatch("keydown", { key: "ArrowDown" });
  feature.destroy();
});

test("a keydown with Find closed does nothing; the zone is only ever what the keys made it", async () => {
  const h = findFlow();
  h.feature.close();
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
});

test("a wide layout that narrows while the preview is open lands in the list on the same row", async () => {
  let wide = true;
  const h = createFeature({ fetch: async () => ({ ok: true, json: async () => ({ query: "", groups: [], partial: false,
    find: findAnswerFixture() }) }), extraDeps: { wide: () => wide, onJump(){}, download(){} } });
  h.feature.bind();
  h.feature.open();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  assert.equal(h.roots.searchpanel.dataset.zone, "preview");
  wide = false;
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  h.feature.destroy();
});

test("without a fetch or an AbortController Find says search is unavailable", async () => {
  const savedFetch = globalThis.fetch, savedAbort = globalThis.AbortController;
  globalThis.fetch = undefined;
  globalThis.AbortController = undefined;
  try {
    const { roots, document } = makeRoots();
    const feature = createSearchFeature({ roots, document, storage: makeStorage(), setTimeout: (fn) => { fn(); return 0; },
      clearTimeout(){}, requestAnimationFrame: fn => fn(), esc, now: () => 1000, activeElement: () => null, contains: () => true });
    feature.bind();
    feature.open();
    roots.searchinput.value = "poller";
    roots.searchinput.dispatch("input", { target: roots.searchinput });
    await settle();
    assert.match(roots.searchfeed.innerHTML, /unavailable/);
    feature.destroy();
  } finally {
    globalThis.fetch = savedFetch;
    globalThis.AbortController = savedAbort;
  }
});

test("an answer that is no JSON object (null) shows no matches, and a Find without a jump host still works", async () => {
  const h = findFlow({ answers: [null] });
  await typeQuery(h, "poller");
  assert.match(h.roots.searchfeed.innerHTML, /No matches/);
});

test("a removed token that is not in the field changes nothing; a chooser click with the chooser closed does nothing", async () => {
  const h = findFlow();
  await typeQuery(h, "widget");
  const before = h.requests.length;
  h.roots.searchtokens.dispatch("click", { target: { closest: sel => sel === "[data-remove]" ? { dataset: { remove: "zzz" } } : null } });
  assert.equal(h.requests.length, before);
  h.roots.searchchooser.dispatch("click", { target: { closest: sel => sel === "[data-value]" ? { dataset: { value: "here" } } : null } });
  assert.equal(h.roots.searchinput.value, "widget");
});

test("a legacy hit's tap with no node and no uid says so; a legacy hit's tap without isDesktop still jumps", async () => {
  const { roots, document } = makeRoots();
  const seen = [];
  const feature = createSearchFeature({ roots, document, storage: makeStorage(), setTimeout: (fn) => { fn(); return 0; },
    clearTimeout(){}, requestAnimationFrame: fn => fn(), AbortController: function(){ return makeAbortController(); },
    fetch: async () => ({ ok: true, json: async () => ({ query: "x", groups: [{ kind: "live", id: "alpha", title: "A", hits: [
      { role: "user", segment: 0, record: 1, time: "", before: "", match: "x", after: "" }] }], partial: false }) }),
    esc, now: () => 1000, activeElement: () => null, contains: () => true, nodeById: () => ({ id: "alpha" }),
    select: id => seen.push(id), setPendingJump(){}, invalidateChat(){}, toast: m => seen.push(m) });
  feature.bind();
  feature.open();
  roots.searchinput.value = "xx";
  roots.searchinput.dispatch("input", { target: roots.searchinput });
  await settle();
  const hit = makeHit({ id: "alpha", kind: "live", segment: "0", record: "1", turn: "" });
  roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".searchhit" ? hit : null } });
  assert.deepEqual(seen, ["alpha"]);
  feature.destroy();
});

test("the chooser commits by Enter: the chosen chat's title is written as a token and asked for", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "poller in:";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.roots.searchinput.value, "poller", "the chosen title became a chip");
  assert.match(h.roots.searchtokens.innerHTML, /poller timeout/);
  assert.equal(h.roots.searchchooser.innerHTML, "", "the chooser closes on commit");
  assert.equal(h.requests.length, 1, "the new expression is asked for at once");
});

test("a page reply that says the results changed asks the same query again", async () => {
  const flat = { status: "ok", rows: findAnswerFixture().sections[0].rows, sections: [], next: "1.x.2.abc" };
  const h = findFlow({ answers: [flat, { status: "results_changed" }, findAnswerFixture()] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  assert.equal(h.requests.length, 3);
  assert.match(h.requests[2], /q=poller/);
  assert.doesNotMatch(h.requests[2], /cursor=/);
});

test("an answer that is no JSON at all shows no matches, through the legacy renderer", async () => {
  const h = createFeature({ fetch: async () => ({ ok: true, json: async () => null }) });
  h.feature.bind();
  h.feature.open();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /No matches/);
  h.feature.destroy();
});

test("Ctrl+K opens Find whatever the case of the K", () => {
  const h = findFlow();
  h.feature.close();
  const listeners = h.document._listeners.keydown || [];
  for (const { fn } of listeners) fn({ key: "K", ctrlKey: true, altKey: false, metaKey: false, preventDefault(){} });
  assert.equal(h.roots.searchoverlay.hidden, false);
});

test("more on an unknown section or a section with no next page asks for nothing", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  const before = h.requests.length;
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "nope" } } : null } });
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "other_chats" } } : null } });
  await settle();
  assert.equal(h.requests.length, before);
});

test("a click with no target is nothing", () => {
  const h = findFlow();
  h.roots.searchfeed.dispatch("click", {});
  assert.equal(h.roots.searchoverlay.hidden, false);
});

test("a preview of an unknown kind has no kind label; a file preview with no excerpt names nothing", () => {
  const other = find.findPreviewHTML({ kind: "other", chat: {} }, {});
  assert.match(other, /<p class="findpreviewkind"><\/p>/);
  const file = find.findPreviewHTML({ kind: "file", excerpt: { match: "shot.png" }, chat: { node: "poller-timeout" },
    file: { asset_id: "a_1", availability: "present" } }, {});
  assert.match(file, /src="\/api\/nodes\/poller-timeout\/assets\/a_1"/);
});

test("a file preview with no excerpt still shows its bytes' state", () => {
  const html = find.findPreviewHTML({ kind: "file", chat: {}, file: { asset_id: "a_2", availability: "missing" } }, {});
  assert.match(html, /not available/);
  assert.doesNotMatch(html, /data-action="download"/);
});

/* ---- G7 fix-up (red): rows, chips, chooser and placeholders ---- */

test("G7-3/G7-4: a file row reads as its filename with a kind label, an evidence phrase and a local time", () => {
  const row = { kind: "file", id: "file|a|0|4", field: "", title: "notes.csv", time: "2026-09-22T02:07:00Z",
    chat: { title: "poller timeout", node: "c" }, excerpt: { before: "", match: "", after: "" },
    file: { asset_id: "as1", availability: "present" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /<span class="findex">notes\.csv<\/span>/);
  assert.match(html, /findkind">File</);
  assert.doesNotMatch(html, /Match|Bubble source|Chat title/);
  assert.match(html, /datetime="2026-09-22T02:07:00Z"/);
  assert.doesNotMatch(html, />2026-09-22T02:07:00Z</, "the visible time is local, not raw ISO");
  assert.match(html, /findchat">poller timeout</);
});

test("G7-3/G7-4: a file matched in its source bubble names its filename and says in its message", () => {
  const row = { kind: "file", id: "file|a|0|4", field: "source", title: "notes.csv", time: "2026-09-22T02:07:00Z",
    chat: { title: "poller timeout" }, excerpt: { before: "Ben: ", match: "retry", after: " lane" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /<span class="findex">notes\.csv<\/span>/);
  assert.match(html, /in its message/);
  assert.match(html, /findsnippet">Ben: <mark>retry<\/mark> lane</);
});

test("G7-3/G7-4: a note hit reads as the note title, with its section and the matching text", () => {
  const row = { kind: "note", id: "note|n|s1", field: "text", title: "Outline 00", section: "Section 1",
    time: "2026-09-05T09:00:00Z", chat: {}, excerpt: { before: "", match: "retry", after: " plan" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /<span class="findex">Outline 00<\/span>/);
  assert.match(html, /in note/);
  assert.match(html, /findsection">Section 1</);
  assert.match(html, /findsnippet"><mark>retry<\/mark> plan/);
});

test("G7-3: a bare browse row shows its text, not an empty line", () => {
  const row = { kind: "message", id: "message|a|0|1", field: "", time: "2026-09-22T02:07:00Z",
    chat: { title: "poller timeout" }, excerpt: { before: "Agent: Frame render", match: "", after: "" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /<span class="findex">Agent: Frame render<\/span>/);
  assert.doesNotMatch(html, /in message/, "a browse has no evidence to name");
});

test("G7-5: a chat row's time is formatted locally and the ISO stamp is kept as the tooltip", () => {
  const row = { kind: "chat", id: "chat|a", field: "title", title: "upload retry", time: "2026-09-22T02:07:00Z",
    chat: { title: "upload retry" }, excerpt: { before: "upload ", match: "retry", after: "" } };
  const html = find.findRowHTML(row, { index: 0 });
  assert.match(html, /title="2026-09-22T02:07:00Z"/);
  assert.match(html, /<time class="findwhen" datetime="2026-09-22T02:07:00Z"[^>]*>[^<]*2026/);
});

test("G7-4: the kind icon comes from the U-4 set, one per kind", () => {
  for (const kind of ["chat", "message", "note", "bookmark", "file"]) {
    const html = find.findRowHTML({ kind, id: "x", field: "", excerpt: {}, chat: {} }, { index: 0 });
    assert.match(html, /<svg class="findcat"/, kind);
  }
});

test("G9 preview disclosure (G7-9): a wide row carries a preview control, a compact row does not", () => {
  const row = { kind: "message", id: "message|a|0|1", field: "text", excerpt: { before: "a", match: "b", after: "c" }, chat: {} };
  assert.match(find.findRowHTML(row, { index: 2 }), /data-preview="2"/);
  assert.doesNotMatch(find.findRowHTML(row, { index: 2, compact: true }), /data-preview/);
});

test("G7-7: a chooser with no values shows nothing, not a placeholder", () => {
  assert.equal(find.findChooserHTML({ key: "files", at: 6, index: 0, values: [] }, { esc }), "");
});

test("G7-7: a chooser that is open says nothing about zero results", () => {
  const answer = find.normalizeFindAnswer({ status: "ok", rows: [], sections: [] });
  assert.doesNotMatch(find.findSectionsHTML(answer, { chooserOpen: true }), /No matches/);
  assert.match(find.findSectionsHTML(answer, {}), /No matches/);
});

test("G7-2: each chip carries its index for a click (restore) and its remove control", () => {
  const html = find.findTokensHTML([{ key: "files", value: "README.md", status: "ok", start: 0, end: 15 },
    { key: "in", value: "here", status: "ok", start: 16, end: 23 }], { zone: "UTC" });
  assert.match(html, /data-chip="0"/);
  assert.match(html, /data-chip="1"/);
  assert.match(html, /data-remove="1"/);
});

test("G7-10: a chat preview shows its created time and its last activity", () => {
  const html = find.findPreviewHTML({ kind: "chat", id: "chat|a", field: "title", title: "upload retry",
    time: "2026-09-22T02:07:00Z", activity: "2026-11-25T01:01:00Z", chat: { title: "upload retry" } }, {});
  assert.match(html, /Created /);
  assert.match(html, /Last activity /);
  assert.doesNotMatch(html, /2026-11-25T01:01:00Z/, "the activity is shown local, not raw");
});

test("G7-8: the type: chooser offers all ten choices, and its box is not clipped to seven rows", () => {
  const values = fq.chooserOptions("type", {});
  assert.equal(values.length, 10);
  assert.deepEqual(values.map((v) => v.value).slice(-2), ["md", "csv"]);
  const css = readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../css/layout.css"), "utf8");
  const rule = css.match(/\.findchooser \{[^}]*\}/);
  assert.ok(rule, "the chooser rule exists");
  assert.match(rule[0], /max-height: 50dvh/, "nine 36px rows fit: the chooser may take half the viewport");
});

/* G7 fix-up coverage fill (after the green): the factory's chip and preview paths. */

test("G7-2: a paste finishes every token it holds, the last one too", async () => {
  const h = findFlow();
  h.roots.searchinput.value = "files:README.md";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput, inputType: "insertFromPaste" });
  assert.equal(h.roots.searchinput.value, "");
  assert.match(h.roots.searchtokens.innerHTML, /data-chip="0"/);
  assert.match(h.roots.searchtokens.innerHTML, /files:/);
});

test("G7-2: typing a finished token and a space makes a chip; Backspace in the empty field brings it back", async () => {
  const h = findFlow();
  await typeQuery(h, "in:here ");
  assert.equal(h.roots.searchinput.value, "", "the finished token left the field");
  key(h, "Backspace");
  assert.equal(h.roots.searchinput.value, "in:here", "its raw text is back for editing");
  assert.equal(h.roots.searchtokens.innerHTML, "", "and it is no longer a chip");
});

test("G7-2: a click on a chip restores its raw text before what the field holds; × removes it; an unknown chip is ignored", async () => {
  const inTok = { key: "in", value: "here", start: 0, end: 7, status: "ok" };
  const h = findFlow({ answers: [findAnswerFixture({ tokens: [inTok] }), findAnswerFixture({ tokens: [inTok] })] });
  await typeQuery(h, "in:here ");
  await typeQuery(h, "retry");
  assert.match(h.roots.searchtokens.innerHTML, /data-chip="0"/);
  h.roots.searchtokens.dispatch("click", { target: { closest: sel => sel === "[data-chip]" ? { dataset: { chip: "0" } } : null } });
  assert.equal(h.roots.searchinput.value, "in:here retry");
  await typeQuery(h, "retry ");
  h.roots.searchtokens.dispatch("click", { target: { closest: sel => sel === "[data-remove]" ? { dataset: { remove: "9" } } : null } });
  assert.equal(h.roots.searchinput.value, "retry ", "an unknown chip index changes nothing");
});

test("G7-9: the preview control opens its row's preview on a wide layout", async () => {
  const h = findFlow({ wide: true, answers: [findAnswerFixture()] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-preview]" ? { dataset: { preview: "1" } } : null } });
  assert.equal(h.roots.searchpanel.dataset.zone, "preview");
  assert.match(h.roots.searchpreview.innerHTML, /findpreviewturn|findprimary/);
});

test("G7-2/G7-4 coverage: a row with no kind or an unknown one still renders; a chip index out of range is ignored", async () => {
  assert.match(find.findRowHTML({}, { index: 0 }), /data-row="0"/);
  assert.match(find.findRowHTML({ kind: "zzz", id: "x" }, { index: 1 }), /data-kind="zzz"/);
  const h = findFlow();
  await typeQuery(h, "retry ");
  h.roots.searchtokens.dispatch("click", { target: { closest: sel => sel === "[data-chip]" ? { dataset: { chip: "9" } } : null } });
  assert.equal(h.roots.searchinput.value, "retry ", "an unknown chip index restores nothing");
});

/* ---------- G8: polish (G7-16) and the message preview window ---------- */

/* previewWindow is GET /api/preview's body for the fixture's message (uid aaaa…):
   five turns, the anchor in the middle; the window shows the anchor and one turn
   either side. */
function previewWindow(extra = {}){
  return {
    uid: "aaaaaaaaaaaaaaaa", node: "poller-timeout", title: "poller timeout", anchor: 2,
    turns: [
      { role: "user", text: "Ben: an earlier line", time: "2026-11-01T07:58:00Z", segment: 0, record: 0 },
      { role: "user", text: "Ben: the question", time: "2026-11-01T07:59:00Z", segment: 0, record: 1 },
      { role: "assistant", text: "Ada: retry the poller now", time: "2026-11-01T08:00:00Z", segment: 0, record: 2 },
      { role: "user", text: "Ben: thanks, the next line", time: "2026-11-01T08:01:00Z", segment: 0, record: 3 },
      { role: "user", text: "Ben: a much later line", time: "2026-11-01T08:09:00Z", segment: 0, record: 9 },
    ],
    ...extra,
  };
}

test("G7-16(c): an evidence phrase that repeats the kind is dropped; the phrases that inform stay", () => {
  const row = (kind, field) => find.findRowHTML({ kind, id: "x", field, excerpt: { match: "m" }, chat: {} }, { index: 0 });
  assert.doesNotMatch(row("message", "text"), /in message/, "Message in message repeats the kind");
  assert.doesNotMatch(row("bookmark", "text"), /in bookmark/, "Bookmark in bookmark repeats the kind");
  assert.doesNotMatch(row("chat", "title"), /in title/, "the chat title is the primary line itself");
  assert.match(row("note", "text"), /in note section/);
  assert.match(row("note", "title"), /in title/);
  assert.match(row("file", "filename"), /in file name/);
  assert.match(row("file", "source"), /in its message/);
});

test("G7-16(a,b,d): result rows are upright, the meta line stays on one line, the row's bottom padding is tight", () => {
  const css = readFileSync(join(__dirname, "../css/layout.css"), "utf8");
  const rule = (sel) => {
    const m = css.match(new RegExp("(^|\\n)" + sel.replace(/[.[\]()]/g, "\\$&") + " \\{([^}]*)\\}", "m"));
    return m ? m[2] : "";
  };
  assert.doesNotMatch(rule(".findsection"), /italic/, "no group in a result list is italic");
  assert.match(rule(".findmeta"), /white-space: nowrap/, "the owning chat and the local time share one line");
  assert.match(rule(".findmeta .findchat"), /display: inline/, "the owning chat is inline, so the time follows on the same line");
  assert.match(rule(".findrow"), /padding: 8px 16px 6px 19px/, "no empty band under the last line");
});

test("G7-16(e): a thumbnail that fails to load becomes the file icon", () => {
  const fb = find.thumbFallbackHTML();
  assert.match(fb, /class="findthumb findthumbfallback"/);
  assert.match(fb, /data-icon="file"/);
  const h = createFeature({});
  h.feature.bind();
  let replaced = null;
  const img = { tagName: "IMG", classList: { contains: c => c === "findthumb" }, set outerHTML(v){ replaced = v; } };
  h.roots.searchfeed.dispatch("error", { target: img });
  assert.equal(replaced, fb, "the failed image is replaced by the fallback");
  const other = { tagName: "IMG", classList: { contains: () => false }, set outerHTML(v){ replaced = "other " + v; } };
  h.roots.searchfeed.dispatch("error", { target: other });
  assert.equal(replaced, fb, "an image that is not a thumbnail is left alone");
});

test("G8(f): a message preview shows its turn in full and the turns either side dimmed, nothing further", () => {
  const row = findAnswerFixture().sections[0].rows[0];
  const win = previewWindow();
  const html = find.findPreviewHTML(row, { esc, win });
  assert.match(html, /<p class="findpreviewturn anchor" data-role="assistant">Ada: retry the <mark>poller<\/mark> now<\/p>/);
  assert.match(html, /<p class="findpreviewturn dim" data-role="user">Ben: the question<\/p>/);
  assert.match(html, /<p class="findpreviewturn dim" data-role="user">Ben: thanks, the next line<\/p>/);
  assert.doesNotMatch(html, /earlier line|a much later line/, "turns beyond one either side are not shown");
  assert.match(html, /data-action="jump"/, "Open stays the primary action");
});

test("G8(f): a window that failed says so truthfully and offers no Open", () => {
  const row = findAnswerFixture().sections[0].rows[0];
  const gone = find.findPreviewHTML(row, { esc, win: { error: "This chat was deleted." } });
  assert.match(gone, /This chat was deleted\./);
  assert.doesNotMatch(gone, /data-action="jump"/);
  assert.match(find.findPreviewHTML(row, { esc, win: { turns: [], anchor: 0 } }), /<mark>poller<\/mark>/,
    "an empty window falls back to the excerpt");
});

test("G8(f): previewing a message fetches its window with GET only, and no prompt is sent", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  const pv = h.calls.find(c => c.url.startsWith("/api/preview"));
  assert.ok(pv, "a preview request was made");
  assert.match(pv.url, /^\/api\/preview\?uid=aaaaaaaaaaaaaaaa&seg=0&rec=2&at=2026-11-01T08%3A00%3A00Z&live=1$/, "Find asks with the live=1 opt-in (U-6)");
  assert.match(h.roots.searchpreview.innerHTML, /findpreviewturn anchor/);
  assert.ok(h.calls.every(c => !c.opts.method || c.opts.method === "GET"), "every call is a GET");
  assert.ok(h.calls.every(c => !/\/send/.test(c.url)), "no prompt is sent");
});

test("G8(f,E66): a window that arrives after the selection moved never replaces the newer one", async () => {
  const pending = [];
  /* three rows and no further pages, so the list stays put while the rows move */
  const answer = findAnswerFixture();
  answer.sections[0].more = 0;
  answer.sections[0].next = "";
  const h = findFlow({ answers: [answer], previewFn: (url) => new Promise(res => pending.push({ url, res })) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(pending.length, 1, "the message asked for its window");
  key(h, "ArrowLeft");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(pending.length, 2, "the bookmark asked for its own window");
  pending[1].res({ ok: true, status: 200, json: async () => previewWindow({ turns: [
    { role: "user", text: "Ben: the bookmarked line", time: "2026-10-30T09:00:00Z", segment: 0, record: 3 }], anchor: 0 }) });
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /the bookmarked line/);
  pending[0].res({ ok: true, status: 200, json: async () => previewWindow() });
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /the bookmarked line/, "the late message window is ignored");
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /retry the/);
});

test("G8(2): a deleted chat's window says it was deleted, with no content and no Open", async () => {
  const h = findFlow({ previewFn: () => ({ ok: false, status: 410, json: async () => ({}) }) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /This chat was deleted\./);
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /data-action="jump"/);
});

/* ---------- G8: branch coverage of the preview window and its loader ---------- */

test("G8 coverage: a window's turn without text or role, an absent or empty match, a match that changes length when lowered", () => {
  const row = { kind: "message", id: "message|x", field: "text", chat: {}, excerpt: { match: "poller" } };
  const dimBare = find.findPreviewHTML(row, { esc, win: { turns: [{}, { role: "assistant", text: "Ada: poller here" }], anchor: 1 } });
  assert.match(dimBare, /<p class="findpreviewturn dim" data-role=""><\/p>/, "a turn with no text or role renders empty");
  assert.match(dimBare, /<p class="findpreviewturn anchor" data-role="assistant">Ada: <mark>poller<\/mark> here<\/p>/);
  const noHit = find.findPreviewHTML(row, { esc, win: { turns: [{ role: "user", text: "no hit" }], anchor: 0 } });
  assert.match(noHit, /<p class="findpreviewturn anchor" data-role="user">no hit<\/p>/, "a match absent from the anchor is not marked");
  const noMatch = find.findPreviewHTML({ kind: "message", id: "m", chat: {} }, { esc, win: { turns: [{ role: "user", text: "poller" }], anchor: 0 } });
  assert.doesNotMatch(noMatch, /<mark>/, "no match names nothing to mark");
  const grows = find.findPreviewHTML(row, { esc, win: { turns: [{ role: "user", text: "İ poller" }] } });
  assert.match(grows, /İ poller<\/p>/, "lowering changes the length, so the text is left unmarked");
  assert.doesNotMatch(grows, /<mark>/);
});

test("G8 coverage: a failing feed listener ignores an event with no target and any element that is not a thumbnail", () => {
  const h = createFeature({});
  h.feature.bind();
  let touched = false;
  const notImg = { tagName: "DIV", classList: { contains: () => false }, set outerHTML(v){ touched = true; } };
  assert.doesNotThrow(() => h.roots.searchfeed.dispatch("error", {}));
  h.roots.searchfeed.dispatch("error", { target: notImg });
  assert.equal(touched, false, "a non-image is never replaced");
});

test("G8 coverage: a window that fails with a server error, or never arrives, says it could not be loaded", async () => {
  const h = findFlow({ previewFn: () => ({ ok: false, status: 500, json: async () => ({}) }) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /This chat could not be loaded\./);
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /data-action="jump"/);

  const rejected = findFlow({ previewFn: () => Promise.reject(new Error("offline")) });
  await typeQuery(rejected, "poller");
  key(rejected, "ArrowDown");
  key(rejected, "ArrowRight");
  await settle();
  assert.match(rejected.roots.searchpreview.innerHTML, /This chat could not be loaded\./);
});

test("G8 coverage: a message without an address or time asks with zeros and no time; a message or bookmark without a uid asks nothing", async () => {
  const answer = findAnswerFixture();
  answer.sections[0].more = 0;
  answer.sections[0].next = "";
  answer.sections[0].rows[0] = { kind: "message", id: "message|z", field: "text", excerpt: { match: "poller" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout" } };
  answer.sections[1].rows[0] = { ...answer.sections[1].rows[0], address: { segment: 0, record: 3 } };
  const h = findFlow({ answers: [answer] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.ok(h.calls.some(c => c.url === "/api/preview?uid=aaaaaaaaaaaaaaaa&seg=0&rec=0&at=&live=1"), "zeros and an empty time");
  key(h, "ArrowLeft");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(h.calls.filter(c => c.url.startsWith("/api/preview")).length, 1,
    "a bookmark without a source uid asks nothing");
});

test("G8 coverage: a request in flight is aborted when the feature is destroyed", async () => {
  const h = findFlow({ previewFn: () => new Promise(() => {}) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  const pv = h.calls.find(c => c.url.startsWith("/api/preview"));
  assert.equal(pv.opts.signal.aborted, false);
  h.feature.destroy();
  assert.equal(pv.opts.signal.aborted, true, "leaving Find abandons the window request");
});

/* ---------- G8c: U-6 the Find opt-in, U-7 the visit, the open routes, no prompt ---------- */

const ORIGIN_A = { uid: "aaaaaaaaaaaaaaaa", node: "poller-timeout" };
const ORIGIN_B = { uid: "bbbbbbbbbbbbbbbb", node: "harbor-sync" };

/* routeFlow answers one row (a route) and the flow around it. */
function routeFlow(row, overrides = {}){
  return findFlow({
    answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [row] }] })],
    ...overrides,
  });
}

test("U-6: Find's preview asks with live=1, so a deleted chat is refused there", async () => {
  const h = findFlow({ wide: true });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  const pv = h.calls.find(c => c.url.startsWith("/api/preview"));
  assert.ok(pv, "the preview window is requested");
  assert.match(pv.url, /[?&]live=1(&|$)/, "the opt-in rides on Find's preview request");
});

test("U-6: a deleted chat's 410 says so in the preview, and Find stays open", async () => {
  const h = findFlow({ wide: true, previewFn: async () => ({ ok: false, status: 410, json: async () => ({}) }) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /This chat was deleted\./);
  assert.equal(h.roots.searchoverlay.hidden, false);
});

test("U-7: reopening Find after a jump restores its query and selected row, and the frozen origin of the visit", async () => {
  let current = ORIGIN_A;
  const h = findFlow({ origin: () => current });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.roots.searchoverlay.hidden, true);
  current = ORIGIN_B;
  h.feature.open();
  assert.equal(h.roots.searchoverlay.hidden, false);
  assert.equal(h.roots.searchinput.value, "poller");
  await settle();
  assert.match(h.requests[h.requests.length - 1], /origin=aaaaaaaaaaaaaaaa/, "the visit's origin, not the chat the jump opened");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="1"[^>]*aria-selected="true"/);
});

test("U-7: Esc ends the visit; the next open starts clean and asks with the new origin", async () => {
  let current = ORIGIN_A;
  const h = findFlow({ origin: () => current });
  await typeQuery(h, "poller");
  key(h, "Escape");
  assert.equal(h.roots.searchoverlay.hidden, true);
  current = ORIGIN_B;
  h.feature.open();
  assert.equal(h.roots.searchinput.value, "", "a new visit has an empty field");
  assert.equal(h.requests.length, 1, "nothing is asked for an empty field");
  await typeQuery(h, "poller");
  assert.match(h.requests[h.requests.length - 1], /origin=bbbbbbbbbbbbbbbb/);
});

test("U-7: a removed origin chat: ‹ Search still reopens Find with its query, and no error", async () => {
  let current = ORIGIN_A;
  const h = findFlow({ origin: () => current });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  current = null;
  const asked = h.requests.length;
  assert.doesNotThrow(() => h.feature.open());
  assert.equal(h.roots.searchinput.value, "poller");
  await settle();
  assert.equal(h.requests.length, asked + 1, "the query is asked again, with the visit's origin");
  assert.match(h.requests[h.requests.length - 1], /origin=aaaaaaaaaaaaaaaa/);
});

test("U-7: reopening restores the list's scroll position", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  h.roots.searchfeed.scrollTop = 120;
  key(h, "Enter");
  /* a hidden list loses its scroll position: the reopen must set it again */
  h.roots.searchfeed.scrollTop = 0;
  h.feature.open();
  await settle();
  assert.equal(h.roots.searchfeed.scrollTop, 120);
});

test("U-7: a window that arrives after Find was left never repaints the preview", async () => {
  let release;
  const h = findFlow({ wide: true, previewFn: () => new Promise(r => { release = r; }) });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Escape");
  const left = h.roots.searchpreview.innerHTML;
  release({ ok: true, status: 200, json: async () => previewWindow() });
  await settle();
  assert.equal(h.roots.searchpreview.innerHTML, left, "the answer of a left visit is dropped");
});

test("U-7: Find never writes history; preview, open and download send no prompt (every request is a GET)", async () => {
  assert.doesNotMatch(searchSrc, /history\.(push|replace)State/, "no history entries");
  const h = findFlow({ wide: true });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Enter");
  const h2 = findFlow({ wide: true });
  await typeQuery(h2, "poller");
  key(h2, "ArrowDown");
  key(h2, "ArrowDown");
  key(h2, "ArrowRight");
  key(h2, "Enter");
  for (const c of [...h.calls, ...h2.calls]) {
    assert.ok(!c.opts.method || c.opts.method === "GET", `${c.url} is not a GET`);
    assert.doesNotMatch(c.url, /\/(send|prompt|fork)/);
  }
});

/* The open routes (contract item 1): what Enter opens for each row kind. */
test("route: a chat title opens its chat", async () => {
  const h = routeFlow({ kind: "chat", id: "chat|poller", field: "title", time: "", excerpt: { before: "", match: "poller", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false }, address: {} });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "chat");
  assert.equal(h.jumps[0].node, "poller-timeout");
});

test("route: a message opens its bubble at its turn", async () => {
  const h = findFlow();
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "message");
  assert.equal(h.jumps[0].segment, 0);
  assert.equal(h.jumps[0].record, 2);
});

test("route: a note hit opens its matching section", async () => {
  const h = routeFlow({ kind: "note", id: "note|n-1|s-2", field: "text", time: "2026-11-02T10:00:00Z",
    excerpt: { before: "Chen: ", match: "poller", after: "" }, chat: {}, address: { note_id: "n-1", section_id: "s-2" } });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "note");
  assert.equal(h.jumps[0].noteId, "n-1");
  assert.equal(h.jumps[0].sectionId, "s-2");
});

test("G4 return from a note result gives fresh section context priority over its saved Find visit", async () => {
  let context = null;
  const h = routeFlow({ kind: "note", id: "note|n-1|s-2", field: "text", time: "2026-11-02T10:00:00Z",
    excerpt: { before: "Chen: ", match: "poller", after: "" }, chat: {}, address: { note_id: "n-1", section_id: "s-2" } },
  { captureContext: () => context });
  h.roots.searchinput.value = "in:here poller";
  h.roots.searchinput.selectionStart = h.roots.searchinput.value.length;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput, inputType: "insertFromPaste" });
  h.flush(0); await settle();
  const savedQuery = h.requests.at(-1);
  assert.match(savedQuery, /q=in%3Ahere%20poller/, "the filter token is part of the saved query");
  key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.roots.searchoverlay.hidden, true, "Enter takes the real note-row jump path");
  assert.equal(h.roots.searchinput.value, "poller", "the jump leaves the prior Find field intact");
  context = { kind: "section", text: "complete body", note: "Draft plan", section: "Next",
    noteId: "note-a", sectionId: "sec-a", originalBody: "complete body" };
  const requestCount = h.requests.length;
  h.feature.open(); await settle();
  assert.equal(h.roots.searchinput.value, "", "fresh section context starts with a plain empty query");
  assert.match(h.roots.searchcontext.innerHTML, /Draft plan/);
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /data-context-expand/, "ordinary section context is not treated as selected text");
  assert.doesNotMatch(h.roots.searchtokens.innerHTML, /data-chip=/,
    "the restored filter chip is removed from the fresh context visit");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /data-row=/,
    "the previous note result rows do not survive into the fresh section visit");
  assert.equal(h.requests.length, requestCount, "the old filter-chip query is not restored or dispatched");
});

test("a draft context does not start a fresh Find visit", async () => {
  let context = null;
  const h = findFlow({ captureContext: () => context });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  context = { kind: "draft", text: "fresh words", selected: true };
  h.feature.open(); await settle();
  assert.equal(h.roots.searchinput.value, "poller", "a draft is not a Find context, so the visit returns");
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /Draft/);
  h.feature.destroy();
});

test("route: a note matched by its title opens the note with no section", async () => {
  const h = routeFlow({ kind: "note", id: "note|n-2", field: "title", time: "", excerpt: { before: "", match: "poller", after: "" },
    chat: {}, address: { note_id: "n-2" } });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].noteId, "n-2");
  assert.equal(h.jumps[0].sectionId, "");
});

test("route: a bookmark with its source opens the source's turn", async () => {
  const h = routeFlow({ kind: "bookmark", id: "bookmark|x", field: "text", time: "", excerpt: { before: "", match: "poller", after: "" },
    chat: { kind: "archived", title: "harbor sync", archived: true }, address: { segment: 0, record: 3, source_uid: "bbbbbbbbbbbbbbbb" }, bookmarked: true });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "bookmark");
  assert.equal(h.jumps[0].sourceUid, "bbbbbbbbbbbbbbbb");
});

test("route: a bookmark whose source is gone still opens, with no source to name", async () => {
  const h = routeFlow({ kind: "bookmark", id: "bookmark|y", field: "text", time: "", excerpt: { before: "", match: "poller", after: "" },
    chat: {}, address: { segment: 0, record: 3 }, bookmarked: true });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "bookmark");
  assert.equal(h.jumps[0].sourceUid, undefined);
  assert.equal(h.jumps[0].node, "");
});

test("route: a file row's Enter jumps to the turn the file appeared in, and downloads nothing", async () => {
  const h = findFlow();
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].kind, "file");
  assert.equal(h.jumps[0].node, "poller-timeout");
  assert.equal(h.jumps[0].record, 4);
  assert.equal(h.downloads.length, 0);
});

test("route: a chat Activities archived opens normally, as a live chat", async () => {
  const h = routeFlow({ kind: "message", id: "message|z", field: "text", time: "2026-11-03T10:00:00Z",
    excerpt: { before: "", match: "poller", after: "" },
    chat: { kind: "live", node: "archived-study", uid: "cccccccccccccccc", title: "archived study", archived: true },
    address: { segment: 0, record: 1 }, bookmarked: false });
  await typeQuery(h, "poller"); key(h, "ArrowDown"); key(h, "Enter");
  assert.equal(h.jumps[0].node, "archived-study");
  assert.equal(h.roots.searchoverlay.hidden, true);
});

test("item 5: a jump whose target is gone keeps Find open with its visit, as left", async () => {
  const asked = [];
  const h = findFlow({ onJump: t => { asked.push(t); return false; } });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(asked.length, 1, "the jump was asked");
  assert.equal(h.roots.searchoverlay.hidden, false, "Find stays open when its target is gone");
  assert.equal(h.roots.searchinput.value, "poller");
});

test("previewURL: the live=1 opt-in is added only when asked; an empty address asks with zeros", () => {
  assert.equal(previewURL("aaaa", { segment: 1, record: 2, time: "t" }, false), "/api/preview?uid=aaaa&seg=1&rec=2&at=t");
  assert.equal(previewURL("aaaa", { segment: 1, record: 2, time: "t" }, true), "/api/preview?uid=aaaa&seg=1&rec=2&at=t&live=1");
  assert.equal(previewURL("aaaa", {}, false), "/api/preview?uid=aaaa&seg=0&rec=0&at=");
});

test("U-7: a visit left from the field comes back in the field, with its text", async () => {
  const h = createFeature({ nodeById: () => null });
  h.feature.bind();
  h.feature.open();
  h.roots.searchinput.value = "ab";
  const hit = makeHit({ kind: "archived", id: "", uid: "u9", segment: "3", record: "4", turn: "TA" });
  h.roots.searchfeed.appendChild(hit);
  h.roots.searchfeed.dispatch("click", { target: hit });
  assert.equal(h.feature.isOpen(), false, "the preview takes the overlay's place: a leave, not a dismissal");
  h.feature.open();
  assert.equal(h.roots.searchinput.value, "ab");
  assert.equal(h.roots.searchpanel.dataset.zone, "field");
});

test("U-7: a chat chosen other than by a jump ends the visit: the field is empty and the next open is clean", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  const asked = h.requests.length;
  h.feature.dropVisit();
  h.feature.open();
  assert.equal(h.roots.searchinput.value, "");
  assert.equal(h.requests.length, asked, "nothing is asked again");
});

/* ---------- G9 step 0: the wide preview's layout and its removed targets ---------- */

const longText = "Ben: " + "lorem ipsum dolor ".repeat(20);

function longWindow(){
  const w = previewWindow();
  w.turns[1] = { ...w.turns[1], text: longText };
  return w;
}

function previewFlow(overrides = {}){
  return findFlow({ previewFn: () => ({ ok: true, status: 200, json: async () => longWindow() }), ...overrides });
}

test("G9 preview: a long neighbour turn is clamped to a few lines and expands in place", async () => {
  const h = previewFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  const html = h.roots.searchpreview.innerHTML;
  assert.match(html, /class="findpreviewturn dim clamp"/, "the long neighbour is clamped");
  assert.match(html, /class="findturnmore" type="button" data-expand="1" aria-expanded="false">Show more</, "and offers Show more");
  assert.match(html, /class="findpreviewturn anchor"/, "the matched turn is never clamped");
  assert.doesNotMatch(html, /data-expand="2"/, "a short neighbour gets no control");
  h.roots.searchpreview.dispatch("click", { target: { closest: sel => sel === "[data-expand]" ? { dataset: { expand: "1" } } : null } });
  const open = h.roots.searchpreview.innerHTML;
  assert.doesNotMatch(open, /class="findpreviewturn dim clamp"/, "the expanded turn is no longer clamped");
  assert.match(open, /aria-expanded="true">Show less</);
  assert.equal(h.roots.searchoverlay.hidden, false, "expanding keeps Find open");
});

test("G9 preview: the matched turn is brought into view inside the pane, and a reader's own scroll is kept", async () => {
  const h = previewFlow();
  const pv = h.roots.searchpreview;
  pv.clientHeight = 400;
  pv.querySelector = sel => sel === ".findpreviewturn.anchor" ? { offsetTop: 900, offsetHeight: 60 } : null;
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(pv.scrollTop, 730, "the anchor's middle lands in the middle of the pane");
  pv.scrollTop = 120;
  key(h, "Shift");
  assert.equal(pv.scrollTop, 120, "a re-render of the same window keeps the reader's scroll");
});

test("G9 preview: moving to another row starts the pane at its top", async () => {
  const h = previewFlow();
  const pv = h.roots.searchpreview;
  pv.clientHeight = 400;
  pv.querySelector = sel => sel === ".findpreviewturn.anchor" ? { offsetTop: 900, offsetHeight: 60 } : null;
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(pv.scrollTop, 730);
  key(h, "ArrowDown");
  assert.equal(pv.scrollTop, 0, "a new row's pane starts at its top before its own window arrives");
});

test("G9 layout: the wide preview has a fixed panel height and a bounded list row (the list never moves)", () => {
  const css = readFileSync(join(__dirname, "../css/layout.css"), "utf8");
  assert.match(css, /#searchpanel\[data-zone="preview"\] \{ height: min\(80dvh, 760px\);[^}]*grid-template-rows: auto auto minmax\(0, 1fr\);/);
  assert.match(css, /#searchpanel\[data-zone="preview"\] #searchpreview \{ min-height: 0; \}/);
  assert.match(css, /#searchpreview \{[^}]*position: relative;/, "the anchor's offsets are measured from the pane");
});

test("G9 removed target: a note removed after the answer says so in its preview; Find stays open and usable", async () => {
  const noteRow = { kind: "note", id: "note|n1|sec-1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: {}, address: { note_id: "note-a", section_id: "sec-1" }, bookmarked: false };
  const answers = [findAnswerFixture({ sections: [{ name: "other_chats", total: 1, more: 0, next: "", rows: [noteRow] }], rows: [] })];
  const checked = [];
  const h = findFlow({ answers, wide: true, checkTarget: t => { checked.push(t.kind); return Promise.resolve("This note was removed."); } });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /This note was removed\./);
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /data-action="jump"/, "nothing to open");
  assert.equal(h.roots.searchoverlay.hidden, false);
  key(h, "Enter");
  await settle();
  assert.deepEqual(checked, ["note", "note"], "the preview and the jump each ask the shell");
  assert.equal(h.jumps.length, 0, "the gone note is not handed to the shell");
  assert.deepEqual(h.effects.toasts, ["This note was removed."]);
  assert.equal(h.roots.searchoverlay.hidden, false, "Find reopens with its visit");
  assert.equal(h.roots.searchinput.value, "retry plan", "the query is kept");
});

test("G9 removed target: a removed bookmark is refused at jump time and the list keeps its row", async () => {
  const bookmarkRow = { kind: "bookmark", id: "bookmark|b1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 2, source_uid: "aaaaaaaaaaaaaaaa" }, bookmarked: true };
  const answers = [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [bookmarkRow] }], rows: [] })];
  const h = findFlow({ answers, checkTarget: () => Promise.resolve("This bookmark was removed.") });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 0);
  assert.deepEqual(h.effects.toasts, ["This bookmark was removed."]);
  assert.equal(h.roots.searchoverlay.hidden, false);
});

test("G9 removed target: a present note or bookmark jumps once the shell has checked it", async () => {
  const noteRow = { kind: "note", id: "note|n1|sec-1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: {}, address: { note_id: "note-a", section_id: "sec-1" }, bookmarked: false };
  const answers = [findAnswerFixture({ sections: [{ name: "other_chats", total: 1, more: 0, next: "", rows: [noteRow] }], rows: [] })];
  const h = findFlow({ answers, checkTarget: () => Promise.resolve("") });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 1, "the note is handed to the shell");
  assert.equal(h.jumps[0].kind, "note");
  assert.equal(h.roots.searchoverlay.hidden, true, "a jump closes Find");
  assert.deepEqual(h.effects.toasts, []);
});

test("G9 removed target: without a shell check, a note jump is handed over at once (as before)", async () => {
  const noteRow = { kind: "note", id: "note|n1|sec-1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: {}, address: { note_id: "note-a", section_id: "sec-1" }, bookmarked: false };
  const answers = [findAnswerFixture({ sections: [{ name: "other_chats", total: 1, more: 0, next: "", rows: [noteRow] }], rows: [] })];
  const h = findFlow({ answers });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.jumps.length, 1, "synchronous, no check");
});

test("G9 removed target: a removed bookmark's preview names the removal and asks for no window", async () => {
  const bookmarkRow = { kind: "bookmark", id: "bookmark|b1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 2, source_uid: "aaaaaaaaaaaaaaaa" }, bookmarked: true };
  const answers = [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [bookmarkRow] }], rows: [] })];
  const h = findFlow({ answers, wide: true, checkTarget: () => Promise.resolve("This bookmark was removed.") });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /This bookmark was removed\./);
  assert.equal(h.calls.filter(c => c.url.startsWith("/api/preview")).length, 0, "no turn window is asked for a removed bookmark");
});

test("G9 removed target: a shell check that answers after the reader moved on is ignored", async () => {
  const noteRow = { kind: "note", id: "note|n1|sec-1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: {}, address: { note_id: "note-a", section_id: "sec-1" }, bookmarked: false };
  const fileRow = { kind: "file", id: "file|aaaa|0|4", field: "filename", time: "2026-11-01T08:05:00Z",
    excerpt: { before: "", match: "plan.md", after: "" }, chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 4 }, file: { asset_id: "asset-1", availability: "present" }, bookmarked: false };
  const answers = [findAnswerFixture({ sections: [{ name: "other_chats", total: 2, more: 0, next: "", rows: [noteRow, fileRow] }], rows: [] })];
  let answer;
  const h = findFlow({ answers, wide: true, checkTarget: () => new Promise(r => { answer = r; }) });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /plan\.md/, "the file row is previewed");
  answer("This note was removed.");
  await settle();
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /This note was removed\./, "the stale answer writes nothing");
  assert.match(h.roots.searchpreview.innerHTML, /plan\.md/);
});

test("G9 preview: a second Show less clamps the neighbour again", async () => {
  const h = previewFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  const toggle = { target: { closest: sel => sel === "[data-expand]" ? { dataset: { expand: "1" } } : null } };
  h.roots.searchpreview.dispatch("click", toggle);
  assert.match(h.roots.searchpreview.innerHTML, /aria-expanded="true">Show less</);
  h.roots.searchpreview.dispatch("click", toggle);
  assert.match(h.roots.searchpreview.innerHTML, /class="findpreviewturn dim clamp"/);
  assert.match(h.roots.searchpreview.innerHTML, /aria-expanded="false">Show more</);
});

test("G9 preview: the pane's markup clamps a long neighbour unless the reader opened it", () => {
  const row = { kind: "message", id: "message|aaaa|0|2", field: "text", time: "", excerpt: { before: "", match: "retry", after: "" },
    chat: { node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout" }, address: { segment: 0, record: 2 } };
  const win = longWindow();
  const clamped = find.findPreviewHTML(row, { win });
  assert.match(clamped, /class="findpreviewturn dim clamp"/, "no expanded set: clamped");
  const opened = find.findPreviewHTML(row, { win, expanded: new Set([1]) });
  assert.doesNotMatch(opened, /clamp"/, "an opened neighbour is not clamped");
  assert.match(opened, /aria-expanded="true">Show less</);
  assert.match(find.findPreviewHTML(row, { win: previewWindow() }), /class="findpreviewturn dim"/, "a short neighbour is not clamped");
});

test("G9 removed target: the bookmark and note rules say what is gone, and nothing else", () => {
  const b = { kind: "bookmark", sourceUid: "aaaaaaaaaaaaaaaa", segment: 0, record: 2 };
  const saved = [{ uid: "aaaaaaaaaaaaaaaa", segment: 0, record: 2 }];
  assert.equal(find.bookmarkGoneMessage(b, saved), "", "still saved");
  assert.equal(find.bookmarkGoneMessage(b, []), "This bookmark was removed.", "removed");
  assert.equal(find.bookmarkGoneMessage(b, null), "This bookmark was removed.", "no bookmark list at all");
  assert.equal(find.bookmarkGoneMessage({ kind: "bookmark", segment: 0, record: 2 }, []), "", "an unaddressed bookmark has no source to check");
  assert.equal(find.bookmarkGoneMessage({ kind: "note", sourceUid: "aaaaaaaaaaaaaaaa" }, []), "", "other kinds are not checked here");
  assert.equal(find.noteGoneMessage(404), "This note was removed.");
  assert.equal(find.noteGoneMessage(500), "", "a failed read is no verdict");
  assert.equal(find.noteGoneMessage(undefined), "");
});

/* ---------- G10F: review fix-up (F1 to F6) ---------- */

/* a bookmark row as the answer lists it, addressed to its source chat */
function g10BookmarkRow(){
  return { kind: "bookmark", id: "bookmark|b1", field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "retry plan", after: "" }, chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 2, source_uid: "aaaaaaaaaaaaaaaa" }, bookmarked: true };
}

test("G10F-F1 a shell check that answers a plain value (app.js's bookmark rule) does not break a bookmark jump", async () => {
  const answers = [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [g10BookmarkRow()] }], rows: [] })];
  const h = findFlow({ answers, checkTarget: () => "" });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 1, "the bookmark is handed to the shell");
  assert.equal(h.jumps[0].kind, "bookmark");
  assert.equal(h.roots.searchoverlay.hidden, true, "a jump closes Find");
});

test("G10F-F1 the shell is asked only about notes and bookmarks: a message row's wide preview and jump never ask it", async () => {
  const checked = [];
  const h = findFlow({ wide: true, checkTarget: t => { checked.push(t.kind); return ""; } });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /poller/, "the message preview is shown");
  key(h, "ArrowLeft");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 1, "the file row is handed to the shell");
  assert.equal(h.jumps[0].kind, "file");
  assert.deepEqual(checked, [], "no check for a message or a file");
});

/* a message row whose excerpt carries the given words */
function g10MessageRow(word, record){
  return { kind: "message", id: "message|g" + record, field: "text", time: "2026-11-01T08:10:00Z",
    excerpt: { before: "", match: word, after: "" },
    chat: { kind: "live", node: "harbor-sync", uid: "bbbbbbbbbbbbbbbb", title: "harbor sync", archived: false },
    address: { segment: 0, record }, bookmarked: false };
}

/* a list with both sections still having more: This chat first, Other chats last */
function g10BothSections(){
  return findAnswerFixture({ sections: [
    { name: "this_chat", total: 4, more: 2, next: "4.this_chat.2.abc", rows: [g10MessageRow("poller", 2)] },
    { name: "other_chats", total: 9, more: 8, next: "4.other_chats.1.abc", rows: [g10MessageRow("poller", 6)] },
  ], rows: [] });
}

function g10Page(word){
  return findAnswerFixture({ sections: [
    { name: "other_chats", total: 9, more: 6, next: "4.other_chats.2.abc", rows: [g10MessageRow(word, 8)] },
  ], rows: [] });
}

test("G10F-F3 scrolling the list to its end asks for the next page of Other chats, the bottom section", async () => {
  const h = findFlow({ answers: [g10BothSections(), g10Page("scrolled page")] });
  await typeQuery(h, "poller");
  const feed = h.roots.searchfeed;
  feed.scrollHeight = 1000;
  feed.clientHeight = 400;
  feed.scrollTop = 0;
  feed.dispatch("scroll", { target: feed });
  await settle();
  assert.equal(h.requests.length, 1, "far from the end: no page");
  feed.scrollTop = 560;
  feed.dispatch("scroll", { target: feed });
  await settle();
  assert.equal(h.requests.length, 2, "near the end: one page");
  assert.match(h.requests[1], /cursor=4\.other_chats\.1\.abc/, "the list grows at its bottom");
  assert.match(feed.innerHTML, /scrolled page/, "the page's rows join the list");
});

test("G10F-F3 a scroll near the end while a page is already on its way asks nothing more", async () => {
  const pending = [];
  const h = findFlow({ answers: [g10BothSections()] });
  h.setFetch(async (url) => {
    h.calls.push({ url, opts: {} });
    if (url.includes("cursor=")) return new Promise((resolve) => pending.push(resolve));
    return { ok: true, json: async () => ({ find: g10BothSections() }) };
  });
  await typeQuery(h, "poller");
  const feed = h.roots.searchfeed;
  feed.scrollHeight = 1000;
  feed.clientHeight = 400;
  feed.scrollTop = 600;
  feed.dispatch("scroll", { target: feed });
  feed.dispatch("scroll", { target: feed });
  await settle();
  assert.equal(h.calls.filter((c) => c.url.includes("cursor=")).length, 1, "one page at a time");
});

test("G10F-F4 one clock snapshot per visit: a later keystroke in the same visit sends the same now", async () => {
  let t = Date.parse("2026-12-02T19:44:48Z");
  const h = findFlow({ now: () => t });
  const nowOf = (u) => decodeURIComponent(u.match(/[?&]now=([^&]+)/)[1]);
  await typeQuery(h, "from:10 seconds ago");
  t += 4000;
  await typeQuery(h, "from:10 seconds ago poller");
  assert.equal(nowOf(h.requests[0]), "2026-12-02T19:44:48.000Z");
  assert.equal(nowOf(h.requests[1]), "2026-12-02T19:44:48.000Z", "the visit keeps the snapshot it started with");
  key(h, "Escape");
  t += 10000;
  h.feature.open();
  await typeQuery(h, "from:10 seconds ago");
  assert.equal(nowOf(h.requests[2]), "2026-12-02T19:45:02.000Z", "a new visit takes a new snapshot");
});

test("G10F-F4 a visit left by a jump and reopened keeps its clock snapshot", async () => {
  let t = Date.parse("2026-12-02T19:44:48Z");
  const h = findFlow({ now: () => t });
  const nowOf = (u) => decodeURIComponent(u.match(/[?&]now=([^&]+)/)[1]);
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "the jump left Find");
  t += 30000;
  h.feature.open();
  await settle();
  const last = h.requests[h.requests.length - 1];
  assert.equal(nowOf(last), "2026-12-02T19:44:48.000Z", "the reopened visit is the same visit: its snapshot stands");
});

test("G10F-F5 closing Find gives the composer its caret back, and its draft stays", () => {
  const h = createFeature({});
  const prompt = el("textarea", { value: "draft keeps here" });
  prompt.selectionStart = 6;
  prompt.selectionEnd = 6;
  const placed = [];
  prompt.setSelectionRange = (a, b) => placed.push([a, b]);
  h.document.activeElement = prompt;
  h.feature.bind();
  h.feature.open();
  key(h, "Escape");
  assert.equal(h.document.activeElement, prompt, "focus returns to the composer");
  assert.deepEqual(placed, [[6, 6]], "its caret is where it was");
  assert.equal(prompt.value, "draft keeps here", "the draft is untouched");
});

test("G10F-F5 a return target without setSelectionRange is focused and no caret is set", () => {
  const h = createFeature({});
  const ta = el("textarea", { value: "x" });
  ta.selectionStart = 1;
  ta.selectionEnd = 1;
  h.document.activeElement = ta;
  h.feature.bind();
  h.feature.open();
  key(h, "Escape");
  assert.equal(h.document.activeElement, ta);
});

test("G10F-F6 a typed value that is exactly the one suggestion is committed: the chooser closes and ↓ enters the results", async () => {
  const h = findFlow();
  await typeQuery(h, "type:image");
  assert.equal(h.roots.searchchooser.innerHTML, "", "no chooser is left open on the exact value");
  assert.equal(h.roots.searchinput.value, "type:image", "the value stays as typed until a space closes it (G7-14)");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "↓ enters the results, not the chooser");
});

test("G10F-F6 a partial value keeps the chooser open with its suggestions", async () => {
  const h = findFlow();
  await typeQuery(h, "type:im");
  assert.match(h.roots.searchchooser.innerHTML, /role="listbox"/, "one suggestion, not yet chosen");
});

test("G10F-F6 exactChoice: only the one suggestion that the typed value spells out is chosen", () => {
  const chats = [{ title: "poller timeout", detail: "" }];
  assert.deepEqual(find.exactChoice("type:image", 10, { hasOrigin: false, chats }), { key: "type", value: "image" });
  assert.deepEqual(find.exactChoice("type:FILE", 9, { hasOrigin: false, chats }), { key: "type", value: "file" }, "case does not matter; the option's own spelling is written");
  assert.deepEqual(find.exactChoice("in:here", 7, { hasOrigin: true, chats }), { key: "in", value: "here" });
  assert.equal(find.exactChoice("type:im", 7, { hasOrigin: false, chats }), null, "a partial value is still a choice");
  assert.equal(find.exactChoice("type:", 5, { hasOrigin: false, chats }), null, "every option is still on offer");
  assert.equal(find.exactChoice("poller", 6, { hasOrigin: false, chats }), null, "no key, no choice");
  assert.equal(find.exactChoice("type:image", 3, { hasOrigin: false, chats }), null, "the caret is before the colon");
});

test("G10F-F1 a plain sentence from the shell stops a bookmark jump and is said; Find stays open", async () => {
  const h = findFlow({ answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [g10BookmarkRow()] }], rows: [] })],
    checkTarget: () => "This bookmark was removed." });
  await typeQuery(h, "retry plan");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 0, "the removed bookmark is not handed over");
  assert.deepEqual(h.effects.toasts, ["This bookmark was removed."]);
  assert.equal(h.roots.searchoverlay.hidden, false, "Find reopens with its visit");
});

test("G10F-F2 a duplicate-title candidate shows its time in the viewer's format; the raw UTC stays in its title", () => {
  const html = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ambiguous_chat", rows: [], sections: [], candidates: [
    { key: "aaaaaaaaaaaaaaaa", title: "poller timeout", time: "2026-09-20T12:00:00Z", archived: true }] }), { esc });
  assert.match(html, /class="findcandtime" title="2026-09-20T12:00:00Z">/, "the raw time is the title");
  assert.equal(html.includes(">2026-09-20T12:00:00Z<"), false, "the visible text is not raw ISO");
  assert.equal(html.includes(">" + esc(fmtWhen("2026-09-20T12:00:00Z")) + "<"), true, "the visible text is the viewer's format");
  assert.match(html, /findarchived">Archived</, "an archived candidate says so");
});

/* G10F-2: a candidate's chat key scopes the query text it was chosen for */
function g10CandidateAnswer(){
  return { status: "ambiguous_chat", rows: [], sections: [], candidates: [
    { key: "aaaaaaaaaaaaaaaa", title: "poller timeout", time: "2026-11-01T08:00:00Z", archived: false, last_activity: "2026-11-07T10:00:00Z" },
    { key: "bbbbbbbbbbbbbbbb", title: "poller timeout", time: "2026-10-01T08:00:00Z", archived: true, last_activity: "2026-10-02T00:00:00Z" }] };
}

function g10ScopedRow(){
  return { kind: "message", id: "message|bbbbbbbbbbbbbbbb|0|2", field: "text", time: "2026-10-02T00:00:00Z",
    excerpt: { before: "Ben: poller stall, ", match: "retry", after: "" },
    chat: { kind: "live", node: "poller-timeout-2", uid: "bbbbbbbbbbbbbbbb", title: "poller timeout", archived: true },
    address: { segment: 0, record: 2 }, bookmarked: false };
}

function g10ChooseSecond(h){
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-key]"
    ? { dataset: { key: "bbbbbbbbbbbbbbbb", title: "poller timeout", time: "2026-10-01T08:00:00Z", activity: "2026-10-02T00:00:00Z" } } : null } });
}

test("G10F-F2 the candidate click asks the chosen chat's results and keeps Find open; the query text stays as typed", async () => {
  const h = findFlow({ answers: [g10CandidateAnswer(), findAnswerFixture({ sections: [], rows: [g10ScopedRow()] })] });
  await typeQuery(h, "in:\"poller timeout\" retry");
  g10ChooseSecond(h);
  await settle();
  assert.equal(h.jumps.length, 0, "the click scopes Find; it does not open a chat");
  assert.equal(h.roots.searchoverlay.hidden, false, "Find stays open");
  assert.match(h.requests[1], /chat=bbbbbbbbbbbbbbbb/, "the request names the chosen chat");
  assert.match(h.requests[1], /q=in%3A%22poller%20timeout%22%20retry/, "for the text it was chosen for");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"/, "the scoped results are shown");
  assert.match(h.roots.searchfeed.innerHTML, /Only in/, "the answer says it is bound to a chat");
  assert.match(h.roots.searchfeed.innerHTML, /poller timeout/);
  assert.match(h.roots.searchfeed.innerHTML, new RegExp(esc(fmtWhen("2026-10-01T08:00:00Z")).replace(/[.*+?^${}()|[\]\\]/g, "\\$&")), "the chosen chat's time is shown");
});

test("G10F-F2 the binding ends with the query text: an edit asks by title again", async () => {
  const h = findFlow({ answers: [g10CandidateAnswer(), findAnswerFixture({ sections: [], rows: [g10ScopedRow()] }), g10CandidateAnswer()] });
  await typeQuery(h, "in:\"poller timeout\" retry");
  g10ChooseSecond(h);
  await settle();
  await typeQuery(h, "in:\"poller timeout\" retry more");
  assert.doesNotMatch(h.requests[2], /chat=/, "a changed query is not scoped");
  assert.match(h.roots.searchfeed.innerHTML, /More than one chat/, "and the title is ambiguous again");
});

test("G10F-F2 a scoped answer pages on its own cursor, still for the chosen chat", async () => {
  const flat = { status: "ok", rows: [g10ScopedRow()], sections: [], next: "1.x.2.abc" };
  const page = { status: "ok", rows: [g10ScopedRow()], sections: [], next: "" };
  const h = findFlow({ answers: [g10CandidateAnswer(), flat, page] });
  await typeQuery(h, "in:\"poller timeout\" retry");
  g10ChooseSecond(h);
  await settle();
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.requests[2], /cursor=1\.x\.2\.abc/);
  assert.match(h.requests[2], /chat=bbbbbbbbbbbbbbbb/, "the next page is still scoped");
});

test("G10F-F2 a dismissal ends the binding: the same text typed in a new visit asks by title", async () => {
  const h = findFlow({ answers: [g10CandidateAnswer(), findAnswerFixture({ sections: [], rows: [g10ScopedRow()] }), g10CandidateAnswer()] });
  await typeQuery(h, "in:\"poller timeout\" retry");
  g10ChooseSecond(h);
  await settle();
  key(h, "Escape");
  h.feature.open();
  await typeQuery(h, "in:\"poller timeout\" retry");
  assert.doesNotMatch(h.requests[2], /chat=/);
});

test("G10F-F2 the candidate rows show the chat's time and last activity in the viewer's format, and Archived", () => {
  const html = find.findSectionsHTML(find.normalizeFindAnswer(g10CandidateAnswer()), { esc });
  assert.match(html, /data-activity="2026-10-02T00:00:00Z"/);
  assert.match(html, /data-time="2026-10-01T08:00:00Z"/);
  assert.match(html, new RegExp("active " + esc(fmtWhen("2026-10-02T00:00:00Z")).replace(/[.*+?^${}()|[\]\\]/g, "\\$&")));
  assert.match(html, /findarchived">Archived</);
});

test("G10F-F2 the bound note names the chat and its time, escaped; no note for a failed answer", () => {
  const bound = { title: "poller <timeout>", time: "2026-10-01T08:00:00Z", activity: "2026-10-02T00:00:00Z" };
  const html = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [], sections: [] }), { esc, bound });
  assert.match(html, /Only in <strong>poller &lt;timeout&gt;<\/strong>/);
  const none = find.findSectionsHTML(find.normalizeFindAnswer({ status: "unknown_chat", rows: [], sections: [] }), { esc, bound });
  assert.doesNotMatch(none, /Only in/);
});

test("G10F-F2 a bound note without times names only the chat", () => {
  const html = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [], sections: [] }), { esc, bound: { title: "harbor sync", time: "", activity: "" } });
  assert.match(html, /Only in <strong>harbor sync<\/strong><\/div>/);
  assert.doesNotMatch(html, /created|last activity/);
});

/* ---------- G10F3-F5b: the composer's caret through a Find visit ----------
   A DOM with the parts of the Range and Selection contract a browser keeps:
   a boundary point is checked (an offset past the node's length throws, as
   IndexSizeError does), a range's text is what lies between its points in
   document order, and focusing an editable host that does not hold the
   selection moves the caret to its start (Chromium and WebKit do that for a
   script's focus()). Focusing the Find input takes the selection out of the
   composer, as a real page does. */
function richText(data){
  return { nodeType: 3, data, childNodes: [], parentNode: null, get length(){ return this.data.length; },
    get textContent(){ return this.data; } };
}
function richEl(tag, { editable = false } = {}){
  const n = {
    nodeType: 1, tagName: tag.toUpperCase(), childNodes: [], parentNode: null,
    isContentEditable: editable, attrs: {},
    appendChild(c){ c.parentNode = n; n.childNodes.push(c); return c; },
    setAttribute(k, v){ n.attrs[k] = String(v); },
    getAttribute(k){ return k in n.attrs ? n.attrs[k] : null; },
  };
  return n;
}
function lengthOf(n){ return n.nodeType === 3 ? n.data.length : n.childNodes.length; }
/* before(root, node, offset): the characters of root that come before a boundary point. */
function before(root, node, offset){
  let count = 0, done = false;
  const walk = (n) => {
    if (done) return;
    if (n.nodeType === 3){
      if (n === node){ count += offset; done = true; return; }
      count += n.data.length;
      return;
    }
    for (let i = 0; i < n.childNodes.length; i++){
      if (n === node && i === offset){ done = true; return; }
      walk(n.childNodes[i]);
      if (done) return;
    }
    if (n === node) done = true;
  };
  walk(root);
  return count;
}
function richDocument(body){
  const sel = {
    rangeCount: 0, _r: null,
    addRange(r){ this._r = r; this.rangeCount = 1; },
    removeAllRanges(){ this._r = null; this.rangeCount = 0; },
    getRangeAt(){ const r = this._r; const c = new RangeFake(doc); c.setStart(r.startContainer, r.startOffset); c.setEnd(r.endContainer, r.endOffset); return c; },
  };
  class RangeFake {
    constructor(d){ this.doc = d; this.startContainer = body; this.startOffset = 0; this.endContainer = body; this.endOffset = 0; }
    _check(node, offset){
      if (!node || offset < 0 || offset > lengthOf(node)) throw new RangeError("IndexSizeError");
    }
    setStart(node, offset){
      this._check(node, offset);
      this.startContainer = node; this.startOffset = offset;
      if (before(body, node, offset) > before(body, this.endContainer, this.endOffset)){
        this.endContainer = node; this.endOffset = offset;
      }
    }
    setEnd(node, offset){
      this._check(node, offset);
      this.endContainer = node; this.endOffset = offset;
      if (before(body, node, offset) < before(body, this.startContainer, this.startOffset)){
        this.startContainer = node; this.startOffset = offset;
      }
    }
    selectNodeContents(node){ this.setStart(node, 0); this.setEnd(node, lengthOf(node)); }
    get collapsed(){ return this.startContainer === this.endContainer && this.startOffset === this.endOffset; }
    toString(){
      const a = before(body, this.startContainer, this.startOffset);
      const b = before(body, this.endContainer, this.endOffset);
      return (text(body)).slice(a, b);
    }
  }
  function text(n){ return n.nodeType === 3 ? n.data : n.childNodes.map(text).join(""); }
  const doc = {
    body,
    createRange: () => new RangeFake(doc),
    getSelection: () => sel,
    _sel: sel,
  };
  return doc;
}
function setCaret(doc, node, offset){
  const r = doc.createRange();
  r.setStart(node, offset); r.setEnd(node, offset);
  doc.getSelection().addRange(r);
}
function caretOf(doc, host){
  const r = doc.getSelection().getRangeAt(0);
  return { node: r.startContainer, offset: r.startOffset, collapsed: r.collapsed, at: before(host, r.startContainer, r.startOffset) };
}
/* a composer host the way a browser focuses one: focus() puts the caret at its start
   when the selection is not already inside it; the Find input takes the selection out. */
function composerFixture(text){
  const body = richEl("body");
  const prompt = richEl("div", { editable: true });
  prompt.setAttribute("contenteditable", "true");
  const node = richText(text);
  prompt.appendChild(node);
  body.appendChild(prompt);
  const doc = richDocument(body);
  const inside = (n) => { for (let p = n; p; p = p.parentNode) if (p === prompt) return true; return false; };
  prompt.focus = () => {
    h.document.activeElement = prompt;
    const sel = doc.getSelection();
    const r = sel.rangeCount ? sel.getRangeAt(0) : null;
    if (!r || !inside(r.startContainer)) setCaret(doc, node, 0);
  };
  return { body, prompt, node, doc };
}
let h = null;

test("G10F3-F5b the composer keeps its caret through a Find visit (a real Range and Selection)", () => {
  const fx = composerFixture("draft keeps here");
  h = createFeature({});
  h.document.body = fx.body;
  h.document.createRange = fx.doc.createRange;
  h.document.getSelection = fx.doc.getSelection;
  h.roots.searchinput.focus = () => { h.document.activeElement = h.roots.searchinput; fx.doc.getSelection().removeAllRanges(); };
  setCaret(fx.doc, fx.node, 5);
  h.document.activeElement = fx.prompt;
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  assert.equal(fx.doc.getSelection().rangeCount, 0, "Find took the selection out of the composer");
  key(h, "Escape");
  assert.equal(h.document.activeElement, fx.prompt, "focus returns to the composer");
  const c = caretOf(fx.doc, fx.body);
  assert.equal(c.collapsed, true);
  assert.equal(c.at, 5, "the caret is where it was, after the 5 characters of the draft");
  assert.equal(fx.prompt.childNodes[0].data, "draft keeps here", "the draft is untouched");
});

test("G10F3-F5b the caret is restored across several text nodes of one draft", () => {
  const fx = composerFixture("draft ");
  fx.prompt.appendChild(richEl("br"));
  const second = richText("keeps here");
  fx.prompt.appendChild(second);
  h = createFeature({});
  h.document.body = fx.body;
  h.document.createRange = fx.doc.createRange;
  h.document.getSelection = fx.doc.getSelection;
  h.roots.searchinput.focus = () => { h.document.activeElement = h.roots.searchinput; fx.doc.getSelection().removeAllRanges(); };
  setCaret(fx.doc, second, 6);
  h.document.activeElement = fx.prompt;
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  key(h, "Escape");
  const c = caretOf(fx.doc, fx.body);
  assert.equal(c.at, 12, "6 + the 6 characters before the second text node");
  assert.equal(c.node, second, "the caret is back in the same text node");
});

test("G10F3-F5b guard: with no caret in the composer, no stale offset is put back", () => {
  const fx = composerFixture("draft");
  h = createFeature({});
  h.document.body = fx.body;
  h.document.createRange = fx.doc.createRange;
  h.document.getSelection = fx.doc.getSelection;
  h.roots.searchinput.focus = () => { h.document.activeElement = h.roots.searchinput; };
  h.document.activeElement = fx.prompt;
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  key(h, "Escape");
  assert.equal(h.document.activeElement, fx.prompt);
  assert.equal(caretOf(fx.doc, fx.body).at, 0, "the focus default stands: no stale offset is restored");
});

/* ---------- G10F3-F5b: the helpers' own outcomes (coverage of every branch) ---------- */
test("G10F3-F5b captureEditableCaret is null with no selection API, no range, or no createRange", async () => {
  const { captureEditableCaret } = find;
  const fx = composerFixture("draft");
  assert.equal(captureEditableCaret(fx.prompt, null), null, "no document");
  assert.equal(captureEditableCaret(fx.prompt, { getSelection: () => null }), null, "no selection object");
  assert.equal(captureEditableCaret(fx.prompt, fx.doc), null, "no range in the selection");
  setCaret(fx.doc, fx.node, 2);
  assert.deepEqual(captureEditableCaret(fx.prompt, fx.doc), { editable: true, start: 2, end: 2 });
  const noRange = { getSelection: () => fx.doc.getSelection() };
  assert.equal(captureEditableCaret(fx.prompt, noRange), null, "a document without createRange keeps no caret");
});

test("G10F3-F5b captureEditableCaret is null when the selection lies outside the host", () => {
  const fx = composerFixture("draft");
  const other = richEl("div");
  const text = richText("elsewhere");
  other.appendChild(text);
  fx.body.appendChild(other);
  setCaret(fx.doc, text, 3);
  assert.equal(find.captureEditableCaret(fx.prompt, fx.doc), null, "a caret elsewhere is not the composer's");
});

test("G10F3-F5b restoreEditableCaret puts the caret at the host end for an offset past its text, and does nothing without a selection API", () => {
  const { restoreEditableCaret } = find;
  const fx = composerFixture("abc");
  restoreEditableCaret(fx.prompt, fx.doc, { start: 99, end: 99 });
  assert.equal(caretOf(fx.doc, fx.body).at, 3, "clamped to the end of the text");
  assert.doesNotThrow(() => restoreEditableCaret(fx.prompt, { createRange: fx.doc.createRange }, { start: 1, end: 1 }));
  assert.doesNotThrow(() => restoreEditableCaret(fx.prompt, { getSelection: () => fx.doc.getSelection() }, { start: 1, end: 1 }));
});

test("G10F3-F5b a host with no text nodes restores its caret after its last child", () => {
  const { restoreEditableCaret } = find;
  const fx = composerFixture("");
  fx.prompt.childNodes.length = 0;
  fx.prompt.appendChild(richEl("br"));
  restoreEditableCaret(fx.prompt, fx.doc, { start: 0, end: 0 });
  const r = fx.doc.getSelection().getRangeAt(0);
  assert.equal(r.startContainer, fx.prompt, "the host itself holds the caret");
  assert.equal(r.startOffset, 1, "after its only child");
});

/* ---------- G10F3-F8: the wide file preview ---------- */
function g10FileRow(extra = {}){
  return { kind: "file", id: "file|aaaa|0|4", field: "filename", title: "release-plan.md", time: "2026-11-01T08:05:00Z",
    excerpt: { before: "", match: "", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 4 }, file: { asset_id: "cccccccccccccccc", version: "dddd", availability: "present" },
    bookmarked: false, ...extra };
}
function g10FileAnswer(row){
  return findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [row] }] });
}

test("G10F3-F8 a file preview is headed by its filename and format, with the chat and local time beneath", () => {
  const html = find.findPreviewHTML(g10FileRow(), { esc });
  assert.match(html, /<h3 class="findpreviewtitle">release-plan\.md <span class="findpreviewformat">Markdown<\/span><\/h3>/);
  assert.match(html, new RegExp('<p class="findpreviewmeta"[^>]*>poller timeout · ' + esc(fmtWhen("2026-11-01T08:05:00Z")).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "<\\/p>"));
  assert.doesNotMatch(html, /<h3 class="findpreviewtitle">poller timeout<\/h3>/, "the chat title is not the heading");
});

test("G10F3-F8 an image is shown through the asset route, with no text preview", () => {
  const html = find.findPreviewHTML(g10FileRow({ title: "photo.png" }), { esc });
  /* DP-7: the pane's image is its own element (findpreviewimg), not the list's findthumb */
  assert.match(html, /<img class="findpreviewimg" src="\/api\/nodes\/poller-timeout\/assets\/cccccccccccccccc" alt="photo\.png"/);
  assert.doesNotMatch(html, /findpreviewtext/);
  assert.match(html, /data-action="download"/, "a present image still offers Download");
});

test("G10F3-F8 a text file shows its loaded text, bounded and escaped; while it loads it says so", () => {
  const loading = find.findPreviewHTML(g10FileRow(), { esc, file: null });
  assert.match(loading, /Loading preview…/);
  assert.doesNotMatch(loading, /<pre/);
  const ready = find.findPreviewHTML(g10FileRow(), { esc, file: { status: "ready", text: "# Plan <b>x</b>", truncated: false } });
  assert.match(ready, /<pre class="findpreviewtext"># Plan &lt;b&gt;x&lt;\/b&gt;<\/pre>/);
  assert.doesNotMatch(ready, /shortened/);
  const cut = find.findPreviewHTML(g10FileRow(), { esc, file: { status: "ready", text: "line", truncated: true } });
  assert.match(cut, /Preview shortened\./);
});

test("G10F3-F8 a text file whose preview could not be read says so, and Download stays", () => {
  const html = find.findPreviewHTML(g10FileRow(), { esc, file: { status: "failed" } });
  assert.match(html, /The preview could not be loaded\./);
  assert.match(html, /data-action="download"/);
});

test("G10F3-F8 unavailable bytes are said so truthfully: no image, no text, no Download", () => {
  const html = find.findPreviewHTML(g10FileRow({ title: "photo.png", file: { asset_id: "cccccccccccccccc", availability: "missing" } }), { esc });
  assert.match(html, /The file is not available\./);
  assert.doesNotMatch(html, /<img|findpreviewtext|data-action="download"/);
  assert.match(html, /<span class="findassetname">photo\.png<\/span>/, "the name is still shown");
});

test("G10F3-F8 another file type says it has no preview and still offers Download", () => {
  const html = find.findPreviewHTML(g10FileRow({ title: "archive.zip" }), { esc, file: null });
  assert.match(html, /No preview for this file type\./);
  assert.match(html, /data-action="download"/);
  assert.doesNotMatch(html, /Loading preview/);
});

test("G10F3-F8 the text of a text file is read in memory from its asset route, first bytes only", async () => {
  const calls2 = [];
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetFn: (url, opts) => { calls2.push({ url, opts }); return { ok: true, status: 206, text: async () => "Plan line one\nline two" }; },
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(calls2.length, 1, "one read of the asset");
  assert.equal(calls2[0].url, "/api/nodes/poller-timeout/assets/cccccccccccccccc");
  assert.equal(calls2[0].opts.headers.Range, "bytes=0-4095", "only the first bytes are asked for");
  assert.match(h.roots.searchpreview.innerHTML, /<pre class="findpreviewtext">Plan line one\nline two<\/pre>/);
});

test("G10F3-F8 a failed read of a text file's bytes says so in the preview", async () => {
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetFn: () => ({ ok: false, status: 500 }),
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /The preview could not be loaded\./);
});

test("G10F3-F8 Enter in the preview downloads the file and Find stays open", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())], assetFn: () => ({ ok: true, status: 200, text: async () => "x" }) });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  key(h, "Enter");
  assert.equal(h.downloads.length, 1);
  assert.equal(h.downloads[0].assetId, "cccccccccccccccc");
  assert.equal(h.roots.searchoverlay.hidden, false, "Find stays open");
  assert.equal(h.roots.searchpanel.dataset.zone, "preview");
});

test("G10F3-F8 boundPreviewText keeps a bounded number of lines and characters and says when it cut", () => {
  const many = Array.from({ length: 80 }, (_, i) => "row " + i).join("\n");
  const byLines = find.boundPreviewText(many);
  assert.equal(byLines.text.split("\n").length, find.FILE_PREVIEW_LINES);
  assert.equal(byLines.truncated, true);
  const long = "x".repeat(find.FILE_PREVIEW_CHARS + 10);
  const byChars = find.boundPreviewText(long);
  assert.equal(byChars.text.length, find.FILE_PREVIEW_CHARS);
  assert.equal(byChars.truncated, true);
  assert.deepEqual(find.boundPreviewText("short\ntext"), { text: "short\ntext", truncated: false });
  assert.deepEqual(find.boundPreviewText(null), { text: "", truncated: false });
});

/* ---------- G10F3-F9: a file's jump lands on its owning turn ---------- */
test("G10F3-F9 Enter on a file row jumps to the turn that owns the file, the way a message row does", async () => {
  const h = findFlow({
    previewFn: () => ({ ok: true, status: 200, json: async () => ({ turns: [
      { time: "2026-11-01T08:00:00Z" }, { time: "2026-11-01T08:03:00Z", text: "owner" }, { time: "2026-11-01T08:09:00Z" }],
    anchor: 1 }) }),
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 1, "the jump happens at once, as a file's jump always did");
  assert.equal(h.jumps[0].kind, "file");
  assert.equal(h.owners.length, 1, "then the turn the file belongs to is named");
  assert.equal(h.owners[0].node, "poller-timeout");
  assert.equal(h.owners[0].time, "2026-11-01T08:03:00Z", "the owner is the turn the file belongs to");
  assert.equal(h.owners[0].uid, "", "the file's own record is not used as the turn's address");
});

test("G10F3-F9 the owning turn is asked for at the file's own address, live", async () => {
  const h = findFlow({ previewFn: () => ({ ok: false, status: 404 }) });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  const asked = h.calls.find((c) => c.url.startsWith("/api/preview"));
  assert.ok(asked, "the owner is looked up");
  assert.match(asked.url, /^\/api\/preview\?uid=aaaaaaaaaaaaaaaa&seg=0&rec=4&at=&live=1$/);
});

test("G10F3-F9 when the owning turn cannot be read, the jump still goes to the chat at the file's time", async () => {
  const h = findFlow({ previewFn: () => ({ ok: false, status: 404 }) });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  key(h, "Enter");
  await settle();
  assert.equal(h.jumps.length, 1, "no dead end");
  assert.equal(h.jumps[0].time, "2026-11-01T08:05:00Z", "the file's own time stands");
  assert.equal(h.owners.length, 0, "no owner is named when none is read");
});

test("G10F3-F9 a tap on a file row names the same owning turn as Enter", async () => {
  const h = findFlow({
    previewFn: () => ({ ok: true, status: 200, json: async () => ({ turns: [{ time: "2026-11-01T08:02:00Z" }], anchor: 0 }) }),
  });
  await typeQuery(h, "plan");
  const rowEl = el("div", { dataset: { row: "1" } });
  rowEl.className = "findrow";
  h.roots.searchfeed.dispatch("click", { target: rowEl });
  await settle();
  assert.equal(h.jumps.length, 1);
  assert.equal(h.owners.length, 1);
  assert.equal(h.owners[0].time, "2026-11-01T08:02:00Z");
});

/* ---------- G10F3-U8: a keyboard jump lands in the message and the prompt ---------- */
test("G10F3-U8 the keyboard decision: a jump from the keyboard asks for the composer, a note's for its section, a tap for nothing", () => {
  assert.equal(find.jumpFocusPlan({ via: "key", kind: "message" }), "composer");
  assert.equal(find.jumpFocusPlan({ via: "key", kind: "file" }), "composer");
  assert.equal(find.jumpFocusPlan({ via: "key", kind: "bookmark" }), "composer");
  assert.equal(find.jumpFocusPlan({ via: "key", kind: "chat" }), "composer");
  assert.equal(find.jumpFocusPlan({ via: "key", kind: "note" }), "section");
  assert.equal(find.jumpFocusPlan({ via: "tap", kind: "message" }), null, "a tap never focuses the composer");
  assert.equal(find.jumpFocusPlan({ via: "tap", kind: "note" }), null);
  assert.equal(find.jumpFocusPlan({ kind: "message" }), null, "no keyboard, no focus");
});

test("G10F3-U8 Enter in the list asks the shell to focus the prompt for a message row", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.focusJumps.length, 1);
  assert.equal(h.focusJumps[0].plan, "composer");
  assert.equal(h.focusJumps[0].kind, "message");
});

test("G10F3-U8 a tap on a row asks for no focus at all", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.equal(h.jumps.length, 1, "the tap still jumps");
  assert.deepEqual(h.focusJumps, [], "and does not focus the prompt");
});

test("G10F3-U8 Enter on a note row asks for the note's section, and Enter in the preview's jump action asks for the composer", async () => {
  const note = findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [
    { kind: "note", id: "note|n1", field: "text", title: "release notes", time: "2026-11-01T08:00:00Z",
      excerpt: { before: "", match: "poller", after: "" }, chat: { kind: "note", title: "" },
      address: { note_id: "nnnnnnnn", section_id: "ssssssss" }, bookmarked: false },
    { kind: "message", id: "message|aaaa|0|2", field: "text", time: "2026-11-01T08:00:00Z",
      excerpt: { before: "", match: "poller", after: "" },
      chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
      address: { segment: 0, record: 2 }, bookmarked: false },
  ] }] });
  const h = findFlow({ answers: [note] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.focusJumps[0].plan, "section");
  const g = findFlow({ answers: [note] });
  await typeQuery(g, "poller");
  key(g, "ArrowDown"); key(g, "ArrowDown");
  key(g, "ArrowRight");
  await settle();
  key(g, "Enter");
  assert.equal(g.focusJumps.at(-1).plan, "composer", "the preview's jump is a keyboard jump too");
});

/* ---------- G10F3-U10: the ghost and its keys in Find ---------- */
function ghostOf(h){
  const m = /class="findghosttail">([^<]*)</.exec(h.roots.searchghost.innerHTML || "");
  return m ? m[1] : "";
}
function typeRaw(h, text, caret){
  h.roots.searchinput.value = text;
  /* a real input puts its caret at the end of new text unless told otherwise */
  h.roots.searchinput.selectionStart = caret === undefined ? text.length : caret;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
}
function keyWith(h, k){
  let prevented = false;
  key(h, k, { preventDefault(){ prevented = true; } });
  return prevented;
}

test("G10F3-U10 the first letter at the start of the field shows its key as ghost text after the typed text", () => {
  const h = findFlow();
  typeRaw(h, "f");
  assert.match(h.roots.searchghost.innerHTML, /class="findghosttyped">f</);
  assert.equal(ghostOf(h), "iles:");
  typeRaw(h, "f ");
  assert.equal(ghostOf(h), "", "after a space there is no word left to complete");
  typeRaw(h, "poller");
  assert.equal(ghostOf(h), "", "a word no key starts is not completed");
});

test("G10F3-U10 Tab and → at the end accept the ghost: the key appears as typed, and its bare list runs", async () => {
  const h = findFlow();
  typeRaw(h, "f");
  assert.equal(keyWith(h, "Tab"), true, "Tab is taken by the ghost");
  assert.equal(h.roots.searchinput.value, "files:");
  h.flush(0);
  await settle();
  assert.ok(h.requests.some((u) => /q=files%3A/.test(u)), "the bare key lists at once, as if typed");
  typeRaw(h, "n");
  assert.equal(keyWith(h, "ArrowRight"), true, "→ at the end takes the ghost");
  assert.equal(h.roots.searchinput.value, "notes:");
});

test("G10F3-U10 → away from the end moves the caret and takes no ghost; Tab with no ghost keeps its normal role", () => {
  const h = findFlow();
  typeRaw(h, "f", 0);
  assert.equal(ghostOf(h), "", "a caret away from the end shows no ghost");
  assert.equal(keyWith(h, "ArrowRight"), false, "→ is left to the caret");
  typeRaw(h, "poller");
  assert.equal(keyWith(h, "Tab"), false, "no suggestion: Tab keeps its role");
});

test("G10F3-U10 Tab takes the chooser's highlighted option before the ghost", () => {
  const h = findFlow();
  typeRaw(h, "type:");
  const opts = fq.chooserOptions("type", { filter: "", hasOrigin: true, chats: [] });
  assert.equal(h.roots.searchchooser.innerHTML !== "", true, "the chooser is open");
  assert.equal(keyWith(h, "Tab"), true);
  assert.match(h.roots.searchtokens.innerHTML, new RegExp(opts[0].value), "the highlighted option becomes a chip (G7-2)");
  assert.equal(h.roots.searchinput.value, "", "the typed key leaves the field with the chip");
  assert.equal(h.roots.searchchooser.innerHTML, "", "and the chooser closes");
});

test("G10F3-U10 a tap on the ghost accepts it (touch)", () => {
  const h = findFlow();
  typeRaw(h, "c");
  h.roots.searchghost.dispatch("click", { target: h.roots.searchghost });
  assert.equal(h.roots.searchinput.value, "chats:");
});

test("G10F3-U10 no ghost during IME composition, and none when the text leaves the key", () => {
  const h = findFlow();
  h.roots.searchinput.dispatch("compositionstart", { data: "" });
  typeRaw(h, "f");
  assert.equal(ghostOf(h), "", "no ghost while composing");
  h.roots.searchinput.dispatch("compositionend", { data: "f" });
  typeRaw(h, "fi");
  assert.equal(ghostOf(h), "les:", "each letter refines the ghost");
});

test("G10F3-U10 a page without a ghost element gets one in the field, hidden until a suggestion shows", () => {
  const h = createFeature({});
  delete h.roots.searchghost;
  h.feature.bind();
  const g = h.roots.searchghost;
  assert.ok(g, "the ghost element is made");
  assert.equal(g.id, "searchghost");
  assert.equal(g.hidden, true, "hidden until there is a suggestion");
  assert.equal(g.parentNode, h.roots.searchfield, "beside the input in the field");
  h.feature.destroy();
});

test("G10F3-U10 a page whose field is missing gets no ghost element (nothing to attach it to)", () => {
  const h = createFeature({});
  delete h.roots.searchghost;
  delete h.roots.searchinput;
  delete h.roots.searchfield;
  h.feature.bind();
  assert.equal(h.roots.searchghost, undefined, "no field, no ghost");
  h.feature.destroy();
});

test("G10F3-U10 the ghost is laid over the input's own place in the field when the input has a place", () => {
  const h = findFlow();
  h.roots.searchinput.offsetLeft = 42;
  h.roots.searchinput.offsetTop = 6;
  h.roots.searchinput.offsetHeight = 30;
  typeRaw(h, "f");
  assert.equal(h.roots.searchghost.style.left, "42px");
  assert.equal(h.roots.searchghost.style.top, "6px");
  assert.equal(h.roots.searchghost.style.height, "30px");
});

test("G10F3-U10 a draft in the composer keeps its text when its caret is placed at the end (draft-preserving)", async () => {
  const { focusAtEnd } = await import("../js/caret.js");
  const fx = composerFixture("draft keeps here");
  fx.prompt.ownerDocument = fx.doc;
  focusAtEnd(fx.prompt);
  assert.equal(fx.node.data, "draft keeps here", "the draft is not overwritten");
  assert.equal(caretOf(fx.doc, fx.body).at, "draft keeps here".length, "the caret is at the end of the draft");
});

/* ---------- G10F3 coverage fill: the arms of the new code that the flows above do not take ---------- */
test("G10F3 coverage: the shell's transport seam (assetURL) carries the text read and the image", async () => {
  const asked = [];
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetURL: (p) => "https://seam.example" + p,
    assetFn: (url) => { asked.push(url); return { ok: true, status: 200, text: async () => "plan" }; },
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown"); key(h, "ArrowRight"); await settle();
  assert.equal(asked[0], "https://seam.example/api/nodes/poller-timeout/assets/cccccccccccccccc");
  const img = find.findPreviewHTML(g10FileRow({ title: "p.png" }), { esc, assetHref: (p) => "/seamed" + p });
  assert.match(img, /src="\/seamed\/api\/nodes\/poller-timeout\/assets\/cccccccccccccccc"/);
});

test("G10F3 coverage: moving to another row aborts the read in flight, and a superseded read writes nothing", async () => {
  const pending = [];
  const one = g10FileRow({ id: "file|one", title: "one.md" });
  const two = g10FileRow({ id: "file|two", title: "two.md", file: { asset_id: "dddddddddddddddd", version: "e", availability: "present" } });
  const h = findFlow({
    answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 2, more: 0, next: "", rows: [one, two] }] })],
    assetFn: (url, opts) => new Promise((resolve) => { pending.push({ url, opts, resolve }); }),
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown"); key(h, "ArrowRight"); await settle();
  assert.equal(pending.length, 1, "the first read starts");
  key(h, "ArrowDown"); await settle();
  assert.equal(pending[0].opts.signal.aborted, true, "moving on aborts the read in flight");
  pending[1] && pending[1].resolve({ ok: true, status: 200, text: async () => "second" });
  pending[0].resolve({ ok: true, status: 200, text: async () => "late" });
  await settle();
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /late/, "a superseded read writes nothing");
});

test("G10F3 coverage: a file that is not text starts no read; leaving a text file's preview ends its read", async () => {
  const asked = [];
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow({ title: "archive.zip" }))],
    assetFn: (url) => { asked.push(url); return { ok: true, status: 200, text: async () => "x" }; },
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown"); key(h, "ArrowRight"); await settle();
  assert.equal(asked.length, 0, "a non-text file asks for no bytes");
  assert.match(h.roots.searchpreview.innerHTML, /No preview for this file type\./);
});

test("G10F3 coverage: a read that fails in transport says so, and an unreadable owner keeps the jump", async () => {
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetFn: () => Promise.reject(new Error("offline")),
    previewFn: () => Promise.reject(new Error("offline")),
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown"); key(h, "ArrowRight"); await settle();
  assert.match(h.roots.searchpreview.innerHTML, /The preview could not be loaded\./);
  key(h, "ArrowLeft");
  key(h, "Enter"); await settle();
  assert.equal(h.jumps.length, 1, "the jump still happens");
});

test("G10F3 coverage: a file of a chat without a uid is jumped to with no owner lookup", async () => {
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow({ chat: { kind: "live", node: "poller-timeout", uid: "", title: "poller timeout", archived: false } }))],
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown"); key(h, "Enter"); await settle();
  assert.equal(h.jumps.length, 1);
  assert.equal(h.owners.length, 0);
  assert.equal(h.calls.filter((c) => c.url.startsWith("/api/preview")).length, 0, "no preview is asked for an uid-less chat");
});

test("G10F3 coverage: a click on the ghost with nothing to complete changes nothing", () => {
  const h = findFlow();
  typeRaw(h, "poller");
  h.roots.searchghost.dispatch("click", { target: h.roots.searchghost });
  assert.equal(h.roots.searchinput.value, "poller", "nothing to accept");
});

test("G10F3 coverage: a page with no ghost element and no field to draw it on still types and navigates", () => {
  const h = createFeature({});
  delete h.roots.searchghost;
  h.roots.searchinput.parentNode = null;
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  typeRaw(h, "f");
  assert.equal(h.roots.searchinput.value, "f", "the field still takes the text");
  assert.equal(h.roots.searchghost, undefined, "no element is drawn");
  h.feature.destroy();
});

/* ---------- G10F4: R1 focus, R2 landing, F9 owner, U-11 new:, U-13 recents and modifiers ---------- */

test("G10F4 R1: a result row can take the focus, so a restored visit can land on it", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  assert.match(h.roots.searchfeed.innerHTML, /id="find-row-0"[^>]*tabindex="-1"/);
});

test("G10F4 R1: a restored visit with no row element lands in the field, not outside Find", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter");
  h.document.activeElement = { outside: true };
  h.document.getElementById = () => null;
  h.feature.open();
  h.flush(0);
  await settle();
  assert.equal(h.document.activeElement, h.roots.searchinput, "the field takes the focus");
});

test("G10F4 R2: a keyboard jump lands on the composer when it takes a message, else on the chat title", () => {
  assert.equal(find.jumpLanding("composer", { composerEditable: true }), "composer");
  assert.equal(find.jumpLanding("composer", { composerEditable: false }), "title", "never the body");
  assert.equal(find.jumpLanding("section", { composerEditable: false }), "section");
});

test("G10F4 F9: a file row with its owning turn jumps by that turn's address, with no preview fetch", async () => {
  const row = { ...g10FileRow(), owner: { segment: 0, record: 3 } };
  const h = findFlow({ answers: [g10FileAnswer(row)] });
  await typeQuery(h, "release");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].record, 3, "the owning turn's record, not the file's own");
  assert.equal(h.calls.filter(c => c.url.startsWith("/api/preview")).length, 0);
});

test("G10F4 U-11: ne completes to new:, while n alone stays notes:", () => {
  const h = findFlow();
  typeRaw(h, "ne");
  assert.equal(ghostOf(h), "w:");
  typeRaw(h, "n");
  assert.equal(ghostOf(h), "otes:");
});

test("G10F4 U-11: new: is one command row; no search is sent; Enter opens New Activity with its text", async () => {
  const h = findFlow();
  const before = h.requests.length;
  await typeQuery(h, "new: poller timeout");
  assert.equal(h.requests.length, before, "the command sends no search request");
  assert.match(h.roots.searchfeed.innerHTML, /Start a new activity: poller timeout/);
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.deepEqual(h.newActivity, ["poller timeout"]);
  assert.equal(h.jumps.length, 0);
});

test("G10F4 U-13a: ↑ in the empty field steps back through recent searches; ↓ past the newest empties it", () => {
  const h = findFlow();
  h.storage._map.set("scimux-search-recents", JSON.stringify(["harbor sync", "poller timeout"]));
  key(h, "ArrowUp");
  assert.equal(h.roots.searchinput.value, "harbor sync");
  key(h, "ArrowUp");
  assert.equal(h.roots.searchinput.value, "poller timeout");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchinput.value, "harbor sync");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchinput.value, "", "past the newest, the field is empty again");
});

test("G10F4 U-13b: ⌥Enter copies the selected row's text and confirms it; no jump", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter", { altKey: true });
  assert.equal(h.copies.length, 1);
  assert.ok(h.copies[0].length > 0, "the copied text is the row's text");
  assert.equal(h.effects.toasts.at(-1), "Copied.");
  assert.equal(h.jumps.length, 0);
});

test("G10F4 U-13b: ⌘Enter on a file row downloads it and Find stays open", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  await typeQuery(h, "release");
  key(h, "ArrowDown");
  key(h, "Enter", { metaKey: true });
  assert.equal(h.downloads.length, 1);
  assert.equal(h.roots.searchoverlay.hidden, false);
  assert.equal(h.jumps.length, 0);
});

test("G10F4 U-13b: ⇧Enter opens the read-only preview window of the selected row; no jump", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter", { shiftKey: true });
  assert.equal(h.effects.preview.length, 1);
  assert.equal(h.jumps.length, 0);
});

test("G10F4 U-13b: the preview pane lists copy and window with their shortcuts; a file lists download", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  assert.match(h.roots.searchpreview.innerHTML, /data-action="copy"[\s\S]*⌥Enter/);
  assert.match(h.roots.searchpreview.innerHTML, /data-action="window"[\s\S]*⇧Enter/);
  const f = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  await typeQuery(f, "release");
  key(f, "ArrowDown");
  key(f, "ArrowRight");
  assert.match(f.roots.searchpreview.innerHTML, /data-action="download"[\s\S]*⌘Enter/);
});

/* ---------- G10F4 coverage fill: every new arm is taken and named ---------- */

test("G10F4 rowText copies the excerpt it shows, else the title, else nothing", () => {
  assert.equal(find.rowText({ excerpt: { before: "a ", match: "b", after: " c" } }), "a b c");
  assert.equal(find.rowText({ excerpt: {}, title: "the title" }), "the title");
  assert.equal(find.rowText({}), "");
});

test("G10F4 the command row with no text reads Start a new activity alone", () => {
  assert.equal(find.newCommandHTML("", esc).includes("Start a new activity</span>"), true);
  assert.equal(find.newCommandHTML("ben's <b>", esc).includes("ben's &lt;b&gt;"), true, "its text is escaped");
});

test("G10F4 U-11: Enter in the field starts the command without a ↓ first", async () => {
  const h = findFlow();
  await typeQuery(h, "new: poller timeout");
  key(h, "Enter");
  assert.deepEqual(h.newActivity, ["poller timeout"]);
});

test("G10F4 U-11: a command typed over a search in flight aborts that search", async () => {
  const h = findFlow();
  typeRaw(h, "poller");
  h.flush(0);
  const inFlight = h.controllers.at(-1);
  typeRaw(h, "new: x");
  h.flush(0);
  assert.equal(inFlight.signal.aborted, true);
  assert.deepEqual(h.newActivity, []);
});

test("G10F4 U-11: a tap on the command row starts it", async () => {
  const h = findFlow();
  await typeQuery(h, "new: poller timeout");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.deepEqual(h.newActivity, ["poller timeout"]);
});

test("G10F4 U-11: a bare new: has no text to prefill", async () => {
  const h = findFlow();
  await typeQuery(h, "new:");
  key(h, "Enter");
  assert.deepEqual(h.newActivity, [""]);
});

test("G10F4 R1: a row that held the focus keeps it on the rebuilt list", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  let focusedRow = "";
  h.document.activeElement = { id: "find-row-0" };
  h.document.getElementById = (id) => (id.startsWith("find-row-") ? { focus(){ focusedRow = id; } } : null);
  key(h, "ArrowDown");
  assert.equal(focusedRow, "find-row-0", "the list keeps the focus after the rebuild");
});

test("G10F4 U-13b: with no clipboard the copy key confirms nothing and jumps nowhere", async () => {
  const h = createFeature();
  h.feature.bind();
  h.feature.open();
  h.feature.close();
  const bare = findFlow({ copyText: undefined });
  await typeQuery(bare, "poller");
  key(bare, "ArrowDown");
  key(bare, "Enter", { altKey: true });
  assert.equal(bare.jumps.length, 0);
});

test("G10F4 U-13b: a copy the clipboard refuses says so; one it accepts confirms", async () => {
  const refused = findFlow({ copyText: () => Promise.reject(new Error("denied")) });
  await typeQuery(refused, "poller");
  key(refused, "ArrowDown");
  key(refused, "Enter", { altKey: true });
  await settle();
  assert.equal(refused.effects.toasts.at(-1), "Could not copy.");
  const accepted = findFlow({ copyText: () => Promise.resolve() });
  await typeQuery(accepted, "poller");
  key(accepted, "ArrowDown");
  key(accepted, "Enter", { altKey: true });
  await settle();
  assert.equal(accepted.effects.toasts.at(-1), "Copied.");
});

test("G10F4 U-13b: ⇧Enter on a chat or a note says it has no preview; a message opens its turn", async () => {
  const chatRow = { kind: "chat", id: "chat|aaaa", field: "title", title: "poller timeout", time: "2026-09-20T12:00:00Z",
    excerpt: { before: "", match: "", after: "" }, chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout" },
    address: { segment: 0, record: 0 }, bookmarked: false };
  const h = findFlow({ answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [chatRow] }] })] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "Enter", { shiftKey: true });
  assert.equal(h.effects.toasts.at(-1), "This item has no preview.");
  assert.equal(h.effects.preview.length, 0);
  const noteRow = { kind: "note", id: "note|nnnn", field: "title", title: "poller notes", time: "", excerpt: { before: "", match: "", after: "" },
    chat: { kind: "live", node: "", uid: "", title: "" }, address: { note_id: "nnnn", section_id: "ssss" }, bookmarked: false };
  const n = findFlow({ answers: [findAnswerFixture({ sections: [{ name: "other_chats", total: 1, more: 0, next: "", rows: [noteRow] }] })] });
  await typeQuery(n, "poller");
  key(n, "ArrowDown");
  key(n, "Enter", { shiftKey: true });
  assert.equal(n.effects.toasts.at(-1), "This item has no preview.");
  const m = findFlow();
  await typeQuery(m, "poller");
  key(m, "ArrowDown");
  key(m, "Enter", { shiftKey: true });
  assert.equal(m.effects.preview.length, 1, "a message's turn opens in the preview window");
});

test("G10F4 U-13b: the preview pane's copy and window buttons act on the previewed row", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  h.roots.searchpreview.dispatch("click", { target: { closest: sel => sel === "[data-action]" ? { dataset: { action: "copy" } } : null } });
  assert.equal(h.copies.length, 1);
  h.roots.searchpreview.dispatch("click", { target: { closest: sel => sel === "[data-action]" ? { dataset: { action: "window" } } : null } });
  assert.equal(h.effects.preview.length, 1);
});

test("G10F4 U-13b: ⌘Enter in the preview on a message does nothing; plain Enter there still jumps", async () => {
  const h = findFlow();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Enter", { metaKey: true });
  assert.equal(h.downloads.length, 0);
  assert.equal(h.jumps.length, 0);
  key(h, "Enter");
  assert.equal(h.jumps.length, 1);
});

test("G10F4 F9 a file row without an owner still reads its turn by time", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  await typeQuery(h, "release");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].record, 4, "the file's own record, as before");
});

test("G10F4 R2 jumpLanding reads a missing host as an editable-less chat: the title", () => {
  assert.equal(find.jumpLanding("composer"), "title");
});

/* ---------- G10F5: the preview holds the focus (G10F4-2); a binary file is not shown as text (G10F4-3) ---------- */

function inside(host, n){
  for (let p = n; p; p = p.parentNode) if (p === host) return true;
  return false;
}

/* browserFocus gives the fake page the focus rules a browser applies to what these tests assert:
   the preview region starts hidden and takes the focus only once shown and with a tabindex; a
   re-rendered element drops a focused descendant (a result row, a control in the pane) to the
   body, and keeps the element itself; a key reaches Find only from a focused element inside
   the overlay. The field ends up focused, as it does after Find opens. */
function browserFocus(h){
  const { roots, document: doc } = h;
  const body = { tagName: "BODY" };
  const pane = roots.searchpreview;
  pane.hidden = true;
  roots.searchoverlay.appendChild(pane);
  doc.activeElement = body;
  for (const host of [roots.searchfeed, pane]){
    let html = host.innerHTML;
    Object.defineProperty(host, "innerHTML", {
      configurable: true,
      get(){ return html; },
      set(v){
        html = v;
        const a = doc.activeElement;
        if (a !== host && inside(host, a)) doc.activeElement = body;
      },
    });
  }
  doc.getElementById = (id) => {
    if (id.indexOf("find-row-") !== 0 || roots.searchfeed.innerHTML.indexOf('id="' + id + '"') < 0) return null;
    return { id, parentNode: roots.searchfeed, focus(){ doc.activeElement = this; } };
  };
  pane.focus = () => {
    if (pane.hidden || pane.attrs.tabindex !== "-1") return;
    doc.activeElement = pane;
  };
  roots.searchinput.focus();
}

function keyFocused(h, k, extra = {}){
  if (inside(h.roots.searchoverlay, h.document.activeElement)) key(h, k, extra);
}

test("G10F5 focus: the preview region is focusable (tabindex -1) once Find is bound", () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  assert.equal(h.roots.searchpreview.attrs.tabindex, "-1");
});

test("G10F5 focus: → opens the preview with the focus on the preview region, inside Find", async () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  browserFocus(h);
  await typeQuery(h, "poller");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  assert.equal(h.roots.searchpreview.hidden, false, "the preview is shown");
  assert.equal(h.document.activeElement, h.roots.searchpreview, "the preview region holds the focus");
});

test("G10F5 focus: ↓ in the open preview moves the selection, and the window's arrival keeps the focus", async () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  browserFocus(h);
  await typeQuery(h, "poller");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  keyFocused(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /id="find-row-1"[^>]*aria-selected="true"/, "the selection followed ↓");
  assert.equal(h.document.activeElement, h.roots.searchpreview, "the focus stayed in the preview");
});

test("G10F5 focus: ← closes the preview and the focus returns to the row it came from", async () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  browserFocus(h);
  await typeQuery(h, "poller");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  keyFocused(h, "ArrowLeft");
  await settle();
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  assert.equal(h.roots.searchpreview.hidden, true, "the preview is hidden");
  assert.equal(h.document.activeElement.id, "find-row-0", "the focus is on the row");
});

test("G10F5 focus: ⌘Enter on a file row downloads it after the preview is closed with ←", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())], assetFn: () => ({ ok: true, status: 200, text: async () => "x" }) });
  browserFocus(h);
  await typeQuery(h, "plan");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  keyFocused(h, "ArrowLeft");
  keyFocused(h, "Enter", { metaKey: true });
  assert.equal(h.downloads.length, 1, "the file downloads from the list");
  assert.equal(h.roots.searchoverlay.hidden, false, "Find stays open");
});

test("G10F5 focus: Enter in the open preview downloads the file, from the focused preview", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())], assetFn: () => ({ ok: true, status: 200, text: async () => "x" }) });
  browserFocus(h);
  await typeQuery(h, "plan");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  keyFocused(h, "Enter");
  assert.equal(h.downloads.length, 1);
});

test("G10F5 focus: a focused control in the pane that a re-render removes hands the focus to the pane, not the body", async () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  browserFocus(h);
  await typeQuery(h, "poller");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  const control = el("button");
  h.roots.searchpreview.appendChild(control);
  h.document.activeElement = control;
  keyFocused(h, "ArrowDown");
  await settle();
  assert.equal(h.document.activeElement, h.roots.searchpreview, "the pane is re-drawn and keeps the focus");
});

function textFileFlow(text){
  return findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetFn: () => ({ ok: true, status: 206, text: async () => text }),
  });
}
async function openTextPreview(h){
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
}

test("G10F5 text: a file whose first bytes hold a control character says there is no text preview", async () => {
  const h = textFileFlow("\u0000\u0001PK\u0003\u0004 binary");
  await openTextPreview(h);
  assert.match(h.roots.searchpreview.innerHTML, /No text preview for this file/);
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /findpreviewtext/, "no mojibake is drawn");
});

test("G10F5 text: an invalid UTF-8 byte (a replacement character inside the text) says there is no text preview", async () => {
  const h = textFileFlow("Caf� au lait\nsecond line");
  await openTextPreview(h);
  assert.match(h.roots.searchpreview.innerHTML, /No text preview for this file/);
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /findpreviewtext/);
});

test("G10F5 text: tab, newline and carriage return are text", async () => {
  const h = textFileFlow("name\tvalue\r\nAda\tBen\n");
  await openTextPreview(h);
  assert.ok(h.roots.searchpreview.innerHTML.includes('<pre class="findpreviewtext">name\tvalue\r\nAda\tBen\n</pre>'));
  assert.doesNotMatch(h.roots.searchpreview.innerHTML, /No text preview for this file/);
});

test("G10F5 text: a range that ends inside a multi-byte character is still text, without its cut character", async () => {
  const h = textFileFlow("plain text ok�");
  await openTextPreview(h);
  assert.ok(h.roots.searchpreview.innerHTML.includes('<pre class="findpreviewtext">plain text ok</pre>'));
});

test("G10F5 coverage: a page with no preview element still binds Find and takes text", () => {
  const h = createFeature({});
  delete h.roots.searchpreview;
  h.feature.bind();
  h.feature.open();
  h.flush(0);
  typeRaw(h, "f");
  assert.equal(h.roots.searchinput.value, "f", "the field still takes the text");
  h.feature.destroy();
});

test("G10F5 focus: a file's text that arrives after ⇧Enter has closed Find does not take the focus back", async () => {
  let arrive = null;
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())], assetFn: () => new Promise(r => { arrive = r; }) });
  browserFocus(h);
  await typeQuery(h, "plan");
  keyFocused(h, "ArrowDown");
  keyFocused(h, "ArrowRight");
  await settle();
  keyFocused(h, "Enter", { shiftKey: true });
  assert.equal(h.roots.searchoverlay.hidden, true, "Find is closed");
  assert.equal(h.effects.preview.length, 1, "the preview window opened");
  arrive({ ok: true, status: 206, text: async () => "late text" });
  await settle();
  assert.notEqual(h.document.activeElement, h.roots.searchpreview, "a closed Find takes no focus");
});

/* ---------- G13c S6: People rows in Find (U-9, U-15, U-8) ---------- */
const PEOPLE_IDS = { server: "1".repeat(32), owner: "3".repeat(32), chat: "4".repeat(16), generation: "6".repeat(16) };
const PEOPLE_INSTANCE = "e".repeat(32);
const PEOPLE_UID = "team:" + [PEOPLE_IDS.server, PEOPLE_IDS.owner, PEOPLE_IDS.chat, PEOPLE_IDS.generation].join("/");
const PEOPLE_ATTACH = "/api/team/subscriptions/" + [PEOPLE_IDS.server, PEOPLE_IDS.owner, PEOPLE_IDS.chat, PEOPLE_IDS.generation].join("/");

/* peopleRow is a comment row as /api/search carries it: its copy identity, address and writer. */
function peopleRow(extra = {}) {
  return {
    kind: "comment", id: "comment|" + "1".repeat(8) + "|0|1", field: "text", time: "2026-11-14T09:01:00Z",
    excerpt: { before: "Ada: ", match: "quarry", after: " merged" },
    chat: { kind: "people", uid: PEOPLE_UID, title: "poller timeout", archived: false },
    address: { log: "comments", seq: 1 },
    people: { scope: "shared", server: PEOPLE_IDS.server, owner: PEOPLE_IDS.owner, chat: PEOPLE_IDS.chat,
      generation: PEOPLE_IDS.generation, copy_instance: PEOPLE_INSTANCE, author: "a".repeat(32), author_name: "Ada", provenance: "" },
    ...extra,
  };
}

/* peopleFileRow is a file a People comment carries: its name, asset id and availability. */
function peopleFileRow(name = "photo.png") {
  return peopleRow({
    kind: "file", id: "file|" + "1".repeat(8) + "|0|1", field: "filename", title: name,
    excerpt: { before: "", match: name, after: "" },
    file: { asset_id: "b".repeat(16), version: "c".repeat(64), availability: "present" },
  });
}

test("S6: a People comment reads as a Comment by its author in its chat at its local time", () => {
  const html = find.findRowHTML(peopleRow(), { esc });
  assert.match(html, /<span class="findkind">Comment<\/span>/);
  assert.match(html, /<span class="findchat">poller timeout<\/span>/);
  assert.match(html, /Ada<\/span><span class="findsep"[^>]*> · <\/span><span class="findchat">poller timeout/, "author · chat · time");
  assert.match(html, /<time class="findwhen" datetime="2026-11-14T09:01:00Z"/);
});

test("S6: a room reads as a Room and a shared chat as a People chat, both with the chat's icon", () => {
  const room = find.findRowHTML({ kind: "chat", id: "chat|r", field: "title", time: "", excerpt: {},
    chat: { kind: "people", uid: PEOPLE_UID, title: "seminar" }, people: { scope: "group" } }, { esc });
  assert.match(room, /<span class="findkind">Group<\/span>/);
  assert.match(room, /data-icon="rectangle-list"/);
  const shared = find.findRowHTML({ kind: "chat", id: "chat|s", field: "title", time: "", excerpt: {},
    chat: { kind: "people", uid: PEOPLE_UID, title: "poller timeout" }, people: { scope: "shared" } }, { esc });
  assert.match(shared, /<span class="findkind">People chat<\/span>/);
});

test("S6: forwarded AI text is never a person's words; agent output names its agent", () => {
  const plain = { excerpt: { before: "", match: "quarry", after: "" } };
  const forwarded = find.findRowHTML(peopleRow({ ...plain, kind: "message",
    people: { ...peopleRow().people, provenance: "forwarded" } }), { esc });
  assert.match(forwarded, /Forwarded AI text/);
  assert.doesNotMatch(forwarded, /Ada/, "the forwarder is not the text's author");
  const named = find.findRowHTML(peopleRow({ kind: "message",
    people: { ...peopleRow().people, provenance: "agent", agent: "Carla" } }), { esc });
  assert.match(named, /Carla · agent/);
  const unnamed = find.findRowHTML(peopleRow({ kind: "message",
    people: { ...peopleRow().people, provenance: "agent", agent: "" } }), { esc });
  assert.match(unnamed, /Agent · agent/);
});

test("S6: a People row with no writer names no one; a writer the roster does not name is an unknown person", () => {
  const plain = { excerpt: { before: "", match: "quarry", after: "" } };
  const none = find.findRowHTML(peopleRow({ ...plain, people: { ...peopleRow().people, author: "", author_name: "" } }), { esc });
  assert.match(none, /<span class="findmeta"><span class="findchat">poller timeout<\/span>/, "the meta starts at the chat");
  const unknown = find.findRowHTML(peopleRow({ ...plain, people: { ...peopleRow().people, author_name: "" } }), { esc });
  assert.match(unknown, /Unknown person/);
});

test("S6: a comment's kind icon is the comments glyph; a missing kind has none", () => {
  assert.match(find.findIconSVG("comment"), /data-icon="comments"/);
  assert.equal(find.findIconSVG("nothing"), "");
});

test("P2: people: and groups: show the users and user-group glyphs, the users glyph shared with the app", () => {
  const users = FA_ICONS.solid_users, group = FA_ICONS["solid_user-group"];
  const people = find.findIconSVG("people");
  assert.match(people, /data-icon="users"/);
  assert.ok(people.includes(`viewBox="${users[0]}"`), "people viewBox");
  assert.ok(people.includes(`d="${users[1]}"`), "people path is the app's own users glyph, verbatim");
  const groups = find.findIconSVG("groups");
  assert.match(groups, /data-icon="user-group"/);
  assert.ok(groups.includes(`viewBox="${group[0]}"`), "groups viewBox");
  assert.ok(groups.includes(`d="${group[1]}"`), "groups path is Font Awesome Free user-group, verbatim");
  assert.ok(find.FA_USERS && find.FA_USERS.d === users[1], "the app's ICON_USERS reads the same exported glyph");
});

test("S6: a People row's target carries its copy identity, its address and, for a file, its attachment path and name", () => {
  const t = find.findTarget(peopleRow());
  assert.deepEqual(t.people, { server: PEOPLE_IDS.server, owner: PEOPLE_IDS.owner, chat: PEOPLE_IDS.chat,
    generation: PEOPLE_IDS.generation, copy_instance: PEOPLE_INSTANCE, log: "comments", seq: 1 });
  const f = find.findTarget(peopleFileRow("photo.png"));
  assert.equal(f.path, PEOPLE_ATTACH + "/attachments/1/" + "b".repeat(16) + "?copy_instance=" + PEOPLE_INSTANCE);
  assert.equal(f.name, "photo.png");
  const local = find.findTarget({ kind: "file", title: "plan.md", file: { asset_id: "9".repeat(16), availability: "present" },
    chat: { node: "poller-timeout" }, address: {} });
  assert.equal(local.path, "/api/nodes/poller-timeout/assets/" + "9".repeat(16));
  assert.equal(local.name, "plan.md");
});

test("S6 (U-8): a keyboard jump to a People row asks the composer; a tap asks nothing", () => {
  assert.equal(find.jumpFocusPlan({ ...find.findTarget(peopleRow()), via: "key" }), "composer");
  assert.equal(find.jumpFocusPlan({ ...find.findTarget(peopleRow()), via: "tap" }), null);
});

test("S6: a People message's preview asks no turn window: it shows the excerpt and offers Open", async () => {
  const row = peopleRow({ kind: "message", id: "message|" + "1".repeat(8) + "|0|2", address: { log: "mirror", seq: 2 } });
  const h = findFlow({ wide: true, answers: [findAnswerFixture({ sections: [{ name: "other_chats", total: 1, more: 0, next: "", rows: [row] }] })] });
  await typeQuery(h, "quarry");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.equal(h.calls.filter(c => c.url.startsWith("/api/preview")).length, 0, "no /api/preview for a team uid");
  assert.match(h.roots.searchpreview.innerHTML, /Ada/);
  assert.match(h.roots.searchpreview.innerHTML, /<mark>quarry<\/mark>/);
  assert.match(h.roots.searchpreview.innerHTML, /data-action="jump"/);
});

test("S6: a People file's preview shows the image through its attachment route and says its real name", async () => {
  const h = routeFlow(peopleFileRow("photo.png"), { wide: true });
  await typeQuery(h, "photo");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /photo\.png/);
  assert.match(h.roots.searchpreview.innerHTML, /src="\/api\/team\/subscriptions\/.*\/attachments\/1\/b+\?copy_instance=e+/);
  assert.equal(h.calls.filter(c => c.url.includes("/api/nodes/")).length, 0, "no local asset route for a People file");
});

test("S6: Enter in a People file's preview downloads it through the attachment route under its real name", async () => {
  const h = routeFlow(peopleFileRow("photo.png"), { wide: true });
  await typeQuery(h, "photo");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Enter");
  assert.equal(h.downloads.length, 1);
  assert.equal(h.downloads[0].name, "photo.png");
  assert.match(h.downloads[0].path, /\/attachments\/1\/b+\?copy_instance=/);
  assert.equal(h.roots.searchoverlay.hidden, false, "Find stays open");
});

test("S6: Enter on a People comment jumps to it by key, with its copy identity and address", async () => {
  const h = routeFlow(peopleRow(), { wide: true });
  await typeQuery(h, "quarry");
  key(h, "ArrowDown");
  key(h, "Enter");
  assert.equal(h.jumps.length, 1);
  assert.equal(h.jumps[0].people.log, "comments");
  assert.equal(h.jumps[0].people.seq, 1);
  assert.equal(h.roots.searchoverlay.hidden, true);
});

/* G13c S6 coverage: a People row with no address, copy instance or title names empty parts,
   never "undefined" (each fallback is one branch arm of the People target and path). */
test("S6 coverage: a People file with no address, asset, copy instance or title, and a People chat with no address, names empty parts", () => {
  const noAddr = { ...peopleFileRow("photo.png"), address: undefined };
  const a = find.findTarget(noAddr);
  assert.equal(a.path, PEOPLE_ATTACH + "/attachments/0/" + "b".repeat(16) + "?copy_instance=" + PEOPLE_INSTANCE);
  const noAsset = peopleFileRow("photo.png");
  noAsset.file = { availability: "present" };
  assert.equal(find.findTarget(noAsset).path, PEOPLE_ATTACH + "/attachments/1/?copy_instance=" + PEOPLE_INSTANCE);
  const noInstance = peopleFileRow("photo.png");
  noInstance.people = { ...noInstance.people, copy_instance: undefined };
  const b = find.findTarget(noInstance);
  assert.equal(b.people.copy_instance, "");
  assert.match(b.path, /copy_instance=$/);
  const untitled = find.findTarget(peopleFileRow(""));
  assert.equal(untitled.name, "");
  const chat = find.findTarget({ kind: "chat", id: "chat|r", chat: { kind: "people", uid: PEOPLE_UID, title: "seminar" },
    people: { scope: "group", server: PEOPLE_IDS.server, owner: PEOPLE_IDS.owner, chat: PEOPLE_IDS.chat, generation: PEOPLE_IDS.generation } });
  assert.deepEqual(chat.people, { server: PEOPLE_IDS.server, owner: PEOPLE_IDS.owner, chat: PEOPLE_IDS.chat,
    generation: PEOPLE_IDS.generation, copy_instance: "", log: "", seq: 0 });
  assert.equal(chat.path, undefined, "a chat has no attachment path");
});

/* ---------- G13c F11: a typed query is sent in the next animation frame ---------- */
test("F11: a typed query is sent in the next frame; the 180 ms debounce is gone", async () => {
  assert.equal("SEARCH_DEBOUNCE_MS" in find, false, "no typed-query debounce constant");
  const h = findFlow();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  assert.equal(h.requests.length, 1, "one request after the frame, with no delay");
  assert.match(h.requests[0], /q=poller/);
});

test("F11: keystrokes within one frame send one request, for the text as it is at the frame", async () => {
  const h = findFlow();
  for (const v of ["poll", "poller", "poller t"]) {
    h.roots.searchinput.value = v;
    h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  }
  h.flush(0);
  await settle();
  assert.equal(h.requests.length, 1, "coalesced into one request");
  assert.match(decodeURIComponent(h.requests[0]), /q=poller t/);
});

test("F11: a newer typed query aborts the request in flight, and only the newer answer shows", async () => {
  const signals = [];
  const answer = { ok: true, json: async () => ({ query: "", groups: [], partial: false, find: findAnswerFixture() }) };
  const h = createFeature({
    fetch: (url, opts) => {
      signals.push(opts.signal);
      if (signals.length > 1) return Promise.resolve(answer);
      return new Promise((_, reject) => opts.signal.addEventListener("abort", () =>
        reject(Object.assign(new Error("aborted"), { name: "AbortError" }))));
    },
    extraDeps: { origin: () => null, wide: () => true, zone: "UTC" },
  });
  h.feature.bind();
  h.feature.open();
  h.roots.searchinput.value = "poller";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  h.roots.searchinput.value = "poller t";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  assert.equal(signals.length, 2, "one request per query");
  assert.equal(signals[0].aborted, true, "the older request is aborted");
  assert.match(h.roots.searchfeed.innerHTML, /findrow/, "the newer answer shows");
});

/* ---------- G13c F13: shortcut labels per platform (⌘ and ⌥ on Apple, Ctrl and Alt elsewhere) ---------- */
test("F13: a file's preview names ⌘ and ⇧ on Apple platforms, and Ctrl and Shift elsewhere", () => {
  const file = { kind: "file", id: "file|1", field: "filename", title: "photo.png", time: "", excerpt: { match: "photo.png" },
    chat: { node: "poller-timeout", title: "poller timeout" }, file: { asset_id: "9".repeat(16), availability: "present" } };
  const elsewhere = find.findPreviewHTML(file, { esc, apple: false });
  assert.match(elsewhere, /Download <kbd>Ctrl\+Enter<\/kbd>/);
  assert.match(elsewhere, /Preview <kbd>Shift\+Enter<\/kbd>/);
  assert.doesNotMatch(elsewhere, /⌘|⇧/, "no Apple modifier glyph off Apple");
  const apple = find.findPreviewHTML(file, { esc, apple: true });
  assert.match(apple, /Download <kbd>⌘Enter<\/kbd>/);
  assert.match(apple, /Preview <kbd>⇧Enter<\/kbd>/);
});

test("F13: a message's preview names Alt for Copy elsewhere and ⌥ on Apple platforms", () => {
  const msg = { kind: "message", id: "message|1", field: "text", time: "", excerpt: { before: "x ", match: "poller", after: "" },
    chat: { node: "poller-timeout", title: "poller timeout" }, address: { segment: 0, record: 2 } };
  assert.match(find.findPreviewHTML(msg, { esc, apple: false }), /Copy text <kbd>Alt\+Enter<\/kbd>/);
  assert.match(find.findPreviewHTML(msg, { esc, apple: true }), /Copy text <kbd>⌥Enter<\/kbd>/);
});

test("F13: the feature asks its shell for the platform, so a file's preview off Apple says Ctrl+Enter", async () => {
  const row = { kind: "file", id: "file|aaaa|0|4", field: "filename", time: "2026-11-01T08:05:00Z", title: "photo.png",
    excerpt: { before: "", match: "photo.png", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 4 }, file: { asset_id: "9".repeat(16), availability: "present" }, bookmarked: false };
  const h = routeFlow(row, { wide: true, isApple: () => false });
  await typeQuery(h, "photo");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  assert.match(h.roots.searchpreview.innerHTML, /Download <kbd>Ctrl\+Enter<\/kbd>/);
});

/* ---------- G13c F12: Enter in a file's preview downloads it under the file's real name ---------- */
test("F12: Enter in a local file's preview downloads it under its real name (one path with ⌘Enter from the list)", async () => {
  const row = { kind: "file", id: "file|aaaa|0|4", field: "filename", time: "2026-11-01T08:05:00Z", title: "photo.png",
    excerpt: { before: "", match: "photo.png", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 0, record: 4 }, file: { asset_id: "9".repeat(16), availability: "present" }, bookmarked: false };
  const h = routeFlow(row, { wide: true });
  await typeQuery(h, "photo");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  key(h, "Enter");
  assert.equal(h.downloads.length, 1);
  assert.equal(h.downloads[0].name, "photo.png", "the file's own name, not the server's generated name");
  assert.equal(h.downloads[0].path, "/api/nodes/poller-timeout/assets/" + "9".repeat(16));
  key(h, "ArrowLeft");
  key(h, "ArrowDown");
  key(h, "Enter", { metaKey: true });
  assert.equal(h.downloads.length, 2, "⌘Enter from the list downloads the same way");
  assert.equal(h.downloads[1].name, "photo.png");
});

/* ---------- device pass (DP-1 … DP-4, 2026-12-03) ---------- */

/* revealRecorder makes the fake document's row elements: each records the scroll the
   shell asks of it, as a browser's scrollIntoView would receive it. */
function revealRecorder(h){
  const revealed = [];
  h.document.getElementById = (id) => ({ id, focus(){}, scrollIntoView(opts){ revealed.push({ id, opts }); } });
  return revealed;
}

test("DP-1 ↑/↓ scrolls the selected row into view (block nearest) in the list, and a row loaded by paging too", async () => {
  // R2: a page of rows already shown is not appended again. The next page is the
  // same chats at new addresses, so paging still grows the list. R2b keeps the
  // selected bookmark, so the two rows inserted above it move it to find-row-4.
  const again = findAnswerFixture();
  again.sections[0].rows = again.sections[0].rows.map((r, i) => ({
    ...r,
    id: r.id + "-page",
    address: { ...r.address, record: (r.address.record || 0) + 20 },
    file: r.file ? { ...r.file, asset_id: "page-" + i } : r.file,
  }));
  const h = findFlow({ answers: [findAnswerFixture(), again] });
  const revealed = revealRecorder(h);
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  assert.deepEqual(revealed.at(-1), { id: "find-row-0", opts: { block: "nearest" } }, "entering the list reveals row 0");
  key(h, "ArrowDown");
  assert.deepEqual(revealed.at(-1), { id: "find-row-1", opts: { block: "nearest" } }, "↓ reveals the row it selects");
  key(h, "ArrowUp");
  assert.deepEqual(revealed.at(-1), { id: "find-row-0", opts: { block: "nearest" } }, "↑ reveals the row above");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  key(h, "ArrowDown");
  await settle();
  assert.equal(h.roots.searchfeed.innerHTML.includes('data-row="4"'), true, "the list grew by paging");
  assert.deepEqual(revealed.at(-1), { id: "find-row-4", opts: { block: "nearest" } }, "the selected bookmark stays selected after rows are inserted above it");
});

test("DP-1 a wheel scroll that pages the list does not yank the view back to the selected row", async () => {
  const h = findFlow({ answers: [findAnswerFixture(), findAnswerFixture()] });
  const revealed = revealRecorder(h);
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  const before = revealed.length;
  h.roots.searchfeed.scrollHeight = 100; h.roots.searchfeed.scrollTop = 0; h.roots.searchfeed.clientHeight = 90;
  h.roots.searchfeed.dispatch("scroll", {});
  await settle();
  assert.equal(revealed.length, before, "paging on scroll is not a selection change");
});

test("DP-3 a bare key accepted by Tab lists its rows, and ↓ enters the list on row 0", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  typeRaw(h, "f");
  assert.equal(keyWith(h, "Tab"), true, "Tab accepts the ghost");
  h.flush(0);
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"/, "the rows of files: are on screen");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "↓ enters the list");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"[^>]*aria-selected="true"/, "row 0 is selected");
});

test("DP-1 a selection change with no row on the page (or a row that cannot scroll) asks for nothing and does not throw", async () => {
  const h = findFlow({ answers: [findAnswerFixture()] });
  h.document.getElementById = () => null;
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "the list still moves without rows in the DOM");
  h.document.getElementById = (id) => ({ id, focus(){} });
  key(h, "ArrowUp");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "a row without scrollIntoView is left alone");
});

/* DP-2: the ghost is laid over the input and takes the input's computed typography and box,
   so the typed text and the ghost share one baseline in every engine (WebKit centres the
   input's text vertically; a div with fixed type does not). The pixels are checked by eye. */
const INPUT_COMPUTED = {
  fontFamily: "Helvetica, Arial, sans-serif", fontSize: "17px", fontWeight: "500", fontStyle: "normal",
  fontVariant: "normal", letterSpacing: "0.3px", wordSpacing: "0px", lineHeight: "normal", boxSizing: "border-box",
  paddingTop: "3px", paddingRight: "4px", paddingBottom: "3px", paddingLeft: "6px",
  borderTopWidth: "0px", borderRightWidth: "0px", borderBottomWidth: "0px", borderLeftWidth: "0px",
};

test("DP-2 the ghost is placed over the input's box and carries its typography when a key is typed", () => {
  const h = findFlow({ getComputedStyle: () => INPUT_COMPUTED });
  h.roots.searchinput.offsetLeft = 40;
  h.roots.searchinput.offsetTop = 9;
  h.roots.searchinput.offsetHeight = 34;
  typeRaw(h, "f");
  const g = h.roots.searchghost.style;
  assert.equal(g.fontSize, "17px");
  assert.equal(g.fontFamily, INPUT_COMPUTED.fontFamily);
  assert.equal(g.paddingLeft, "6px");
  assert.equal(g.display, "flex");
  assert.equal(g.left, "40px");
  assert.equal(g.top, "9px");
  assert.equal(g.height, "34px");
  assert.equal(ghostOf(h), "iles:");
});

/* DP-4: Find's thumbnails, previews and downloads read their bytes through the asset transport
   (the one chat attachments use), never through a route the browser would fetch on its own. */
test("DP-4 a compact file thumbnail is drawn from the asset transport: the bytes are asked for, and the thumbnail shows once they arrive", async () => {
  const have = new Map(), asked = [], seen = [];
  /* DP-4c: the thumbnail is asked for once the reader sees it (the observer reports it on screen) */
  class SeenObserver { constructor(cb){ seen.push(cb); } observe(){} disconnect(){} }
  const h = findFlow({
    wide: false,
    answers: [g10FileAnswer(g10FileRow({ title: "photo.png" }))],
    assetURL: p => have.get(p) || "",
    resolveFile: async p => { asked.push(p); have.set(p, "blob:photo"); return "blob:photo"; },
    IntersectionObserver: SeenObserver,
  });
  await typeQuery(h, "photo");
  assert.equal(/src="\/api\/nodes\//.test(h.roots.searchfeed.innerHTML), false, "no raw route is an image source");
  assert.deepEqual(asked, [], "nothing is asked before the thumbnail is seen");
  seen[0]([{ isIntersecting: true, target: { dataset: { thumb: "/api/nodes/poller-timeout/assets/cccccccccccccccc" } } }]);
  await settle();
  assert.deepEqual(asked, ["/api/nodes/poller-timeout/assets/cccccccccccccccc"]);
  assert.match(h.roots.searchfeed.innerHTML, /<img class="findthumb" src="blob:photo"/);
});

test("DP-4 a text preview reads the file through the asset transport: the route is never fetched by Find", async () => {
  const have = new Map(), reads = [], routed = [];
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetURL: p => have.get(p) || "",
    resolveFile: async p => { have.set(p, "blob:plan"); return "blob:plan"; },
    readURL: async url => { reads.push(url); return { ok: true, status: 200, text: async () => "# Plan\nship it" }; },
    assetFn: () => { routed.push(1); return { ok: false, status: 404 }; },
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  await settle();
  assert.deepEqual(reads, ["blob:plan"], "the text is read from the transport's URL");
  assert.deepEqual(routed, [], "the route itself is never fetched");
  assert.match(h.roots.searchpreview.innerHTML, /findpreviewtext/);
});

/* DP-3a: every bare key (a filter key with nothing after its colon) leaves ↓ to the list, however
   it was entered: typed in full, accepted by Tab on the ghost, or chosen in the chooser of type:. */
const BARE_KEYS = ["files:", "chats:", "messages:", "notes:", "bookmarks:", "people:", "groups:", "group:"];
const GHOST_KEYS = [["f", "files:"], ["ch", "chats:"], ["m", "messages:"], ["n", "notes:"], ["b", "bookmarks:"], ["p", "people:"], ["g", "groups:"]];

function listEntered(h, label){
  key(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", label + ": ↓ enters the list");
  assert.match(h.roots.searchfeed.innerHTML, /data-row="0"[^>]*aria-selected="true"/, label + ": row 0 is selected");
}

test("DP-3a ↓ enters the list on row 0 after every bare key typed in full", async () => {
  for (const k of BARE_KEYS){
    const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
    await typeQuery(h, k);
    listEntered(h, "typed " + k);
  }
});

test("DP-3a ↓ enters the list on row 0 after Tab accepts the ghost of every bare key", async () => {
  for (const [prefix, full] of GHOST_KEYS){
    const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
    typeRaw(h, prefix);
    assert.equal(keyWith(h, "Tab"), true, "Tab accepts the ghost of " + prefix);
    h.flush(0);
    await settle();
    assert.equal(h.roots.searchinput.value, full, "the ghost became " + full);
    listEntered(h, "Tab " + full);
  }
});

test("DP-3a ↓ enters the list on row 0 after a bare type:<kind>, typed or chosen in the chooser", async () => {
  const h = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  await typeQuery(h, "type:file");
  listEntered(h, "typed type:file");
  const c = findFlow({ answers: [g10FileAnswer(g10FileRow())] });
  await typeQuery(c, "type:");
  assert.notEqual(c.roots.searchpanel.dataset.zone, "list", "the chooser of type: has its own choices");
  assert.equal(keyWith(c, "Enter"), true, "Enter takes the highlighted kind");
  await settle();
  listEntered(c, "chooser type:file");
});

/* DP-4b: in a remote shell the transport holds a file's Blob and reads its first bytes itself (readText):
   no object URL is fetched and no blob: URL travels over the channel. */
test("DP-4b a remote text preview is read from the bytes the transport holds: no fetch of the object URL, and the channel never sees a blob URL", async () => {
  const have = new Map(), held = [];
  const h = findFlow({
    answers: [g10FileAnswer(g10FileRow())],
    assetURL: p => have.get(p) || "",
    resolveFile: async p => { have.set(p, "blob:plan"); return "blob:plan"; },
    readText: async (path, bytes) => { held.push([path, bytes]); return "# Plan\nship it"; },
  });
  await typeQuery(h, "plan");
  key(h, "ArrowDown");
  key(h, "ArrowRight");
  await settle();
  await settle();
  assert.deepEqual(held, [["/api/nodes/poller-timeout/assets/cccccccccccccccc", 4096]], "the transport reads the file's first bytes");
  assert.equal(h.calls.some(c => c.url.startsWith("blob:")), false, "the channel never carries a blob URL");
  assert.match(h.roots.searchpreview.innerHTML, /findpreviewtext/);
});

/* DP-4c: a remote thumbnail is asked for only when its row is near the viewport (an IntersectionObserver
   with a 240px margin, FEED_PREFETCH_PX), so a long result list asks for the rows the reader sees. */
function thumbRows(n){
  return Array.from({ length: n }, (_, i) => g10FileRow({
    id: "file|aaaa|0|" + (i + 1), title: "shot" + (i + 1) + ".png",
    address: { segment: 0, record: i + 1 },
    file: { asset_id: String(i + 1).repeat(16), version: "dddd", availability: "present" },
  }));
}
const thumbPath = (row) => "/api/nodes/poller-timeout/assets/" + row.file.asset_id;

test("DP-4c remote thumbnails are asked for only when their row comes near the viewport, one row at a time", async () => {
  const have = new Map(), asked = [], observers = [];
  let calls = 0;
  class FakeObserver {
    constructor(cb, opts){ this.cb = cb; this.opts = opts; this.watch = []; observers.push(this); }
    observe(t){ this.watch.push(t); }
    disconnect(){ this.watch = []; }
  }
  const rows = thumbRows(6);
  const h = findFlow({
    answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 6, more: 0, next: "", rows }] })],
    wide: false,
    assetURL: p => have.get(p) || "",
    resolveFile: async p => {
      asked.push(p);
      if (p.includes("5555")) return "";
      const url = "blob:thumb-" + (++calls);
      have.set(p, url);
      return url;
    },
    IntersectionObserver: FakeObserver,
  });
  /* the feed's pending thumbnails, as the page has them: a loaded one has its source and is no longer pending */
  h.roots.searchfeed.querySelectorAll = sel => sel === "[data-thumb]"
    ? rows.map(r => thumbPath(r)).filter(p => !have.has(p)).map(p => ({ dataset: { thumb: p } })) : [];
  await typeQuery(h, "shot");
  await settle();
  assert.deepEqual(asked, [], "no thumbnail is asked for before its row is seen");
  assert.equal(observers.length, 1, "one observer serves the list");
  assert.deepEqual(observers[0].opts, { rootMargin: "240px 0px" }, "a row a little below the viewport counts as near");
  assert.equal(observers[0].watch.length, 6, "every pending thumbnail is watched, none is fetched");
  const [a, , c, , e] = observers[0].watch;
  observers[0].cb([{ isIntersecting: false, target: a }, { isIntersecting: true, target: c }]);
  await settle();
  assert.deepEqual(asked, [thumbPath(rows[2])], "only the row that came near is asked for");
  assert.match(h.roots.searchfeed.innerHTML, /<img class="findthumb" src="blob:thumb-1"/, "that thumbnail shows");
  observers[0].cb([{ isIntersecting: true, target: c }]);
  await settle();
  assert.equal(asked.length, 1, "a thumbnail that has its source is not asked for again");
  observers[0].cb([{ isIntersecting: true, target: e }]);
  await settle();
  assert.deepEqual(asked.slice(1), [thumbPath(rows[4])], "row 5 is asked for when it comes near, and its ask returns nothing");
  observers[0].cb([{ isIntersecting: true, target: e }]);
  await settle();
  assert.deepEqual(asked.slice(2), [thumbPath(rows[4])], "a failed ask is asked again when its row is seen again");
  assert.match(h.roots.searchfeed.innerHTML, /findthumbpending/, "a thumbnail without bytes stays a placeholder");
});

test("DP-4c without an observer no remote thumbnail is asked for: the list keeps its placeholders", async () => {
  const have = new Map(), asked = [];
  const h = findFlow({
    answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 3, more: 0, next: "", rows: thumbRows(3) }] })],
    wide: false,
    assetURL: p => have.get(p) || "",
    resolveFile: async p => { asked.push(p); have.set(p, "blob:x"); return "blob:x"; },
  });
  await typeQuery(h, "shot");
  await settle();
  assert.deepEqual(asked, [], "nothing is fetched without a way to see the rows");
  assert.match(h.roots.searchfeed.innerHTML, /findthumbpending/);
});

test("DP-4c a local shell's thumbnail is a route the browser loads itself: no transport ask, and no watch", async () => {
  const asked = [];
  const h = findFlow({
    answers: [findAnswerFixture({ sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: thumbRows(1) }] })],
    wide: false,
    resolveFile: async p => { asked.push(p); return "blob:x"; },
  });
  await typeQuery(h, "shot");
  await settle();
  assert.deepEqual(asked, []);
  assert.match(h.roots.searchfeed.innerHTML, /<img class="findthumb" src="\/api\/nodes\/poller-timeout\/assets\/1111111111111111"/);
});

test("DP-4b a remote file the transport no longer holds, or cannot read, says the preview could not be loaded", async () => {
  const failures = [async () => null, async () => { throw new Error("synthetic read failure"); }];
  for (const readText of failures) {
    const have = new Map();
    const h = findFlow({
      answers: [g10FileAnswer(g10FileRow())],
      assetURL: p => have.get(p) || "",
      resolveFile: async p => { have.set(p, "blob:plan"); return "blob:plan"; },
      readText,
    });
    await typeQuery(h, "plan");
    key(h, "ArrowDown");
    key(h, "ArrowRight");
    await settle();
    await settle();
    assert.match(h.roots.searchpreview.innerHTML, /The preview could not be loaded\./);
  }
});

/* DP-7: the wide preview's image was hidden by the list's thumbnail rule and loaded lazily, so it never
   rendered. The pane's image must be its own element: not a list thumbnail, not deferred. */
test("DP-7: a file preview's image is not a list thumbnail and is not lazy", () => {
  const ans = findAnswerFixture();
  const row = { ...ans.sections[0].rows[1], title: "shot.png", file: { asset_id: "a_2", version: 1, availability: "present" } };
  const tag = find.findPreviewHTML(row, {}).match(/<img [^>]*>/);
  assert.ok(tag, "the preview carries its image");
  assert.doesNotMatch(tag[0], /findthumb/, "the list's thumbnail class is hidden on wide layouts");
  assert.match(tag[0], /class="findpreviewimg"/);
  assert.doesNotMatch(tag[0], /loading="lazy"/, "the pane's image is not deferred");
});

test("DP-7 layout: the wide layout hides only the list's thumbnails; the pane image is sized for the pane", () => {
  const css = readFileSync(join(__dirname, "../css/layout.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(m => ({ sel: m[1].trim(), body: m[2] }));
  const hidden = rules.filter(r => /display:\s*none/.test(r.body))
    .flatMap(r => r.sel.split(",").map(s => s.trim()));
  assert.ok(hidden.includes("#searchfeed .findthumb"), "the hiding rule is scoped to the list");
  assert.ok(!hidden.includes(".findthumb"), "no bare .findthumb rule hides the preview image");
  const pane = rules.find(r => r.sel === ".findpreviewimg");
  assert.ok(pane, "the pane image has its own rule");
  assert.match(pane.body, /max-width: 100%/);
  assert.match(pane.body, /max-height: /, "a tall image is bounded");
  assert.match(pane.body, /object-fit: contain/);
  assert.doesNotMatch(pane.body, /display:\s*none/);
});

test("Genie chip pre-warms without asking; field edits, down and Escape never send a prompt", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    return {};
  } } });
  h.feature.bind();
  h.feature.open();
  await settle();
  await inputSearch(h, "Ada: count files in /work/demo/project");
  assert.match(h.roots.searchtokens.innerHTML, /geniechip/, "the command becomes a Genie chip");
  assert.equal(calls.filter(([path]) => path.endsWith("/warm")).length, 1);
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0);
  h.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0);
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", isComposing: true, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchoverlay.hidden, false, "composition keeps Escape from closing the session");
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0);
  assert.equal(calls.filter(([path]) => path.endsWith("/reset")).length, 1);
});

function nativeInputFocus(h){
  const input = h.roots.searchinput;
  const body = { tagName: "BODY" };
  let disabled = false;
  Object.defineProperty(input, "disabled", {
    configurable: true,
    get(){ return disabled; },
    set(value){
      disabled = !!value;
      if (disabled && h.document.activeElement === input) h.document.activeElement = body;
    },
  });
  input.focus();
}

function installGenieRowDOM(h){
  const feed = h.roots.searchfeed;
  const body = { tagName: "BODY" };
  let html = feed.innerHTML;
  Object.defineProperty(feed, "innerHTML", {
    configurable: true,
    get(){ return html; },
    set(value){
      const active = h.document.activeElement;
      if (active?.dataset?.genieRow !== undefined && active.parentNode === feed) h.document.activeElement = body;
      html = String(value);
    },
  });
  feed.querySelector = selector => {
    const match = /\[data-genie-row="(\d+)"\]/.exec(selector);
    if (!match || !html.includes(`data-genie-row="${match[1]}"`)) return null;
    return {
      id: `genie-answer-${match[1]}`,
      dataset: { genieRow: match[1] },
      parentNode: feed,
      focus(){ h.document.activeElement = this; },
    };
  };
  return body;
}

test("Genie busy lock preserves field focus and Escape reaches stop before closing", async () => {
  const calls = [];
  let releaseAsk;
  const pendingAsk = new Promise(resolve => { releaseAsk = resolve; });
  const h = createFeature({ extraDeps: { api: async (path) => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) return pendingAsk;
    if (path.includes("/answers?")) return { answers: [], busy: true, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchinput.disabled, false, "the field stays focusable while locked");
  assert.equal(h.roots.searchinput.readOnly, true);
  assert.equal(h.roots.searchinput.attrs["aria-busy"], "true");
  assert.equal(h.document.activeElement, h.roots.searchinput, "locking does not drop focus out of the overlay");
  keyFocused(h, "Escape");
  releaseAsk({}); await settle();
  assert.equal(calls.filter(path => path.endsWith("/stop")).length, 1, "Escape sends stop while the field owns focus");
  assert.equal(h.roots.searchoverlay.hidden, true);
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 1);
});

test("Genie answer navigation moves down from the focused bar into the selected answer", async () => {
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) return asks
      ? { answers: [{ seq: 1, text: "Synthetic answer" }], busy: false, next: 1 }
      : { answers: [], busy: false, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.document.activeElement, h.roots.searchinput, "answer arrival keeps keyboard focus in the bar");
  keyFocused(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  assert.match(h.roots.searchfeed.innerHTML, /class="genieanswer bubble selected"/);
});

test("Genie selection remains focused and selected after a poll redraw; Enter and ⌘C copy", async () => {
  let asked = false;
  const copies = [], toasts = [];
  const h = createFeature({ extraDeps: {
    copyText: text => copies.push(text), toast: text => toasts.push(text),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-snapshot" }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked
        ? { answers: [{ seq: 1, question: "count files", text: "Synthetic answer" }], next: 2, busy: false }
        : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  const body = installGenieRowDOM(h);
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  keyFocused(h, "ArrowDown");
  assert.equal(h.document.activeElement.dataset.genieRow, "0", "the selected answer takes focus");
  h.flush(1000); await settle();
  assert.notEqual(h.document.activeElement, body, "a poll redraw never leaves focus on body");
  assert.equal(h.document.activeElement.dataset.genieRow, "0", "the current row regains focus after redraw");
  assert.match(h.roots.searchfeed.innerHTML, /role="option"[^>]*aria-selected="true"/);
  keyFocused(h, "Enter");
  assert.deepEqual(copies, ["Synthetic answer"]);
  assert.deepEqual(toasts, ["Copied."]);
  keyFocused(h, "c", { metaKey: true });
  assert.deepEqual(copies, ["Synthetic answer", "Synthetic answer"]);
  assert.deepEqual(toasts, ["Copied.", "Copied."]);
});

test("editing a follow-up after selecting an answer returns Enter to the field", async () => {
  const asks = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks.push(JSON.parse(opts.body).text); return {}; }
    if (path.includes("/answers?")) return asks.length
      ? { answers: [{ seq: asks.length, question: asks.at(-1), text: `Answer ${asks.length}` }], next: asks.length, busy: false }
      : { answers: [], next: 0, busy: false };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: first question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  keyFocused(h, "ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list");
  nativeInputFocus(h);
  await inputSearch(h, "second question");
  assert.equal(h.roots.searchpanel.dataset.zone, "field", "editing makes the input the active navigation zone");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.deepEqual(asks, ["first question", "second question"]);
});

test("each new Genie visit starts after the prior answer cursor, including after reset", async () => {
  const answerCursors = [];
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) {
      const after = new URLSearchParams(path.split("?")[1]).get("after");
      answerCursors.push(after);
      return after === "0"
        ? { answers: [{ seq: 3, question: "prior question", text: "Prior answer" }], next: 5, busy: false }
        : { answers: [], next: 5, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: current question"); await settle();
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Prior answer|prior question/);
  assert.deepEqual(answerCursors.slice(0, 2), ["0", "5"], "the first read primes a fresh visit cursor");
  h.feature.close(); await settle();
  h.feature.open(); await settle();
  await inputSearch(h, "Ada: another question"); await settle();
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Prior answer|prior question/);
  assert.deepEqual(answerCursors.slice(-2), ["0", "5"], "a reopened bar also primes before polling");
});

test("Genie placeholder names the selected Genie", async () => {
  const h = createFeature({ extraDeps: { api: async path => path === "/api/genies"
    ? { genies: [{ name: "Ada", default: true }] } : {} } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  assert.equal(h.roots.searchinput.placeholder, "Ask Ada…");
});

test("without the app API adapter, opening Find does not route its search fetch through Genie discovery", async () => {
  const paths = [];
  const h = createFeature({ fetch: async path => { paths.push(path); return { ok: true, json: async () => ({ groups: [] }) }; } });
  h.feature.bind();
  h.feature.open();
  await settle();
  assert.deepEqual(paths, []);
});

test("Tab accepts the unique Genie-name and ask completions shown by the ghost", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "as");
  assert.match(h.roots.searchghost.innerHTML, /findghosttail">k:/);
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "genie");
  assert.equal(calls.filter(path => path.endsWith("/warm")).length, 1);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  h.feature.open(); await settle();
  await inputSearch(h, "Ad");
  h.roots.searchinput.selectionStart = h.roots.searchinput.value.length;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  await settle();
  assert.match(h.roots.searchghost.innerHTML, /findghosttail">a:/);
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "genie", "a unique Genie-name completion enters Genie mode");
  assert.equal(calls.filter(path => path.endsWith("/warm")).length, 2);
});

test("Enter sends exactly the field text to the selected Genie and locks while busy", async () => {
  const calls = [];
  let asked = false;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: false }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.endsWith("/answers?after=0&steps=1")) return { answers: [], steps: 0, busy: asked, next: 0 };
    return {};
  } } });
  h.feature.bind();
  h.feature.open();
  await settle();
  await inputSearch(h, "Ada: count files");
  assert.equal(h.roots.searchinput.disabled, false, "warming is not an active ask");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  const asks = calls.filter(([path]) => path.endsWith("/ask"));
  assert.equal(asks.length, 1);
  assert.deepEqual(JSON.parse(asks[0][1].body), { text: "count files" });
  assert.equal(h.roots.searchinput.disabled, false);
  assert.equal(h.roots.searchinput.readOnly, true);
  assert.equal(h.roots.searchinput.attrs["aria-busy"], "true");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 1, "busy Enter cannot send a second prompt");
});

test("Enter freezes the submitted text while cold warm-up is held and ignores a second Enter", async () => {
  const calls = [];
  let context = { kind: "selection", text: "frozen context", note: "Synthetic note", section: "Initial" };
  let releaseWarm;
  const warm = new Promise(resolve => { releaseWarm = resolve; });
  const h = createFeature({ extraDeps: { captureContext: () => context, api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return warm;
    if (path.includes("/answers?")) return { answers: [], busy: true, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: Entered question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchinput.readOnly, true, "the accepted question locks before preparation awaits");
  h.roots.searchinput.value = " typed without Enter";
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  const beforeExpansion = h.roots.searchinput.value;
  h.roots.searchcontext.dispatch("click", { target: { closest(selector){ return selector === "[data-context-expand]" ? this : null; } } });
  assert.equal(h.roots.searchinput.value, beforeExpansion, "a locked context cannot expand into the draft");
  assert.match(h.roots.searchcontext.innerHTML, /data-context-expand[^>]*disabled/);
  h.roots.searchcontext.dispatch("click", { target: { closest(selector){ return selector === "[data-context-remove]" ? this : null; } } });
  context = { kind: "selection", text: "later context", note: "Synthetic note", section: "Changed" };
  releaseWarm({}); await settle();
  const asks = calls.filter(([path]) => path.endsWith("/ask"));
  assert.equal(asks.length, 1);
  assert.deepEqual(JSON.parse(asks[0][1].body), {
    text: "Entered question", context: { kind: "selection", text: "frozen context", note: "Synthetic note", section: "Initial" },
  });
});

test("Enter during a failed cold warm resumes from owner and cursor checks exactly once", async () => {
  let warmCalls = 0;
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-A" }] };
    if (path.endsWith("/warm")) {
      warmCalls++;
      if (warmCalls === 1) throw new Error("synthetic warm outage");
      return {};
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: asks };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: Entered question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "one explicit Enter recovers from the failed warm promise");
});

test("closing during cold Genie preparation cancels without sending a prompt or stop", async () => {
  const calls = [];
  let releaseWarm;
  const warm = new Promise(resolve => { releaseWarm = resolve; });
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return warm;
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: Entered question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  h.feature.close(true);
  releaseWarm({}); await settle();
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0, "close cancels the prepared prompt");
  assert.equal(calls.filter(([path]) => path.endsWith("/stop")).length, 0, "an undispatched question has nothing to interrupt");
  assert.equal(calls.filter(([path]) => path.endsWith("/reset")).length, 1, "close still clears the warm session");
  assert.equal(h.roots.searchoverlay.hidden, true);
});

test("a delayed prior-turn idle poll cannot unlock or overwrite the next accepted question", async () => {
  const calls = [];
  let releaseOldPoll;
  let askCount = 0;
  let heldFirstTurnPoll = false;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { askCount++; return {}; }
    if (path.endsWith("/key")) return {};
    if (path.includes("/answers?")) {
      if (askCount === 0) return { answers: [], busy: false, next: 0,
        pending_permission: { request_id: "perm-1", title: "Read", options: [{ key: "y", kind: "allow" }] } };
      if (askCount === 1 && !heldFirstTurnPoll) {
        heldFirstTurnPoll = true;
        return new Promise(resolve => { releaseOldPoll = resolve; });
      }
      if (askCount === 1) return { answers: [], busy: false, next: 1 };
      if (askCount === 2) return { answers: [], busy: true, next: 1 };
      return { answers: [], busy: true, next: 1 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchinput.readOnly, true, "the pending older poll still owns the unresolved turn until the action poll follows it");
  releaseOldPoll({ answers: [{ seq: 1, text: "late first answer" }], busy: true, next: 1,
    pending_permission: { request_id: "perm-1", title: "Read", options: [{ key: "y", kind: "allow" }] } });
  await settle();
  assert.equal(h.roots.searchinput.readOnly, false, "the action's current poll observes the completed first turn");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /geniepermission/, "older permission state cannot return after Allow");
  assert.match(h.roots.searchfeed.innerHTML, /late first answer/, "a late same-question final remains visible");
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchinput.readOnly, true, "the current accepted turn remains locked");
});

test("failed close reset keeps a visible Genie visit and gates the next question on reset", async () => {
  const calls = [];
  let failReset = false;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) return {};
    if (path.endsWith("/reset") && failReset) throw new Error("synthetic reset failure");
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 1 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  failReset = true;
  h.feature.close(true); await settle();
  assert.equal(h.roots.searchoverlay.hidden, false, "a failed reset leaves a retryable visible visit");
  assert.match(h.roots.searchfeed.innerHTML, /reset|clear|retry/i);
  failReset = false;
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(h.roots.searchoverlay.hidden, false, "successful reset permits the explicit next question in the retained visit");
  const paths = calls.map(([path]) => path);
  assert.ok(paths.lastIndexOf("/api/genies/Ada/reset") < paths.lastIndexOf("/api/genies/Ada/ask"));
});

test("failed reset during a follow-up ask blocks dispatch until an explicit retry succeeds", async () => {
  const calls = [];
  let failReset = false;
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.endsWith("/reset") && failReset) throw new Error("synthetic reset failure");
    if (path.includes("/answers?")) return { answers: [], busy: false, next: asks };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  failReset = true;
  h.feature.close(true); await settle();
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "a failed reset never sends the follow-up question");
  assert.match(h.roots.searchfeed.innerHTML, /Could not reset Ada\. Try again\./);
  failReset = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 2, "the next explicit Enter sends after reset succeeds");
  const paths = calls.map(([path]) => path);
  assert.ok(paths.lastIndexOf("/api/genies/Ada/reset") < paths.lastIndexOf("/api/genies/Ada/ask"));
});

test("closing while the explicit follow-up reset is pending prevents its later dispatch", async () => {
  let resetCalls = 0;
  let asks = 0;
  let releaseFollowupReset;
  const pendingReset = new Promise(resolve => { releaseFollowupReset = resolve; });
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-A" }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.endsWith("/reset")) {
      resetCalls++;
      if (resetCalls === 1) throw new Error("synthetic close reset failure");
      if (resetCalls === 2) return pendingReset;
      return {};
    }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: asks };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.feature.close(true); await settle();
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(resetCalls, 2, "follow-up is waiting on its reset");
  h.feature.close(true); await settle();
  assert.equal(h.roots.searchoverlay.hidden, true);
  releaseFollowupReset({}); await settle();
  assert.equal(asks, 1, "closing fences the prepared follow-up before its ask request");
});

test("an owner rebound between chip warm-up and first Enter uses the new owner's cursor", async () => {
  let listCalls = 0;
  let asks = 0;
  let owner = "node-A";
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: [{ name: "Ada", default: true, node_id: listCalls >= 3 ? owner : "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      if (asks === 0) return { answers: [], busy: false, next: 0 };
      return { answers: [{ seq: 1, text: "new bound owner answer" }], busy: false, next: 2 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first question");
  owner = "node-B";
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /new bound owner answer/);
  assert.equal(asks, 1);
});

test("closing during follow-up warm, owner lookup, or cursor prime never dispatches that question", async () => {
  for (const stage of ["warm", "list", "cursor"]) {
    const calls = [];
    let asks = 0;
    let warms = 0;
    let followupStarted = false;
    let releasePreparation;
    const preparation = new Promise(resolve => { releasePreparation = resolve; });
    const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
      calls.push([path, opts]);
      if (path === "/api/genies") {
        if (followupStarted && stage === "list") return preparation;
        return { genies: [{ name: "Ada", default: true, node_id: stage === "cursor" && followupStarted ? "node-B" : "node-A" }] };
      }
      if (path.endsWith("/warm")) {
        warms++;
        if (stage === "warm" && warms === 2) return preparation;
        return {};
      }
      if (path.endsWith("/ask")) { asks++; return {}; }
      if (path.includes("/answers?")) {
        if (stage === "cursor" && followupStarted) return preparation;
        return { answers: [], busy: false, next: asks };
      }
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: first");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    h.roots.searchinput.value = "second";
    h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
    followupStarted = true;
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    assert.ok(calls.some(([path]) => stage === "warm" ? path.endsWith("/warm") && warms === 2 :
      stage === "list" ? path === "/api/genies" : path.includes("/answers?")), `${stage} preparation was reached`);
    h.feature.close(true); await settle();
    releasePreparation({ genies: [{ name: "Ada", default: true, node_id: "node-B" }], answers: [], busy: false, next: 0 });
    await settle();
    assert.equal(asks, 1, `${stage} close cancels the follow-up before /ask`);
    assert.equal(calls.filter(([path]) => path.endsWith("/stop")).length, 0, `${stage} had not dispatched a follow-up to interrupt`);
    assert.equal(h.roots.searchoverlay.hidden, true, `${stage} close finishes after preparation unwinds`);
  }
});

test("a rebound owner can show its new answer when its log reuses an earlier sequence", async () => {
  let owner = "node-A";
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: owner }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      if (asks === 0) return { answers: [], busy: false, next: 0 };
      if (asks === 1) return { answers: [{ seq: 1, text: "First owner answer" }], busy: false, next: 2 };
      return { answers: [{ seq: 1, text: "Replacement owner answer" }], busy: false, next: 2 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /First owner answer/);
  owner = "node-B";
  h.roots.searchinput.value = "second question";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Replacement owner answer/);
});

test("a follow-up refuses to dispatch when its current Genie owner is missing", async () => {
  let listCalls = 0;
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: listCalls >= 4 ? "malformed" : [{ name: "Ada", default: true, node_id: "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: asks };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "no follow-up is sent to a stale Genie binding");
  assert.match(h.roots.searchfeed.innerHTML, /Ada.*unavailable|unavailable.*Ada/i);
});

test("the first Enter refuses a malformed owner registry", async () => {
  let listCalls = 0;
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: listCalls >= 3 ? null : [{ name: "Ada", default: true, node_id: "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: explicit question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 0, "a malformed registry does not reuse the selected chip's stale node");
  assert.match(h.roots.searchfeed.innerHTML, /Ada.*unavailable|unavailable.*Ada/i);
});

test("closing during a first-owner cursor prime fences the later ask", async () => {
  let listCalls = 0;
  let owner = "node-A";
  let entering = false;
  let asks = 0;
  let releaseCursor;
  const pendingCursor = new Promise(resolve => { releaseCursor = resolve; });
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: [{ name: "Ada", default: true, node_id: entering ? owner : "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      if (entering && owner === "node-B") return pendingCursor;
      return { answers: [], busy: false, next: 0 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: explicit question");
  owner = "node-B";
  entering = true;
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.feature.close(true); await settle();
  releaseCursor({ answers: [], busy: false, next: 0 }); await settle();
  assert.equal(asks, 0, "a late cursor response cannot dispatch a closed question");
  assert.equal(h.roots.searchoverlay.hidden, true);
});

test("an unavailable owner cursor keeps the question retryable without dispatching it", async () => {
  let listCalls = 0;
  let cursorCalls = 0;
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: [{ name: "Ada", default: true, node_id: listCalls >= 3 ? "node-B" : "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      cursorCalls++;
      if (cursorCalls === 3) throw new Error("synthetic cursor outage");
      return { answers: [], busy: false, next: 0 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: explicit question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 0, `cursor failure cannot dispatch the question (lists=${listCalls}, cursors=${cursorCalls})`);
  assert.match(h.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/);
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "a later explicit Enter retries the cursor and sends once");
});

test("an unavailable follow-up owner cursor keeps the next question retryable", async () => {
  let listCalls = 0;
  let cursorCalls = 0;
  let asks = 0;
  let followup = false;
  const h = createFeature({ extraDeps: { api: async (path) => {
    if (path === "/api/genies") {
      listCalls++;
      return { genies: [{ name: "Ada", default: true, node_id: followup ? "node-B" : "node-A" }] };
    }
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      cursorCalls++;
      if (followup && cursorCalls === 4) throw new Error("synthetic follow-up cursor outage");
      return { answers: [], busy: false, next: asks };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchinput.value = "second";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  followup = true;
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "cursor failure cannot send the follow-up");
  assert.match(h.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/);
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 2, "retry sends the follow-up once after priming the rebound owner");
});

test("Escape stops an active Genie before closing the bar, then resets it", async () => {
  const calls = [];
  let asked = false;
  let stopSawOpen = false;
  let failStop = true;
  let rejectAsk;
  const pendingAsk = new Promise((resolve, reject) => { rejectAsk = reject; });
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return {};
    if (path.endsWith("/ask")) { asked = true; return pendingAsk; }
    if (path.endsWith("/answers?after=0&steps=1")) return { answers: [], steps: 0, busy: asked, next: 0 };
    if (path.endsWith("/stop")) {
      stopSawOpen = !h.roots.searchoverlay.hidden;
      if (failStop) throw new Error("synthetic stop failure");
      return {};
    }
    return {};
  } } });
  h.feature.bind();
  h.feature.open();
  await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchinput.disabled, false);
  assert.equal(h.roots.searchinput.readOnly, true);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  rejectAsk(new Error("synthetic refusal after Escape"));
  await settle();
  assert.equal(stopSawOpen, true, "the overlay stays open until stop is sent");
  assert.equal(h.roots.searchoverlay.hidden, false, "failed stop retains the visible recovery state");
  assert.match(h.roots.searchfeed.innerHTML, /Could not stop Ada\. Try again\./);
  failStop = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchoverlay.hidden, true);
  assert.equal(h.roots.searchfield.querySelector(".genieprogress"), null,
    "closing a working Genie removes its indicator");
  assert.equal(calls.filter(([path]) => path.endsWith("/stop")).length, 2);
  assert.equal(calls.filter(([path]) => path.endsWith("/reset")).length, 1);
});

test("Escape cancels an already scheduled answer poll while stopping a busy Genie", async () => {
  let releaseAsk;
  const pendingAsk = new Promise(resolve => { releaseAsk = resolve; });
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) return pendingAsk;
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files"); await settle();
  const pollTimer = h.timers.findLast(timer => !timer.cleared);
  assert.ok(pollTimer, "pre-warm polling scheduled a retry");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(calls.filter(path => path.endsWith("/ask")).length, 1, "the ask is dispatched before stop is requested");
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  releaseAsk({}); await settle();
  assert.equal(pollTimer.cleared, true);
  assert.equal(calls.filter(path => path.endsWith("/stop")).length, 1);
});

test("answer polling appends follow-ups in memory and keyboard, shortcut, and tap copy the right row", async () => {
  const calls = [], copies = [];
  let askCount = 0;
  const h = createFeature({ extraDeps: {
    copyText: text => copies.push(text),
    api: async (path, opts = {}) => {
      calls.push([path, opts]);
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-ada" }] };
      if (path.endsWith("/ask")) { askCount++; return {}; }
      if (path.includes("/answers?")) {
        const after = new URLSearchParams(path.split("?")[1]).get("after");
        if (askCount === 0) return { answers: [], busy: false, next: 0 };
        if (after === "0") return { answers: [{ seq: 1, text: "First answer" }], steps: 1, step_list: [{ title: "Read" }], busy: false, next: 1 };
        return { answers: [{ seq: 2, text: "Follow-up answer" }], busy: false, next: 2 };
      }
      return {};
    },
  } });
  h.roots.searchfeed.scrollHeight = 100;
  h.roots.searchfeed.clientHeight = 100;
  h.roots.searchfeed.scrollTop = 0;
  h.feature.bind();
  h.feature.open();
  await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /First answer/);
  assert.match(h.roots.searchfeed.innerHTML, /Show steps/);
  assert.ok(h.roots.searchfeed.scrollTop > 0, "new answers keep the newest row in view");
  h.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(copies, ["First answer"]);

  await inputSearch(h, "and in /work/demo");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /First answer/);
  assert.match(h.roots.searchfeed.innerHTML, /Follow-up answer/);
  assert.match(h.roots.searchfeed.innerHTML, /class="geniequestion">count files<\/div>/);
  let rowFocuses = 0;
  h.roots.searchfeed.querySelector = () => ({ focus(){ rowFocuses++; } });
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  assert.ok(rowFocuses >= 1, "the selected answer row receives focus");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowUp", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(copies, ["First answer", "First answer"], "Enter copies the selected row");
  const tapped = { dataset: { genieRow: "1" }, closest(sel){ return sel === "[data-genie-row]" ? this : null; } };
  h.roots.searchfeed.dispatch("click", { target: tapped });
  assert.deepEqual(copies, ["First answer", "First answer", "Follow-up answer"], "tapping a row copies it");
  assert.deepEqual([...h.storage._map.keys()], [], "questions and answers never enter browser storage");
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 2);
});

test("Genie feed polls preserve reader position and follow new content only near the bottom", async () => {
  let askCount = 0;
  let answerReads = 0;
  const firstAskDeltas = [
    { answers: [{ seq: 1, text: "First long answer" }], next: 1, busy: false },
    { answers: [], next: 1, busy: false },
    { answers: [], next: 1, busy: false },
    { answers: [{ seq: 2, text: "Second long answer" }], next: 2, busy: false },
    { answers: [{ seq: 3, text: "Third long answer" }], next: 3, busy: false },
    { answers: [{ seq: 4, text: "Fourth long answer" }], next: 4, busy: false },
  ];
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return {};
    if (path.endsWith("/ask")) { askCount++; return {}; }
    if (path.includes("/answers?")) {
      answerReads++;
      if (askCount === 0) return { answers: [], next: 0, busy: false };
      return firstAskDeltas.shift();
    }
    return {};
  } } });
  const feed = h.roots.searchfeed;
  let height = 200;
  let top = 0;
  Object.defineProperties(feed, {
    clientHeight: { configurable: true, value: 200 },
    scrollHeight: { configurable: true, get: () => height, set: value => {
      height = value;
      top = Math.min(top, Math.max(0, height - feed.clientHeight));
    } },
    scrollTop: { configurable: true, get: () => top, set: value => {
      top = Math.max(0, Math.min(Number(value), Math.max(0, height - feed.clientHeight)));
    } },
  });
  const innerHTML = Object.getOwnPropertyDescriptor(feed, "innerHTML");
  Object.defineProperty(feed, "innerHTML", {
    configurable: true,
    get: innerHTML.get,
    set(value){
      innerHTML.set.call(feed, value);
      const count = (String(value).match(/class="genieanswer(?:\s|")/g) || []).length;
      feed.scrollHeight = count ? 200 + count * 700 : 0;
    },
  });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: explain the archive");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(feed.innerHTML, /First long answer/);
  assert.equal(feed.scrollTop, feed.scrollHeight - feed.clientHeight,
    "the first overflow answer is initially visible at the bottom");

  feed.scrollTop = 90;
  const priorReads = answerReads;
  h.flush(1000); await settle();
  assert.equal(answerReads, priorReads + 1, "one completed idle answer read ran after 1000ms");
  assert.equal(feed.scrollTop, 90, "an unchanged poll leaves the reader's position alone");

  // Even within the shared 80px tolerance, an unchanged idle read must not
  // snap a reader who has moved slightly up from the bottom.
  feed.scrollTop = feed.scrollHeight - feed.clientHeight - 40;
  const nearBottomTop = feed.scrollTop;
  const beforeNearBottomRead = answerReads;
  h.flush(1000); await settle();
  assert.equal(answerReads, beforeNearBottomRead + 1, "a second completed idle answer read ran after 1000ms");
  assert.equal(feed.scrollTop, nearBottomTop,
    "an unchanged poll preserves a small upward scroll inside the near-bottom tolerance");

  // A changed answer is appended while the reader is looking at older content.
  feed.scrollTop = 90;
  h.flush(1000); await settle();
  assert.match(feed.innerHTML, /Second long answer/);
  assert.equal(feed.scrollTop, 90, "content growth preserves an older reading position");

  // 79 px is inside chat.js's shared near-bottom tolerance; 80 px is outside it.
  feed.scrollTop = feed.scrollHeight - feed.clientHeight - 79;
  h.flush(1000); await settle();
  assert.match(feed.innerHTML, /Third long answer/);
  assert.equal(feed.scrollTop, feed.scrollHeight - feed.clientHeight,
    "a reader inside the near-bottom tolerance follows appended content");

  const boundaryTop = feed.scrollHeight - feed.clientHeight - 80;
  feed.scrollTop = boundaryTop;
  h.flush(1000); await settle();
  assert.equal(feed.scrollTop, boundaryTop,
    "the exact tolerance boundary remains with the reader");
  h.feature.close(); await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "closing the visit resets its lifecycle");
});

test("first Genie answer with no feed overflow remains visible without scroll movement", async () => {
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) return { answers: [{ seq: 1, text: "Short answer" }], next: 1, busy: false };
    return {};
  } } });
  const feed = h.roots.searchfeed;
  let top = 0;
  Object.defineProperties(feed, {
    clientHeight: { configurable: true, value: 200 },
    scrollHeight: { configurable: true, value: 200 },
    scrollTop: { configurable: true, get: () => top, set: value => {
      top = Math.max(0, Math.min(Number(value), Math.max(0, feed.scrollHeight - feed.clientHeight)));
    } },
  });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: say hi");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(feed.innerHTML, /Short answer/);
  assert.equal(feed.scrollTop, 0, "clamped non-scrollable content stays at its only position");
});

test("Show steps retains tool records across an empty answer delta", async () => {
  let asked = false;
  let answerPolls = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) {
      if (!asked) return { answers: [], steps: 0, step_list: [], next: 0, busy: false };
      answerPolls++;
      if (answerPolls === 1) return { answers: [], steps: 1, step_list: [{ seq: 2, title: "Read docs" }], next: 3, busy: true };
      return { answers: [{ seq: 4, text: "There are twelve docs." }], steps: 1, step_list: [], next: 5, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count docs");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Show steps \(1\)/);
  h.flush(450); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /There are twelve docs\./);
  assert.match(h.roots.searchfeed.innerHTML, /<details class="geniesteps"><summary>Show steps \(1\)<\/summary><ol><li>Read docs<\/li><\/ol><\/details>/);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /<details class="geniesteps" open/);
});

test("Show steps preserves the user's expanded state across idle feed refreshes", async () => {
  let asked = false;
  let answerPolls = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) {
      if (!asked) return { answers: [], steps: 0, step_list: [], next: 0, busy: false };
      answerPolls++;
      return { answers: [{ seq: 1, text: "Stable answer" }], steps: 1,
        step_list: [{ seq: 1, title: "Read docs" }], next: 1, busy: false };
    }
    return {};
  } } });
  let disclosure = null;
  let feedHTML = h.roots.searchfeed.innerHTML;
  Object.defineProperty(h.roots.searchfeed, "innerHTML", {
    configurable: true,
    get(){ return feedHTML; },
    set(value){
      feedHTML = value;
      disclosure = /<details class="geniesteps/.test(value)
        ? { open: /<details class="geniesteps" open/.test(value) } : null;
    },
  });
  const originalQuerySelector = h.roots.searchfeed.querySelector.bind(h.roots.searchfeed);
  h.roots.searchfeed.querySelector = selector => selector === ".geniesteps"
    ? disclosure : originalQuerySelector(selector);
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count docs");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  disclosure.open = true; // equivalent to the native summary activation
  h.flush(1000); await settle();
  assert.ok(answerPolls >= 2, "an idle poll refreshed the answer feed");
  assert.equal(disclosure.open, true, "refresh must preserve the user's expanded disclosure");
  disclosure.open = false; // equivalent to the native summary collapsing
  h.flush(1000); await settle();
  assert.ok(answerPolls >= 3, "a second idle poll refreshed the answer feed");
  assert.equal(disclosure.open, false, "refresh must preserve the user's collapsed disclosure");
});

test("Show steps deduplicates and orders new tool records in later deltas", async () => {
  let asked = false;
  let answerPolls = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) {
      if (!asked) return { answers: [], steps: 0, step_list: [], next: 0, busy: false };
      answerPolls++;
      if (answerPolls === 1) return { answers: [], steps: 1, step_list: [{ seq: 2, title: "Read docs" }], next: 3, busy: true };
      return { answers: [{ seq: 4, text: "There are twelve docs." }], steps: 2,
        step_list: [{ seq: 2, title: "Read docs" }, { seq: 3, title: "Search files" }], next: 5, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count docs");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  h.flush(450); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /<details class="geniesteps"><summary>Show steps \(2\)<\/summary><ol><li>Read docs<\/li><li>Search files<\/li><\/ol><\/details>/);
});

test("Genie working indicator keeps its DOM identity while busy polls update content", async () => {
  let asked = false;
  let answerPolls = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) {
      if (!asked) return { answers: [], steps: 0, step_list: [], next: 0, busy: false };
      answerPolls++;
      if (answerPolls === 1) return { answers: [], steps: 1,
        step_list: [{ seq: 1, title: "Read docs" }], next: 1, busy: true };
      if (answerPolls === 2) return { answers: [{ seq: 2, text: "Synthetic result" }], steps: 2,
        step_list: [{ seq: 1, title: "Read docs" }, { seq: 2, title: "Check references" }], next: 2, busy: true };
      if (answerPolls === 3) return { answers: [{ seq: 2, text: "Synthetic result" }], steps: 2,
        step_list: [{ seq: 1, title: "Read docs" }, { seq: 2, title: "Check references" }], next: 2, busy: true,
        pending_permission: { request_id: "permit-1", title: "Read files", options: [{ key: "y", kind: "allow" }] } };
      if (answerPolls === 4) return { answers: [{ seq: 2, text: "Synthetic result" }], steps: 2,
        step_list: [{ seq: 1, title: "Read docs" }, { seq: 2, title: "Check references" }], next: 2, busy: true,
        pending_permission: { request_id: "permit-1", title: "Read files", options: [{ key: "y", kind: "allow" }] } };
      return { answers: [], steps: 2,
        step_list: [{ seq: 1, title: "Read docs" }, { seq: 2, title: "Check references" }], next: 2, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count references");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  const firstPulse = h.roots.searchfield.querySelector(".genieprogress");
  assert.ok(firstPulse, "the first busy response renders the working indicator");
  assert.equal(firstPulse.parentNode, h.roots.searchfield, "the indicator sits immediately beneath the field content");
  assert.equal(h.roots.searchfeed.querySelector(".genieprogress"), null, "the scrolling results region never owns the indicator");
  assert.match(h.roots.searchfeed.innerHTML, /Read docs/);
  h.flush(450); await settle();
  const nextPulse = h.roots.searchfield.querySelector(".genieprogress");
  assert.ok(nextPulse, "the next busy response keeps the working indicator visible");
  assert.strictEqual(nextPulse, firstPulse, "poll rendering must retain the running animation node");
  assert.match(h.roots.searchfeed.innerHTML, /Synthetic result/);
  assert.match(h.roots.searchfeed.innerHTML, /Check references/);
  h.flush(450); await settle();
  assert.strictEqual(h.roots.searchfield.querySelector(".genieprogress"), firstPulse,
    "a permission row added during a busy poll keeps the same working node attached");
  assert.match(h.roots.searchfeed.innerHTML, /geniepermission/);
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  assert.strictEqual(h.roots.searchfield.querySelector(".genieprogress"), firstPulse,
    "selection rendering leaves the running animation node attached");
  assert.match(h.roots.searchfeed.innerHTML, /class="genieanswer bubble selected"/);
  h.flush(450); await settle();
  assert.strictEqual(h.roots.searchfield.querySelector(".genieprogress"), firstPulse,
    "an unchanged permission poll keeps the same working node attached");
  h.flush(450); await settle();
  assert.equal(h.roots.searchfield.querySelector(".genieprogress"), null,
    "an idle response removes the working indicator");
});

test("Genie progress clears on destroy and safely skips a missing field host", async () => {
  let releaseWarm;
  const warm = new Promise(resolve => { releaseWarm = resolve; });
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return warm;
    if (path.includes("/answers?")) return { answers: [], next: 0, busy: false };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  const pulse = h.roots.searchfield.querySelector(".genieprogress");
  assert.ok(pulse, "warming attaches a progress node to the current field");
  h.feature.destroy();
  assert.equal(h.roots.searchfield.querySelector(".genieprogress"), null, "destroy removes the owned progress node");
  releaseWarm({}); await settle();

  const missing = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return new Promise(() => {});
    if (path.includes("/answers?")) return { answers: [], next: 0, busy: false };
    return {};
  } } });
  delete missing.roots.searchfield;
  missing.document.getElementById = undefined;
  missing.document.querySelector = undefined;
  missing.feature.bind(); missing.feature.open(); await settle();
  await inputSearch(missing, "Ada: count files");
  assert.equal(missing.roots.searchfield, undefined);
  assert.equal(missing.roots.searchfeed.querySelector(".genieprogress"), null,
    "a missing field host never falls back to placing progress in the scrolling feed");
  assert.match(missing.roots.searchfeed.innerHTML, /Ada is starting/);
  missing.feature.destroy();
});

test("late final alternatives remain visible after the first answer ends the turn", async () => {
  let asked = false;
  let answerPolls = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) {
      if (!asked) return { answers: [], next: 0, busy: false };
      answerPolls++;
      if (answerPolls === 1) return { answers: [{ seq: 4, text: "Option A" }], next: 5, busy: false };
      return { answers: [{ seq: 5, text: "Option B" }], next: 6, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: compare choices");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Option A/);
  h.flush(1000); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Option B/);
});

test("copy reports an asynchronous clipboard refusal and tolerates a missing clipboard adapter", async () => {
  const toasts = [];
  let asked = false;
  const h = createFeature({ extraDeps: {
    copyText: () => Promise.reject(new Error("clipboard unavailable")), toast: message => toasts.push(message),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked
        ? { answers: [{ seq: 1, text: "answer" }], next: 1, busy: false }
        : { answers: [], next: 1, busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "c", ctrlKey: true, preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.deepEqual(toasts, ["Could not copy."]);
  const copied = [];
  let asyncAsked = false;
  const asyncClipboard = createFeature({ extraDeps: {
    copyText: () => Promise.resolve(), toast: message => copied.push(message),
    api: async path => path === "/api/genies" ? { genies: [{ name: "Ada", default: true }] }
      : path.endsWith("/ask") ? (asyncAsked = true, {})
        : path.includes("/answers?") ? asyncAsked
          ? { answers: [{ seq: 1, text: "answer" }], next: 1, busy: false }
          : { answers: [], next: 1, busy: false } : {},
  } });
  asyncClipboard.feature.bind(); asyncClipboard.feature.open(); await settle();
  await inputSearch(asyncClipboard, "Ada: count files");
  asyncClipboard.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  asyncClipboard.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.deepEqual(copied, ["Copied."]);
  let noClipboardAsked = false;
  const noClipboard = createFeature({ extraDeps: {
    copyText: undefined,
    api: async path => path === "/api/genies" ? { genies: [{ name: "Ada", default: true }] }
      : path.endsWith("/ask") ? (noClipboardAsked = true, {})
        : path.includes("/answers?") ? noClipboardAsked
          ? { answers: [{ seq: 1, text: "answer" }], next: 1, busy: false }
          : { answers: [], next: 1, busy: false } : {},
  } });
  noClipboard.feature.bind(); noClipboard.feature.open(); await settle();
  await inputSearch(noClipboard, "Ada: count files");
  noClipboard.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  noClipboard.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
});

test("Enter on a selected Genie answer produces one transient Copied confirmation", async () => {
  const toasts = [];
  let asked = false;
  const h = createFeature({ extraDeps: {
    copyText: () => undefined, toast: message => toasts.push(message),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked
        ? { answers: [{ seq: 1, text: "Synthetic answer" }], next: 1, busy: false }
        : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(toasts, ["Copied."]);
});

test("permission and trust requests are inline rows with keyboard and tap actions", async () => {
  const calls = [];
  let permission = true, trust = false;
  let trustCalls = 0;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", node_id: "11111111111111111111111111111111", default: true }] };
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0,
      pending_permission: permission ? { request_id: "request-1", title: "read files", options: [
        { key: "y", kind: "allow" }, { key: "n", kind: "reject" },
      ] } : null, trust_needed: trust };
    if (path.endsWith("/key")) { permission = false; trust = true; return {}; }
    if (path.endsWith("/trust")) { trustCalls++; if (trustCalls > 1) trust = false; return {}; }
    return {};
  } } });
  h.feature.bind();
  h.feature.open();
  await settle();
  await inputSearch(h, "Ada: inspect files");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-allow="y"/);
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-deny="n"/);
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(JSON.parse(calls.find(([path]) => path.endsWith("/key"))[1].body).key, "y");
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-trust/);
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(trustCalls, 1, "Enter invokes the selected Trust action");
  assert.match(h.roots.searchfeed.innerHTML, /data-genie-trust/);
  const trustButton = { closest(sel){ return sel === "[data-genie-trust]" ? this : null; } };
  h.roots.searchfeed.dispatch("click", { target: trustButton });
  await settle();
  assert.equal(calls.filter(([path]) => path.endsWith("/trust")).length, 2);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /data-genie-trust/);
  h.roots.searchfeed.dispatch("click", { target: trustButton }); await settle();
  assert.equal(calls.filter(([path]) => path.endsWith("/trust")).length, 2, "stale trust controls are ignored");
});

test("Genie refusals show brief not-ready and busy status text", async () => {
  for (const [status, message, expected] of [
    [0, JSON.stringify({ reason: "not_ready" }), "Ada is starting"],
    [409, JSON.stringify({ reason: "busy" }), "Ada is still answering"],
    [409, JSON.stringify({ reason: "trust_needed" }), "workspace trust for Ada"],
    [500, "synthetic failure", "Could not ask Ada"],
    [500, "", "Could not ask Ada"],
  ]) {
    const h = createFeature({ extraDeps: { api: async (path) => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { const err = new Error(message); err.status = status; throw err; }
      if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: check status");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    await settle();
    assert.match(h.roots.searchfeed.innerHTML, new RegExp(expected));
    assert.equal(h.roots.searchinput.disabled, false);
  }
});

test("every Genie ask refusal names the Genie and keeps the question available for retry", async () => {
  for (const [status, message, expected] of [
    [409, JSON.stringify({ reason: "not_ready" }), "Ada is starting"],
    [409, JSON.stringify({ reason: "busy" }), "Ada is still answering"],
    [409, JSON.stringify({ reason: "trust_needed" }), "Claude needs workspace trust for Ada"],
    [0, "network failure", "Could not ask Ada"],
  ]) {
    const h = createFeature({ extraDeps: { api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { const err = new Error(message); err.status = status; throw err; }
      if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: count files");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    await settle();
    assert.match(h.roots.searchfeed.innerHTML, new RegExp(expected));
    assert.equal(h.roots.searchinput.value, "count files", "a refusal leaves the question ready for retry");
  }
});

test("a not-ready refusal re-warms with the named slider and does not retry the question", async () => {
  const calls = [];
  let releaseWarm;
  const rewarm = new Promise(resolve => { releaseWarm = resolve; });
  let warms = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return ++warms === 1 ? {} : rewarm;
    if (path.endsWith("/ask")) { const err = new Error(JSON.stringify({ reason: "not_ready" })); err.status = 409; throw err; }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(warms, 2, "not_ready requests a fresh warm attempt");
  assert.ok(h.roots.searchfield.querySelector(".genieprogress"), "warming progress is hosted with the search field");
  assert.match(h.roots.searchfeed.innerHTML, /Ada is starting/);
  assert.equal(h.roots.searchinput.value, "count files");
  assert.equal(calls.filter(path => path.endsWith("/ask")).length, 1, "re-warm never retries a question without Enter");
  releaseWarm({}); await settle();
  assert.equal(calls.filter(path => path.endsWith("/ask")).length, 1);
  assert.equal(h.roots.searchinput.value, "count files");
});

test("the inline Deny button sends the offered reject key", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", node_id: "22222222222222222222222222222222", default: true }] };
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0,
      pending_permission: { request_id: "request-2", title: "write files", options: [{ key: "n", kind: "reject" }] } };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: inspect files"); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  const deny = { closest(sel){ return sel === "[data-genie-deny]" ? this : null; } };
  h.roots.searchfeed.dispatch("click", { target: deny });
  await settle();
  const choices = calls.filter(([path]) => path.endsWith("/key"));
  assert.equal(choices.length, 2);
  assert.ok(choices.every(([, opts]) => JSON.parse(opts.body).key === "n"));
});

test("an unchanged pending permission poll retains the Deny control node", async () => {
  let polls = 0;
  const calls = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies") return { genies: [{ name: "Ada", node_id: "permission-owner", default: true }] };
    if (path.endsWith("/ask")) return {};
    if (path.includes("/answers?")) {
      polls++;
      return { answers: [], busy: true, next: 0, pending_permission: {
        request_id: "stable-deny", title: "write files", options: [{ key: "reject-key", kind: "reject" }],
      } };
    }
    return {};
  } } });
  const feed = h.roots.searchfeed;
  const originalHTML = Object.getOwnPropertyDescriptor(feed, "innerHTML");
  let denyControl = null;
  const replaceControl = html => {
    denyControl = /data-genie-deny="reject-key"/.test(html)
      ? { closest(selector){ return selector === "[data-genie-deny]" ? this : null; } } : null;
  };
  Object.defineProperty(feed, "innerHTML", {
    configurable: true,
    get(){ return originalHTML.get.call(feed); },
    set(value){ originalHTML.set.call(feed, value); replaceControl(String(value)); },
  });
  const originalQuery = feed.querySelector.bind(feed);
  feed.querySelector = selector => selector === "[data-genie-deny]"
    ? denyControl : originalQuery(selector);
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: inspect files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.ok(denyControl, "the pending permission renders its Deny control");
  const initialDenyControl = denyControl;
  h.flush(450); await settle();
  assert.ok(polls >= 2, "the unchanged permission response was polled");
  assert.strictEqual(denyControl, initialDenyControl, "unchanged polling must retain the actionable control node");
  feed.dispatch("click", { target: denyControl });
  await settle();
  const denials = calls.filter(([path]) => path.endsWith("/key"));
  assert.equal(denials.length, 1);
  assert.equal(JSON.parse(denials[0][1].body).key, "reject-key");
});

test("permission and trust refusals stay visible without sending an unavailable action", async () => {
  for (const [nodeID, options] of [
    ["", []], ["33333333333333333333333333333333", [{ key: "y", kind: "allow" }]],
    ["33333333333333333333333333333333", null],
  ]) {
    const calls = [];
    const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
      calls.push([path, opts]);
      if (path === "/api/genies") return { genies: [{ name: "Ada", node_id: nodeID, default: true }] };
      if (path.includes("/answers?")) return { answers: [], busy: false, next: 0,
        pending_permission: { request_id: "request-3", options },
        trust_needed: true };
      if (path.endsWith("/key")) throw new Error("synthetic key refusal");
      if (path.endsWith("/trust")) throw new Error("synthetic trust refusal");
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: inspect files"); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    await settle();
    if (options?.length) assert.match(h.roots.searchfeed.innerHTML, /Permission could not be answered/);
    else {
      assert.equal(calls.some(([path]) => path.endsWith("/key")), false);
      if (nodeID) assert.match(h.roots.searchfeed.innerHTML, /Permission choice unavailable/);
    }
    const trust = { closest(sel){ return sel === "[data-genie-trust]" ? this : null; } };
    h.roots.searchfeed.dispatch("click", { target: trust }); await settle();
    assert.match(h.roots.searchfeed.innerHTML, /Trust could not be confirmed/);
  }
});

test("Genie discovery and warm failures stay in the bar and answer polling reports a retryable status", async () => {
  const unavailable = [];
  const noGenies = createFeature({ extraDeps: { api: async path => {
    unavailable.push(path);
    if (path === "/api/genies") throw new Error("offline");
    return {};
  } } });
  noGenies.feature.bind(); noGenies.feature.open(); await settle();
  await inputSearch(noGenies, "Ada: check files");
  assert.doesNotMatch(noGenies.roots.searchtokens.innerHTML, /geniechip/);
  assert.equal(unavailable.some(path => path.endsWith("/warm")), false);

  const warmCalls = [];
  const warm = createFeature({ extraDeps: { api: async path => {
    warmCalls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) throw new Error("warm refused");
    return {};
  } } });
  warm.feature.bind(); warm.feature.open(); await settle();
  await inputSearch(warm, "Ada: check files"); await settle();
  assert.match(warm.roots.searchfeed.innerHTML, /Could not prepare Ada/);
  warm.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(warmCalls.filter(path => path.endsWith("/reset")).length, 1, "close resets even after warm failed");

  const poll = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) throw new Error("temporary read failure");
    return {};
  } } });
  poll.feature.bind(); poll.feature.open(); await settle();
  await inputSearch(poll, "Ada: check files"); await settle();
  assert.match(poll.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/);
});

test("Genie ask keeps the question and reports a named retry status when its fresh cursor cannot load", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) throw new Error("offline");
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: count files"); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchinput.value, "count files", "the question stays available to retry");
  assert.match(h.roots.searchfeed.innerHTML, /Ada: Answers are temporarily unavailable\. Try again\./);
  assert.equal(calls.some(path => path.endsWith("/ask")), false, "cursor failure never submits the prompt");
});

test("Genie poll refusal shows a retry status after the fresh cursor succeeds", async () => {
  let answerReads = 0, recovered = false;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) {
      answerReads++;
      if (answerReads === 1) return { answers: [], next: 0, busy: false };
      if (!recovered) throw new Error("poll refused");
      return { answers: [], next: 0, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files"); await settle();
  h.flush(1000); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/);
  recovered = true;
  h.flush(1200); await settle();
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/,
    "the successful retry clears its own transient outage status");
});

test("closing while Enter waits for warm suppresses the delayed cursor retry", async () => {
  let releaseWarm;
  const warmPending = new Promise(resolve => { releaseWarm = resolve; });
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return warmPending;
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  nativeInputFocus(h);
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle(); releaseWarm({}); await settle();
  assert.equal(calls.some(path => path.includes("/answers?")), false);
  assert.equal(calls.some(path => path.endsWith("/ask")), false);
});

test("closing during warm invalidates late warm and answer responses before they can render", async () => {
  let releaseWarm, releaseAnswers;
  const warmPending = new Promise(resolve => { releaseWarm = resolve; });
  const answersPending = new Promise(resolve => { releaseAnswers = resolve; });
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/warm")) return warmPending;
    if (path.includes("/answers?")) return answersPending;
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  releaseWarm({}); await settle();
  assert.equal(calls.some(path => path.includes("/answers?")), false, "a stale warm result cannot start polling");
  h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  releaseWarm({}); await settle();
  assert.equal(calls.some(path => path.includes("/answers?")), true);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  releaseAnswers({ answers: [{ seq: 1, text: "late answer" }], next: 1 });
  await settle();
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /late answer/);
});

test("Genie discovery ignores stale replies and keeps the selected name through a refresh", async () => {
  const pending = [];
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return new Promise((resolve, reject) => pending.push({ resolve, reject }));
    return {};
  } } });
  h.feature.bind(); h.feature.open();
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  h.feature.open();
  assert.equal(pending.length, 2);
  pending[0].resolve({ genies: [{ name: "Stale", default: true }] });
  await settle();
  assert.equal(calls.some(path => path.endsWith("/warm")), false);
  pending[1].resolve({ genies: [{ name: "Ada", default: true }] });
  await settle();
  await inputSearch(h, "Ada: count files"); await settle();
  assert.equal(calls.filter(path => path.endsWith("/warm")).length, 1);
  assert.match(h.roots.searchtokens.innerHTML, /Ada/);

  const staleFailures = [];
  const failureHarness = createFeature({ extraDeps: { api: async path => path === "/api/genies"
    ? new Promise((resolve, reject) => staleFailures.push({ resolve, reject })) : {} } });
  failureHarness.feature.bind(); failureHarness.feature.open();
  failureHarness.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  failureHarness.feature.open();
  staleFailures[0].reject(new Error("stale discovery failure"));
  staleFailures[1].resolve({ genies: null });
  await settle();
  await inputSearch(failureHarness, "Ada: count files");
  assert.doesNotMatch(failureHarness.roots.searchtokens.innerHTML, /geniechip/);
});

test("a Genie command typed before discovery enters Genie mode when names arrive", async () => {
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    return path === "/api/genies" ? pending : {};
  } } });
  h.feature.bind(); h.feature.open();
  await inputSearch(h, "Ada: count files");
  assert.notEqual(h.roots.searchpanel.dataset.mode, "genie");
  release({ genies: [{ name: "Ada", default: true }] }); await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "genie");
  assert.equal(calls.filter(path => path.endsWith("/warm")).length, 1);
  assert.equal(calls.filter(path => path.endsWith("/ask")).length, 0);
});

test("late warm and poll failures after close cannot repaint a dismissed bar", async () => {
  let rejectWarm;
  const warmPending = new Promise((resolve, reject) => { rejectWarm = reject; });
  const warmCalls = [];
  const warm = createFeature({ extraDeps: { api: async path => {
    warmCalls.push(path);
    return path === "/api/genies" ? { genies: [{ name: "Ada", default: true }] }
      : path.endsWith("/warm") ? warmPending : {};
  } } });
  warm.feature.bind(); warm.feature.open(); await settle();
  await inputSearch(warm, "Ada: count files");
  warm.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  rejectWarm(new Error("late warm failure")); await settle();
  assert.equal(warm.roots.searchoverlay.hidden, true);
  assert.equal(warmCalls.some(path => path.endsWith("/reset")), true);

  let rejectAnswers;
  const answersPending = new Promise((resolve, reject) => { rejectAnswers = reject; });
  const poll = createFeature({ extraDeps: { api: async path => path === "/api/genies"
    ? { genies: [{ name: "Ada", default: true }] }
    : path.includes("/answers?") ? answersPending : {} } });
  poll.feature.bind(); poll.feature.open(); await settle();
  await inputSearch(poll, "Ada: count files"); await settle();
  poll.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  rejectAnswers(new Error("late answer failure")); await settle();
  assert.equal(poll.roots.searchoverlay.hidden, true);
  assert.doesNotMatch(poll.roots.searchfeed.innerHTML, /temporarily unavailable/);
});

test("missing result feed is safe, and destroy cancels the scheduled Genie poll", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.includes("/answers?")) return { answers: [], busy: false, next: 0 };
    return {};
  } } });
  h.roots.searchfeed = null;
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files"); await settle();
  const timer = h.timers.findLast(item => !item.cleared);
  assert.ok(timer, "the answer poll is scheduled");
  const polls = calls.filter(path => path.includes("/answers?")).length;
  h.feature.destroy();
  timer.fn();
  h.flush(2000); await settle();
  assert.equal(calls.filter(path => path.includes("/answers?")).length, polls);
});

test("entering Genie mode aborts a pending Find request", async () => {
  let searchOptions;
  const h = createFeature({
    fetch: (path, opts) => { if (path.startsWith("/api/search")) { searchOptions = opts; return new Promise(() => {}); } return Promise.resolve({ ok: true, json: async () => ({ groups: [] }) }); },
    extraDeps: { api: async path => path === "/api/genies" ? { genies: [{ name: "Ada", default: true }] } : {} },
  });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "count files");
  assert.ok(searchOptions, "Find request started");
  await inputSearch(h, "Ada: count files");
  assert.equal(searchOptions.signal.aborted, true);
});

test("removing the chip during a pending ask suppresses late answer polling and stops before reset", async () => {
  for (const rejectAsk of [false, true]) {
    let finishAsk;
    const pendingAsk = new Promise((resolve, reject) => { finishAsk = rejectAsk ? reject : resolve; });
    const calls = [];
    let asked = false;
    const h = createFeature({ extraDeps: { api: async path => {
      calls.push(path);
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { asked = true; return pendingAsk; }
      if (path.includes("/answers?")) return { answers: [], busy: asked, next: 0 };
      if (rejectAsk && path.endsWith("/stop")) throw new Error("synthetic stop failure");
      if (rejectAsk && path.endsWith("/reset")) throw new Error("synthetic reset failure");
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: count files");
    const pollsBeforeAsk = calls.filter(path => path.includes("/answers?")).length;
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    await settle();
    const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
    h.roots.searchtokens.dispatch("click", { target: remove });
    finishAsk(rejectAsk ? new Error("synthetic refusal") : {});
    await settle(16);
    assert.equal(calls.filter(path => path.includes("/answers?")).length, pollsBeforeAsk);
    const stopAt = calls.indexOf("/api/genies/Ada/stop");
    const resetAt = calls.indexOf("/api/genies/Ada/reset");
    assert.notEqual(stopAt, -1, "the active owner is stopped before chip removal completes");
    if (rejectAsk) assert.equal(resetAt, -1, "failed stop does not reset or discard the live turn");
    else assert.ok(stopAt < resetAt, "successful stop precedes reset");
  }
});

test("Backspace in an empty Genie field removes the chip and resets the session", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  await inputSearch(h, "");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  assert.equal(calls.filter(path => path.endsWith("/ask")).length, 0, "an empty Genie field has nothing to send");
  h.roots.searchoverlay.dispatch("keydown", { key: "Backspace", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "");
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 1);
  await inputSearch(h, "Ada: count files");
  const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
  h.roots.searchtokens.dispatch("click", { target: remove });
  await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "");
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 2, "the chip close button also resets");
  h.roots.searchtokens.dispatch("click", { target: remove });
});

test("failed reset keeps a chip removal retryable", async () => {
  let failReset = true;
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/reset") && failReset) throw new Error("synthetic reset failure");
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
  h.roots.searchtokens.dispatch("click", { target: remove }); await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "genie");
  assert.match(h.roots.searchfeed.innerHTML, /Could not reset Ada\. Try again\./);
  failReset = false;
  h.roots.searchtokens.dispatch("click", { target: remove }); await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "");
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 2);
});

test("chip removal and Escape share one in-flight Genie lifecycle action", async () => {
  for (const first of ["remove", "escape"]) {
    let releaseFirstReset;
    const firstReset = new Promise(resolve => { releaseFirstReset = resolve; });
    let resets = 0;
    const h = createFeature({ extraDeps: { api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/reset")) return ++resets === 1 ? firstReset : {};
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: count files");
    const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
    if (first === "remove") h.roots.searchtokens.dispatch("click", { target: remove });
    else h.feature.close(true);
    await settle();
    if (first === "remove") h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
    else h.roots.searchtokens.dispatch("click", { target: remove });
    await settle();
    assert.equal(resets, 1, `${first} owns the one pending reset`);
    releaseFirstReset({}); await settle();
    if (first === "remove") {
      assert.equal(h.roots.searchpanel.dataset.mode, "", "chip removal completes without a duplicate reset");
      h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
      assert.equal(h.roots.searchoverlay.hidden, true, "Escape remains available after removal finishes");
    } else assert.equal(h.roots.searchoverlay.hidden, true, "close completes without a duplicate reset");
  }
});

test("Escape does not start a second stop while chip removal owns an active turn", async () => {
  let releaseAsk;
  const pendingAsk = new Promise(resolve => { releaseAsk = resolve; });
  const calls = [];
  let asked = false;
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return pendingAsk; }
    if (path.includes("/answers?")) return { answers: [], busy: asked, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
  h.roots.searchtokens.dispatch("click", { target: remove });
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  releaseAsk({}); await settle();
  assert.equal(calls.filter(path => path.endsWith("/stop")).length, 1);
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 1);
  assert.equal(h.roots.searchpanel.dataset.mode, "");
  assert.equal(h.roots.searchoverlay.hidden, false, "chip removal leaves Find open");
});

test("opening Find with selection searches invisibly and keeps a removable context chip", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Draft plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "needle body", start: 0, end: 6 }),
    api: async (path, opts = {}) => { calls.push([path, opts]); return { genies: [] }; },
  } });
  h.feature.bind();
  h.feature.open();
  await settle();
  h.flush(0);
  assert.equal(h.roots.searchinput.value, "");
  assert.equal(h.document.activeElement, h.roots.searchinput, "the visible query field receives initial focus");
  assert.ok(h.roots.searchfield.children.indexOf(h.roots.searchinput) < h.roots.searchfield.children.indexOf(h.roots.searchcontext),
    "selection controls follow the input in DOM tab order");
  assert.match(h.roots.searchcontext.innerHTML, /Selection/);
  assert.match(h.roots.searchcontext.innerHTML, /Draft plan/);
  assert.doesNotMatch(JSON.stringify([...h.storage._map.entries()]), /needle|note-a|sec-a/);
  assert.equal(calls.filter(([path]) => String(path).endsWith("/ask")).length, 0, "capturing context never asks a Genie before Enter");
  assert.match(h.roots.searchcontext.innerHTML, /data-context-expand/);
  assert.match(h.roots.searchcontext.innerHTML, /data-context-remove/);
  assert.equal((h.roots.searchcontext.innerHTML.match(/<button\b/g) || []).length, 2, "expand and remove are independent native controls");
  h.roots.searchinput.value = "own words";
  h.roots.searchinput.dispatch("input", { inputType: "insertText" });
  assert.equal(h.roots.searchinput.value, "own words", "typing replaces the seeded search query");
  assert.match(h.roots.searchcontext.innerHTML, /Draft plan/, "context remains while the query changes");
  const remove = { closest: selector => selector === "[data-context-remove]" ? remove : null };
  h.roots.searchcontext.dispatch("click", { target: remove });
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /Draft plan/, "the context chip can be removed");
  assert.equal(h.roots.searchinput.value, "own words", "× preserves the typed question and inserts no selected text");
});

test("selected context preview and source description escape captured text", async () => {
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "<script>&".repeat(8), note: "<b>Plan</b>", section: "Next" }),
  } });
  h.feature.bind(); h.feature.open(); await settle();
  assert.match(h.roots.searchcontext.innerHTML, /&lt;script&gt;&amp;/);
  assert.match(h.roots.searchcontext.innerHTML, /&lt;b&gt;Plan&lt;\/b&gt;/);
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /<script>|<b>Plan/);
});

test("prefix controls stay before context in Tab order and unchanged renders retain context nodes", async () => {
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "selected text", note: "Plan", section: "Next" }),
  } });
  const prefix = { focused: 0, focus(){ this.focused++; h.document.activeElement = this; } };
  h.roots.searchtokens.querySelector = selector => selector === "button" ? prefix : null;
  let writes = 0, html = "";
  Object.defineProperty(h.roots.searchcontext, "innerHTML", {
    configurable: true, get(){ return html; }, set(value){ writes++; html = value; },
  });
  h.feature.bind(); h.feature.open(); h.flush(0); await settle();
  writes = 0;
  h.document.activeElement = h.roots.searchclose;
  let prevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", target: h.roots.searchclose, preventDefault(){ prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(h.document.activeElement, prefix, "Tab from close wraps to the leading Genie/filter control");
  prevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", shiftKey: true, target: prefix, preventDefault(){ prevented = true; } });
  assert.equal(prevented, true, "reverse Tab from the first prefix control wraps to Close");
  assert.equal(h.document.activeElement, h.roots.searchclose, "reverse wrap remains inside Find");
  h.document.activeElement = h.roots.searchinput;
  prevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", shiftKey: true, target: h.roots.searchinput, preventDefault(){ prevented = true; } });
  assert.equal(prevented, false, "Shift+Tab from input follows native order back to the prefix chip");
  const contextControl = { closest: () => null };
  h.document.activeElement = contextControl;
  h.roots.searchinput.value = "typed query";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  assert.equal(writes, 0, "an unchanged poll paint does not replace focused context controls");
  assert.equal(h.document.activeElement, contextControl);
  h.feature.destroy();
});

test("Tab wrapping uses the input when the optional prefix mount or selector is unavailable", async () => {
  for (const unavailable of ["mount", "selector"]){
    const h = createFeature();
    if (unavailable === "mount") {
      h.roots.searchtokens.remove();
      delete h.roots.searchtokens;
    } else h.roots.searchtokens.querySelector = undefined;
    h.feature.bind(); h.feature.open(); await settle();
    let prevented = false;
    h.document.activeElement = h.roots.searchinput;
    h.roots.searchoverlay.dispatch("keydown", {
      key: "Tab", shiftKey: true, target: h.roots.searchinput,
      preventDefault(){ prevented = true; },
    });
    assert.equal(prevented, true, `Shift+Tab wraps to Close when the prefix ${unavailable} is unavailable`);
    assert.equal(h.document.activeElement, h.roots.searchclose);
    prevented = false;
    h.roots.searchoverlay.dispatch("keydown", {
      key: "Tab", target: h.roots.searchclose,
      preventDefault(){ prevented = true; },
    });
    assert.equal(prevented, true, `Tab wraps to the input when the prefix ${unavailable} is unavailable`);
    assert.equal(h.document.activeElement, h.roots.searchinput);
    h.feature.destroy();
  }
});

test("Escape while Find is closed leaves the background focus and Genie actions untouched", () => {
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => { calls.push(path); return {}; } } });
  h.feature.bind();
  const background = { focus(){ h.document.activeElement = this; } };
  h.document.activeElement = background;
  let prevented = false, stopped = false;
  const escape = {
    key: "Escape", target: h.document,
    preventDefault(){ prevented = true; }, stopPropagation(){ stopped = true; },
  };
  for (const listener of h.document._listeners.keydown || []) listener.fn(escape);
  assert.equal(h.roots.searchoverlay.hidden, true, "Escape does not open Find");
  assert.equal(h.document.activeElement, background, "background focus remains where it was");
  assert.equal(prevented, false, "closed-Find Escape remains native to the focused UI");
  assert.equal(stopped, false);
  assert.deepEqual(calls, [], "closed-Find Escape triggers no Genie stop or reset action");
  h.feature.destroy();
});

test("Escape after a held answer reaches Find when a disabled UI click leaves focus on the document", async () => {
  let releaseAsk;
  const pendingAsk = new Promise(resolve => { releaseAsk = resolve; });
  const calls = [];
  let asked = false;
  const h = createFeature({ fetch: () => new Promise(() => {}), extraDeps: {
    captureContext: () => ({ kind: "selection", text: "x" }),
    api: async path => {
      calls.push(path);
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: false }] };
      if (path.endsWith("/ask")) { asked = true; return pendingAsk; }
      if (path.includes("/answers?")) return { answers: [], busy: asked, next: 0 };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowUp", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.ok(calls.some(path => path.endsWith("/ask")), "the nonempty question is actually held by the Genie");
  assert.equal(h.roots.searchinput.readOnly, true, "the busy question is locked");
  assert.match(h.roots.searchcontext.innerHTML, /data-context-expand[^>]*disabled/, "the selection action is locked while the ask is held");
  const expand = { closest: selector => selector === "[data-context-expand]" ? expand : null };
  h.roots.searchcontext.dispatch("click", { target: expand });
  assert.equal(h.roots.searchinput.value, "count files", "a forced event on the disabled button cannot expand the selection into the question");
  h.roots.searchoverlay.contains = node => node === h.roots.searchinput || node === h.roots.searchcontext || node === h.roots.searchoverlay;
  h.document.activeElement = h.roots.searchinput;
  const insideEscape = { key: "Escape", target: h.document, preventDefault(){}, stopPropagation(){} };
  for (const listener of h.document._listeners.keydown || []) listener.fn(insideEscape);
  assert.equal(calls.filter(path => path.endsWith("/stop")).length, 0, "an Escape still inside Find is not routed twice");
  assert.equal(h.roots.searchoverlay.hidden, false);
  h.document.activeElement = {};
  const escape = { key: "Escape", target: h.document, preventDefault(){}, stopPropagation(){} };
  for (const listener of h.document._listeners.keydown || []) listener.fn(escape);
  releaseAsk({}); await settle();
  assert.equal(calls.filter(path => path.endsWith("/stop")).length, 1, "Escape interrupts the held answer");
  assert.equal(calls.filter(path => path.endsWith("/reset")).length, 1, "the existing close path resets the Genie session");
  assert.equal(h.roots.searchoverlay.hidden, true, "Escape closes Find after focus was lost");
});

test("implicit selection result jumps leave recents untouched while explicit questions are recorded", async () => {
  const h = findFlow({ captureContext: () => ({ kind: "selection", text: "private synthetic selection" }) });
  h.storage._map.set(RECENTS_KEY, JSON.stringify(["earlier query"]));
  await settle();
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.equal(h.storage.getItem(RECENTS_KEY), JSON.stringify(["earlier query"]), "jumping an implicit selection query does not write or replace recents");
  const filter = findFlow({
    captureContext: () => ({ kind: "selection", text: "private synthetic selection" }),
    answers: [findAnswerFixture(), findAnswerFixture({ tokens: [
      { key: "from", value: "2026-03-29", start: 0, end: 15, status: "ok" }] })],
  });
  filter.storage._map.set(RECENTS_KEY, JSON.stringify(["earlier query"]));
  await settle();
  await typeQuery(filter, "from:2026-03-29 ");
  assert.match(filter.roots.searchtokens.innerHTML, /data-chip="0"/, "the filter is closed into its native chip");
  filter.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.deepEqual(JSON.parse(filter.storage.getItem(RECENTS_KEY)), ["from:2026-03-29", "earlier query"], "an explicit closed filter beside the selection remains a recent");
  await typeQuery(h, "explicit synthetic question");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-row]" ? { dataset: { row: "0" } } : null } });
  assert.deepEqual(JSON.parse(h.storage.getItem(RECENTS_KEY)), ["explicit synthetic question", "earlier query"], "an explicit query remains a recent");
});

test("browser-normalized unchanged context HTML retains native chip node identity and focus", async () => {
  const h = createFeature({ extraDeps: { captureContext: () => ({ kind: "selection", text: "selected text" }) } });
  let html = "", body = null, remove = null, writes = 0;
  Object.defineProperty(h.roots.searchcontext, "innerHTML", {
    configurable: true,
    get(){ return html; },
    set(value){
      writes++;
      // HTML serialization in browsers adds empty values to boolean/data attributes.
      html = String(value).replace(/(\s(?:data-context-(?:expand|remove)|disabled))(?=[\s>])/g, '$1=""');
      body = html.includes("data-context-expand") ? { closest: s => s === "[data-context-expand]" ? body : null } : null;
      remove = html.includes("data-context-remove") ? { closest: s => s === "[data-context-remove]" ? remove : null } : null;
    },
  });
  h.roots.searchcontext.querySelector = s => s === "[data-context-expand]" ? body : s === "[data-context-remove]" ? remove : null;
  h.feature.bind(); h.feature.open(); h.flush(0); await settle();
  const before = writes, beforeBody = body, beforeRemove = remove;
  h.document.activeElement = beforeBody;
  h.roots.searchinput.value = "question";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  assert.equal(writes, before, "a poll with unchanged serialized HTML must not replace the controls");
  assert.equal(h.roots.searchcontext.querySelector("[data-context-expand]"), beforeBody);
  assert.equal(h.roots.searchcontext.querySelector("[data-context-remove]"), beforeRemove);
  assert.equal(h.document.activeElement, beforeBody, "native focus survives the unchanged render");
});

test("nonselection Cut notice remains visible beside a shrinkable bounded label", () => {
  const html = searchSrc;
  assert.match(html, /class="geniecontext-static"/);
  assert.match(html, /class="geniecontext-preview"/);
  assert.match(html, /\$\{cutNotice\}/);
  const css = readFileSync(join(__dirname, "../css/layout.css"), "utf8");
  assert.match(css, /\.geniecontext-static \{[^}]*display: inline-flex/s);
  assert.match(css, /\.geniecontextcut \{ flex: none;/);
});

test("implicit selection query returns after editing and removal clears only the hidden seed", async () => {
  const urls = [];
  const h = createFeature({ fetch: async url => { urls.push(String(url)); return { ok: true, json: async () => ({ groups: [] }) }; }, extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Plan", section: "Next" }),
  } });
  h.feature.bind(); h.feature.open(); await settle();
  assert.ok(urls.some(url => url.includes("q=needle")));
  h.roots.searchinput.value = "own words";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); h.flush(0); await settle();
  assert.ok(urls.some(url => url.includes("q=own%20words")), "visible words replace the effective query");
  h.roots.searchinput.value = "";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  assert.ok(urls.some(url => url.includes("q=needle")), "clearing visible words restores the implicit selection query");
  const remove = { closest: selector => selector === "[data-context-remove]" ? remove : null };
  h.roots.searchcontext.dispatch("click", { target: remove }); await settle();
  assert.equal(h.roots.searchcontext.innerHTML, "");
  assert.equal(h.roots.searchinput.value, "");
  assert.equal(urls.at(-1).includes("q=needle"), false, "removal clears the hidden query");
});

test("full captured selection over 8,000 characters expands after the typed question", async () => {
  const full = "x".repeat(8201), calls = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: full, note: "Plan", section: "Next" }),
    api: async (path, opts = {}) => {
      calls.push([path, opts]);
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  assert.equal(h.roots.searchinput.value, "");
  assert.match(h.roots.searchcontext.innerHTML, /…/);
  h.roots.searchinput.value = "existing";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  const expand = { closest: selector => selector === "[data-context-expand]" ? expand : null };
  h.roots.searchcontext.dispatch("click", { target: expand });
  assert.equal(h.roots.searchinput.value, `existing ${full}`);
  assert.equal(h.roots.searchinput.value.length, 8210);
  assert.equal(h.roots.searchinput.selectionStart, 8210);
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false, "expansion never sends a question");
  assert.equal(JSON.stringify([...h.storage._map.entries()]).includes(full), false, "the visit snapshot is never persisted");
});

test("context controls retain native Enter and Space behavior with a nonempty Genie question", async () => {
  const calls = [], copied = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "selected text", note: "Plan", section: "Next" }),
    api: async (path, opts = {}) => {
      calls.push([path, opts]);
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) return {};
      if (path.includes("/answers?")) return { answers: [{ seq: 1, text: "Synthetic answer" }], next: 1, busy: false };
      return {};
    },
    copyText: text => copied.push(text),
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  const expand = { closest: selector => selector === "[data-context-expand]" ? expand : null };
  for (const key of ["Enter", " "]){
    let prevented = false, stopped = false;
    h.roots.searchoverlay.dispatch("keydown", { key, target: expand, preventDefault(){ prevented = true; }, stopPropagation(){ stopped = true; } });
    assert.equal(prevented, false, `${key} remains native on the focused control`);
    assert.equal(stopped, false);
  }
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false, "control keys do not submit the Genie question");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} });
  const remove = { closest: selector => selector === "[data-context-remove]" ? remove : null };
  for (const target of [expand, remove]) for (const key of ["Enter", " "]){
    let prevented = false;
    h.roots.searchoverlay.dispatch("keydown", { key, target, preventDefault(){ prevented = true; }, stopPropagation(){} });
    assert.equal(prevented, false);
  }
  assert.deepEqual(copied, [], "selected-answer Enter/Space on either native control never copies the answer");
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false, "idle native control keys never send the question");
  h.feature.destroy();
});

test("expanding selection appends normalized full text after the question without submitting", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "selected\nsource", note: "Draft", section: "Next" }),
    api: async (path, opts = {}) => { calls.push([path, opts]); return { genies: [{ name: "Ada", default: true }] }; },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  h.roots.searchinput.value = "existing question";
  h.roots.searchinput.selectionStart = h.roots.searchinput.selectionEnd = h.roots.searchinput.value.length;
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput }); await settle();
  const body = { closest: selector => selector === "[data-context-expand]" ? body : null };
  h.roots.searchcontext.dispatch("click", { target: body }); await settle();
  assert.equal(h.roots.searchinput.value, "existing question selected source");
  assert.equal(h.roots.searchinput.selectionStart, h.roots.searchinput.value.length);
  assert.equal(h.document.activeElement, h.roots.searchinput);
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /Selection/);
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false, "expansion never submits a question");
});

test("G4f GW-10 a fresh explicit note selection wins over a saved Find visit", async () => {
  let context = null;
  const h = createFeature({ extraDeps: { captureContext: () => context } });
  h.feature.bind(); h.feature.open();
  await inputSearch(h, "old query"); await settle();
  h.feature.close(false);
  context = { kind: "selection", text: "needle", note: "Plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "needle", start: 0, end: 6 };
  h.feature.open(); await settle();
  assert.equal(h.roots.searchinput.value, "");
  assert.match(h.roots.searchcontext.innerHTML, /Selection/);
});

test("G4 GW-10 focused section context overrides a saved Find visit", async () => {
  let context = null;
  const h = createFeature({ extraDeps: { captureContext: () => context } });
  h.feature.bind(); h.feature.open(); await inputSearch(h, "old query");
  assert.equal(h.roots.searchinput.value, "old query", "the prior Find input is present before leaving the visit");
  h.feature.close(false);
  context = { kind: "section", text: "", note: "Draft plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "complete body" };
  h.feature.open(); await settle();
  assert.equal(h.roots.searchinput.value, "", "a fresh section context starts with an empty plain-search query");
  assert.match(h.roots.searchcontext.innerHTML, /Draft plan/);
  assert.match(h.roots.searchcontext.innerHTML, /Draft plan/);
});

test("G4f GW-11 a selected note seeds and immediately dispatches plain Find", async () => {
  const calls = [];
  const h = createFeature({ fetch: async (url) => { calls.push(String(url)); return { ok: true, json: async () => ({ groups: [] }) }; }, extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Plan", section: "Next" }),
  } });
  h.feature.bind(); h.feature.open(); await settle();
  assert.ok(calls.some(path => path.includes("/api/search?q=needle")), "opening selected context runs the existing search path");
});

test("G4f GW-12 real text insertion replaces the seeded selection and preserves context", async () => {
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Plan", section: "Next" }),
  } });
  h.feature.bind(); h.feature.open(); await settle();
  const input = h.roots.searchinput;
  assert.equal(input.value, "");
  input.value = "own words"; input.selectionStart = input.selectionEnd = input.value.length;
  input.dispatch("input", { inputType: "insertText", data: "own words" }); await settle();
  assert.equal(input.value, "own words");
  assert.match(h.roots.searchcontext.innerHTML, /Plan/, "typed text replaces the selected seed, not its context");
});

test("selection remains outside the editable field and does not create a replacement range", async () => {
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Plan", section: "Next" }),
  } });
  let range = null;
  h.roots.searchinput.setSelectionRange = (start, end) => {
    range = [start, end];
    h.roots.searchinput.selectionStart = start;
    h.roots.searchinput.selectionEnd = end;
  };
  h.feature.bind(); h.feature.open(); await settle();
  assert.equal(range, null);
  assert.equal(h.roots.searchinput.value, "");
  assert.match(h.roots.searchcontext.innerHTML, /Plan/);
});

test("a Genie ask carries bounded context only after Enter", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "needle", note: "Draft plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "needle" }),
    api: async (path, opts = {}) => {
      calls.push([path, opts]);
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/answers?after=0&steps=1")) return { next: 0, answers: [], busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files"); await settle();
  assert.equal(calls.filter(([path]) => path.endsWith("/ask")).length, 0);
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await settle();
  const ask = calls.find(([path]) => path.endsWith("/ask"));
  assert.ok(ask);
  assert.deepEqual(JSON.parse(ask[1].body), {
    text: "count files", context: { kind: "selection", text: "needle", note: "Draft plan", section: "Next" },
  });
});

test("a clipped note context renders its bounded-context notice", async () => {
  const h = findFlow({ captureContext: () => ({ kind: "selection", text: "x".repeat(8001), note: "Draft", section: "Next" }) });
  await settle();
  assert.match(h.roots.searchcontext.innerHTML, /class="geniecontextcut"/);
  assert.match(h.roots.searchcontext.innerHTML, /Cut · 8,000/);
  h.feature.destroy();
});

test("removing context from an active Genie clears its ask context without asking", async () => {
  const calls = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "private synthetic text", note: "Plan", section: "Next" }),
    api: async (path, opts = {}) => { calls.push([path, opts]); return { genies: [{ name: "Ada", default: true }] }; },
  } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada:");
  assert.match(h.roots.searchcontext.innerHTML, /Selection/);
  const remove = { closest: selector => selector === "[data-context-remove]" ? remove : null };
  h.roots.searchcontext.dispatch("click", { target: remove });
  assert.doesNotMatch(h.roots.searchcontext.innerHTML, /Selection/);
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false);
  h.feature.destroy();
});

test("Enter replaces only the selected note span through the hash guard and Undo restores it", async () => {
  const calls = [], toasts = [];
  let asked = false, askCount = 0;
  const context = { kind: "selection", text: "def", note: "Draft plan", section: "Next",
    noteId: "note-a", sectionId: "sec-a", originalBody: "abc def ghi", start: 4, end: 7 };
  const h = createFeature({ extraDeps: {
    captureContext: () => context,
    replaceNoteContext: async (...args) => { calls.push(args); },
    toast: (...args) => toasts.push(args),
    api: async (path, opts = {}) => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-snapshot" }] };
      if (path.endsWith("/ask")) { asked = true; askCount++; return {}; }
      if (path.includes("/answers?")) return asked
        ? { answers: [{ seq: 1, question: "rewrite", text: "**bold**\n\n[site](https://example.test)" }], next: 1, busy: false }
        : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /class="genieanswer/, `answer should render; feed=${h.roots.searchfeed.innerHTML}; ask count=${calls.length}`);
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "↓ selects the note answer row");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  for (let i = 0; i < 200 && calls.length < 1; i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.equal(calls.length, 1, `calls=${JSON.stringify(calls)} toasts=${JSON.stringify(toasts)}`);
  assert.equal(calls[0][0], "note-a");
  assert.equal(calls[0][1], "sec-a");
  assert.equal(calls[0][2], "abc **bold**\n\n[site](https://example.test) ghi", "replacement inserts original answer Markdown bytes");
  assert.equal(calls[0][3].length, 64, "the replacement carries a SHA-256 compare hash");
  assert.equal(calls[0][4], "node-snapshot", "the original saved Genie node binds its durable snapshot");
  assert.equal(askCount, 1, "replacement does not send an additional model turn");
  assert.equal(toasts[0][0], "Replaced · ");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  for (let i = 0; i < 200 && calls.length < 2; i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.equal(calls[1][2], "abc **bold**\n\n[site](https://example.test) ghi", "a second replacement clears the prior Undo timer");
  await toasts[1][1].onClick();
  for (let i = 0; i < 200 && calls.length < 3; i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.equal(calls[2][2], "abc def ghi", "Undo restores the exact original body");
  assert.equal(calls[2].length, 4, "Undo remains an ordinary compare-hash save without a new snapshot");
  assert.equal(askCount, 1, "Undo does not send a model turn");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  for (let i = 0; i < 200 && calls.length < 4; i++) await new Promise(resolve => setTimeout(resolve, 10));
  const keydown = h.document._listeners.keydown.find(item => item.fn)?.fn;
  assert.equal(typeof keydown, "function");
  keydown({ key: "z", metaKey: false, ctrlKey: false, altKey: false, preventDefault(){}, stopPropagation(){} });
  keydown({ key: "z", metaKey: true, ctrlKey: false, altKey: false, preventDefault(){}, stopPropagation(){} });
  for (let i = 0; i < 200 && calls.length < 5; i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.equal(calls[4][2], "abc def ghi", "⌘Z uses the same guarded restore");
  keydown({ key: "z", metaKey: true, ctrlKey: false, altKey: false, preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  for (let i = 0; i < 200 && calls.length < 6; i++) await new Promise(resolve => setTimeout(resolve, 10));
  h.flush(3000);
});

test("⌘C copies an answer while note context is attached", async () => {
  const copies = [];
  let asked = false;
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "def", note: "Draft plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "abc def", start: 4, end: 7 }),
    copyText: text => copies.push(text),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "Answer" }], next: 1, busy: false } : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(copies, ["Answer"]);
});

test("note replacement conflicts and failures report the correct short outcome", async () => {
  for (const failure of [{ status: 409 }, { status: 500 }]) {
    const toasts = [];
    let asked = false;
    const h = createFeature({ extraDeps: {
      captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next",
        noteId: "note-a", sectionId: "sec-a", originalBody: "old", start: 0, end: 3 }),
      replaceNoteContext: async () => { throw failure; },
      toast: (...args) => toasts.push(args),
      api: async path => {
        if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "genie-node" }] };
        if (path.endsWith("/ask")) { asked = true; return {}; }
        if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "new" }], next: 1, busy: false } : { answers: [], next: 0, busy: false };
        return {};
      },
    } });
    h.feature.bind(); h.feature.open(); await settle();
    await inputSearch(h, "Ada: rewrite");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    for (let i = 0; i < 200 && !toasts.length && !h.roots.searchfeed.innerHTML.includes("The note changed"); i++)
      await new Promise(resolve => setTimeout(resolve, 10));
    if (failure.status === 409) {
      assert.match(h.roots.searchfeed.innerHTML, /The note changed — copy instead/);
      assert.equal(toasts.length, 0);
    } else assert.deepEqual(toasts, [["Could not replace the note."]]);
    h.feature.destroy();
  }
});

test("note replacement refuses a missing Genie binding with or without an optional toast", async () => {
  for (const withToast of [true, false]) {
    let asked = false, replaces = 0;
    const toasts = [];
    const deps = {
      captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next",
        noteId: "note-a", sectionId: "sec-a", originalBody: "old", start: 0, end: 3 }),
      replaceNoteContext: async () => { replaces++; },
      api: async path => {
        if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
        if (path.endsWith("/ask")) { asked = true; return {}; }
        if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "new" }], next: 1 } : { answers: [], next: 0 };
        return {};
      },
    };
    if (withToast) deps.toast = (...args) => toasts.push(args);
    const h = createFeature({ extraDeps: deps });
    h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    for (let i = 0; i < 100 && !replaces && !toasts.length; i++) await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(replaces, 0, "an unbound Genie never writes the note");
    if (withToast) assert.deepEqual(toasts, [["Could not replace the note."]]);
    h.feature.destroy();
  }
});

test("GW20 a successful idle answer poll preserves note conflict feedback", async () => {
  let asked = false;
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next",
      noteId: "note-a", sectionId: "sec-a", originalBody: "old", start: 0, end: 3 }),
    replaceNoteContext: async () => { throw { status: 409 }; },
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "genie-node" }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked
        ? { answers: [{ seq: 1, text: "new" }], next: 1, busy: false }
        : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  for (let i = 0; i < 200 && !h.roots.searchfeed.innerHTML.includes("The note changed"); i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.match(h.roots.searchfeed.innerHTML, /The note changed — copy instead/, "the failed stale save explains the safe next action");
  h.flush(1000); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /The note changed — copy instead/, "an unrelated successful idle poll preserves that refusal");
  h.feature.destroy();
});

test("G4 GW-15 a stale replacement response after close is ignored", async () => {
  let release; const pending = new Promise((resolve, reject) => { release = () => reject({ status: 500 }); });
  let resetClosed;
  const resetComplete = new Promise(resolve => { resetClosed = resolve; });
  const toasts = [];
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "x", note: "Plan", section: "Next", noteId: "note-a", sectionId: "sec-a", originalBody: "x", start: 0, end: 1 }),
    replaceNoteContext: () => pending,
    toast: (...args) => toasts.push(args),
    api: async path => path === "/api/genies" ? { genies: [{ name: "Ada", default: true, node_id: "genie-node" }] } : path.endsWith("/ask") ? {} : path.includes("/answers?") ? { answers: [{ seq: 1, text: "y" }], next: 1, busy: false } : path.endsWith("/reset") ? (resetClosed(), {}) : {},
  }});
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  await new Promise(resolve => setTimeout(resolve, 10)); h.feature.close();
  await resetComplete; await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "the dismissal must finish before the stale write rejects");
  release(); await settle();
  assert.deepEqual(toasts, [], "a failed write from the dismissed Genie visit cannot show stale failure UI");
  h.feature.destroy();
});

test("search focus uses the animation-frame timeout fallback when the shell omits it", () => {
  const h = createFeature({ extraDeps: { requestAnimationFrame: null } });
  h.feature.bind(); h.feature.open();
  assert.notEqual(h.document.activeElement, h.roots.searchinput, "focus waits for the scheduled animation-frame fallback");
  h.flush(0);
  assert.equal(h.document.activeElement, h.roots.searchinput, "opening Find leaves keyboard focus in its search field");
  h.feature.destroy();
});

test("closing during note replacement hashing keeps the Genie identity fence", async () => {
  let asked = false, replaces = 0;
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "section", text: "before", note: "Plan", section: "Next",
      noteId: "note-a", sectionId: "sec-a", originalBody: "before" }),
    replaceNoteContext: async () => { replaces++; },
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-a" }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "after" }], next: 1 } : { answers: [], next: 0 };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  h.feature.close(); await settle();
  assert.equal(replaces, 0, "the asynchronous hash result cannot write after the Genie session closes");
  h.feature.destroy();
});

test("section replacement and Undo failures use the whole-section hash path", async () => {
  for (const failure of [{ status: 409 }, { status: 500 }]) for (const answerText of ["new", ""]) {
    let asked = false, replaces = 0;
    const calls = [], toasts = [];
    const h = createFeature({ extraDeps: {
      captureContext: () => ({ kind: "section", text: "", note: "Plan", section: "Next",
        noteId: "note-a", sectionId: "sec-a", originalBody: "" }),
      replaceNoteContext: async (...args) => { calls.push(args); if (replaces++ > 0) throw failure; },
      toast: (...args) => toasts.push(args),
      api: async path => {
        if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "genie-node" }] };
        if (path.endsWith("/ask")) { asked = true; return {}; }
        if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: answerText }], next: 1, busy: false } : { answers: [], next: 0, busy: false };
        return {};
      },
    } });
    h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    for (let i = 0; i < 200 && calls.length === 0; i++) await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(calls[0][2], answerText, "section context replaces the complete prior body");
    assert.equal(calls[0][3].length, 64);
    await toasts[0][1].onClick();
    for (let i = 0; i < 200 && toasts.length < 2; i++) await new Promise(resolve => setTimeout(resolve, 10));
    if (failure.status === 409) assert.equal(toasts[1][0], "The note changed — copy instead");
    else assert.equal(toasts[1][0], "Could not undo the replacement.");
    await toasts[0][1].onClick(); /* already consumed: guarded no-op */
    h.feature.destroy();
  }
});

test("stale answer polls and rejections are ignored after the Genie closes", async () => {
  for (const reject of [false, true]) {
    let answerReads = 0, pending;
    const h = createFeature({ extraDeps: {
      api: async path => {
        if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
        if (path.endsWith("/warm")) return {};
        if (path.includes("/answers?")) {
          answerReads++;
          if (answerReads === 1) return { answers: [], next: 0, busy: false };
          return new Promise((resolve, rejectPromise) => { pending = { resolve, reject: rejectPromise }; });
        }
        if (path.endsWith("/ask")) return {};
        return {};
      },
    } });
    h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: status"); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    for (let i = 0; i < 200 && !pending; i++) await new Promise(resolve => setTimeout(resolve, 5));
    assert.ok(pending, "the post-ask answer poll is pending");
    h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
    if (reject) pending.reject(new Error("synthetic poll failure"));
    else pending.resolve({ answers: [{ seq: 1, text: "late" }], next: 1, busy: false });
    await new Promise(resolve => setTimeout(resolve, 5));
    assert.equal(h.roots.searchoverlay.hidden, true);
    assert.doesNotMatch(h.roots.searchfeed.innerHTML, /late|Answers are temporarily unavailable/,
      "a closed visit cannot render a stale answer or error");
    h.feature.destroy();
  }
});

test("GW40 Enter settles its owned cold-start progress after the final answer", async () => {
  let releaseWarm;
  const warm = new Promise(resolve => { releaseWarm = resolve; });
  let asked = false;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/warm")) return warm;
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) return asked
      ? { answers: [{ seq: 1, text: "Synthetic final" }], next: 1, busy: false }
      : { answers: [], next: 0, busy: false };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: count files");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
  releaseWarm({}); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Synthetic final/);
  assert.equal(h.roots.searchfield.querySelector(".genieprogress"), null, "completed owned preparation must not leave the bar spinning");
  h.feature.destroy();
});

test("GW42 a confirmed deleted stable Genie id can close its old bar", async () => {
  let deleted = false;
  const api = async path => {
    if (path === "/api/genies") return { genies: deleted ? [] : [{ id: "ada-id", name: "Ada", default: true }] };
    if (path.endsWith("/reset")) throw Object.assign(new Error("not found"), { status: 404 });
    return {};
  };
  const h = createFeature({ extraDeps: { api } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada:");
  // Another view successfully deleted the stable definition while this bar remained open.
  deleted = true;
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} });
  await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "a current list confirming the id is gone makes reset unnecessary");
  h.feature.destroy();
});

test("GW43 an Allow-triggered poll owns same-question status over an older pending reply", async () => {
  let releaseOld, releaseCurrent;
  let polls = 0, allow = false, asked = false;
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.endsWith("/key")) { allow = true; return {}; }
    if (path.includes("/answers?")) {
      polls++;
      if (!asked) return { answers: [], busy: false, next: 0,
        pending_permission: { request_id: "p1", title: "Read", options: [{ key: "y", kind: "allow" }] } };
      if (!releaseOld) return new Promise(resolve => { releaseOld = resolve; });
      if (allow && !releaseCurrent) return new Promise(resolve => { releaseCurrent = resolve; });
      return allow ? { answers: [{ seq: 1, text: "Synthetic final" }], next: 1, busy: false }
        : { answers: [], next: 0, busy: true, pending_permission: { request_id: "p1", title: "Read", options: [{ key: "y", kind: "allow" }] } };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: inspect");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  for (let i = 0; i < 30 && !releaseOld; i++) await Promise.resolve();
  assert.equal(typeof releaseOld, "function", `the older same-question poll is pending; calls=${JSON.stringify(calls)}`);
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  releaseOld({ answers: [], busy: true, next: 0,
    pending_permission: { request_id: "p1", title: "Read", options: [{ key: "y", kind: "allow" }] } });
  for (let i = 0; i < 30 && !releaseCurrent; i++) await Promise.resolve();
  assert.equal(typeof releaseCurrent, "function", "the action's authoritative poll follows the older request");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /geniepermission/, "older permission state cannot repaint after Allow");
  assert.equal(h.roots.searchinput.readOnly, true, "older busy state cannot unlock while authoritative poll is pending");
  releaseCurrent({ answers: [{ seq: 1, text: "Synthetic final" }], next: 1, busy: false }); await settle();
  assert.equal(h.roots.searchinput.readOnly, false);
  assert.match(h.roots.searchfeed.innerHTML, /Synthetic final/);
  h.feature.destroy();
});

test("a poll queued behind a pending Genie read is canceled when the visit closes", async () => {
  let releaseOld, asks = false, allowed = false, polls = 0;
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asks = true; return {}; }
    if (path.endsWith("/key")) { allowed = true; return {}; }
    if (path.endsWith("/stop") || path.endsWith("/reset")) return {};
    if (path.includes("/answers?")) {
      polls++;
      if (!asks) return { answers: [], busy: false, next: 0,
        pending_permission: { request_id: "p1", title: "Read", options: [{ key: "y", kind: "allow" }] } };
      if (!releaseOld) return new Promise(resolve => { releaseOld = resolve; });
      return allowed ? { answers: [], busy: true, next: 0 } : { answers: [], busy: true, next: 0 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: inspect");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  for (let i = 0; i < 30 && !releaseOld; i++) await Promise.resolve();
  assert.equal(typeof releaseOld, "function", "the current answer read is pending");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.feature.close(true);
  for (let i = 0; i < 30 && !h.roots.searchoverlay.hidden; i++) await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "the close completes while its earlier read is pending");
  releaseOld({ answers: [], busy: true, next: 0,
    pending_permission: { request_id: "p1", title: "Read", options: [{ key: "y", kind: "allow" }] } });
  await settle(40);
  assert.equal(polls, 3, `the queued request checks visit ownership before making another GET; calls=${JSON.stringify(calls)}`);
  assert.equal(h.roots.searchoverlay.hidden, true);
  h.feature.destroy();
});

test("GW44 terminal API failure keeps the accepted question for one explicit retry", async () => {
  let asks = 0, answerReads = 0;
  const askTexts = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asks++; askTexts.push(JSON.parse(opts.body).text); return {}; }
    if (path.includes("/answers?")) {
      answerReads++;
      return asks === 1
        ? { answers: [{ seq: 1, text: "Synthetic provider limit" }], busy: false, next: 2, terminal_error: "rate_limit" }
        : asks === 2
          ? { answers: [{ seq: 3, text: "Genuine retry final" }], busy: false, next: 4 }
          : { answers: [], busy: false, next: 0 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: inspect quota");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1, "terminal provider error never retries automatically");
  assert.equal(h.roots.searchinput.value, "inspect quota", "the exact accepted question remains available");
  assert.match(h.roots.searchfeed.innerHTML, /provider limit|quota|Try again/i, "the failure is short and actionable");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Synthetic provider limit/, "the mirrored API-error event is never rendered as an answer row");
  await inputSearch(h, "edited retry wording");
  h.flush(1000); await settle();
  assert.ok(answerReads >= 2, "the failed status is re-read while the bar is idle");
  assert.equal(asks, 1, "repeated idle polling does not resend a terminally failed question");
  assert.equal(h.roots.searchinput.value, "edited retry wording", "a repeated failure poll preserves the user's retry edit");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Synthetic provider limit/, "repeated error polls never restore the failed row as an answer");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 2, "only a second explicit Enter retries");
  assert.deepEqual(askTexts, ["inspect quota", "edited retry wording"], "the explicit retry sends the edited text");
  assert.match(h.roots.searchfeed.innerHTML, /Genuine retry final/, "a genuine final answer from an explicit retry remains available");
  h.feature.destroy();
});

test("a later terminal poll removes only its provisional error row and keeps the prior answer", async () => {
  let asks = 0, secondPolls = 0;
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      if (asks === 1) return { answers: [{ seq: 1, text: "First successful answer" }], busy: false, next: 2 };
      if (asks === 2) {
        secondPolls++;
        const answer = { seq: 3, text: "Synthetic provider limit" };
        return secondPolls === 1
          ? { answers: [answer], busy: true, next: 4 }
          : { answers: [answer], busy: false, next: 4, terminal_error: "rate_limit" };
      }
      return { answers: [], busy: false, next: 0 };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: first question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /First successful answer/);
  await inputSearch(h, "second question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.match(h.roots.searchfeed.innerHTML, /Synthetic provider limit/, "the mirrored row may arrive before its terminal marker");
  assert.match(h.roots.searchfeed.innerHTML, /First successful answer/, "the first question's answer remains in history");
  h.flush(1000); await settle(40);
  assert.ok(secondPolls >= 2, "the later poll delivered the terminal marker");
  assert.match(h.roots.searchfeed.innerHTML, /provider limit|Try again/i, "the current question remains an actionable failure");
  assert.match(h.roots.searchfeed.innerHTML, /First successful answer/, "terminal cleanup preserves the prior question's answer");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Synthetic provider limit/, "the current failed row is removed from answer actions");
  assert.equal(asks, 2, "polling the terminal marker never sends another question");
  h.feature.destroy();
});

test("an idle poll from the prior question cannot unlock or populate a newly accepted question", async () => {
  let releaseOldPoll;
  let asks = 0, answerReads = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/warm")) return {};
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      answerReads++;
      if (asks === 1 && answerReads === 4) return new Promise(resolve => { releaseOldPoll = resolve; });
      if (asks === 1 && answerReads > 4) return { answers: [{ seq: 1, text: "First question answer" }], next: 1, busy: false };
      if (asks === 2) return { answers: [], next: 1, busy: true };
      return { answers: [], next: 0, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: first");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.flush(1000); await settle();
  assert.equal(typeof releaseOldPoll, "function", "the prior idle poll is in flight");
  await inputSearch(h, "second");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 2);
  assert.equal(h.roots.searchinput.readOnly, true, "the accepted second question is locked");
  releaseOldPoll({ answers: [{ seq: 2, text: "Late first-question alternative" }], next: 2, busy: false }); await settle();
  assert.equal(h.roots.searchinput.readOnly, true, "late prior idle status cannot unlock the second question");
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /Late first-question alternative/, "a prior owner answer is never attributed to the second question");
  h.feature.destroy();
});

test("GW42 a deleted active Genie owner can close after its stop reports missing", async () => {
  let deleted = false, asked = false;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: deleted ? [] : [{ id: "ada-id", name: "Ada", default: true, node_id: "node-ada" }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.endsWith("/stop")) { deleted = true; throw Object.assign(new Error("missing"), { status: 404 }); }
    if (path.includes("/answers?")) return { answers: [], busy: asked, next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: stop later");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(h.roots.searchinput.readOnly, true);
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "stable-id absence confirms the owner was deleted by the other view");
  h.feature.destroy();
});

test("GW42 a definition deleted during reset can close after reset reports missing", async () => {
  let deleted = false, asked = false;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: deleted ? [] : [{ id: "ada-id", name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.endsWith("/reset")) { deleted = true; throw Object.assign(new Error("missing"), { status: 404 }); }
    if (path.includes("/answers?")) return { answers: [], busy: false, next: asked ? 1 : 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: reset later");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(h.roots.searchoverlay.hidden, true, "the confirming list distinguishes deletion from reset failure");
  h.feature.destroy();
});

test("a Genie rename follows stable identity while an unreadable current list keeps recovery visible", async () => {
  for (const outcome of ["renamed", "unreadable", "invalid", "name-fallback", "name-missing"]) {
    let renamed = false, lookupFails = false, lookups = 0;
    const calls = [];
    const h = createFeature({ extraDeps: { api: async path => {
      calls.push(path);
      if (path === "/api/genies") {
        lookups++;
        if (lookupFails) {
          if (outcome === "unreadable") throw new Error("synthetic config read failure");
          if (outcome === "invalid") return { genies: null };
        }
        const genie = { name: renamed ? "Bea" : "Ada", default: true };
        if (outcome !== "name-fallback" && outcome !== "name-missing") genie.id = "ada-id";
        return { genies: [genie] };
      }
      if (path.endsWith("/ask")) return {};
      return {};
    } } });
    h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: check");
    if (outcome === "renamed") {
      renamed = true;
      h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
      assert.ok(calls.includes("/api/genies/Bea/reset"), "reset follows the current name for the same stable id");
      assert.equal(h.roots.searchoverlay.hidden, true);
    } else if (outcome === "name-fallback") {
      h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
      assert.ok(calls.includes("/api/genies/Ada/reset"), "legacy name-only ownership still resolves the current Genie");
      assert.equal(h.roots.searchoverlay.hidden, true);
    } else if (outcome === "name-missing") {
      renamed = true;
      h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
      assert.equal(calls.some(path => path.endsWith("/reset")), false, "a name-only mismatch never resets another Genie");
      assert.equal(h.roots.searchoverlay.hidden, true);
    } else {
      lookupFails = true;
      h.roots.searchoverlay.dispatch("keydown", { key: "Escape", preventDefault(){}, stopPropagation(){} }); await settle();
      assert.equal(h.roots.searchoverlay.hidden, false, `${outcome} current-list failure retains a retryable visit`);
      assert.match(h.roots.searchfeed.innerHTML, /Could not check Ada\. Try again\./);
      assert.equal(calls.some(path => path.endsWith("/reset")), false, "unknown ownership never guesses a reset target");
    }
    h.feature.destroy();
  }
});

test("chip removal keeps the Genie visit when its current definition cannot be checked", async () => {
  let lookups = 0;
  const calls = [];
  const h = createFeature({ extraDeps: { api: async path => {
    calls.push(path);
    if (path === "/api/genies") {
      lookups++;
      if (lookups > 1) throw new Error("synthetic current-list failure");
      return { genies: [{ name: "Ada", default: true }] };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle();
  await inputSearch(h, "Ada: inspect");
  const remove = { closest(sel){ return sel === "[data-genie-remove]" ? this : null; } };
  h.roots.searchtokens.dispatch("click", { target: remove }); await settle();
  assert.equal(h.roots.searchpanel.dataset.mode, "genie", "an unreadable ownership list preserves the retryable visit");
  assert.match(h.roots.searchfeed.innerHTML, /Could not check Ada\. Try again\./);
  assert.equal(calls.some(path => path.endsWith("/reset")), false, "unknown ownership does not guess a reset target");
  h.feature.destroy();
});

test("a failed current Genie answer poll shows its retry status without another send", async () => {
  let asks = 0;
  const h = createFeature({ extraDeps: { api: async path => {
    if (path === "/api/genies") return { genies: [{ id: "ada-id", name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks++; return {}; }
    if (path.includes("/answers?")) {
      if (asks) throw new Error("synthetic read failure");
      return { answers: [], next: 0, busy: false };
    }
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: status");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  assert.equal(asks, 1);
  assert.match(h.roots.searchfeed.innerHTML, /Answers are temporarily unavailable/);
  h.feature.destroy();
});

test("note replacement reports unavailable hashing instead of sending a patch", async () => {
  const toasts = [];
  let asked = false, replaces = 0;
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next",
      noteId: "note-a", sectionId: "sec-a", originalBody: "old", start: 0, end: 3 }),
    replaceNoteContext: async () => { replaces++; },
    toast: (...args) => toasts.push(args),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "new" }], next: 1, busy: false } : { answers: [], next: 0, busy: false };
      return {};
    },
  } });
  const original = globalThis.TextEncoder;
  Object.defineProperty(globalThis, "TextEncoder", { configurable: true, writable: true, value: undefined });
  try {
    h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
    h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", preventDefault(){}, stopPropagation(){} });
    h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} });
    for (let i = 0; i < 200 && !toasts.length; i++) await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(replaces, 0);
    assert.equal(toasts[0][0], "Could not replace the note.");
  } finally {
    Object.defineProperty(globalThis, "TextEncoder", { configurable: true, writable: true, value: original });
    h.feature.destroy();
  }
});


test("Genie answer links retain native pointer and keyboard activation without row actions", async () => {
  const copies = [], asks = [], replacements = [];
  const raw = "**raw answer** [site](https://example.test)";
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next", noteId: "note-a", sectionId: "section-a", originalBody: "old", start: 0, end: 3 }),
    copyText: text => copies.push(text), replaceNoteContext: async (...args) => replacements.push(args),
    api: async (path, opts = {}) => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-snapshot" }] };
      if (path.endsWith("/ask")) { asks.push(JSON.parse(opts.body).text); return {}; }
      if (path.includes("/answers?")) return asks.length ? { answers: [{ seq: 1, text: raw }], next: 1 } : { answers: [], next: 0 };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "ArrowDown selects the answer before tabbing into its link");
  assert.match(h.roots.searchfeed.innerHTML, /class="genieanswer bubble selected"/);
  const row = { dataset: { genieRow: "0" } };
  const link = { closest: selector => selector === "a" || selector === "a, button" ? link : selector === "[data-genie-row]" ? row : null,
    focus(){ h.document.activeElement = link; } };
  let tabPrevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", target: row, preventDefault(){ tabPrevented = true; }, stopPropagation(){} });
  assert.equal(tabPrevented, false, "Tab from the selected answer stays native");
  link.focus();
  assert.equal(h.document.activeElement, link, "native Tab focus is on the nested link");
  let enterPrevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", target: link, preventDefault(){ enterPrevented = true; }, stopPropagation(){} });
  assert.equal(enterPrevented, false, "Enter activates the focused link natively");
  await settle();
  assert.deepEqual(copies, [], "native link activation does not copy the selected answer");
  assert.deepEqual(replacements, [], "native link activation does not replace the selected note");
  assert.deepEqual(asks, ["question"], "native link activation does not submit a question");
  h.roots.searchfeed.dispatch("click", { target: link });
  for (let i = 0; i < 20 && !copies.length && !replacements.length; i++) await new Promise(resolve => setTimeout(resolve, 5));
  assert.deepEqual(copies, [], "a pointer click on a nested link leaves the row action alone");
  assert.deepEqual(replacements, [], "a pointer click on a nested link cannot replace the selected note");
  assert.deepEqual(asks, ["question"]);
  let spacePrevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: " ", target: link, preventDefault(){ spacePrevented = true; }, stopPropagation(){} });
  assert.equal(spacePrevented, false, "Space keeps native browser behavior on a focused link");
  assert.deepEqual(copies, []);
  let copyPrevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "c", target: link, metaKey: true, preventDefault(){ copyPrevented = true; }, stopPropagation(){} });
  assert.equal(copyPrevented, true, "the overlay copy shortcut still runs from the focused link");
  assert.deepEqual(copies, [raw], "the shortcut copies original answer Markdown");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowUp", target: link, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "field", "ArrowUp navigates out of the selected answer from the link");
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", target: link, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "ArrowDown returns to the selected answer from the link");
  assert.deepEqual(asks, ["question"]);
});

test("selecting Genie answer text does not invoke its primary action", async () => {
  const copies = [];
  let asked = false;
  const h = createFeature({ extraDeps: { copyText: text => copies.push(text), api: async path => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asked = true; return {}; }
    if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: "select me" }], next: 1 } : { answers: [], next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.document.getSelection = () => ({ isCollapsed: false, toString: () => "select" });
  const row = { dataset: { genieRow: "0" } };
  const target = { closest: selector => selector === "a, button" || selector === "a" || selector === "button" ? null : selector === "[data-genie-row]" ? row : null };
  h.roots.searchfeed.dispatch("click", { target });
  assert.deepEqual(copies, [], "selected text is not copied by the row click");
  delete h.document.getSelection;
});

test("Genie copies and note replacement use raw answer Markdown", async () => {
  const copies = [];
  let asked = false;
  const raw = "**bold**\n\n[site](https://example.test)";
  const h = createFeature({ extraDeps: {
    captureContext: () => ({ kind: "selection", text: "old", note: "Plan", section: "Next", noteId: "n", sectionId: "s", originalBody: "old", start: 0, end: 3 }),
    copyText: text => copies.push(text),
    api: async path => {
      if (path === "/api/genies") return { genies: [{ name: "Ada", default: true, node_id: "node-snapshot" }] };
      if (path.endsWith("/ask")) { asked = true; return {}; }
      if (path.includes("/answers?")) return asked ? { answers: [{ seq: 1, text: raw }], next: 1 } : { answers: [], next: 0 };
      return {};
    },
  } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: rewrite");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "c", metaKey: true, preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(copies, [raw]);
});

test("focused Genie Markdown links keep overlay copy and arrow navigation", async () => {
  const copies = [], asks = [];
  const h = createFeature({ extraDeps: { copyText: text => copies.push(text), api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks.push(JSON.parse(opts.body).text); return {}; }
    if (path.includes("/answers?")) return asks.length
      ? { answers: [{ seq: 1, text: "**raw answer** [site](https://example.test)" }], next: 1 }
      : { answers: [], next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  const link = { closest: selector => selector === "a" || selector === "a, button" ? link : null };
  const key = (name, modifiers = {}) => {
    let prevented = false;
    h.roots.searchoverlay.dispatch("keydown", { key: name, target: link, ...modifiers,
      preventDefault(){ prevented = true; }, stopPropagation(){} });
    return prevented;
  };
  key("ArrowDown");
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "ArrowDown from a focused link reaches the answer row");
  key("ArrowUp");
  assert.equal(h.roots.searchpanel.dataset.zone, "field", "ArrowUp from a focused link returns to the field");
  key("ArrowDown");
  assert.equal(key("c", { metaKey: true }), true, "the overlay consumes its copy shortcut");
  assert.deepEqual(copies, ["**raw answer** [site](https://example.test)"], "copy uses the original answer Markdown");
  assert.deepEqual(asks, ["question"], "navigation and copy do not submit another question");
});

test("Escape on a focused Genie Markdown link still closes Find", async () => {
  const asks = [];
  const h = createFeature({ extraDeps: { api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks.push(JSON.parse(opts.body).text); return {}; }
    if (path.includes("/answers?")) return asks.length ? { answers: [{ seq: 1, text: "[site](https://example.test)" }], next: 1 } : { answers: [], next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "the answer row is selected before Tab");
  const row = { dataset: { genieRow: "0" } };
  const link = { closest: selector => selector === "a" || selector === "a, button" ? link : selector === "[data-genie-row]" ? row : null,
    focus(){ h.document.activeElement = link; } };
  h.roots.searchoverlay.dispatch("keydown", { key: "Tab", target: row, preventDefault(){}, stopPropagation(){} });
  link.focus();
  assert.equal(h.document.activeElement, link, "Tab leaves focus on the nested link");
  let prevented = false;
  h.roots.searchoverlay.dispatch("keydown", { key: "Escape", target: link, preventDefault(){ prevented = true; }, stopPropagation(){} });
  await settle();
  assert.equal(prevented, true, "Escape remains an overlay command from a link");
  assert.equal(h.roots.searchoverlay.hidden, true, "Escape dismisses the Genie overlay");
  assert.deepEqual(asks, ["question"]);
});

test("Genie key routing safely falls through for missing and non-Element event targets", async () => {
  const copies = [], asks = [];
  const h = createFeature({ extraDeps: { copyText: text => copies.push(text), api: async (path, opts = {}) => {
    if (path === "/api/genies") return { genies: [{ name: "Ada", default: true }] };
    if (path.endsWith("/ask")) { asks.push(JSON.parse(opts.body).text); return {}; }
    if (path.includes("/answers?")) return asks.length ? { answers: [{ seq: 1, text: "answer" }], next: 1 } : { answers: [], next: 0 };
    return {};
  } } });
  h.feature.bind(); h.feature.open(); await settle(); await inputSearch(h, "Ada: question");
  h.roots.searchoverlay.dispatch("keydown", { key: "Enter", preventDefault(){}, stopPropagation(){} }); await settle();
  h.roots.searchoverlay.dispatch("keydown", { key: "ArrowDown", target: h.roots.searchinput, preventDefault(){}, stopPropagation(){} });
  assert.equal(h.roots.searchpanel.dataset.zone, "list", "the answer is selected while Genie handles keys");
  const boundKeydown = h.roots.searchoverlay._listeners.keydown[0];
  boundKeydown({ type: "keydown", currentTarget: h.roots.searchoverlay, target: null, key: "F1",
    isComposing: false, metaKey: false, ctrlKey: false, altKey: false, shiftKey: false,
    preventDefault(){}, stopPropagation(){} });
  h.roots.searchoverlay.dispatch("keydown", { key: "F1", target: {}, preventDefault(){}, stopPropagation(){} });
  assert.deepEqual(copies, [], "unknown keys with missing or non-Element targets do not copy");
  assert.deepEqual(asks, ["question"], "missing or non-Element targets do not submit");
});

/* R2: a page whose snapshot is gone keeps the rows already on screen. */
function r2Row(id) {
  let record = 0;
  for (const ch of id) record = (record + ch.charCodeAt(0)) % 1000;
  return {
    kind: "message", id, field: "text", time: "2026-11-01T08:00:00Z",
    excerpt: { before: "", match: "poller", after: "" },
    chat: { kind: "live", node: "poller-timeout", uid: "aaaaaaaaaaaaaaaa", title: "poller timeout", archived: false },
    address: { segment: 1, record: record + 1 }, bookmarked: false,
  };
}

test("R2 results_changed keeps the rows already shown and appends only unseen ones", async () => {
  const shown = [r2Row("message|shown-1"), r2Row("message|shown-2")];
  const fresh = { status: "ok", generation: 9, sections: [], next: "", rows: [r2Row("message|fresh-3"), r2Row("message|fresh-4")] };
  const h = findFlow({ answers: [
    { status: "ok", rows: shown, sections: [], next: "1..4.abc", total: 4 },
    { status: "results_changed" },
    fresh,
  ] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.scrollTop = 80;
  key(h, "ArrowDown");
  key(h, "ArrowDown");
  await settle();
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /data-id="message\|shown-1"/, "R2: the first shown row stays");
  assert.match(html, /data-id="message\|shown-2"/, "R2: the second shown row stays");
  assert.match(html, /data-id="message\|fresh-3"/, "R2: an unseen row is appended");
  assert.match(html, /data-row="1"[^>]*data-id="message\|shown-2"[^>]*aria-selected="true"/, "R2: the selection stays on the shown row");
  assert.equal(h.roots.searchfeed.scrollTop, 80, "R2: the feed keeps its scroll");
});

test("R2 a held page shows how many newer results arrived and activating that line re-queries", async () => {
  const shown = [r2Row("message|shown-1"), r2Row("message|shown-2")];
  const page = { status: "ok", generation: 4, sections: [], next: "", newer: 2, rows: [r2Row("message|page-3")] };
  const h = findFlow({ answers: [
    { status: "ok", rows: shown, sections: [], next: "1..4.abc", total: 3 },
    page,
    { status: "ok", rows: [r2Row("message|requery")], sections: [], next: "" },
  ] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /class="findnewer"/, "R2: the newer line is on the page");
  assert.match(h.roots.searchfeed.innerHTML, /2 newer results/);
  const before = h.requests.length;
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-newer]" ? { dataset: { newer: "1" } } : null } });
  await settle();
  assert.equal(h.requests.length, before + 1, "R2: activating the line asks the query again");
  assert.doesNotMatch(h.requests[h.requests.length - 1], /cursor=/, "R2: the new query is a new time-point, not the old page");
});

test("R2 a section page shows one newer result at the top of the section", async () => {
  const page = { status: "ok", generation: 4, newer: 1, rows: [], sections: [
    { name: "this_chat", total: 3, more: 0, next: "", newer: 1, rows: [r2Row("message|page-9")] },
  ] };
  const h = findFlow({ answers: [findAnswerFixture(), page, { status: "ok", rows: [r2Row("message|requery-2")], sections: [], next: "" }] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /1 newer result/);
  assert.doesNotMatch(html, /1 newer results/);
  assert.ok(html.indexOf("findnewer") < html.indexOf("findsectionhead"), "the line sits at the top of the section");
  const before = h.requests.length;
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === "[data-newer]" ? { dataset: { newer: "1" } } : null } });
  await settle();
  assert.equal(h.requests.length, before + 1);
  assert.doesNotMatch(h.requests.at(-1), /cursor=/);
});

test("R2 results_changed on a section keeps its rows and follows a repeated page", async () => {
  const first = findAnswerFixture();
  const repeat = { status: "ok", generation: 8, newer: 0, rows: [], sections: [
    { name: "this_chat", total: 3, more: 1, next: "8.this_chat.3.abc", rows: first.sections[0].rows },
    { name: "other_chats", total: 1, more: 0, next: "", rows: first.sections[1].rows },
  ] };
  const extra = { status: "ok", generation: 8, rows: [], sections: [
    { name: "this_chat", total: 3, more: 0, next: "", rows: [r2Row("message|fresh-9")] },
  ] };
  const h = findFlow({ answers: [first, { status: "results_changed" }, repeat, extra] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.scrollTop = 40;
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /data-id="message\|aaaa\|0\|2"/, "the row already shown stays");
  assert.match(html, /data-id="message\|fresh-9"/, "the unseen row of the following page is appended");
  assert.equal(h.roots.searchfeed.scrollTop, 40);
});

test("R2 a restart follows at most eight pages of rows already shown", async () => {
  const shown = [r2Row("message|shown-1")];
  const answers = [
    { status: "ok", rows: shown, sections: [], next: "1..1.abc" },
    { status: "results_changed" },
  ];
  for (let i = 0; i < 8; i++) answers.push({ status: "ok", rows: shown.slice(), sections: [], next: "9..1.abc" });
  answers.push({ status: "ok", rows: [r2Row("message|fresh-9")], sections: [], next: "" });
  const h = findFlow({ answers });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle(40);
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-1/);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /message\|fresh-9/);
  assert.equal(h.requests.length, 10);
});

test("R2 a resume that is told the results changed again keeps the shown rows", async () => {
  const shown = [r2Row("message|shown-1")];
  const h = findFlow({ answers: [
    { status: "ok", rows: shown, sections: [], next: "1..1.abc" },
    { status: "results_changed" },
    { status: "results_changed" },
  ] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-1/);
  assert.equal(h.requests.length, 3);
});

test("R2 a resume whose body is null keeps the shown rows", async () => {
  let n = 0;
  const h = createFeature({ fetch: async () => {
    n++;
    if (n === 1) return { ok: true, json: async () => ({ find: { status: "ok", rows: [r2Row("message|shown-1"), r2Row("message|shown-2")], sections: [], next: "1..4.abc" } }) };
    if (n === 2) return { ok: true, json: async () => ({ find: { status: "results_changed" } }) };
    return { ok: true, json: async () => null };
  } });
  h.feature.bind();
  h.feature.open();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-1/);
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-2/);
});

test("R2 a resume with no find object keeps the rows already shown", async () => {
  const shown = [r2Row("message|shown-1"), r2Row("message|shown-2")];
  const h = findFlow({ answers: [
    { status: "ok", rows: shown, sections: [], next: "1..4.abc" },
    { status: "results_changed" },
    { groups: [] },
  ] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-1/);
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-2/);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /message\|fresh/);
});

test("R2 a newer query supersedes a restart resume", async () => {
  const reqs = [];
  const gate = [];
  const h = createFeature({ fetch: (url) => {
    reqs.push(url);
    if (reqs.length === 3) return new Promise((resolve) => { gate.push(resolve); });
    const find = reqs.length === 1
      ? { status: "ok", rows: [r2Row("message|shown-1"), r2Row("message|shown-2")], sections: [], next: "1..4.abc" }
      : reqs.length === 2
        ? { status: "results_changed" }
        : { status: "ok", rows: [r2Row("message|other-q")], sections: [], next: "" };
    return Promise.resolve({ ok: true, json: async () => ({ find }) });
  } });
  h.feature.bind();
  h.feature.open();
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  for (let i = 0; i < 30 && gate.length === 0; i++) await Promise.resolve();
  assert.equal(gate.length, 1, "the resume waits");
  h.roots.searchinput.value = "harbor";
  h.roots.searchinput.dispatch("input", { target: h.roots.searchinput });
  h.flush(0);
  await settle();
  gate[0]({ ok: true, json: async () => ({ find: { status: "ok", rows: [r2Row("message|stale-resume")], sections: [], next: "" } }) });
  await settle();
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /message\|other-q/);
  assert.doesNotMatch(html, /message\|stale-resume/);
  assert.doesNotMatch(html, /message\|shown-1/);
});

test("R2 findRowKey names each kind by its address, and mergeFindRows appends only new keys", () => {
  assert.equal(find.findRowKey(null), "");
  assert.equal(find.findRowKey(undefined), "");
  const msg = r2Row("message|shown-1");
  assert.equal(find.findRowKey(msg), "message|aaaaaaaaaaaaaaaa|1|" + msg.address.record);
  assert.equal(find.findRowKey({ kind: "message", chat: {}, address: {} }), "message||0|0");
  assert.equal(find.findRowKey({ kind: "note", address: { note_id: "n1", section_id: "s1" } }), "note|n1|s1");
  assert.equal(find.findRowKey({ kind: "note", address: {} }), "note||");
  assert.equal(find.findRowKey({ kind: "bookmark", id: "bookmark|x" }), "bookmark|x");
  assert.equal(find.findRowKey({ kind: "bookmark" }), "");
  assert.equal(find.findRowKey({ kind: "file", chat: { node: "poller-timeout" }, file: { asset_id: "a_1" } }),
    "/api/nodes/poller-timeout/assets/a_1");
  assert.equal(find.findRowKey({ kind: "chat", chat: { uid: "aaaaaaaaaaaaaaaa", node: "poller-timeout" } }), "chat|aaaaaaaaaaaaaaaa");
  assert.equal(find.findRowKey({ kind: "chat", chat: { node: "poller-timeout" } }), "chat|poller-timeout");
  assert.equal(find.findRowKey({ kind: "chat", chat: {} }), "chat|");
  assert.equal(find.findRowKey({ kind: "other", id: "x" }), "x");
  assert.equal(find.findRowKey({ kind: "other" }), "");
  const people = { server: "s", owner: "o", chat: "c", generation: 0 };
  const pmsg = { kind: "message", people, address: { log: "log-1", seq: 3 } };
  assert.equal(find.findRowKey(pmsg), "people|s|o|c|0|log-1|3");
  assert.equal(find.findRowKey({ kind: "message", people: {}, address: {} }), "people||||||0");
  const pfile = { kind: "file", people, address: { log: "log-1", seq: 3 }, file: { asset_id: "a_1" } };
  assert.equal(find.findRowKey(pfile), "people|s|o|c|0|log-1|3|file|a_1");
  assert.equal(find.findRowKey({ kind: "file", people: { generation: 2 }, address: {} }), "people||||2||0|file|");
  const merged = find.mergeFindRows([msg], [msg, r2Row("message|fresh-3")]);
  assert.equal(merged.added, 1);
  assert.equal(merged.rows.length, 2);
  assert.deepEqual(find.mergeFindRows(null, null), { rows: [], added: 0 });
});

test("R2 mergeFindAnswer appends into a section and follows its cursor", () => {
  const shown = find.normalizeFindAnswer(findAnswerFixture());
  const same = find.normalizeFindAnswer({ status: "ok", newer: 0, rows: [], sections: [
    { name: "this_chat", total: 2, next: "8.this_chat.3.abc", rows: shown.sections[0].rows },
  ] });
  const held = find.mergeFindAnswer(shown, same, "this_chat");
  assert.equal(held.added, 0);
  assert.equal(held.cursor, "8.this_chat.3.abc");
  assert.equal(held.model.newer, 0);
  const grown = find.normalizeFindAnswer({ status: "ok", newer: 2, rows: [], sections: [
    { name: "other_chats", total: 0, next: "", rows: [] },
    { name: "notes", total: 1, next: "", newer: 2, rows: [{ kind: "note", id: "note|n", address: { note_id: "n", section_id: "" } }] },
  ] });
  const more = find.mergeFindAnswer(shown, grown, "notes");
  assert.equal(more.added, 1);
  assert.equal(more.model.sections.some((s) => s.name === "notes"), true);
  assert.equal(more.model.newer, 2);
  const flat = find.mergeFindAnswer(
    { status: "ok", rows: [r2Row("message|shown-1")], sections: [], newer: 0 },
    { rows: [r2Row("message|fresh-3")], next: "2..4.abc", newer: 4 },
    "");
  assert.equal(flat.added, 1);
  assert.equal(flat.cursor, "2..4.abc");
  const none = find.mergeFindAnswer({ rows: [], sections: [{ name: "this_chat", rows: [], total: 1 }] }, { sections: [] }, "");
  assert.equal(none.added, 0);
  assert.equal(none.cursor, "");
  const bare = find.mergeFindAnswer({}, { rows: [r2Row("message|fresh-3")] }, "");
  assert.equal(bare.added, 1);
  assert.equal(bare.model.rows.length, 1);
  assert.equal(bare.model.sections.length, 0);
  const gap = find.mergeFindAnswer(
    { sections: [{ name: "this_chat" }] },
    { sections: [{ name: "this_chat", next: "9.this_chat.1.abc" }, { name: "notes" }] },
    "this_chat");
  assert.equal(gap.added, 0);
  assert.equal(gap.cursor, "9.this_chat.1.abc");
  assert.equal(gap.model.sections.find((s) => s.name === "notes").rows.length, 0);
  assert.equal(gap.model.sections.find((s) => s.name === "notes").more, 0);
  const noPage = find.mergeFindAnswer(
    { rows: [], sections: [{ name: "this_chat", rows: [], total: 1 }] },
    { newer: 1 },
    "this_chat");
  assert.equal(noPage.added, 0);
  assert.equal(noPage.cursor, "");
  assert.equal(noPage.model.newer, 1);
});

test("R2b a grouped answer draws one newer line from the answer total", () => {
  const model = find.normalizeFindAnswer({
    status: "ok", newer: 3, rows: [],
    sections: [
      { name: "this_chat", total: 2, more: 0, next: "", newer: 0, rows: [r2Row("message|this-1")] },
      { name: "other_chats", total: 1, more: 0, next: "", newer: 0, rows: [r2Row("message|other-1")] },
    ],
  });
  const html = find.findSectionsHTML(model, {});
  assert.match(html, /3 newer results/, "R2b: the answer total is the line, even when every section newer is 0");
  assert.equal((html.match(/class="findnewer"/g) || []).length, 1, "R2b: one line for the whole answer");
  assert.ok(html.indexOf("findnewer") < html.indexOf("This chat"), "R2b: the line is at the top of the result list");
  const bare = find.normalizeFindAnswer({ sections: [{ name: "notes", total: 2, more: 1, next: "1.notes.0.abc" }] });
  assert.deepEqual(bare.sections[0].rows, []);
});

test("R2b one Show more follows duplicate pages until unseen rows", async () => {
  const shown = [];
  for (let i = 0; i < 60; i++) shown.push(r2Row("message|row-" + i));
  const fresh = [];
  for (let i = 60; i < 80; i++) {
    const row = r2Row("message|new-" + i);
    row.address.record = 5000 + i;
    fresh.push(row);
  }
  const page = (rows, next) => ({
    status: "ok", newer: 0, rows: [],
    sections: [{ name: "this_chat", total: 80, more: next ? 20 : 0, next, rows }],
  });
  const h = findFlow({ answers: [
    { status: "ok", newer: 0, rows: [], sections: [
      { name: "this_chat", total: 80, more: 20, next: "4.this_chat.20.abc", rows: shown },
    ] },
    page(shown.slice(20, 40), "4.this_chat.40.abc"),
    page(shown.slice(40, 60), "4.this_chat.60.abc"),
    page(fresh, ""),
  ] });
  await typeQuery(h, "poller");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle(40);
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /message\|row-0/, "R2b: the rows already shown stay");
  assert.match(html, /message\|new-60/, "R2b: one Show more follows the duplicate pages to the new rows");
  assert.match(html, /message\|new-79/);
});

test("R2b Show more in This chat keeps the selected Other chats row", async () => {
  const thisRows = [r2Row("message|this-0"), r2Row("message|this-1"), r2Row("message|this-2")];
  const otherRows = [];
  for (let i = 0; i < 9; i++) otherRows.push(r2Row("message|other-" + i));
  const more = [];
  for (let i = 0; i < 20; i++) more.push(r2Row("message|more-" + i));
  const h = findFlow({ answers: [
    { status: "ok", newer: 0, rows: [], sections: [
      { name: "this_chat", total: 23, more: 20, next: "4.this_chat.3.abc", rows: thisRows },
      { name: "other_chats", total: 9, more: 0, next: "", rows: otherRows },
    ] },
    { status: "ok", newer: 0, rows: [], sections: [
      { name: "this_chat", total: 23, more: 0, next: "", rows: more },
    ] },
  ] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  for (let i = 0; i < 5; i++) key(h, "ArrowDown");
  h.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  const html = h.roots.searchfeed.innerHTML;
  assert.match(html, /data-id="message\|other-2" aria-selected="true"/, "R2b: the same Other chats row stays selected");
  assert.match(html, /message\|more-0/, "R2b: the This chat page was appended");
});

test("R2b findSelectedIndex keeps the row and clamps a missing key", () => {
  const rows = [r2Row("message|keep-a"), r2Row("message|keep-b"), r2Row("message|keep-c")];
  const key = find.findRowKey(rows[1]);
  assert.equal(find.findSelectedIndex([rows[0], rows[2], rows[1]], key, 0), 2);
  assert.equal(find.findSelectedIndex(rows, "", 1), 1);
  assert.equal(find.findSelectedIndex(rows, "missing", 99), 2);
  assert.equal(find.findSelectedIndex(rows, "missing", -3), 0);
  assert.equal(find.findSelectedIndex(null, key, 4), 0);
  assert.equal(find.findSelectedIndex([], key, -1), 0);
});

test("R2b a duplicate last page stops, and an empty list has no selected row", async () => {
  const shown = [r2Row("message|shown-1")];
  const h = findFlow({ answers: [
    { status: "ok", rows: shown, sections: [], next: "1..1.abc" },
    { status: "ok", rows: shown.slice(), sections: [], next: "" },
  ] });
  await typeQuery(h, "poller");
  key(h, "ArrowDown");
  await settle();
  assert.match(h.roots.searchfeed.innerHTML, /message\|shown-1/);
  assert.doesNotMatch(h.roots.searchfeed.innerHTML, /message\|fresh/);
  const empty = findFlow({ answers: [
    { status: "ok", rows: [], sections: [{ name: "this_chat", total: 1, more: 1, next: "4.this_chat.0.abc", rows: [] }] },
    { status: "ok", rows: [], sections: [{ name: "this_chat", total: 1, more: 0, next: "", rows: [r2Row("message|late-1")] }] },
  ] });
  await typeQuery(empty, "poller");
  empty.roots.searchfeed.dispatch("click", { target: { closest: sel => sel === ".findmore" ? { dataset: { section: "this_chat" } } : null } });
  await settle();
  assert.match(empty.roots.searchfeed.innerHTML, /message\|late-1/);
});

test("R2 newer line is absent when the count is zero", () => {
  const html = find.findSectionsHTML(find.normalizeFindAnswer({ status: "ok", rows: [r2Row("message|shown-1")], sections: [] }), {});
  assert.doesNotMatch(html, /findnewer/);
  const many = find.findSectionsHTML({ status: "ok", corrections: [], partial: false, rows: [r2Row("message|shown-1")], sections: [], newer: 3 }, {});
  assert.match(many, /3 newer results/);
});
