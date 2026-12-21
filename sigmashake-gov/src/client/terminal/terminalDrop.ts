import { after } from "../lib/timers";
import { csrfHeaders } from "../lib/csrf";
import { decodeApiResponse } from "./apiResult";
import { isXtermOpened } from "./lazyXtermOpen";

export const MAX_DROP_BYTES = 20 * 1024 * 1024;
export const MSG_UPLOADING = "Uploading file…";
export const MSG_TOO_LARGE = "File is larger than 20 MB";
export const MSG_BAD_SAVED_PATH = "The saved file path cannot be attached";
export const MSG_NO_SESSION = "Terminal is not connected yet; try again in a moment";

export const MAX_ATTACH_PATH_CHARS = 4096;

const REJECT_PATH_PATTERNS: readonly RegExp[] = [
  /[\x00-\x1f\x7f-\x9f\u200e\u200f\u202a-\u202e\u2066-\u2069]/,
  /\.\./,
  /:\/\//,
];
const WINDOWS_DRIVE_PATH = /^[A-Za-z]:[\\/]/;
const URL_SCHEME = /^[a-z][a-z0-9+.-]*:/i;

export function isAttachablePath(path: string): boolean {
  if (path.length === 0 || path.length > MAX_ATTACH_PATH_CHARS) return false;
  if (REJECT_PATH_PATTERNS.some((re) => re.test(path))) return false;
  const bare = path.replace(/^"(.*)"$/, "$1");
  if (bare.length === 0) return false;
  return WINDOWS_DRIVE_PATH.test(bare) || !URL_SCHEME.test(bare);
}

function unopenedPasteBytes(term: TerminalDropTerm, text: string): string {
  const bracket =
    term.modes?.bracketedPasteMode === true && term.options?.ignoreBracketedPasteMode !== true;
  return bracket ? `\x1b[200~${text}\x1b[201~` : text;
}

export function deliverSaved(
  term: TerminalDropTerm,
  text: string,
  savedPath: string,
  needSpace: boolean,
): boolean {
  if (!isAttachablePath(text)) return false;
  term.scrollToBottom?.();
  if (needSpace) term.input(" ", true);
  if (!STILL_IMAGE_PATH.test(savedPath)) term.input(text, true);
  else if (isXtermOpened(term)) term.paste(text);
  else term.input(unopenedPasteBytes(term, text), true);
  return true;
}

const STILL_IMAGE_PATH = /\.(?:png|jpe?g|webp)$/i;

const PANE_DND_TYPES = ["application/x-ghostmux-window", "application/x-ghostmux-pane"];

export interface TerminalDropTerm {
  paste(data: string): void;
  focus(): void;
  input(data: string, wasUserInput?: boolean): void;
  scrollToBottom?(): void;
  readonly element?: unknown;
  readonly modes?: { readonly bracketedPasteMode: boolean };
  readonly options?: { readonly ignoreBracketedPasteMode?: boolean };
}

export const CTRL_V_FALLBACK_MS = 150;

interface PlatformInfo {
  userAgentData?: { platform?: string };
  platform?: string;
}

export function detectMacPlatform(nav: PlatformInfo | undefined): boolean {
  if (!nav) return false;
  const uaPlatform = nav.userAgentData?.platform;
  if (typeof uaPlatform === "string" && uaPlatform.length > 0) return uaPlatform === "macOS";
  return /Mac|iPhone|iPad/.test(nav.platform ?? "");
}

export function isPlainCtrlV(e: {
  type: string;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
  metaKey: boolean;
  key: string;
  code?: string;
}): boolean {
  if (e.type !== "keydown" || !e.ctrlKey || e.shiftKey || e.altKey || e.metaKey) return false;
  if (e.key === "v" || e.key === "V") return true;
  return e.code === "KeyV" && !/^[A-Za-z]$/.test(e.key);
}

export interface DropTimers {
  set(fn: () => void, ms: number): unknown;
  clear(handle: unknown): void;
}

const realTimers: DropTimers = {
  set: (fn, ms) => after(ms, fn),
  clear: (h) => (h as () => void)(),
};

export interface TerminalDropController {
  cleanup: () => void;
  notePlainCtrlV: () => void;
  handleKey: (e: KeyboardEvent) => boolean;
}

export interface PickedFiles {
  accepted: File[];
  tooLarge: number;
}

interface FileSource {
  files?: ArrayLike<File> | null;
  items?: ArrayLike<{ kind: string; type: string; getAsFile(): File | null }> | null;
}

function filesOfList(files: ArrayLike<File>): File[] {
  const out: File[] = [];
  for (let i = 0; i < files.length; i++) {
    const f = files[i];
    if (f) out.push(f);
  }
  return out;
}

function filesOfItems(items: NonNullable<FileSource["items"]>): File[] {
  const out: File[] = [];
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const f = it && it.kind === "file" ? it.getAsFile() : null;
    if (f) out.push(f);
  }
  return out;
}

function listFiles(src: FileSource): File[] {
  if (src.files && src.files.length > 0) return filesOfList(src.files);
  return src.items ? filesOfItems(src.items) : [];
}

export function pickDropFiles(src: FileSource | null | undefined): PickedFiles {
  const result: PickedFiles = { accepted: [], tooLarge: 0 };
  if (!src) return result;
  for (const f of listFiles(src)) {
    if (f.size > MAX_DROP_BYTES) result.tooLarge++;
    else result.accepted.push(f);
  }
  return result;
}

export function isFileDrag(dt: { types?: ArrayLike<string> } | null | undefined): boolean {
  if (!dt || !dt.types) return false;
  const types = Array.from(dt.types);
  if (!types.includes("Files")) return false;
  return !PANE_DND_TYPES.some((t) => types.includes(t));
}

interface ClipboardLike extends FileSource {
  getData(format: string): string;
}

function clipboardText(cd: ClipboardLike): string {
  try {
    return cd.getData("text/plain");
  } catch {
    return "";
  }
}

function lineBasename(line: string): string | null {
  let s = line;
  if (s.startsWith("file://")) {
    try {
      s = decodeURIComponent(s.slice(7));
    } catch {
      return null;
    }
    const slash = s.indexOf("/");
    s = slash < 0 ? "" : s.slice(slash);
  }
  return s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1).normalize("NFC");
}

function textNamesOnlyFiles(text: string, files: File[]): boolean {
  const lines = text
    .split(/\r\n|\r|\n|\0/)
    .map((l) => l.trim())
    .filter((l) => l.length > 0);
  if (lines.length === 0) return false;
  const names = new Set(files.map((f) => f.name.normalize("NFC")));
  return lines.every((l) => {
    const base = lineBasename(l);
    return base !== null && base.length > 0 && names.has(base);
  });
}

export function shouldInterceptPaste(cd: ClipboardLike | null | undefined): boolean {
  if (!cd) return false;
  const files = listFiles(cd);
  if (files.length === 0) return false;
  const text = clipboardText(cd);
  return text.length === 0 || textNamesOnlyFiles(text, files);
}

export type UploadResult =
  | { ok: true; path: string; paste?: string }
  | { ok: false; message: string };

function isPathBody(v: unknown): v is { path: string } {
  if (typeof v !== "object" || v === null) return false;
  const p = (v as Record<string, unknown>)["path"];
  return typeof p === "string" && p.length > 0;
}

function isEnvelopedPathBody(v: unknown): v is { data: { path: string } } {
  if (typeof v !== "object" || v === null) return false;
  return isPathBody((v as Record<string, unknown>)["data"]);
}

function isDecodable(v: unknown): v is { path: string } | { data: { path: string } } {
  return isPathBody(v) || isEnvelopedPathBody(v);
}

function bodyMessage(body: unknown): string | null {
  if (typeof body !== "object" || body === null) return null;
  const rec = body as Record<string, unknown>;
  for (const key of ["error", "message"]) {
    const v = rec[key];
    if (typeof v === "string" && v.length > 0) return v;
  }
  return null;
}

function statusMessage(status: number): string {
  switch (status) {
    case 401:
    case 403:
      return "Not authorized to upload files";
    case 404:
      return "Terminal session not found";
    case 413:
      return MSG_TOO_LARGE;
    case 415:
      return "The server did not accept this file type";
    case 429:
      return "Too many uploads in progress. Try again.";
    default:
      return `File upload failed (HTTP ${status})`;
  }
}

async function serverMessage(resp: Response): Promise<string> {
  try {
    const message = bodyMessage(await resp.clone().json());
    if (message !== null) return message;
  } catch {
  }
  return statusMessage(resp.status);
}

let pendingUploads = 0;

export function pendingDropUploads(): number {
  return pendingUploads;
}

export function trackUpload<T>(p: Promise<T>): Promise<T> {
  pendingUploads++;
  return p.finally(() => {
    pendingUploads--;
  });
}

function savedResult(data: { path: string } | { data: { path: string } }): UploadResult {
  const body = isPathBody(data) ? data : data.data;
  const paste = (body as Record<string, unknown>)["paste"];
  return typeof paste === "string" && paste.length > 0
    ? { ok: true, path: body.path, paste }
    : { ok: true, path: body.path };
}

export async function uploadDrop(
  sessionId: string,
  file: File,
  fetchImpl: typeof fetch = fetch,
): Promise<UploadResult> {
  try {
    const nameQuery = file.name ? `?name=${encodeURIComponent(file.name)}` : "";
    const resp = await fetchImpl(
      `/api/terminal/sessions/${encodeURIComponent(sessionId)}/drop${nameQuery}`,
      {
        method: "POST",
        headers: {
          ...csrfHeaders(),
          "Content-Type": file.type || "application/octet-stream",
        },
        body: file,
      },
    );
    if (!resp.ok) return { ok: false, message: await serverMessage(resp) };
    const decoded = await decodeApiResponse(resp, isDecodable);
    if (decoded.kind !== "success") {
      return { ok: false, message: "File upload failed: unexpected server response" };
    }
    return savedResult(decoded.data);
  } catch (err) {
    const detail = err instanceof Error && err.message ? `: ${err.message}` : "";
    return { ok: false, message: `File upload failed${detail}` };
  }
}

export interface InstallTerminalDropOptions {
  container: HTMLElement;
  term: TerminalDropTerm;
  getSessionId: () => string | null | undefined;
  isConnected?: () => boolean;
  fetchImpl?: typeof fetch;
  hideMs?: number;
  isMac?: () => boolean;
  timers?: DropTimers;
}

function errorText(err: unknown): string {
  return err instanceof Error && err.message ? err.message : "File attach failed";
}

const STATUS_HIDDEN: Record<string, string> = {
  width: "1px",
  height: "1px",
  padding: "0",
  margin: "-1px",
  overflow: "hidden",
  clip: "rect(0, 0, 0, 0)",
  clipPath: "inset(50%)",
  whiteSpace: "nowrap",
  border: "0",
  background: "transparent",
};
const STATUS_VISIBLE: Record<string, string> = {
  width: "auto",
  height: "auto",
  padding: "4px 10px",
  margin: "0",
  overflow: "visible",
  clip: "auto",
  clipPath: "none",
  whiteSpace: "normal",
  border: "0",
  background: "var(--ds-material-popover)",
};

interface DropUi {
  show(text: string, autoHide: boolean): void;
  clearStatus(): void;
  clearTimer(): void;
  setHighlight(on: boolean): void;
  remove(): void;
}

function createDropUi(container: HTMLElement, doc: Document, hideMs: number): DropUi {
  const status = doc.createElement("div");
  status.setAttribute("role", "status");
  status.setAttribute("aria-live", "polite");
  status.setAttribute("data-terminal-drop-status", "");
  Object.assign(status.style, {
    position: "absolute",
    left: "8px",
    bottom: "8px",
    zIndex: "20",
    borderRadius: "4px",
    font: "12px/1.4 system-ui, sans-serif",
    color: "var(--ds-text-primary)",
    pointerEvents: "none",
    display: "block",
    ...STATUS_HIDDEN,
  });
  const highlight = doc.createElement("div");
  highlight.setAttribute("aria-hidden", "true");
  highlight.setAttribute("data-terminal-drop-highlight", "");
  Object.assign(highlight.style, {
    position: "absolute",
    inset: "0",
    zIndex: "19",
    border: "2px dashed var(--ds-link)",
    background: "color-mix(in srgb, var(--ds-link) 12%, transparent)",
    pointerEvents: "none",
    display: "none",
  });
  container.appendChild(highlight);
  container.appendChild(status);

  let hideTimer: (() => void) | null = null;
  const clearTimer = (): void => {
    if (hideTimer !== null) {
      hideTimer();
      hideTimer = null;
    }
  };
  const clearStatus = (): void => {
    clearTimer();
    status.textContent = "";
    Object.assign(status.style, STATUS_HIDDEN);
  };
  const show = (text: string, autoHide: boolean): void => {
    clearTimer();
    Object.assign(status.style, STATUS_VISIBLE);
    status.textContent = text;
    if (autoHide) hideTimer = after(hideMs, clearStatus);
  };
  const setHighlight = (on: boolean): void => {
    highlight.style.display = on ? "block" : "none";
  };
  const remove = (): void => {
    status.remove();
    highlight.remove();
  };
  return { show, clearStatus, clearTimer, setHighlight, remove };
}

interface CtrlVTracker {
  consume(): boolean;
  flush(): void;
  send(): void;
  note(): void;
  handleKey(e: KeyboardEvent): boolean;
}

function createCtrlVTracker(
  term: TerminalDropTerm,
  timers: DropTimers,
  isMac: () => boolean,
): CtrlVTracker {
  let pendingCtrlV: { handle: unknown } | null = null;

  const send = (): void => {
    term.scrollToBottom?.();
    term.input("\x16", true);
  };
  const consume = (): boolean => {
    const p = pendingCtrlV;
    pendingCtrlV = null;
    if (p === null) return false;
    timers.clear(p.handle);
    return true;
  };
  const flush = (): void => {
    if (consume()) send();
  };
  const note = (): void => {
    flush();
    const entry: { handle: unknown } = { handle: null };
    entry.handle = timers.set(() => {
      pendingCtrlV = null;
      send();
    }, CTRL_V_FALLBACK_MS);
    pendingCtrlV = entry;
  };
  const handleKey = (e: KeyboardEvent): boolean => {
    if (!isPlainCtrlV(e)) return true;
    if (isMac()) return true;
    note();
    return false;
  };
  return { consume, flush, send, note, handleKey };
}

interface UploadJob {
  opts: InstallTerminalDropOptions;
  term: TerminalDropTerm;
  ui: DropUi;
  isDisposed: () => boolean;
}

type UploadOutcome = { stop: true } | { stop: false; failure: string | null };

type FileStep = { kind: "stop" } | { kind: "failed"; message: string } | { kind: "pasted" };

async function uploadOne(job: UploadJob, sid: string, file: File, pasted: number): Promise<FileStep> {
  if (job.isDisposed()) return { kind: "stop" };
  job.ui.show(MSG_UPLOADING, false);
  const res = await uploadDrop(sid, file, job.opts.fetchImpl);
  if (job.isDisposed()) return { kind: "stop" };
  if (!res.ok) return { kind: "failed", message: res.message };
  if (!deliverSaved(job.term, res.paste ?? res.path, res.path, pasted > 0)) {
    return { kind: "failed", message: MSG_BAD_SAVED_PATH };
  }
  return { kind: "pasted" };
}

async function uploadAccepted(job: UploadJob, accepted: File[]): Promise<UploadOutcome> {
  const { opts, term, ui } = job;
  let failure: string | null = null;
  const sid = opts.getSessionId();
  if (!sid || (opts.isConnected && !opts.isConnected())) {
    ui.show(MSG_NO_SESSION, true);
    return { stop: true };
  }
  let pasted = 0;
  for (const file of accepted) {
    const step = await uploadOne(job, sid, file, pasted);
    if (step.kind === "stop") return { stop: true };
    if (step.kind === "failed") failure ??= step.message;
    else pasted++;
  }
  if (failure === null) ui.clearStatus();
  term.focus();
  return { stop: false, failure };
}

async function handleFilesJob(job: UploadJob, picked: PickedFiles): Promise<void> {
  try {
    let failure: string | null = null;
    if (picked.accepted.length > 0) {
      const outcome = await uploadAccepted(job, picked.accepted);
      if (outcome.stop) return;
      failure = outcome.failure;
    }
    const rejection = failure ?? (picked.tooLarge > 0 ? MSG_TOO_LARGE : null);
    if (rejection !== null) job.ui.show(rejection, true);
  } catch (err) {
    job.ui.show(errorText(err), true);
  }
}

interface DragHandlers {
  onDragEnter(e: DragEvent): void;
  onDragLeave(e: DragEvent): void;
  onDocDragLeave(e: DragEvent): void;
  reset(): void;
  onDrop(e: DragEvent): void;
}

interface DragState {
  depth: number;
}

function dragEnter(ui: DropUi, st: DragState, e: DragEvent): void {
  if (!isFileDrag(e.dataTransfer)) return;
  e.preventDefault();
  if (e.type === "dragenter") st.depth++;
  else st.depth = Math.max(st.depth, 1);
  if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
  ui.setHighlight(true);
}

function dragLeave(ui: DropUi, st: DragState, e: DragEvent): void {
  if (!isFileDrag(e.dataTransfer)) return;
  st.depth = Math.max(0, st.depth - 1);
  if (st.depth === 0) ui.setHighlight(false);
}

function dropFiles(
  ui: DropUi,
  e: DragEvent,
  reset: () => void,
  enqueue: (picked: PickedFiles) => void,
): void {
  if (!isFileDrag(e.dataTransfer)) return;
  e.preventDefault();
  reset();
  try {
    const picked = pickDropFiles(e.dataTransfer);
    if (picked.accepted.length === 0 && picked.tooLarge === 0) return;
    enqueue(picked);
  } catch (err) {
    ui.show(errorText(err), true);
  }
}

function createDragHandlers(
  ui: DropUi,
  enqueue: (picked: PickedFiles) => void,
): DragHandlers {
  const st: DragState = { depth: 0 };
  const reset = (): void => {
    st.depth = 0;
    ui.setHighlight(false);
  };
  return {
    onDragEnter: (e) => dragEnter(ui, st, e),
    onDragLeave: (e) => dragLeave(ui, st, e),
    onDrop: (e) => dropFiles(ui, e, reset, enqueue),
    reset,
    onDocDragLeave: (e) => {
      if (e.relatedTarget === null) reset();
    },
  };
}

function interceptPaste(
  e: Event,
  cd: ClipboardLike | null | undefined,
  wasCtrlV: boolean,
  st: { settled: boolean },
  deliverCtrlV: () => void,
  enqueue: (picked: PickedFiles) => void,
): void {
  if (!shouldInterceptPaste(cd)) {
    if (wasCtrlV) {
      e.preventDefault();
      e.stopPropagation();
      deliverCtrlV();
    }
    return;
  }
  e.preventDefault();
  e.stopPropagation();
  const picked = pickDropFiles(cd);
  if (wasCtrlV && picked.accepted.length === 0) deliverCtrlV();
  else st.settled = true;
  enqueue(picked);
}

function createPasteHandler(
  ctrlV: CtrlVTracker,
  ui: DropUi,
  enqueue: (picked: PickedFiles) => void,
): (e: Event) => void {
  return (e: Event): void => {
    const wasCtrlV = ctrlV.consume();
    const st = { settled: !wasCtrlV };
    const deliverCtrlV = (): void => {
      st.settled = true;
      ctrlV.send();
    };
    try {
      interceptPaste(e, (e as ClipboardEvent).clipboardData, wasCtrlV, st, deliverCtrlV, enqueue);
    } catch (err) {
      if (!st.settled) {
        e.preventDefault();
        e.stopPropagation();
        deliverCtrlV();
      }
      ui.show(errorText(err), true);
    }
  };
}

function addDropListeners(
  container: HTMLElement,
  doc: Document,
  drag: DragHandlers,
  onPaste: (e: Event) => void,
  onFocusOut: () => void,
): () => void {
  const win = doc.defaultView;
  win?.addEventListener("dragend", drag.reset, true);
  win?.addEventListener("drop", drag.reset, true);
  win?.addEventListener("blur", drag.reset);
  doc.addEventListener("dragleave", drag.onDocDragLeave);

  container.addEventListener("dragenter", drag.onDragEnter);
  container.addEventListener("dragover", drag.onDragEnter);
  container.addEventListener("dragleave", drag.onDragLeave);
  container.addEventListener("drop", drag.onDrop);
  container.addEventListener("dragend", drag.reset);
  container.addEventListener("paste", onPaste, true);
  container.addEventListener("focusout", onFocusOut);

  return () => {
    container.removeEventListener("focusout", onFocusOut);
    win?.removeEventListener("dragend", drag.reset, true);
    win?.removeEventListener("drop", drag.reset, true);
    win?.removeEventListener("blur", drag.reset);
    doc.removeEventListener("dragleave", drag.onDocDragLeave);
    container.removeEventListener("dragenter", drag.onDragEnter);
    container.removeEventListener("dragover", drag.onDragEnter);
    container.removeEventListener("dragleave", drag.onDragLeave);
    container.removeEventListener("drop", drag.onDrop);
    container.removeEventListener("dragend", drag.reset);
    container.removeEventListener("paste", onPaste, true);
  };
}

export function installTerminalDrop(opts: InstallTerminalDropOptions): TerminalDropController {
  const { container, term } = opts;
  const hideMs = opts.hideMs ?? 4000;
  const doc = container.ownerDocument;
  const timers = opts.timers ?? realTimers;
  const isMac =
    opts.isMac ?? (() => detectMacPlatform(typeof navigator === "undefined" ? undefined : navigator));

  const ui = createDropUi(container, doc, hideMs);
  let disposed = false;
  let chain: Promise<void> = Promise.resolve();
  const ctrlV = createCtrlVTracker(term, timers, isMac);
  const job: UploadJob = { opts, term, ui, isDisposed: () => disposed };

  const enqueue = (picked: PickedFiles): void => {
    if (picked.accepted.length === 0) {
      chain = chain.then(() => handleFilesJob(job, picked));
      return;
    }
    chain = trackUpload(chain.then(() => handleFilesJob(job, picked)));
  };

  const drag = createDragHandlers(ui, enqueue);
  const removeListeners = addDropListeners(
    container,
    doc,
    drag,
    createPasteHandler(ctrlV, ui, enqueue),
    () => ctrlV.flush(),
  );

  const cleanup = (): void => {
    if (disposed) return;
    disposed = true;
    ctrlV.consume();
    removeListeners();
    ui.clearTimer();
    ui.remove();
  };
  return { cleanup, notePlainCtrlV: ctrlV.note, handleKey: ctrlV.handleKey };
}
