/* Minimal Find DOM for the review-fixes slice. Not a test. */
import { esc } from "../js/format.js";
import { createSearchFeature } from "../js/search.js";

export function el(tag, props = {}){
  const listeners = {};
  let html = props.innerHTML || "";
  const node = {
    tagName: String(tag || "div").toUpperCase(),
    id: props.id || "",
    className: props.className || "",
    hidden: !!props.hidden,
    textContent: props.textContent || "",
    value: props.value || "",
    disabled: false,
    placeholder: props.placeholder || "",
    dataset: Object.assign({}, props.dataset || {}),
    attrs: {},
    style: {},
    children: [],
    parentNode: null,
    parentElement: null,
    isContentEditable: !!props.isContentEditable,
    selectionStart: props.selectionStart,
    selectionEnd: props.selectionEnd,
    setAttribute(k, v){ node.attrs[k] = String(v); if (k === "aria-label") node.ariaLabel = String(v); },
    getAttribute(k){ return node.attrs[k] ?? null; },
    removeAttribute(k){ delete node.attrs[k]; },
    setSelectionRange(a, b){ node.selectionStart = a; node.selectionEnd = b; },
    focus(opts){ node.focused = opts || true; documentRef.activeElement = node; },
    blur(){ node.focused = false; },
    contains(n){ return n === node || (node.children || []).some(c => c === n || (c.contains && c.contains(n))); },
    closest(sel){ return match(node, sel) ? node : (node.parentNode && node.parentNode.closest ? node.parentNode.closest(sel) : null); },
    querySelector(sel){
      for (const c of walk(node)) if (match(c, sel)) return c;
      return null;
    },
    querySelectorAll(sel){ return [...walk(node)].filter(c => match(c, sel)); },
    appendChild(child){
      child.parentNode = node; child.parentElement = node; node.children.push(child); return child;
    },
    remove(){
      const parent = node.parentNode;
      if (parent && parent.children) parent.children = parent.children.filter((child) => child !== node);
      node.parentNode = null;
      node.parentElement = null;
    },
    get classList(){
      return {
        add(c){ const p = new Set((node.className || "").split(/\s+/).filter(Boolean)); p.add(c); node.className = [...p].join(" "); },
        remove(c){ node.className = (node.className || "").split(/\s+/).filter(x => x && x !== c).join(" "); },
        contains(c){ return (node.className || "").split(/\s+/).includes(c); },
        toggle(c, force){
          if (force === true) this.add(c);
          else if (force === false) this.remove(c);
          else if (this.contains(c)) this.remove(c);
          else this.add(c);
        },
      };
    },
    addEventListener(type, fn){ (listeners[type] || (listeners[type] = [])).push(fn); },
    removeEventListener(type, fn){ if (listeners[type]) listeners[type] = listeners[type].filter(f => f !== fn); },
    dispatch(type, ev = {}){
      const e = Object.assign({ type, target: node, currentTarget: node, preventDefault(){}, stopPropagation(){},
        metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, key: "" }, ev);
      if (!e.target) e.target = node;
      for (const fn of listeners[type] || []) fn(e);
    },
  };
  Object.defineProperty(node, "innerHTML", {
    configurable: true,
    get(){ return html; },
    set(v){ html = String(v); node.children = []; },
  });
  return node;
}

function* walk(node){
  for (const c of node.children || []){ yield c; yield* walk(c); }
}

function match(node, sel){
  if (!sel) return false;
  if (sel.startsWith(".")) return (node.className || "").split(/\s+/).includes(sel.slice(1));
  if (sel.startsWith("#")) return node.id === sel.slice(1);
  if (sel.startsWith("[") && sel.endsWith("]")){
    const body = sel.slice(1, -1);
    if (!body.includes("=")){
      const key = body.replace(/^data-/, "").replace(/-([a-z])/g, (_, c) => c.toUpperCase());
      return node.dataset[key] != null || node.dataset[body.replace(/^data-/, "")] != null;
    }
  }
  return node.tagName === sel.toUpperCase();
}

let documentRef = { activeElement: null, contains: () => true, getElementById: () => null, querySelector: () => null, createElement: tag => el(tag) };

export function findHarness(extra = {}){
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
  const searchghost = el("span", { id: "searchghost", hidden: true });
  searchfield.appendChild(searchtokens);
  searchfield.appendChild(searchinput);
  searchfield.appendChild(searchcontext);
  searchfield.appendChild(searchghost);
  searchbar.appendChild(searchcat);
  searchbar.appendChild(searchfield);
  searchbar.appendChild(searchclose);
  searchpanel.appendChild(searchbar);
  searchpanel.appendChild(searchchooser);
  searchpanel.appendChild(searchfeed);
  searchpanel.appendChild(searchpreview);
  searchoverlay.appendChild(searchscrim);
  searchoverlay.appendChild(searchpanel);
  const roots = { searchoverlay, searchscrim, searchpanel, searchbar, searchcat, searchfield, searchinput, searchclose,
    searchfeed, searchbtn, searchtokens, searchcontext, searchchooser, searchpreview, searchghost };
  documentRef = { activeElement: null, contains: () => true, getElementById: () => null, querySelector: () => null, createElement: tag => el(tag) };
  const requests = [];
  const jumps = [];
  const storage = { _m: new Map(), getItem(k){ return this._m.has(k) ? this._m.get(k) : null; }, setItem(k, v){ this._m.set(k, String(v)); }, removeItem(k){ this._m.delete(k); } };
  const timers = [];
  let clock = 0;
  const setTimeoutFn = (fn, ms) => { const id = { fn, at: clock + (ms || 0), cleared: false }; timers.push(id); return id; };
  const clearTimeoutFn = id => { if (id) id.cleared = true; };
  const flush = ms => {
    clock += ms || 0;
    for (const t of timers.filter(t => !t.cleared && t.at <= clock).sort((a, b) => a.at - b.at)){ t.cleared = true; t.fn(); }
  };
  const fetchImpl = extra.fetch || (async url => {
    requests.push(String(url));
    if (String(url).includes("/api/genies")) return { ok: true, json: async () => ({ genies: extra.genies || [] }) };
    if (String(url).includes("/api/search")) return { ok: true, json: async () => ({ find: extra.find || { status: "ok", rows: [], sections: [] } }) };
    return { ok: true, json: async () => ({}) };
  });
  const feature = createSearchFeature({
    roots, document: documentRef, storage, esc,
    setTimeout: setTimeoutFn, clearTimeout: clearTimeoutFn, requestAnimationFrame: fn => setTimeoutFn(fn, 0),
    fetch: (...a) => fetchImpl(...a),
    AbortController: function(){ return { signal: { aborted: false, addEventListener(){} }, abort(){ this.signal.aborted = true; } }; },
    createElement: tag => el(tag),
    activeElement: () => documentRef.activeElement,
    contains: () => true,
    now: () => 1000,
    nodeById: () => null,
    laneColor: () => "",
    agentLogo: () => "",
    select: () => {},
    setPendingJump: () => {},
    invalidateChat: () => {},
    setBookmarksOpen: () => {},
    openPreview: () => {},
    toast: () => {},
    isDesktop: () => false,
    origin: () => null,
    wide: () => false,
    zone: "UTC",
    onJump: t => { jumps.push(t); },
    ...(extra.deps || {}),
  });
  feature.bind();
  return { feature, roots, requests, jumps, flush, storage };
}

export async function settle(n = 20){
  for (let i = 0; i < n; i++) await Promise.resolve();
}

export function press(h, key, extra = {}){
  h.roots.searchoverlay.dispatch("keydown", { key, target: h.roots.searchinput, preventDefault(){}, stopPropagation(){}, ...extra });
}
