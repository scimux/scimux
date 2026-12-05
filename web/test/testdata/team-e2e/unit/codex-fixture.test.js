import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const fixture = join(dirname(fileURLToPath(import.meta.url)), "..", "codex");

function runTurn(prompt, { decision = "", env = {}, threadCwd = "" } = {}) {
  const cwd = mkdtempSync(join(tmpdir(), "scimux-g6-codex-fixture-"));
  const counter = join(cwd, "counter");
  const requests = [
    { id: 1, method: "initialize", params: {} },
    { id: 2, method: "thread/start", params: threadCwd ? { cwd: threadCwd } : {} },
    { id: 3, method: "turn/start", params: { threadId: "synthetic-thread-1", input: [{ text: prompt }] } },
  ];
  if (decision) requests.push({ id: "synthetic-approval-1", result: { decision } });
  const child = spawnSync("python3", [fixture, "app-server", "--stdio"], {
    cwd,
    env: { ...process.env, SCIMUX_SYNTHETIC_COUNTER: counter, SCIMUX_SYNTHETIC_ONESHOT: "1", ...env },
    input: requests.map(request => JSON.stringify(request)).join("\n") + "\n",
    encoding: "utf8",
    timeout: 5000,
  });
  assert.equal(child.status, 0, `synthetic Codex fixture failed:
status=${child.status}
signal=${child.signal || "none"}
error=${child.error?.message || "none"}
stdout:
${child.stdout ?? ""}
stderr:
${child.stderr ?? ""}`);
  const frames = child.stdout.trim().split("\n").filter(Boolean).map(line => JSON.parse(line));
  const readCounter = suffix => {
    try { return readFileSync(counter + suffix, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse); }
    catch (error) { if (error.code === "ENOENT") return []; throw error; }
  };
  return { cwd, frames, dispatched: readCounter(""), attempts: readCounter(".attempts"), cleanup: () => rmSync(cwd, { recursive: true, force: true }) };
}

const completedItems = frames => frames.filter(frame => frame.method === "item/completed").map(frame => frame.params.item);

test("synthetic Codex fixture keeps its plain single-response default and counters", () => {
  const run = runTurn("ordinary synthetic prompt");
  try {
    const finals = completedItems(run.frames).filter(item => item.type === "agentMessage");
    assert.deepEqual(finals.map(item => item.text), ["Synthetic response 1"]);
    assert.deepEqual(run.dispatched, [{ method: "turn/start", text: "ordinary synthetic prompt" }]);
    assert.deepEqual(run.attempts, [{ method: "turn/start", text: "ordinary synthetic prompt" }]);
  } finally { run.cleanup(); }
});

test("synthetic Codex fixture can emit reasoning, a tool step, and a final answer", () => {
  const run = runTurn("[tool-step] count files");
  try {
    const items = completedItems(run.frames);
    assert.ok(items.some(item => item.type === "reasoning"), "the fixture emits a non-final reasoning item");
    assert.ok(items.some(item => item.type === "commandExecution" && item.command === "synthetic read"));
    assert.ok(items.some(item => item.type === "agentMessage" && item.text === "Synthetic response 1"));
  } finally { run.cleanup(); }
});

test("synthetic Codex fixture can emit multiple final alternatives", () => {
  const run = runTurn("[multiple-finals] compare choices");
  try {
    const finals = completedItems(run.frames).filter(item => item.type === "agentMessage");
    assert.deepEqual(finals.map(item => item.text), ["Synthetic response 1 · option A", "Synthetic response 1 · option B"]);
  } finally { run.cleanup(); }
});

test("synthetic Codex fixture emits provider-shaped progress, a tool, then final alternatives", () => {
  const run = runTurn("[progress-tool-finals] inspect the sample");
  try {
    const items = completedItems(run.frames);
    assert.deepEqual(items.map(item => item.type), ["agentMessage", "commandExecution", "agentMessage", "agentMessage"]);
    assert.equal(items[0].text, "Synthetic progress commentary.");
    assert.deepEqual(items.slice(2).map(item => item.text), ["Synthetic completed answer A.", "Synthetic completed answer B."]);
  } finally { run.cleanup(); }
});

test("synthetic Codex write approval waits for and follows Allow or Deny", () => {
  for (const [decision, outcome] of [["accept", "allowed"], ["decline", "denied"]]) {
    const run = runTurn("[write-permission] make a change", { decision });
    try {
      assert.ok(run.frames.some(frame => frame.method === "item/fileChange/requestApproval"), "fixture requests a write approval");
      const finals = completedItems(run.frames).filter(item => item.type === "agentMessage");
      assert.equal(finals.at(-1)?.text, `Synthetic write ${outcome}.`);
      assert.equal(completedItems(run.frames).some(item => item.type === "fileChange"), decision === "accept");
    } finally { run.cleanup(); }
  }
});

test("synthetic Codex fixture can return controlled text and an owned synthetic image", () => {
  const text = runTurn("ordinary prompt", { env: { SCIMUX_SYNTHETIC_ANSWER: "Exact synthetic answer for rendering." } });
  try {
    assert.ok(completedItems(text.frames).some(item => item.type === "agentMessage" && item.text === "Exact synthetic answer for rendering."));
  } finally { text.cleanup(); }
  const image = runTurn("[image-answer] show chart");
  try {
    assert.ok(completedItems(image.frames).some(item => item.type === "agentMessage" && item.text.includes("![Synthetic chart](synthetic-answer.svg)")));
    assert.match(readFileSync(join(image.cwd, "synthetic-answer.svg"), "utf8"), /<svg[\s>]/);
  } finally { image.cleanup(); }
});

test("synthetic Codex answer assets include a valid raster and real text-file bytes", () => {
  const run = runTurn("[asset-answer] show the sample assets");
  try {
    const answer = completedItems(run.frames).find(item => item.type === "agentMessage")?.text || "";
    assert.match(answer, /!\[Synthetic raster\]\(synthetic-answer\.png\)/);
    assert.match(answer, /\[Synthetic notes\]\(synthetic-answer\.txt\)/);
    const png = readFileSync(join(run.cwd, "synthetic-answer.png"));
    assert.equal(png.subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    assert.equal(readFileSync(join(run.cwd, "synthetic-answer.txt"), "utf8"), "Synthetic text asset for rendering.\n");
  } finally { run.cleanup(); }
});

test("synthetic Codex fixture writes answer assets into thread/start cwd", () => {
  const root = mkdtempSync(join(tmpdir(), "scimux-g6-codex-cwd-"));
  const threadCwd = join(root, "private-genie-scratch");
  const counter = join(root, "counter");
  const requests = [
    { id: 1, method: "initialize", params: {} },
    { id: 2, method: "thread/start", params: { cwd: threadCwd } },
    { id: 3, method: "turn/start", params: { threadId: "synthetic-thread-1", input: [{ text: "[asset-answer] render assets" }] } },
  ];
  try {
    const child = spawnSync("python3", [fixture, "app-server", "--stdio"], {
      cwd: root, env: { ...process.env, SCIMUX_SYNTHETIC_COUNTER: counter, SCIMUX_SYNTHETIC_ONESHOT: "1" },
      input: requests.map(request => JSON.stringify(request)).join("\n") + "\n",
      encoding: "utf8", timeout: 5000,
    });
    assert.equal(child.status, 0, `synthetic Codex fixture failed:
status=${child.status}
signal=${child.signal || "none"}
error=${child.error?.message || "none"}
stdout:
${child.stdout ?? ""}
stderr:
${child.stderr ?? ""}`);
    const answer = child.stdout.trim().split("\n").map(JSON.parse)
      .find(frame => frame.method === "item/completed" && frame.params.item.type === "agentMessage");
    assert.match(answer.params.item.text, /Synthetic raster/);
    assert.match(readFileSync(join(threadCwd, "synthetic-answer.txt"), "utf8"), /Synthetic text asset/);
    assert.equal(readFileSync(join(threadCwd, "synthetic-answer.png"))[0], 0x89);
    assert.throws(() => readFileSync(join(root, "synthetic-answer.txt")), { code: "ENOENT" });
  } finally { rmSync(root, { recursive: true, force: true }); }
});


test("synthetic Codex fixture acknowledges an interrupt during a held turn and accepts the next question", () => {
  const cwd = mkdtempSync(join(tmpdir(), "scimux-g6-codex-interrupt-"));
  const counter = join(cwd, "counter");
  const requests = [
    { id: 1, method: "initialize", params: {} },
    { id: 2, method: "thread/start", params: {} },
    { id: 3, method: "turn/start", params: { threadId: "synthetic-thread-1", input: [{ text: "[hold-interrupt] first question" }] } },
    { id: 4, method: "turn/interrupt", params: { threadId: "synthetic-thread-1", turnId: "synthetic-turn-1" } },
    { id: 5, method: "turn/start", params: { threadId: "synthetic-thread-1", input: [{ text: "after interrupt" }] } },
  ];
  try {
    const child = spawnSync("python3", [fixture, "app-server", "--stdio"], {
      cwd, env: { ...process.env, SCIMUX_SYNTHETIC_COUNTER: counter, SCIMUX_SYNTHETIC_ONESHOT: "1" },
      input: requests.map(request => JSON.stringify(request)).join("\n") + "\n",
      encoding: "utf8", timeout: 5000,
    });
    assert.equal(child.status, 0, `synthetic Codex fixture failed:
status=${child.status}
signal=${child.signal || "none"}
error=${child.error?.message || "none"}
stdout:
${child.stdout ?? ""}
stderr:
${child.stderr ?? ""}`);
    const frames = child.stdout.trim().split("\n").filter(Boolean).map(line => JSON.parse(line));
    assert.ok(frames.some(frame => frame.method === "turn/completed" && frame.params.turn.status === "interrupted"));
    assert.ok(frames.some(frame => frame.method === "item/completed" && frame.params.item.type === "agentMessage" && frame.params.item.text === "Synthetic response 2"));
    assert.deepEqual(readFileSync(counter + ".controls", "utf8").trim().split("\n").map(JSON.parse), [{ method: "turn/interrupt" }]);
  } finally { rmSync(cwd, { recursive: true, force: true }); }
});
