/* Shared durable-address resolution used by Find and Bookmarks. */

/**
 * Decide how to resolve a jump address.
 * Returns { kind: "live"|"archived"|"fail", pendingJump?, uid?, segment?, record?, turnTime? }.
 */
export function jumpAddressDecision(a, nodeById){
  if (a && a.node && typeof nodeById === "function" && nodeById(a.node)){
    return {
      kind: "live",
      pendingJump: {
        node: a.node,
        turnTime: a.turnTime || "",
        text: a.text || "",
        uid: a.uid || "",
        segment: a.segment,
        record: a.record,
        ...(a.textPrefix ? { textPrefix: true } : {}),
      },
    };
  }
  if (a && a.uid){
    return {
      kind: "archived",
      uid: a.uid,
      segment: a.segment,
      record: a.record,
      turnTime: a.turnTime || "",
    };
  }
  return { kind: "fail" };
}
