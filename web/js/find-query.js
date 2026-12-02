/* find-query.js — G6 red stub: every export returns a zero value. */
export const CODES = Object.freeze({
  inputTooLong: "input_too_long", tooManyTokens: "too_many_tokens", termsTooLong: "terms_too_long",
  unsupportedValue: "unsupported_value", noCurrentChat: "no_current_chat", invalidDate: "invalid_date",
  outOfRange: "out_of_range", reversedRange: "reversed_range", duplicateBound: "duplicate_bound",
  duplicateScope: "duplicate_scope", ambiguousPrecision: "ambiguous_precision",
});
export const MAX_INPUT = 256;
export const MAX_TOKENS = 8;
export const MAX_TERMS = 128;
export const MAX_RELATIVE = 9999;
export const MAX_SUGGESTIONS = 8;
export function classifyTime() { return {}; }
export function lexFind() { return { terms: "", kinds: [], formats: [], scope: { kind: "none", title: "", quoted: false }, tokens: [], corrections: [] }; }
export function removeToken(input) { return input; }
export function editToken(input) { return input; }
export function buildToken() { return ""; }
export function chooserCommit(input) { return input; }
export function chooserRequest() { return null; }
export function chooserOptions() { return []; }
export function intervalLabel() { return ""; }
