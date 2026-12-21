const config = window.__SSG_PLUGIN_CONFIG__ || {};
const DEFAULT_DAEMON_PORT = 7930;
function daemonPort() {
  const raw = String(document.body?.dataset?.port);
  const port = Number(raw);
  return /^[0-9]{4,5}$/.test(raw) && port >= 1024 && port <= 65535 ? port : DEFAULT_DAEMON_PORT;
}
const DAEMON_PORT = daemonPort();
const DAEMON_HEALTH_URL = `http://127.0.0.1:${DAEMON_PORT}/health`;
const DAEMON_ADDR_NODE = document.getElementById("daemon-addr");
if (DAEMON_ADDR_NODE) DAEMON_ADDR_NODE.textContent = `127.0.0.1:${DAEMON_PORT}`;
const POLL_MS = 5000;
const WINDOW_MIN = 30;
const STALE_MS = 5 * 60 * 1000;
const OPS = ["search", "explain", "path", "logs", "diagnose", "freshness", "search-route"];
const SVG_NS = "http://www.w3.org/2000/svg";

const byId = (id) => document.getElementById(id);

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function svgEl(tag, attrs) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const key of Object.keys(attrs)) node.setAttribute(key, String(attrs[key]));
  return node;
}

function opClass(operation) {
  return OPS.includes(operation) ? `op-${operation}` : "op-other";
}

function ago(ms) {
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 90) return `${seconds} s ago`;
  if (seconds < 5400) return `${Math.round(seconds / 60)} min ago`;
  return `${Math.round(seconds / 3600)} h ago`;
}

function clock(ms) {
  const date = new Date(ms);
  const two = (value) => String(value).padStart(2, "0");
  return `${two(date.getHours())}:${two(date.getMinutes())}:${two(date.getSeconds())}`;
}

function govUrl(path) {
  const port = config.port ? `:${config.port}` : "";
  return `${location.protocol}//${location.hostname}${port}${path}`;
}

function timeoutSignal() {
  return typeof AbortSignal !== "undefined" && AbortSignal.timeout
    ? AbortSignal.timeout(4000)
    : undefined;
}

function classify(reply, now) {
  if (!reply) return { state: "down", notes: ["The daemon did not answer."] };
  if (reply.refusedStatus)
    return {
      state: "refused",
      notes: [`The daemon refused the health request (HTTP ${reply.refusedStatus}).`],
    };
  return classifyHealth(reply.health, now);
}

function classifyHealth(health, now) {
  const notes = [];
  let state = "healthy";
  if (health.status === "degraded") {
    state = "degraded";
    notes.push(`Last refresh failed${health.failureCode ? ` (${health.failureCode})` : ""}.`);
  } else if (health.status === "starting") {
    if (health.lastSuccessAt) notes.push("The index is refreshing.");
    else {
      state = "degraded";
      notes.push("The daemon is starting. The first index is not ready.");
    }
  }
  if (health.failedSources > 0) {
    state = "degraded";
    notes.push(`${health.failedSources} event source(s) failed.`);
  }
  if (health.lastSuccessAt && now - health.lastSuccessAt > STALE_MS) {
    state = "degraded";
    notes.push("No successful refresh for more than 5 minutes.");
  }
  if (health.artifactStale) notes.push("An Oracle artifact is older than the live tree.");
  return { state, notes };
}

const HEALTH_REFUSED_STATUS = [401, 403];

async function fetchHealth() {
  try {
    const response = await fetch(DAEMON_HEALTH_URL, { cache: "no-store", signal: timeoutSignal() });
    if (HEALTH_REFUSED_STATUS.includes(response.status)) return { refusedStatus: response.status };
    if (!response.ok) return null;
    return { health: await response.json() };
  } catch {
    return null;
  }
}

const REFUSAL_KIND = { 401: "auth", 403: "grant" };

async function readJson(response) {
  try {
    return await response.json();
  } catch {
    return null;
  }
}

function refusedCode(response, body) {
  return body?.daemonCode || body?.code || `HTTP ${response.status}`;
}

function refusal(response, body) {
  const kind = REFUSAL_KIND[response.status];
  if (kind) return { kind };
  if (response.status === 502 && body?.code === "agent_os_unreachable")
    return { kind: "unreachable" };
  return { kind: "refused", code: refusedCode(response, body) };
}

async function fetchActivity() {
  if (!config.token) return { kind: "no-token" };
  const started = Date.now();
  try {
    const response = await fetch(govUrl("/api/json/agent-os/activity"), {
      cache: "no-store",
      headers: { "X-SigmaShake-Token": config.token },
      signal: timeoutSignal(),
    });
    const body = await readJson(response);
    const roundTripMs = Date.now() - started;
    if (response.ok && body?.ok && body.data)
      return { kind: "ok", data: body.data, gateMs: body.latencyMs, roundTripMs };
    return refusal(response, body);
  } catch {
    return { kind: "gov-down" };
  }
}

const E2E_TEXT = {
  "no-token": "Not run. This page has no scoped credential.",
  auth: "Not run. The dashboard did not accept the token. The token can be expired, or dashboard authentication is off. Reload the page to get a new token.",
  grant:
    'Not run. This copy of the page cannot use the activity route. Restart the dashboard to load the built-in page. A local or marketplace copy needs access: open Plugins, select the routes, and click "Grant N selected".',
  unreachable: "Failed. The dashboard could not reach the daemon.",
  "gov-down": "Failed. The dashboard did not answer.",
};

function renderEndToEnd(result) {
  const node = byId("e2e");
  node.className = result.kind === "ok" ? "ok" : "muted";
  if (result.kind === "ok") {
    node.textContent = `Passed. Token issued, daemon verified it, and one operation ran: ${result.gateMs} ms in the daemon, ${result.roundTripMs} ms round trip.`;
  } else if (result.kind === "refused") {
    node.className = "bad";
    node.textContent = `Failed. The daemon refused the request (${result.code}).`;
  } else {
    node.textContent = E2E_TEXT[result.kind] || "Not run.";
    if (result.kind === "unreachable" || result.kind === "gov-down") node.className = "bad";
  }
}

let lastState = null;

const DOWN_TEXT = "Agent OS is not running. Run ssg devkit install to install and start it.";
const LIVE_TEXT = { refused: "Agent OS refused the health check." };

function healthRows(health, now) {
  if (!health) return [];
  return [
    `Version ${health.version}`,
    health.lastSuccessAt
      ? `Last success ${ago(now - health.lastSuccessAt)}`
      : "No successful refresh yet",
    `Failed sources: ${health.failedSources}`,
    `Stale artifact: ${health.artifactStale ? "yes" : "no"}`,
  ];
}

function pillClass(state) {
  return `pill ${state === "healthy" ? "ok" : state === "degraded" ? "warn" : "bad"}`;
}

function renderHealth(reply, now) {
  const { state, notes } = classify(reply, now);
  const pill = byId("health");
  pill.textContent = state;
  pill.className = pillClass(state);
  byId("health-detail").replaceChildren(
    ...healthRows(reply?.health, now).map((row) => el("li", "", row)),
    ...notes.map((note) => el("li", state === "healthy" ? "muted" : "warn", note)),
  );
  byId("down").hidden = state !== "down";
  byId("live").setAttribute("aria-live", state === "down" ? "off" : "polite");
  byId("down-status").textContent = state === "down" ? DOWN_TEXT : "";
  if (state !== lastState) {
    byId("live").textContent = LIVE_TEXT[state] || `Agent OS is ${state}.`;
    lastState = state;
  }
}

const CHART_W = 600;
const CHART_H = 120;
const SLOT = CHART_W / WINDOW_MIN;

function opName(operation) {
  return OPS.includes(operation) ? operation : "other";
}

function bucketOperations(operations, start, now) {
  const buckets = Array.from({ length: WINDOW_MIN }, () => ({ total: 0, failed: 0, byOp: {} }));
  const totals = {};
  for (const op of operations) {
    if (op.at < start || op.at > now) continue;
    const bucket = buckets[Math.min(WINDOW_MIN - 1, Math.floor((op.at - start) / 60000))];
    const name = opName(op.operation);
    bucket.total += 1;
    bucket.failed += op.ok ? 0 : 1;
    bucket.byOp[name] = (bucket.byOp[name] || 0) + 1;
    totals[name] = (totals[name] || 0) + 1;
  }
  return { buckets, totals };
}

function minuteMarks(bucket, index, start, peak) {
  const x = index * SLOT;
  const label = `${clock(start + index * 60000)}: ${bucket.total} operation(s), ${bucket.failed} failed`;
  const marks = [];
  let y = CHART_H;
  for (const name of [...OPS, "other"]) {
    const count = bucket.byOp[name];
    if (!count) continue;
    const h = (count / peak) * (CHART_H - 14);
    y -= h;
    const rect = svgEl("rect", {
      x: x + 1,
      y,
      width: SLOT - 2,
      height: h,
      class: opClass(name),
    });
    rect.appendChild(svgEl("title", {}));
    rect.lastChild.textContent = label;
    marks.push(rect);
  }
  if (bucket.failed > 0) {
    const mark = svgEl("text", {
      x: x + SLOT / 2,
      y: y - 2,
      "text-anchor": "middle",
      class: "fail-mark",
    });
    mark.textContent = "!";
    marks.push(mark);
  }
  return marks;
}

function legendItems(totals, failed) {
  const items = Object.keys(totals).map((name) => {
    const item = el("li", "");
    item.append(el("span", `swatch ${opClass(name)}`), el("span", "", ` ${name} ${totals[name]}`));
    return item;
  });
  if (failed > 0)
    items.push(el("li", "", `! marks a minute with a failed operation (${failed} total)`));
  return items.length ? items : [el("li", "muted", "No operations in this window.")];
}

function renderTimeline(operations, now) {
  const start = now - WINDOW_MIN * 60000;
  const { buckets, totals } = bucketOperations(operations, start, now);
  const inWindow = buckets.reduce((sum, bucket) => sum + bucket.total, 0);
  const failed = buckets.reduce((sum, bucket) => sum + bucket.failed, 0);
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.total));
  const svg = svgEl("svg", {
    viewBox: `0 0 ${CHART_W} ${CHART_H + 16}`,
    role: "img",
    "aria-label": `Operations per minute for the last ${WINDOW_MIN} minutes: ${inWindow} total, ${failed} failed.`,
    class: "timeline",
  });
  buckets.forEach((bucket, index) => {
    svg.append(...minuteMarks(bucket, index, start, peak));
  });
  const axis = svgEl("text", { x: 0, y: CHART_H + 13, class: "axis" });
  axis.textContent = `${WINDOW_MIN} min ago`;
  const axisEnd = svgEl("text", {
    x: CHART_W,
    y: CHART_H + 13,
    "text-anchor": "end",
    class: "axis",
  });
  axisEnd.textContent = "now";
  svg.append(axis, axisEnd);
  byId("timeline").replaceChildren(svg);
  byId("legend").replaceChildren(...legendItems(totals, failed));
}

function renderOperations(operations) {
  const rows = operations
    .slice(-20)
    .reverse()
    .map((op) => {
      const row = el("tr", op.ok ? "" : "failed-row");
      row.append(
        el("td", "", clock(op.at)),
        el("td", "", op.operation),
        el("td", "", op.repo || "-"),
        el("td", "num", String(op.ms)),
        el("td", "", op.ok ? "ok" : `error ${op.code}`),
      );
      return row;
    });
  byId("ops-body").replaceChildren(
    ...(rows.length
      ? rows
      : [
          (() => {
            const row = el("tr", "");
            const cell = el("td", "muted", "No operations yet.");
            cell.colSpan = 5;
            row.append(cell);
            return row;
          })(),
        ]),
  );
}

function renderSources(refreshes, now) {
  const root = byId("sources");
  const last = refreshes[refreshes.length - 1];
  if (!last) {
    root.replaceChildren(el("p", "muted", "No refresh cycle has finished yet."));
    return;
  }
  const failedCycles = refreshes.slice(-20).filter((cycle) => cycle.status === "failed").length;
  const age = now - last.at;
  const rows = [
    el(
      "p",
      last.status === "completed" ? "" : "bad",
      `Last cycle ${ago(age)}: ${last.status}${last.code ? ` (${last.code})` : ""}, ${last.ms} ms. ${failedCycles} of the last ${Math.min(20, refreshes.length)} cycles failed.`,
    ),
  ];
  const row = (name, detail, ok) => {
    const wrap = el("div", "source-row");
    const meter = el("meter", "");
    meter.min = 0;
    meter.max = 1;
    meter.value = ok ? Math.max(0, 1 - age / 120000) : 0;
    meter.setAttribute("aria-label", `${name} freshness`);
    wrap.append(
      el("span", "source-name", name),
      meter,
      el("span", ok ? "" : "bad", `${detail} · ${ago(age)} · ${ok ? "ok" : "failed"}`),
    );
    return wrap;
  };
  const cycleOk = last.status === "completed";
  for (const kind of ["git", "oracle", "graphify"]) {
    const records = last.repos.reduce((sum, repo) => sum + repo[kind], 0);
    rows.push(row(kind, `${records.toLocaleString()} records`, cycleOk));
  }
  for (const source of last.sources)
    rows.push(
      row(
        `source ${source.sourceId}`,
        source.code ? `error ${source.code}` : `${source.accepted} events accepted`,
        !source.code,
      ),
    );
  root.replaceChildren(...rows);
}

function renderActivity(result, now) {
  renderEndToEnd(result);
  const shown = result.kind === "ok";
  byId("activity").hidden = !shown;
  byId("activity-off").hidden = shown;
  if (!shown) return;
  renderTimeline(result.data.operations, now);
  renderOperations(result.data.operations);
  renderSources(result.data.refreshes, now);
}

let busy = false;

async function tick() {
  if (busy || document.hidden) return;
  busy = true;
  try {
    const [reply, activity] = await Promise.all([fetchHealth(), fetchActivity()]);
    const now = Date.now();
    renderHealth(reply, now);
    renderActivity(reply ? activity : { kind: "unreachable" }, now);
    byId("updated").textContent = `Updated ${clock(now)}. Refreshes every 5 s.`;
  } finally {
    busy = false;
  }
}

void tick();
setInterval(() => void tick(), POLL_MS);
