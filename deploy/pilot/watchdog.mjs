// Separate container on the pilot network. Relay only the two monitored
// endpoints so the assertions count the real watchdog's samples.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { once } from "node:events";

let firstMiss;
let misses = 0;
let good = 0;
let attempts = 0;
let alertSample;
let recovered = false;
const started = performance.now();
const elapsed = () => Math.round((performance.now() - started) / 1000);

const server = createServer(async (req, res) => {
  if (req.method === "POST" && req.url === "/hook") {
    let body = "";
    for await (const chunk of req) body += chunk;
    const event = JSON.parse(body);
    assert.equal(event.topic, "certflow.availability");
    assert.ok(Math.abs(Date.parse(event.time) - Date.now()) < 10000);
    attempts++;
    if (attempts <= 2) {
      assert.equal(event.status, "failed");
      assert.equal(good, 0);
      // The first tick exactly at three minutes can arrive a fraction early.
      if (attempts === 1) {
        assert.ok(misses === 7 || misses === 8, "expected an alert within one sampling interval");
        alertSample = misses;
      } else {
        assert.equal(misses, alertSample + 1, "expected retry on next tick");
      }
      assert.ok(performance.now() - firstMiss >= 179000, "premature outage alert");
      res.writeHead(attempts === 1 ? 503 : 204).end();
      console.log(elapsed(), "failed attempt", attempts, "response", res.statusCode);
    } else {
      assert.equal(attempts, 3, "duplicate alert");
      assert.equal(event.status, "recovered");
      assert.equal(good, 2, "expected two healthy observations before recovery");
      recovered = true;
      res.writeHead(204).end();
      console.log(elapsed(), "recovery accepted after two healthy observations");
    }
    return;
  }
  assert.ok(req.method === "GET" && ["/readyz", "/metrics"].includes(req.url));
  let text;
  try {
    const upstream = await fetch("http://control-plane:8080" + req.url, {
      signal: AbortSignal.timeout(3000),
      redirect: "error",
    });
    if (!upstream.ok) throw Error("control plane unavailable");
    text = await upstream.text();
  } catch {
    assert.ok(!recovered, "control plane failed again after recovery");
    firstMiss ??= performance.now();
    good = 0;
    misses++;
    console.log(elapsed(), "miss", misses);
    res.writeHead(503).end();
    if (misses === alertSample + 2) {
      assert.equal(attempts, 2, "failed webhook was not retried");
      // Keep the service down for one further tick after the successful delivery.
      setTimeout(() => {
        assert.equal(attempts, 2);
        console.log("START_CONTROL");
      }, 2000);
    }
    return;
  }
  if (req.url === "/metrics") {
    const heartbeat = Number(text.match(/^certflow_heartbeat_timestamp_seconds (\S+)$/m)?.[1]);
    assert.ok(Math.abs(Date.now() / 1000 - heartbeat) < 120, "missing or stale heartbeat");
    good++;
    if (!misses && good === 1) console.log("STOP_CONTROL");
    if (recovered && good === 3) {
      setTimeout(() => {
        assert.equal(attempts, 3);
        console.log("WATCHDOG_PASS");
        watcher.kill();
      }, 2000);
    }
  }
  res.writeHead(200).end(text);
});
server.listen(0, "127.0.0.1");
await once(server, "listening");
const url = "http://127.0.0.1:" + server.address().port;
const watcher = spawn("/pilot-watchdog", [], {
  env: { CERTFLOW_WATCH_URL: url, CERTFLOW_WATCH_WEBHOOK: url + "/hook" },
  stdio: "inherit",
});
const [, signal] = await once(watcher, "exit");
assert.ok(recovered && attempts === 3 && signal === "SIGTERM", "watchdog stopped early");
server.close();
