function escChip(value){
  return String(value ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

export function splitRecommended(label){
  const text = String(label || "");
  const matched = text.match(/^(.*\S)\s+\((recommended)\)\s*$/i);
  return matched ? { label: matched[1], recommended: true } : { label: text, recommended: false };
}

export function questionChips(headers){
  if (!Array.isArray(headers) || headers.length === 0) return "";
  let seenOpen = false;
  return headers.map(header => {
    const open = !(header && header.answered);
    const state = !open ? "answered" : seenOpen ? "pending" : "current";
    if (open) seenOpen = true;
    return `<button type="button" class="qc-chip" data-state="${state}">${escChip(header && header.name)}</button>`;
  }).join("");
}

export function questionPosition(index, total){
  const n = Number(total) || 0;
  return n <= 1 ? "" : `${index} of ${n}`;
}
