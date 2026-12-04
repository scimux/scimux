import test from "node:test";
import assert from "node:assert/strict";

import { jumpAddressDecision } from "../js/jump-address.js";

test("shared jump resolution retains live, archived and unavailable address outcomes", () => {
  const live = jumpAddressDecision(
    { node: "live", uid: "uid-live", turnTime: "time", text: "match", segment: 2, record: 3, textPrefix: true },
    id => id === "live",
  );
  assert.equal(live.kind, "live");
  assert.deepEqual(live.pendingJump, {
    node: "live", uid: "uid-live", turnTime: "time", text: "match", segment: 2, record: 3, textPrefix: true,
  });

  const liveDefaults = jumpAddressDecision({ node: "live", textPrefix: true }, () => true);
  assert.equal(liveDefaults.pendingJump.turnTime, "");
  assert.equal(liveDefaults.pendingJump.text, "");
  assert.equal(liveDefaults.pendingJump.uid, "");
  assert.equal(liveDefaults.pendingJump.textPrefix, true);

  assert.deepEqual(jumpAddressDecision({ uid: "uid-archived", segment: 4, record: 5, turnTime: "at" }, null), {
    kind: "archived", uid: "uid-archived", segment: 4, record: 5, turnTime: "at",
  });
  assert.deepEqual(jumpAddressDecision({ uid: "uid-without-time" }, null), {
    kind: "archived", uid: "uid-without-time", segment: undefined, record: undefined, turnTime: "",
  });
  assert.deepEqual(jumpAddressDecision({ text: "only" }, () => null), { kind: "fail" });
  assert.deepEqual(jumpAddressDecision(undefined, () => true), { kind: "fail" });
});
