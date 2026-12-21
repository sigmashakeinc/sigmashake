// src/logic.ts
var PHASES = ["wait", "prepare", "verify", "tail", "push"];
var HEALTHS = ["ok", "degraded", "down"];
var RESULTS = ["landed", "conflict", "verify_failed", "deferred", "failed"];
var POLL_MS = 2000;
var BACKOFF_MS = 1e4;
var BACKOFF_AFTER = 3;
function isObj(v) {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}
function isString(v) {
  return typeof v === "string";
}
function notNull(v) {
  return v !== null;
}
function str(v) {
  return typeof v === "string" ? v : "";
}
function finite(v) {
  return typeof v === "number" && Number.isFinite(v) ? v : null;
}
function count(v) {
  return finite(v) ?? 0;
}
function list(v) {
  return Array.isArray(v) ? v : [];
}
function isHealth(v) {
  return HEALTHS.some((h) => h === v);
}
function isResult(v) {
  return RESULTS.some((r) => r === v);
}
function activeItem(v) {
  if (!isObj(v))
    return null;
  const change = str(v.change);
  if (change === "")
    return null;
  return {
    change,
    phase: str(v.phase),
    since: str(v.since),
    elapsedS: count(v.elapsed_s),
    pid: count(v.pid)
  };
}
function recentItem(v) {
  if (!isObj(v))
    return null;
  const change = str(v.change);
  if (change === "")
    return null;
  return {
    change,
    result: str(v.result),
    exit: finite(v.exit),
    end: str(v.end),
    totalMs: finite(v.total_ms),
    err: str(v.err)
  };
}
function parseStatus(s, health) {
  const daemon = isObj(s.daemon) ? s.daemon : {};
  const queue = isObj(s.queue) ? s.queue : {};
  const win = isObj(s.window) ? s.window : {};
  return {
    generatedAt: str(s.generated_at),
    host: str(s.host),
    health,
    reasons: list(s.reasons).filter(isString),
    daemon: {
      up: daemon.up === true,
      addr: str(daemon.addr),
      version: str(daemon.version)
    },
    queue: { depth: count(queue.depth), oldestWaitS: finite(queue.oldest_wait_s) },
    active: list(s.active).map(activeItem).filter(notNull),
    recent: list(s.recent).map(recentItem).filter(notNull),
    window: {
      hours: finite(win.hours) ?? 24,
      landed: count(win.landed),
      failed: count(win.failed),
      deferred: count(win.deferred),
      conflict: count(win.conflict),
      p50Ms: finite(win.p50_ms),
      p95Ms: finite(win.p95_ms)
    },
    lastFailure: recentItem(s.last_failure)
  };
}
function binCheck(v) {
  if (!isObj(v))
    return;
  const message = str(v.message);
  if (message.trim() === "")
    return;
  return { message, fix: str(v.fix) };
}
function parseReply(body) {
  if (!isObj(body))
    return { kind: "invalid" };
  if (body.available === false) {
    const reason = str(body.reason) || "no reason given";
    const check = binCheck(body.bin_check);
    return check === undefined ? { kind: "unavailable", reason } : { kind: "unavailable", reason, check };
  }
  const raw = body.status;
  if (body.available !== true || !isObj(raw))
    return { kind: "invalid" };
  const health = str(raw.health);
  if (!str(raw.schema).startsWith("scion.status.") || !isHealth(health)) {
    return { kind: "invalid" };
  }
  return { kind: "ok", status: parseStatus(raw, health) };
}
function formatElapsed(seconds) {
  const total = Number.isFinite(seconds) && seconds > 0 ? Math.floor(seconds) : 0;
  const minutes = Math.floor(total / 60);
  const rest = total % 60;
  return `${minutes}:${String(rest).padStart(2, "0")}`;
}
function formatSeconds(ms) {
  return ms === null ? "no data" : `${(ms / 1000).toFixed(1)} s`;
}
function formatDuration(ms) {
  if (ms === null)
    return "-";
  if (ms < 60000)
    return `${(Math.max(0, ms) / 1000).toFixed(1)} s`;
  return formatElapsed(ms / 1000);
}
function parseTime(iso) {
  return Date.parse(iso.replace(/(\.\d{3})\d+/, "$1"));
}
function relativeTime(iso, nowMs) {
  const then = parseTime(iso);
  if (Number.isNaN(then))
    return "time unknown";
  const diff = Math.floor((nowMs - then) / 1000);
  if (diff < 5)
    return "just now";
  if (diff < 60)
    return `${diff} s ago`;
  if (diff < 3600)
    return `${Math.floor(diff / 60)} min ago`;
  if (diff < 86400)
    return `${Math.floor(diff / 3600)} h ago`;
  return `${Math.floor(diff / 86400)} d ago`;
}
var RESULT_VIEW = {
  landed: { icon: "✓", label: "Landed" },
  conflict: { icon: "⚠", label: "Conflict" },
  verify_failed: { icon: "✗", label: "Verify failed" },
  deferred: { icon: "⏸", label: "Deferred" },
  failed: { icon: "✗", label: "Failed" }
};
function resultView(result) {
  if (isResult(result))
    return RESULT_VIEW[result];
  return { icon: "?", label: result === "" ? "Unknown" : result };
}
var HEALTH_VIEW = {
  ok: { icon: "✓", label: "OK" },
  degraded: { icon: "▲", label: "Degraded" },
  down: { icon: "✗", label: "Down" }
};
function healthView(health) {
  return HEALTH_VIEW[health];
}
var PHASE_INDEX = new Map(PHASES.map((p, i) => [p, i]));
function phaseIndex(phase) {
  return PHASE_INDEX.get(phase) ?? -1;
}
function stepStates(phase) {
  const current = phaseIndex(phase);
  return PHASES.map((_, i) => {
    if (current < 0)
      return "todo";
    if (i < current)
      return "done";
    return i === current ? "current" : "todo";
  });
}
function liveElapsed(baseS, receivedMs, nowMs) {
  return Math.floor(Math.max(0, baseS) + Math.max(0, nowMs - receivedMs) / 1000);
}
function ageSeconds(sinceMs, nowMs) {
  return Math.max(0, Math.floor((nowMs - sinceMs) / 1000));
}
function pollDelay(failures, held) {
  return held || failures >= BACKOFF_AFTER ? BACKOFF_MS : POLL_MS;
}
function nextFailures(prev, failed) {
  return failed ? prev + 1 : 0;
}
function activeKey(active) {
  return JSON.stringify(active.map((a) => [a.change, a.phase]));
}
function daemonText(daemon) {
  if (!daemon.up)
    return "down";
  const state = daemon.addr === "" ? "up" : `up at ${daemon.addr}`;
  return daemon.version === "" ? state : `${state}, version ${daemon.version}`;
}
function unavailableLines(reason, check) {
  const lines = [`Scion is not available on this host: ${reason}.`];
  if (check === undefined)
    return lines;
  lines.push(check.message);
  if (check.fix.trim() !== "")
    lines.push(`Run: ${check.fix}`);
  return lines;
}

// src/app.ts
var ROUTE = "/api/terminal/scion";
var FETCH_TIMEOUT_MS = 5000;
var TICK_MS = 1000;
var MARK = { done: "✓", current: "●", todo: "○" };
var config = window.__SSG_PLUGIN_CONFIG__ ?? {};
if (config.theme === "light" || config.theme === "dark") {
  document.documentElement.dataset.theme = config.theme;
}
function make(tag, attrs = {}, ...kids) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs))
    node.setAttribute(name, value);
  node.append(...kids);
  return node;
}
function byId(id) {
  const node = document.getElementById(id);
  if (node === null)
    throw new Error(`missing element #${id}`);
  return node;
}
var refs = {
  host: byId("host"),
  health: byId("health"),
  daemon: byId("daemon"),
  updated: byId("updated"),
  reasons: byId("reasons"),
  notice: byId("notice"),
  active: byId("active"),
  qDepth: byId("q-depth"),
  qOldest: byId("q-oldest"),
  winHeading: byId("h-window"),
  landed: byId("w-landed"),
  failed: byId("w-failed"),
  conflict: byId("w-conflict"),
  deferred: byId("w-deferred"),
  p50: byId("w-p50"),
  p95: byId("w-p95"),
  failureCard: byId("failure-card"),
  failure: byId("failure"),
  recent: byId("recent")
};
var snapshot = null;
var failures = 0;
var inFlight = false;
var pollTimer;
var activeRows = [];
var activeShown = "";
var recentKey = "";
var recentTimes = [];
var failureKey = "";
var failureTimes = [];
function after(ms, fn) {
  const cancel = new AbortController;
  AbortSignal.timeout(ms).addEventListener("abort", fn, { once: true, signal: cancel.signal });
  return cancel;
}
function timeoutSignal() {
  return typeof AbortSignal.timeout === "function" ? AbortSignal.timeout(FETCH_TIMEOUT_MS) : undefined;
}
function govUrl(path) {
  const port = config.port ? `:${config.port}` : "";
  return `${location.protocol}//${location.hostname}${port}${path}`;
}
function setNotice(lines) {
  const shown = lines.filter((line) => line !== "");
  const kids = shown.flatMap((line, i) => i === 0 ? [line] : [make("br"), line]);
  refs.notice.replaceChildren(...kids);
  refs.notice.hidden = shown.length === 0;
}
function setBadge(text, cls) {
  refs.health.setAttribute("class", cls);
  refs.health.textContent = text;
}
function resultNode(result) {
  const view = resultView(result);
  return make("span", { class: "result" }, make("span", { class: "icon", "aria-hidden": "true" }, view.icon), ` ${view.label}`);
}
function errNode(err) {
  if (err === "")
    return make("span", { class: "muted" }, "-");
  return make("span", { class: "err", title: err }, err);
}
function stepNodes(phase) {
  const states = stepStates(phase);
  return PHASES.map((name, i) => {
    const state = states[i] ?? "todo";
    const attrs = { class: `step ${state}` };
    if (state === "current")
      attrs["aria-current"] = "step";
    const mark = make("span", { class: "mark", "aria-hidden": "true" }, MARK[state]);
    return make("li", attrs, mark, name);
  });
}
function buildActiveRow(a) {
  const elapsedText = formatElapsed(a.elapsedS);
  const elapsed = make("span", { class: "elapsed", "aria-hidden": "true" }, elapsedText);
  const code = make("code", { class: "change" }, a.change);
  const head = make("div", { class: "land-head" }, code, elapsed);
  const label = `Phase of ${a.change}`;
  const steps = make("ol", { class: "steps", "aria-label": label }, ...stepNodes(a.phase));
  const kids = [head, steps];
  if (stepStates(a.phase).every((s) => s === "todo")) {
    const phase = a.phase === "" ? "none" : a.phase;
    kids.push(make("p", { class: "muted" }, `Phase reported: ${phase}`));
  }
  return { node: make("li", { class: "land" }, ...kids), elapsed, baseS: a.elapsedS };
}
function renderActive(active) {
  const key = activeKey(active);
  if (key !== activeShown) {
    activeShown = key;
    activeRows = active.map(buildActiveRow);
    const nodes = activeRows.map((row) => row.node);
    const empty = make("p", { class: "muted" }, "No land is running.");
    refs.active.replaceChildren(...nodes.length > 0 ? nodes : [empty]);
  }
  activeRows.forEach((row, i) => {
    const a = active[i];
    if (a !== undefined)
      row.baseS = a.elapsedS;
  });
}
function recentRow(r, now, times) {
  const time = make("time", { datetime: r.end }, relativeTime(r.end, now));
  times.push({ node: time, iso: r.end });
  return make("tr", {}, make("td", {}, resultNode(r.result)), make("td", {}, make("code", {}, r.change)), make("td", {}, formatDuration(r.totalMs)), make("td", {}, time), make("td", {}, errNode(r.err)));
}
function renderRecent(items, now) {
  const key = JSON.stringify(items);
  if (key === recentKey)
    return;
  recentKey = key;
  const times = [];
  const empty = make("td", { colspan: "5", class: "muted" }, "No lands in the recent list.");
  const rows = items.length === 0 ? [make("tr", {}, empty)] : items.map((r) => recentRow(r, now, times));
  recentTimes = times;
  refs.recent.replaceChildren(...rows);
}
function renderFailure(f, now) {
  const key = JSON.stringify(f);
  if (key === failureKey)
    return;
  failureKey = key;
  failureTimes = [];
  refs.failureCard.hidden = f === null;
  if (f === null) {
    refs.failure.replaceChildren();
    return;
  }
  const time = make("time", { datetime: f.end }, relativeTime(f.end, now));
  failureTimes = [{ node: time, iso: f.end }];
  refs.failure.replaceChildren(make("dt", {}, "Result"), make("dd", {}, resultNode(f.result)), make("dt", {}, "Change"), make("dd", {}, make("code", {}, f.change)), make("dt", {}, "Ended"), make("dd", {}, time), make("dt", {}, "Exit"), make("dd", {}, f.exit === null ? "-" : String(f.exit)), make("dt", {}, "Error"), make("dd", {}, f.err === "" ? "-" : f.err));
}
function renderWindow(w) {
  refs.winHeading.textContent = `Last ${w.hours} h`;
  refs.landed.textContent = String(w.landed);
  refs.failed.textContent = String(w.failed);
  refs.conflict.textContent = String(w.conflict);
  refs.deferred.textContent = String(w.deferred);
  refs.p50.textContent = formatSeconds(w.p50Ms);
  refs.p95.textContent = formatSeconds(w.p95Ms);
}
function renderAll(status, now) {
  refs.host.textContent = `Host: ${status.host === "" ? "unknown" : status.host}`;
  const view = healthView(status.health);
  refs.health.setAttribute("class", `badge health-${status.health}`);
  refs.health.replaceChildren(make("span", { "aria-hidden": "true" }, view.icon), ` Health: ${view.label}`);
  refs.daemon.textContent = `Daemon: ${daemonText(status.daemon)}`;
  refs.reasons.replaceChildren(...status.reasons.map((r) => make("li", {}, r)));
  refs.reasons.hidden = status.reasons.length === 0;
  refs.qDepth.textContent = String(status.queue.depth);
  refs.qOldest.textContent = status.queue.oldestWaitS === null ? "none" : formatElapsed(status.queue.oldestWaitS);
  renderWindow(status.window);
  renderActive(status.active);
  renderRecent(status.recent, now);
  renderFailure(status.lastFailure, now);
}
function applyStatus(status, receivedMs) {
  snapshot = { status, receivedMs };
  setNotice([]);
  renderAll(status, receivedMs);
}
function clearData(badge, lines) {
  snapshot = null;
  activeRows = [];
  activeShown = "";
  refs.active.replaceChildren(make("p", { class: "muted" }, "Not available right now."));
  setBadge(badge, "badge state");
  refs.daemon.textContent = "Daemon: unknown";
  refs.host.textContent = "Host: unknown";
  refs.reasons.replaceChildren();
  refs.reasons.hidden = true;
  refs.qDepth.textContent = "-";
  refs.qOldest.textContent = "-";
  refs.landed.textContent = "-";
  refs.failed.textContent = "-";
  refs.conflict.textContent = "-";
  refs.deferred.textContent = "-";
  refs.p50.textContent = "-";
  refs.p95.textContent = "-";
  recentKey = "";
  recentTimes = [];
  refs.recent.replaceChildren();
  failureKey = "";
  failureTimes = [];
  refs.failureCard.hidden = true;
  setNotice(lines);
}
function held(badge, lines) {
  clearData(badge, lines);
  return { failed: false, held: true };
}
function fail(message) {
  setNotice([message]);
  if (snapshot === null)
    setBadge("No answer", "badge state");
  return { failed: true, held: false };
}
async function load(token) {
  let response;
  try {
    response = await fetch(govUrl(ROUTE), {
      cache: "no-store",
      headers: { "X-SigmaShake-Token": token },
      signal: timeoutSignal()
    });
  } catch {
    return fail("The dashboard server does not answer. Retrying.");
  }
  if (response.status === 403) {
    return held("Not authorized", ["Plugin not authorized"]);
  }
  if (!response.ok) {
    return fail(`The dashboard server returned HTTP ${response.status}. Retrying.`);
  }
  let body;
  try {
    body = await response.json();
  } catch {
    return fail("The dashboard sent an unreadable reply. Retrying.");
  }
  const reply = parseReply(body);
  if (reply.kind === "invalid") {
    return fail("The dashboard sent an unexpected reply. Retrying.");
  }
  if (reply.kind === "unavailable") {
    return held("Unavailable", unavailableLines(reply.reason, reply.check));
  }
  applyStatus(reply.status, Date.now());
  return { failed: false, held: false };
}
function schedule(waiting) {
  pollTimer?.abort();
  pollTimer = undefined;
  if (document.hidden || !config.token)
    return;
  pollTimer = after(pollDelay(failures, waiting), () => void poll());
}
async function poll() {
  const token = config.token;
  if (inFlight || !token)
    return;
  inFlight = true;
  pollTimer?.abort();
  pollTimer = undefined;
  const step = await load(token);
  inFlight = false;
  failures = nextFailures(failures, step.failed);
  schedule(step.held);
}
function updatedText(now) {
  const snap = snapshot;
  if (snap === null)
    return "";
  return `Last updated ${ageSeconds(snap.receivedMs, now)} s ago`;
}
function tick() {
  const now = Date.now();
  const snap = snapshot;
  if (snap !== null) {
    for (const row of activeRows) {
      row.elapsed.textContent = formatElapsed(liveElapsed(row.baseS, snap.receivedMs, now));
    }
    for (const t of [...recentTimes, ...failureTimes]) {
      t.node.textContent = relativeTime(t.iso, now);
    }
  }
  refs.updated.textContent = updatedText(now);
  after(TICK_MS, tick);
}
document.addEventListener("visibilitychange", () => {
  if (document.hidden) {
    pollTimer?.abort();
    pollTimer = undefined;
    return;
  }
  poll();
});
tick();
if (config.token) {
  poll();
} else {
  setBadge("No credential", "badge state");
  setNotice(["This page has no credential. Reload the page."]);
}
