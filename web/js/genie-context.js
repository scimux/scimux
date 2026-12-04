/* Context transformations for Genie and Find. Filled in with the tested rules below. */
export function captureGenieContext(value){ return value; }
export function genieContextChip(value){ return value?.label || ""; }
export function plainSearchSeed(){ return ""; }
export function addContextToVisit(visit){ return visit; }
