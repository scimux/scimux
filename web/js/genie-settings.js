/* Settings UI for server-owned Genie definitions. Conversation text and
   questions never enter this module or browser storage. */
import { esc as escDefault } from "./format.js";
import { usageAgentDisplayName } from "./usage.js";
import { reservedFindWord } from "./find-query.js";
import { createPopoverMenu } from "./menu.js";
import {
  DEFAULT_EFFORTS, applyAgentsProbe, cloneDefaultModels,
  agentOptionsHTML, modelOptionsHTML, effortLevelsFor, effortOptionsHTML,
  seededEffortValue,
} from "./sheets.js";

const NAME_MIN = 2;
const NAME_MAX = 16;

const NAME_MESSAGES = Object.freeze({
  reserved: "Reserved by Find.",
  too_short: "Use at least two characters.",
  not_one_word: "Use one word starting with a letter.",
  too_long: "Use at most 16 characters.",
  duplicate: "That Genie name is already in use.",
});

export function genieNameReason(name, genies = [], selfID = ""){
  const value = String(name || "");
  if (reservedFindWord(value)) return "reserved";
  if (value.length < NAME_MIN) return "too_short";
  if (!/^[A-Za-z][A-Za-z0-9]*$/.test(value)) return "not_one_word";
  if (value.length > NAME_MAX) return "too_long";
  if (genies.some(g => g && g.id !== selfID && String(g.name || "").toLowerCase() === value.toLowerCase()))
    return "duplicate";
  return "";
}

export function genieNameMessage(reason){
  return NAME_MESSAGES[reason] || "Choose a valid Genie name.";
}

function parseRefusal(err){
  try { return JSON.parse(String(err?.message || "")); } catch { return null; }
}

export function genieRowHTML(g, esc = escDefault){
  const name = esc(g.name || "Unnamed");
  const reserved = reservedFindWord(g.name);
  const detail = [usageAgentDisplayName(g.harness), g.model || "(default)", g.effort || "(default)"]
    .map(esc).join(" · ");
  const actionLabel = reserved ? "Rename" : "Edit";
  const warning = reserved
    ? `<div class="genie-row-warning" role="status">This name is reserved by Find. Rename it to use this Genie.</div>` : "";
  const trust = g.trust_needed
    ? `<div class="genie-trust" role="status">Claude asks to trust this Genie’s folder. <button type="button" data-genie-action="trust">Trust</button></div>`
    : "";
  return `<article class="genie-row${reserved ? " needs-rename" : ""}" data-genie-row="${esc(g.id)}">` +
    `<div class="genie-row-main"><div class="genie-row-title">${g.default ? `<span aria-label="default for ask">★</span> ` : ""}${name}` +
    `${g.default ? `<span class="genie-default-label">Default for ask:</span>` : ""}</div>` +
    `<div class="genie-row-detail">${detail}</div>${warning}${trust}</div>` +
    `<div class="genie-row-actions"><button type="button" data-genie-action="edit">${actionLabel}</button>` +
    `<button type="button" class="genie-delete" data-genie-action="delete" aria-label="Delete ${name}">Delete</button></div></article>`;
}

export function createGenieSettingsFeature(deps = {}){
  const roots = deps.roots || {};
  const doc = deps.document || (typeof document !== "undefined" ? document : null);
  const api = typeof deps.api === "function" ? deps.api : null;
  const esc = typeof deps.esc === "function" ? deps.esc : escDefault;
  const openSheet = typeof deps.openSheet === "function" ? deps.openSheet : () => {};
  const closeSheets = typeof deps.closeSheets === "function" ? deps.closeSheets : () => {};
  const popover = createPopoverMenu(doc);
  const models = cloneDefaultModels();
  const modelEfforts = {};
  let genies = [];
  let bound = false;
  let listSeq = 0;
  let catalogSeq = 0;
  let formGeneration = 0;
  let saving = false;
  let editID = "";
  let confirmDeleteID = "";
  let touchStart = null;
  const cleanups = [];

  function root(name){ return roots[name] || null; }
  function on(el, type, fn, options){
    if (!el || typeof el.addEventListener !== "function") return;
    el.addEventListener(type, fn, options);
    cleanups.push(() => el.removeEventListener?.(type, fn, options));
  }
  function setStatus(message, kind = ""){
    const el = root("status");
    if (!el) return;
    el.textContent = message || "";
    el.dataset.kind = kind;
  }
  function setListStatus(message, kind = ""){
    const el = root("list_status");
    if (!el) return;
    el.textContent = message || "";
    el.dataset.kind = kind;
    if (root("list_retry")) root("list_retry").hidden = kind !== "error";
  }
  function setCatalogStatus(message, kind = ""){
    const el = root("catalog_status");
    if (!el) return;
    el.textContent = message || "";
    el.dataset.kind = kind;
    if (root("catalog_retry")) root("catalog_retry").hidden = kind !== "error";
  }
  function setBusy(busy){
    saving = busy;
    const button = root("save");
    if (button){
      button.disabled = busy || button.dataset?.sheetDisabledByClose === "1";
      button.setAttribute("aria-busy", busy ? "true" : "false");
    }
  }
  function selectOption(select, value, label){
    if (!select || !value) return;
    const options = Array.from(select.options || []);
    if (options.some(option => option.value === value)) return;
    if (typeof doc?.createElement !== "function") return;
    const option = doc.createElement("option");
    option.value = value;
    option.textContent = label;
    option.dataset.savedChoice = "true";
    select.appendChild(option);
  }
  function fillAgents(want = ""){
    const select = root("agent");
    if (!select) return;
    const available = { ...models };
    delete available.muse;
    select.innerHTML = agentOptionsHTML(available, esc);
    selectOption(select, want, `${usageAgentDisplayName(want)} (saved choice)`);
    if (want) select.value = want;
  }
  function fillModels(want = ""){
    const select = root("model");
    if (!select) return;
    const agent = root("agent")?.value || "";
    select.innerHTML = modelOptionsHTML(models, agent, null, esc);
    selectOption(select, want, `Saved model: ${want}`);
    select.value = want || "";
  }
  function fillEfforts(want = ""){
    const select = root("effort");
    if (!select) return;
    const agent = root("agent")?.value || "";
    const model = root("model")?.value || "";
    const { list, default: dflt, required } = effortLevelsFor(agent, model, modelEfforts, DEFAULT_EFFORTS);
    select.innerHTML = effortOptionsHTML(list, dflt, esc, required);
    if (want && !list.includes(want)){
      selectOption(select, want, `Saved effort: ${want}`);
      select.value = want;
      return;
    }
    select.value = seededEffortValue({ list, dflt, required, want });
  }
  function clearNameError(){
    const input = root("name");
    const hint = root("name_error");
    input?.classList?.remove("invalid");
    input?.removeAttribute?.("aria-invalid");
    input?.removeAttribute?.("aria-describedby");
    if (hint) hint.textContent = "";
  }
  function validateName(){
    const input = root("name");
    if (!input) return "";
    const reason = genieNameReason(input.value, genies, editID);
    const hint = root("name_error");
    if (!reason){
      clearNameError();
      return "";
    }
    input.classList?.add("invalid");
    input.setAttribute?.("aria-invalid", "true");
    input.setAttribute?.("aria-describedby", "genie_name_error");
    if (hint) hint.textContent = genieNameMessage(reason);
    return reason;
  }
  function rowHTML(g){
    return genieRowHTML(g, esc);
  }
  function renderList(){
    const list = root("list");
    if (!list) return;
    list.innerHTML = genies.map(rowHTML).join("");
    if (!genies.length) setListStatus("No Genies yet.");
  }
  async function refreshList(){
    if (!api) return false;
    const seq = ++listSeq;
    setListStatus(genies.length ? "Refreshing…" : "Loading Genies…");
    try {
      const data = await api("/api/genies");
      if (!bound || seq !== listSeq) return false;
      if (!data || !Array.isArray(data.genies)) throw new Error("Genie list response was unavailable.");
      genies = data.genies;
      renderList();
      setListStatus("");
      return true;
    } catch (err) {
      if (!bound || seq !== listSeq) return false;
      setListStatus((err && err.message) || "Could not load Genies.", "error");
      return false;
    }
  }
  async function refreshCatalog(){
    if (!api) return false;
    const seq = ++catalogSeq;
    try {
      const payload = await api("/api/agents");
      if (!bound || seq !== catalogSeq) return false;
      const currentAgent = root("agent")?.value || "";
      const currentModel = root("model")?.value || "";
      const currentEffort = root("effort")?.value || "";
      const result = applyAgentsProbe(models, modelEfforts, payload);
      if (!result.changed){
        setCatalogStatus("Agent catalog response was unavailable. Saved choices are kept.", "error");
        return false;
      }
      delete models.muse;
      delete modelEfforts.muse;
      fillAgents(currentAgent);
      fillModels(currentModel);
      fillEfforts(currentEffort);
      setCatalogStatus("");
      return true;
    } catch {
      if (bound && seq === catalogSeq)
        setCatalogStatus("Agent catalog is unavailable. Saved choices are kept; check again before changing them.", "error");
      return false;
    }
  }
  function openForm(g = null){
    formGeneration++;
    editID = g?.id || "";
    const title = root("title");
    if (title) title.textContent = editID ? "Edit Genie" : "Add Genie";
    const name = root("name");
    if (name) name.value = g?.name || "";
    fillAgents(g?.harness || "");
    fillModels(g?.model || "");
    fillEfforts(g?.effort || "");
    if (root("auto_approve")) root("auto_approve").checked = g?.auto_approve === true;
    if (root("save_history")) {
      root("save_history").checked = g ? g.save_history !== false : true;
      root("save_history").disabled = !!editID;
    }
    if (root("save_history_hint")) root("save_history_hint").hidden = !editID;
    if (root("default")) root("default").checked = g?.default === true;
    setStatus("", "");
    clearNameError();
    setBusy(false);
    openSheet("#genie_sheet");
    // Generic sheet activation restores controls it disabled on close. Reassert
    // the persisted creation-time policy after activation so every reopen,
    // including edit on touch layouts, keeps this control immutable.
    if (root("save_history")) root("save_history").disabled = !!editID;
    void refreshCatalog();
    name?.focus?.();
  }
  function openAdd(){ openForm(null); }
  function openEdit(id){
    const g = genies.find(item => item && item.id === id);
    if (g) openForm(g);
  }
  async function save(){
    if (saving || !api) return;
    if (validateName()) return;
    const generation = formGeneration;
    const name = root("name")?.value || "";
    const harness = root("agent")?.value || "";
    const body = {
      name, harness,
      model: root("model")?.value || "",
      effort: root("effort")?.value || "",
      auto_approve: root("auto_approve")?.checked === true,
      save_history: root("save_history")?.checked === true,
      default: root("default")?.checked === true,
    };
    setBusy(true);
    setStatus(editID ? "Saving changes…" : "Saving Genie…");
    let warmError = "";
    try {
      const saved = await api(editID ? `/api/genies/${encodeURIComponent(editID)}` : "/api/genies", {
        method: editID ? "PUT" : "POST", body: JSON.stringify(body),
      });
      try {
        await api(`/api/genies/${encodeURIComponent(saved.name)}/warm`, { method: "POST" });
      } catch (err) {
        genies = [saved, ...genies.filter(item => item.id !== saved.id)];
        renderList();
        warmError = `Saved ${saved.name}, but it could not be warmed: ${err?.message || "try again"}`;
      }
      await refreshList();
      if (generation !== formGeneration) return;
      editID = "";
      closeSheets("genie-settings");
      if (warmError) setListStatus(warmError, "error");
      openSheet("#menu");
    } catch (err) {
      if (generation !== formGeneration) return;
      const refusal = parseRefusal(err);
      if (refusal?.field === "name"){
        const reason = refusal.reason;
        if (reason && NAME_MESSAGES[reason]){
          root("name")?.classList?.add("invalid");
          root("name")?.setAttribute?.("aria-invalid", "true");
          root("name")?.setAttribute?.("aria-describedby", "genie_name_error");
          if (root("name_error")) root("name_error").textContent = genieNameMessage(reason);
        }
      }
      setStatus(err?.message || "Could not save Genie.", "error");
    } finally {
      if (generation === formGeneration) setBusy(false);
    }
  }
  function beginDelete(anchor, id){
    const g = genies.find(item => item && item.id === id);
    if (!g || !root("menu")) return;
    confirmDeleteID = id;
    popover.open({
      panel: root("menu"), anchor, trigger: anchor, offset: 40,
      panelScroll: true,
      className: "popmenu wsconfirm genie-delete-confirm",
      html: `<div class="wsconfirmmsg">Delete ${esc(g.name)}? Its scratch folder is removed; ${g.save_history === false ? "its conversation history was not saved by scimux." : "its conversation stays searchable."}</div>` +
        `<button type="button" data-genie-confirm="cancel">Cancel</button>` +
        `<button type="button" data-genie-confirm="ok" class="danger">Delete</button>`,
      onClick: event => {
        const button = event.target?.closest?.("[data-genie-confirm]");
        if (!button) return;
        const shouldDelete = button.dataset.genieConfirm === "ok";
        const target = confirmDeleteID;
        confirmDeleteID = "";
        popover.close();
        if (shouldDelete) void deleteGenie(target);
      },
    });
  }
  async function deleteGenie(id){
    setListStatus("Deleting Genie…");
    try {
      await api(`/api/genies/${encodeURIComponent(id)}`, { method: "DELETE" });
      genies = genies.filter(item => item.id !== id);
      renderList();
      setListStatus(genies.length ? "" : "No Genies yet.");
    } catch (err) {
      const message = err?.message || "Could not delete Genie.";
      await refreshList();
      setListStatus(message, "error");
    }
  }
  async function trustGenie(id){
    const g = genies.find(item => item && item.id === id);
    if (!g) return;
    setListStatus(`Trusting ${g.name}’s folder…`);
    try {
      await api(`/api/genies/${encodeURIComponent(g.name)}/trust`, { method: "POST" });
      setListStatus("");
      await refreshList();
    } catch (err) {
      const message = err?.status === 409 ? "The trust request is no longer waiting." : (err?.message || "Could not answer the trust request.");
      await refreshList();
      setListStatus(message, "error");
    }
  }
  function onListClick(event){
    const button = event.target?.closest?.("button[data-genie-action]");
    const row = button?.closest?.("[data-genie-row]");
    if (!button || !row) return;
    const id = row.dataset.genieRow;
    if (button.dataset.genieAction === "edit") openEdit(id);
    else if (button.dataset.genieAction === "delete") beginDelete(button, id);
    else if (button.dataset.genieAction === "trust") void trustGenie(id);
  }
  function onTouchStart(event){
    const row = event.target?.closest?.("[data-genie-row]");
    const touch = event.touches?.[0];
    if (row && touch) touchStart = { row, x: touch.clientX, y: touch.clientY };
  }
  function onTouchEnd(event){
    const start = touchStart;
    touchStart = null;
    const touch = event.changedTouches?.[0];
    if (!start || !touch) return;
    const dx = touch.clientX - start.x;
    const dy = touch.clientY - start.y;
    if (dx > -45 || Math.abs(dy) > 32) return;
    root("list")?.querySelectorAll?.(".genie-row.swipe-open").forEach(row => row.classList.remove("swipe-open"));
    start.row.classList.add("swipe-open");
  }
  function bind(){
    if (bound) return;
    bound = true;
    on(root("add"), "click", openAdd);
    on(root("burger"), "click", () => { void refreshList(); });
    on(root("list"), "click", onListClick);
    on(root("list"), "touchstart", onTouchStart, { passive: true });
    on(root("list"), "touchend", onTouchEnd, { passive: true });
    on(root("name"), "input", validateName);
    on(root("agent"), "change", () => { fillModels(""); fillEfforts(""); });
    on(root("model"), "change", () => fillEfforts(""));
    on(root("save"), "click", () => { void save(); });
    on(root("cancel"), "click", () => {
      formGeneration++;
      editID = "";
      setBusy(false);
      closeSheets("genie-settings");
    });
    on(root("list_retry"), "click", () => { void refreshList(); });
    on(root("catalog_retry"), "click", () => { void refreshCatalog(); });
    void refreshList();
    void refreshCatalog();
  }
  function destroy(){
    if (!bound) return;
    bound = false;
    formGeneration++;
    ++listSeq; ++catalogSeq;
    popover.close();
    for (const cleanup of cleanups.splice(0)) cleanup();
  }
  function sheetsClosed(owner){
    if (owner === "genie-settings") return;
    formGeneration++;
    editID = "";
    saving = false;
  }
  return { bind, destroy, refreshList, refreshCatalog, openAdd, openEdit, save, sheetsClosed };
}
