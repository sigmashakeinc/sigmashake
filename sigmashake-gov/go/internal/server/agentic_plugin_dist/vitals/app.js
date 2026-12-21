"use strict";

const SSE_RECONNECT_BASE_MS = 1000;
const SSE_RECONNECT_MAX_MS = 16000;
const POLL_FALLBACK_MS = 3000;
const ANALYTICS_POLL_MS = 10000;
const SPARKLINE_MAX_POINTS = 60;
const NO_ACTIVITY_BEFORE = Date.UTC(2000, 0, 1);
const NA_TEXT = "n/a on this OS";
const NO_GATE_NOTE = "No build gate on this host. The lock directory has no gate files.";
const OFFLINE_TEXT = "Vitals is not running. Run ssg devkit install to install and start it.";

const THEMES = ["dark", "light", "contrast"];
const THEME_KEY = "sigmashake-vitals-theme";

function readSavedTheme(getStorage) {
  try {
    const t = getStorage().getItem(THEME_KEY);
    return THEMES.includes(t) ? t : null;
  } catch {
    return null;
  }
}

function saveTheme(getStorage, theme) {
  try {
    getStorage().setItem(THEME_KEY, theme);
    return true;
  } catch {
    return false;
  }
}

function startTheme(saved) {
  return THEMES.includes(saved) ? saved : "dark";
}

function nextTheme(current) {
  return THEMES[(THEMES.indexOf(current) + 1) % THEMES.length];
}

function applyTheme(theme, root, btn) {
  root.setAttribute("data-theme", theme);
  if (!btn) return;
  const label = "Switch theme: " + theme;
  btn.setAttribute("aria-label", label);
  btn.title = label;
}

function themeStorage() {
  return window.localStorage;
}

try {
  applyTheme(
    startTheme(readSavedTheme(themeStorage)),
    document.documentElement,
    document.getElementById("theme-toggle"),
  );
} catch {}

const DAEMON_ORIGIN = "http://127.0.0.1:7914";
const TRAFFIC_ORIGIN = "http://127.0.0.1:7912";
const TRAFFIC_PLUGIN = "/plugins/traffic/";

function apiBaseFor(pathname) {
  return String(pathname || "").startsWith("/plugins/") ? DAEMON_ORIGIN : "";
}

function trafficHrefFor(pathname) {
  return apiBaseFor(pathname) ? TRAFFIC_PLUGIN : TRAFFIC_ORIGIN;
}

const API_BASE = apiBaseFor(location.pathname);

function apiUrl(path) {
  return API_BASE + path;
}

function pluginTokenOf(cfg) {
  const token = typeof cfg === "object" && cfg !== null ? cfg.token : undefined;
  return typeof token === "string" ? token : "";
}

const PLUGIN_TOKEN = pluginTokenOf(
  typeof window === "undefined" ? undefined : window.__SSG_PLUGIN_CONFIG__,
);

function apiFetch(path) {
  const headers = PLUGIN_TOKEN === "" ? {} : { "X-SigmaShake-Token": PLUGIN_TOKEN };
  return fetch(apiUrl(path), { method: "GET", credentials: "omit", headers });
}

function streamUrl(url) {
  return PLUGIN_TOKEN === "" ? url : `${url}?token=${encodeURIComponent(PLUGIN_TOKEN)}`;
}

const statusLabel = document.getElementById("status-label");
const enforceBadge = document.getElementById("enforce-badge");
const alertBanner = document.getElementById("alert-banner");
const alertIcon = document.getElementById("alert-icon");
const alertContent = document.getElementById("alert-content");
const generatedAt = document.getElementById("generated-at");
const daemonHealth = document.getElementById("daemon-health");
const pressureChips = document.getElementById("pressure-chips");

const cpuTotal = document.getElementById("cpu-total");
const perCoreBars = document.getElementById("per-core-bars");
const cpuSparkline = document.getElementById("cpu-sparkline");

const memBar = document.getElementById("mem-bar");
const swapBar = document.getElementById("swap-bar");
const memText = document.getElementById("mem-text");
const swapText = document.getElementById("swap-text");
const memSparkline = document.getElementById("mem-sparkline");
const vmStatus = document.getElementById("vm-status");

const gpuName = document.getElementById("gpu-name");
const gpuCount = document.getElementById("gpu-count");
const gpuStatus = document.getElementById("gpu-status");
const gpuUtilBar = document.getElementById("gpu-util-bar");
const gpuUtilText = document.getElementById("gpu-util-text");
const gpuMemBar = document.getElementById("gpu-mem-bar");
const gpuMemText = document.getElementById("gpu-mem-text");
const gpuPower = document.getElementById("gpu-power");
const gpuTemp = document.getElementById("gpu-temp");
const gpuMeta = document.getElementById("gpu-meta");
const gpuClocks = document.getElementById("gpu-clocks");
const gpuMedia = document.getElementById("gpu-media");
const gpuPcie = document.getElementById("gpu-pcie");

const loadVals = document.getElementById("load-vals");
const loadNcpu = document.getElementById("load-ncpu");
const psiCpuSome10 = document.getElementById("psi-cpu-some10");
const psiMemSome10 = document.getElementById("psi-mem-some10");
const psiMemFull10 = document.getElementById("psi-mem-full10");
const psiIoSome10 = document.getElementById("psi-io-some10");
const psiSparkline = document.getElementById("psi-sparkline");

const sessionsCount = document.getElementById("sessions-count");
const sessionsBody = document.getElementById("sessions-body");
const sortBtn = document.getElementById("sort-btn");

let sseActive = false;
let pollTimer = null;
let sseReconnectMs = SSE_RECONNECT_BASE_MS;
let analyticsRows = [];
let sortDesc = true;

function g(v, fallback) {
  return v === null || v === undefined ? (fallback !== undefined ? fallback : "—") : v;
}

let lastHost = null;

function naReason(host, key) {
  const list = host && Array.isArray(host.unsupported) ? host.unsupported : [];
  for (const u of list) {
    if (u && typeof u === "object" && u.key === key) return String(u.reason || NA_TEXT);
  }
  return null;
}

function naHtml(reason) {
  return `<span class="na-note" title="${escHtml(reason)}">${escHtml(NA_TEXT)}</span>`;
}

function setNaText(el, reason, baseClass) {
  if (!el) return;
  el.textContent = NA_TEXT;
  el.title = reason;
  el.className = baseClass + " na-note";
}

function escHtml(s) {
  return String(s)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function fmtMb(v) {
  const mb = numOrNull(v);
  if (mb === null) return "—";
  if (mb >= 1024) return (mb / 1024).toFixed(1) + " GB";
  return Math.round(mb) + " MB";
}

function numOrNull(v) {
  if (v === null || v === undefined || v === "") return null;
  const x = Number(v);
  return Number.isFinite(x) ? x : null;
}

function fnum(v, d) {
  const x = numOrNull(v);
  return x === null ? "—" : x.toFixed(d === undefined ? 1 : d);
}

function fval(v) {
  const x = numOrNull(v);
  if (x === null) return "—";
  return Number.isInteger(x) ? String(x) : x.toFixed(1);
}

function fmtPctD(v, d) {
  const s = fnum(v, d);
  return s === "—" ? s : s + "%";
}

function fmtPct(v) {
  return fmtPctD(v, 1);
}

function fmtPsi(v) {
  return fnum(v, 2);
}

function posOrNull(v) {
  const x = numOrNull(v);
  return x !== null && x > 0 ? x : null;
}

function fmtWatts(v) {
  const x = posOrNull(v);
  return x === null ? "—" : x.toFixed(1) + " W";
}

function fmtTemp(v) {
  const x = posOrNull(v);
  return x === null ? "—" : x.toFixed(0) + "°C";
}

function fmtMHz(v) {
  const x = posOrNull(v);
  return x === null ? "—" : Math.round(x) + " MHz";
}

function fmtSeconds(sec) {
  if (sec === null || sec === undefined) return "—";
  const s = Math.round(sec);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

function parseTime(ts) {
  if (!ts) return null;
  const t = Date.parse(ts);
  return Number.isFinite(t) && t >= NO_ACTIVITY_BEFORE ? t : null;
}

function relTime(ts) {
  const t = parseTime(ts);
  if (t === null) return "—";
  const diff = Math.round((Date.now() - t) / 1000);
  if (diff < 5) return "now";
  if (diff < 60) return `${diff}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  return `${Math.floor(diff / 3600)}h ago`;
}

function shortCwd(cwd) {
  if (!cwd) return "";
  const parts = String(cwd).replace(/\\/g, "/").split("/").filter(Boolean);
  if (parts.length <= 2) return cwd;
  return "…/" + parts.slice(-2).join("/");
}

function bandClass(band) {
  switch (String(band)) {
    case "ok":
      return "band-ok";
    case "watch":
      return "band-watch";
    case "risk":
      return "band-risk";
    case "critical":
      return "band-critical";
    default:
      return "band-dim";
  }
}

function cpuLevel(pct) {
  if (pct >= 90) return "critical";
  if (pct >= 70) return "warn";
  return "";
}

function barColorClass(pct) {
  if (pct >= 90) return "critical";
  if (pct >= 75) return "warn";
  return "";
}

function psiColorClass(v) {
  if (v >= 20) return "psi-critical";
  if (v >= 5) return "psi-warn";
  return "";
}

let lastAlertHtml = "";

const ALERT_LEVELS = ["critical", "risk", "watch", "ok"];
const ALERT_ICONS = { critical: "!!!", risk: "!", watch: "△", ok: "✓" };

function worstAlertLevel(alerts) {
  let worst = "ok";
  for (const a of alerts) {
    const l = g(a.level, "ok");
    if (ALERT_LEVELS.indexOf(l) < ALERT_LEVELS.indexOf(worst)) worst = l;
  }
  return worst;
}

function alertActionsHtml(a) {
  const actions = Array.isArray(a.actions) ? a.actions : [];
  if (actions.length === 0) return "";
  return `<ul class="alert-actions">${actions.map((act) => `<li>${escHtml(act)}</li>`).join("")}</ul>`;
}

const CONSUMER_TAG = {
  true: `<span class="consumer-tag consumer-tag-session">session</span>`,
  false: `<span class="consumer-tag consumer-tag-process">process</span>`,
};

function cpuCellHtml(p, known) {
  if (known === false) return `<span class="na-note" title="unknown">—</span>`;
  return escHtml(fmtPct(p.cpu_pct));
}

function consumerRowHtml(c) {
  return `<tr>
          <td title="${escHtml(g(c.comm, "?"))}">${escHtml(g(c.comm, "?"))}</td>
          <td class="mono">${escHtml(String(g(c.pid, "?")))}</td>
          <td class="mono">${escHtml(String(g(c.rss_mb, "?")))} MiB</td>
          <td class="mono">${cpuCellHtml(c, c.cpu_known)}</td>
          <td>${CONSUMER_TAG[!!c.session]}</td>
        </tr>`;
}

function alertConsumersHtml(a) {
  const consumers = Array.isArray(a.consumers) ? a.consumers : [];
  if (consumers.length === 0) return "";
  return `<div class="alert-consumers-wrap"><table class="alert-consumers">
        <thead><tr><th>process</th><th>PID</th><th>RSS</th><th>CPU%</th><th>type</th></tr></thead>
        <tbody>${consumers.map(consumerRowHtml).join("")}</tbody>
      </table></div>`;
}

function alertWhyHtml(a) {
  const sid = a.session_id ? String(a.session_id) : "";
  const sess = sid ? lastSessions.find((s) => s && s.session_id === sid) : null;
  if (!sess) return "";
  const why = whySummary(sess.risk || {});
  return (
    `<span class="alert-why">` +
    (why ? `<span class="alert-why-label">Why:</span> <span>${escHtml(why)}</span>` : "") +
    `<button type="button" class="alert-details-btn" data-session="${escHtml(sid)}">Show details</button></span>`
  );
}

function alertItemHtml(a) {
  return `<div class="alert-item">
      <span class="alert-title">${escHtml(g(a.title, "alert"))}</span>
      ${a.detail ? `<span class="alert-detail">${escHtml(a.detail)}</span>` : ""}
      ${alertWhyHtml(a)}
      ${alertActionsHtml(a)}
      ${alertConsumersHtml(a)}
    </div>`;
}

function renderAlerts(alerts) {
  if (!Array.isArray(alerts) || alerts.length === 0) {
    alertBanner.hidden = true;
    return;
  }

  const worstLevel = worstAlertLevel(alerts);
  alertBanner.className = "alert-banner level-" + worstLevel;
  alertBanner.hidden = false;
  alertIcon.textContent = ownOr(ALERT_ICONS, worstLevel, "!");

  const html = alerts.map(alertItemHtml).join("");

  if (html !== lastAlertHtml) {
    lastAlertHtml = html;
    setHtmlKeepFocus(alertContent, html, "data-session");
  }
}

function scrollBehavior() {
  try {
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
  } catch {
    return "smooth";
  }
}

alertContent.addEventListener("click", (ev) => {
  const btn = closestEl(ev.target, "button.alert-details-btn");
  if (!btn) return;
  const key = btn.getAttribute("data-session");
  if (!key) return;
  expandedSessions.add(key);
  renderSessionsTable(lastSessions, true);
  const row = document.getElementById(domId("sr-", key));
  if (!row) return;
  try {
    const eb = row.querySelector("button.expand-btn");
    if (eb) eb.focus({ preventScroll: true });
    row.scrollIntoView({ block: "nearest", behavior: scrollBehavior() });
  } catch {}
});

function renderHost(host) {
  if (!host) return;
  const cpu = host.cpu || {};
  const mem = host.mem || {};
  renderCpuTotal(cpu);
  renderCoreBars(host, cpu);
  renderMemory(mem);
  renderSwap(host, mem);
  renderLoad(host);
  renderPsi(host);
}

function renderCpuTotal(cpu) {
  const unit = cpuTotal.nextElementSibling;
  if (cpu.stale === true) {
    const age = g(cpu.age_s, null);
    const label = age !== null ? `stale (${Math.round(age)}s old)` : "not measured yet";
    cpuTotal.textContent = label;
    cpuTotal.title = "CPU reading is not live: " + label;
    cpuTotal.className = "big-num na-note";
    cpuTotal.dataset.level = "";
    if (unit) unit.hidden = true;
    return;
  }
  const totalPct = g(cpu.total_pct, null);
  cpuTotal.className = "big-num";
  cpuTotal.title = "";
  if (unit) unit.hidden = false;
  cpuTotal.textContent = totalPct !== null ? totalPct.toFixed(1) : "—";
  cpuTotal.dataset.level = totalPct !== null ? cpuLevel(totalPct) : "";
}

function coreBarClass(pct) {
  if (pct >= 90) return "core-bar core-critical";
  if (pct >= 70) return "core-bar core-warn";
  return "core-bar";
}

function coreBar(pct) {
  const bar = document.createElement("div");
  bar.className = coreBarClass(pct);
  bar.style.height = Math.max(2, Math.round((pct / 100) * 28)) + "px";
  bar.title = fmtPct(pct);
  return bar;
}

function renderCoreBars(host, cpu) {
  const coreNa = naReason(host, "cpu.per_core");
  if (coreNa !== null) {
    perCoreBars.innerHTML = naHtml(coreNa);
    return;
  }
  const cores = Array.isArray(cpu.per_core) ? cpu.per_core : [];
  if (cores.length === 0) return;
  perCoreBars.innerHTML = "";
  for (const pct of cores) perCoreBars.appendChild(coreBar(pct));
}

function setUsageBar(bar, pct, baseClass) {
  if (pct === null) return;
  bar.style.width = Math.min(100, pct).toFixed(1) + "%";
  bar.className = baseClass + barColorClass(pct);
}

function setTextAndTitle(el, text) {
  el.textContent = text;
  el.title = text;
}

function renderMemory(mem) {
  const memUsedPct = g(mem.used_pct, null);
  setUsageBar(memBar, memUsedPct, "usage-bar ");
  setTextAndTitle(
    memText,
    `${fmtMb(mem.used_mb)} / ${fmtMb(mem.total_mb)} (${fmtPct(memUsedPct)})`,
  );
}

function renderSwap(host, mem) {
  const swapNa = naReason(host, "mem.swap");
  if (swapNa !== null) {
    swapBar.style.width = "0%";
    setNaText(swapText, swapNa, "usage-text");
    return;
  }
  const swapUsedPct = g(mem.swap_used_pct, null);
  setUsageBar(swapBar, swapUsedPct, "usage-bar swap-bar ");
  swapText.className = "usage-text";
  setTextAndTitle(
    swapText,
    `${fmtMb(mem.swap_used_mb)} / ${fmtMb(mem.swap_total_mb)} (${fmtPct(swapUsedPct)})`,
  );
}

function renderLoad(host) {
  const l1 = g(host.load1, null);
  const nc = g(host.num_cpu, null);
  const loadNa = naReason(host, "load");
  if (loadNa !== null) {
    setNaText(loadVals, loadNa, "stat-val mono");
  } else if (l1 !== null) {
    loadVals.className = "stat-val mono";
    setTextAndTitle(
      loadVals,
      [l1, g(host.load5, null), g(host.load15, null)].map((v) => fnum(v, 2)).join("  "),
    );
  }
  if (nc !== null) setTextAndTitle(loadNcpu, `(${nc} cores)`);
}

function renderPsiField(el, v, psiNa) {
  if (!el) return;
  if (psiNa !== null) {
    setNaText(el, psiNa, "stat-val mono");
    return;
  }
  el.title = "";
  el.textContent = v !== null ? fmtPsi(v) : "—";
  el.className = "stat-val mono " + (v !== null ? psiColorClass(v) : "");
}

function renderPsi(host) {
  const psi = host.psi || {};
  const psiFields = [
    [psiCpuSome10, g(psi.cpu_some10, null)],
    [psiMemSome10, g(psi.mem_some10, null)],
    [psiMemFull10, g(psi.mem_full10, null)],
    [psiIoSome10, g(psi.io_some10, null)],
  ];
  const psiNa = naReason(host, "psi");
  if (psiNa !== null && psiSparkline) psiSparkline.innerHTML = naHtml(psiNa);
  for (const [el, v] of psiFields) renderPsiField(el, v, psiNa);
}

const SWAP_OCCUPANCY_AMPLIFY_PCT = 90;
const SWAP_IN_AMPLIFY_PPS = 20000;
const SWAP_OUT_AMPLIFY_PPS = 20000;
const PSI_MEM_AMPLIFY_PCT = 10;
const RSS_WEIGHT_BASE = 0.015;
const RSS_WEIGHT_AMP = 0.05;
const RSS_AMPLIFY_FACTOR = (RSS_WEIGHT_BASE + RSS_WEIGHT_AMP) / RSS_WEIGHT_BASE;

const PSI_MEM_CRIT_PCT = 20;
const PSI_CPU_WARN_PCT = 5;
const PSI_CPU_CRIT_PCT = 20;

const AMPLIFY_TEXT = `amplifies RSS risk ×${RSS_AMPLIFY_FACTOR.toFixed(1)}`;

const CHIP_GLYPH = { ok: "✓", warn: "△", crit: "!", na: "–" };
const CHIP_WORD = { ok: "ok", warn: "warning", crit: "critical", na: "no data" };

function chipHtml(level, text, title) {
  return (
    `<span class="chip chip-${escHtml(level)}" title="${escHtml(title)}">` +
    `<span class="chip-glyph" aria-hidden="true">${escHtml(CHIP_GLYPH[level] || "")}</span>` +
    `<span class="sr-only">${escHtml(CHIP_WORD[level] || "")}: </span>${escHtml(text)}</span>`
  );
}

function levelFor(v, warnAt, critAt) {
  const x = numOrNull(v);
  if (x === null) return "na";
  if (x >= critAt) return "crit";
  if (x >= warnAt) return "warn";
  return "ok";
}

const FORK_LEVEL = { ok: "ok", watch: "warn", storm: "crit" };

function ownOr(table, key, fallback) {
  return Object.hasOwn(table, key) ? table[key] : fallback;
}

function isElevated(level) {
  return level === "warn" || level === "crit";
}

function swapState(mem) {
  const m = mem || {};
  const pct = numOrNull(m.swap_used_pct);
  const total = numOrNull(m.swap_total_mb);
  const hasDevice = total === null ? pct !== null : total > 0;
  const rateKnown = m.swap_rate_known === true;
  const inPps = rateKnown ? numOrNull(m.swap_in_pps) : null;
  const outPps = rateKnown ? numOrNull(m.swap_out_pps) : null;
  return {
    pct,
    inPps,
    outPps,
    full: pct !== null && hasDevice && pct >= SWAP_OCCUPANCY_AMPLIFY_PCT,
    inFast: inPps !== null && inPps > SWAP_IN_AMPLIFY_PPS,
    outFast: outPps !== null && outPps > SWAP_OUT_AMPLIFY_PPS,
  };
}

function fmtPps(v) {
  return Math.round(v).toLocaleString("en-US");
}

function swapLevel(st) {
  if (st.pct === null) return "na";
  if (st.full) return "crit";
  return st.inFast || st.outFast ? "warn" : "ok";
}

function swapReason(st) {
  if (st.full) return `≥${SWAP_OCCUPANCY_AMPLIFY_PCT}% full`;
  if (st.inFast && st.outFast) return "swap-in and swap-out fast";
  if (st.inFast) return "swap-in fast";
  if (st.outFast) return "swap-out fast";
  return "";
}

function swapRatesText(st) {
  if (st.inPps === null || st.outPps === null) return "";
  return `in ${fmtPps(st.inPps)} / out ${fmtPps(st.outPps)} pages/s`;
}

function swapRateNote(rateNa, st, rates) {
  if (rateNa !== null) return `Swap rate: ${NA_TEXT}. ${rateNa}`;
  if (!rates) return "Swap rate: not known yet (no rate data in this sample).";
  return `Swap rate now: swap-in ${fmtPps(st.inPps)} pages/s, swap-out ${fmtPps(st.outPps)} pages/s.`;
}

function swapChipTitle(rateNote) {
  return (
    `Swap used. The risk scorer raises the weight of resident memory (RSS) by ${RSS_AMPLIFY_FACTOR.toFixed(1)} times only on real memory pressure: ` +
    `PSI memory some10 at ${PSI_MEM_AMPLIFY_PCT}% or more, swap-in above ${SWAP_IN_AMPLIFY_PPS.toLocaleString("en-US")} pages/s, ` +
    `swap-out above ${SWAP_OUT_AMPLIFY_PPS.toLocaleString("en-US")} pages/s, or swap occupancy at ${SWAP_OCCUPANCY_AMPLIFY_PCT}% or more. ` +
    `Swap that is only partly full does not raise the weight. ${rateNote}`
  );
}

function swapChip(mem, host) {
  const swapNa = naReason(host, "mem.swap");
  if (swapNa !== null) return chipHtml("na", `swap ${NA_TEXT}`, swapNa);
  const st = swapState(mem);
  const lvl = swapLevel(st);
  const rates = swapRatesText(st);
  const text =
    `swap ${fmtPct(st.pct)}` +
    (rates ? ` · ${rates}` : "") +
    (isElevated(lvl) ? ` · ${swapReason(st)} ${AMPLIFY_TEXT}` : "");
  return chipHtml(
    lvl,
    text,
    swapChipTitle(swapRateNote(naReason(host, "mem.swap_rate"), st, rates)),
  );
}

function psiMemChip(psi, host) {
  const psiNa = naReason(host, "psi");
  if (psiNa !== null) return chipHtml("na", `PSI mem ${NA_TEXT}`, psiNa);
  const pm = g(psi.mem_some10, null);
  const lvl = levelFor(pm, PSI_MEM_AMPLIFY_PCT, PSI_MEM_CRIT_PCT);
  return chipHtml(
    lvl,
    `PSI mem some10 ${fmtPctD(pm, 2)}` +
      (isElevated(lvl) ? ` · ≥${PSI_MEM_AMPLIFY_PCT}% ${AMPLIFY_TEXT}` : ""),
    `Memory pressure (PSI some, 10 s). At ${PSI_MEM_AMPLIFY_PCT}% or more the risk scorer raises the weight of resident memory (RSS).`,
  );
}

function psiCpuChip(psi, host) {
  const psiNa = naReason(host, "psi");
  if (psiNa !== null) return chipHtml("na", `PSI cpu ${NA_TEXT}`, psiNa);
  const pc = g(psi.cpu_some10, null);
  return chipHtml(
    levelFor(pc, PSI_CPU_WARN_PCT, PSI_CPU_CRIT_PCT),
    `PSI cpu some10 ${fmtPctD(pc, 2)}`,
    "CPU pressure (PSI some, 10 s).",
  );
}

function forkChip(host) {
  const forkNa = naReason(host, "fork_rate");
  if (forkNa !== null) return chipHtml("na", `fork ${NA_TEXT}`, forkNa);
  const fb = String(g(host.fork_band, ""));
  const fr = g(host.fork_rate, null);
  const rate = fnum(fr, 0);
  return chipHtml(
    ownOr(FORK_LEVEL, fb, "na"),
    `fork ${fb || "—"}` + (rate !== "—" ? ` · ${rate}/s` : ""),
    "Process creation rate and band. A fork storm can trip the fork-storm breaker.",
  );
}

function renderPressure(host) {
  if (!pressureChips) return;
  if (!host) {
    pressureChips.innerHTML = `<span class="empty-msg">no data</span>`;
    return;
  }
  const mem = host.mem || {};
  const psi = host.psi || {};
  pressureChips.innerHTML = [
    swapChip(mem, host),
    psiMemChip(psi, host),
    psiCpuChip(psi, host),
    forkChip(host),
  ].join("");
}

function renderVM(host) {
  const el = vmStatus;
  if (!el) return;
  const vmNa = naReason(host, "vm");
  if (vmNa !== null) {
    el.textContent = `Windows VM: ${NA_TEXT}`;
    el.title = vmNa;
    el.className = "vm-status vm-unknown";
    return;
  }
  const vm = host ? host.vm : null;
  if (!vm) {
    el.textContent = "Windows VM: unavailable";
    el.className = "vm-status vm-unknown";
    return;
  }
  const state = g(vm.state, "unknown");
  const mem = vm.max_mem_mib ? ` · ${fmtMb(vm.max_mem_mib)} cfg` : "";
  const auto = vm.autostart ? " · autostart" : "";
  el.textContent = `Windows VM: ${String(state).toUpperCase()}${mem}${auto}`;
  el.title = vm.err ? `probe error: ${vm.err}` : `source: ${g(vm.source, "virsh")}`;
  el.className =
    "vm-status vm-" + (state === "running" ? "running" : state === "shut off" ? "off" : "unknown");
}

function renderGPU(gpuSet) {
  if (!gpuName || !gpuStatus) return;

  const gpus = gpuSet && Array.isArray(gpuSet.gpus) ? gpuSet.gpus : [];
  const gpu = gpus.length > 0 ? gpus[0] : null;
  const err = gpuSet ? g(gpuSet.err, "") : "";

  if (!gpu) {
    renderGPUUnavailable(err);
    return;
  }
  renderGPUHeader(gpuSet, gpus, gpu, err);
  renderGPUBars(gpu, lastHost);
  renderGPUDetails(gpu, lastHost);
}

function renderGPUUnavailable(err) {
  gpuName.textContent = "No GPU telemetry";
  gpuCount.textContent = "";
  gpuStatus.textContent = err || "nvidia-smi unavailable";
  gpuStatus.title = err || "GPU probe is disabled or no vendor tool is installed";
  gpuStatus.className = "gpu-status gpu-error";
  gpuUtilBar.style.width = "0%";
  gpuUtilBar.className = "usage-bar gpu-util-bar";
  setTextAndTitle(gpuUtilText, "—");
  gpuMemBar.style.width = "0%";
  gpuMemBar.className = "usage-bar gpu-mem-bar";
  setTextAndTitle(gpuMemText, "—");
  setTextAndTitle(gpuPower, "power —");
  setTextAndTitle(gpuTemp, "temp —");
  setTextAndTitle(gpuMeta, "p-state —");
  setTextAndTitle(gpuClocks, "clocks —");
  setTextAndTitle(gpuMedia, "fan/media —");
  setTextAndTitle(gpuPcie, "pcie —");
}

function renderGPUHeader(gpuSet, gpus, gpu, err) {
  const source = g(gpuSet.source, "gpu");
  const sampled = g(gpuSet.sampled_at, null);
  const stale = g(gpuSet.stale, false);

  gpuName.textContent = g(gpu.name, "GPU " + g(gpu.index, 0));
  gpuName.title = gpuName.textContent;
  gpuCount.textContent = gpus.length > 1 ? `+${gpus.length - 1}` : "";

  let status = source;
  if (sampled) status += ` · ${relTime(sampled)}`;
  if (stale) status += " · stale";
  if (err) status += " · probe degraded";
  gpuStatus.textContent = status;
  gpuStatus.title = err ? `${status}: ${err}` : status;
  gpuStatus.className = "gpu-status" + (stale ? " gpu-stale" : err ? " gpu-error" : "");
}

function setGpuCell(el, host, key, base, text) {
  const na = naReason(host, key);
  if (na !== null) {
    setNaText(el, na, base);
    return;
  }
  el.className = base;
  setTextAndTitle(el, text);
}

function renderGPUBars(gpu, host) {
  const utilPct = g(gpu.util_pct, null);
  const memPct = g(gpu.mem_used_pct, null);
  const usedNa = naReason(host, "gpu.mem_used");
  const totalNa = naReason(host, "gpu.mem_total");

  if (utilPct !== null) {
    gpuUtilBar.style.width = Math.min(100, Number(utilPct)).toFixed(1) + "%";
    gpuUtilBar.className = "usage-bar gpu-util-bar " + barColorClass(utilPct);
  }
  setTextAndTitle(gpuUtilText, fmtPct(utilPct));

  if (usedNa !== null || totalNa !== null) {
    gpuMemBar.style.width = "0%";
    gpuMemBar.className = "usage-bar gpu-mem-bar";
    if (usedNa !== null) setNaText(gpuMemText, usedNa, "usage-text");
    else {
      gpuMemText.className = "usage-text";
      setTextAndTitle(gpuMemText, fmtMb(gpu.mem_used_mb));
    }
    return;
  }
  gpuMemText.className = "usage-text";
  if (memPct !== null) {
    gpuMemBar.style.width = Math.min(100, Number(memPct)).toFixed(1) + "%";
    gpuMemBar.className = "usage-bar gpu-mem-bar " + barColorClass(memPct);
  }
  setTextAndTitle(
    gpuMemText,
    `${fmtMb(gpu.mem_used_mb)} / ${fmtMb(gpu.mem_total_mb)} (${fmtPct(memPct)})`,
  );
}

function renderGPUDetails(gpu, host) {
  const p = fmtWatts(gpu.power_watts);
  const limit = fmtWatts(gpu.power_limit_watts);
  setGpuCell(
    gpuPower,
    host,
    "gpu.power",
    "mono",
    limit !== "—" ? `power ${p} / ${limit}` : `power ${p}`,
  );
  setGpuCell(gpuTemp, host, "gpu.temp", "mono", `temp ${fmtTemp(gpu.temp_c)}`);
  const meta = [
    g(gpu.p_state, ""),
    gpu.driver_version ? `drv ${gpu.driver_version}` : "",
    gpu.pci_bus_id || "",
  ]
    .filter(Boolean)
    .join(" · ");
  gpuMeta.textContent = meta || "p-state —";
  gpuMeta.title = gpu.uuid ? `${meta || "p-state —"} · uuid ${gpu.uuid}` : meta;
  setTextAndTitle(
    gpuClocks,
    `gfx ${fmtMHz(gpu.clock_graphics_mhz)} / mem ${fmtMHz(gpu.clock_memory_mhz)}`,
  );
  setGpuCell(
    gpuMedia,
    host,
    "gpu.media",
    "mono",
    `fan ${fmtPct(gpu.fan_pct)} · enc ${fmtPct(gpu.encoder_util_pct)} · dec ${fmtPct(gpu.decoder_util_pct)}`,
  );
  setTextAndTitle(
    gpuPcie,
    gpu.pcie_link_width ? `PCIe x${gpu.pcie_link_width} gen${g(gpu.pcie_link_gen, "—")}` : "pcie —",
  );
}

function renderSparklineSvg(container, points, colorVar, label) {
  if (!container || !Array.isArray(points)) return;
  const vals = points.map(numOrNull);
  const known = vals.filter((v) => v !== null);
  if (known.length < 2) return;
  const W = 200;
  const H = 28;
  const padL = 2;
  const padR = 2;
  const padT = 2;
  const padB = 2;
  const iW = W - padL - padR;
  const iH = H - padT - padB;
  const max = Math.max(1, ...known);
  const n = vals.length;
  const x = (i) => (padL + (i / (n - 1)) * iW).toFixed(2);
  const y = (v) => (padT + iH - (v / max) * iH).toFixed(2);

  const runs = [];
  let run = [];
  vals.forEach((v, i) => {
    if (v === null) {
      if (run.length) runs.push(run);
      run = [];
      return;
    }
    run.push([x(i), y(v)]);
  });
  if (run.length) runs.push(run);

  const shapes = runs
    .map((r) =>
      r.length === 1
        ? `<circle cx="${r[0][0]}" cy="${r[0][1]}" r="1" fill="${colorVar}"/>`
        : `<polyline points="${r.map((pt) => pt.join(",")).join(" ")}" fill="none" stroke="${colorVar}" stroke-width="1.5" stroke-linejoin="round"/>`,
    )
    .join("");

  container.innerHTML =
    `<svg viewBox="0 0 ${W} ${H}" width="100%" height="${H}" preserveAspectRatio="none" role="img" aria-label="${escHtml(label)}">` +
    shapes +
    `</svg>`;
}

function rowField(r, key) {
  if (!r || typeof r !== "object") return null;
  return numOrNull(r[key]);
}

function updateSparklines(rows) {
  if (!Array.isArray(rows) || rows.length === 0) return;
  analyticsRows = rows.slice(-SPARKLINE_MAX_POINTS);
  const cpuPts = analyticsRows.map((r) => rowField(r, "cpu_pct"));
  const memPts = analyticsRows.map((r) => rowField(r, "mem_used_pct"));
  const psiPts = analyticsRows.map((r) => rowField(r, "mem_psi10"));

  renderSparklineSvg(cpuSparkline, cpuPts, "var(--blue)", "CPU % over time");
  renderSparklineSvg(memSparkline, memPts, "var(--purple)", "Mem used % over time");
  if (naReason(lastHost, "psi") === null) {
    renderSparklineSvg(psiSparkline, psiPts, "var(--warn-fill)", "Mem PSI10 over time");
  }
}

let lastSessions = [];
const expandedSessions = new Set();

const DETAIL_COLSPAN = 6;
const IDLE_WARN_SECONDS = 24 * 3600;
const MAX_DETAIL_PIDS = 20;

const FACTOR_CLASS = {
  cpu_share: "fc-cpu",
  rss: "fc-rss",
  gate_holder_hot: "fc-gate",
  large_proc_tree: "fc-tree",
  sustained_cpu: "fc-sus",
};

function factorClass(key) {
  return ownOr(FACTOR_CLASS, key, "fc-x");
}

function domId(prefix, key) {
  return prefix + String(key).replace(/[^A-Za-z0-9_-]/g, "_");
}

function closestEl(target, selector) {
  return target && typeof target.closest === "function" ? target.closest(selector) : null;
}

function applyDataStyles(root) {
  if (!root || typeof root.querySelectorAll !== "function") return;
  for (const el of root.querySelectorAll("[data-w]")) {
    const w = numOrNull(el.getAttribute("data-w"));
    if (w !== null) el.style.width = w + "%";
  }
  for (const el of root.querySelectorAll("[data-left]")) {
    const l = numOrNull(el.getAttribute("data-left"));
    if (l !== null) el.style.left = l + "%";
  }
}

function setHtmlKeepFocus(el, html, keyAttr) {
  let key = null;
  try {
    const af = document.activeElement;
    if (af && el.contains(af) && typeof af.getAttribute === "function")
      key = af.getAttribute(keyAttr);
  } catch {
    key = null;
  }
  el.innerHTML = html;
  applyDataStyles(el);
  if (key === null || key === undefined) return;
  try {
    for (const b of el.querySelectorAll("button")) {
      if (b.getAttribute(keyAttr) === key) {
        b.focus({ preventScroll: true });
        break;
      }
    }
  } catch {}
}

function riskFactors(risk) {
  const fs = risk && Array.isArray(risk.factors) ? risk.factors : [];
  return fs.filter((f) => f && typeof f === "object");
}

function factorName(f) {
  return String(g(f.label, g(f.key, "factor")));
}

function firedFactors(risk) {
  return riskFactors(risk)
    .filter((f) => f.fired === true)
    .sort((a, b) => (Number(b.points) || 0) - (Number(a.points) || 0));
}

function dominantCause(risk) {
  const top = firedFactors(risk)[0];
  if (top) return `${factorName(top)} · ${fnum(top.points)} pts`;
  const reasons = Array.isArray(risk.reasons) ? risk.reasons : [];
  return reasons.length > 0 ? String(reasons[0]) : "";
}

function whySummary(risk) {
  const fired = firedFactors(risk);
  if (fired.length > 0)
    return fired.map((f) => `${factorName(f)} ${fnum(f.points)} pts`).join(", ");
  const reasons = Array.isArray(risk.reasons) ? risk.reasons : [];
  return reasons.map((r) => String(r)).join("; ");
}

function rawScore(risk, factors) {
  const raw = numOrNull(risk.raw);
  if (raw !== null) return raw;
  return factors.reduce((s, f) => s + (f.fired === true ? Number(f.points) || 0 : 0), 0);
}

function scoreLineText(risk, band, conf, factors) {
  const head = `Score ${g(risk.score, 0)} (${band})`;
  const hasRaw = numOrNull(risk.raw) !== null;
  if (risk.cap === "clamp_100") {
    return `${head} = raw ${hasRaw ? fnum(risk.raw) : fnum(rawScore(risk, factors))}, clamped to 100`;
  }
  if (risk.cap === "low_confidence") {
    return (
      `${head}, capped at 59: attribution confidence is ${conf}` +
      (hasRaw ? ` (raw ${fnum(risk.raw)})` : "")
    );
  }
  if (factors.length === 0) return head;
  const raw = rawScore(risk, factors);
  const sc = Number(g(risk.score, 0));
  if (sc < raw - 1e-6) {
    return `${head} = ${fnum(raw)} rounded down (sum of the factors below)`;
  }
  return `${head} = sum of the factors below`;
}

function compositionHtml(factors, raw) {
  const fired = factors.filter((f) => f.fired === true && (Number(f.points) || 0) > 0);
  if (fired.length === 0) return `<p class="detail-empty">No factor added points.</p>`;
  const denom = Math.max(raw, 100);
  const segs = fired
    .map((f) => {
      const pts = Number(f.points) || 0;
      const pct = Math.min(100, Math.max(0, (pts / denom) * 100));
      const tip = `${factorName(f)}: ${fnum(pts)} pts`;
      return `<span class="comp-seg ${escHtml(factorClass(f.key))}" data-w="${escHtml(pct.toFixed(2))}" title="${escHtml(tip)}"></span>`;
    })
    .join("");
  const mark =
    raw > 100
      ? `<span class="comp-mark" data-left="${escHtml(((100 / denom) * 100).toFixed(2))}" title="Score cap: 100"></span>`
      : "";
  const legend = fired
    .map(
      (f) =>
        `<li><span class="comp-swatch ${escHtml(factorClass(f.key))}"></span>${escHtml(factorName(f))} ${escHtml(fnum(f.points))} pts</li>`,
    )
    .join("");
  const label =
    "Composition of the raw risk score: " +
    fired.map((f) => `${factorName(f)} ${fnum(f.points)} pts`).join(", ");
  return (
    `<div class="comp-bar" role="img" aria-label="${escHtml(label)}">${segs}${mark}</div>` +
    `<ul class="comp-legend">${legend}</ul>`
  );
}

function factorTableHtml(factors) {
  const rows = factors
    .map((f) => {
      const fired = f.fired === true;
      const unit = String(g(f.unit, ""));
      const thr = numOrNull(f.threshold);
      const thrTxt = thr === null || thr === 0 ? "—" : `${fval(thr)} ${unit}`.trim();
      const measured = `${fval(f.value)} ${unit}`.trim();
      const swatch = fired
        ? `<span class="comp-swatch ${escHtml(factorClass(f.key))}"></span>`
        : "";
      const state = fired ? "" : ` <span class="factor-state">(did not fire)</span>`;
      return `<tr class="${fired ? "factor-on" : "factor-off"}">
      <td>${swatch}${escHtml(factorName(f))}${state}</td>
      <td class="mono">${escHtml(measured)}</td>
      <td class="mono">${escHtml(thrTxt)}</td>
      <td class="mono">${escHtml(fnum(f.points))}</td>
      <td class="formula">${escHtml(g(f.formula, "—"))}</td>
    </tr>`;
    })
    .join("");
  return `<table class="detail-table">
    <thead><tr><th>Factor</th><th>Measured</th><th>Threshold</th><th>Points</th><th>How it is computed</th></tr></thead>
    <tbody>${rows}</tbody>
  </table>`;
}

function topProcsHtml(sess) {
  const procs = Array.isArray(sess.top_procs)
    ? sess.top_procs.filter((p) => p && typeof p === "object")
    : [];
  if (procs.length === 0)
    return `<p class="detail-empty">No per-process detail is available for this session.</p>`;
  const rows = procs
    .map((p) => {
      const cmd = String(g(p.cmdline, ""));
      const cmdNa = cmd === "" ? naReason(lastHost, "proc.cmdline") : null;
      const cmdCell =
        cmdNa !== null
          ? naHtml(cmdNa)
          : `<div class="cmd" title="${escHtml(cmd)}">${escHtml(cmd || "—")}</div>`;
      return `<tr>
      <td class="mono">${escHtml(g(p.pid, "?"))}</td>
      <td>${escHtml(g(p.comm, "?"))}</td>
      <td class="mono">${escHtml(p.rss_mb === null || p.rss_mb === undefined ? "—" : fmtMb(Number(p.rss_mb)))}</td>
      <td class="mono">${cpuCellHtml(p, p.cpu_known)}</td>
      <td>${cmdCell}</td>
    </tr>`;
    })
    .join("");
  return `<table class="detail-table">
    <thead><tr><th>PID</th><th>Process</th><th>RSS</th><th>CPU</th><th>Command</th></tr></thead>
    <tbody>${rows}</tbody>
  </table>`;
}

function contextHtml(sess, conf, matched, pids) {
  const t = parseTime(sess.last_activity);
  let activity = "not recorded";
  let warn = "";
  if (t !== null) {
    activity = `${new Date(t).toLocaleString()} (${relTime(sess.last_activity)})`;
    const idle = (Date.now() - t) / 1000;
    if (idle > IDLE_WARN_SECONDS) {
      const days = Math.floor(idle / 86400);
      warn =
        `<div class="idle-warn" role="note">△ Idle for ${escHtml(days)} day${days === 1 ? "" : "s"}. ` +
        `These PIDs can belong to a resumed or different session; the attribution can be wrong.</div>`;
    }
  }
  const shown = pids.slice(0, MAX_DETAIL_PIDS).join(", ");
  const more = pids.length > MAX_DETAIL_PIDS ? ` … +${pids.length - MAX_DETAIL_PIDS} more` : "";
  const count = g(sess.proc_count, pids.length);
  return `${warn}<div class="detail-ctx">
    <span>Last activity: <span class="mono">${escHtml(activity)}</span></span>
    <span>Confidence: <span class="mono">${escHtml(conf)}</span> · matched: <span class="mono">${escHtml(matched ? "yes" : "no")}</span> · processes: <span class="mono">${escHtml(count)}</span></span>
    <span>PIDs: <span class="mono">${escHtml(shown || "none")}${escHtml(more)}</span></span>
  </div>`;
}

function detailRowHtml(sess, key, band, conf, matched, pids) {
  const risk = sess.risk || {};
  const factors = riskFactors(risk);
  const reasons = Array.isArray(risk.reasons) ? risk.reasons : [];
  let riskHtml;
  if (factors.length > 0) {
    riskHtml = `<div class="detail-section"><h3>Composition</h3>${compositionHtml(factors, Math.max(rawScore(risk, factors), 0))}</div>
      <div class="detail-section"><h3>Factors</h3>${factorTableHtml(factors)}</div>`;
  } else {
    const items =
      reasons.length > 0
        ? reasons.map((r) => `<li>${escHtml(r)}</li>`).join("")
        : `<li class="detail-empty">No reasons reported.</li>`;
    riskHtml = `<div class="detail-section"><h3>Reasons</h3><ul class="detail-reasons">${items}</ul></div>`;
  }
  return `<tr class="session-detail" id="${escHtml(domId("sd-", key))}">
    <td colspan="${escHtml(DETAIL_COLSPAN)}">
      <div class="detail-score">${escHtml(scoreLineText(risk, band, conf, factors))}</div>
      <div class="detail-grid">
        ${riskHtml}
        <div class="detail-section"><h3>Top processes</h3>${topProcsHtml(sess)}</div>
        <div class="detail-section"><h3>Context</h3>${contextHtml(sess, conf, matched, pids)}</div>
      </div>
    </td>
  </tr>`;
}

function sessionRowClass(band, matched, conf) {
  if (band === "critical") return "row-critical";
  return !matched || conf === "none" ? "row-dim" : "";
}

function projectCellHtml(slug, cwd, projName, key, isOpen) {
  const cwdNa = cwd === "" ? naReason(lastHost, "proc.cwd") : null;
  const cwdLine =
    cwdNa !== null ? naHtml(cwdNa) : `<span class="proj-cwd">${escHtml(shortCwd(cwd))}</span>`;
  const projText = slug
    ? `<span title="${escHtml(cwd)}">${escHtml(slug)}</span><br>${cwdLine}`
    : cwdNa !== null
      ? cwdLine
      : `<span title="${escHtml(cwd)}">${escHtml(shortCwd(cwd)) || "—"}</span>`;
  return `<div class="proj-cell">${expandButtonHtml(key, isOpen, projName)}<div>${projText}</div></div>`;
}

function expandButtonHtml(key, isOpen, projName) {
  if (key === "") return "";
  const controls = isOpen ? ` aria-controls="${escHtml(domId("sd-", key))}"` : "";
  return (
    `<button type="button" class="expand-btn" data-key="${escHtml(key)}" aria-expanded="${isOpen ? "true" : "false"}"` +
    `${controls} aria-label="${escHtml("Show risk details for " + projName)}">` +
    `<span class="chev" aria-hidden="true">›</span></button>`
  );
}

function pidCellHtml(pids, pidCount, matched) {
  if (pids.length === 0) return `<span class="empty-msg">${matched ? "0" : "—"}</span>`;
  return `<abbr title="${escHtml(pids.slice(0, 8).join(", "))}${pids.length > 8 ? "…" : ""}">${escHtml(pidCount)} proc</abbr>`;
}

function riskCellHtml(risk, band, score) {
  const reasons = Array.isArray(risk.reasons) ? risk.reasons : [];
  const pill = `<span class="band-pill ${escHtml(bandClass(band))}">${escHtml(band)}</span>`;
  const reasonHtml =
    reasons.length > 0
      ? `<div class="reasons-wrap">${pill}<div class="reasons-tip">${reasons.map((r) => escHtml(r)).join("<br>")}</div></div>`
      : pill;
  const cause = dominantCause(risk);
  const causeHtml = cause
    ? `<span class="risk-cause" title="${escHtml(cause)}">${escHtml(cause)}</span>`
    : "";
  return `<div class="risk-cell">
          <span class="risk-score ${riskScoreClass(score)}">${escHtml(score)}</span>
          ${reasonHtml}
          ${causeHtml}
        </div>`;
}

function fmtOrDash(v, fmt) {
  return v === null ? "—" : fmt(v);
}

function sessionRowsHtml(sess) {
  const risk = sess.risk || {};
  const score = g(risk.score, 0);
  const band = String(g(risk.band, "ok"));
  const matched = g(sess.matched, false);
  const conf = String(g(sess.confidence, "none"));
  const key = String(g(sess.session_id, ""));
  const isOpen = key !== "" && expandedSessions.has(key);

  const slug = String(g(sess.project_slug, ""));
  const cwd = String(g(sess.cwd, ""));
  const projName = slug || shortCwd(cwd) || key || "session";

  const pids = Array.isArray(sess.pids) ? sess.pids : [];
  const pidCount = g(sess.proc_count, pids.length);
  const cpuPct = g(sess.cpu_pct, null);
  const rssMb = g(sess.rss_mb, null);

  const idAttr = key === "" ? "" : ` id="${escHtml(domId("sr-", key))}"`;
  const main = `<tr${idAttr} class="${escHtml(sessionRowClass(band, matched, conf))}">
      <td>${projectCellHtml(slug, cwd, projName, key, isOpen)}</td>
      <td>${escHtml(relTime(sess.last_activity))}</td>
      <td>${pidCellHtml(pids, pidCount, matched)}</td>
      <td>${sess.cpu_unknown === true ? cpuCellHtml({}, false) : escHtml(fmtOrDash(cpuPct, fmtPct))}</td>
      <td>${escHtml(fmtOrDash(rssMb, (v) => fmtMb(Number(v))))}</td>
      <td>${riskCellHtml(risk, band, score)}</td>
    </tr>`;
  return isOpen ? main + detailRowHtml(sess, key, band, conf, matched, pids) : main;
}

sortBtn.addEventListener("click", () => {
  sortDesc = !sortDesc;
  sortBtn.textContent = sortDesc ? "risk ↓" : "risk ↑";
  renderSessionsTable(lastSessions, true);
});

sessionsBody.addEventListener("click", (ev) => {
  const btn = closestEl(ev.target, "button.expand-btn");
  if (!btn) return;
  const key = btn.getAttribute("data-key");
  if (!key) return;
  if (expandedSessions.has(key)) expandedSessions.delete(key);
  else expandedSessions.add(key);
  renderSessionsTable(lastSessions, true);
});

function selectionInSessions() {
  try {
    const sel = document.getSelection();
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) return false;
    return sel.containsNode(sessionsBody, true);
  } catch {
    return false;
  }
}

let sessionsDirty = false;
document.addEventListener("selectionchange", () => {
  if (sessionsDirty && !selectionInSessions()) renderSessionsTable(lastSessions, true);
});

function pruneExpanded(sessions) {
  const live = new Set(sessions.map((s) => s && String(g(s.session_id, ""))));
  for (const id of [...expandedSessions]) if (!live.has(id)) expandedSessions.delete(id);
}

function sessionScore(s) {
  return Number(g(s.risk?.score, 0)) || 0;
}

function sortedSessions(sessions) {
  const dir = sortDesc ? -1 : 1;
  return sessions
    .filter((s) => s && typeof s === "object")
    .sort((a, b) => dir * (sessionScore(a) - sessionScore(b)));
}

function renderSessionsTable(sessions, force) {
  lastSessions = Array.isArray(sessions) ? sessions : [];
  pruneExpanded(lastSessions);

  if (!force && selectionInSessions()) {
    sessionsDirty = true;
    return;
  }
  sessionsDirty = false;

  if (lastSessions.length === 0) {
    sessionsCount.textContent = "";
    sessionsBody.innerHTML =
      '<tr><td colspan="6" class="empty-msg">No sessions detected.</td></tr>';
    return;
  }

  const sorted = sortedSessions(lastSessions);

  sessionsCount.textContent = `${sorted.length} session${sorted.length !== 1 ? "s" : ""}`;

  const html = sorted
    .map((sess) => {
      try {
        return sessionRowsHtml(sess);
      } catch {
        return `<tr class="row-dim"><td colspan="6" class="empty-msg">Session data unreadable.</td></tr>`;
      }
    })
    .join("");
  setHtmlKeepFocus(sessionsBody, html, "data-key");
}

function riskScoreClass(score) {
  if (score >= 80) return "score-high";
  if (score >= 50) return "score-warn";
  if (score >= 20) return "score-mid";
  return "score-low";
}

const GATE_IDS = {
  build: {
    tl: "tl-build",
    txt: "tl-build-text",
    slots: "tl-build-slots",
    badges: "gate-build-badges",
    list: "gate-build-slots",
  },
  test: {
    tl: "tl-test",
    txt: "tl-test-text",
    slots: "tl-test-slots",
    badges: "gate-test-badges",
    list: "gate-test-slots",
  },
  push: {
    tl: "tl-push",
    txt: "tl-push-text",
    slots: "tl-push-slots",
    badges: "gate-push-badges",
    list: "gate-push-slots",
  },
  light: {
    tl: "tl-light",
    txt: "tl-light-text",
    slots: "tl-light-slots",
    badges: "gate-light-badges",
    list: "gate-light-slots",
  },
};

const gateEls = {};
for (const [name, ids] of Object.entries(GATE_IDS)) {
  gateEls[name] = {
    tl: document.getElementById(ids.tl),
    txt: document.getElementById(ids.txt),
    slots: document.getElementById(ids.slots),
    badges: document.getElementById(ids.badges),
    list: document.getElementById(ids.list),
  };
}

let gateAbsent = false;

const EVENTS_ONLY_CODE = "events-only";
const EVENTS_ONLY_TEXT = "events only";
const STALE_LIGHT = "traffic-light stale";

function setEl(el, props) {
  if (el) Object.assign(el, props);
}

function renderGateMissing(els) {
  setEl(els.tl, { className: STALE_LIGHT });
  setEl(els.txt, { textContent: "—" });
}

function renderGateEventsOnly(els, gate) {
  setEl(els.tl, { className: STALE_LIGHT });
  setEl(els.txt, { textContent: EVENTS_ONLY_TEXT });
  setEl(els.slots, { textContent: "", title: g(gate.reason, "") });
  setEl(els.badges, { innerHTML: "" });
  setEl(els.list, { innerHTML: "" });
}

function gateFlags(gate) {
  return { stale: g(gate.stale, false), unhealthy: g(gate.healthy, true) === false };
}

function gateLight(gate) {
  const { stale, unhealthy } = gateFlags(gate);
  if (stale) return { cls: "stale", label: "stale" };
  if (unhealthy) return { cls: "stale", label: "unhealthy" };
  if (g(gate.in_use, 0) > 0) return { cls: "busy", label: "Busy" };
  return { cls: "idle", label: "Idle" };
}

function gateIsUnknown(gate) {
  return g(gate.reason_code, "") === "unknown";
}

function gateSlotsText(gate) {
  const eff = g(gate.effective_slots, gate.slots);
  const ceil = g(gate.ceiling, gate.slots);
  const txt = `${g(gate.in_use, 0)} / ${gateIsUnknown(gate) ? "—" : eff} in use · ceil ${ceil}`;
  return g(gate.widen, false) ? txt + " · parallel" : txt;
}

function clampBadgeHtml(gate, name) {
  const reason = g(gate.reason, "");
  if (!reason || name === "light") return "";
  const label = g(gate.reason_code, "") === "live" ? "stream live — 1 slot" : "serialized";
  return `<span class="badge-dim" title="${escHtml(reason)}">${label}</span>`;
}

function gateBadgesHtml(gate, name) {
  const { stale, unhealthy } = gateFlags(gate);
  let html = "";
  if (stale) html += `<span class="badge-dim">stale</span>`;
  if (unhealthy) html += `<span class="badge-bad">unhealthy</span>`;
  if (g(gate.widen, false))
    return html + `<span class="badge-ok">off-air ×${escHtml(g(gate.ceiling, gate.slots))}</span>`;
  return html + clampBadgeHtml(gate, name);
}

function slotItemHtml(s) {
  if (g(s.busy, false)) {
    return `<div class="slot-item">
              <span class="slot-n">#${escHtml(g(s.n, "?"))}</span>
              <span class="slot-label" title="${escHtml(g(s.cwd, ""))}">${escHtml(g(s.label, "(no label)"))}</span>
              <span class="slot-held">${escHtml(fmtSeconds(g(s.held_seconds, null)))}</span>
            </div>`;
  }
  return `<div class="slot-item">
              <span class="slot-n">#${escHtml(g(s.n, "?"))}</span>
              <span class="slot-free">free</span>
            </div>`;
}

function slotListHtml(gate) {
  const slotArr = Array.isArray(gate.slot) ? gate.slot : [];
  return slotArr.map(slotItemHtml).join("");
}

function renderGateLive(els, name, gate) {
  const light = gateLight(gate);
  setEl(els.tl, { className: "traffic-light " + light.cls });
  setEl(els.txt, { textContent: light.label });
  setEl(els.slots, {
    textContent: gateSlotsText(gate),
    title: gateIsUnknown(gate) ? g(gate.reason, "") : "",
  });
  setEl(els.badges, { innerHTML: gateBadgesHtml(gate, name) });
  setEl(els.list, { innerHTML: slotListHtml(gate) });
}

function renderGate(els, name, gate) {
  if (!gate) renderGateMissing(els);
  else if (g(gate.reason_code, "") === EVENTS_ONLY_CODE) renderGateEventsOnly(els, gate);
  else renderGateLive(els, name, gate);
}

function renderGates(gates) {
  if (!Array.isArray(gates)) return;
  if (gateAbsent) return;

  const byName = {};
  for (const gate of gates) {
    const n = g(gate.name, "");
    if (n) byName[n] = gate;
  }
  for (const [name, els] of Object.entries(gateEls)) renderGate(els, name, byName[name]);
}

function renderGateNote(snap) {
  const absent = !!snap && snap.gate_present === false;
  showGateNote(snap, absent);
  if (!absent) return;
  for (const els of Object.values(gateEls)) renderNoGate(els);
}

function showGateNote(snap, absent) {
  const el = document.getElementById("gate-note");
  if (!el) return;
  el.hidden = !absent;
  el.textContent = absent ? String(snap.gate_note || NO_GATE_NOTE) : "";
}

function renderNoGate(els) {
  if (els.tl) els.tl.className = STALE_LIGHT;
  if (els.txt) els.txt.textContent = "no gate";
  if (els.slots) els.slots.textContent = "";
  if (els.badges) els.badges.innerHTML = "";
  if (els.list) els.list.innerHTML = "";
}

const offlineState = document.getElementById("offline-state");
const offlineMessage = document.getElementById("offline-message");
const offlineWhere = document.getElementById("offline-where");
if (offlineWhere)
  offlineWhere.textContent = API_BASE ? API_BASE.replace("http://", "") : location.host;

function setOffline(off) {
  if (offlineState) offlineState.hidden = !off;
  if (off && offlineMessage) offlineMessage.textContent = OFFLINE_TEXT;
  if (off) statusLabel.textContent = "offline";
}

const refusedState = document.getElementById("refused-state");

function setRefused(on) {
  if (refusedState) refusedState.hidden = !on;
  if (on) statusLabel.textContent = "refused";
}

function isRefusal(result) {
  return (
    result.status === "fulfilled" && (result.value.status === 401 || result.value.status === 403)
  );
}

async function healthReply() {
  try {
    return await apiFetch("/api/health");
  } catch {
    return null;
  }
}

async function healthBody(reply) {
  try {
    return await reply.json();
  } catch {
    return null;
  }
}

function isRefusedStatus(reply) {
  return reply.status === 401 || reply.status === 403;
}

function healthField(body, key) {
  return body && typeof body[key] === "string" ? body[key] : "";
}

async function daemonStateOf(reply) {
  if (!reply) return { state: "not-running", text: "not running", body: null };
  if (isRefusedStatus(reply)) {
    return { state: "refused", text: "refused: the daemon refused the plugin token", body: null };
  }
  if (!reply.ok) return { state: "error", text: `error: HTTP ${reply.status}`, body: null };
  const body = await healthBody(reply);
  if (!body) return { state: "error", text: "error: unreadable health reply", body: null };
  return bodyState(body);
}

function isDegraded(status, reason) {
  if (status === "degraded") return true;
  return reason !== "" && (status === "" || status === "ok");
}

function bodyState(body) {
  const status = healthField(body, "status");
  const reason = healthField(body, "reason");
  if (status === "wedged") return { state: "wedged", text: "daemon wedged", body };
  if (status === "starting") return { state: "ok", text: "daemon starting", body };
  if (isDegraded(status, reason)) {
    return { state: "degraded", text: reason === "" ? "degraded" : `degraded: ${reason}`, body };
  }
  return { state: "ok", text: `daemon ${status || "ok"}`, body };
}

function renderFooter(snap) {
  const ga = g(snap.generated_at, null);
  if (ga) {
    try {
      generatedAt.textContent = "updated " + new Date(ga).toLocaleTimeString();
    } catch {
      generatedAt.textContent = ga;
    }
  }
}

function healthSuffix(h) {
  let txt = "";
  const uptime = g(h.uptime_seconds, null);
  if (uptime !== null) txt += ` · up ${fmtSeconds(uptime)}`;
  const selfRss = g(h.self_rss_mb, null);
  if (selfRss !== null) txt += ` · self ${fmtMb(selfRss)}`;
  const selfCpu = g(h.self_cpu_pct, null);
  if (selfCpu !== null && selfCpu > 0.1) txt += ` ${fmtPct(selfCpu)} CPU`;
  const version = g(h.version, "");
  if (version) txt += ` · v${version}`;
  const hostOs = g(h.os, "");
  if (hostOs) txt += ` · ${hostOs}`;
  return txt;
}

async function fetchAndRenderHealth() {
  try {
    const d = await daemonStateOf(await healthReply());
    const h = d.body;
    if (!h) {
      daemonHealth.textContent = d.text;
      daemonHealth.className = "footer-health health-" + d.state;
      return;
    }
    const status = d.state === "ok" ? healthField(h, "status") || "ok" : d.state;
    daemonHealth.textContent = d.text + healthSuffix(h);
    daemonHealth.className = "footer-health health-" + status;

    const enforce = g(h.enforce_on, false);
    if (enforce) {
      enforceBadge.textContent = "ENFORCE ON";
      enforceBadge.className = "enforce-badge";
      enforceBadge.hidden = false;
    } else {
      enforceBadge.hidden = true;
    }
  } catch {}
}

const SNAPSHOT_RENDERS = [
  [renderSessionsTable, (snap) => snap.sessions],
  [renderAlerts, (snap) => snap.alerts],
  [renderHost, (snap) => snap.host],
  [renderPressure, (snap) => snap.host],
  [renderGPU, (snap) => snap.host?.gpu],
  [renderVM, (snap) => snap.host],
  [renderGates, (snap) => snap.gates],
  [renderGateNote, (snap) => snap],
  [renderFooter, (snap) => snap],
];

function applySnapshot(snap) {
  if (!snap) return;
  lastHost = snap.host && typeof snap.host === "object" ? snap.host : null;
  gateAbsent = snap.gate_present === false;
  for (const [render, pick] of SNAPSHOT_RENDERS) {
    try {
      render(pick(snap));
    } catch {}
  }
}

function connectSSE() {
  let es;
  try {
    es = new EventSource(streamUrl(apiUrl("/api/stream")));
  } catch {
    schedulePolling();
    return;
  }

  es.onopen = () => {
    setOffline(false);
    sseActive = true;
    sseReconnectMs = SSE_RECONNECT_BASE_MS;
    statusLabel.textContent = "live";
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  };

  es.addEventListener("snapshot", (ev) => {
    try {
      const snap = JSON.parse(ev.data);
      setOffline(false);
      setRefused(false);
      applySnapshot(snap);
    } catch {}
  });

  es.addEventListener("hello", () => {
    setOffline(false);
    sseActive = true;
    sseReconnectMs = SSE_RECONNECT_BASE_MS;
    statusLabel.textContent = "live";
  });

  es.onerror = () => {
    sseActive = false;
    statusLabel.textContent = offlineState && !offlineState.hidden ? "offline" : "reconnecting…";
    es.close();
    schedulePolling();
    const delay = Math.min(sseReconnectMs, SSE_RECONNECT_MAX_MS);
    sseReconnectMs = Math.min(delay * 2, SSE_RECONNECT_MAX_MS);
    setTimeout(connectSSE, delay);
  };
}

async function settledJson(result, fallback) {
  if (result.status !== "fulfilled" || !result.value.ok) return fallback;
  return result.value.json();
}

async function healthGatePresent(result) {
  try {
    const h = await settledJson(result, null);
    return h && typeof h.gate_present === "boolean" ? h.gate_present : undefined;
  } catch {
    return undefined;
  }
}

async function pollOnce() {
  try {
    const results = await Promise.allSettled([
      apiFetch("/api/vitals"),
      apiFetch("/api/sessions"),
      apiFetch("/api/gate"),
      apiFetch("/api/health"),
    ]);
    const [hostRes, sessRes, gateRes, healthRes] = results;

    if (results.every((r) => r.status === "rejected")) {
      setOffline(true);
      return;
    }
    setOffline(false);

    if (results.some(isRefusal)) {
      setRefused(true);
      return;
    }
    setRefused(false);

    const snap = { host: null, sessions: [], gates: [], alerts: [] };
    snap.host = await settledJson(hostRes, snap.host);
    snap.sessions = await settledJson(sessRes, snap.sessions);
    snap.gates = await settledJson(gateRes, snap.gates);
    const gatePresent = await healthGatePresent(healthRes);
    if (gatePresent !== undefined) snap.gate_present = gatePresent;

    snap.generated_at = new Date().toISOString();
    applySnapshot(snap);
    statusLabel.textContent = sseActive ? "live" : "polling";
  } catch {}
}

function schedulePolling() {
  if (pollTimer) return;
  pollTimer = setInterval(pollOnce, POLL_FALLBACK_MS);
}

async function fetchAndRenderAnalytics() {
  try {
    const res = await apiFetch("/api/analytics");
    if (!res.ok) return;
    const rows = await res.json();
    if (Array.isArray(rows)) updateSparklines(rows);
  } catch {}
}

pollOnce();
connectSSE();

fetchAndRenderAnalytics();
fetchAndRenderHealth();
setInterval(fetchAndRenderAnalytics, ANALYTICS_POLL_MS);
setInterval(fetchAndRenderHealth, ANALYTICS_POLL_MS);

const WIDE_DETAIL = "(min-width: 1200px)";
const shellApp = document.getElementById("app");

function currentTheme() {
  return document.documentElement.getAttribute("data-theme");
}

function initTheme() {
  const root = document.documentElement;
  const btn = document.getElementById("theme-toggle");
  applyTheme(THEMES.includes(currentTheme()) ? currentTheme() : "dark", root, btn);
  if (btn) {
    btn.addEventListener("click", () => {
      const next = nextTheme(currentTheme());
      saveTheme(themeStorage, next);
      applyTheme(next, root, btn);
    });
  }
}

function setDrawer(open) {
  if (!shellApp) return;
  if (open) shellApp.setAttribute("data-drawer", "open");
  else shellApp.removeAttribute("data-drawer");
  const toggle = document.getElementById("drawer-toggle");
  if (toggle) toggle.setAttribute("aria-expanded", String(open));
}

function setDetail(open) {
  if (!shellApp) return;
  if (open) shellApp.setAttribute("data-detail", "open");
  else shellApp.removeAttribute("data-detail");
  const toggle = document.getElementById("detail-toggle");
  if (!toggle) return;
  const label = open ? "Hide build gates" : "Show build gates";
  toggle.setAttribute("aria-pressed", String(open));
  toggle.setAttribute("aria-label", label);
  toggle.title = label;
}

function detailIsOpen() {
  return !!shellApp && shellApp.getAttribute("data-detail") === "open";
}

function initDrawerAndSections() {
  if (!shellApp) return;
  const toggle = document.getElementById("drawer-toggle");
  if (toggle)
    toggle.addEventListener("click", () =>
      setDrawer(shellApp.getAttribute("data-drawer") !== "open"),
    );
  shellApp.addEventListener("click", (e) => {
    if (e.target === shellApp) setDrawer(false);
  });
  document.querySelectorAll(".ss-section-header").forEach((h) => {
    h.addEventListener("click", () =>
      h.setAttribute(
        "aria-expanded",
        h.getAttribute("aria-expanded") === "false" ? "true" : "false",
      ),
    );
  });
}

function initDetail() {
  const toggle = document.getElementById("detail-toggle");
  const close = document.getElementById("detail-close");
  if (toggle) toggle.addEventListener("click", () => setDetail(!detailIsOpen()));
  if (close) close.addEventListener("click", () => setDetail(false));
  setDetail(window.matchMedia(WIDE_DETAIL).matches);
}

function jumpToPanel(id) {
  const el = document.getElementById(id);
  if (!el) return;
  if (el.closest(".ss-detail") && !detailIsOpen()) setDetail(true);
  setDrawer(false);
  document.querySelectorAll(".ss-channel[data-jump-id]").forEach((c) => {
    if (c.getAttribute("data-jump-id") === id) c.setAttribute("aria-current", "page");
    else c.removeAttribute("aria-current");
  });
  try {
    el.scrollIntoView({ block: "nearest", behavior: scrollBehavior() });
    if (!el.hasAttribute("tabindex")) el.setAttribute("tabindex", "-1");
    el.focus({ preventScroll: true });
  } catch {}
}

function jumpToSession(key) {
  expandedSessions.add(key);
  renderSessionsTable(lastSessions, true);
  const row = document.getElementById(domId("sr-", key));
  if (!row) return;
  try {
    const eb = row.querySelector("button.expand-btn");
    if (eb) eb.focus({ preventScroll: true });
    row.scrollIntoView({ block: "nearest", behavior: scrollBehavior() });
  } catch {}
}

function initChannels() {
  document.querySelectorAll(".ss-channel[data-jump-id]").forEach((c) => {
    c.addEventListener("click", (e) => {
      e.preventDefault();
      jumpToPanel(c.getAttribute("data-jump-id"));
    });
  });
}

const quick = {
  box: document.getElementById("quick"),
  input: document.getElementById("quick-input"),
  list: document.getElementById("quick-list"),
  opener: null,
  items: [],
};

function quickEntries() {
  const entries = [];
  document.querySelectorAll(".ss-channel[data-jump-id]").forEach((c) => {
    const name = c.querySelector(".ss-channel-name");
    entries.push({
      label: "# " + (name ? name.textContent.trim() : ""),
      run: () => jumpToPanel(c.getAttribute("data-jump-id")),
    });
  });
  for (const sess of Array.isArray(lastSessions) ? lastSessions : []) {
    if (!sess || typeof sess !== "object") continue;
    const key = String(g(sess.session_id, ""));
    if (key === "") continue;
    const slug = String(g(sess.project_slug, ""));
    const cwd = String(g(sess.cwd, ""));
    const band = String(g(sess.risk?.band, "ok"));
    entries.push({
      label: (slug || shortCwd(cwd) || key) + " · " + band,
      hint: cwd,
      run: () => jumpToSession(key),
    });
  }
  return entries;
}

function quickSelect(idx) {
  quick.items.forEach((it, i) => {
    it.btn.setAttribute("aria-selected", String(i === idx));
  });
  const cur = quick.items[idx];
  if (cur) cur.btn.scrollIntoView({ block: "nearest" });
}

function quickVisible() {
  return quick.items.filter((it) => !it.btn.hidden);
}

function quickFilter() {
  const q = quick.input.value.trim().toLowerCase();
  quick.items.forEach((it) => {
    it.btn.hidden = q !== "" && !(it.label + " " + it.hint).toLowerCase().includes(q);
  });
  const first = quickVisible()[0];
  quickSelect(first ? quick.items.indexOf(first) : -1);
}

function quickBuild() {
  quick.list.textContent = "";
  quick.items = quickEntries().map((e) => {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "ss-menu-item";
    btn.setAttribute("role", "option");
    btn.setAttribute("aria-selected", "false");
    const text = document.createElement("span");
    text.textContent = e.label;
    btn.appendChild(text);
    if (e.hint) btn.title = e.hint;
    btn.addEventListener("click", () => quickRun(e));
    quick.list.appendChild(btn);
    return { btn, label: e.label, hint: e.hint || "", run: e.run };
  });
  if (quick.items.length === 0) {
    const none = document.createElement("p");
    none.className = "empty-msg";
    none.textContent = "Nothing to jump to.";
    quick.list.appendChild(none);
  }
}

function quickOpen() {
  if (!quick.box || !quick.input || !quick.list) return;
  quick.opener = document.activeElement;
  quickBuild();
  quick.input.value = "";
  quick.box.hidden = false;
  quickFilter();
  quick.input.focus();
}

function quickClose() {
  if (!quick.box || quick.box.hidden) return;
  quick.box.hidden = true;
  if (quick.opener && typeof quick.opener.focus === "function") quick.opener.focus();
  quick.opener = null;
}

function quickIsOpen() {
  return !!quick.box && !quick.box.hidden;
}

function quickRun(entry) {
  const opener = quick.opener;
  quick.box.hidden = true;
  quick.opener = null;
  entry.run();
  if (opener && document.activeElement === document.body && typeof opener.focus === "function")
    opener.focus();
}

function quickMove(step) {
  const vis = quickVisible();
  if (vis.length === 0) return;
  const cur = vis.findIndex((it) => it.btn.getAttribute("aria-selected") === "true");
  const next = vis[(cur + step + vis.length) % vis.length];
  quickSelect(quick.items.indexOf(next));
}

function quickTab(e) {
  const nodes = [quick.input, ...quickVisible().map((it) => it.btn)];
  const at = nodes.indexOf(document.activeElement);
  const next = nodes[(at + (e.shiftKey ? -1 : 1) + nodes.length) % nodes.length];
  e.preventDefault();
  next.focus();
}

function quickKey(e) {
  if (e.key === "Escape") {
    e.preventDefault();
    quickClose();
    return;
  }
  if (e.key === "ArrowDown") {
    e.preventDefault();
    quickMove(1);
    return;
  }
  if (e.key === "ArrowUp") {
    e.preventDefault();
    quickMove(-1);
    return;
  }
  if (e.key === "Tab") {
    quickTab(e);
    return;
  }
  if (e.key !== "Enter") return;
  e.preventDefault();
  const sel = quickVisible().find((it) => it.btn.getAttribute("aria-selected") === "true");
  if (sel) quickRun(sel);
}

function initQuickSwitcher() {
  if (!quick.box || !quick.input || !quick.list) return;
  const open = document.getElementById("search-open");
  if (open) open.addEventListener("click", quickOpen);
  quick.input.addEventListener("input", quickFilter);
  quick.box.addEventListener("keydown", quickKey);
  quick.box.addEventListener("click", (e) => {
    if (e.target === quick.box) quickClose();
  });
  document.addEventListener("keydown", (e) => {
    const isK = (e.metaKey || e.ctrlKey) && !e.altKey && String(e.key).toLowerCase() === "k";
    if (isK) {
      e.preventDefault();
      if (quickIsOpen()) quickClose();
      else quickOpen();
      return;
    }
    if (e.key === "Escape" && !quickIsOpen()) {
      if (shellApp && shellApp.getAttribute("data-drawer") === "open") setDrawer(false);
    }
  });
}

function initLinks() {
  const trafficHref = trafficHrefFor(location.pathname);
  for (const id of ["rail-traffic", "ext-traffic"]) {
    const el = document.getElementById(id);
    if (el) el.setAttribute("href", trafficHref);
  }
  if (!API_BASE) return;
  document.querySelectorAll("a[data-api]").forEach((a) => {
    a.setAttribute("href", apiUrl(a.getAttribute("data-api") || ""));
  });
}

for (const step of [
  initLinks,
  initTheme,
  initDrawerAndSections,
  initDetail,
  initChannels,
  initQuickSwitcher,
]) {
  try {
    step();
  } catch {}
}
