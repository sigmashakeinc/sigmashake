const config = window.__SSG_PLUGIN_CONFIG__ || {};
const POLL_MS = 5000;

if (config.theme) document.documentElement.dataset.theme = config.theme;

function pluginId() {
  if (config.id) return config.id;
  const match = /^\/plugins\/([a-z0-9-]+)/.exec(location.pathname);
  return match ? match[1] : "";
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

function setText(id, text, hidden) {
  const node = document.getElementById(id);
  if (!node) return;
  node.textContent = text;
  node.hidden = hidden === true || text === "";
}

async function fetchAvailability() {
  if (!config.token) return { kind: "no-token" };
  try {
    const response = await fetch(govUrl("/api/json/agentic/availability"), {
      cache: "no-store",
      headers: { "X-SigmaShake-Token": config.token },
      signal: timeoutSignal(),
    });
    if (!response.ok) return { kind: "gov-down" };
    const body = await response.json();
    const plugin = (body.plugins || []).find((p) => p.id === pluginId());
    return plugin ? { kind: "ok", plugin } : { kind: "unknown-plugin" };
  } catch {
    return { kind: "gov-down" };
  }
}

const MESSAGE = {
  "no-token": ["error", "This page has no credential.", "Reload the page."],
  "gov-down": [
    "no answer",
    "The dashboard server does not answer.",
    "Wait a moment, then reload the page.",
  ],
  "unknown-plugin": ["error", "This plugin is not in the availability table.", ""],
};

function describe(result) {
  if (result.kind !== "ok") return [...MESSAGE[result.kind].slice(0, 2), "", MESSAGE[result.kind][2]];
  const { plugin } = result;
  const name = plugin.name || pluginId();
  if (plugin.state === "not-available")
    return [
      "not available on this OS",
      `${name} is not available on this OS.`,
      plugin.reason ? `Reason: ${plugin.reason}.` : "",
      "No action is needed. The other pages of the dashboard work as usual.",
    ];
  if (plugin.state === "not-running")
    return [
      "not running",
      `${name} is not running. Run ssg devkit install to install and start it.`,
      plugin.reason ? `${plugin.reason}.` : "",
      "",
    ];
  return [
    "ready",
    `${name} runs on this host${plugin.port ? ` at 127.0.0.1:${plugin.port}` : ""}.`,
    "",
    "",
  ];
}

function render(result) {
  const [pill, summary, reason, next] = describe(result);
  const name = result.plugin?.name;
  if (name) {
    setText("name", name);
    document.title = name;
  }
  const state = document.getElementById("state");
  if (state) {
    state.textContent = pill;
    state.className = `pill ${pill === "ready" ? "ok" : "warn"}`;
  }
  setText("summary", summary);
  setText("reason", reason);
  setText("next", next);
  setText("live", `${summary} ${reason}`.trim());
}

function after(ms, fn) {
  const ctl = new AbortController();
  AbortSignal.timeout(Math.max(0, ms)).addEventListener("abort", () => fn(), {
    once: true,
    signal: ctl.signal,
  });
  return () => ctl.abort();
}

async function tick() {
  const result = await fetchAvailability();
  render(result);
  if (result.kind === "ok" && result.plugin.state === "not-available" && !result.plugin.port) return;
  after(POLL_MS, tick);
}

tick();
