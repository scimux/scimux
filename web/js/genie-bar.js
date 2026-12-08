/* Genie command parsing and completion for the Find bar.
 *
 * The bar delegates fixed Find keys to find-query.js keyCompletion first. This
 * module adds only the dynamic Genie names and ask: alias to that vocabulary.
 */
import { keyCompletion, reservedFindWord } from "./find-query.js";
import { esc as escDefault, md } from "./format.js";

function normalizedGenies(genies) {
  return Array.isArray(genies) ? genies.filter((g) => g && typeof g.name === "string" && g.name !== "") : [];
}

function defaultGenie(genies) {
  const defaults = normalizedGenies(genies).filter((g) => g.default === true);
  return defaults.length === 1 ? defaults[0] : null;
}

/* parseGenieCommand recognizes a complete first-token name: or ask: command.
   Unknown names and ordinary Find text remain untouched. */
export function parseGenieCommand(text, genies = []) {
  const match = /^\s*([A-Za-z][A-Za-z0-9]{1,15}):(.*)$/s.exec(String(text ?? ""));
  if (!match) return null;
  const token = match[1];
  const prompt = match[2].trim();
  if (token.toLowerCase() === "ask") {
    const g = defaultGenie(genies);
    return g ? { name: g.name, question: prompt, via: "default" } : null;
  }
  if (reservedFindWord(token)) return null;
  const name = normalizedGenies(genies).find((g) => g.name.toLowerCase() === token.toLowerCase());
  return name ? { name: name.name, question: prompt, via: "name" } : null;
}

/* genieNameCompletion extends U-10 with server-owned Genie names. A built-in
   key wins whenever find-query.js has a completion for the same prefix. */
export function genieNameCompletion(text, genies = []) {
  const s = String(text ?? "");
  const word = /\S*$/.exec(s)?.[0] || "";
  if (!word || /[:"“”]/.test(word)) return null;
  const before = s.slice(0, s.length - word.length);
  if (/"[^"”]*$|“[^”]*$/.test(before)) return null;
  if (keyCompletion(s)) return null;
  const low = word.toLowerCase();
  if ("ask".startsWith(low)) {
    const g = defaultGenie(genies);
    return g ? { key: "ask:", ghost: "ask:".slice(word.length), name: g.name, via: "default" } : null;
  }
  const matches = normalizedGenies(genies).filter((g) => g.name.toLowerCase().startsWith(low));
  if (matches.length !== 1) return null;
  const name = matches[0].name;
  const key = name + ":";
  return { key, ghost: key.slice(word.length), name, via: "name" };
}

/* Genie context stays in the visit's memory snapshot; this module never reads storage. */
export const GENIE_CONTEXT_LIMIT = 8000;

export function captureGenieContext(value = {}){
  const kind = ["selection", "section", "message", "draft"].includes(value.kind) ? value.kind : "draft";
  const snapshotText = String(value.snapshotText ?? value.text ?? "");
  const chars = Array.from(snapshotText);
  const limit = Number.isInteger(value.limit) && value.limit >= 0 ? value.limit : GENIE_CONTEXT_LIMIT;
  const clipped = chars.length > limit;
  const context = { kind, text: chars.slice(0, limit).join(""), clipped };
  if (clipped) context.snapshotText = snapshotText;
  if (value.note) context.note = String(value.note);
  if (value.section) context.section = String(value.section);
  if (value.chat) context.chat = String(value.chat);
  for (const key of ["noteId", "sectionId", "originalBody", "start", "end"]){
    if (value[key] !== undefined) context[key] = value[key];
  }
  if (value.selected === true || kind === "selection") context.selected = true;
  context.label = contextChipLabel(context, limit);
  context.displayLabel = clipped ? contextChipLabel({ ...context, clipped: false }, limit) : context.label;
  return context;
}

function contextChipLabel(context, limit = GENIE_CONTEXT_LIMIT){
  const cut = context.clipped ? ` (first ${limit.toLocaleString("en-US")} characters)` : "";
  if (context.kind === "selection") return `📝 Selection · ${context.note || "Note"} › ${context.section || "Section"}${cut}`;
  if (context.kind === "section") return `Section · ${context.note || "Note"} › ${context.section || "Section"}${cut}`;
  if (context.kind === "message") return `Message · ${context.chat || "Chat"}${cut}`;
  return `Draft${cut}`;
}

export function genieContextChip(context){ return context?.label || ""; }
export function plainSearchSeed(context){ return context?.kind === "selection" || context?.selected === true ? String(context.text || "") : ""; }

export function addContextToVisit(visit = {}, context){
  return { ...visit, context: context || null };
}

export function genieAskContext(context){
  if (!context) return undefined;
  const out = { kind: context.kind, text: context.text };
  for (const key of ["note", "section", "chat"]) if (context[key]) out[key] = context[key];
  return out;
}

/* Resolve the frozen context source from snapshots supplied by the app shell.
   DOM selection is read once by the caller; this helper does not store it. */
export function captureGenieContextFromSources({ activeElement, noteContext, selection, messageContext, draft = "", chat = "Chat" } = {}){
  if (noteContext) return noteContext;
  const selectedText = selection && !selection.isCollapsed ? String(selection.toString() || "") : "";
  if (selectedText){
    const anchor = selection.anchorNode?.nodeType === 1 ? selection.anchorNode : selection.anchorNode?.parentElement;
    const turn = anchor?.closest?.(".turn");
    if (turn) return { kind: "message", text: selectedText, chat, selected: true };
    if (activeElement?.id === "prompt" || activeElement?.closest?.("#prompt"))
      return { kind: "draft", text: selectedText, selected: true };
  }
  if (messageContext) return messageContext;
  return draft ? { kind: "draft", text: draft } : null;
}

/* genieBarAction handles primary actions; find-nav.js owns arrow navigation
   between the field and the rows. */
export function genieBarAction(state = {}, event = {}) {
  if (event.isComposing || state.composing) return null;
  const rows = Array.isArray(state.rows) ? state.rows : [];
  const selected = state.zone === "list" ? rows[state.selected] : null;
  if ((event.metaKey || event.ctrlKey) && !event.altKey && String(event.key).toLowerCase() === "c")
    return rows.some((row) => row.kind === "answer") ? "copy" : null;
  if (event.key === "Escape") {
    if (selected && selected.kind === "permission") return "deny";
    return state.busy ? "stop-close" : "close";
  }
  if (event.key !== "Enter") return null;
  if (state.zone === "list") {
    if (!selected) return null;
    if (selected.kind === "answer") return "copy";
    if (selected.kind === "permission") return "allow";
    if (selected.kind === "trust") return "trust";
    return null;
  }
  return !state.busy && String(state.question || "").trim() ? "ask" : null;
}

function permissionOption(options, kinds) {
  return (Array.isArray(options) ? options : []).find((option) => kinds.includes(option?.kind));
}

/* genieFeedHTML renders only final answer rows, one collapsed step disclosure,
   and the inline human actions already returned by the server. */
export function genieFeedHTML(state = {}, escape) {
  const e = escape || escDefault;
  const answers = Array.isArray(state.answers) ? state.answers : [];
  const actionRows = [];
  let row = answers.map((answer, i) => {
    const selected = state.zone === "list" && state.selected === i;
    const questionText = typeof answer?.question === "string" ? answer.question.trim() : "";
    const question = questionText
      ? `<div class="geniequestion">${e(questionText)}</div>` : "";
    return `<div class="genieanswergroup" role="group">${question}<div role="option" id="genie-answer-${i}" class="genieanswer bubble${selected ? " selected" : ""}" data-genie-row="${i}" tabindex="-1" aria-selected="${selected}">${md(answer?.text || "")}</div></div>`;
  }).join("");
  if (Number(state.steps) > 0) {
    const steps = Array.isArray(state.step_list) ? state.step_list : [];
    row += `<details class="geniesteps"><summary>Show steps (${Number(state.steps)})</summary>` +
      (steps.length ? `<ol>${steps.map((step) => `<li>${e(step?.title || step?.kind || "Step")}</li>`).join("")}</ol>` : "") + `</details>`;
  }
  const permission = state.pending_permission;
  if (permission) {
    const index = answers.length;
    const allow = permissionOption(permission.options, ["allow", "allow_always"]);
    const deny = permissionOption(permission.options, ["reject", "reject_always"]);
    const selected = state.zone === "list" && state.selected === index;
    actionRows.push(`<div class="genieactionrow geniepermission${selected ? " selected" : ""}" role="option" aria-selected="${selected}" data-genie-row="${index}" tabindex="-1">` +
      `<span>${e(state.name || "Genie")} wants to ${e(permission.title || "use a tool")}</span>` +
      `<button type="button" data-genie-allow="${e(allow?.key || "")}"${allow ? "" : " disabled"}>Allow</button>` +
      `<button type="button" data-genie-deny="${e(deny?.key || "")}"${deny ? "" : " disabled"}>Deny</button></div>`);
  }
  if (state.trust_needed) {
    const index = answers.length + actionRows.length;
    const selected = state.zone === "list" && state.selected === index;
    actionRows.push(`<div class="genieactionrow genietrust${selected ? " selected" : ""}" role="option" aria-selected="${selected}" data-genie-row="${index}" tabindex="-1">` +
      `<span>Claude asks to trust ${e(state.name || "the Genie")}’s folder</span>` +
      `<button type="button" data-genie-trust>Trust</button></div>`);
  }
  const pulse = state.busy || state.warming ? `<div class="genieprogress" aria-label="Working"></div>` : "";
  const status = state.status ? `<div class="geniestatus" role="status">${e(state.status)}</div>` : "";
  return pulse + status + `<div class="genieanswers" role="listbox" aria-label="${e(state.name || "Genie")} answers">${row}${actionRows.join("")}</div>`;
}
