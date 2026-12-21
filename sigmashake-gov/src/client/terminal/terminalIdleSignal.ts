import { attachScheduler } from "./attachScheduler";
import { terminalIdleMessage, type TerminalIdleMessage } from "./terminalIdleBridge";
import { pendingDropUploads } from "./terminalDrop";
import { heldInputCount } from "./terminalInputQueue";
import { documentHidden, setRepeat, startVisiblePoll, type InputTarget } from "./visiblePoll";

export { startVisiblePoll, type VisiblePollDeps } from "./visiblePoll";

export const IDLE_POLL_MS = 500;
export const IDLE_INPUT_POST_GAP_MS = 250;

export function isTerminalBusy(state: {
  held: number;
  pending: number;
  composing: boolean;
  editing?: boolean;
  uploads?: number;
  modal?: boolean;
}): boolean {
  return (
    state.held > 0 ||
    state.pending > 0 ||
    state.composing ||
    state.editing === true ||
    (state.uploads ?? 0) > 0 ||
    state.modal === true
  );
}

const MODAL_SELECTOR = '[role="dialog"], [role="alertdialog"], [aria-modal="true"]';

export function isModalOpen(
  doc: { querySelector(selector: string): unknown } | null | undefined,
): boolean {
  if (doc == null) return false;
  try {
    return doc.querySelector(MODAL_SELECTOR) != null;
  } catch {
    return true;
  }
}

export interface FocusLike {
  tagName?: string;
  isContentEditable?: boolean;
  classList?: { contains(name: string): boolean };
  getAttribute?: (name: string) => string | null;
}

export function isEditingField(el: FocusLike | null | undefined): boolean {
  if (el == null) return false;
  if (el.classList?.contains("xterm-helper-textarea") === true) return false;
  if (TEXT_TAGS.has((el.tagName ?? "").toUpperCase())) return true;
  return hasEditableContent(el);
}

const TEXT_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

function hasEditableContent(el: FocusLike): boolean {
  if (el.isContentEditable === true) return true;
  const ce = el.getAttribute?.("contenteditable");
  return ce != null && ce !== "false";
}

function modalInDoc(): boolean {
  return isModalOpen(typeof document === "undefined" ? null : document);
}

function focusInField(): boolean {
  return isEditingField(
    typeof document === "undefined" ? null : (document.activeElement as FocusLike | null),
  );
}

export interface IdleReporterDeps {
  doc: InputTarget;
  post: (message: TerminalIdleMessage) => void;
  now: () => number;
  held: () => number;
  pending: () => number;
  editing: () => boolean;
  uploads: () => number;
  modal: () => boolean;
  every: (fn: () => void, ms: number) => () => void;
  hidden: () => boolean;
}

function postToParent(message: TerminalIdleMessage): void {
  if (window.parent === window) return;
  try {
    window.parent.postMessage(message, "*");
  } catch {
  }
}

const INPUT_EVENTS = ["keydown", "paste", "drop", "pointerup"] as const;
const COMPOSE_EVENTS = ["compositionstart", "compositionupdate", "compositionend"] as const;

interface IdleState {
  composing: boolean;
  lastInputAt: number;
  postedBusy: boolean | null;
  postedInputAt: number;
  lastUploads: number;
}

function defaultIdleDeps(): Omit<IdleReporterDeps, "doc"> {
  return {
    post: postToParent,
    now: () => Date.now(),
    held: heldInputCount,
    pending: () => attachScheduler.pendingCount(),
    editing: focusInField,
    uploads: pendingDropUploads,
    modal: modalInDoc,
    every: setRepeat,
    hidden: documentHidden,
  };
}

function resolveIdleDeps(overrides: Partial<IdleReporterDeps>): IdleReporterDeps {
  const base = defaultIdleDeps();
  const picked: Partial<IdleReporterDeps> = {};
  for (const key of Object.keys(base) as Array<keyof typeof base>) {
    Object.assign(picked, {[key]: overrides[key] ?? base[key]});
  }
  return {...base, ...picked, doc: overrides.doc ?? document};
}

function shouldPostIdle(busyChanged: boolean, st: IdleState, now: number): boolean {
  if (!busyChanged && st.lastInputAt === st.postedInputAt) return false;
  return busyChanged || now - st.postedInputAt >= IDLE_INPUT_POST_GAP_MS;
}

function reportIdle(deps: IdleReporterDeps, st: IdleState): void {
  const now = deps.now();
  const uploads = deps.uploads();
  if (st.lastUploads > 0 && uploads === 0) st.lastInputAt = now;
  st.lastUploads = uploads;
  const busy = isTerminalBusy({
    held: deps.held(),
    pending: deps.pending(),
    composing: st.composing,
    editing: deps.editing(),
    uploads,
    modal: deps.modal(),
  });
  const busyChanged = busy !== st.postedBusy;
  if (!shouldPostIdle(busyChanged, st, now)) return;
  const message = terminalIdleMessage(busy, now - st.lastInputAt);
  if (message === null) return;
  st.postedBusy = busy;
  st.postedInputAt = st.lastInputAt;
  deps.post(message);
}

export function startTerminalIdleReporter(
  overrides: Partial<IdleReporterDeps> = {},
): () => void {
  const deps = resolveIdleDeps(overrides);
  const st: IdleState = {
    composing: false,
    lastInputAt: deps.now(),
    postedBusy: null,
    postedInputAt: -1,
    lastUploads: 0,
  };
  const report = (): void => reportIdle(deps, st);

  const onInput = (): void => {
    st.lastInputAt = deps.now();
    report();
  };
  const onCompose = (event?: unknown): void => {
    const type = (event as { type?: string } | undefined)?.type;
    if (type === "compositionstart") st.composing = true;
    else if (type === "compositionend") st.composing = false;
    onInput();
  };

  const onFocus = (): void => report();
  for (const t of INPUT_EVENTS) deps.doc.addEventListener(t, onInput, true);
  for (const t of COMPOSE_EVENTS) {
    deps.doc.addEventListener(t, onCompose as () => void, true);
  }
  deps.doc.addEventListener("focusin", onFocus, true);
  const stopTimer = startVisiblePoll(report, IDLE_POLL_MS, deps);
  report();

  return () => {
    stopTimer();
    for (const t of INPUT_EVENTS) deps.doc.removeEventListener(t, onInput, true);
    for (const t of COMPOSE_EVENTS) {
      deps.doc.removeEventListener(t, onCompose as () => void, true);
    }
    deps.doc.removeEventListener("focusin", onFocus, true);
    st.composing = false;
    st.postedBusy = null;
    report();
  };
}
