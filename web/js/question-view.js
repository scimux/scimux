/* Question-card view helpers: Recommended split, header chips, and "i of n".
   Display only. This module does not raise attention and does not send a key.
   Pane text only describes a question. It never creates attention. */

function escChip(value){
  return String(value ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

/* splitRecommended separates a trailing "(Recommended)" marker for display.
   A label that is only the marker, or that uses the word in the middle, stays
   whole. The answer still uses the option id. */
export function splitRecommended(label){
  const text = String(label || "");
  const matched = text.match(/^(.*\S)\s+\((recommended)\)\s*$/i);
  return matched ? { label: matched[1], recommended: true } : { label: text, recommended: false };
}

/* questionChips renders header names as text, not controls. Current is the
   first unanswered header. Later open headers are pending. The aria-label
   names the state, for example "Size, answered". */
export function questionChips(headers){
  if (!Array.isArray(headers) || headers.length === 0) return "";
  let seenOpen = false;
  return headers.map(header => {
    const open = !(header && header.answered);
    const state = !open ? "answered" : seenOpen ? "pending" : "current";
    if (open) seenOpen = true;
    const name = escChip(header && header.name);
    const label = escChip(`${header && header.name ? header.name : ""}, ${state}`);
    return `<span class="qc-chip" data-state="${state}" aria-label="${label}">${name}</span>`;
  }).join("");
}

/* questionPosition is "i of n" when more than one question is shown, and
   empty otherwise. */
export function questionPosition(index, total){
  const n = Number(total) || 0;
  return n <= 1 ? "" : `${index} of ${n}`;
}
