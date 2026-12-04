/* Genie context stays in the visit's memory snapshot; this module never reads storage. */
export const GENIE_CONTEXT_LIMIT = 8000;

export function captureGenieContext(value = {}){
  const kind = ["selection", "section", "message", "draft"].includes(value.kind) ? value.kind : "draft";
  const chars = Array.from(String(value.text ?? ""));
  const limit = Number.isInteger(value.limit) && value.limit >= 0 ? value.limit : GENIE_CONTEXT_LIMIT;
  const clipped = chars.length > limit;
  const context = {
    kind,
    text: chars.slice(0, limit).join(""),
    clipped,
  };
  if (value.note) context.note = String(value.note);
  if (value.section) context.section = String(value.section);
  if (value.chat) context.chat = String(value.chat);
  context.label = contextChipLabel(context, limit);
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

export function plainSearchSeed(context){ return context?.kind === "selection" ? String(context.text || "") : ""; }

export function addContextToVisit(visit = {}, context){
  return { ...visit, context: context || null };
}
