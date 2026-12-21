export interface InputTarget {
  addEventListener(type: string, fn: () => void, capture: boolean): void;
  removeEventListener(type: string, fn: () => void, capture: boolean): void;
}

export function setRepeat(fn: () => void, ms: number): () => void {
  const id = setInterval(fn, ms);
  return () => clearInterval(id);
}

export interface VisiblePollDeps {
  doc: InputTarget;
  every: (fn: () => void, ms: number) => () => void;
  hidden: () => boolean;
}

export function documentHidden(): boolean {
  return typeof document !== "undefined" && document.hidden === true;
}

const NO_DOC: InputTarget = {addEventListener: () => undefined, removeEventListener: () => undefined};

function defaultVisiblePollDeps(overrides: Partial<VisiblePollDeps>): VisiblePollDeps {
  return {
    doc: overrides.doc ?? (typeof document === "undefined" ? NO_DOC : document),
    every: overrides.every ?? setRepeat,
    hidden: overrides.hidden ?? documentHidden,
  };
}

export function startVisiblePoll(
  tick: () => void,
  ms: number,
  overrides: Partial<VisiblePollDeps> = {},
): () => void {
  const deps = defaultVisiblePollDeps(overrides);
  let stopTimer: (() => void) | null = null;
  const pause = (): void => {
    stopTimer?.();
    stopTimer = null;
  };
  const resume = (): void => {
    stopTimer ??= deps.every(tick, ms);
  };
  const onVisibility = (): void => {
    if (deps.hidden()) {
      pause();
      return;
    }
    resume();
    tick();
  };
  deps.doc.addEventListener("visibilitychange", onVisibility, false);
  if (!deps.hidden()) resume();
  return () => {
    deps.doc.removeEventListener("visibilitychange", onVisibility, false);
    pause();
  };
}

