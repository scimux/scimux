/* Genie command parsing and completion for the Find bar.
 *
 * The bar delegates fixed Find keys to find-query.js keyCompletion first. This
 * module adds only the dynamic Genie names and ask: alias to that vocabulary.
 */
import { keyCompletion } from "./find-query.js";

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
    return g ? { name: g.name, prompt, via: "default" } : null;
  }
  const name = normalizedGenies(genies).find((g) => g.name.toLowerCase() === token.toLowerCase());
  return name ? { name: name.name, prompt, via: "name" } : null;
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

export function genieBarAction(_state, _event) {
  return null;
}

export function genieFeedHTML(_state, _escape) {
  return "";
}
