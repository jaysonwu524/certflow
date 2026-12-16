// Run inside the published Console. No host ports or external services needed.
import assert from "node:assert/strict";
import { setTimeout as sleep } from "node:timers/promises";

const phase = process.argv[2];
const workspacePhase = ["previous", "migrated", "restored_rc1", "candidate"].includes(phase);
const web = "http://127.0.0.1:3000";
const control = "http://control-plane:8080";
const email = "admin@example.test";
const owner = "owner@example.test";

async function request(path, { cookie, data, status = 200, method = data ? "POST" : "GET" } = {}) {
  const base = path.startsWith("/api/v1/") ? control : web;
  const response = await fetch(base + path, {
    redirect: "manual",
    signal: AbortSignal.timeout(10000),
    headers: { "Content-Type": "application/json", ...(cookie && { cookie }) },
    method,
    body: data && JSON.stringify(data),
  });
  assert.equal(response.status, status, path + " returned " + response.status);
  return response;
}

for (const url of [control + "/healthz", control + "/readyz", web + "/login"]) {
  for (let attempt = 0; ; attempt++) {
    try {
      const r = await fetch(url, { signal: AbortSignal.timeout(3000), redirect: "manual" });
      await r.body?.cancel();
      if (r.status === 200) break;
    } catch {
      // The two processes are starting concurrently.
    }
    if (attempt >= 45) throw Error(url + " did not become ready");
    await sleep(1000);
  }
}

async function login(email, password, role) {
  const r = await request("/api/auth/login/password", { data: { email, password } });
  const cookie = r.headers.getSetCookie().find((item) => item.startsWith("certflow_session="))?.split(";")[0];
  assert.ok(cookie, "missing Console session cookie");
  const me = await (await request("/api/auth/me", { cookie })).json();
  assert.equal(me.email, email);
  assert.equal(me.role, role);
  return cookie;
}

// Only the disposable database upgraded through rc.1 receives cost inputs.
async function checkCosts(report, admin, ownerCookie) {
  const path = "/api/admin/operations";
  const month = report.cost.month;
  const cost = { month, fixed: 20000, variable: 0, minutes: 90, hourly: 4000 };
  const save = (cookie, data, status) =>
    request(path + "/cost", { cookie, method: "PUT", data, status });
  if (phase === "previous") {
    assert.equal(report.cost.revision, 0);
    assert.equal(report.cost.sources, undefined);
    await save(admin, cost, 204);
    await request(path + "/reviews", {
      cookie: admin, status: 204,
      data: {
        month, offer: "pilot", benefits: "Managed TLS", metric: "sites",
        free: 3, price: 3900, objection: "none", incidents: "unknown", decision: "observe",
      },
    });
    return;
  }
  const review = async () => {
    const { items } = await (await request(path + "/reviews", { cookie: admin })).json();
    assert.equal(items.length, 1);
    assert.equal(items[0].input.offer, "pilot");
    assert.equal(items[0].input.month, month);
    assert.equal(items[0].cost.total, 26000);
    return items[0].cost;
  };
  if (phase === "restored_rc1") {
    assert.equal(report.cost.revision, 1);
    assert.equal(report.cost.total, 26000);
    assert.equal(report.cost.sources, undefined);
    assert.equal((await review()).sources, undefined);
    return;
  }
  const unknown = { fixed: "", variable: "", minutes: "", hourly: "" };
  assert.deepEqual(report.cost.sources, unknown);
  assert.ok(Number.isFinite(Date.parse(report.activation.entryStartedAt)));
  assert.deepEqual(report.activation.entries, []);
  if (phase === "candidate") {
    assert.equal(report.cost.revision, 0);
    assert.equal(report.cost.total, null);
    return;
  }
  assert.equal(report.cost.revision, 1);
  assert.equal(report.cost.total, 26000);
  const sources = { fixed: "bill", variable: "estimate", minutes: "timesheet", hourly: "rate" };
  const update = { ...cost, revision: 1, fixed: 21025, sources };
  await save(ownerCookie, update, 403);
  await save(admin, update, 204);
  await save(admin, update, 409);
  const current = await (await request(path + "?period=7", { cookie: admin })).json();
  assert.equal(current.cost.revision, 2);
  assert.equal(current.cost.total, 27025);
  assert.deepEqual(current.cost.sources, sources);
  assert.deepEqual((await review()).sources, unknown);
  console.log("rc.1 costs and review preserved, rc.2 source update and access checks passed");
}

const password = process.env.PILOT_PASSWORD;
if (phase === "bootstrap") {
  const cookie = await login(email, process.env.PILOT_INITIAL, "admin");
  await request("/api/auth/change-password", {
    cookie,
    data: { currentPassword: process.env.PILOT_INITIAL, newPassword: password },
  });
} else {
  const cookie = await login(owner, password, "user");
  const list = await (await request("/api/v1/certificates", { cookie })).json();
  assert.deepEqual(list.data.map((c) => [c.name, c.siteCount]), [["rc.example.test", 2]]);
  const page = workspacePhase ? "/workspace" : "/certificates";
  assert.match(await (await request(page, { cookie })).text(), /rc\.example\.test/);
  const admin = await login(email, password, "admin");
  if (workspacePhase) {
    const workspace = await (await request("/api/v1/workspace", { cookie })).json();
    assert.equal(workspace.counts.all, 1);
    assert.deepEqual(workspace.data[0].sites.map((s) => [s.name, s.autoDeploy]),
      [["auto", true], ["legacy", true], ["manual", false]]);
    const { legacy } = await (await request("/api/v1/takeovers", { cookie })).json();
    assert.deepEqual(legacy.map((r) => [r.site, r.enabled, r.minutes]),
      [["auto", true, 0], ["legacy", true, 360], ["manual", true, 0], ["paused", false, 360]]);
    const ops = "/api/admin/operations?period=7";
    await request(ops, { status: 401 });
    await request(ops, { cookie, status: 403 });
    const r = await request(ops, { cookie: admin });
    assert.match(r.headers.get("cache-control"), /no-store/);
    const report = await r.json();
    assert.equal(report.enabled, 1);
    assert.equal(report.managed, 0);
    assert.equal(report.firstDay, null);
    assert.deepEqual(report.membership, []);
    await checkCosts(report, admin, cookie);
    await request("/dashboard?view=operations", { cookie: admin });
  }
}
console.log(phase + " HTTP checks passed");
