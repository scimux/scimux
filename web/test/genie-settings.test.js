import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { createGenieSettingsFeature, genieNameMessage, genieNameReason, genieRowHTML } from "../js/genie-settings.js";

const here = dirname(fileURLToPath(import.meta.url));
const html = readFileSync(join(here, "..", "index.html"), "utf8");
const genieSheet = html.slice(html.indexOf('<div class="sheet" id="genie_sheet"'), html.indexOf('<div class="assetpreview"'));

test("Genie settings are reachable from Preferences and have a dedicated sheet", () => {
  assert.match(html, /<details[^>]*id="m_genies"[^>]*>[\s\S]*?<summary>GENIES<\/summary>/);
  assert.match(html, /id="m_genies_list"/);
  assert.match(html, /id="m_genie_add"[^>]*>\+ Add Genie<\/button>/);
  assert.match(html, /<div class="sheet" id="genie_sheet"/);
  assert.match(html, /id="genie_name"/);
  assert.match(html, /id="genie_agent"/);
  assert.match(html, /id="genie_model"/);
  assert.match(html, /id="genie_effort"/);
  assert.match(html, /id="genie_auto_approve"/);
  assert.match(html, /id="genie_default"/);
  assert.match(html, /id="genie_save"[^>]*>Save Genie<\/button>/);
});

test("Genie name validation matches the shared Find reserved-key fixture and server rules", () => {
  const fixture = JSON.parse(readFileSync(join(here, "..", "..", "internal", "findquery", "testdata", "keys.json"), "utf8"));
  for (const word of fixture.reserved) assert.equal(genieNameReason(word), "reserved", `${word} is reserved`);
  for (const word of fixture.not_reserved) assert.equal(genieNameReason(word), "", `${word} is available`);
  assert.equal(genieNameReason("A"), "too_short");
  assert.equal(genieNameReason("Ada Lovelace"), "not_one_word");
  assert.equal(genieNameReason("9Ada"), "not_one_word");
  assert.equal(genieNameReason("abcdefghijklmnopq"), "too_long");
  assert.equal(genieNameReason("ada", [{ id: "one", name: "Ada" }]), "duplicate");
  assert.equal(genieNameReason("ADA", [{ id: "self", name: "Ada" }], "self"), "");
  assert.equal(genieNameReason("Ada2", [{ id: "one", name: "Ada" }]), "");
  assert.equal(genieNameMessage("reserved"), "Reserved by Find.");
  assert.equal(genieNameMessage("unknown"), "Choose a valid Genie name.");
});

test("Genie rows show config, default, delete, Claude trust, and rename future-reserved keys", () => {
  const row = genieRowHTML({
    id: "genie-one", name: "Ada", harness: "claude", model: "haiku", effort: "low",
    default: true, trust_needed: true,
  });
  assert.match(row, /★/);
  assert.match(row, /Default for ask:/);
  assert.match(row, /Claude · haiku · low/);
  assert.match(row, /data-genie-action="delete"/);
  assert.match(row, /Claude asks to trust this Genie’s folder/);
  assert.match(row, /data-genie-action="trust"/);
  const collision = genieRowHTML({ id: "genie-old", name: "web", harness: "pi", model: "", effort: "" });
  assert.match(collision, /This name is reserved by Find\. Rename it to use this Genie\./);
  assert.match(collision, />Rename<\/button>/);
});

test("Genie form does not add consent, tier, directory, warm, or try controls", () => {
  assert.doesNotMatch(genieSheet, /id="genie_(?:paid|free|consent|folder|dir|warm|try)(?:_|\")/i);
  assert.doesNotMatch(genieSheet, /Try it|Free\/Paid|Paid model|consent to/i);
});

class FakeElement {
  constructor(id = "", tag = "div"){
    this.id = id; this.tagName = tag.toUpperCase(); this.dataset = {};
    this.listeners = new Map(); this.attributes = new Map(); this.classes = new Set();
    this.classList = {
      add: name => this.classes.add(name),
      remove: name => this.classes.delete(name),
      contains: name => this.classes.has(name),
    };
    this.options = []; this.children = []; this.style = {}; this.hidden = false;
    this.checked = false; this.disabled = false; this.value = ""; this.textContent = ""; this._html = "";
  }
  set innerHTML(value){
    this._html = String(value);
    if (this.tagName !== "SELECT") return;
    this.options = [...this._html.matchAll(/<option(?:\s+value="([^"]*)")?>([\s\S]*?)<\/option>/g)]
      .map(match => ({ value: match[1] ?? match[2].replace(/<[^>]*>/g, ""), textContent: match[2] }));
    if (!this.options.some(option => option.value === this.value)) this.value = "";
  }
  get innerHTML(){ return this._html; }
  addEventListener(type, fn){
    const list = this.listeners.get(type) || [];
    list.push(fn); this.listeners.set(type, list);
  }
  removeEventListener(type, fn){ this.listeners.set(type, (this.listeners.get(type) || []).filter(item => item !== fn)); }
  dispatch(type, event = {}){
    event.target ||= this; event.preventDefault ||= () => {};
    for (const fn of this.listeners.get(type) || []) fn(event);
  }
  setAttribute(name, value){ this.attributes.set(name, String(value)); }
  removeAttribute(name){ this.attributes.delete(name); }
  appendChild(child){ this.children.push(child); if (this.tagName === "SELECT") this.options.push(child); child.parentNode = this; return child; }
  remove(){ this.parentNode && (this.parentNode.children = this.parentNode.children.filter(child => child !== this)); }
  focus(){ this.focused = true; }
  getBoundingClientRect(){ return { top: 0, bottom: 40, left: 0, width: 400, height: 100 }; }
  querySelectorAll(selector){
    if (selector === ".genie-row.swipe-open") return this.children.filter(child => child.classList.contains("swipe-open"));
    return [];
  }
}

function makeSettingsHarness(api){
  const ids = ["menu", "burger", "add", "list", "list_status", "list_retry", "sheet", "title",
    "name", "name_error", "agent", "model", "effort", "auto_approve", "save_history", "save_history_hint", "default", "catalog_status",
    "catalog_retry", "status", "save", "cancel"];
  const roots = Object.fromEntries(ids.map(id => [id, new FakeElement(id, ["agent", "model", "effort"].includes(id) ? "select" : "div")]));
  const listeners = new Map();
  const doc = {
    createElement: tag => new FakeElement("", tag),
    addEventListener(type, fn){ listeners.set(type, fn); },
    removeEventListener(type, fn){ if (listeners.get(type) === fn) listeners.delete(type); },
  };
  const opened = [];
  const closed = [];
  const feature = createGenieSettingsFeature({
    roots, document: doc, api,
    openSheet: id => {
      opened.push(id);
      if (id === "#genie_sheet"){
        delete roots.save.dataset.sheetDisabledByClose;
        roots.save.disabled = false;
        if (roots.save_history.dataset?.sheetDisabledByClose === "1") {
          delete roots.save_history.dataset.sheetDisabledByClose;
          roots.save_history.disabled = false;
        }
      }
    },
    closeSheets: owner => {
      closed.push(owner);
      roots.save.dataset.sheetDisabledByClose = "1";
      roots.save.disabled = true;
    },
  });
  return { feature, roots, doc, opened, closed };
}

const flush = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); };

test("Genie settings create and edit persist server records, warm without asking, and preserve self-name", async () => {
  const calls = [];
  let saved = [];
  let nextID = 0;
  const api = async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/agents") return { claude: { models: ["haiku"], efforts: { haiku: { levels: ["low", "high"] } } }, codex: { models: ["gpt-5.4-mini"], efforts: {} }, muse: { models: ["excluded"] } };
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path === "/api/genies" && opts.method === "POST"){
      const body = JSON.parse(opts.body);
      const item = { id: `genie-${++nextID}`, ...body, trust_needed: false };
      saved = [item]; return item;
    }
    if (path.startsWith("/api/genies/genie-") && opts.method === "PUT"){
      const body = JSON.parse(opts.body);
      saved = [{ ...saved[0], ...body }]; return saved[0];
    }
    if (path.endsWith("/warm")) return null;
    throw new Error(`unexpected API call ${path} ${opts.method || "GET"}`);
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  h.feature.openAdd(); await flush();
  assert.deepEqual(h.opened, ["#genie_sheet"]);
  assert.equal(h.roots.agent.options.some(option => option.value === "muse"), false);
  assert.equal(h.roots.save_history.checked, true, "new Genies save history by default");
  assert.equal(h.roots.save_history.disabled, false);
  assert.equal(h.roots.save_history_hint.hidden, true);
  h.roots.name.value = "Ada"; h.roots.name.dispatch("input");
  h.roots.agent.value = "codex"; h.roots.agent.dispatch("change");
  h.roots.model.value = "gpt-5.4-mini"; h.roots.model.dispatch("change");
  h.roots.effort.value = "high";
  h.roots.auto_approve.checked = true; h.roots.default.checked = true;
  await h.feature.save();
  assert.equal(calls.find(([path, opts]) => path === "/api/genies" && opts.method === "POST")[1].body,
    JSON.stringify({ name: "Ada", harness: "codex", model: "gpt-5.4-mini", effort: "high", auto_approve: true, save_history: true, default: true }));
  assert.ok(calls.some(([path, opts]) => path === "/api/genies/Ada/warm" && opts.method === "POST"));
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false, "save and warm never submit a question");
  assert.deepEqual(h.closed, ["genie-settings"]);
  assert.equal(h.opened.at(-1), "#menu");
  assert.match(h.roots.list.innerHTML, /Default for ask:/);

  h.roots.save_history.dataset.sheetDisabledByClose = "1";
  h.feature.openEdit("genie-1");
  assert.equal(h.roots.name.value, "Ada");
  assert.equal(h.roots.save_history.checked, true);
  assert.equal(h.roots.save_history.disabled, true, "the creation-time choice is disabled while editing");
  assert.equal(h.roots.save_history_hint.hidden, false);
  h.roots.name.dispatch("input");
  assert.equal(h.roots.name.attributes.has("aria-invalid"), false, "editing itself is not a duplicate");
  h.roots.agent.value = "claude"; h.roots.agent.dispatch("change");
  h.roots.model.value = "haiku"; h.roots.model.dispatch("change");
  h.roots.effort.value = "low"; h.roots.default.checked = false;
  await h.feature.save();
  assert.ok(calls.some(([path, opts]) => path === "/api/genies/genie-1" && opts.method === "PUT"));
  assert.ok(calls.some(([path, opts]) => path === "/api/genies/Ada/warm" && opts.method === "POST"));
  assert.equal(saved[0].harness, "claude");
  assert.equal(saved[0].default, false);
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false);
  h.feature.destroy();
});

test("Genie settings reports list and catalog outages with explicit retry", async () => {
  let listAttempts = 0;
  let catalogAttempts = 0;
  const api = async path => {
    if (path === "/api/genies"){
      if (++listAttempts === 1) throw new Error("offline list");
      return { genies: [] };
    }
    if (path === "/api/agents"){
      if (++catalogAttempts === 1) throw new Error("offline catalog");
      return { codex: { models: [], efforts: {} } };
    }
    throw new Error("unexpected API path");
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  assert.match(h.roots.list_status.textContent, /offline list/);
  assert.equal(h.roots.list_retry.hidden, false);
  assert.match(h.roots.catalog_status.textContent, /Agent catalog is unavailable/);
  assert.equal(h.roots.catalog_retry.hidden, false);
  h.roots.list_retry.dispatch("click"); h.roots.catalog_retry.dispatch("click"); await flush();
  assert.equal(h.roots.list_retry.hidden, true);
  assert.equal(h.roots.catalog_retry.hidden, true);
  assert.equal(h.roots.list.innerHTML, "");
  h.feature.destroy();
});

test("private history remains unchecked and disabled after sheet activation and catalog refresh", async () => {
  const saved = [{ id: "private-one", name: "Quiet", harness: "opencode", model: "local", effort: "", save_history: false }];
  const h = makeSettingsHarness(async path => {
    if (path === "/api/genies") return { genies: saved };
    if (path === "/api/agents") return { opencode: { models: ["local"], efforts: {} } };
    throw new Error(`unexpected API call ${path}`);
  });
  h.feature.bind(); await flush();
  h.roots.save_history.dataset.sheetDisabledByClose = "1";
  h.feature.openEdit("private-one"); await flush();
  assert.equal(h.roots.save_history.checked, false);
  assert.equal(h.roots.save_history.disabled, true);
  assert.equal(h.roots.save_history_hint.hidden, false);
  h.feature.openAdd(); await flush();
  assert.equal(h.roots.save_history.checked, true);
  assert.equal(h.roots.save_history.disabled, false);
  assert.equal(h.roots.save_history_hint.hidden, true);
  h.feature.destroy();
});

test("Genie trust and delete controls use the saved Genie routes and preserve failures", async () => {
  let saved = [{ id: "genie-one", name: "Ada", harness: "claude", model: "haiku", effort: "low", trust_needed: true }];
  let failDelete = true;
  const calls = [];
  const api = async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path.endsWith("/trust")) { saved = [{ ...saved[0], trust_needed: false }]; return null; }
    if (opts.method === "DELETE"){
      if (failDelete) throw new Error("scratch removal failed");
      saved = saved.filter(item => `/api/genies/${item.id}` !== path); return null;
    }
    throw new Error(`unexpected API call ${path} ${opts.method || "GET"}`);
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  assert.match(h.roots.list.innerHTML, /Claude asks to trust this Genie’s folder/);
  const row = new FakeElement("row"); row.dataset.genieRow = "genie-one";
  const trust = new FakeElement("trust"); trust.dataset.genieAction = "trust";
  trust.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => trust } }); await flush();
  assert.ok(calls.some(([path, opts]) => path === "/api/genies/Ada/trust" && opts.method === "POST"));
  assert.doesNotMatch(h.roots.list.innerHTML, /Claude asks to trust/);

  h.roots.list.children = [row];
  h.roots.list.dispatch("touchstart", { target: { closest: () => row }, touches: [{ clientX: 120, clientY: 40 }] });
  h.roots.list.dispatch("touchend", { changedTouches: [{ clientX: 55, clientY: 44 }] });
  assert.equal(row.classList.contains("swipe-open"), true, "left swipe reveals the phone delete action");

  const remove = new FakeElement("remove"); remove.dataset.genieAction = "delete";
  remove.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const confirm = h.roots.menu.children.at(-1);
  assert.match(confirm.innerHTML, /Delete Ada\? Its scratch folder is removed; its conversation stays searchable\./);
  const yes = new FakeElement("yes"); yes.dataset.genieConfirm = "ok";
  confirm.dispatch("click", { target: { closest: () => yes } }); await flush();
  assert.ok(calls.some(([path, opts]) => path === "/api/genies/genie-one" && opts.method === "DELETE"));
  assert.match(h.roots.list_status.textContent, /scratch removal failed/);
  assert.match(h.roots.list.innerHTML, /Ada/);

  saved[0] = { ...saved[0], save_history: false };
  await h.feature.refreshList();
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const privateConfirm = h.roots.menu.children.at(-1);
  assert.match(privateConfirm.innerHTML, /its conversation history was not saved by scimux\./);
  const no = new FakeElement("no"); no.dataset.genieConfirm = "cancel";
  privateConfirm.dispatch("click", { target: { closest: () => no } }); await flush();

  failDelete = false;
  saved.push({ id: "genie-two", name: "Ben", harness: "pi", model: "", effort: "" });
  await h.feature.refreshList();
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const confirmAgain = h.roots.menu.children.at(-1);
  confirmAgain.dispatch("click", { target: { closest: () => yes } }); await flush();
  assert.match(h.roots.list.innerHTML, /Ben/);
  assert.equal(h.roots.list_status.textContent, "");
  row.dataset.genieRow = "genie-two";
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const lastConfirm = h.roots.menu.children.at(-1);
  lastConfirm.dispatch("click", { target: { closest: () => yes } }); await flush();
  assert.equal(h.roots.list.innerHTML, "");
  assert.equal(h.roots.list_status.textContent, "No Genies yet.");
  h.feature.destroy();
});

test("Genie list ignores stale responses and saved unavailable catalog values stay selected", async () => {
  let listCall = 0;
  const pending = [];
  const saved = [{ id: "genie-saved", name: "Ada", harness: "custom-agent", model: "custom-model", effort: "reasoning-x", trust_needed: false }];
  const api = path => {
    if (path === "/api/genies"){
      listCall++;
      return new Promise(resolve => pending.push(resolve));
    }
    if (path === "/api/agents") return Promise.reject(new Error("catalog unavailable"));
    throw new Error("unexpected API path");
  };
  const h = makeSettingsHarness(api);
  h.feature.bind();
  const newer = h.feature.refreshList();
  pending[1]({ genies: [{ id: "genie-new", name: "New", harness: "pi", model: "", effort: "" }] });
  await newer;
  pending[0]({ genies: saved });
  await flush();
  assert.match(h.roots.list.innerHTML, /New/);
  assert.doesNotMatch(h.roots.list.innerHTML, /Ada/);
  h.feature.destroy();

  const h2 = makeSettingsHarness(async path => {
    if (path === "/api/genies") return { genies: saved };
    if (path === "/api/agents") throw new Error("catalog unavailable");
    throw new Error("unexpected API path");
  });
  h2.feature.bind(); await flush(); h2.feature.openEdit("genie-saved"); await flush();
  assert.equal(h2.roots.agent.value, "custom-agent");
  assert.equal(h2.roots.model.value, "custom-model");
  assert.equal(h2.roots.effort.value, "reasoning-x");
  assert.match(h2.roots.catalog_status.textContent, /Saved choices are kept/);
  h2.feature.destroy();
});

test("Genie save refusal and post-save warm failure remain visible without an ask", async () => {
  const refusal = new Error(JSON.stringify({ reason: "duplicate", field: "name" }));
  refusal.status = 400;
  const calls = [];
  const h = makeSettingsHarness(async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") throw refusal;
    throw new Error("unexpected API path");
  });
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Ada";
  await h.feature.save();
  assert.equal(h.roots.name_error.textContent, "That Genie name is already in use.");
  assert.equal(h.closed.length, 0);
  assert.equal(calls.some(([path]) => path.endsWith("/warm")), false);
  h.feature.destroy();

  let saved = [];
  const h2 = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") {
      const body = JSON.parse(opts.body); saved = [{ id: "genie-warm-fail", ...body }]; return saved[0];
    }
    if (path.endsWith("/warm")) throw new Error("worker unavailable");
    throw new Error("unexpected API path");
  });
  h2.feature.bind(); await flush(); h2.feature.openAdd(); h2.roots.name.value = "Ada";
  await h2.feature.save();
  assert.match(h2.roots.list_status.textContent, /Saved Ada, but it could not be warmed: worker unavailable/);
  assert.match(h2.roots.list.innerHTML, /Ada/);
  assert.equal(h2.closed.length, 1, "saved record stays available for edit/retry after warm failure");
  h2.feature.destroy();
});

test("Genie save does not re-enable a control after the generic sheet closes", async () => {
  const api = async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") return { id: "genie-one", name: "Ada" };
    if (path.endsWith("/warm")) return null;
    throw new Error("unexpected API path");
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Ada";
  await h.feature.save();
  assert.equal(h.roots.save.disabled, true);
  assert.equal(h.roots.save.dataset.sheetDisabledByClose, "1");
  h.feature.openAdd();
  assert.equal(h.roots.save.disabled, false, "reopening the sheet restores the Save control");
  h.feature.destroy();
});

test("Genie settings tolerate missing roots, repeated lifecycle calls, and malformed catalogs", async () => {
  assert.equal(genieNameReason("Ada", [null]), "");
  assert.match(genieRowHTML({}), /Unnamed/);
  const bare = createGenieSettingsFeature({ document: null });
  bare.bind(); bare.bind();
  assert.equal(await bare.refreshList(), false);
  assert.equal(await bare.refreshCatalog(), false);
  await bare.save();
  bare.openEdit("missing");
  bare.openAdd();
  bare.destroy(); bare.destroy();

  const api = async path => path === "/api/genies" ? null : null;
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  assert.match(h.roots.list_status.textContent, /response was unavailable/);
  assert.match(h.roots.catalog_status.textContent, /catalog response was unavailable/);
  h.feature.destroy();
});

test("Genie settings ignore stale catalog and list results after teardown", async () => {
  const pending = new Map();
  const api = path => new Promise(resolve => pending.set(path, resolve));
  const h = makeSettingsHarness(api);
  h.feature.bind();
  const list = h.feature.refreshList();
  const catalog = h.feature.refreshCatalog();
  h.feature.destroy();
  pending.get("/api/genies")({ genies: [{ id: "late", name: "Late", harness: "pi" }] });
  pending.get("/api/agents")({ codex: { models: [], efforts: {} } });
  assert.equal(await list, false);
  assert.equal(await catalog, false);
});

test("Genie list delegation, trust refusal, delete cancellation, and touch cancellation are safe", async () => {
  const saved = [{ id: "genie-one", name: "Ada", harness: "claude", trust_needed: true }];
  const api = async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path === "/api/agents") return {};
    if (path.endsWith("/trust")) {
      const error = new Error("trust no longer waiting"); error.status = 409; throw error;
    }
    if (path.endsWith("/genie-one") && opts.method === "DELETE") throw new Error("");
    throw new Error(`unexpected API call ${path}`);
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  const row = new FakeElement("row"); row.dataset.genieRow = "genie-one";
  const edit = new FakeElement("edit"); edit.dataset.genieAction = "edit";
  edit.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => edit } });
  assert.equal(h.roots.title.textContent, "Edit Genie");
  h.roots.cancel.dispatch("click");
  await flush();

  h.roots.list.dispatch("click", { target: { closest: () => null } });
  const trust = new FakeElement("trust"); trust.dataset.genieAction = "trust";
  trust.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => trust } }); await flush();
  assert.match(h.roots.list_status.textContent, /trust request is no longer waiting/);

  const remove = new FakeElement("remove"); remove.dataset.genieAction = "delete";
  remove.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const popover = h.roots.menu.children.at(-1);
  popover.dispatch("click", { target: { closest: () => null } });
  popover.dispatch("click", { target: { closest: () => ({ dataset: { genieConfirm: "cancel" } }) } });
  assert.match(h.roots.list.innerHTML, /Ada/);

  h.roots.list.dispatch("touchstart", { target: { closest: () => row }, touches: [] });
  h.roots.list.dispatch("touchend", { changedTouches: [{ clientX: 20, clientY: 20 }] });
  h.roots.list.dispatch("touchstart", { target: { closest: () => null }, touches: [{ clientX: 80, clientY: 20 }] });
  h.roots.list.dispatch("touchend", { changedTouches: [] });
  h.roots.list.dispatch("touchstart", { target: { closest: () => row }, touches: [{ clientX: 80, clientY: 20 }] });
  h.roots.list.dispatch("touchend", { changedTouches: [{ clientX: 60, clientY: 22 }] });
  h.roots.list.dispatch("touchstart", { target: { closest: () => row }, touches: [{ clientX: 80, clientY: 20 }] });
  h.roots.list.dispatch("touchend", { changedTouches: [{ clientX: 20, clientY: 60 }] });
  assert.equal(row.classList.contains("swipe-open"), false);
  h.feature.destroy();
});

test("Genie delete and trust actions report fallback failures and ignore missing rows", async () => {
  const api = async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [{ id: "one", name: "Ada", harness: "claude", trust_needed: true }] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path.endsWith("/trust")) throw new Error("");
    if (path.endsWith("/one") && opts.method === "DELETE") throw new Error("");
    throw new Error(`unexpected API call ${path}`);
  };
  const h = makeSettingsHarness(api);
  h.feature.bind(); await flush();
  const noRow = new FakeElement("no-row"); noRow.dataset.genieAction = "unknown";
  noRow.closest = () => null;
  h.roots.list.dispatch("click", { target: { closest: () => noRow } });
  assert.equal(h.roots.menu.children.length, 0);
  const menu = h.roots.menu;
  delete h.roots.menu;
  const missingPanelDelete = new FakeElement("delete"); missingPanelDelete.dataset.genieAction = "delete";
  missingPanelDelete.closest = selector => selector === "[data-genie-row]" ? { dataset: { genieRow: "one" } } : null;
  h.roots.list.dispatch("click", { target: { closest: () => missingPanelDelete } });
  h.roots.menu = menu;
  const unknownTrust = new FakeElement("trust"); unknownTrust.dataset.genieAction = "trust";
  unknownTrust.closest = selector => selector === "[data-genie-row]" ? { dataset: { genieRow: "missing" } } : null;
  h.roots.list.dispatch("click", { target: { closest: () => unknownTrust } });
  const row = new FakeElement("row"); row.dataset.genieRow = "one";
  const trust = new FakeElement("trust"); trust.dataset.genieAction = "trust";
  trust.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => trust } }); await flush();
  assert.match(h.roots.list_status.textContent, /Could not answer the trust request/);
  const remove = new FakeElement("remove"); remove.dataset.genieAction = "delete";
  remove.closest = selector => selector === "[data-genie-row]" ? row : null;
  h.roots.list.dispatch("click", { target: { closest: () => remove } });
  const popover = h.roots.menu.children.at(-1);
  popover.dispatch("click", { target: { closest: () => ({ dataset: { genieConfirm: "ok" } }) } }); await flush();
  assert.match(h.roots.list_status.textContent, /Could not delete Genie/);
  h.feature.destroy();
});

test("Genie settings cover omitted form values and simultaneous save refusal", async () => {
  assert.equal(genieNameReason(null), "too_short");
  assert.equal(genieNameReason("Ada", [null, { id: "other", name: "" }]), "");
  let release;
  let creates = 0;
  const h = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") {
      creates++;
      return new Promise(resolve => { release = () => resolve({ id: "one", name: "Ada", ...JSON.parse(opts.body) }); });
    }
    if (path.endsWith("/warm")) return null;
    throw new Error("unexpected API call");
  });
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Ada";
  delete h.roots.model; delete h.roots.effort; delete h.roots.auto_approve; delete h.roots.default;
  const first = h.feature.save();
  await h.feature.save();
  assert.equal(creates, 1, "the in-flight Save guard prevents a second create");
  release(); await first; await flush();
  assert.equal(h.closed.length, 1);
  h.feature.destroy();
});

test("Genie settings keep validation and transport failures visible with missing optional roots", async () => {
  let posts = 0;
  const h = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (opts.method === "POST") {
      if (++posts === 1) throw new Error("transport failed");
      throw undefined;
    }
    throw new Error("unexpected API call");
  });
  h.feature.bind(); await flush(); h.feature.openAdd();
  h.roots.name.value = ""; h.roots.name.dispatch("input");
  assert.match(h.roots.name_error.textContent, /at least two/);
  assert.equal(h.roots.name.attributes.get("aria-invalid"), "true");
  await h.feature.save();
  assert.equal(h.roots.status.textContent, "", "invalid live input is refused before a save request");
  h.roots.name.value = "Ada";
  delete h.roots.name_error;
  await h.feature.save();
  assert.match(h.roots.status.textContent, /transport failed/);
  await h.feature.save();
  assert.equal(h.roots.status.textContent, "Could not save Genie.");
  h.feature.destroy();
});

test("Genie warm failure without a message recommends retry after saving", async () => {
  const h = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") return { id: "one", name: "Ada" };
    if (path.endsWith("/warm")) throw new Error("");
    throw new Error("unexpected API call");
  });
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Ada";
  await h.feature.save();
  assert.match(h.roots.list_status.textContent, /Saved Ada, but it could not be warmed: try again/);
  h.feature.destroy();
});

test("a stale Genie save cannot close or overwrite a reopened editor", async () => {
  let release;
  let saved = [];
  const calls = [];
  const h = makeSettingsHarness(async (path, opts = {}) => {
    calls.push([path, opts]);
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST") {
      const body = JSON.parse(opts.body);
      return new Promise(resolve => { release = () => { saved = [{ id: "old", ...body }]; resolve(saved[0]); }; });
    }
    if (path.endsWith("/warm")) return null;
    throw new Error(`unexpected API call ${path}`);
  });
  h.feature.bind(); await flush(); h.feature.openAdd();
  h.roots.name.value = "Old";
  const oldSave = h.feature.save(); await flush();
  h.roots.cancel.dispatch("click");
  h.feature.openAdd();
  h.roots.name.value = "New draft";
  release(); await oldSave; await flush();
  assert.equal(h.roots.name.value, "New draft");
  assert.equal(h.opened.at(-1), "#genie_sheet", "the stale request must not navigate away from the reopened editor");
  assert.deepEqual(h.closed, ["genie-settings"], "only the user's cancellation closes the sheet");
  assert.equal(calls.some(([path]) => path.endsWith("/ask")), false);
  h.feature.destroy();
});

test("a stale Genie save rejection cannot overwrite a reopened editor", async () => {
  let rejectSave;
  const h = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: [] };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST")
      return new Promise((resolve, reject) => { rejectSave = reject; });
    throw new Error(`unexpected API call ${path}`);
  });
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Old";
  const oldSave = h.feature.save(); await flush();
  h.feature.sheetsClosed("menu");
  h.feature.openAdd(); h.roots.name.value = "New";
  rejectSave(new Error("late server failure"));
  await oldSave;
  assert.equal(h.roots.name.value, "New");
  assert.equal(h.roots.status.textContent, "");
  assert.deepEqual(h.closed, []);
  h.feature.destroy();
});

test("closing the sheet from a successful save does not stale that save", async () => {
  let releaseSave;
  const saved = [];
  const h = makeSettingsHarness(async (path, opts = {}) => {
    if (path === "/api/genies" && !opts.method) return { genies: saved };
    if (path === "/api/agents") return { codex: { models: [], efforts: {} } };
    if (path === "/api/genies" && opts.method === "POST")
      return new Promise(resolve => { releaseSave = () => { saved.push({ id: "one", ...JSON.parse(opts.body) }); resolve(saved[0]); }; });
    if (path.endsWith("/warm")) return null;
    throw new Error(`unexpected API call ${path}`);
  });
  h.feature.bind(); await flush(); h.feature.openAdd(); h.roots.name.value = "Ada";
  const save = h.feature.save(); await flush();
  h.feature.sheetsClosed("genie-settings");
  releaseSave(); await save;
  assert.deepEqual(h.closed, ["genie-settings"]);
  assert.equal(h.opened.at(-1), "#menu");
  h.feature.destroy();
});

test("Genie settings exercise optional catalog, status, and saved-choice DOM paths", async () => {
  const priorDocument = globalThis.document;
  globalThis.document = { createElement: () => new FakeElement("", "option") };
  try {
    const defaultDocumentFeature = createGenieSettingsFeature();
    defaultDocumentFeature.destroy();
  } finally {
    if (priorDocument === undefined) delete globalThis.document;
    else globalThis.document = priorDocument;
  }
  const roots = {
    agent: new FakeElement("agent", "select"),
    model: new FakeElement("model", "select"),
    effort: new FakeElement("effort", "select"),
    save: new FakeElement("save", "button"),
  };
  for (const select of [roots.agent, roots.model, roots.effort]) {
    Object.defineProperty(select, "options", { get: () => null, set: () => {} });
    Object.defineProperty(select, "innerHTML", { get: () => select._html, set: value => { select._html = String(value); } });
  }
  let posted;
  const feature = createGenieSettingsFeature({
    roots, document: {}, esc: value => `escaped:${value}`,
    api: async (path, opts = {}) => {
      if (path === "/api/genies" && !opts.method) return { genies: [{ id: "legacy", name: "Ada", harness: "legacy-agent", model: "legacy-model", effort: "legacy-effort" }] };
      if (path === "/api/agents") throw new Error("catalog unavailable");
      if (opts.method === "POST") { posted = JSON.parse(opts.body); return { id: "created", name: "", ...posted }; }
      if (path.endsWith("/warm")) return null;
      throw new Error("unexpected API call");
    },
  });
  feature.bind(); await flush();
  feature.openEdit("legacy"); await flush();
  assert.equal(roots.agent.value, "legacy-agent");
  assert.equal(roots.model.value, "legacy-model");
  assert.equal(roots.effort.value, "legacy-effort");
  assert.equal(roots.agent.options, null, "missing option factory leaves a saved selection unmodified");
  feature.openAdd();
  await feature.save();
  assert.equal(posted.name, "");
  feature.destroy();
});

test("Genie list errors without a message use fallback text after a stale rejection is ignored", async () => {
  const h = makeSettingsHarness(async () => { throw new Error(""); });
  h.feature.bind(); await flush();
  assert.equal(h.roots.list_status.textContent, "Could not load Genies.");
  h.feature.destroy();

  let rejectList;
  const pending = makeSettingsHarness(path => path === "/api/genies"
    ? new Promise((resolve, reject) => { rejectList = reject; })
    : Promise.resolve({ codex: { models: [], efforts: {} } }));
  pending.feature.bind();
  const load = pending.feature.refreshList();
  pending.feature.destroy();
  rejectList(new Error("late failure"));
  assert.equal(await load, false);
});
