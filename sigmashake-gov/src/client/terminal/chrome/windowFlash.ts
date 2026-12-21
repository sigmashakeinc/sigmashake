export type FlashState = "none" | "needs-response" | "finished";

const FLASH_INTERVAL_MS = 900;

const MARKERS: Record<Exclude<FlashState, "none">, string> = {
  "needs-response": "● Agent needs you",
  finished: "✓ Agent finished",
};

export function flashTitle(
  baseTitle: string,
  state: FlashState,
  phase: boolean,
): string {
  if (state === "none") return baseTitle;
  return phase ? `${MARKERS[state]} — ${baseTitle}` : baseTitle;
}

function pageIsHidden(): boolean {
  if (typeof document === "undefined") return true;
  if (document.hidden) return true;
  if (typeof document.hasFocus === "function" && !document.hasFocus()) {
    return true;
  }
  return false;
}

let originalTitle: string | null = null;
let intervalId: ReturnType<typeof setInterval> | null = null;
let phase = false;
let currentState: FlashState = "none";
let listenersAttached = false;

function onVisibilityOrFocusChange(): void {
  if (intervalId !== null && !pageIsHidden()) {
    stopWindowFlash();
  }
}

function attachListeners(): void {
  if (listenersAttached || typeof document === "undefined") return;
  document.addEventListener("visibilitychange", onVisibilityOrFocusChange);
  if (typeof window !== "undefined") {
    window.addEventListener("focus", onVisibilityOrFocusChange);
  }
  listenersAttached = true;
}

function detachListeners(): void {
  if (!listenersAttached) return;
  if (typeof document !== "undefined") {
    document.removeEventListener("visibilitychange", onVisibilityOrFocusChange);
  }
  if (typeof window !== "undefined") {
    window.removeEventListener("focus", onVisibilityOrFocusChange);
  }
  listenersAttached = false;
}

function tick(): void {
  if (typeof document === "undefined" || originalTitle === null) return;
  if (!pageIsHidden()) {
    stopWindowFlash();
    return;
  }
  phase = !phase;
  document.title = flashTitle(originalTitle, currentState, phase);
}

export function stopWindowFlash(): void {
  if (intervalId !== null) {
    clearInterval(intervalId);
    intervalId = null;
  }
  detachListeners();
  if (typeof document !== "undefined" && originalTitle !== null) {
    document.title = originalTitle;
  }
  originalTitle = null;
  phase = false;
  currentState = "none";
}

export function startWindowFlash(state: FlashState): void {
  if (typeof document === "undefined") return;
  if (state === "none") {
    stopWindowFlash();
    return;
  }
  if (!pageIsHidden()) {
    stopWindowFlash();
    return;
  }
  currentState = state;
  if (intervalId !== null) return;
  originalTitle = document.title;
  attachListeners();
  phase = true;
  document.title = flashTitle(originalTitle, currentState, phase);
  intervalId = setInterval(tick, FLASH_INTERVAL_MS);
}
