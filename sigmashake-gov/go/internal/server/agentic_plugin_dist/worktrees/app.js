const DAEMON_ORIGIN = "http://127.0.0.1:7954";

function apiBaseFor(pathname) {
  return String(pathname || "").startsWith("/plugins/") ? DAEMON_ORIGIN : "";
}

const API_BASE = apiBaseFor(location.pathname);

function apiUrl(path) {
  return API_BASE + path;
}

function pluginToken() {
  const cfg = typeof window === "undefined" ? undefined : window.__SSG_PLUGIN_CONFIG__;
  return cfg && typeof cfg.token === "string" && cfg.token !== "" ? cfg.token : "";
}

function apiFetch(path, signal) {
  const token = pluginToken();
  const headers = token === "" ? {} : { "X-SigmaShake-Token": token };
  return fetch(apiUrl(path), { method: "GET", credentials: "omit", headers, signal });
}

const FILTERS = ["all", "stale", "windows", "removed", "errors"];
const REFRESH_MS = 30000;

function relativeTime(nowMs, iso) {
  if (iso === null || iso === undefined) return "never";
  const t = Date.parse(iso);
  if (!Number.isFinite(t)) return "unknown";
  const secs = Math.floor((nowMs - t) / 1000);
  if (secs < 60) return "just now";
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `${mins} min ago`;
  const hours = Math.floor(mins / 60);
  if (hours < 48) return `${hours} h ago`;
  return `${Math.floor(hours / 24)} d ago`;
}

function formatDuration(ms) {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms < 0) return "n/a";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const secs = ms / 1000;
  if (secs < 60) return `${secs.toFixed(1)} s`;
  const mins = Math.floor(secs / 60);
  return `${mins} min ${Math.round(secs - mins * 60)} s`;
}

function isWindowRow(row) {
  const kind = row.action ? row.action.kind : "none";
  return (
    row.decision === "window" ||
    kind === "window-created" ||
    kind === "window-exists" ||
    kind === "window-closed"
  );
}

function rowMatches(row, filter) {
  const kind = row.action ? row.action.kind : "none";
  if (filter === "stale") return row.stale === true;
  if (filter === "windows") return isWindowRow(row);
  if (filter === "removed") return kind === "removed";
  if (filter === "errors") return kind === "error";
  return true;
}

function filterRows(rows, filter) {
  const list = Array.isArray(rows) ? rows : [];
  const f = FILTERS.includes(filter) ? filter : "all";
  return list.filter((row) => rowMatches(row, f));
}

function countFor(rows, filter) {
  return filterRows(rows, filter).length;
}

function flagText(value, yesText, noText) {
  if (value === true) return yesText;
  if (value === false) return noText;
  return "Unknown";
}

function modeText(mode) {
  if (mode === "report") return "report: computes only, changes nothing (diskd owns removal)";
  return "unknown mode";
}

const THEMES = ["dark", "light", "contrast"];
const THEME_KEY = "worktrees:ui:theme";
const THEME_LABEL = { dark: "dark", light: "light", contrast: "high contrast" };
const FILTER_LABEL = { all: "All", stale: "Stale", windows: "Windows", removed: "Removed", errors: "Errors" };
const COLUMN_COUNT = 9;

const statusLabel = document.getElementById("status-label");
const statusText = document.getElementById("status-label-text");
const announceEl = document.getElementById("status-announce");
const presence = document.getElementById("daemon-presence");
const presenceWhere = document.getElementById("daemon-where");
const offlineState = document.getElementById("offline-state");
const offlineDetail = document.getElementById("offline-detail");
const dash = document.getElementById("dash");
const summaryBody = document.getElementById("summary-body");
const modeBadge = document.getElementById("mode-badge");
const modeLine = document.getElementById("mode-text");
const lastScanLine = document.getElementById("last-scan");
const scanDuration = document.getElementById("scan-duration");
const scanError = document.getElementById("scan-error");
const capsLine = document.getElementById("caps-text");
const countsList = document.getElementById("counts-list");
const filterGroup = document.getElementById("filter-group");
const tableCaption = document.getElementById("table-caption");
const rowsBody = document.getElementById("rows-body");
const themeButton = document.getElementById("theme-toggle");

let lastState = null;
let currentFilter = "all";
const filterButtons = new Map();

function currentTheme() {
  const t = document.documentElement.getAttribute("data-theme");
  return THEMES.includes(t) ? t : "dark";
}

function nextTheme(t) {
  return THEMES[(THEMES.indexOf(t) + 1) % THEMES.length];
}

function showThemeNext() {
  const next = nextTheme(currentTheme());
  const label = `Switch theme to ${THEME_LABEL[next]}`;
  themeButton.setAttribute("aria-label", label);
  themeButton.title = label;
}

function cycleTheme() {
  const next = nextTheme(currentTheme());
  document.documentElement.setAttribute("data-theme", next);
  try {
    localStorage.setItem(THEME_KEY, next);
  } catch {
  }
  showThemeNext();
}

const ANNOUNCE = {
  online: "Worktrees daemon reachable.",
  offline: "Worktrees daemon not reachable.",
};
let connection = "connecting";

function setConnection(kind, text) {
  statusLabel.dataset.status = kind;
  statusText.textContent = text;
  const dot = kind === "online" ? "online" : kind === "offline" ? "dnd" : "idle";
  presence.className = `ss-presence ss-presence--${dot}`;
  presence.setAttribute("aria-label", `Daemon status: ${text}`);
  presenceWhere.textContent = "127.0.0.1:7954";
  if (kind !== connection) {
    connection = kind;
    announceEl.textContent = ANNOUNCE[kind] || "";
  }
}

function showOffline(detail) {
  lastState = null;
  setConnection("offline", "daemon not reachable");
  offlineState.hidden = false;
  offlineDetail.textContent = detail;
  dash.hidden = true;
  summaryBody.hidden = true;
}

function showOnline() {
  offlineState.hidden = true;
  offlineDetail.textContent = "";
  dash.hidden = false;
  summaryBody.hidden = false;
  setConnection("online", `refreshed ${new Date().toLocaleTimeString()}`);
}

const COUNT_KEYS = ["total", "stale", "active", "removed", "windows", "skipped", "errors"];

function renderMode(state) {
  const mode = state.mode === "report" ? state.mode : "unknown";
  modeBadge.textContent = mode;
  modeBadge.dataset.mode = mode;
  modeLine.textContent = modeText(state.mode);
}

function renderLastScan(ls, nowMs) {
  if (ls && ls.finishedAt) {
    lastScanLine.textContent = `Finished ${relativeTime(nowMs, ls.finishedAt)}.`;
    lastScanLine.title = ls.finishedAt;
  } else {
    lastScanLine.textContent = "No scan has run yet.";
    lastScanLine.removeAttribute("title");
  }
  scanDuration.textContent = ls ? formatDuration(ls.durationMs) : "n/a";
}

function renderScanError(ls) {
  const failed = Boolean(ls && ls.error);
  scanError.hidden = !failed;
  scanError.textContent = failed ? `Last scan failed: ${ls.error}` : "";
}

function renderCaps(state) {
  const caps = state.caps || {};
  capsLine.textContent =
    `Limits per scan: ${caps.maxDeletes ?? "n/a"} removals, ${caps.maxWindows ?? "n/a"} windows. ` +
    `Stale after ${state.staleHours ?? "n/a"} h.`;
}

function renderCounts(state) {
  const counts = state.counts || {};
  const items = [];
  for (const key of COUNT_KEYS) {
    const dt = document.createElement("dt");
    dt.textContent = key;
    const dd = document.createElement("dd");
    dd.textContent = String(counts[key] ?? "n/a");
    items.push(dt, dd);
  }
  countsList.replaceChildren(...items);
}

function renderSummary(state, nowMs) {
  renderMode(state);
  renderLastScan(state.lastScan, nowMs);
  renderScanError(state.lastScan);
  renderCaps(state);
  renderCounts(state);
}

function buildFilters() {
  const buttons = FILTERS.map((f) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "filter-btn";
    b.dataset.filter = f;
    b.addEventListener("click", () => {
      currentFilter = f;
      render();
    });
    filterButtons.set(f, b);
    return b;
  });
  filterGroup.replaceChildren(...buttons);
}

function updateFilters(rows) {
  for (const f of FILTERS) {
    const b = filterButtons.get(f);
    b.textContent = `${FILTER_LABEL[f]} (${countFor(rows, f)})`;
    b.setAttribute("aria-pressed", String(f === currentFilter));
  }
}

function cellWith(text, subs) {
  const td = document.createElement("td");
  td.textContent = text;
  for (const sub of subs) {
    if (!sub) continue;
    const s = document.createElement("span");
    s.className = "cell-sub";
    s.textContent = sub;
    td.append(s);
  }
  return td;
}

function renderRow(row, nowMs) {
  const tr = document.createElement("tr");

  const path = document.createElement("th");
  path.scope = "row";
  const code = document.createElement("code");
  code.textContent = row.path;
  path.append(code);
  if (row.repo) {
    const s = document.createElement("span");
    s.className = "cell-sub";
    s.textContent = `repo: ${row.repo}`;
    path.append(s);
  }

  const action = row.action || {};
  const actionKind = action.kind || "none";
  const activity = cellWith(relativeTime(nowMs, row.lastActivityAt), [
    row.activitySource ? `source: ${row.activitySource}` : "",
    `in use: ${row.inUse || "unknown"}`,
  ]);
  activity.title = row.lastActivityAt || "no activity found";

  tr.append(
    path,
    cellWith(row.branch || "(detached)", []),
    activity,
    cellWith(row.stale ? "Stale" : "Active", []),
    cellWith(flagText(row.clean, "Clean", "Dirty"), []),
    cellWith(flagText(row.landed, "Yes", "No"), []),
    cellWith(flagText(row.live, "Yes", "No"), [row.liveReason]),
    cellWith(row.decision || "unknown", [row.reason]),
    cellWith(actionKind, [action.detail]),
  );
  return tr;
}

function emptyRow(text) {
  const tr = document.createElement("tr");
  const td = document.createElement("td");
  td.colSpan = COLUMN_COUNT;
  td.className = "empty-cell";
  td.textContent = text;
  tr.append(td);
  return tr;
}

function render() {
  if (!lastState) return;
  const nowMs = Date.now();
  const rows = lastState.worktrees;

  renderSummary(lastState, nowMs);
  updateFilters(rows);

  const shown = filterRows(rows, currentFilter);
  tableCaption.textContent = `Worktrees: showing ${shown.length} of ${rows.length}.`;

  if (shown.length === 0) {
    const text =
      rows.length === 0
        ? "No worktrees to show. The config lists no repos, or no scan has run yet."
        : "No row matches this filter.";
    rowsBody.replaceChildren(emptyRow(text));
    return;
  }
  rowsBody.replaceChildren(...shown.map((row) => renderRow(row, nowMs)));
}

const REQUEST_TIMEOUT_MS = 10000;
let inFlight = false;

async function refresh() {
  if (inFlight) return;
  inFlight = true;
  try {
    await loadState();
  } finally {
    inFlight = false;
  }
}

async function loadState() {
  let res;
  try {
    res = await apiFetch("/api/state", AbortSignal.timeout(REQUEST_TIMEOUT_MS));
  } catch (err) {
    const timedOut = err && err.name === "TimeoutError";
    showOffline(timedOut ? "The daemon did not answer within 10 s." : "");
    return;
  }
  if (!res.ok) {
    showOffline(`The daemon answered with HTTP ${res.status}.`);
    return;
  }
  let state;
  try {
    state = await res.json();
  } catch {
    showOffline("The answer was not valid JSON.");
    return;
  }
  if (!state || !Array.isArray(state.worktrees)) {
    showOffline("The answer had no worktrees list.");
    return;
  }
  lastState = state;
  showOnline();
  render();
}

function setDrawer(open) {
  const app = document.getElementById("app");
  if (!app) return;
  if (open) app.setAttribute("data-drawer", "open");
  else app.removeAttribute("data-drawer");
  const toggle = document.getElementById("drawer-toggle");
  if (toggle) toggle.setAttribute("aria-expanded", String(open));
}

function isDrawerOpen() {
  const app = document.getElementById("app");
  return Boolean(app) && app.getAttribute("data-drawer") === "open";
}

function initDrawer() {
  const app = document.getElementById("app");
  const toggle = document.getElementById("drawer-toggle");
  if (!app || !toggle) return;
  toggle.addEventListener("click", () => setDrawer(!isDrawerOpen()));
  app.addEventListener("click", (e) => {
    if (e.target === app) setDrawer(false);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !isDrawerOpen()) return;
    setDrawer(false);
    toggle.focus();
  });
}

themeButton.addEventListener("click", cycleTheme);
initDrawer();
showThemeNext();
buildFilters();
refresh();
setInterval(refresh, REFRESH_MS);
