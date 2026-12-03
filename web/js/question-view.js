/* Question-card view helpers: Recommended split, header chips, and "i of n".
   Display only. This module does not raise attention and does not send a key. */

export function splitRecommended(label){
  return { label: String(label || ""), recommended: false };
}

export function questionChips(headers){
  return "";
}

export function questionPosition(index, total){
  return "";
}
