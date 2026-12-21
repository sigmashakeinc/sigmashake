const API_BASE = location.pathname.startsWith("/plugins/") ? "http://127.0.0.1:7912" : "";

function apiUrl(path) {
  return API_BASE + path;
}

const DAEMON_WHERE = API_BASE ? API_BASE.replace("http://", "") : location.host;
{
  const where = document.getElementById("daemon-where");
  if (where) where.textContent = DAEMON_WHERE;
}

for (const id of ["rail-vitals", "vitals-link"]) {
  const vitals = document.getElementById(id);
  if (vitals && API_BASE) {
    vitals.setAttribute("href", "/plugins/vitals/");
    vitals.removeAttribute("target");
    vitals.removeAttribute("rel");
  }
}

const THEMES = ["dark", "light", "contrast"];
const THEME_KEY = "traffic:ui:theme";
const VIEW_KEY = "traffic:ui:view";

function savedTheme() {
  try {
    const t = localStorage.getItem(THEME_KEY);
    return THEMES.includes(t) ? t : null;
  } catch {
    return null;
  }
}

function currentTheme() {
  const t = document.documentElement.getAttribute("data-theme");
  return THEMES.includes(t) ? t : (savedTheme() ?? "dark");
}

function nextTheme(theme) {
  const at = THEMES.indexOf(theme);
  return THEMES[(at + 1) % THEMES.length];
}

function applyTheme(theme) {
  document.documentElement.setAttribute("data-theme", theme);
  const btn = document.getElementById("theme-toggle");
  if (!btn) return;
  const label = `Switch theme: ${theme}`;
  btn.setAttribute("aria-label", label);
  btn.title = label;
}

function cycleTheme() {
  const next = nextTheme(currentTheme());
  try {
    localStorage.setItem(THEME_KEY, next);
  } catch {}
  applyTheme(next);
}

function initTheme() {
  applyTheme(savedTheme() ?? "dark");
  const themeBtn = document.getElementById("theme-toggle");
  if (themeBtn) themeBtn.addEventListener("click", cycleTheme);
}

function setDrawer(open) {
  const app = document.getElementById("app");
  if (!app) return;
  if (open) app.setAttribute("data-drawer", "open");
  else app.removeAttribute("data-drawer");
  const toggle = document.getElementById("drawer-toggle");
  if (toggle) toggle.setAttribute("aria-expanded", String(open));
}

function toggleDrawer() {
  const app = document.getElementById("app");
  setDrawer(app.getAttribute("data-drawer") !== "open");
}

function initDrawer() {
  const app = document.getElementById("app");
  const drawerBtn = document.getElementById("drawer-toggle");
  if (drawerBtn && app) drawerBtn.addEventListener("click", toggleDrawer);
  if (app) {
    app.addEventListener("click", (e) => {
      if (e.target === app) setDrawer(false);
    });
  }
}

function toggleSection(header) {
  const collapsed = header.getAttribute("aria-expanded") === "false";
  header.setAttribute("aria-expanded", collapsed ? "true" : "false");
}

function initSectionToggles() {
  document.querySelectorAll(".ss-section-header").forEach((h) => {
    h.addEventListener("click", () => toggleSection(h));
  });
}

function initApiLinks() {
  document.querySelectorAll("a[data-api]").forEach((a) => {
    a.setAttribute("href", apiUrl(a.getAttribute("data-api")));
  });
}

function clearCurrent() {
  document.querySelectorAll(".ss-channel[aria-current]").forEach((c) => {
    c.removeAttribute("aria-current");
  });
}

function applyView(view) {
  const isSessions = view === "sessions";
  const isBench = view === "bench";
  const gatesMain = document.getElementById("gates-main");
  const sessionsMain = document.getElementById("sessions-main");
  const benchMain = document.getElementById("bench-main");
  const toolbarTitle = document.getElementById("toolbar-title");
  const sessionsNavItem = document.getElementById("sessions-nav-item");
  const benchNavItem = document.getElementById("bench-nav-item");
  if (gatesMain) gatesMain.hidden = isSessions || isBench;
  if (sessionsMain) sessionsMain.hidden = !isSessions;
  if (benchMain) benchMain.hidden = !isBench;
  if (toolbarTitle) {
    toolbarTitle.textContent = isSessions ? "Sessions" : isBench ? "Gate benchmark" : "Build Gate";
  }
  clearCurrent();
  if (isSessions && sessionsNavItem) sessionsNavItem.setAttribute("aria-current", "page");
  if (isBench && benchNavItem) benchNavItem.setAttribute("aria-current", "page");
  if (isBench) setTimeout(fetchAndRenderBench, 0);
  try {
    localStorage.setItem(VIEW_KEY, view);
  } catch {}
}

function savedView() {
  try {
    const v = localStorage.getItem(VIEW_KEY);
    return v === "sessions" || v === "bench" ? v : "gates";
  } catch {
    return "gates";
  }
}

function initViewSwitch() {
  applyView(savedView());
  const sessionsNavItem = document.getElementById("sessions-nav-item");
  const benchNavItem = document.getElementById("bench-nav-item");
  if (sessionsNavItem) {
    sessionsNavItem.addEventListener("click", (e) => {
      e.preventDefault();
      applyView("sessions");
      setDrawer(false);
    });
  }
  if (benchNavItem) {
    benchNavItem.addEventListener("click", (e) => {
      e.preventDefault();
      applyView("bench");
      setDrawer(false);
    });
  }
}

function highlightPanel(target) {
  const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  target.scrollIntoView({ behavior: reducedMotion ? "auto" : "smooth", block: "nearest" });
  target.classList.add("panel-highlight");
  setTimeout(() => target.classList.remove("panel-highlight"), 1200);
}

function jumpToPanel(item) {
  const targetId = item.getAttribute("data-nav-target");
  const target = targetId && document.getElementById(targetId);

  applyView("gates");
  item.setAttribute("aria-current", "page");
  if (target) highlightPanel(target);
  setDrawer(false);
}

function initNavJump() {
  document.querySelectorAll(".ss-channel[data-nav-target]").forEach((item) => {
    item.addEventListener("click", (e) => {
      e.preventDefault();
      jumpToPanel(item);
    });
  });
}

function initShell() {
  initTheme();
  initDrawer();
  initSectionToggles();
  initApiLinks();
  initViewSwitch();
  initNavJump();
}

initShell();

function setStatusPill(text, status) {
  const pill = document.getElementById("status-label");
  const lbl = document.getElementById("status-label-text");
  if (lbl) lbl.textContent = text;
  if (pill) pill.setAttribute("data-status", status || "connecting");
}

let daemonReachable = null;

const TRAFFIC_DOWN_TEXT = "Traffic is not running. Run ssg devkit install to install and start it.";

function renderPresenceDot(ok) {
  const dot = document.getElementById("daemon-presence");
  if (!dot) return;
  dot.className = `ss-presence ${ok ? "ss-presence--online" : "ss-presence--offline"}`;
  dot.setAttribute(
    "aria-label",
    `Daemon status: ${ok ? "online" : ok === false ? "offline" : "connecting"}`,
  );
}

function setReachable(ok) {
  if (daemonReachable === ok) return;
  daemonReachable = ok;

  const offline = document.getElementById("offline-state");
  if (offline) offline.hidden = ok !== false;
  const where = document.getElementById("offline-where");
  if (where) where.textContent = DAEMON_WHERE;
  const downText = document.getElementById("traffic-down-text");
  if (downText) downText.textContent = ok === false ? TRAFFIC_DOWN_TEXT : "";

  renderPresenceDot(ok);

  if (ok === false) {
    setStatusPill("offline", "offline");
    markLightsUnknown("daemon not reachable");
  }
}

function markLightsUnknown(note) {
  [
    ["traffic-light", "light-text", "slots-text"],
    ["test-traffic-light", "test-light-text", "test-slots-text"],
    ["push-traffic-light", "push-light-text", "push-slots-text"],
  ].forEach(([tl, lt, st]) => {
    const tlEl = document.getElementById(tl);
    const ltEl = document.getElementById(lt);
    const stEl = document.getElementById(st);
    if (tlEl) tlEl.className = "traffic-light stale";
    if (ltEl) ltEl.textContent = "Unknown";
    if (stEl) stEl.textContent = note;
  });
  for (const gate of GATES) gateSnapshots[gate.id] = null;
  renderGatePanels();
}

const POLL_FALLBACK_MS = 3000;

const trafficLight = document.getElementById("traffic-light");
const lightText = document.getElementById("light-text");
const slotsText = document.getElementById("slots-text");
const holdersList = document.getElementById("holders-list");
const queueList = document.getElementById("queue-list");
const historyBody = document.getElementById("history-body");
const generatedAt = document.getElementById("generated-at");

const testTrafficLight = document.getElementById("test-traffic-light");
const testLightText = document.getElementById("test-light-text");
const testSlotsText = document.getElementById("test-slots-text");
const cloudStats = document.getElementById("cloud-stats");
const offloadBody = document.getElementById("offload-body");
const OFFLOAD_COLS = 8;
const sjfList = document.getElementById("sjf-list");
const holdList = document.getElementById("hold-list");

const pushTrafficLight = document.getElementById("push-traffic-light");
const pushLightText = document.getElementById("push-light-text");
const pushSlotsText = document.getElementById("push-slots-text");

const servicesPanel = document.getElementById("services-panel");
const servicesMeta = document.getElementById("services-meta");
const servicesNote = document.getElementById("services-note");
const servicesBuildHost = document.getElementById("services-build-host");
const servicesBuildBody = document.getElementById("services-build-body");
const servicesTestHost = document.getElementById("services-test-host");
const servicesTestBody = document.getElementById("services-test-body");
const servicesPushBody = document.getElementById("services-push-body");

const ainScore = document.getElementById("ain-score");
const ainTierBadge = document.getElementById("ain-tier-badge");
const ainLatency = document.getElementById("ain-latency");
const ainRecommendation = document.getElementById("ain-recommendation");
const ainCounts = document.getElementById("ain-counts");
const ainSignalsList = document.getElementById("ai-signals-list");

let pollTimer = null;
let sseActive = false;
let gateAbsent = false;

function fmtSeconds(sec) {
  if (sec === null || sec === undefined) return "—";
  if (sec < 60) return `${sec}s`;
  if (sec < 3600) return `${Math.floor(sec / 60)}m ${sec % 60}s`;
  return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`;
}

function fmtTime(ts) {
  if (!ts) return "—";
  try {
    const d = new Date(ts);
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  } catch {
    return escHtml(ts);
  }
}

function badge(text, cls) {
  return `<span class="ss-badge badge-${cls}">${escHtml(text)}</span>`;
}

function venueLabel(v) {
  if (v === "mac") return "macOS";
  return v || "—";
}

function termShort(term) {
  return (term || "—").slice(0, 8);
}

function escHtml(s) {
  return String(s)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function shortCwd(cwd) {
  if (!cwd) return "";
  const parts = cwd.replace(/\\/g, "/").split("/").filter(Boolean);
  if (parts.length <= 2) return cwd;
  return `…/${parts.slice(-2).join("/")}`;
}

function renderTrafficLight(tlEl, ltEl, stEl, state) {
  if (renderUnobservedLight(tlEl, ltEl, stEl, state)) return;
  const busy = state.inUse > 0;
  tlEl.className = `traffic-light ${busy ? "busy" : "idle"}`;
  ltEl.textContent = busy ? "Busy" : "Idle";

  const effSlots = state.effectiveSlots === undefined ? state.slots : (state.effectiveSlots ?? "—");
  const ceil = state.ceiling != null ? state.ceiling : state.slots;
  const badges =
    widenBadgeHtml(state, ceil) +
    reasonCodeBadgeHtml(state) +
    liveBadgeHtml(state) +
    tierBadgeHtml(state) +
    lightBadgeHtml(state);
  stEl.innerHTML = `${state.inUse} / ${effSlots} in use · ceil ${ceil}${badges}`;
}

function renderUnobservedLight(tlEl, ltEl, stEl, state) {
  if (gateAbsent) {
    tlEl.className = "traffic-light stale";
    ltEl.textContent = "No gate";
    stEl.textContent = "not installed on this host";
    return true;
  }
  if (state.degraded !== true) return false;
  tlEl.className = "traffic-light stale";
  ltEl.textContent = "Stale";
  stEl.textContent = state.reason ? `gate not observed: ${state.reason}` : "gate not observed";
  return true;
}

function widenBadgeHtml(state, ceil) {
  if (state.widen === true) {
    const par = typeof state.effectiveSlots === "number" ? state.effectiveSlots : ceil;
    return ` ${badge(`parallel ×${par} off-air`, "green")}`;
  }
  if (state.widen !== false) return "";
  if (state.effectiveSlots == null) {
    return ' <span class="ss-badge badge-neutral" title="No fresh widen verdict on this host, so the effective slot count is unknown.">verdict unknown</span>';
  }
  if (state.effectiveSlots !== 1) return "";
  return ` <span class="ss-badge badge-neutral" title="Serialized to 1 slot to prevent CPU+GPU power co-spikes (PSU safety). Widening is intentionally disabled.">power-safe · 1 slot</span>`;
}

function reasonCodeBadgeHtml(state) {
  const reasonCode = state.reason_code != null ? state.reason_code : "";
  if (!reasonCode) return "";
  return ` ${badge(reasonCode, reasonCode === "ok" ? "green" : "neutral")}`;
}

function tierBadgeHtml(state) {
  if (!state.tierWhy) return "";
  return ` <span class="ss-badge badge-neutral" title="${escHtml(state.tierWhy)}">memory tier</span>`;
}

function lightBadgeHtml(state) {
  if (typeof state.lightCeiling !== "number") return "";
  const used = typeof state.lightInUse === "number" ? state.lightInUse : "—";
  return ` <span class="ss-badge badge-neutral" title="Light lane: short known commands run here next to the heavy lanes, up to ${state.lightCeiling} at once.">light ${used}/${state.lightCeiling}</span>`;
}

function liveBadgeHtml(state) {
  if (state.live === null) {
    return ' <span class="ss-badge badge-neutral" title="Live-stream state is unknown (pitstop unreachable).">live: unknown</span>';
  }
  if (state.live !== true) return "";
  const signal = state.liveSignal
    ? ` <span class="ss-badge badge-neutral">${escHtml(state.liveSignal)}</span>`
    : "";
  return ` ${badge("LIVE — 1 slot", "red")}${signal}`;
}

function fmtEstEta(w) {
  const parts = [];
  if (w.estSeconds != null && w.estSeconds >= 0)
    parts.push(`<span>est</span> ${fmtSeconds(w.estSeconds)}`);
  if (w.etaSeconds != null && w.etaSeconds >= 0)
    parts.push(`<span>ETA</span> ${fmtSeconds(w.etaSeconds)}`);
  return parts.length ? `<span class="card-meta">${parts.join(" &nbsp; ")}</span>` : "";
}

const GATES = [
  { id: "build", label: "Build gate", holderClass: "holder-card" },
  { id: "test", label: "Test gate", holderClass: "holder-card" },
  { id: "push", label: "Push gate", holderClass: "push-holder-card" },
];

const gateSnapshots = { build: null, test: null, push: null };

function jobText(item) {
  if (item && item.kind === "geng") return "geng";
  return (item && item.label) || "(no label)";
}

function realHolders(holders) {
  return (holders || []).filter((h) => h && (h.pid != null || h.label != null));
}

function holdersMarkup(holders, cardClass) {
  const real = realHolders(holders);
  if (real.length === 0) return '<p class="empty-msg">No active slot holders.</p>';
  return real
    .map(
      (h) => `
    <div class="${cardClass}">
      <span class="card-label" title="${escHtml(h.label || "")}">${escHtml(jobText(h))}</span>
      <span class="card-meta">
        <span>slot</span> ${h.n ?? "—"} &nbsp;
        <span>pid</span> ${h.pid ?? "?"} &nbsp;
        <span>held</span> ${fmtSeconds(h.heldSeconds)}
      </span>
      <span class="card-meta">
        <span>cwd</span> <abbr title="${escHtml(h.cwd || "")}">${escHtml(shortCwd(h.cwd || ""))}</abbr>
      </span>
    </div>
  `,
    )
    .join("");
}

function queueMarkup(queue) {
  if (!queue || queue.length === 0) return '<p class="empty-msg">Queue is empty.</p>';
  return queue
    .map(
      (w, i) => `
    <div class="waiter-card">
      <span class="card-label" title="${escHtml(w.label || "")}">#${i + 1} ${escHtml(jobText(w))}</span>
      <span class="card-meta">
        <span>pid</span> ${w.pid ?? "?"} &nbsp;
        <span>waiting</span> ${fmtSeconds(w.waitingSeconds)}
      </span>
      ${fmtEstEta(w)}
      <span class="card-meta">
        <span>cwd</span> <abbr title="${escHtml(w.cwd || "")}">${escHtml(shortCwd(w.cwd || ""))}</abbr>
      </span>
    </div>
  `,
    )
    .join("");
}

function gateGroupsMarkup(kind, snapshots) {
  return GATES.map((gate) => {
    const state = snapshots[gate.id];
    let count = "";
    let body = '<p class="empty-msg">Waiting for data.</p>';
    if (state) {
      if (kind === "holders") {
        count = String(realHolders(state.holders).length);
        body = holdersMarkup(state.holders, gate.holderClass);
      } else {
        count = String((state.queue || []).length);
        body = queueMarkup(state.queue);
      }
    }
    const countHtml = count ? ` <span class="gate-group-count">${count}</span>` : "";
    return `<section class="gate-group" data-gate="${gate.id}" aria-label="${gate.label}">
      <h3 class="gate-group-label">${gate.label}${countHtml}</h3>
      <div class="gate-group-body">${body}</div>
    </section>`;
  }).join("");
}

function setListMarkup(listEl, markup) {
  if (!listEl || listEl.dataset.markup === markup) return;
  listEl.dataset.markup = markup;
  listEl.innerHTML = markup;
}

function renderGatePanels() {
  setListMarkup(holdersList, gateGroupsMarkup("holders", gateSnapshots));
  setListMarkup(queueList, gateGroupsMarkup("queue", gateSnapshots));
}

function setGateSnapshot(gateId, state) {
  gateSnapshots[gateId] = state;
  renderGatePanels();
}

renderGatePanels();

function renderHost(host) {
  gateAbsent = !!host && host.gatePresent === false;
  const note = document.getElementById("host-note");
  if (note) note.hidden = !gateAbsent;
  if (gateAbsent) {
    const text = document.getElementById("host-note-text");
    if (text) {
      text.textContent =
        host.gateNote ||
        "This host has no build gate script. Nothing is serialized here, so there is no traffic to show.";
    }
  }
  const topic = document.getElementById("header-topic");
  if (topic) {
    topic.textContent = `Cross-session test and build traffic light${host?.platform ? ` · ${host.platform}` : ""}`;
  }
}

const ROAD_LAMP_COLORS = ["red", "yellow", "green"];
const ROAD_PHASE_WORD = {
  green: "GREEN",
  yellow: "YELLOW",
  red: "RED",
  "flashing-red": "FLASHING RED: STOP",
};
const ROAD_COLOR_WORD = {
  green: "green",
  yellow: "yellow",
  red: "red",
  "flashing-red": "flashing red",
};
const ROAD_PHASE_BADGE = {
  green: "badge-green",
  yellow: "badge-amber",
  red: "road-phase-red",
  "flashing-red": "road-phase-red",
};
const ROAD_ADVICE_TEXT = {
  go: "go",
  "prepare-to-stop": "prepare to stop",
  stop: "stop",
  "stop-then-go-in-turn": "stop, then go in turn",
  "turn-on-red-after-stop": "turn right on red after a stop",
};
const ROAD_ARROW = { through: "↑", "protected-left": "←", "right-on-red": "↱" };
const ROAD_MOVEMENT_TEXT = {
  through: "through",
  "protected-left": "protected left",
  "right-on-red": "right on red",
};
const ROAD_CROSSWALK = {
  walk: { icon: "\u{1F6B6}", text: "WALK (on air)", badge: "badge-green" },
  "dont-walk": { icon: "✋", text: "DON'T WALK", badge: "road-phase-red" },
  unknown: { icon: "", text: "crosswalk unknown", badge: "badge-neutral" },
};
const ROAD_STRIP_PHASES = ["taxi", "holding", "airborne"];
const ROAD_LANES = ["build", "test", "push", "light"];

function roadPick(map, key, fallback) {
  return typeof key === "string" && Object.hasOwn(map, key) ? map[key] : fallback;
}

function roadSentence(text) {
  return String(text ?? "")
    .trim()
    .replace(/\.$/, "");
}

function roadEl(tag, cls, text) {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  if (text !== undefined) el.textContent = String(text);
  return el;
}

function isRoadState(road) {
  return !!road && typeof road === "object" && road.version === 1 && Array.isArray(road.lanes);
}

function roadLampState(phase) {
  if (phase === "flashing-red") return { lit: "red", flash: true };
  if (phase === "red" || phase === "yellow" || phase === "green") {
    return { lit: phase, flash: false };
  }
  return { lit: null, flash: false };
}

function roadAriaLabel(lane) {
  const color = roadPick(ROAD_COLOR_WORD, lane.phase, "unknown phase");
  const advice = roadPick(ROAD_ADVICE_TEXT, lane.advice, "no advice");
  const reason = roadSentence(lane.reason);
  return `${lane.lane} lane: ${color}, ${advice}${reason ? `, ${reason}` : ""}`;
}

function roadCrosswalkKey(cw) {
  const signal = cw ? cw.signal : null;
  return roadPick(ROAD_CROSSWALK, signal, null) ? signal : "unknown";
}

function roadSlotsText(lane) {
  if (lane.free == null && lane.slots == null) return "slots unknown";
  const free = lane.free == null ? "?" : lane.free;
  const slots = lane.slots == null ? "?" : lane.slots;
  return `${free} of ${slots} slots free`;
}

function roadHoldingText(h) {
  return `${h.lane}: ${h.count} holding, next in ${fmtSeconds(h.nextEtaSec)}`;
}

const roadHeads = new Map();

function roadHeadFor(laneName) {
  const known = roadHeads.get(laneName);
  if (known) return known;

  const root = roadEl("div", "road-head");
  root.setAttribute("role", "group");
  const lamps = roadEl("div", "road-lamps");
  lamps.setAttribute("aria-hidden", "true");
  const lampEls = {};
  for (const color of ROAD_LAMP_COLORS) {
    lampEls[color] = roadEl("span", `road-lamp road-lamp--${color}`);
    lamps.appendChild(lampEls[color]);
  }
  const arrow = roadEl("span", "road-arrow");
  arrow.setAttribute("aria-hidden", "true");
  const parts = {
    arrow,
    movement: roadEl("span", "road-movement"),
    phase: roadEl("span", "ss-badge"),
    advice: roadEl("span", "road-advice"),
    reason: roadEl("span", "road-reason"),
    slots: roadEl("span", "road-slots"),
  };
  const text = roadEl("div", "road-head-text");
  text.append(
    roadEl("span", "road-lane", laneName),
    arrow,
    parts.movement,
    parts.phase,
    parts.advice,
    parts.reason,
    parts.slots,
  );
  root.append(lamps, text);

  const head = { root, lampEls, parts };
  roadHeads.set(laneName, head);
  return head;
}

function updateRoadHead(head, lane) {
  const lamp = roadLampState(lane.phase);
  head.root.setAttribute("aria-label", roadAriaLabel(lane));
  for (const color of ROAD_LAMP_COLORS) {
    const lit = color === lamp.lit;
    const flash = lit && lamp.flash;
    head.lampEls[color].className =
      `road-lamp road-lamp--${color}${lit ? " is-lit" : ""}${flash ? " is-flash" : ""}`;
  }
  const p = head.parts;
  p.arrow.textContent = roadPick(ROAD_ARROW, lane.movement, "");
  p.movement.textContent = roadPick(ROAD_MOVEMENT_TEXT, lane.movement, "");
  p.phase.className = `ss-badge ${roadPick(ROAD_PHASE_BADGE, lane.phase, "badge-neutral")}`;
  p.phase.textContent = roadPick(ROAD_PHASE_WORD, lane.phase, "UNKNOWN PHASE");
  p.advice.textContent = roadPick(ROAD_ADVICE_TEXT, lane.advice, "no advice");
  p.reason.textContent = roadSentence(lane.reason);
  p.slots.textContent = roadSlotsText(lane);
}

function renderRoadHeads(lanes) {
  const box = document.getElementById("road-heads");
  if (!box) return;
  const nodes = lanes
    .filter((lane) => lane && typeof lane === "object" && ROAD_LANES.includes(lane.lane))
    .map((lane) => {
      const head = roadHeadFor(lane.lane);
      updateRoadHead(head, lane);
      return head.root;
    });
  const same =
    box.children.length === nodes.length && nodes.every((node, i) => box.children[i] === node);
  if (!same) box.replaceChildren(...nodes);
}

function renderRoadStop(allWayStop) {
  const stop = document.getElementById("road-stop");
  if (stop) stop.hidden = !allWayStop;
}

function renderRoadCrosswalk(cw) {
  const box = document.getElementById("road-crosswalk");
  if (!box) return;
  const key = roadCrosswalkKey(cw);
  const view = ROAD_CROSSWALK[key];
  box.className = `road-crosswalk road-crosswalk--${key}`;
  const icon = roadEl("span", "road-walk-icon", view.icon);
  icon.setAttribute("aria-hidden", "true");
  box.replaceChildren(
    icon,
    roadEl("span", `ss-badge ${view.badge} road-walk-text`, view.text),
    roadEl("span", "road-walk-reason", roadSentence(cw?.reason)),
  );
}

function roadStripEl(s) {
  const phase = ROAD_STRIP_PHASES.includes(s.phase) ? s.phase : "other";
  const li = roadEl("li", `road-strip road-strip--${phase}`);
  li.append(
    roadEl("span", "road-strip-call", s.callsign || "(no label)"),
    roadEl("span", "road-strip-lane", s.lane ?? ""),
    roadEl("span", "road-strip-phase", s.phase ?? ""),
    roadEl("span", "road-strip-sec", `${fmtSeconds(s.seconds)} in phase`),
    roadEl("span", "road-strip-pos", s.position == null ? "—" : `#${s.position}`),
    roadEl("span", "road-strip-eta", `ETA ${fmtSeconds(s.etaSec)}`),
  );
  return li;
}

function renderRoadStrips(strips) {
  const list = document.getElementById("road-strips");
  if (!list) return;
  const rows = Array.isArray(strips) ? strips.filter((s) => s && typeof s === "object") : [];
  if (rows.length === 0) {
    list.replaceChildren(roadEl("li", "road-empty empty-msg", "No flights at the intersection."));
    return;
  }
  list.replaceChildren(...rows.map((s) => roadStripEl(s)));
}

function renderRoadHolding(holding) {
  const list = document.getElementById("road-holding");
  if (!list) return;
  const rows = Array.isArray(holding) ? holding.filter((h) => h && typeof h === "object") : [];
  if (rows.length === 0) {
    list.replaceChildren(roadEl("li", "road-empty empty-msg", "No holding stack."));
    return;
  }
  list.replaceChildren(...rows.map((h) => roadEl("li", "road-hold-line", roadHoldingText(h))));
}

function renderRoad(road) {
  const panel = document.getElementById("road-panel");
  if (!panel) return;
  const ok = isRoadState(road);
  panel.hidden = !ok;
  if (!ok) return;
  renderRoadStop(road.control === "all-way-stop");
  renderRoadHeads(road.lanes);
  renderRoadCrosswalk(road.crosswalk);
  renderRoadHolding(road.holding);
  renderRoadStrips(road.strips);
}

function renderState(state) {
  if (!state) return;

  renderHost(state.host);

  renderTrafficLight(trafficLight, lightText, slotsText, state);

  renderRoad(state.road);

  setGateSnapshot("build", state);

  if (!state.history || state.history.length === 0) {
    historyBody.innerHTML =
      '<tr><td colspan="6" class="empty-msg">No completed runs yet.</td></tr>';
  } else {
    historyBody.innerHTML = state.history
      .map((r) => {
        const rcOk = r.rc === 0;
        const rcNull = r.rc === null;
        const rcBadge = rcNull
          ? badge("—", "dim")
          : rcOk
            ? badge(`exit ${r.rc}`, "green")
            : badge(`exit ${r.rc}`, "red");
        const evBadge = r.event === "release" ? badge("done", "green") : badge("timeout", "amber");
        return `
        <tr>
          <td>${evBadge}</td>
          <td title="${escHtml(r.label || "")}">${escHtml(r.kind === "geng" ? "geng" : r.label || "—")}</td>
          <td>${fmtSeconds(r.waited)}</td>
          <td>${fmtSeconds(r.ran)}</td>
          <td>${rcBadge}</td>
          <td title="${escHtml(r.ts || "")}">${fmtTime(r.ts)}</td>
        </tr>
      `;
      })
      .join("");
  }

  const d = new Date(state.generatedAt);
  generatedAt.textContent = `updated ${d.toLocaleTimeString()}`;
}

function renderTestState(state) {
  if (!state) return;

  renderTrafficLight(testTrafficLight, testLightText, testSlotsText, state);
  setGateSnapshot("test", state);
  renderCloudPanel(state);
  renderHoldEvents(state);
}

function renderCloudPanel(state) {
  if (!cloudStats || !offloadBody || !sjfList) return;
  const st = state.offloadStats;
  if (st && st.total > 0) {
    const pct = Math.round(st.share * 100);
    cloudStats.textContent = `cloud route share (24 h): ${st.wins} / ${st.total} wins (${pct}%)`;
  } else {
    cloudStats.textContent = "cloud route share (24 h): no offloads";
  }
  const offs = state.offloads || [];
  offloadBody.innerHTML =
    offs.length === 0
      ? `<tr><td colspan="${OFFLOAD_COLS}" class="empty-msg">No offloads yet.</td></tr>`
      : offs
          .map((o) => {
            const cls =
              o.state === "win"
                ? "green"
                : o.state === "start" || o.state === "running"
                  ? "dim"
                  : "amber";
            return `
        <tr>
          <td>${badge(escHtml(o.state), cls)}</td>
          <td>${escHtml(o.label || "—")}</td>
          <td>${escHtml(venueLabel(o.venue))}</td>
          <td>${escHtml(o.seat || "—")}</td>
          <td title="${escHtml(o.term || "")}">${escHtml(termShort(o.term))}</td>
          <td>${o.rc == null ? "—" : o.rc}</td>
          <td>${fmtSeconds(o.seconds)}</td>
          <td title="${escHtml(o.ts || "")}">${fmtTime(o.ts)}</td>
        </tr>`;
          })
          .join("");
  const sjf = state.sjfPasses || [];
  sjfList.innerHTML =
    sjf.length === 0
      ? '<p class="empty-msg">No shortest-job-first passes yet.</p>'
      : sjf
          .map(
            (p) => `
      <div class="waiter-card">
        <span class="card-label">${escHtml(p.label || "(no label)")} passed ${escHtml(p.passedLabel || "a longer job")}</span>
        <span class="card-meta"><span>est</span> ${p.estSeconds != null && p.estSeconds >= 0 ? fmtSeconds(p.estSeconds) : "—"} &nbsp; ${fmtTime(p.ts)}</span>
      </div>`,
          )
          .join("");
}

function renderHoldEvents(state) {
  const rows = state.holdEvents || [];
  if (!holdList) return;
  holdList.innerHTML =
    rows.length === 0
      ? '<p class="empty-msg">No hold events yet.</p>'
      : rows
          .map((h) => {
            const killed = h.event === "hold_ceiling";
            return `
      <div class="waiter-card">
        <span class="card-label">${killed ? badge("hold ceiling", "red") : badge("over budget", "amber")} ${escHtml(h.label || "(no label)")}</span>
        <span class="card-meta"><span>held</span> ${fmtSeconds(h.heldSeconds)} &nbsp; ${fmtTime(h.ts)}</span>
      </div>`;
          })
          .join("");
}

async function fetchAndRenderTestState() {
  try {
    const res = await fetch(apiUrl("/api/test-state"));
    if (!res.ok) return;
    const state = await res.json();
    renderTestState(state);
  } catch {}
}

function renderPushState(state) {
  if (!state) return;

  renderTrafficLight(pushTrafficLight, pushLightText, pushSlotsText, state);
  setGateSnapshot("push", state);
}

async function fetchAndRenderPushState() {
  try {
    const res = await fetch(apiUrl("/api/push-state"));
    if (!res.ok) return;
    const state = await res.json();
    renderPushState(state);
  } catch {}
}

const SERVICES_POLL_MS = 5000;
const SERVICE_LANE_COLS = 6;
const SERVICE_PUSH_COLS = 4;
const SERVICE_STATE_BADGE = {
  running: ["running", "amber"],
  queued: ["queued", "dim"],
  idle: ["idle", "green"],
};

function serviceStateBadge(state) {
  const [text, cls] = SERVICE_STATE_BADGE[state] || ["unknown", "dim"];
  return badge(text, cls);
}

function serviceNameMarkup(row) {
  const last = row.last
    ? `last ${row.last.state} at ${fmtTime(row.last.at)}`
    : "no run in the window";
  return `<span class="card-label">${escHtml(row.display || row.service)}</span>
        <span class="card-meta">${escHtml(last)}</span>`;
}

function unavailableRowMarkup(cols) {
  return `<tr><td colspan="${cols}" class="empty-msg">Service list unavailable.</td></tr>`;
}

function serviceLaneRowsMarkup(rows, lane) {
  const all = (rows || []).filter((r) => r);
  const cells = all.filter((r) => r[lane]);
  if (all.length === 0) {
    return `<tr><td colspan="${SERVICE_LANE_COLS}" class="empty-msg">No service has a gate job.</td></tr>`;
  }
  if (cells.length === 0) return unavailableRowMarkup(SERVICE_LANE_COLS);
  return cells
    .map((r) => {
      const c = r[lane];
      return `
        <tr data-service="${escHtml(r.service)}">
          <td>${serviceNameMarkup(r)}</td>
          <td>${c.inUse} / ${c.cap}</td>
          <td>${c.borrowed}</td>
          <td>${c.queued}</td>
          <td>${fmtSeconds(c.oldestWaitSeconds)}</td>
          <td>${serviceStateBadge(c.state)}</td>
        </tr>`;
    })
    .join("");
}

function servicePushRowsMarkup(rows) {
  const all = (rows || []).filter((r) => r);
  const cells = all.filter((r) => r.push);
  if (all.length === 0) {
    return `<tr><td colspan="${SERVICE_PUSH_COLS}" class="empty-msg">No service has a push job.</td></tr>`;
  }
  if (cells.length === 0) return unavailableRowMarkup(SERVICE_PUSH_COLS);
  return cells
    .map((r) => {
      const c = r.push;
      return `
        <tr data-service="${escHtml(r.service)}">
          <td>${serviceNameMarkup(r)}</td>
          <td>${c.inUse} / 1</td>
          <td>${c.queued}</td>
          <td>${serviceStateBadge(c.state)}</td>
        </tr>`;
    })
    .join("");
}

function serviceNoteText(payload) {
  if (!payload) return "";
  const errors = payload.errors || [];
  if (payload.services === null) {
    return `Service list unavailable (traffic: ${errors.join("; ") || "no data"}).`;
  }
  const parts = [];
  if (payload.legacyWaiters > 0) {
    parts.push(
      `${payload.legacyWaiters} waiters from an older gate version: per-service order is paused (the queue is FIFO) until they finish.`,
    );
  }
  if (errors.length > 0) parts.push(`traffic: ${errors.join("; ")}`);
  return parts.join(" ");
}

function activeServiceCount(rows) {
  const busyOrWaiting = (r) => [r.build, r.test, r.push].some((c) => c && c.state !== "idle");
  return (rows || []).filter(busyOrWaiting).length;
}

function hostSlotsText(snapshot) {
  if (!snapshot) return "host: waiting for data";
  const eff = snapshot.effectiveSlots;
  const ceil = snapshot.ceiling != null ? snapshot.ceiling : snapshot.slots;
  if (typeof eff !== "number" || typeof ceil !== "number") return "host: —";
  return `host: ${eff} of ${ceil} slots`;
}

function renderServices(payload) {
  if (!payload || !servicesPanel) return;
  const unavailable = payload.services === null;
  const rows = unavailable ? [] : payload.services;
  setListMarkup(
    servicesBuildBody,
    unavailable ? unavailableRowMarkup(SERVICE_LANE_COLS) : serviceLaneRowsMarkup(rows, "build"),
  );
  setListMarkup(
    servicesTestBody,
    unavailable ? unavailableRowMarkup(SERVICE_LANE_COLS) : serviceLaneRowsMarkup(rows, "test"),
  );
  setListMarkup(
    servicesPushBody,
    unavailable ? unavailableRowMarkup(SERVICE_PUSH_COLS) : servicePushRowsMarkup(rows),
  );
  const note = serviceNoteText(payload);
  if (servicesNote) {
    servicesNote.textContent = note;
    servicesNote.hidden = note === "";
  }
  if (servicesMeta) {
    servicesMeta.textContent = unavailable
      ? "unavailable"
      : `${activeServiceCount(rows)} active · updated ${fmtTime(payload.generatedAt)}`;
  }
  if (servicesBuildHost) servicesBuildHost.textContent = hostSlotsText(gateSnapshots.build);
  if (servicesTestHost) servicesTestHost.textContent = hostSlotsText(gateSnapshots.test);
}

function renderServicesUnavailable(reason) {
  renderServices({
    generatedAt: Date.now(),
    services: null,
    legacyWaiters: null,
    errors: [reason],
  });
}

async function fetchAndRenderServices() {
  if (document.hidden) return;
  try {
    const res = await fetch(apiUrl("/api/services"));
    if (!res.ok) {
      renderServicesUnavailable(`HTTP ${res.status}`);
      return;
    }
    renderServices(await res.json());
  } catch {
    renderServicesUnavailable("daemon not reachable");
  }
}

function connectSSE() {
  let es;
  try {
    es = new EventSource(apiUrl("/api/stream"));
  } catch {
    schedulePolling();
    return;
  }

  es.onopen = () => {
    sseActive = true;
    setReachable(true);
    setStatusPill("live", "live");
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  };

  es.addEventListener("state", (ev) => {
    try {
      const state = JSON.parse(ev.data);
      renderState(state);
      if (state.docker) renderDockerPanel(state.docker);
    } catch {}
  });

  es.addEventListener("test-state", (ev) => {
    try {
      const state = JSON.parse(ev.data);
      renderTestState(state);
    } catch {}
  });

  es.addEventListener("push-state", (ev) => {
    try {
      const state = JSON.parse(ev.data);
      renderPushState(state);
    } catch {}
  });

  es.addEventListener("sessions", (ev) => {
    try {
      const payload = JSON.parse(ev.data);
      renderSessions(payload);
      stopSessionsPolling();
    } catch {}
  });

  es.addEventListener("hello", () => {
    sseActive = true;
    setStatusPill("live", "live");
    stopSessionsPolling();
  });

  es.onerror = () => {
    sseActive = false;
    if (daemonReachable !== false) setStatusPill("reconnecting…", "reconnecting");
    es.close();
    schedulePolling();
    startSessionsPolling();
    setTimeout(connectSSE, 3000);
  };
}

async function pollOnce() {
  let res;
  try {
    res = await fetch(apiUrl("/api/state"));
  } catch {
    setReachable(false);
    return;
  }
  setReachable(true);
  if (!res.ok) return;
  try {
    const state = await res.json();
    renderState(state);
    if (state.docker) renderDockerPanel(state.docker);
    setStatusPill(sseActive ? "live" : "polling", sseActive ? "live" : "polling");
  } catch {}
}

function schedulePolling() {
  if (pollTimer) return;
  pollTimer = setInterval(pollOnce, POLL_FALLBACK_MS);
}

const ANALYTICS_POLL_MS = 10000;

const analyticsWindowLabel = document.getElementById("analytics-window-label");
const kpiTotalRuns = document.getElementById("kpi-total-runs");
const kpiContention = document.getElementById("kpi-contention");
const kpiWaitP50 = document.getElementById("kpi-wait-p50");
const kpiWaitP95 = document.getElementById("kpi-wait-p95");
const kpiRunP50 = document.getElementById("kpi-run-p50");
const kpiRunP95 = document.getElementById("kpi-run-p95");
const kpiTimeout = document.getElementById("kpi-timeout");
const kpiFail = document.getElementById("kpi-fail");
const kpiGateFaults = document.getElementById("kpi-gate-faults");
const kpiWidened = document.getElementById("kpi-widened");
const throughputChart = document.getElementById("throughput-chart");
const waitHistChart = document.getElementById("wait-hist-chart");
const durHistChart = document.getElementById("dur-hist-chart");
const topCommandsBody = document.getElementById("top-commands-body");
const concurrencyPanel = document.getElementById("concurrency-panel");

function pct(rate) {
  return `${(rate * 100).toFixed(1)}%`;
}

function renderBarChart(container, bars, opts) {
  if (!container) return;
  const nonEmpty = bars.filter((b) => b.count > 0);
  if (nonEmpty.length === 0) {
    container.innerHTML = '<p class="empty-msg">No data.</p>';
    return;
  }
  const width = opts?.width ? opts.width : 480;
  const height = opts?.height ? opts.height : 100;
  const padLeft = 30;
  const padBottom = 28;
  const padTop = 6;
  const padRight = 6;
  const innerW = width - padLeft - padRight;
  const innerH = height - padTop - padBottom;
  const maxVal = Math.max(1, ...bars.map((b) => b.count));
  const barW = innerW / bars.length;

  let svgBars = "";
  let svgLabels = "";
  let svgCounts = "";

  for (let i = 0; i < bars.length; i++) {
    const b = bars[i];
    const bh = (b.count / maxVal) * innerH;
    const bx = padLeft + i * barW;
    const by = padTop + innerH - bh;
    const fill = b.count > 0 ? "var(--ss-interactive-normal)" : "var(--ss-bg-selected)";
    svgBars += `<rect x="${bx + 1}" y="${by}" width="${barW - 2}" height="${bh}" fill="${fill}" rx="2"/>`;
    const lx = bx + barW / 2;
    const ly = padTop + innerH + 4;
    svgLabels += `<text x="${lx}" y="${ly}" text-anchor="end" transform="rotate(-35,${lx},${ly})" font-size="10" fill="var(--ss-text-muted)">${escHtml(b.label)}</text>`;
    if (b.count > 0) {
      svgCounts += `<text x="${bx + barW / 2}" y="${by - 2}" text-anchor="middle" font-size="10" fill="var(--ss-text-muted)">${b.count}</text>`;
    }
  }

  let yAxis = "";
  const ticks = [0, Math.round(maxVal / 2), maxVal];
  for (const t of ticks) {
    const ty = padTop + innerH - (t / maxVal) * innerH;
    yAxis += `<line x1="${padLeft - 3}" y1="${ty}" x2="${padLeft + innerW}" y2="${ty}" stroke="var(--ss-border-strong)" stroke-width="1"/>`;
    yAxis += `<text x="${padLeft - 5}" y="${ty + 3}" text-anchor="end" font-size="10" fill="var(--ss-text-muted)">${t}</text>`;
  }

  container.innerHTML =
    `<svg viewBox="0 0 ${width} ${height}" width="100%" class="chart-svg">` +
    yAxis +
    svgBars +
    svgCounts +
    svgLabels +
    `</svg>`;
}

function renderSparkline(container, buckets) {
  if (!container) return;
  const nonEmpty = buckets.filter((b) => b.count > 0);
  if (buckets.length === 0 || nonEmpty.length === 0) {
    container.innerHTML = '<p class="empty-msg">No releases in window.</p>';
    return;
  }
  const width = 480;
  const height = 70;
  const padL = 26;
  const padR = 6;
  const padT = 6;
  const padB = 18;
  const innerW = width - padL - padR;
  const innerH = height - padT - padB;
  const maxVal = Math.max(1, ...buckets.map((b) => b.count));
  const n = buckets.length;
  const barW = innerW / n;

  let bars = "";
  for (let i = 0; i < n; i++) {
    const b = buckets[i];
    const bh = (b.count / maxVal) * innerH;
    const bx = padL + i * barW;
    const by = padT + innerH - bh;
    bars += `<rect x="${bx + 0.5}" y="${by}" width="${Math.max(1, barW - 1)}" height="${bh}" fill="var(--ss-interactive-normal)" rx="1" opacity="0.8"/>`;
  }

  const t0 = fmtTime(new Date(buckets[0].bucketEpoch * 1000).toISOString());
  const t1 = fmtTime(new Date(buckets[n - 1].bucketEpoch * 1000).toISOString());
  const yLine = `<line x1="${padL}" y1="${padT}" x2="${padL}" y2="${padT + innerH}" stroke="var(--ss-border-strong)" stroke-width="1"/>`;
  const xLine = `<line x1="${padL}" y1="${padT + innerH}" x2="${padL + innerW}" y2="${padT + innerH}" stroke="var(--ss-border-strong)" stroke-width="1"/>`;
  const maxLabel = `<text x="${padL - 3}" y="${padT + 4}" text-anchor="end" font-size="10" fill="var(--ss-text-muted)">${maxVal}</text>`;
  const t0Label = `<text x="${padL}" y="${padT + innerH + 12}" font-size="10" fill="var(--ss-text-muted)">${escHtml(t0)}</text>`;
  const t1Label = `<text x="${padL + innerW}" y="${padT + innerH + 12}" text-anchor="end" font-size="10" fill="var(--ss-text-muted)">${escHtml(t1)}</text>`;

  container.innerHTML =
    `<svg viewBox="0 0 ${width} ${height}" width="100%" class="chart-svg">` +
    yLine +
    xLine +
    bars +
    maxLabel +
    t0Label +
    t1Label +
    `</svg>`;
}

function renderAnalytics(a) {
  if (!a) return;

  const w = a.window || {};
  const windowStr = w.count ? `last ${w.count} events · since ${fmtTime(w.sinceTs)}` : "no events";
  if (analyticsWindowLabel) analyticsWindowLabel.textContent = `(${windowStr})`;

  const k = a.kpis || {};
  if (kpiTotalRuns) kpiTotalRuns.querySelector(".kpi-val").textContent = String(k.totalRuns ?? 0);
  if (kpiContention)
    kpiContention.querySelector(".kpi-val").textContent = pct(k.contentionRate ?? 0);
  if (kpiWaitP50) kpiWaitP50.querySelector(".kpi-val").textContent = fmtSeconds(k.waitP50 ?? 0);
  if (kpiWaitP95) kpiWaitP95.querySelector(".kpi-val").textContent = fmtSeconds(k.waitP95 ?? 0);
  if (kpiRunP50) kpiRunP50.querySelector(".kpi-val").textContent = fmtSeconds(k.runP50 ?? 0);
  if (kpiRunP95) kpiRunP95.querySelector(".kpi-val").textContent = fmtSeconds(k.runP95 ?? 0);
  if (kpiTimeout) kpiTimeout.querySelector(".kpi-val").textContent = pct(k.timeoutRate ?? 0);
  if (kpiFail) kpiFail.querySelector(".kpi-val").textContent = pct(k.failRate ?? 0);
  if (kpiGateFaults) {
    const faultRate = k.gateFaultRate ?? 0;
    kpiGateFaults.querySelector(".kpi-val").textContent =
      `${pct(faultRate)} (${k.gateFaults ?? 0})`;
    kpiGateFaults.classList.toggle("kpi-bad", faultRate >= 0.05);
  }
  if (kpiWidened) kpiWidened.querySelector(".kpi-val").textContent = pct(k.widenedRate ?? 0);

  renderSparkline(throughputChart, a.throughput || []);

  const waitBars = (a.waitHistogram || []).map((b) => ({ label: b.label, count: b.count }));
  const durBars = (a.durationHistogram || []).map((b) => ({ label: b.label, count: b.count }));
  renderBarChart(waitHistChart, waitBars, { width: 340, height: 90 });
  renderBarChart(durHistChart, durBars, { width: 340, height: 90 });

  if (topCommandsBody) {
    const cmds = a.topCommands || [];
    if (cmds.length === 0) {
      topCommandsBody.innerHTML = '<tr><td colspan="6" class="empty-msg">No data yet.</td></tr>';
    } else {
      topCommandsBody.innerHTML = cmds
        .map(
          (c) => `
        <tr>
          <td class="cmd-label">${escHtml(c.label || "—")}</td>
          <td>${c.count}</td>
          <td>${fmtSeconds(c.totalRan)}</td>
          <td>${fmtSeconds(Math.round(c.avgRan))}</td>
          <td>${fmtSeconds(c.maxRan)}</td>
          <td>${c.failCount > 0 ? `<span class="ss-badge badge-red">${c.failCount}</span>` : "0"}</td>
        </tr>
      `,
        )
        .join("");
    }
  }

  if (concurrencyPanel) {
    const conc = a.concurrency || {};
    const max = conc.maxConcurrent ?? 0;
    const samples = conc.samples || [];
    if (max === 0 && samples.length === 0) {
      concurrencyPanel.innerHTML = '<p class="empty-msg">No concurrent intervals observed.</p>';
    } else {
      const rows = samples
        .map(
          (s) =>
            `<tr><td>concurrency ${s.n}</td><td>${fmtSeconds(Math.round(s.seconds))}</td></tr>`,
        )
        .join("");
      concurrencyPanel.innerHTML =
        `<div class="conc-max">Peak concurrent: <strong>${max}</strong></div>` +
        (rows
          ? `<table class="conc-table"><thead><tr><th>Level</th><th>Wall time</th></tr></thead><tbody>${rows}</tbody></table>`
          : "");
    }
  }
}

async function fetchAndRenderAnalytics() {
  try {
    const res = await fetch(apiUrl("/api/analytics"));
    if (!res.ok) return;
    const a = await res.json();
    renderAnalytics(a);
  } catch {}
}

const BENCH_POLL_MS = 30000;

function benchEl(id) {
  return document.getElementById(id);
}

function fmtDur(sec) {
  if (sec === null || sec === undefined || Number.isNaN(sec)) return "—";
  return fmtSeconds(Math.round(sec));
}

function fmtPct1(rate) {
  return rate === null || rate === undefined ? "—" : `${(rate * 100).toFixed(1)}%`;
}

function setKpi(id, text) {
  const el = benchEl(id);
  const val = el?.querySelector(".kpi-val");
  if (val) val.textContent = text;
}

function renderTrend(container, capEl, points, pick, fmt, label) {
  if (!container) return;
  const rows = points.map((p) => ({ p, v: pick(p) })).filter((r) => typeof r.v === "number");
  if (rows.length === 0) {
    container.innerHTML = '<p class="empty-msg">No data in the snapshots yet.</p>';
    if (capEl) capEl.textContent = "";
    return;
  }
  const values = rows.map((r) => r.v);
  const lo = Math.min(...values);
  const hi = Math.max(...values);
  const span = hi - lo || 1;
  const width = 360;
  const height = 96;
  const padL = 8;
  const padR = 8;
  const padT = 10;
  const padB = 20;
  const innerW = width - padL - padR;
  const innerH = height - padT - padB;
  const xs = rows.map(
    (_, i) => padL + (rows.length === 1 ? innerW / 2 : (i / (rows.length - 1)) * innerW),
  );
  const ys = rows.map((r) => padT + innerH - ((r.v - lo) / span) * innerH);
  const line = xs.map((x, i) => `${x.toFixed(1)},${ys[i].toFixed(1)}`).join(" ");
  const base = padT + innerH;
  const area = `${padL},${base} ${line} ${xs[xs.length - 1].toFixed(1)},${base}`;
  const dots = rows
    .map(
      (r, i) =>
        `<circle class="spark-dot" cx="${xs[i].toFixed(1)}" cy="${ys[i].toFixed(1)}" r="2.5"><title>${escHtml(fmtTime(r.p.ts))}: ${escHtml(fmt(r.v))}</title></circle>`,
    )
    .join("");
  const t0 = fmtTime(rows[0].p.ts);
  const t1 = fmtTime(rows[rows.length - 1].p.ts);
  const last = values[values.length - 1];
  const summary = `${label}: ${rows.length} snapshot${rows.length === 1 ? "" : "s"}, latest ${fmt(last)}, lowest ${fmt(lo)}, highest ${fmt(hi)}`;
  container.innerHTML =
    `<svg viewBox="0 0 ${width} ${height}" width="100%" class="chart-svg" role="img" aria-label="${escHtml(summary)}">` +
    `<line class="spark-axis" x1="${padL}" y1="${base}" x2="${padL + innerW}" y2="${base}"/>` +
    (rows.length > 1
      ? `<polygon class="spark-area" points="${area}"/><polyline class="spark-line" points="${line}"/>`
      : "") +
    dots +
    `<text class="spark-text" x="${padL}" y="${base + 13}">${escHtml(t0)}</text>` +
    `<text class="spark-text" x="${padL + innerW}" y="${base + 13}" text-anchor="end">${escHtml(t1)}</text>` +
    `</svg>`;
  if (capEl) capEl.textContent = summary;
}

function changeBadge(deltaP50Pct) {
  if (deltaP50Pct === null || deltaP50Pct === undefined) return badge("new", "dim");
  if (Math.abs(deltaP50Pct) < 1) return badge("same", "dim");
  if (deltaP50Pct > 0) return badge(`▲ +${deltaP50Pct}% slower`, "amber");
  return badge(`▼ ${deltaP50Pct}% faster`, "green");
}

function renderBenchTable(snap) {
  const body = benchEl("bench-bottleneck-body");
  const sub = benchEl("bench-bn-sub");
  if (!body) return;
  const rows = snap?.bottlenecks ?? [];
  if (rows.length === 0) {
    body.innerHTML =
      '<tr><td colspan="8" class="empty-msg">No release events in the window.</td></tr>';
    if (sub) sub.textContent = "suites by slot-hours";
    return;
  }
  if (sub)
    sub.textContent = `top ${rows.length} suites by slot-hours, window ${fmtDur(snap.window.seconds)}`;
  body.innerHTML = rows
    .map((b) => {
      const fails = b.failures > 0 ? ` (${b.failures})` : "";
      return (
        "<tr>" +
        `<td>${b.rank}</td>` +
        `<td class="cmd-label" title="${escHtml(`gates: ${b.gates.join(", ")}`)}">${escHtml(b.suite)}</td>` +
        `<td class="num">${(b.slotSeconds / 3600).toFixed(2)}</td>` +
        `<td class="num">${b.runs}</td>` +
        `<td class="num">${fmtDur(b.p50)}</td>` +
        `<td class="num">${fmtDur(b.p95)}</td>` +
        `<td class="num">${(b.failRate * 100).toFixed(0)}%${escHtml(fails)}</td>` +
        `<td>${changeBadge(b.deltaP50Pct)}</td>` +
        "</tr>"
      );
    })
    .join("");
}

function renderBenchProfile(latest) {
  const body = benchEl("bench-profile-body");
  const sub = benchEl("bench-profile-sub");
  if (!body) return;
  if (!latest) {
    body.innerHTML =
      '<tr><td colspan="4" class="empty-msg">No profile yet. Run <code>bun run traffic:bench profile &lt;report-file&gt;</code>.</td></tr>';
    if (sub) sub.textContent = "slowest tests of the latest profile";
    return;
  }
  const p = latest.profile;
  if (sub) {
    sub.textContent = `${p.suite} · ${p.format} · ${p.count} tests · ${p.totalSeconds}s in total · stored ${fmtTime(latest.ts)}`;
  }
  body.innerHTML = p.tests
    .slice(0, 50)
    .map(
      (t, i) =>
        "<tr>" +
        `<td>${i + 1}</td>` +
        `<td class="cmd-label">${escHtml(t.id)}</td>` +
        `<td class="num">${t.secs.toFixed(3)}</td>` +
        `<td>${t.status === "pass" ? badge("pass", "green") : badge(t.status, t.status === "fail" ? "amber" : "dim")}</td>` +
        "</tr>",
    )
    .join("");
}

function renderBench(data) {
  const snap = data.latest;
  const meta = benchEl("bench-meta");
  const note = benchEl("bench-note");
  if (!snap) {
    if (meta) meta.textContent = "no snapshot yet";
    if (note) {
      note.textContent =
        "No snapshot yet. The service takes the first one at start, then one each hour and after each good push.";
    }
    for (const id of [
      "bench-kpi-throughput",
      "bench-kpi-wait",
      "bench-kpi-hold",
      "bench-kpi-eff",
      "bench-kpi-offload",
    ]) {
      setKpi(id, "—");
    }
    renderBenchTable(null);
    renderBenchProfile(data.latestProfile);
    return;
  }
  if (meta) {
    meta.textContent = `${fmtTime(snap.ts)} · ${snap.trigger} · window ${fmtDur(snap.window.seconds)} · ${data.rows} stored`;
  }
  if (note) {
    note.textContent = snap.window.truncated
      ? "A gate events file does not reach back to the start of the window, so the rates use the shorter span."
      : "The service takes one snapshot each hour and after each good push.";
  }
  setKpi("bench-kpi-throughput", String(snap.throughput.perHour));
  setKpi("bench-kpi-wait", fmtDur(snap.wait.p95));
  setKpi("bench-kpi-hold", fmtDur(snap.hold.p95));
  setKpi("bench-kpi-eff", fmtPct1(snap.effective.share));
  const o = snap.offload;
  setKpi("bench-kpi-offload", `${o.won} / ${o.offered}`);
  const trend = data.trend ?? [];
  renderTrend(
    benchEl("bench-throughput-chart"),
    benchEl("bench-throughput-cap"),
    trend,
    (p) => p.throughputPerHour,
    (v) => `${v} per hour`,
    "Throughput",
  );
  renderTrend(
    benchEl("bench-wait-chart"),
    benchEl("bench-wait-cap"),
    trend,
    (p) => p.waitP95,
    (v) => fmtDur(v),
    "Wait p95",
  );
  renderTrend(
    benchEl("bench-eff-chart"),
    benchEl("bench-eff-cap"),
    trend,
    (p) => p.effShare,
    (v) => fmtPct1(v),
    "Effective-slot share",
  );
  renderBenchTable(snap);
  renderBenchProfile(data.latestProfile);
}

async function fetchAndRenderBench() {
  try {
    const res = await fetch(apiUrl("/api/bench"));
    if (!res.ok) return;
    renderBench(await res.json());
  } catch {
    const note = benchEl("bench-note");
    if (note) note.textContent = "Could not read /api/bench. The view keeps the last data.";
  }
}

function pollBenchWhenVisible() {
  const main = benchEl("bench-main");
  if (main && !main.hidden) fetchAndRenderBench();
}

function tierBadgeClass(tier) {
  switch (tier) {
    case "native":
      return "green";
    case "capable":
      return "blue";
    case "partial":
      return "amber";
    case "opaque":
      return "red";
    default:
      return "dim";
  }
}

function signalDotClass(state) {
  switch (state) {
    case "ok":
      return "ain-dot-ok";
    case "warn":
      return "ain-dot-warn";
    case "missing":
      return "ain-dot-missing";
    case "na":
      return "ain-dot-na";
    default:
      return "ain-dot-na";
  }
}

function renderChecks(report) {
  if (!report) return;

  if (ainScore) ainScore.textContent = String(report.score ?? "—");

  if (ainTierBadge) {
    const tier = report.tier || "unknown";
    ainTierBadge.innerHTML = badge(tier, tierBadgeClass(tier));
  }

  if (ainLatency) {
    const lat = report.latency || {};
    if (lat.observedMs != null) {
      ainLatency.textContent = `${lat.observedMs}ms · ${lat.verdict || ""}`;
    } else {
      ainLatency.textContent = lat.verdict === "unmeasured" ? "latency unmeasured" : "";
    }
  }

  if (ainRecommendation) {
    if (report.recommendation) {
      ainRecommendation.textContent = report.recommendation;
    } else {
      ainRecommendation.textContent = "";
    }
  }

  if (ainCounts) {
    const c = report.counts || {};
    const parts = [];
    if (c.ok != null) parts.push(`<span>${c.ok} ok</span>`);
    if (c.warn != null) parts.push(`<span>${c.warn} warn</span>`);
    if (c.missing != null) parts.push(`<span>${c.missing} missing</span>`);
    if (c.na != null && c.na > 0) parts.push(`<span>${c.na} n/a</span>`);
    ainCounts.innerHTML = parts.join('<span class="ain-sep" aria-hidden="true">·</span>');
  }

  if (ainSignalsList) {
    const signals = report.signals || [];
    if (signals.length === 0) {
      ainSignalsList.innerHTML = '<p class="empty-msg">No signals yet.</p>';
      return;
    }

    const capabilitySignals = signals.filter((s) => s.klass === "capability");
    const performanceSignals = signals.filter((s) => s.klass === "performance");

    function renderGroup(label, items) {
      if (items.length === 0) return "";
      const rows = items
        .map((s) => {
          const dotCls = signalDotClass(s.state);
          const valueHtml = s.value
            ? `<span class="ain-signal-value">${escHtml(s.value)}</span>`
            : "";
          const recHtml =
            s.state !== "ok" && s.recommendation
              ? `<div class="ain-signal-rec">${escHtml(s.recommendation)}</div>`
              : "";
          return `
          <div class="ain-signal-row">
            <span class="ain-dot ${dotCls}"></span>
            <div class="ain-signal-text">
              <span class="ain-signal-label">${escHtml(s.label)}</span>
              ${recHtml}
            </div>
            ${valueHtml}
          </div>
        `;
        })
        .join("");
      return `<div class="ain-group-label">${escHtml(label)}</div>${rows}`;
    }

    ainSignalsList.innerHTML =
      renderGroup("Capability", capabilitySignals) + renderGroup("Performance", performanceSignals);
  }
}

async function fetchAndRenderChecks() {
  try {
    const res = await fetch(apiUrl("/api/checks"));
    if (!res.ok) return;
    const report = await res.json();
    renderChecks(report);
  } catch {}
}

const sessionsGrid = document.getElementById("sessions-grid");
const sessionsEmptyMsg = document.getElementById("sessions-empty-msg");
const sessionsVitalsBanner = document.getElementById("sessions-vitals-banner");

const SESSIONS_POLL_MS = 4000;
let sessionsPollTimer = null;

function relTime(epochSec) {
  if (!epochSec) return "";
  const diffSec = Math.round(Date.now() / 1000 - epochSec);
  if (diffSec < 5) return "just now";
  if (diffSec < 60) return `${diffSec}s ago`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`;
  return `${Math.floor(diffSec / 3600)}h ago`;
}

function truncLabel(s, max) {
  if (!s) return "";
  if (s.length <= max) return escHtml(s);
  return `${escHtml(s.slice(0, max - 1))}…`;
}

function buildLaneHTML(session) {
  const isUnattributed = session.sessionId === null;
  const shortId = isUnattributed ? "unattr" : escHtml(session.sessionId.slice(0, 8));
  const projectName = escHtml(session.project || (isUnattributed ? "Unattributed" : "(unknown)"));
  const cwdStr = session.cwd ? escHtml(session.cwd) : "";
  const conf = session.confidence || "unknown";
  const procStr = session.procCount != null ? `${session.procCount} proc` : "";
  const anyActive = session.anyActive ? "true" : "false";

  const gateNames = ["build", "test", "push"];
  const gatesHTML = gateNames
    .map((g) => {
      const gs = session.gates[g];
      const act = gs ? gs.activity : "idle";
      const lbl = gs ? gs.label : null;
      const sec = gs ? gs.seconds : null;

      let content = `<span class="gate-pill-dot" aria-hidden="true"></span><span class="gate-pill-name">${g}</span><span class="sr-only"> ${escHtml(act)}</span>`;
      if (act !== "idle" && lbl) {
        content += ` <span class="gate-pill-label">${truncLabel(lbl, 28)}</span>`;
        if (sec != null) {
          content += ` <span class="gate-pill-secs">${fmtSeconds(sec)}</span>`;
        }
      }
      return `<span class="gate-pill" data-activity="${escHtml(act)}" title="${g}: ${escHtml(act)}${lbl ? ` — ${escHtml(lbl)}` : ""}">${content}</span>`;
    })
    .join("");

  let recentHTML = "";
  const recent = session.recent || [];
  if (recent.length > 0) {
    recentHTML =
      '<div class="session-recent">' +
      recent
        .map((r) => {
          const rcOk = r.rc === 0;
          const rcNull = r.rc === null;
          const rcHTML = rcNull
            ? ""
            : `<span class="recent-rc" data-ok="${rcOk}">${rcOk ? "✓ 0" : `✗ ${r.rc}`}</span>`;
          const relStr = relTime(r.epoch);
          return (
            `<div class="session-recent-row">` +
            `<span class="recent-gate-chip" data-gate="${escHtml(r.gate)}">${escHtml(r.gate)}</span>` +
            `<span class="recent-label" title="${escHtml(r.label || "")}">${truncLabel(r.label || "", 40)}</span>` +
            rcHTML +
            (relStr ? `<span class="recent-time">${escHtml(relStr)}</span>` : "") +
            `</div>`
          );
        })
        .join("") +
      "</div>";
  }

  return `<div class="session-lane ss-card" data-any-active="${anyActive}" data-unattributed="${isUnattributed}" data-session-id="${escHtml(session.sessionId || "__unattributed__")}">
    <div class="session-header">
      <span class="session-id-chip" title="${escHtml(session.sessionId || "unattributed")}">${shortId}</span>
      <span class="session-project">${projectName}</span>
      <span class="session-confidence" data-conf="${escHtml(conf)}" title="Confidence: ${escHtml(conf)}">${escHtml(conf)}</span>
      ${procStr ? `<span class="session-proc-count">${escHtml(procStr)}</span>` : ""}
      ${cwdStr ? `<span class="session-cwd" title="${cwdStr}">${cwdStr}</span>` : ""}
    </div>
    <div class="session-gates">${gatesHTML}</div>
    ${recentHTML}
  </div>`;
}

function updateVitalsBadgeFromPayload(vitalsOnline, vitalsStatus) {
  const badge = document.getElementById("vitals-badge");
  if (!badge) return;
  if (!vitalsOnline) {
    badge.hidden = true;
    return;
  }
  const status = vitalsStatus || "ok";
  let label = `vitals ${status}`;
  let cls = `vitals-badge-${status}`;
  if (status === "ok") {
    label = "vitals ok";
    cls = "vitals-badge-ok";
  } else if (status === "degraded") {
    label = "vitals degraded";
    cls = "vitals-badge-degraded";
  } else if (status === "wedged") {
    label = "vitals wedged";
    cls = "vitals-badge-risk";
  }
  badge.textContent = label;
  badge.className = `vitals-badge ${cls}`;
  badge.hidden = false;
}

function renderSessions(payload) {
  if (!payload) return;
  if (!sessionsGrid) return;

  if (sessionsVitalsBanner) {
    sessionsVitalsBanner.hidden = payload.vitalsOnline !== false;
  }

  updateVitalsBadgeFromPayload(
    payload.vitalsOnline === true,
    typeof payload.vitalsStatus === "string" ? payload.vitalsStatus : null,
  );

  const sessions = Array.isArray(payload.sessions) ? payload.sessions : [];

  if (sessionsEmptyMsg) sessionsEmptyMsg.remove();
  Array.from(sessionsGrid.querySelectorAll(".session-lane")).forEach((el) => {
    el.remove();
  });

  if (sessions.length === 0) {
    const msg = document.createElement("p");
    msg.className = "empty-msg sessions-empty";
    msg.id = "sessions-empty-msg";
    msg.textContent = "No live Claude Code sessions.";
    sessionsGrid.appendChild(msg);
    return;
  }

  const frag = document.createDocumentFragment();
  const tmp = document.createElement("div");
  sessions.forEach((s) => {
    tmp.innerHTML = buildLaneHTML(s);
    frag.appendChild(tmp.firstElementChild);
  });
  sessionsGrid.appendChild(frag);
}

async function fetchAndRenderSessions() {
  try {
    const res = await fetch(apiUrl("/api/sessions"));
    if (!res.ok) return;
    const payload = await res.json();
    renderSessions(payload);
  } catch {}
}

function startSessionsPolling() {
  if (sessionsPollTimer) return;
  sessionsPollTimer = setInterval(fetchAndRenderSessions, SESSIONS_POLL_MS);
}

function stopSessionsPolling() {
  if (!sessionsPollTimer) return;
  clearInterval(sessionsPollTimer);
  sessionsPollTimer = null;
}

function fmtBytes(bytes) {
  if (bytes == null) return "—";
  if (bytes >= 1_000_000_000) return `${(bytes / 1_000_000_000).toFixed(1)} GB`;
  return `${Math.round(bytes / 1_000_000)} MB`;
}

function fmtMs(ms) {
  if (ms == null) return "—";
  return `${(ms / 1000).toFixed(1)}s`;
}

function fmtProvenance(provenance, provenanceMs) {
  if (!provenance) return "";
  if (provenance === "pulled") return `PULLED in ${fmtMs(provenanceMs)}`;
  if (provenance === "built") return `BUILT in ${fmtMs(provenanceMs)}`;
  return "present";
}

function renderDockerPanel(docker) {
  if (!docker) return;

  const checkedAt = document.getElementById("docker-checked-at");
  if (checkedAt && docker.checkedAt) {
    try {
      checkedAt.textContent = new Date(docker.checkedAt).toLocaleTimeString();
    } catch {
      checkedAt.textContent = docker.checkedAt;
    }
  }

  const daemonBadge = document.getElementById("docker-daemon-badge");
  if (daemonBadge) {
    if (docker.available) {
      daemonBadge.className = "ss-badge badge-green";
      daemonBadge.textContent = "up";
    } else {
      daemonBadge.className = "ss-badge badge-red";
      daemonBadge.textContent = "down";
    }
  }

  const daemonVersion = document.getElementById("docker-daemon-version");
  if (daemonVersion) {
    daemonVersion.textContent = docker.daemonVersion || "";
  }

  const imagesList = document.getElementById("docker-images-list");
  if (imagesList) {
    const imgs = docker.images || [];
    if (imgs.length === 0) {
      imagesList.innerHTML = '<p class="empty-msg">No images tracked.</p>';
    } else {
      imagesList.innerHTML = imgs
        .map((img) => {
          const healthBadge = img.healthy
            ? '<span class="ss-badge badge-green">healthy</span>'
            : '<span class="ss-badge badge-dim">unknown</span>';
          const shortId = img.id
            ? `<span title="${escHtml(img.id)}">${escHtml(img.id.slice(0, 12))}</span>`
            : "—";
          const size = img.sizeBytes != null ? fmtBytes(img.sizeBytes) : "—";
          const created = img.created ? img.created.slice(0, 10) : "—";
          const archOs = img.arch && img.os ? `${escHtml(img.arch)}/${escHtml(img.os)}` : "—";
          const layers = img.layers != null ? `${img.layers} layers` : "—";
          const digest = img.repoDigest
            ? '<abbr title="' +
              escHtml(img.repoDigest) +
              '">' +
              escHtml(img.repoDigest.slice(0, 20)) +
              "…</abbr>"
            : "—";
          const prov = fmtProvenance(img.provenance, img.provenanceMs);
          return (
            '<div class="detail-row">' +
            "<strong>" +
            escHtml(img.ref) +
            "</strong> " +
            healthBadge +
            " &nbsp; id: " +
            shortId +
            " &nbsp; " +
            size +
            " &nbsp; " +
            escHtml(created) +
            " &nbsp; " +
            archOs +
            " &nbsp; " +
            layers +
            " &nbsp; digest: " +
            digest +
            (prov ? ` &nbsp; <em>${escHtml(prov)}</em>` : "") +
            "</div>"
          );
        })
        .join("");
    }
  }

  const containersList = document.getElementById("docker-containers-list");
  if (containersList) {
    const containers = docker.containers || [];
    if (containers.length === 0) {
      containersList.innerHTML = '<p class="empty-msg">No running containers.</p>';
    } else {
      containersList.innerHTML = containers
        .map(
          (c) =>
            '<div class="detail-row">' +
            "<strong>" +
            escHtml(c.name) +
            "</strong>" +
            " &nbsp; " +
            escHtml(c.image) +
            " &nbsp; " +
            escHtml(c.status) +
            " &nbsp; " +
            escHtml(c.runningFor) +
            "</div>",
        )
        .join("");
    }
  }

  const runsTable = document.getElementById("docker-runs-table");
  if (runsTable) {
    const runs = docker.recentRuns || [];
    if (runs.length === 0) {
      runsTable.innerHTML = '<p class="empty-msg">No runs recorded yet.</p>';
    } else {
      const rows = runs
        .map((r) => {
          let tsLocal = "";
          try {
            tsLocal = new Date(r.ts).toLocaleTimeString();
          } catch {
            tsLocal = r.ts || "";
          }
          const rcOk = r.rc === 0;
          const rcCell = rcOk
            ? '<span class="ss-badge badge-green">ok</span>'
            : `<span class="ss-badge badge-red">rc ${r.rc}</span>`;
          const slowest =
            r.slowestPkg && r.slowestS != null
              ? escHtml(r.slowestPkg.split("/").pop() || r.slowestPkg) +
                " " +
                r.slowestS.toFixed(1) +
                "s"
              : "—";
          return (
            "<tr>" +
            "<td>" +
            escHtml(tsLocal) +
            "</td>" +
            "<td>" +
            escHtml(r.project || "—") +
            "</td>" +
            "<td>" +
            escHtml(r.kind || "—") +
            "</td>" +
            "<td>" +
            escHtml(r.image || "—") +
            "</td>" +
            "<td>" +
            fmtMs(r.totalMs) +
            "</td>" +
            "<td>" +
            r.passed +
            "</td>" +
            "<td>" +
            (r.failed > 0 ? `<span class="ss-badge badge-red">${r.failed}</span>` : "0") +
            "</td>" +
            "<td>" +
            slowest +
            "</td>" +
            "<td>" +
            rcCell +
            "</td>" +
            "</tr>"
          );
        })
        .join("");
      runsTable.innerHTML =
        '<table class="analytics-table">' +
        "<thead><tr>" +
        "<th>Time</th><th>Project</th><th>Kind</th><th>Image</th>" +
        "<th>Total</th><th>Pass</th><th>Fail</th><th>Slowest</th><th>RC</th>" +
        "</tr></thead>" +
        "<tbody>" +
        rows +
        "</tbody>" +
        "</table>";
    }
  }

  const dockerPanel = document.getElementById("docker-panel");
  if (dockerPanel?.hasAttribute("hidden")) {
    dockerPanel.removeAttribute("hidden");
  }
}

const SLOTS_CONTROLS = [
  {
    id: "live-slots",
    label: "live test slots",
    url: "/api/live-test-slots",
    ssgUrl: "/api/terminal/live-test-slots",
    refused: "the daemon refused this page origin; set it with: traffic live-slots <n>",
    min: 1,
    max: 6,
    value: null,
    busy: false,
  },
  {
    id: "svc-slots",
    label: "holds per service",
    url: "/api/svc-test-slots",
    ssgUrl: "/api/terminal/svc-test-slots",
    refused:
      "the daemon refused this page origin; write the number into the file svc-test-slots in the gate lock directory",
    min: 1,
    max: 16,
    value: null,
    busy: false,
  },
];

function renderSlots(c) {
  const out = document.getElementById(`${c.id}-value`);
  const dec = document.getElementById(`${c.id}-dec`);
  const inc = document.getElementById(`${c.id}-inc`);
  if (!out || !dec || !inc) return;
  out.textContent = c.value === null ? "\u2026" : String(c.value);
  dec.disabled = c.busy || c.value === null || c.value <= c.min;
  inc.disabled = c.busy || c.value === null || c.value >= c.max;
}

function showSlotsError(c, message) {
  const el = document.getElementById(`${c.id}-error`);
  if (!el) return;
  el.textContent = message ?? "";
  if (message) el.removeAttribute("hidden");
  else el.setAttribute("hidden", "");
}

function applySlots(c, body) {
  if (!body || !Number.isInteger(body.slots)) throw new Error("unexpected reply");
  c.value = body.slots;
  if (Number.isInteger(body.min)) c.min = body.min;
  if (Number.isInteger(body.max)) c.max = body.max;
}

async function slotsFail(c, res, token) {
  if (res.status === 403) throw new Error(token ? "ssg refused this request" : c.refused);
  let detail = "";
  try {
    detail = (await res.json()).error ?? "";
  } catch {}
  throw new Error(detail || `request failed (${res.status})`);
}

async function slotsRequest(c, next) {
  const cfg = window.__SSG_PLUGIN_CONFIG__;
  const token = cfg && typeof cfg.token === "string" ? cfg.token : "";
  const url = token ? c.ssgUrl : apiUrl(c.url);
  const auth = token ? { "X-SigmaShake-Token": token } : {};
  let res;
  if (next === undefined) {
    res = await fetch(url, { method: "GET", headers: auth });
  } else {
    res = await fetch(url, {
      method: "PUT",
      headers: { ...auth, "content-type": "application/json" },
      body: JSON.stringify({ slots: next }),
    });
  }
  if (!res.ok) await slotsFail(c, res, token);
  applySlots(c, await res.json());
}

async function loadSlots(c) {
  try {
    await slotsRequest(c, undefined);
    showSlotsError(c, "");
  } catch (err) {
    showSlotsError(c, `Could not read ${c.label}: ${err.message}`);
  }
  renderSlots(c);
}

async function changeSlots(c, delta) {
  if (c.busy || c.value === null) return;
  const next = Math.min(c.max, Math.max(c.min, c.value + delta));
  if (next === c.value) return;
  c.busy = true;
  renderSlots(c);
  try {
    await slotsRequest(c, next);
    showSlotsError(c, "");
  } catch (err) {
    showSlotsError(c, `Could not set ${c.label}: ${err.message}`);
  }
  c.busy = false;
  renderSlots(c);
}

function initSlots() {
  for (const c of SLOTS_CONTROLS) {
    const dec = document.getElementById(`${c.id}-dec`);
    const inc = document.getElementById(`${c.id}-inc`);
    if (dec) dec.addEventListener("click", () => changeSlots(c, -1));
    if (inc) inc.addEventListener("click", () => changeSlots(c, 1));
    renderSlots(c);
    loadSlots(c);
  }
}

initSlots();

pollOnce();
connectSSE();

fetchAndRenderSessions();

fetchAndRenderTestState();
setInterval(fetchAndRenderTestState, 5000);

fetchAndRenderPushState();
setInterval(fetchAndRenderPushState, 5000);

fetchAndRenderServices();
setInterval(fetchAndRenderServices, SERVICES_POLL_MS);

fetchAndRenderAnalytics();
fetchAndRenderChecks();
setInterval(fetchAndRenderAnalytics, ANALYTICS_POLL_MS);
setInterval(fetchAndRenderChecks, ANALYTICS_POLL_MS);

setInterval(pollBenchWhenVisible, BENCH_POLL_MS);
