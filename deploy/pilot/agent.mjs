// One disposable Linux container. Keep the site online while stopping
// just the HTTPS listener used by the device to reach the real Console.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { randomUUID, X509Certificate } from "node:crypto";
import { once } from "node:events";
import { chownSync, mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { createServer } from "node:https";
import { setTimeout as sleep } from "node:timers/promises";

const web = "http://console:3000";
const host = "agent.example.test";
const started = performance.now();
const elapsed = () => Math.round((performance.now() - started) / 1000);
const tls = (name) => ({ key: readFileSync("/" + name + ".key"), cert: readFileSync("/" + name + ".pem") });
const siteTLS = tls("site");
const consoleTLS = tls("console");
const fingerprint = new X509Certificate(siteTLS.cert).fingerprint256.replaceAll(":", "").toLowerCase();
const state = "/tmp/device/agent.json";
mkdirSync("/tmp/device", { mode: 0o700 });
const uid = 20001;
for (const key of ["/site.key", "/console.key"]) {
  const file = statSync(key);
  assert.ok(file.uid !== uid && (file.mode & 0o077) === 0, "TLS key accessible to Agent");
}
chownSync("/tmp/device", uid, uid);
writeFileSync("/tmp/roots.pem", Buffer.concat([siteTLS.cert, consoleTLS.cert]), { mode: 0o644 });

async function listen(server, port = 0) {
  server.listen(port, "127.0.0.1");
  await once(server, "listening");
  return server.address().port;
}

const site = createServer(siteTLS);
let handshakes = 0;
site.on("secureConnection", (socket) => {
  assert.equal(socket.servername, host);
  handshakes++;
});
const port = await listen(site);
let lastStatus;
const gateway = createServer(consoleTLS, async (req, res) => {
  assert.equal(req.method, "POST");
  assert.equal(req.url, "/api/agent/v1");
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  const response = await fetch(web + req.url, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      "x-agent-signature": req.headers["x-agent-signature"],
      "x-agent-next": req.headers["x-agent-next"] ?? "",
    },
    body: Buffer.concat(chunks),
    redirect: "error",
    signal: AbortSignal.timeout(8000),
  });
  lastStatus = response.status;
  res.writeHead(response.status, { connection: "close" }).end(Buffer.from(await response.arrayBuffer()));
});
const gatewayPort = await listen(gateway);

let cookie;
async function request(data, status = data ? 204 : 200, path = "/api/agents") {
  const r = await fetch(web + path, {
    method: data ? "POST" : "GET",
    headers: { "content-type": "application/json", ...(cookie && { cookie }) },
    body: data && JSON.stringify(data),
    signal: AbortSignal.timeout(8000),
    redirect: "error",
  });
  assert.equal(r.status, status, path + " returned " + r.status);
  return r;
}

const login = await request({ email: "owner@example.test", password: process.env.PILOT_PASSWORD }, 200, "/api/auth/login/password");
cookie = login.headers.getSetCookie().find((s) => s.startsWith("certflow_session="))?.split(";")[0];
assert.ok(cookie, "owner login failed");
const { id, code } = await (await request({ action: "invite", name: "Linux", host, port }, 201)).json();
const { certificates } = await (await request()).json();
const certificate = certificates.find((c) => c.name === host)?.id;
assert.ok(certificate);
async function read() {
  const { agents } = await (await request()).json();
  assert.equal(agents.length, 1);
  assert.equal(agents[0].id, id);
  return agents[0];
}

let retries = 0;
function start(action, args = []) {
  const proc = spawn("/pilot-agent", ["-state", state, "-ca", "/tmp/roots.pem", ...args, action], {
    uid, gid: uid, env: {}, stdio: ["pipe", "ignore", "pipe"],
  });
  proc.stdin.end(action === "enroll" ? code : "");
  proc.stderr.setEncoding("utf8");
  proc.stderr.on("data", (line) => {
    if (line.includes("Retrying in 30 seconds")) retries++;
  });
  return { proc, done: once(proc, "close") };
}

let running;
async function waitFor(label, seconds, predicate) {
  const deadline = performance.now() + seconds * 1000;
  do {
    assert.equal(running.proc.exitCode, null, "Agent exited during " + label);
    assert.equal(running.proc.signalCode, null);
    const agent = await read();
    if (predicate(agent)) return agent;
    await sleep(1000);
  } while (performance.now() < deadline);
  throw Error("Timed out waiting for " + label);
}

async function stop() {
  assert.ok(running.proc.kill("SIGTERM"));
  assert.deepEqual(await running.done, [0, null]);
  running = undefined;
}

async function queue() {
  const data = { action: "check", id, certificate, request: randomUUID() };
  await request(data);
  const { check } = await read();
  assert.equal(check.state, "queued");
  assert.ok(check.id);
  await request(data);
  assert.equal((await read()).check.id, check.id);
  return check.id;
}

async function verified(checkId, seconds) {
  const a = await waitFor("verified receipt", seconds, (a) => a.check?.state === "verified");
  assert.equal(a.status, "online");
  assert.equal(a.generation, 2);
  assert.equal(a.check.id, checkId);
  assert.equal(a.check.current, true);
  assert.equal(a.check.expected, fingerprint);
  assert.equal(a.check.observed, fingerprint);
  assert.ok(a.check.finished);
}

const timeout = setTimeout(() => { throw Error("Agent pilot timed out"); }, 200000);
try {
  const origin = "https://127.0.0.1:" + gatewayPort;
  assert.deepEqual(await start("enroll", ["-origin", origin, "-host", host, "-port", String(port)]).done, [0, null]);
  assert.equal((await read()).generation, 1);
  assert.deepEqual(await start("rotate").done, [0, null]);
  assert.equal(statSync(state).mode & 0o777, 0o600);
  const rotated = await read();
  assert.equal(rotated.generation, 2);
  assert.equal(rotated.observed, fingerprint);
  running = start("run");
  const online = await waitFor("first poll", 15, (a) => a.status === "online" && a.seen !== rotated.seen);
  await new Promise((resolve) => gateway.close(resolve));
  const disconnected = performance.now();
  const initial = handshakes;
  console.log(elapsed(), "Agent enrolled, rotated and polling. Console link down");
  const offline = await waitFor("offline", 110, (a) => a.status === "offline");
  assert.equal(offline.seen, online.seen);
  assert.ok(performance.now() - disconnected >= 88000, "premature offline status");
  assert.ok(retries >= 2 && handshakes >= initial + 2);
  const queued = await queue();
  console.log(elapsed(), "Agent offline after", retries, "failed polls. Restoring Console link");
  await listen(gateway, gatewayPort);
  await verified(queued, 45);
  console.log(elapsed(), "Agent reconnected and verified queued certificate");
  await stop();
  const next = await queue();
  running = start("run");
  await verified(next, 15);
  await stop();
  const pending = await queue();
  await request({ action: "disable", id });
  assert.deepEqual(await start("once").done, [1, null]);
  assert.equal(lastStatus, 403);
  const disabled = await read();
  assert.equal(disabled.status, "disabled");
  assert.equal(disabled.check.id, pending);
  assert.equal(disabled.check.state, "cancelled");
  assert.ok(disabled.check.finished);
  console.log(elapsed(), "Agent restart verified. Disabled identity rejected and pending check cancelled");
} finally {
  clearTimeout(timeout);
  running?.proc.kill("SIGKILL");
  gateway.close();
  site.close();
}
