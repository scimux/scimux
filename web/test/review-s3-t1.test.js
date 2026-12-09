/* T1: the lane picker notice is true for a chat moved into a shared lane. */
import test from "node:test";
import assert from "node:assert/strict";
import { laneShareNotice } from "../js/lane-picker.js";

test("T1 laneShareNotice names the next message for from-now and the start for all history", () => {
  const people = [{ seat: "seat-1" }];
  const fromNow = laneShareNotice({ state: "active", scope: "from_now", members: people }, "Lab");
  const all = laneShareNotice({ state: "active", scope: "all", members: people }, "Lab");
  assert.equal(fromNow, "This lane is shared with 1 person on Lab. This chat is shared from its next message on.");
  assert.equal(all, "This lane is shared with 1 person on Lab. This chat will be shared as soon as it starts.");
});
