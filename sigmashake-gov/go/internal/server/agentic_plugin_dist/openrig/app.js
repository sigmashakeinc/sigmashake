(() => {
  var __defProp = Object.defineProperty;
  var __getOwnPropNames = Object.getOwnPropertyNames;
  var __getOwnPropDesc = Object.getOwnPropertyDescriptor;
  var __hasOwnProp = Object.prototype.hasOwnProperty;
  function __accessProp(key) {
    return this[key];
  }
  var __toCommonJS = (from) => {
    var entry = (__moduleCache ??= new WeakMap).get(from), desc;
    if (entry)
      return entry;
    entry = __defProp({}, "__esModule", { value: true });
    if (from && typeof from === "object" || typeof from === "function") {
      for (var key of __getOwnPropNames(from))
        if (!__hasOwnProp.call(entry, key))
          __defProp(entry, key, {
            get: __accessProp.bind(from, key),
            enumerable: !(desc = __getOwnPropDesc(from, key)) || desc.enumerable
          });
    }
    __moduleCache.set(from, entry);
    return entry;
  };
  var __moduleCache;
  var __returnValue = (v) => v;
  function __exportSetter(name, newValue) {
    this[name] = __returnValue.bind(null, newValue);
  }
  var __export = (target, all) => {
    for (var name in all)
      __defProp(target, name, {
        get: all[name],
        enumerable: true,
        configurable: true,
        set: __exportSetter.bind(all, name)
      });
  };

  // sigmashake-openrig/src/ui.ts
  var exports_ui = {};
  __export(exports_ui, {
    DAEMON: () => DAEMON,
    HttpStatusError: () => HttpStatusError,
    apiBaseFor: () => apiBaseFor,
    badge: () => badge,
    commandsFor: () => commandsFor,
    h: () => h,
    liveText: () => liveText,
    load: () => load,
    mount: () => mount,
    platformFromHealth: () => platformFromHealth,
    pluginTokenOf: () => pluginTokenOf,
    queueItems: () => queueItems,
    renderCicd: () => renderCicd,
    renderMesh: () => renderMesh,
    renderRig: () => renderRig,
    renderState: () => renderState,
    requestFor: () => requestFor,
    textOf: () => textOf
  });

  // sigmashake-openrig/src/hints.ts
  var PLATFORMS = ["linux", "darwin", "win32"];
  function platformOf(name) {
    return PLATFORMS.find((p) => p === name);
  }
  var COMMANDS = {
    openrig: {
      linux: "systemctl --user start sigmashake-openrig",
      darwin: "launchctl kickstart -k gui/$(id -u)/com.sigmashake.openrig",
      win32: 'schtasks /Run /TN "SigmaShake\\OpenRig"'
    },
    ssg: {
      linux: "systemctl --user start sigmashake-ssg-serve",
      darwin: "launchctl kickstart -k gui/$(id -u)/com.sigmashake.ssg-serve",
      win32: "schtasks /Run /TN SigmaShakeSsgServe"
    },
    mailbox: {
      linux: "systemctl --user start sigmashake-mailbox",
      darwin: "launchctl kickstart -k gui/$(id -u)/com.sigmashake.mailbox",
      win32: "nssm start SigmaShakeMailbox"
    },
    board: {
      linux: "systemctl --user start sigmashake-messageboard",
      darwin: "launchctl kickstart -k gui/$(id -u)/com.sigmashake.messageboard",
      win32: "nssm start sigmashake-messageboard"
    }
  };
  var HELD_NOTE = " (held until a Claude account resets; do not restore it)";
  function startHint(platform, service = "openrig") {
    return COMMANDS[service][platform];
  }
  function startHintAll() {
    return PLATFORMS.map((platform) => ({ platform, cmd: startHint(platform) }));
  }

  // sigmashake-openrig/src/state.ts
  var rec = (v) => typeof v === "object" && v !== null && !Array.isArray(v) ? v : {};
  var str = (v) => typeof v === "string" ? v : typeof v === "number" || typeof v === "boolean" ? String(v) : "";
  var num = (v) => typeof v === "number" && Number.isFinite(v) ? v : null;
  var bool = (v) => typeof v === "boolean" ? v : null;
  function summarize(v, max = 240) {
    let text = "";
    if (typeof v === "object" && v !== null && !Array.isArray(v)) {
      text = Object.entries(v).filter(([, x]) => typeof x === "string" || typeof x === "number" || typeof x === "boolean").map(([k, x]) => `${k}=${String(x)}`).join(", ");
    } else if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") {
      text = String(v);
    }
    return text.length > max ? `${text.slice(0, max)}…` : text;
  }
  function parseMesh(raw) {
    const o = rec(raw);
    const runners = (Array.isArray(o.runners) ? o.runners : []).map((r) => {
      const x = rec(r);
      return { name: str(x.name), platform: str(x.platform), status: str(x.status), caps: Array.isArray(x.caps) ? x.caps.map(str) : [] };
    });
    const error = str(o.error);
    return {
      ok: o.ok === true,
      ...error === "" ? {} : { error },
      health: summarize(o.health),
      runners,
      ready: num(o.ready) ?? runners.filter((r) => r.status === "ready" || r.status === "online").length,
      total: num(o.total) ?? runners.length
    };
  }
  function parseCicd(raw) {
    const o = rec(raw);
    const error = str(o.error);
    const out = { ok: o.ok === true, ...error === "" ? {} : { error }, versions: summarize(o.versions) };
    if (typeof o.active === "object" && o.active !== null) {
      const a = rec(o.active);
      out.active = {
        releaseId: str(a.releaseId),
        version: str(a.version),
        phase: str(a.phase),
        conclusion: str(a.conclusion),
        done: bool(a.done),
        startedAt: str(a.startedAt),
        finishedAt: str(a.finishedAt)
      };
    }
    if (typeof o.lifecycle === "object" && o.lifecycle !== null) {
      const l = rec(o.lifecycle);
      out.lifecycle = { healthy: bool(l.healthy), localState: str(l.localState), storeReachable: bool(l.storeReachable), problems: num(l.problems) };
    }
    return out;
  }
  function cicdRedReason(s) {
    if (s.error)
      return s.error;
    if (s.lifecycle?.healthy === false) {
      return `lifecycle not healthy${s.lifecycle.problems !== null ? ` (${s.lifecycle.problems} problem(s))` : ""}`;
    }
    return "cicd reported not ok";
  }

  // sigmashake-openrig/src/ui.ts
  function h(tag, attrs = {}, ...kids) {
    return { tag, attrs, kids };
  }
  function textOf(n) {
    return typeof n === "string" ? n : n.kids.map(textOf).join(" ");
  }
  function mount(doc, n) {
    if (typeof n === "string")
      return doc.createTextNode(n);
    const el = doc.createElement(n.tag);
    for (const [k, v] of Object.entries(n.attrs))
      el.setAttribute(k, v);
    for (const kid of n.kids)
      el.appendChild(mount(doc, kid));
    return el;
  }
  var DAEMON = "http://127.0.0.1:7957";
  function apiBaseFor(pathname) {
    return String(pathname ?? "").startsWith("/plugins/") ? DAEMON : "";
  }
  function pluginTokenOf(cfg) {
    const token = typeof cfg === "object" && cfg !== null ? cfg.token : undefined;
    return typeof token === "string" ? token : "";
  }
  function requestFor(pathname, cfg, path) {
    const token = pluginTokenOf(cfg);
    return {
      url: apiBaseFor(pathname) + path,
      init: { method: "GET", credentials: "omit", headers: token === "" ? {} : { "X-SigmaShake-Token": token } }
    };
  }

  class HttpStatusError extends Error {
    status;
    constructor(status) {
      super(`HTTP ${status}`);
      this.name = "HttpStatusError";
      this.status = status;
    }
  }
  var str2 = (v) => typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
  function queueItems(raw) {
    const list = Array.isArray(raw) ? raw : typeof raw === "object" && raw !== null ? raw.items ?? raw.tasks : [];
    if (!Array.isArray(list))
      return [];
    return list.map((it) => {
      const o = typeof it === "object" && it !== null ? it : {};
      return {
        id: str2(o.id),
        title: str2(o.title),
        status: str2(o.status),
        owner: str2(o.worker) || str2(o.claimed_by) || str2(o.seat)
      };
    });
  }
  var GLYPH = {
    up: "●",
    partial: "◐",
    down: "○",
    ready: "✓",
    starting: "…",
    exited: "–",
    failed: "✗",
    ok: "✓",
    red: "✗"
  };
  function badge(status) {
    return h("span", { class: "badge", "data-status": status }, h("span", { "aria-hidden": "true" }, GLYPH[status] ?? "?"), ` ${status}`);
  }
  function commandsFor(rig) {
    const seat = (rig.seats ?? [])[0]?.id ?? "<seat>";
    const anyHeld = (rig.seats ?? []).some((s) => s.held === true);
    return [
      { label: "Stop and save state", cmd: `rig down ${rig.name} --snapshot` },
      { label: anyHeld ? "Start again (held seats stay held)" : "Start again", cmd: `rig restore ${rig.name}` },
      { label: "Message one seat", cmd: `rig send ${rig.name} ${seat} "<text>"` },
      { label: "Message every seat", cmd: `rig broadcast ${rig.name} "<text>"` },
      { label: "Show the queue", cmd: `rig queue ${rig.name} list` },
      { label: "Mesh and release state", cmd: "rig mesh" },
      { label: "Add a queue item", cmd: `rig queue ${rig.name} create "<title>"` }
    ];
  }
  function dataTable(caption, head, rows) {
    return h("div", { class: "table-wrap", role: "region", "aria-label": caption, tabindex: "0" }, h("table", {}, h("caption", {}, caption), h("thead", {}, h("tr", {}, ...head.map((c) => h("th", { scope: "col" }, c)))), h("tbody", {}, ...rows.map((r) => h("tr", {}, ...r.map((c) => h("td", {}, c)))))));
  }
  function modelText(s) {
    return s.modelApplied === false ? `${s.model} (not applied)` : s.model;
  }
  function runCell(s) {
    if (s.sessionId)
      return h("code", {}, s.sessionId);
    if (s.taskId) {
      const sent = s.dispatchedAtMs ? ` sent ${new Date(s.dispatchedAtMs).toISOString()}` : "";
      return h("span", {}, "task ", h("code", {}, s.taskId), sent);
    }
    return "none yet";
  }
  function seatsTable(rig) {
    const seats = rig.seats ?? [];
    if (seats.length === 0)
      return h("p", {}, "This rig has no seats.");
    return dataTable(`Seats of rig ${rig.name}`, ["Address", "Agent", "Model", "Status", "Host", "Session or task"], seats.map((s) => [
      h("code", {}, s.address),
      s.agent,
      modelText(s),
      h("span", {}, badge(s.status), s.asleep === true ? " (asleep)" : "", s.held === true ? HELD_NOTE : s.error ? ` ${s.error}` : ""),
      s.host ? s.host : "this machine",
      runCell(s)
    ]));
  }
  function blocksTable(rig) {
    const blocks = rig.blocks ?? [];
    if (blocks.length === 0)
      return [];
    return [
      h("h3", {}, "Blocked tasks"),
      dataTable(`Blocked tasks of rig ${rig.name}`, ["Task", "Seat", "Reason", "Since"], blocks.map((b) => [h("code", {}, b.task), b.seat, b.reason, b.at]))
    ];
  }
  function edgesTable(rig) {
    const edges = rig.edges ?? [];
    if (edges.length === 0)
      return h("p", {}, "This rig has no edges.");
    return dataTable(`Edges of rig ${rig.name}`, ["From", "Relation", "To"], edges.map((e) => [e.from, e.kind, e.to]));
  }
  function queueTable(v) {
    if (v.queue === null)
      return h("p", { class: "note" }, "The queue is not available. The rig has no mailbox swarm, or the mailbox service is down.");
    if (v.queue.length === 0)
      return h("p", {}, "The queue is empty.");
    return dataTable(`Queue of rig ${v.rig.name}`, ["Id", "Title", "Status", "Owner"], v.queue.map((q) => [h("code", {}, q.id), q.title, q.status || "unknown", q.owner || "none"]));
  }
  function copyRow(c) {
    return h("li", {}, h("span", { class: "cmd-label" }, `${c.label}: `), h("code", {}, c.cmd), " ", h("button", { type: "button", "data-copy": c.cmd, "aria-label": `Copy command: ${c.cmd}` }, "Copy"));
  }
  function renderRig(v) {
    const { rig } = v;
    const id = `rig-${rig.name}`;
    return h("section", { class: "rig", "aria-labelledby": id }, h("h2", { id }, `${rig.name} `, badge(rig.status)), h("p", {}, rig.goal === "" || rig.goal === undefined ? "No goal set." : `Goal: ${rig.goal}`), h("p", { class: "note" }, `Created ${rig.createdAt}${rig.swarm ? `. Queue swarm: ${rig.swarm}` : ""}`), h("h3", {}, "Seats"), seatsTable(rig), h("h3", {}, "Edges"), edgesTable(rig), h("h3", {}, "Queue"), queueTable(v), ...blocksTable(rig), h("h3", {}, "Commands"), h("p", { class: "note" }, "This page only reads state. Run these in a terminal. In the monorepo, `rig` is `bun run openrig:cli`."), h("ul", { class: "cmds" }, ...commandsFor(rig).map(copyRow)));
  }
  function renderMesh(m) {
    if (m === null)
      return h("section", { class: "notice", role: "alert", "aria-labelledby": "mesh-h" }, h("h2", { id: "mesh-h" }, "Mesh ", badge("red")), h("p", {}, "The mesh state could not be read from the daemon. Run `rig mesh` in a terminal."));
    const head = h("h2", { id: "mesh-h" }, "Mesh ", badge(m.ok ? "ok" : "red"));
    const lines = [];
    if (!m.ok)
      lines.push(h("p", {}, `The mesh is not healthy: ${m.error ?? "the daemon reported not ok"}`));
    if (m.health)
      lines.push(h("p", { class: "note" }, `Health: ${m.health}`));
    lines.push(m.runners.length === 0 ? h("p", {}, "The mesh lists no runners.") : dataTable(`Mesh runners, ${m.ready} of ${m.total} ready`, ["Runner", "Platform", "Status", "Capabilities"], m.runners.map((r) => [r.name, r.platform || "unknown", r.status || "unknown", r.caps.join(", ") || "none"])));
    return h("section", m.ok ? { class: "rig", "aria-labelledby": "mesh-h" } : { class: "notice", role: "alert", "aria-labelledby": "mesh-h" }, head, ...lines);
  }
  function yn(v, yes, no) {
    return v === null ? "unknown" : v ? yes : no;
  }
  function lifecycleLine(l) {
    const problems = l.problems ? ` Problems: ${l.problems}.` : "";
    return h("p", {}, `Lifecycle: ${yn(l.healthy, "healthy", "not healthy")}. Local state: ${l.localState || "unknown"}. Store: ${yn(l.storeReachable, "reachable", "not reachable")}.${problems}`);
  }
  function releaseState(a) {
    if (a.done === null)
      return "unknown";
    return a.done ? `done: ${a.conclusion || "no conclusion"}` : "running";
  }
  function activeTable(a) {
    return dataTable("Active release", ["Release", "Version", "Phase", "State", "Started", "Finished"], [[h("code", {}, a.releaseId || "unknown"), a.version || "unknown", a.phase || "unknown", releaseState(a), a.startedAt || "none", a.finishedAt || "none"]]);
  }
  function releaseLines(c) {
    const lines = [];
    if (!c.ok)
      lines.push(h("p", {}, `The release service is not healthy: ${cicdRedReason(c)}`));
    if (c.lifecycle)
      lines.push(lifecycleLine(c.lifecycle));
    if (c.active)
      lines.push(activeTable(c.active));
    else if (c.ok)
      lines.push(h("p", {}, "No release is running."));
    if (c.versions)
      lines.push(h("p", { class: "note" }, `Versions: ${c.versions}`));
    return lines;
  }
  function renderCicd(c) {
    if (c === null)
      return h("section", { class: "notice", role: "alert", "aria-labelledby": "cicd-h" }, h("h2", { id: "cicd-h" }, "Release ", badge("red")), h("p", {}, "The release state could not be read from the daemon. Run `rig cicd` in a terminal."));
    const head = h("h2", { id: "cicd-h" }, "Release ", badge(c.ok ? "ok" : "red"));
    return h("section", c.ok ? { class: "rig", "aria-labelledby": "cicd-h" } : { class: "notice", role: "alert", "aria-labelledby": "cicd-h" }, head, ...releaseLines(c));
  }
  function offlineHint(platform) {
    if (platform !== undefined)
      return [h("p", {}, `openrig daemon not reachable — run \`${startHint(platform)}\``)];
    const names = { linux: "Linux", darwin: "macOS", win32: "Windows" };
    return [
      h("p", {}, "openrig daemon not reachable — start it with the command for your system:"),
      h("ul", { class: "cmds" }, ...startHintAll().map((x) => copyRow({ label: names[x.platform], cmd: x.cmd })))
    ];
  }
  function renderState(s) {
    if (s.kind === "connecting")
      return h("p", {}, "Connecting to the openrig daemon…");
    if (s.kind === "offline") {
      return h("section", { class: "notice", role: "alert" }, h("h2", {}, "The openrig daemon is not reachable"), ...offlineHint(s.platform), h("p", { class: "note" }, `The page looks for it at ${DAEMON} and tries again by itself.`));
    }
    if (s.kind === "refused")
      return refusedNotice();
    const empty = h("section", { class: "notice" }, h("h2", {}, "No rigs yet"), h("p", {}, "A rig is a team of Claude Code seats. Start one from a spec:"), h("ul", { class: "cmds" }, copyRow({ label: "Start the mono wave rig", cmd: "rig up sigmashake-openrig/specs/mono-wave.yaml" })));
    return h("div", {}, ...s.rigs.length === 0 ? [empty] : s.rigs.map(renderRig), renderMesh(s.mesh), renderCicd(s.cicd));
  }
  function refusedNotice() {
    return h("section", { class: "notice", role: "alert" }, h("h2", {}, "The openrig daemon refused the plugin token"), h("p", {}, "Reload this page. If it stays, check that ssg serve and openrigd read the same dashboard.token (SIGMASHAKE_HOME)."), h("p", { class: "note" }, `The page looks for the daemon at ${DAEMON} and tries again by itself.`));
  }
  function hostConfig() {
    return typeof window === "undefined" ? undefined : window.__SSG_PLUGIN_CONFIG__;
  }
  async function getJson(path, allow503 = false) {
    const { url, init } = requestFor(location.pathname, hostConfig(), path);
    const res = await fetch(url, { ...init, signal: AbortSignal.timeout(5000) });
    if (!res.ok && !(allow503 && res.status === 503))
      throw new HttpStatusError(res.status);
    const body = await res.json();
    return res.ok ? body : { ...typeof body === "object" && body !== null ? body : {}, ok: false };
  }
  function platformFromHealth(body) {
    return platformOf(typeof body === "object" && body !== null ? body.platform : undefined);
  }
  async function daemonPlatform() {
    try {
      return platformFromHealth(await getJson("/healthz"));
    } catch {
      return;
    }
  }
  async function load(known) {
    let rigs;
    try {
      rigs = (await getJson("/api/rigs")).rigs ?? [];
    } catch (err) {
      if (err instanceof HttpStatusError && (err.status === 401 || err.status === 403))
        return { kind: "refused" };
      return known === undefined ? { kind: "offline" } : { kind: "offline", platform: known };
    }
    const [views, mesh, cicd, platform] = await Promise.all([
      Promise.all(rigs.map(async (rig) => {
        try {
          return { rig, queue: queueItems(await getJson(`/api/rigs/${encodeURIComponent(rig.name)}/queue`)) };
        } catch {
          return { rig, queue: null };
        }
      })),
      getJson("/api/mesh", true).then(parseMesh, () => null),
      getJson("/api/cicd", true).then(parseCicd, () => null),
      daemonPlatform()
    ]);
    const os = platform ?? known;
    return os === undefined ? { kind: "ready", rigs: views, mesh, cicd } : { kind: "ready", rigs: views, mesh, cicd, platform: os };
  }
  function paintView(doc, view, s) {
    const focused = doc.activeElement?.getAttribute("data-copy") ?? null;
    view.replaceChildren(mount(doc, renderState(s)));
    if (focused === null)
      return;
    for (const b of Array.from(view.querySelectorAll("button[data-copy]"))) {
      if (b.getAttribute("data-copy") === focused)
        b.focus();
    }
  }
  function liveText(s, prevKey) {
    if (s.kind === "offline")
      return "Daemon offline. Trying again.";
    if (s.kind === "refused")
      return "Daemon refused the plugin token. Reload the page.";
    if (s.kind === "ready")
      return prevKey.startsWith('{"kind":"ready"') ? undefined : "Live";
    return;
  }
  function announce(live, s, prev) {
    const text = liveText(s, prev);
    if (text !== undefined)
      live.textContent = text;
  }
  function copyFromClick(ev, live) {
    const el = ev.target instanceof Element ? ev.target.closest("button[data-copy]") : null;
    const cmd = el?.getAttribute("data-copy");
    if (cmd === null || cmd === undefined)
      return;
    navigator.clipboard.writeText(cmd).then(() => live.textContent = `Copied: ${cmd}`, () => live.textContent = "Copy failed. Select the command text and copy it by hand.");
  }
  function boot(doc) {
    const view = doc.getElementById("view");
    const live = doc.getElementById("live");
    if (view === null || live === null)
      return;
    let last = "";
    let platform;
    const render = (s) => {
      const key = JSON.stringify(s);
      if (key === last)
        return;
      const prev = last;
      last = key;
      paintView(doc, view, s);
      announce(live, s, prev);
    };
    const refresh = async () => {
      const s = await load(platform);
      if (s.kind === "ready")
        platform = s.platform;
      render(s);
    };
    view.addEventListener("click", (ev) => copyFromClick(ev, live));
    render({ kind: "connecting" });
    refresh();
    setInterval(() => void refresh(), 1e4);
  }
  if (typeof document !== "undefined")
    boot(document);
})();
