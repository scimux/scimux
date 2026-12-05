import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, readFile, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const fixture = path.join(root, "claude");

test("synthetic Claude final metadata and /clear stay model-free", async () => {
  const cwd = await mkdtemp(path.join(tmpdir(), "scimux-claude-fixture-"));
  try {
    const home = path.join(cwd, "home");
    const projects = path.join(home, ".claude", "projects", "-synthetic");
    const settings = path.join(cwd, "settings.json");
    const counter = path.join(cwd, "counter.jsonl");
    const hookLog = path.join(cwd, "hooks.jsonl");
    await mkdir(projects, { recursive: true });
    const hook = { hooks: [{ command: `cat >> '${hookLog}'; printf '\\n' >> '${hookLog}'` }] };
    await writeFile(settings, JSON.stringify({ hooks: { SessionStart: [hook], Stop: [hook] } }));

    const py = String.raw`
import os,pty,select,signal,subprocess,sys,time
pid,fd=pty.fork()
if pid==0:
 os.execv(sys.executable,[sys.executable,sys.argv[1],'--session-id','synthetic-session','--settings',sys.argv[2]])
def until(needle,timeout=8):
 data=b'';end=time.monotonic()+timeout
 while needle not in data and time.monotonic()<end:
  ready,_,_=select.select([fd],[],[],0.1)
  if ready:
   try:data+=os.read(fd,4096)
   except OSError:break
 if needle not in data:raise RuntimeError('timed out waiting for '+repr(needle)+': '+repr(data))
 return data
try:
 until(b'Synthetic Claude ready')
 os.write(fd,b'first question\r');first=until(b'Synthetic response 1')
 os.write(fd,b'/clear\r');clear=until(b'Synthetic Claude ready')
 os.write(fd,b'second question\r');second=until(b'Synthetic response 2')
 print('first='+first.decode('utf-8','replace'))
 print('clear='+clear.decode('utf-8','replace'))
 print('second='+second.decode('utf-8','replace'))
finally:
 try:os.kill(pid,signal.SIGTERM)
 except ProcessLookupError:pass
 try:os.waitpid(pid,0)
 except ChildProcessError:pass
`;
    const run = spawnSync("python3", ["-c", py, fixture, settings], {
      cwd,
      encoding: "utf8",
      timeout: 15000,
      env: { ...process.env, HOME: home, SCIMUX_SYNTHETIC_COUNTER: counter },
    });
    assert.equal(run.status, 0, `synthetic Claude fixture failed:
status=${run.status}
signal=${run.signal || "none"}
error=${run.error?.message || "none"}
stdout:
${run.stdout ?? ""}
stderr:
${run.stderr ?? ""}`);
    assert.match(run.stdout, /Synthetic response 1/);
    assert.match(run.stdout, /Synthetic response 2/);
    const attempts = (await readFile(`${counter}.attempts`, "utf8")).trim().split("\n").map(JSON.parse);
    const counted = (await readFile(counter, "utf8")).trim().split("\n").map(JSON.parse);
    assert.deepEqual(attempts.map(({ text }) => text), ["first question", "second question"]);
    assert.deepEqual(counted.map(({ text }) => text), ["first question", "second question"]);
    const hookEvents = (await readFile(hookLog, "utf8")).trim().split("\n").map(JSON.parse);
    const clearSession = hookEvents.find(event => event.source === "clear")?.session_id;
    assert.match(clearSession || "", /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i,
      "the synthetic clear starts a fresh Claude session with an accepted UUID");
    assert.notEqual(clearSession, "synthetic-session");

    const transcripts = (await readdir(projects)).filter((name) => name.endsWith(".jsonl"));
    assert.equal(transcripts.length, 2, "clear starts a fresh native transcript without a model turn");
    for (const name of transcripts) {
      const records = (await readFile(path.join(projects, name), "utf8"))
        .trim().split("\n").map(JSON.parse);
      const answers = records.filter((row) => row.type === "assistant");
      assert.equal(answers.length, 1);
      assert.equal(answers[0].message.stop_reason, "end_turn");
    }
  } finally {
    await rm(cwd, { recursive: true, force: true });
  }
});

test("GENIE_TERMINAL_MARKER emits an independent synthetic provider failure record", async () => {
  const cwd = await mkdtemp(path.join(tmpdir(), "scimux-claude-terminal-"));
  try {
    const home = path.join(cwd, "home");
    const projects = path.join(home, ".claude", "projects", "-synthetic");
    const settings = path.join(cwd, "settings.json");
    const counter = path.join(cwd, "counter.jsonl");
    await mkdir(projects, { recursive: true });
    const hook = { hooks: [{ command: "cat >/dev/null" }] };
    await writeFile(settings, JSON.stringify({ hooks: { SessionStart: [hook], Stop: [hook] } }));
    const py = String.raw`
import os,pty,select,signal,subprocess,sys,time
pid,fd=pty.fork()
if pid==0: os.execv(sys.executable,[sys.executable,sys.argv[1],'--session-id','synthetic-terminal','--settings',sys.argv[2]])
def until(needle,timeout=8):
 data=b'';end=time.monotonic()+timeout
 while needle not in data and time.monotonic()<end:
  ready,_,_=select.select([fd],[],[],0.1)
  if ready:
   try:data+=os.read(fd,4096)
   except OSError:break
 if needle not in data:raise RuntimeError('timed out waiting for '+repr(needle)+': '+repr(data))
 return data
try:
 until(b'Synthetic Claude ready')
 os.write(fd,b'inspect SYNTHETIC-LIMIT\r')
 until(b'Synthetic provider limit')
finally:
 try:os.kill(pid,signal.SIGTERM)
 except ProcessLookupError:pass
 try:os.waitpid(pid,0)
 except ChildProcessError:pass
`;
    const run = spawnSync("python3", ["-c", py, fixture, settings], {
      cwd, encoding: "utf8", timeout: 15000,
      env: { ...process.env, HOME: home, SCIMUX_SYNTHETIC_COUNTER: counter, GENIE_TERMINAL_MARKER: "SYNTHETIC-LIMIT" },
    });
    assert.equal(run.status, 0, `synthetic Claude fixture failed:
status=${run.status}
signal=${run.signal || "none"}
error=${run.error?.message || "none"}
stdout:
${run.stdout ?? ""}
stderr:
${run.stderr ?? ""}`);
    const attempts = (await readFile(`${counter}.attempts`, "utf8")).trim().split("\n").map(JSON.parse);
    assert.deepEqual(attempts.map(({ text }) => text), ["inspect SYNTHETIC-LIMIT"]);
    const [name] = (await readdir(projects)).filter(entry => entry.endsWith(".jsonl"));
    const records = (await readFile(path.join(projects, name), "utf8")).trim().split("\n").map(JSON.parse);
    const error = records.at(-1);
    assert.equal(error.type, "assistant");
    assert.equal(error.isApiErrorMessage, true);
    assert.equal(error.error, "rate_limit");
    assert.equal(error.message.stop_reason, "stop_sequence");
    assert.equal(records.some(row => row.message?.stop_reason === "end_turn"), false, "the failure is not a successful final answer");
  } finally {
    await rm(cwd, { recursive: true, force: true });
  }
});
