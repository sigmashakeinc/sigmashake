import DesktopBridge, { DesktopView } from "desktopview";
import type { SetupRPC, SetupStatus } from "../../bun/rpc-types";
import { setupProtectionState } from "./protection-state";
import { statusOfReply } from "./startup-reply";

const HELP: Record<string, string> = {
  "ssg-not-found":
    "The ssg governance binary is missing from this install. Reinstall SigmaShake Desktop from the signed installer (it bundles ssg), then click Retry.",
  "daemon-failed":
    "The governance service didn't start. The log usually has the cause — port already in use or a corrupt rule database. From a terminal, run: ssg probe onboard — it prints a single JSON verdict with a copy-pasteable next step.",
  "window-failed":
    "The governance service started but the dashboard window failed to open. This usually means the WebView2 runtime (Windows) or system webview is missing or broken. Try: (1) Reinstall the WebView2 runtime from Microsoft, (2) Reinstall SigmaShake Desktop, then click Retry. Click 'Copy details' to send us the diagnostic.",
};

let hostLane: { os: string; lane: string } | null = null;
let laneSettled = false;
const LANE_WAIT_MS = 1500;
let laneResolve: () => void = () => {};
const laneReady = new Promise<void>((resolve) => {
  laneResolve = resolve;
});

function settleLane(answer: unknown) {
  const a = answer as { os?: unknown; lane?: unknown } | null | undefined;
  if (a && typeof a.os === "string" && typeof a.lane === "string") {
    hostLane = { os: a.os, lane: a.lane };
  }
  if (laneSettled) return;
  laneSettled = true;
  laneResolve();
}

function whenLaneSettled(run: () => void) {
  if (laneSettled) run();
  else void laneReady.then(run);
}

declare const __SSG_MAS_BUNDLE__: boolean | undefined;

function masBundleDefine(): boolean {
  return typeof __SSG_MAS_BUNDLE__ !== "undefined" && __SSG_MAS_BUNDLE__ === true;
}

function isMacAppStore(): boolean {
  if (hostLane === null) return masBundleDefine();
  return hostLane.os === "mac" && hostLane.lane === "mas";
}

function hostOS(): "mac" | "windows" | "linux" {
  const ua = typeof navigator !== "undefined" ? navigator.userAgent : "";
  if (/Mac/i.test(ua)) return "mac";
  if (/Win/i.test(ua)) return "windows";
  return "linux";
}

const GENERIC_SPAWN_HELP =
  "The ssg governance binary could not be launched. Make sure it is executable and not blocked by a security policy, then click Retry. Click 'Copy details' to send us the diagnostic.";

function daemonSpawnHelp(): string {
  switch (hostOS()) {
    case "windows":
      if (typeof __SSG_MAS_BUNDLE__ === "undefined" || !__SSG_MAS_BUNDLE__) {
        return "Windows refused to start ssg.exe. The most common cause is antivirus (Windows Defender / corporate AV) quarantining the unsigned binary on first launch. Try: (1) Add the SigmaShake install folder to your antivirus exclusions, (2) Reinstall SigmaShake Desktop, then click Retry. Click 'Copy details' to send us the diagnostic.";
      }
      return GENERIC_SPAWN_HELP;
    case "mac": {
      const sent = (window as unknown as { __SSG_SPAWN_HELP__?: unknown }).__SSG_SPAWN_HELP__;
      if (typeof sent === "string" && sent && !isMacAppStore()) return sent;
      if (isMacAppStore()) {
        return "macOS refused to start the ssg binary. Reinstall SigmaShake Desktop from the App Store, then click Retry. If the problem stays, contact support at https://sigmashake.com/support. Click 'Copy details' to send us the diagnostic.";
      }
      return "macOS refused to start the ssg binary. Reinstall SigmaShake Desktop, then click Retry. Click 'Copy details' to send us the diagnostic.";
    }
    default:
      return GENERIC_SPAWN_HELP;
  }
}

const STEP_ORDER = ["resolving", "starting-daemon", "ready"] as const;
type StepName = (typeof STEP_ORDER)[number];

const rpc = DesktopView.defineRPC<SetupRPC>({
  maxRequestTime: 5000,
  handlers: {
    requests: {},
    messages: {
      setupStatus: (payload) => whenLaneSettled(() => applyStatus(payload)),
    },
  },
});

const view = new DesktopBridge.DesktopView({ rpc });

function after(ms: number, fn: () => void): () => void {
  const c = new AbortController();
  AbortSignal.timeout(Math.max(0, ms)).addEventListener("abort", () => fn(), {
    once: true,
    signal: c.signal,
  });
  return () => c.abort();
}

function readHostLane() {
  const bound = after(LANE_WAIT_MS, () => settleLane(null));
  const request = view.rpc?.request as
    | Record<string, (params: object) => Promise<unknown>>
    | undefined;
  let read: Promise<unknown>;
  try {
    read = request?.getHostLane?.({}) ?? Promise.reject(new Error("no getHostLane"));
  } catch (err) {
    read = Promise.reject(err);
  }
  void read.then(
    (answer) => {
      bound();
      settleLane(answer);
    },
    () => {
      bound();
      settleLane(null);
    },
  );
}
readHostLane();

function el<T extends HTMLElement = HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

let terminal = false;
let lastDetail = "";
let seatbelt: (() => void) | null = null;

function armSeatbelt(ms: number) {
  if (seatbelt) seatbelt();
  seatbelt = after(ms, () => {
    if (!terminal) {
      applyStatus({
        status: "error",
        stage: "daemon-failed",
        message: `Startup timed out after ${Math.round(ms / 1000)}s. Check the log for details.`,
      });
    }
  });
}

function setActiveStep(stage: StepName) {
  const idx = STEP_ORDER.indexOf(stage);
  document.querySelectorAll<HTMLElement>(".steps li").forEach((li, i) => {
    if (i < idx) {
      li.dataset.done = "1";
      delete li.dataset.active;
    } else if (i === idx) {
      li.dataset.active = "1";
      delete li.dataset.done;
    } else {
      delete li.dataset.active;
      delete li.dataset.done;
    }
  });
}

function setProgress(percent: number | null) {
  const bar = el("progress-bar");
  const root = el("progress");
  if (percent === null) {
    bar.style.transform = "";
    root.removeAttribute("aria-valuenow");
  } else {
    const clamped = Math.max(0, Math.min(100, percent));
    bar.style.transform = `scaleX(${clamped / 100})`;
    root.setAttribute("aria-valuenow", String(clamped));
  }
}

function paintProtection(payload: SetupStatus) {
  const protection = setupProtectionState(payload);
  const chip = el("protection-chip");
  chip.textContent = protection.label;
  chip.dataset.tone = protection.tone;
  el("status-next").textContent = protection.nextAction;
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 / 1024).toFixed(1)} MiB`;
}

export function applyStatus(payload: SetupStatus) {
  paintProtection(payload);
  const state =
    payload.status === "error" ? "error" : payload.status === "ready" ? "ready" : "loading";
  document.body.dataset.state = state;
  el("error-detail").hidden = state !== "error";

  if (payload.status === "resolving") {
    el("title").textContent = "Starting up";
    el("stage").textContent = "Locating governance binary…";
    setActiveStep("resolving");
    setProgress(null);
    return;
  }

  if (payload.status === "downloading-ssg") {
    el("title").textContent = "Downloading ssg";
    const detail = payload.bytes ? ` · ${formatBytes(payload.bytes)}` : "";
    el("stage").textContent = `${payload.percent ?? 0}%${detail}`;
    setActiveStep("resolving");
    setProgress(payload.percent ?? 0);
    armSeatbelt(180_000);
    return;
  }

  if (payload.status === "starting-daemon") {
    el("title").textContent = "Starting up";
    el("stage").textContent = "Starting governance service…";
    setActiveStep("starting-daemon");
    setProgress(null);
    armSeatbelt(60_000);
    return;
  }

  if (payload.status === "ready") {
    terminal = true;
    el("title").textContent = "Ready";
    el("stage").textContent = "Opening dashboard…";
    setActiveStep("ready");
    setProgress(100);
    return;
  }

  if (payload.status === "error") {
    terminal = true;
    el("title").textContent = "Startup failed";
    el("stage").textContent =
      payload.stage === "ssg-not-found"
        ? "Governance binary missing"
        : payload.stage === "daemon-spawn-failed"
          ? hostOS() === "windows"
            ? "ssg.exe could not be launched"
            : "ssg could not be launched"
          : payload.stage === "window-failed"
            ? "Dashboard window failed to open"
            : "Service failed to start";
    el("error-help").textContent =
      payload.stage === "daemon-spawn-failed"
        ? daemonSpawnHelp()
        : (HELP[payload.stage] ?? HELP["daemon-failed"]!);
    lastDetail = payload.message || "";
    el("error-trace").textContent = lastDetail || "(no details available)";
    el<HTMLElement>("error-trace").hidden = false;
    el("error-detail").hidden = false;
    const retry = el<HTMLButtonElement>("btn-retry");
    retry.hidden = false;
    retry.disabled = false;
    el<HTMLButtonElement>("btn-copy").hidden = !lastDetail;
    return;
  }
}

el<HTMLButtonElement>("btn-retry").addEventListener("click", () => {
  terminal = false;
  document.body.dataset.state = "loading";
  el("title").textContent = "Retrying...";
  el("stage").textContent = "";
  el("error-detail").hidden = true;
  const retry = el<HTMLButtonElement>("btn-retry");
  retry.disabled = true;
  retry.hidden = true;
  el<HTMLButtonElement>("btn-copy").hidden = true;
  document.querySelectorAll<HTMLElement>(".steps li").forEach((li) => {
    delete li.dataset.active;
    delete li.dataset.done;
  });
  void view.rpc!.request.retryStartup({});
  armSeatbelt(30_000);
});

el<HTMLButtonElement>("btn-log").addEventListener("click", () => {
  void view.rpc!.request.openStartupLog({});
});

el<HTMLButtonElement>("btn-copy").addEventListener("click", () => {
  if (!lastDetail) return;
  void navigator.clipboard?.writeText(lastDetail).catch(() => {});
  const btn = el<HTMLButtonElement>("btn-copy");
  const original = btn.textContent;
  btn.textContent = "Copied ✓";
  after(1500, () => {
    btn.textContent = original;
  });
});

armSeatbelt(30_000);

view
  .rpc!.request.getStartupStatus({})
  .then((reply) => {
    const current = statusOfReply(reply);
    if (current) applyStatus(current);
  })
  .catch(() => {});

view
  .rpc!.request.getAppInfo({})
  .then(({ version }) => {
    el("version").textContent = `v${version}`;
  })
  .catch(() => {});
