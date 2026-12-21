import {
  forwardRef,
  useEffect,
  useId,
  useImperativeHandle,
  useRef,
  useState,
  type MutableRefObject,
  type RefObject,
} from "react";
import type { CaretRect } from "./popupAnchor";
import {
  deriveSessionState,
  parseOsc133Variant,
  ACTIVE_MS,
  type SessionState,
  type Osc133Variant,
} from "./sessionState";
import {
  attentionFromOsc,
  nextBurstState,
  nextPromptState,
  isAnswerKey,
  readPromptTailLines,
  promptLineOf,
  INITIAL_BURST_STATE,
  INITIAL_PROMPT_STATE,
  BURST_IDLE_MS,
  PROMPT_SCAN_MS,
  type BurstState,
  type PromptState,
} from "./attentionSignals";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { SearchAddon } from "@xterm/addon-search";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import type { IDisposable, ITheme } from "@xterm/xterm";

import {
  useTerminalSocket,
  type SocketStatus,
} from "./useTerminalSocket";
import { PaneReattachBar, PaneSkeleton, shouldShowPaneSkeleton } from "./PaneLoading";
import {
  createDimSgrRewriter,
  paneFillColor,
  themeForSpaTheme,
} from "./theme";
import { startVisiblePoll } from "./visiblePoll";
import { applyPaneLook, paneTerminalOptions, syncCursorBlink, watchCursorBlink } from "./xtermOptions";
import { serializeScreen, type ScreenSnapshot } from "./previewScreen";
import { PRIORITY_FOCUSED } from "./attachScheduler";
import {isChecklistTypingKey} from "./useOnboarding";
import { WORD_RUBOUT_BYTES, isShiftBackspaceWordDelete } from "./keymap/synth";
import { handleAutoCopySelectionChange, hostCopy, joinWrappedLines } from "./autoCopy";
import { clickToCursorKeys, isPlainClick } from "./clickToCursor";
import { installTerminalDrop, type TerminalDropController } from "./terminalDrop";
import { noteTerminalOutput } from "./outputActivity";
import { isPeerSessionId, parsePeerSessionId } from "./paneTree";
import { termTimings, type TermRenderer } from "./termTimings";
import { gateHiddenSelectionRefresh, type HiddenSelectionGate } from "./hiddenSelectionGate";
import { createPaneOpen, isXtermOpened, OPEN_ATTEMPT_LIMIT, openRetryDelayMs, type PaneOpen } from "./lazyXtermOpen";
import { DEFAULT_XTERM_FONT_FAMILY, resolveXtermFontFamily } from "./xtermFontFamily";
import { applyFirstFrameHold, createFirstFrameHold, type FirstFrameHold } from "./firstFrameHold";
import { loadWithAtlasGuard } from "./webglAtlasGuard";
import { createPaneStart, renderStartQueue, type PaneStart } from "./paneStart";
import { endZoomPane, noteZoomStep } from "./zoomGate";
import { createZoomSettle, dprDeferOf, installDprDefer } from "./zoomSettle";
import { recordRenderEvent } from "./renderTelemetry";
import { evictPersonaSlot } from "./persona/webglPersonaSlot";
import { isPaneDragActive, onPaneDragEnd } from "./chrome/paneDrag";
import { clearShellExit, recordShellExit } from "./chrome/shellExitCodes";
import { after } from "../lib/timers";

const WRITE_ENCODER = new TextEncoder();

export function shouldFireCommandCompleted(
  variant: Osc133Variant | null,
  isReplaying: boolean,
): boolean {
  return variant === "D" && !isReplaying;
}

export function shouldFireBurstFinished(
  fire: boolean,
  isReplaying: boolean,
): boolean {
  return fire && !isReplaying;
}

export function openTerminalHyperlink(_event: MouseEvent, uri: string): void {
  let parsed: URL;
  try {
    parsed = new URL(uri);
  } catch {
    return;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return;
  }
  window.open(parsed.href, "_blank", "noopener,noreferrer");
}

export function isZeroFitBox(clientWidth: number, clientHeight: number): boolean {
  return clientWidth === 0 || clientHeight === 0;
}

export function isUsableProposedDims(
  dims: {cols: number; rows: number} | undefined,
): boolean {
  if (!dims) return false;
  return (
    Number.isFinite(dims.cols) &&
    Number.isFinite(dims.rows) &&
    dims.cols > 0 &&
    dims.rows > 0
  );
}

export function unhideDummyResizeSize(
  cols: number,
  rows: number,
): {cols: number; rows: number} {
  return {cols, rows: rows > 0 ? rows + 1 : 1};
}

export type FitPolicyDecision =
  | {proceed: true; needsDummyResize: boolean; shouldRefresh: boolean}
  | {proceed: false; reason: "zero-box" | "cell-dims-unavailable"};

export function decideFitPolicy(
  clientWidth: number,
  clientHeight: number,
  firstProposeUsable: boolean,
  retryProposeUsable: boolean,
): FitPolicyDecision {
  if (isZeroFitBox(clientWidth, clientHeight)) {
    return {proceed: false, reason: "zero-box"};
  }
  if (firstProposeUsable) {
    return {proceed: true, needsDummyResize: false, shouldRefresh: true};
  }
  if (retryProposeUsable) {
    return {proceed: true, needsDummyResize: true, shouldRefresh: true};
  }
  return {proceed: false, reason: "cell-dims-unavailable"};
}

export function refreshRangeAfterFit(
  rows: number,
): {start: number; end: number} | null {
  if (rows <= 0) return null;
  return {start: 0, end: rows - 1};
}

export interface FitTerm {
  readonly element: HTMLElement | undefined;
  readonly cols: number;
  readonly rows: number;
  resize(cols: number, rows: number): void;
}

export interface FitAddonLike {
  proposeDimensions(): {cols: number; rows: number} | undefined;
  fit(): void;
}

export interface FitViewport {
  scrollBarWidth: number;
}

function isFitViewport(value: unknown): value is FitViewport {
  return (
    typeof value === "object" &&
    value !== null &&
    "scrollBarWidth" in value &&
    typeof value.scrollBarWidth === "number"
  );
}

export function fitViewportOf(term: object): FitViewport | null {
  if (!("_core" in term)) return null;
  const core = term._core;
  if (typeof core !== "object" || core === null || !("viewport" in core)) return null;
  return isFitViewport(core.viewport) ? core.viewport : null;
}

export function reconcileScrollbarWidth(
  viewport: FitViewport | null,
  el: {offsetWidth: number; clientWidth: number} | null,
): void {
  if (!viewport || !el || el.offsetWidth <= 0) return;
  viewport.scrollBarWidth = Math.max(0, el.offsetWidth - el.clientWidth);
}

export function reconcileTermScrollbar(term: FitTerm): void {
  const viewport = fitViewportOf(term);
  if (!viewport) return;
  reconcileScrollbarWidth(
    viewport,
    term.element?.querySelector<HTMLElement>(".xterm-viewport") ?? null,
  );
}

type FitOptions = {
  forceDummy?: boolean;
  inactive?: boolean;
  onUnmeasurable?: () => void;
};

interface FitSettings {
  forceDummy: boolean;
  inactive: boolean;
  onUnmeasurable: (() => void) | undefined;
}

function fitOptionsOf(opts: FitOptions | undefined): FitSettings {
  return {
    forceDummy: opts?.forceDummy ?? false,
    inactive: opts?.inactive ?? false,
    onUnmeasurable: opts?.onUnmeasurable,
  };
}

export function guardedFitSize(
  term: FitTerm | null,
  fitAddon: FitAddonLike | null,
  el: {clientWidth: number; clientHeight: number} | null,
  opts?: FitOptions,
): boolean {
  const settings = fitOptionsOf(opts);
  const {forceDummy, inactive} = settings;
  if (inactive) return false;
  if (!fitAddon || !term || !term.element || !el) return false;

  const clientWidth = el.clientWidth;
  const clientHeight = el.clientHeight;
  if (isZeroFitBox(clientWidth, clientHeight)) return false;

  reconcileTermScrollbar(term);
  const firstProposeUsable =
    !forceDummy && isUsableProposedDims(fitAddon.proposeDimensions());
  return fitAfterProbe(term, fitAddon, {clientWidth, clientHeight}, firstProposeUsable, settings);
}

function restoreFitSize(term: FitTerm, prevCols: number, prevRows: number): void {
  try {
    term.resize(prevCols, prevRows);
  } catch {
  }
}

function proposeAfterDummy(
  term: FitTerm,
  fitAddon: FitAddonLike,
  prevCols: number,
  prevRows: number,
): boolean | null {
  const dummy = unhideDummyResizeSize(term.cols, term.rows);
  try {
    term.resize(dummy.cols, dummy.rows);
  } catch {
    restoreFitSize(term, prevCols, prevRows);
    return null;
  }
  try {
    return isUsableProposedDims(fitAddon.proposeDimensions());
  } catch {
    restoreFitSize(term, prevCols, prevRows);
    return null;
  }
}

function fitAfterProbe(
  term: FitTerm,
  fitAddon: FitAddonLike,
  box: {clientWidth: number; clientHeight: number},
  firstProposeUsable: boolean,
  settings: FitSettings,
): boolean {
  const prevCols = term.cols;
  const prevRows = term.rows;
  const dummyApplied = !firstProposeUsable;
  let retryProposeUsable = false;
  if (dummyApplied) {
    const retry = proposeAfterDummy(term, fitAddon, prevCols, prevRows);
    if (retry === null) return false;
    retryProposeUsable = retry;
  }

  const decision = decideFitPolicy(
    box.clientWidth,
    box.clientHeight,
    firstProposeUsable,
    retryProposeUsable,
  );
  if (!decision.proceed) {
    if (dummyApplied) restoreFitSize(term, prevCols, prevRows);
    if (decision.reason === "cell-dims-unavailable") settings.onUnmeasurable?.();
    return false;
  }

  try {
    fitAddon.fit();
  } catch {
    if (dummyApplied) restoreFitSize(term, prevCols, prevRows);
    return false;
  }
  return true;
}

export function fitThenSend(
  active: boolean,
  term: {readonly cols: number; readonly rows: number} | null,
  fit: () => boolean,
  send: ((cols: number, rows: number) => void) | undefined,
): boolean {
  if (!active || !term) return false;
  if (!fit()) return false;
  send?.(term.cols, term.rows);
  return true;
}

export interface ViewAnchorBuffer {
  readonly viewportY: number;
  readonly baseY: number;
  readonly length: number;
  getLine(y: number): {readonly isWrapped: boolean} | undefined;
}

export interface ViewAnchorTerm {
  readonly buffer: {readonly active: ViewAnchorBuffer};
  scrollToLine(line: number): void;
}

export interface ViewAnchor {
  linesAfter: number;
  rowOffset: number;
}

function isWrappedRow(buf: ViewAnchorBuffer, y: number): boolean {
  return buf.getLine(y)?.isWrapped === true;
}

export function captureViewAnchor(term: ViewAnchorTerm | null): ViewAnchor | null {
  if (!term) return null;
  const buf = term.buffer.active;
  if (buf.viewportY >= buf.baseY) return null;
  let start = buf.viewportY;
  while (start > 0 && isWrappedRow(buf, start)) start--;
  let linesAfter = 0;
  for (let y = start + 1; y < buf.length; y++) {
    if (!isWrappedRow(buf, y)) linesAfter++;
  }
  return {linesAfter, rowOffset: buf.viewportY - start};
}

export function restoreViewAnchor(
  term: ViewAnchorTerm,
  anchor: ViewAnchor,
  outside: "top" | "bottom" = "top",
): void {
  const buf = term.buffer.active;
  let starts = 0;
  let end = buf.length;
  for (let y = buf.length - 1; y >= 0; y--) {
    if (y > 0 && isWrappedRow(buf, y)) continue;
    if (starts === anchor.linesAfter) {
      term.scrollToLine(Math.min(y + anchor.rowOffset, end - 1, buf.baseY));
      return;
    }
    starts++;
    end = y;
  }
  if (outside === "top") term.scrollToLine(0);
}

export function retryOnFrames(
  attempt: () => boolean,
  maxTries: number,
  frames: {request(cb: () => void): number; cancel(id: number): void},
): () => void {
  let tries = 0;
  let frameId: number | null = null;
  let stopped = false;
  const run = (): void => {
    frameId = null;
    if (stopped) return;
    tries += 1;
    if (attempt()) return;
    if (tries < maxTries) frameId = frames.request(run);
  };
  run();
  return () => {
    stopped = true;
    if (frameId !== null) frames.cancel(frameId);
  };
}

export const POST_REPLAY_FIT_TRIES = 3;

export const WEBGL_SLOT_CAP = 4;

let webglSlotCount = 0;

export function liveWebglSlotCount(): number {
  return webglSlotCount;
}

export function webglSlotAvailable(current: number, cap: number): boolean {
  return current < cap;
}

export function retainWebglSlot(): boolean {
  if (!webglSlotAvailable(webglSlotCount, WEBGL_SLOT_CAP)) return false;
  webglSlotCount += 1;
  return true;
}

export function releaseWebglSlot(): void {
  if (webglSlotCount > 0) webglSlotCount -= 1;
}

export function resetWebglSlotCountForTests(): void {
  webglSlotCount = 0;
}

export interface WebglPaneInfo {
  id: string;
  focused: boolean;
  focusSeq: number;
  holds: boolean;
}

export type WebglSlotDecision =
  | {kind: "keep"}
  | {kind: "acquire"}
  | {kind: "evict"; victimId: string}
  | {kind: "deny"};

function leastRecentUnfocusedHolder(
  panes: readonly WebglPaneInfo[],
  selfId: string,
): WebglPaneInfo | undefined {
  let victim: WebglPaneInfo | undefined;
  for (const p of panes) {
    if (!p.holds || p.focused || p.id === selfId) continue;
    if (!victim || p.focusSeq < victim.focusSeq) victim = p;
  }
  return victim;
}

export function decideWebglSlot(opts: {
  selfId: string;
  live: number;
  cap: number;
  panes: readonly WebglPaneInfo[];
}): WebglSlotDecision {
  const self = opts.panes.find((p) => p.id === opts.selfId);
  if (self?.holds) return {kind: "keep"};
  if (webglSlotAvailable(opts.live, opts.cap)) return {kind: "acquire"};
  if (!self?.focused) return {kind: "deny"};
  const victim = leastRecentUnfocusedHolder(opts.panes, opts.selfId);
  return victim ? {kind: "evict", victimId: victim.id} : {kind: "deny"};
}

interface WebglPaneRecord {
  focused: boolean;
  focusSeq: number;
  evict: (() => void) | null;
}

const webglPanes = new Map<string, WebglPaneRecord>();
let webglFocusSeq = 0;

function webglPaneRecord(id: string): WebglPaneRecord {
  let rec = webglPanes.get(id);
  if (!rec) {
    rec = {focused: false, focusSeq: 0, evict: null};
    webglPanes.set(id, rec);
  }
  return rec;
}

export function setWebglPaneFocus(id: string, focused: boolean): void {
  const rec = webglPaneRecord(id);
  if (focused && !rec.focused) {
    webglFocusSeq += 1;
    rec.focusSeq = webglFocusSeq;
  }
  rec.focused = focused;
}

export function setWebglPaneEvictor(id: string, evict: (() => void) | null): void {
  const rec = webglPanes.get(id);
  if (rec) rec.evict = evict;
}

export function unregisterWebglPane(id: string): void {
  webglPanes.delete(id);
}

export function claimWebglSlot(id: string): boolean {
  const panes: WebglPaneInfo[] = [];
  for (const [paneId, rec] of webglPanes) {
    panes.push({id: paneId, focused: rec.focused, focusSeq: rec.focusSeq, holds: rec.evict !== null});
  }
  const decision = decideWebglSlot({
    selfId: id,
    live: webglSlotCount,
    cap: WEBGL_SLOT_CAP,
    panes,
  });
  if (decision.kind === "keep") return false;
  if (decision.kind !== "acquire" && evictPersonaSlot()) return true;
  if (decision.kind === "deny") return false;
  if (decision.kind === "evict") {
    const rec = webglPanes.get(decision.victimId);
    const evict = rec?.evict;
    if (rec) rec.evict = null;
    evict?.();
  }
  return true;
}

export function shouldRecreateWebglAfterContextLoss(
  _visibilityState: string,
  _wasVisible: boolean,
): boolean {
  return false;
}

let webglFailureLogged = false;

export function logWebglFailureOnce(error: unknown): boolean {
  if (webglFailureLogged) return false;
  webglFailureLogged = true;
  console.warn("[ssg-term] webgl: renderer unavailable, pane uses the DOM renderer", error);
  return true;
}

function reportRendererIf(
  report: boolean,
  paneId: string,
  renderer: TermRenderer,
): void {
  if (report) termTimings.rendererChanged(paneId, renderer);
}

function releaseWebglPane(paneId: string): void {
  unregisterWebglPane(paneId);
  termTimings.rendererGone(paneId);
}

function isPlainMouseUp(
  e: MouseEvent,
  down: {x: number; y: number},
  hasSelection: boolean,
  overLink: boolean,
): boolean {
  return isPlainClick({
    button: e.button,
    detail: e.detail,
    altKey: e.altKey,
    ctrlKey: e.ctrlKey,
    metaKey: e.metaKey,
    shiftKey: e.shiftKey,
    downX: down.x,
    downY: down.y,
    upX: e.clientX,
    upY: e.clientY,
    hasSelection,
    overLink,
  });
}

function writeByteLength(data: string | Uint8Array): number {
  return typeof data === "string" ? WRITE_ENCODER.encode(data).length : data.length;
}

function isOverLink(
  element: {classList: {contains(name: string): boolean}},
  screen: {classList: {contains(name: string): boolean}},
): boolean {
  return (
    element.classList.contains("xterm-cursor-pointer") ||
    screen.classList.contains("xterm-cursor-pointer")
  );
}

function pointToCell(
  point: {clientX: number; clientY: number},
  rect: {left: number; top: number; width: number; height: number},
  cols: number,
  rows: number,
): {col: number; row: number} {
  const axis = (offset: number, size: number, count: number): number =>
    Math.min(count - 1, Math.max(0, Math.floor(offset / (size / count))));
  return {
    col: axis(point.clientX - rect.left, rect.width, cols),
    row: axis(point.clientY - rect.top, rect.height, rows),
  };
}

export function resetWebglFailureLogForTests(): void {
  webglFailureLogged = false;
}

export function loseWebglContextsInElement(el: {
  querySelectorAll(selectors: string): ArrayLike<unknown>;
}): number {
  const canvases = el.querySelectorAll("canvas");
  let count = 0;
  for (let i = 0; i < canvases.length; i++) {
    const canvas = canvases[i] as {
      getContext(contextId: string): {
        getExtension(name: string): {loseContext(): void} | null;
      } | null;
    };
    const gl = canvas.getContext("webgl2") ?? canvas.getContext("webgl");
    if (!gl) continue;
    const lose = gl.getExtension("WEBGL_lose_context");
    if (!lose) continue;
    lose.loseContext();
    count += 1;
  }
  return count;
}

export function disposeWebglAddonAndLoseContexts(
  addon: {dispose(): void},
  el: {querySelectorAll(selectors: string): ArrayLike<unknown>} | null | undefined,
  onDisposed?: () => void,
): number {
  let released = 0;
  const canvases = el ? Array.from(el.querySelectorAll("canvas")) : [];
  try {
    addon.dispose();
  } finally {
    try {
      if (canvases.length > 0) {
        released = loseWebglContextsInElement({querySelectorAll: () => canvases});
      }
    } finally {
      onDisposed?.();
    }
  }
  return released;
}

const SYNC_OUTPUT_RE =
  /\x1b\[\?2026[hl]|\x9b\?2026[hl]/g;

export function stripOrphanSyncOutput(input: string): string {
  return input.replace(SYNC_OUTPUT_RE, "");
}

const SYNC_DIGITS = [0x32, 0x30, 0x32, 0x36];
const SYNC_FINAL_H = 0x68;
const SYNC_FINAL_L = 0x6c;

const SYNC_PREFIXES: readonly (readonly number[])[] = [
  [0x1b, 0x5b, 0x3f],
];
const SYNC_MARKER_LEN = SYNC_DIGITS.length + 1;

function syncDigitsAt(bytes: Uint8Array, start: number): boolean {
  for (let k = 0; k < SYNC_DIGITS.length; k++) {
    if (bytes[start + k] !== SYNC_DIGITS[k]) return false;
  }
  const final = bytes[start + SYNC_DIGITS.length];
  return final === SYNC_FINAL_H || final === SYNC_FINAL_L;
}

function prefixAt(bytes: Uint8Array, i: number, prefix: readonly number[]): boolean {
  return prefix.every((byte, k) => bytes[i + k] === byte);
}

function matchSyncMarkerAt(bytes: Uint8Array, i: number): number {
  for (const prefix of SYNC_PREFIXES) {
    if (prefixAt(bytes, i, prefix)) {
      return syncDigitsAt(bytes, i + prefix.length) ? prefix.length + SYNC_MARKER_LEN : 0;
    }
  }
  return 0;
}

export function stripOrphanSyncOutputBytes(bytes: Uint8Array): Uint8Array {
  let out: number[] | null = null;
  let i = 0;
  while (i < bytes.length) {
    const len = matchSyncMarkerAt(bytes, i);
    if (len > 0) {
      if (out === null) {
        out = Array.from(bytes.subarray(0, i));
      }
      i += len;
      continue;
    }
    const byte = bytes[i];
    if (out !== null && byte !== undefined) out.push(byte);
    i++;
  }
  return out === null ? bytes : new Uint8Array(out);
}

export function csiSyncOutputHandler(params: (number | number[])[]): boolean {
  return (
    params.length > 0 &&
    params.every((p) =>
      Array.isArray(p) ? p.length > 0 && p.every((v) => v === 2026) : p === 2026,
    )
  );
}

export interface TerminalHandle {
  focus(): void;
  fit(): void;
  redraw(): void;
  refreshRender(): void;
  search(query: string): void;
  sendInput(data: string): void;
  trySendInput(data: string): boolean;
  getCaretRect(): CaretRect | null;
  clear(): void;
  hasSelection(): boolean;
  getSelection(): string;
  getSelectionOneLine(): string;
  selectAll(): void;
  isMouseTrackingActive(): boolean;
  getPromptLine?(): string;
  snapshotScreen?(): ScreenSnapshot | null;
  getViewAnchor?(): ViewAnchor | null;
}

export interface TerminalProps {
  sessionId: string;
  windowActive?: boolean;
  attachPriority?: number;
  theme?: ITheme;
  fontFamily?: string;
  fontSize?: number;
  onTitle?: (title: string) => void;
  onFocus?: () => void;
  onStatusChange?: (status: SocketStatus) => void;
  onSessionState?: (state: SessionState) => void;
  onBellPending?: (pending: boolean) => void;
  onCommandCompleted?: () => void;
  onOutputTick?: (() => void) | undefined;
  onPrintableKey?: () => void;
  className?: string;
  opacity?: number;
}

export const TERMINAL_PADDING_WRAPPER_STYLE = {
  position: "relative",
  width: "100%",
  height: "100%",
  overflow: "hidden",
  padding: "6px 8px",
  boxSizing: "border-box",
} as const;

export function terminalWrapperStyle(
  theme: ITheme | undefined,
  opacity: number,
): typeof TERMINAL_PADDING_WRAPPER_STYLE & {readonly backgroundColor?: string} {
  const fill = paneFillColor(theme, opacity);
  return fill
    ? {...TERMINAL_PADDING_WRAPPER_STYLE, backgroundColor: fill}
    : TERMINAL_PADDING_WRAPPER_STYLE;
}

export const TERMINAL_CONTAINER_STYLE = {
  position: "relative",
  width: "100%",
  height: "100%",
  overflow: "hidden",
} as const;

function readSpaTheme(): string | null {
  if (typeof document === "undefined") return null;
  return document.documentElement.getAttribute("data-theme");
}

function useSpaTheme(): string | null {
  const [spaTheme, setSpaTheme] = useState<string | null>(readSpaTheme);
  useEffect(() => {
    if (typeof MutationObserver === "undefined" || typeof document === "undefined") return;
    const sync = () => setSpaTheme(readSpaTheme());
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => observer.disconnect();
  }, []);
  return spaTheme;
}

function useScreenRepaintedRef(socketStatus: SocketStatus): MutableRefObject<boolean> {
  const repainted = useRef(false);
  useEffect(() => {
    if (socketStatus !== "connected") repainted.current = false;
  }, [socketStatus]);
  return repainted;
}

function snapshotOf(term: XTerm | null, repainted: boolean): ScreenSnapshot | null {
  if (!term || !repainted) return null;
  if (term.cols <= 0 || term.rows <= 0) return null;
  return {
    data: serializeScreen(term.buffer.active, term.cols, term.rows),
    cols: term.cols,
    rows: term.rows,
  };
}

function fitAndSend(
  term: XTerm | null,
  active: boolean,
  fit: () => boolean,
  send: ((cols: number, rows: number) => void) | undefined,
): void {
  if (!term || !active) return;
  if (!fit()) return;
  send?.(term.cols, term.rows);
}

interface PaneRefs {
  containerRef: RefObject<HTMLDivElement | null>;
  wrapperRef: RefObject<HTMLDivElement | null>;
  xtermRef: MutableRefObject<XTerm | null>;
  dropControllerRef: MutableRefObject<TerminalDropController | null>;
  fitAddonRef: MutableRefObject<FitAddon | null>;
  searchAddonRef: MutableRefObject<SearchAddon | null>;
  webglAddonRef: MutableRefObject<WebglAddon | null>;
  windowActiveRef: MutableRefObject<boolean>;
  selectionGateRef: MutableRefObject<HiddenSelectionGate | null>;
  requestOpenRef: MutableRefObject<(() => boolean) | null>;
  webglHoldRef: MutableRefObject<boolean>;
  onDprDeferredRef: MutableRefObject<(() => void) | null>;
  paneStart: PaneStart;
}

function usePaneRefs(windowActive: boolean): PaneRefs {
  const containerRef = useRef<HTMLDivElement>(null);
  const wrapperRef = useRef<HTMLDivElement>(null);
  const xtermRef = useRef<XTerm | null>(null);
  const dropControllerRef = useRef<TerminalDropController | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);
  const searchAddonRef = useRef<SearchAddon | null>(null);
  const webglAddonRef = useRef<WebglAddon | null>(null);
  const selectionGateRef = useRef<HiddenSelectionGate | null>(null);
  const requestOpenRef = useRef<(() => boolean) | null>(null);
  const webglHoldRef = useRef(false);
  const onDprDeferredRef = useRef<(() => void) | null>(null);
  const paneStartRef = useRef<PaneStart | null>(null);
  if (paneStartRef.current === null) paneStartRef.current = createPaneStart();
  const paneStart = paneStartRef.current;

  const windowActiveRef = useRef<boolean>(windowActive);
  useEffect(() => {
    windowActiveRef.current = windowActive;
  }, [windowActive]);

  return {
    containerRef,
    wrapperRef,
    xtermRef,
    dropControllerRef,
    fitAddonRef,
    searchAddonRef,
    webglAddonRef,
    windowActiveRef,
    selectionGateRef,
    requestOpenRef,
    webglHoldRef,
    onDprDeferredRef,
    paneStart,
  };
}

export const WEBGL_HOLD_TIMEOUT_MS = 500;

export function takeWebglLoadHold(hold: {current: boolean}, windowActive: boolean): boolean {
  if (!hold.current || !windowActive) return false;
  hold.current = false;
  return true;
}

export interface HoldTimerClock {
  schedule(fn: () => void, ms: number): unknown;
  cancel(id: unknown): void;
}

const realHoldTimerClock: HoldTimerClock = {
  schedule: (fn, ms) => after(ms, fn),
  cancel: (id) => (id as () => void)(),
};

export function armWebglHoldTimer(
  hold: {current: boolean},
  load: () => void,
  clock: HoldTimerClock = realHoldTimerClock,
): () => void {
  if (!hold.current) return () => undefined;
  const id = clock.schedule(() => {
    if (takeWebglLoadHold(hold, true)) load();
  }, WEBGL_HOLD_TIMEOUT_MS);
  return () => clock.cancel(id);
}

function disposePaneWebgl(
  refs: PaneRefs,
  webglPaneId: string,
  explicitTerm?: XTerm | null,
): void {
  const {webglAddonRef, xtermRef} = refs;
  const addon = webglAddonRef.current;
  if (!addon) return;
  const term = explicitTerm ?? xtermRef.current;
  disposeWebglAddonAndLoseContexts(addon, term?.element, () => {
    webglAddonRef.current = null;
    setWebglPaneEvictor(webglPaneId, null);
    releaseWebglSlot();
    reportRendererIf(xtermRef.current !== null, webglPaneId, "dom");
  });
}

export function webglFailureDetail(error: unknown): {errorName: string; message: string} {
  if (error instanceof Error) return {errorName: error.name, message: error.message};
  return {errorName: typeof error, message: String(error)};
}

export interface WebglPaneTerm {
  readonly element?: unknown;
  readonly rows: number;
  loadAddon(addon: WebglAddon): void;
  refresh(start: number, end: number): void;
}

function watchAtlasChanges(term: object, addon: WebglAddon): void {
  addon.onChangeTextureAtlas(() => {
    dprDeferOf(term)?.noteAtlasChange();
  });
}

export interface WebglRetainRefs {
  webglAddonRef: {current: WebglAddon | null};
  xtermRef: {readonly current: WebglPaneTerm | null};
  webglHoldRef: {current: boolean};
}

export function retainPaneWebgl(
  refs: WebglRetainRefs,
  webglPaneId: string,
  disposeWebglAddon: () => void,
  sessionIdRef: {readonly current: string},
): void {
  const {webglAddonRef, xtermRef, webglHoldRef} = refs;
  const term = xtermRef.current;
  if (!term || !isXtermOpened(term) || webglAddonRef.current) return;
  if (webglHoldRef.current) return;
  if (!claimWebglSlot(webglPaneId)) return;
  try {
    const addon = new WebglAddon();
    loadWithAtlasGuard(() => term.loadAddon(addon));
    watchAtlasChanges(term, addon);
    retainWebglSlot();
    webglAddonRef.current = addon;
    termTimings.rendererChanged(webglPaneId, "webgl");
    setWebglPaneEvictor(webglPaneId, () => {
      recordRenderEvent(sessionIdRef.current, "webgl-evicted", {slotsLive: liveWebglSlotCount()});
      disposeWebglAddon();
      if (term.rows > 0) term.refresh(0, term.rows - 1);
    });
  } catch (error) {
    logWebglFailureOnce(error);
    recordRenderEvent(sessionIdRef.current, "webgl-fallback", webglFailureDetail(error));
    webglAddonRef.current?.dispose();
    webglAddonRef.current = null;
  }
}

function recordFitFailure(sessionId: string, term: XTerm | null, forced: boolean): void {
  recordRenderEvent(sessionId, "fit-failed", {
    cols: term?.cols ?? 0,
    rows: term?.rows ?? 0,
    forced,
  });
}

function abortFit(term: XTerm | null, anchor: ViewAnchor | null): boolean {
  if (term && anchor) restoreViewAnchor(term, anchor);
  return false;
}

function usePaneRenderer(refs: PaneRefs, sessionId: string) {
  const {xtermRef, fitAddonRef, containerRef, windowActiveRef} = refs;

  const webglPaneId = useId();

  const sessionIdRef = useRef(sessionId);
  useEffect(() => {
    sessionIdRef.current = sessionId;
  }, [sessionId]);

  const disposeWebglAddon = useRef((explicitTerm?: XTerm | null) =>
    disposePaneWebgl(refs, webglPaneId, explicitTerm),
  ).current;

  const retainWebglAddon = useRef(() => {
    if (refs.paneStart.blocked) return;
    retainPaneWebgl(refs, webglPaneId, disposeWebglAddon, sessionIdRef);
  }).current;

  const safeFit = useRef((opts?: {forceDummy?: boolean}): boolean => {
    if (refs.paneStart.blocked) return false;
    const term = xtermRef.current;
    const anchor = windowActiveRef.current ? captureViewAnchor(term) : null;
    const fitted = guardedFitSize(term, fitAddonRef.current, containerRef.current, {
      ...opts,
      inactive: !windowActiveRef.current,
      onUnmeasurable: () =>
        recordFitFailure(sessionIdRef.current, term, opts?.forceDummy === true),
    });
    refs.paneStart.fitOk = fitted;
    if (!term || !fitted) return abortFit(term, anchor);

    if (anchor === null) term.scrollToBottom();
    else restoreViewAnchor(term, anchor);
    const range = refreshRangeAfterFit(term.rows);
    if (range) {
      term.refresh(range.start, range.end);
    }
    return true;
  }).current;

  return {webglPaneId, disposeWebglAddon, retainWebglAddon, safeFit, sessionIdRef};
}

function useSessionSignals(p: {
  sessionId: string;
  onPrintableKey: (() => void) | undefined;
  onSessionState: ((state: SessionState) => void) | undefined;
  onBellPending: ((pending: boolean) => void) | undefined;
  onCommandCompleted: (() => void) | undefined;
}) {
  const {sessionId, onPrintableKey, onSessionState, onBellPending, onCommandCompleted} = p;
  const exitedRef = useRef(false);
  const everActiveRef = useRef(false);
  const bellPendingRef = useRef(false);
  const promptPendingRef = useRef(false);
  const lastEmittedStateRef = useRef<SessionState | null>(null);
  const lastEmittedBellRef = useRef<boolean>(false);
  const onPrintableKeyRef = useRef(onPrintableKey);
  useEffect(() => {
    onPrintableKeyRef.current = onPrintableKey;
  }, [onPrintableKey]);

  useEffect(() => {
    exitedRef.current = false;
    everActiveRef.current = false;
    bellPendingRef.current = false;
    lastEmittedStateRef.current = null;
    lastEmittedBellRef.current = false;
    promptPendingRef.current = false;
    clearShellExit(sessionId);
    return () => clearShellExit(sessionId);
    // biome-ignore lint/correctness/useExhaustiveDependencies: intentional per-session reset
  }, [sessionId]);

  const onSessionStateRef = useRef(onSessionState);
  useEffect(() => {
    onSessionStateRef.current = onSessionState;
  }, [onSessionState]);
  const onBellPendingRef = useRef(onBellPending);
  useEffect(() => {
    onBellPendingRef.current = onBellPending;
  }, [onBellPending]);
  const emitBellPending = useRef(() => {
    const pending = bellPendingRef.current || promptPendingRef.current;
    if (pending !== lastEmittedBellRef.current) {
      lastEmittedBellRef.current = pending;
      onBellPendingRef.current?.(pending);
    }
  }).current;
  const onCommandCompletedRef = useRef(onCommandCompleted);
  useEffect(() => {
    onCommandCompletedRef.current = onCommandCompleted;
  }, [onCommandCompleted]);

  return {
    exitedRef,
    everActiveRef,
    bellPendingRef,
    promptPendingRef,
    lastEmittedStateRef,
    onPrintableKeyRef,
    onSessionStateRef,
    emitBellPending,
    onCommandCompletedRef,
  };
}

type SessionSignals = ReturnType<typeof useSessionSignals>;

function usePaneSocket(p: {
  sessionId: string;
  terminalInstance: XTerm | null;
  windowActive: boolean;
  attachPriority: number | undefined;
  onTitle: ((title: string) => void) | undefined;
  onStatusChange: ((status: SocketStatus) => void) | undefined;
  xtermRef: MutableRefObject<XTerm | null>;
  exitedRef: MutableRefObject<boolean>;
  frameHold: FirstFrameHold;
  readOnly: boolean;
}) {
  const {sessionId, terminalInstance, windowActive, attachPriority, onTitle, onStatusChange} = p;
  const {xtermRef, exitedRef, frameHold, readOnly} = p;
  const socket = useTerminalSocket({
    sessionId,
    terminal: terminalInstance,
    frameHold,
    readOnly,
    visible: windowActive,
    ...(attachPriority !== undefined ? { attachPriority } : {}),
    ...(onTitle !== undefined ? { onTitle } : {}),
    onExit: (code) => {
      exitedRef.current = true;
      recordShellExit(sessionId, code);
    },
    onPtyError: (info) => {
      const term = xtermRef.current;
      term?.writeln(`\r\n\x1b[31m[SigmaShake Terminal] ${info.message}\x1b[0m`);
      if (info.fatal) {
        exitedRef.current = true;
      }
    },
  });
  const {status: socketStatus, sendResize} = socket;

  useEffect(() => {
    onStatusChange?.(socketStatus);
  }, [socketStatus, onStatusChange]);

  const sendResizeRef = useRef<(cols: number, rows: number) => void>(sendResize);
  useEffect(() => {
    sendResizeRef.current = sendResize;
  }, [sendResize]);

  return {socket, sendResizeRef};
}

interface PostReplayFitDeps {
  socketStatus: SocketStatus;
  windowActive: boolean;
  xtermRef: MutableRefObject<XTerm | null>;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
  sendRedraw: (cols: number, rows: number) => void;
  screenRepaintedRef: MutableRefObject<boolean>;
  paneStart: PaneStart;
}

const FRAME_SCHEDULER = {
  request: (cb: () => void) => requestAnimationFrame(() => cb()),
  cancel: (id: number) => cancelAnimationFrame(id),
};

function postReplayFitEffect(p: PostReplayFitDeps): (() => void) | undefined {
  const {socketStatus, windowActive, xtermRef, safeFit, sendResizeRef, sendRedraw, screenRepaintedRef, paneStart} = p;
  if (socketStatus !== "connected") return;
  if (!windowActive) return;
  const term = xtermRef.current;
  if (!term) return;
  if (term.rows > 0) {
    term.refresh(0, term.rows - 1);
  }
  const attempt = (): boolean => {
    if (paneStart.firstFitPending) return waitFirstFit();
    if (!safeFit({forceDummy: true})) return false;
    finish();
    return true;
  };
  const finish = (): void => {
    sendResizeRef.current?.(term.cols, term.rows);
    sendRedraw(term.cols, term.rows);
    screenRepaintedRef.current = true;
  };
  let cancelRetry: (() => void) | null = null;
  let offFirstFit: (() => void) | null = null;
  const retryFit = () => {
    const cancel = retryOnFrames(attempt, POST_REPLAY_FIT_TRIES, FRAME_SCHEDULER);
    return () => {
      const late = cancelRetry;
      cancelRetry = null;
      cancel();
      offFirstFit?.();
      late?.();
    };
  };
  const waitFirstFit = (): boolean => {
    offFirstFit?.();
    offFirstFit = paneStart.onFirstFit((ok) => {
      if (!ok) {
        cancelRetry = retryFit();
        return;
      }
      finish();
    });
    return true;
  };
  if (!paneStart.firstFitPending) return retryFit();
  waitFirstFit();
  return () => {
    offFirstFit?.();
    cancelRetry?.();
  };
}

export function usePostReplayFit(p: PostReplayFitDeps) {
  const {socketStatus, windowActive, safeFit, sendRedraw} = p;
  useEffect(() => postReplayFitEffect(p), [socketStatus, safeFit, sendRedraw, windowActive]);
}

function useWebglFocus(p: {
  refs: PaneRefs;
  webglPaneId: string;
  retainWebglAddon: () => void;
  windowActive: boolean;
  attachPriority: number | undefined;
}) {
  const {refs, webglPaneId, retainWebglAddon, windowActive, attachPriority} = p;
  const {xtermRef, webglAddonRef} = refs;
  useEffect(() => () => releaseWebglPane(webglPaneId), [webglPaneId]);
  const webglFocused = windowActive && attachPriority === PRIORITY_FOCUSED;
  useEffect(() => {
    setWebglPaneFocus(webglPaneId, webglFocused);
    if (!webglFocused) return;
    refs.paneStart.promote();
    const term = xtermRef.current;
    if (!term || webglAddonRef.current) return;
    retainWebglAddon();
    if (webglAddonRef.current && term.rows > 0) term.refresh(0, term.rows - 1);
  }, [webglFocused, webglPaneId, retainWebglAddon]);
}

function useWindowActiveTransition(p: {
  xtermRef: MutableRefObject<XTerm | null>;
  selectionGateRef: MutableRefObject<HiddenSelectionGate | null>;
  windowActive: boolean;
  webglHoldRef: MutableRefObject<boolean>;
  disposeWebglAddon: () => void;
  retainWebglAddon: () => void;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
}) {
  const {xtermRef, selectionGateRef, windowActive, webglHoldRef, disposeWebglAddon, retainWebglAddon, safeFit, sendResizeRef} = p;
  const isFirstActiveRenderRef = useRef(true);
  useEffect(() => {
    if (isFirstActiveRenderRef.current) {
      isFirstActiveRenderRef.current = false;
      return;
    }
    const term = xtermRef.current;
    if (!term) return;

    if (!windowActive) {
      webglHoldRef.current = true;
      disposeWebglAddon();
      return;
    }

    selectionGateRef.current?.release();
    const cancelHoldTimer = armWebglHoldTimer(webglHoldRef, () => {
      retainWebglAddon();
      if (term.rows > 0) term.refresh(0, term.rows - 1);
    });
    retainWebglAddon();
    if (term.rows > 0) {
      term.refresh(0, term.rows - 1);
    }
    if (safeFit({forceDummy: true})) sendResizeRef.current?.(term.cols, term.rows);
    return cancelHoldTimer;
  }, [windowActive, disposeWebglAddon, retainWebglAddon, safeFit]);
}

const SESSION_STATE_POLL_MS = 500;
export const OUTPUT_TICK_EVERY = 4;

export function shouldNotifyOutput(tick: number, lastOutputMs: number, notifiedOutputMs: number): boolean {
  return tick % OUTPUT_TICK_EVERY === 0 && lastOutputMs !== notifiedOutputMs;
}

function useSessionStatePoll(p: {
  sessionId: string;
  socketStatus: SocketStatus;
  lastOutputMsRef: MutableRefObject<number>;
  signals: SessionSignals;
  onOutputTick: (() => void) | undefined;
}) {
  const {sessionId, socketStatus, lastOutputMsRef, signals, onOutputTick} = p;
  const {exitedRef, everActiveRef, bellPendingRef, lastEmittedStateRef, onSessionStateRef, emitBellPending} = signals;
  const socketStatusRef = useRef<SocketStatus>(socketStatus);
  useEffect(() => {
    socketStatusRef.current = socketStatus;
  }, [socketStatus]);
  const onOutputTickRef = useRef(onOutputTick);
  useEffect(() => {
    onOutputTickRef.current = onOutputTick;
  }, [onOutputTick]);
  const outputTickRef = useRef(0);
  const notifiedOutputMsRef = useRef(0);

  useEffect(() => {
    return startVisiblePoll(() => {
      const lastOutputMs = lastOutputMsRef.current;
      if (lastOutputMs > 0) {
        everActiveRef.current = true;
      }

      const now = Date.now();

      if (bellPendingRef.current && lastOutputMs > 0 && (now - lastOutputMs) < ACTIVE_MS) {
        bellPendingRef.current = false;
      }

      const state = deriveSessionState({
        exited: exitedRef.current,
        wsStatus: socketStatusRef.current,
        everActive: everActiveRef.current,
        lastOutputMs,
        bellPending: bellPendingRef.current,
        now,
      });

      if (state !== lastEmittedStateRef.current) {
        lastEmittedStateRef.current = state;
        onSessionStateRef.current?.(state);
      }

      emitBellPending();

      outputTickRef.current += 1;
      if (shouldNotifyOutput(outputTickRef.current, lastOutputMs, notifiedOutputMsRef.current)) {
        notifiedOutputMsRef.current = lastOutputMs;
        onOutputTickRef.current?.();
      }
    }, SESSION_STATE_POLL_MS);
    // biome-ignore lint/correctness/useExhaustiveDependencies: intentional stable interval
  }, [sessionId, lastOutputMsRef]);

  return socketStatusRef;
}

interface PaneLook {
  theme: ITheme | undefined;
  fontFamily: string;
  fontSize: number;
  opacity: number;
}

interface MountDeps {
  refs: PaneRefs;
  signals: SessionSignals;
  isReplayingRef: MutableRefObject<boolean>;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
  look: PaneLook;
  windowActive: boolean;
  webglPaneId: string;
  sessionIdRef: {readonly current: string};
  retainWebglAddon: () => void;
  disposeWebglAddon: (explicitTerm?: XTerm | null) => void;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  closeSocket: () => void;
  setTerminalInstance: (term: XTerm | null) => void;
  setOpenFailed: (failed: boolean) => void;
  recordOpenFailure: () => void;
  frameHold: FirstFrameHold;
  onFocus: (() => void) | undefined;
}

interface PaneXterm {
  term: XTerm;
  fitAddon: FitAddon;
  searchAddon: SearchAddon;
  csiSyncSetDisposable: IDisposable;
  csiSyncResetDisposable: IDisposable;
  openXtermDom: () => void;
}

function createPaneXterm(look: PaneLook, container: HTMLElement): PaneXterm {
  const {theme, fontFamily, fontSize, opacity} = look;
  const term = new XTerm({
    ...paneTerminalOptions({theme, fontFamily, fontSize, opacity}),
    linkHandler: {activate: openTerminalHyperlink},
  });
  syncCursorBlink(term);

  const fitAddon = new FitAddon();
  const webLinksAddon = new WebLinksAddon(openTerminalHyperlink);
  const searchAddon = new SearchAddon();
  const unicode11Addon = new Unicode11Addon();

  term.loadAddon(fitAddon);
  term.loadAddon(webLinksAddon);
  term.loadAddon(searchAddon);
  term.loadAddon(unicode11Addon);

  term.unicode.activeVersion = "11";

  const openXtermDom = (): void => {
    term.open(container);
    installDprDefer(term);
  };

  const csiSyncSetDisposable = term.parser.registerCsiHandler(
    {prefix: "?", final: "h"},
    csiSyncOutputHandler,
  );
  const csiSyncResetDisposable = term.parser.registerCsiHandler(
    {prefix: "?", final: "l"},
    csiSyncOutputHandler,
  );
  return {
    term,
    fitAddon,
    searchAddon,
    csiSyncSetDisposable,
    csiSyncResetDisposable,
    openXtermDom,
  };
}

function bindZoomSettle(refs: PaneRefs, term: XTerm): void {
  const defer = dprDeferOf(term);
  defer?.bind(() => {
    const deferred = refs.onDprDeferredRef.current;
    if (deferred) deferred();
    else defer.flush();
  });
}

function installWebglLossGuard(d: MountDeps, term: XTerm): () => void {
  const {refs, disposeWebglAddon, safeFit, sendResizeRef} = d;
  const onWebglContextLostCapture = () => {
    recordRenderEvent(d.sessionIdRef.current, "webgl-context-loss", {
      hadAddon: refs.webglAddonRef.current !== null,
    });
    disposeWebglAddon();
    fitThenSend(
      refs.windowActiveRef.current,
      term,
      () => safeFit({forceDummy: true}),
      sendResizeRef.current,
    );
  };
  const webglLossTarget = term.element;
  webglLossTarget?.addEventListener(
    "webglcontextlost",
    onWebglContextLostCapture,
    true,
  );
  return () => {
    webglLossTarget?.removeEventListener(
      "webglcontextlost",
      onWebglContextLostCapture,
      true,
    );
  };
}

interface InputStartTracker {
  awaiting: boolean;
  start: {absRow: number; col: number} | null;
}

function moveCursorOnClick(
  term: XTerm,
  e: MouseEvent,
  clickDown: {x: number; y: number},
  track: InputStartTracker,
): void {
  const screen = term.element?.querySelector(".xterm-screen");
  if (!screen || !term.element) return;
  const overLink = isOverLink(term.element, screen);
  if (!isPlainMouseUp(e, clickDown, term.hasSelection(), overLink)) return;
  const rect = screen.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return;
  const {col, row} = pointToCell(e, rect, term.cols, term.rows);
  const active = term.buffer.active;
  const bound = track.awaiting
    ? {absRow: active.baseY + active.cursorY, col: active.cursorX}
    : track.start;
  const seq = clickToCursorKeys(
    term,
    col,
    active.viewportY + row,
    bound,
  );
  if (seq) term.input(seq, true);
}

function installClickToCursor(term: XTerm, track: InputStartTracker): () => void {
  let clickDown = {x: 0, y: 0};
  const onClickDown = (e: MouseEvent) => {
    clickDown = {x: e.clientX, y: e.clientY};
  };
  const onClickUp = (e: MouseEvent) => moveCursorOnClick(term, e, clickDown, track);
  const clickTarget = term.element;
  clickTarget?.addEventListener("mousedown", onClickDown);
  clickTarget?.addEventListener("mouseup", onClickUp);
  return () => {
    clickTarget?.removeEventListener("mousedown", onClickDown);
    clickTarget?.removeEventListener("mouseup", onClickUp);
  };
}

function handleOsc133(
  data: string,
  track: InputStartTracker,
  isReplayingRef: MutableRefObject<boolean>,
  onCommandCompletedRef: MutableRefObject<(() => void) | undefined>,
): boolean {
  const variant = parseOsc133Variant(data);
  if (variant === null) return false;
  if (variant === "A") {
    track.awaiting = true;
    track.start = null;
  }
  if (shouldFireCommandCompleted(variant, isReplayingRef.current)) {
    onCommandCompletedRef.current?.();
  }
  return true;
}

function noteInputData(term: XTerm, data: string, track: InputStartTracker): void {
  if (track.awaiting) {
    const active = term.buffer.active;
    track.start = {
      absRow: active.baseY + active.cursorY,
      col: active.cursorX,
    };
    track.awaiting = false;
  }
  if (data.includes("\r")) {
    track.start = null;
    track.awaiting = false;
  }
}

function oscNotifyHandler(
  code: number,
  bellPendingRef: MutableRefObject<boolean>,
): (data: string) => boolean {
  return (data: string): boolean => {
    if (attentionFromOsc(code, data) !== "needs-response") return false;
    bellPendingRef.current = true;
    return true;
  };
}

interface BurstDetector {
  noteWrite(data: string | Uint8Array): void;
  clear(): void;
}

function createBurstDetector(
  isReplayingRef: MutableRefObject<boolean>,
  onCommandCompletedRef: MutableRefObject<(() => void) | undefined>,
): BurstDetector {
  let burstState: BurstState = INITIAL_BURST_STATE;
  let burstIdleTimer: (() => void) | null = null;

  const clearBurstIdleTimer = () => {
    if (burstIdleTimer !== null) {
      burstIdleTimer();
      burstIdleTimer = null;
    }
  };

  const pollBurstIdle = () => {
    burstIdleTimer = null;
    const result = nextBurstState(burstState, { bytes: 0, nowMs: Date.now() });
    burstState = result.state;
    if (shouldFireBurstFinished(result.fire, isReplayingRef.current)) {
      onCommandCompletedRef.current?.();
    }
  };

  return {
    noteWrite(data) {
      if (isReplayingRef.current) return;
      const result = nextBurstState(burstState, {
        bytes: writeByteLength(data),
        nowMs: Date.now(),
      });
      burstState = result.state;
      clearBurstIdleTimer();
      burstIdleTimer = after(BURST_IDLE_MS, pollBurstIdle);
    },
    clear: clearBurstIdleTimer,
  };
}

interface PromptDetector {
  armScan(): void;
  noteKey(): void;
  clear(): void;
}

function createPromptDetector(
  term: XTerm,
  promptPendingRef: MutableRefObject<boolean>,
  emitBellPending: () => void,
): PromptDetector {
  let promptState: PromptState = INITIAL_PROMPT_STATE;
  let promptScanTimer: (() => void) | null = null;

  const clearPromptScanTimer = () => {
    if (promptScanTimer !== null) {
      promptScanTimer();
      promptScanTimer = null;
    }
  };

  const applyPromptState = (next: PromptState) => {
    promptState = next;
    if (next.pending !== promptPendingRef.current) {
      promptPendingRef.current = next.pending;
      emitBellPending();
    }
  };

  const scanPrompt = () => {
    promptScanTimer = null;
    applyPromptState(
      nextPromptState(promptState, {
        kind: "scan",
        lines: readPromptTailLines(term.buffer.active, term.rows),
      }),
    );
  };

  return {
    armScan() {
      if (promptScanTimer === null) {
        promptScanTimer = after(PROMPT_SCAN_MS, scanPrompt);
      }
    },
    noteKey() {
      applyPromptState(nextPromptState(promptState, { kind: "key" }));
    },
    clear: clearPromptScanTimer,
  };
}

function installWriteFilter(term: XTerm, burst: BurstDetector): () => void {
  const dimRewriter = createDimSgrRewriter();
  const originalTermReset = term.reset.bind(term);
  term.reset = (): void => {
    dimRewriter.reset();
    originalTermReset();
  };
  const originalTermWrite = term.write.bind(term);
  term.write = (data: string | Uint8Array, callback?: () => void): void => {
    noteTerminalOutput(data.length);
    burst.noteWrite(data);
    if (typeof data === "string") {
      const heldBytes = dimRewriter.flush();
      if (heldBytes.length > 0) originalTermWrite(heldBytes);
      originalTermWrite(data, callback);
    } else {
      originalTermWrite(dimRewriter.rewrite(data), callback);
    }
  };
  return () => {
    term.write = originalTermWrite;
    term.reset = originalTermReset;
  };
}

function isExitFocusChord(event: KeyboardEvent): boolean {
  return (
    event.type === "keydown" &&
    event.ctrlKey &&
    event.shiftKey &&
    !event.altKey &&
    !event.metaKey &&
    event.key === "ArrowUp"
  );
}

function postExitFocus(): void {
  if (window.parent !== window) {
    try {
      window.parent.postMessage(
        { source: "ssg-terminal", type: "exit-focus" },
        window.location.origin,
      );
    } catch {
    }
  }
}

function handlePaneKey(
  event: KeyboardEvent,
  term: XTerm,
  dropControllerRef: MutableRefObject<TerminalDropController | null>,
  prompt: PromptDetector,
  onPrintableKeyRef: MutableRefObject<(() => void) | undefined>,
): boolean {
  if (dropControllerRef.current?.handleKey(event) === false) {
    return false;
  }
  if (isExitFocusChord(event)) {
    postExitFocus();
    return false;
  }
  if (event.type === "keydown" && isAnswerKey(event)) {
    prompt.noteKey();
  }
  if (
    event.type === "keydown" &&
    isChecklistTypingKey(event)
  ) {
    onPrintableKeyRef.current?.();
  }
  if (isShiftBackspaceWordDelete(event)) {
    event.preventDefault();
    term.scrollToBottom();
    term.input(WORD_RUBOUT_BYTES, true);
    return false;
  }
  return true;
}

function runAfterOpenXtermDom(d: MountDeps, term: XTerm, inputStart: InputStartTracker): () => void {
  const {refs, signals, safeFit} = d;
  refs.selectionGateRef.current = gateHiddenSelectionRefresh(
    term,
    () => !refs.windowActiveRef.current,
  );

  const removeWebglLossGuard = installWebglLossGuard(d, term);
  const removeClickToCursor = installClickToCursor(term, inputStart);
  const stopCursorBlinkWatch = watchCursorBlink(term);

  let rafId = 0;
  const startRenderer = (): void => {
    if (refs.windowActiveRef.current) {
      d.retainWebglAddon();
    }
    reportRendererIf(refs.webglAddonRef.current === null, d.webglPaneId, "dom");
    rafId = requestAnimationFrame(() => {
      safeFit({forceDummy: true});
      refs.paneStart.firstFitDone();
    });
  };

  const onTextareaFocus = () => {
    refs.paneStart.promote();
    d.onFocus?.();
    signals.bellPendingRef.current = false;
  };
  term.textarea?.addEventListener("focus", onTextareaFocus);
  const onInputScroll = (): void => term.scrollToBottom();
  term.element?.addEventListener("paste", onInputScroll, true);
  term.textarea?.addEventListener("compositionstart", onInputScroll, true);
  term.textarea?.addEventListener("input", onInputScroll, true);

  refs.paneStart.arm({
    queue: renderStartQueue,
    id: d.webglPaneId,
    begin: startRenderer,
    onFirstFit: (ok) => {
      if (ok && refs.windowActiveRef.current && !d.isReplayingRef.current) {
        d.sendResizeRef.current?.(term.cols, term.rows);
      }
    },
  });

  return () => {
    refs.paneStart.dispose();
    cancelAnimationFrame(rafId);
    term.textarea?.removeEventListener("focus", onTextareaFocus);
    term.element?.removeEventListener("paste", onInputScroll, true);
    term.textarea?.removeEventListener("compositionstart", onInputScroll, true);
    term.textarea?.removeEventListener("input", onInputScroll, true);
    removeClickToCursor();
    stopCursorBlinkWatch();
    removeWebglLossGuard();
  };
}

function startPaneOpen(d: MountDeps, paneOpen: PaneOpen, visibleAtMount: boolean): void {
  const {refs} = d;
  if (!visibleAtMount || refs.paneStart.focused) {
    paneOpen.request(refs.windowActiveRef.current);
    return;
  }
  refs.paneStart.deferOpen({
    queue: renderStartQueue,
    id: `${d.webglPaneId}:open`,
    open: () => {
      paneOpen.request(refs.windowActiveRef.current);
    },
  });
}

function mountPaneTerminal(d: MountDeps): (() => void) | undefined {
  const {refs, signals, isReplayingRef, closeSocket} = d;
  const {bellPendingRef, onCommandCompletedRef} = signals;
  const container = refs.containerRef.current;
  if (!container) return;

  const {
    term,
    fitAddon,
    searchAddon,
    csiSyncSetDisposable,
    csiSyncResetDisposable,
    openXtermDom,
  } = createPaneXterm(d.look, container);

  refs.xtermRef.current = term;
  refs.fitAddonRef.current = fitAddon;
  refs.searchAddonRef.current = searchAddon;
  const inputStart: InputStartTracker = {awaiting: false, start: null};

  let undoDom: (() => void) | null = null;
  const visibleAtMount = refs.windowActiveRef.current;
  const paneOpen = createPaneOpen({
    open: openXtermDom,
    afterOpen: () => {
      d.setOpenFailed(false);
      bindZoomSettle(refs, term);
      undoDom = runAfterOpenXtermDom(d, term, inputStart);
      if (!visibleAtMount) d.frameHold.arm();
    },
    onFailure: (error) => {
      console.warn("[ssg-term] xterm open failed; the pane shows a retry", error);
      refs.paneStart.openFailed();
      d.frameHold.reset();
      d.setOpenFailed(true);
      d.recordOpenFailure();
    },
  });
  refs.requestOpenRef.current = () => paneOpen.request(refs.windowActiveRef.current);
  startPaneOpen(d, paneOpen, visibleAtMount);

  d.setTerminalInstance(term);

  const bellDisposable = term.onBell(() => {
    bellPendingRef.current = true;
  });

  const oscCommandFinishedDisposable = term.parser.registerOscHandler(
    133,
    (data) => handleOsc133(data, inputStart, isReplayingRef, onCommandCompletedRef),
  );

  const inputStartDisposable = term.onData((data) => noteInputData(term, data, inputStart));

  const keyTimingDisposable = term.onKey(termTimings.keyTyped);
  const keyScrollDisposable = term.onKey(() => term.scrollToBottom());
  const renderTimingDisposable = term.onRender(termTimings.painted);

  const oscIterm2Disposable = term.parser.registerOscHandler(
    9,
    oscNotifyHandler(9, bellPendingRef),
  );
  const oscRxvtNotifyDisposable = term.parser.registerOscHandler(
    777,
    oscNotifyHandler(777, bellPendingRef),
  );
  const oscKittyNotifyDisposable = term.parser.registerOscHandler(
    99,
    oscNotifyHandler(99, bellPendingRef),
  );

  const burst = createBurstDetector(isReplayingRef, onCommandCompletedRef);
  const prompt = createPromptDetector(term, signals.promptPendingRef, signals.emitBellPending);
  const restoreWrites = installWriteFilter(term, burst);

  const writeParsedDisposable = term.onWriteParsed(() => {
    termTimings.outputParsed();
    prompt.armScan();
  });

  const selectionDisposable = term.onSelectionChange(() => {
    handleAutoCopySelectionChange(term, () => document.execCommand("copy"), hostCopy);
  });

  term.attachCustomKeyEventHandler((event) =>
    handlePaneKey(event, term, refs.dropControllerRef, prompt, signals.onPrintableKeyRef),
  );

  let disposed = false;
  return () => {
    if (disposed) return;
    disposed = true;

    paneOpen.dispose();
    refs.paneStart.dispose();
    refs.requestOpenRef.current = null;
    d.frameHold.reset();
    undoDom?.();

    bellDisposable.dispose();
    oscCommandFinishedDisposable.dispose();
    inputStartDisposable.dispose();
    keyTimingDisposable.dispose();
    keyScrollDisposable.dispose();
    renderTimingDisposable.dispose();
    oscIterm2Disposable.dispose();
    oscRxvtNotifyDisposable.dispose();
    oscKittyNotifyDisposable.dispose();
    selectionDisposable.dispose();
    writeParsedDisposable.dispose();
    csiSyncSetDisposable.dispose();
    csiSyncResetDisposable.dispose();

    burst.clear();
    prompt.clear();
    restoreWrites();
    refs.selectionGateRef.current?.dispose();
    refs.selectionGateRef.current = null;

    closeSocket();

    d.setTerminalInstance(null);
    refs.xtermRef.current = null;
    refs.fitAddonRef.current = null;
    refs.searchAddonRef.current = null;

    d.disposeWebglAddon(term);

    term.dispose();
  };
}

function useXtermMount(sessionId: string, openAttempt: number, deps: MountDeps) {
  useEffect(() => mountPaneTerminal(deps), [sessionId, openAttempt]);
}

function useDropController(p: {
  refs: PaneRefs;
  terminalInstance: XTerm | null;
  sessionId: string;
  socketStatusRef: MutableRefObject<SocketStatus>;
}) {
  const {refs, terminalInstance, sessionId, socketStatusRef} = p;
  const {wrapperRef, dropControllerRef} = refs;
  useEffect(() => {
    const el = wrapperRef.current;
    if (!el || !terminalInstance) return;
    const drop = installTerminalDrop({
      container: el,
      term: terminalInstance,
      getSessionId: () => (isPeerSessionId(sessionId) ? null : sessionId),
      isConnected: () => socketStatusRef.current === "connected",
    });
    dropControllerRef.current = drop;
    return () => {
      dropControllerRef.current = null;
      drop.cleanup();
    };
  }, [terminalInstance, sessionId]);
}

function fitTargetOf(
  windowActiveRef: MutableRefObject<boolean>,
  xtermRef: MutableRefObject<XTerm | null>,
  isReplayingRef: MutableRefObject<boolean>,
): XTerm | null {
  if (!windowActiveRef.current) return null;
  const term = xtermRef.current;
  if (!term) return null;
  if (isReplayingRef.current) return null;
  return term;
}

function makeFitTriggers(p: {
  refs: PaneRefs;
  isReplayingRef: MutableRefObject<boolean>;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
}) {
  const {refs, isReplayingRef, safeFit, sendResizeRef} = p;
  const {windowActiveRef, xtermRef} = refs;

  const tryFitAndResize = () => {
    const term = fitTargetOf(windowActiveRef, xtermRef, isReplayingRef);
    if (!term) return;
    if (!safeFit()) return;
    sendResizeRef.current?.(term.cols, term.rows);
  };

  const tryForceFitAndResize = () => {
    const term = fitTargetOf(windowActiveRef, xtermRef, isReplayingRef);
    if (!term) return;
    if (!safeFit({forceDummy: true})) return;
    sendResizeRef.current?.(term.cols, term.rows);
  };

  return {tryFitAndResize, tryForceFitAndResize};
}

function loadHeldWebglOnShow(refs: PaneRefs, retainWebglAddon: () => void): void {
  if (!takeWebglLoadHold(refs.webglHoldRef, refs.windowActiveRef.current)) return;
  retainWebglAddon();
  const term = refs.xtermRef.current;
  if (term && term.rows > 0) term.refresh(0, term.rows - 1);
}

export function zoomRank(refs: {
  xtermRef: {readonly current: {readonly textarea?: unknown} | null};
  windowActiveRef: {readonly current: boolean};
}): number {
  const textarea = refs.xtermRef.current?.textarea;
  if (textarea && typeof document !== "undefined" && document.activeElement === textarea) {
    return 0;
  }
  return refs.windowActiveRef.current ? 1 : 2;
}

function makeZoomSettle(
  refs: PaneRefs,
  fit: () => void,
  forceFit: () => void,
) {
  const dprDefer = () => {
    const term = refs.xtermRef.current;
    return term ? dprDeferOf(term) : null;
  };
  const settle = createZoomSettle(
    () => {
      dprDefer()?.flush();
    },
    undefined,
    () => zoomRank(refs),
  );
  let forced = false;
  const restart = () =>
    settle.restart(() => {
      const wasForced = forced;
      forced = false;
      try {
        if (wasForced) forceFit();
        else fit();
      } finally {
        endZoomPane(refs);
      }
    });
  refs.onDprDeferredRef.current = () => {
    noteZoomStep(refs);
    restart();
  };
  return {
    fitOrSettle(fitNow: () => void, force = false) {
      if (!settle.isPending() && dprDefer()?.hasPending() !== true) {
        fitNow();
        return;
      }
      forced = forced || force;
      restart();
    },
    dispose() {
      settle.cancel();
      forced = false;
      refs.onDprDeferredRef.current = null;
      endZoomPane(refs);
    },
  };
}

export function createSizeChangeWatch(read: () => readonly [number, number]): {changed(): boolean} {
  let seen: readonly [number, number] | null = null;
  return {
    changed(): boolean {
      const now = read();
      const before = seen;
      seen = now;
      return before !== null && (before[0] !== now[0] || before[1] !== now[1]);
    },
  };
}

function useFitObservers(p: {
  refs: PaneRefs;
  isReplayingRef: MutableRefObject<boolean>;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
  retainWebglAddon: () => void;
}) {
  const {containerRef} = p.refs;
  const {safeFit, retainWebglAddon} = p;
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const {tryFitAndResize, tryForceFitAndResize} = makeFitTriggers(p);

    const zoom = makeZoomSettle(p.refs, tryFitAndResize, tryForceFitAndResize);

    const sizeWatch = createSizeChangeWatch(() => [el.clientWidth, el.clientHeight]);
    const resizeObserver = new ResizeObserver(() => {
      if (isPaneDragActive()) return;
      if (sizeWatch.changed()) p.refs.paneStart.promote();
      zoom.fitOrSettle(() => tryFitAndResize());
    });
    resizeObserver.observe(el);
    const offDragPromote = onPaneDragEnd(() => p.refs.paneStart.promote());
    const offDragEnd = onPaneDragEnd(() =>
      zoom.fitOrSettle(() => tryFitAndResize()),
    );

    const intersectionObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          loadHeldWebglOnShow(p.refs, retainWebglAddon);
          zoom.fitOrSettle(() => {
            tryForceFitAndResize();
          }, true);
        }
      }
    });
    intersectionObserver.observe(el);

    return () => {
      offDragPromote();
      offDragEnd();
      zoom.dispose();
      resizeObserver.disconnect();
      intersectionObserver.disconnect();
    };
  }, [safeFit]);
}

function measureCellSize(
  term: XTerm,
  container: HTMLElement,
): {cellWidth: number; cellHeight: number; xtermScreen: Element | null} {
  const xtermScreen = container.querySelector(".xterm-screen");
  const xtermRows = container.querySelector(".xterm-rows");

  if (!(xtermRows instanceof HTMLElement && xtermScreen instanceof HTMLElement)) {
    return {cellWidth: 0, cellHeight: 0, xtermScreen};
  }
  const rowCount = term.rows > 0 ? term.rows : 1;
  const cellHeight = xtermRows.clientHeight / rowCount;

  const measureEl = container.querySelector(
    ".xterm-char-measure-element",
  );
  if (measureEl instanceof HTMLElement && measureEl.clientWidth > 0) {
    return {cellWidth: measureEl.clientWidth, cellHeight, xtermScreen};
  }
  const cols = term.cols > 0 ? term.cols : 80;
  return {cellWidth: xtermScreen.clientWidth / cols, cellHeight, xtermScreen};
}

function caretRectOf(term: XTerm | null, container: HTMLElement | null): CaretRect | null {
  if (!term || !container) return null;

  const buf = term.buffer.active;
  const cursorX = buf.cursorX;
  const cursorY = buf.cursorY;

  const {cellWidth, cellHeight, xtermScreen} = measureCellSize(term, container);
  if (cellWidth <= 0 || cellHeight <= 0) return null;

  const screenRect = (xtermScreen ?? container).getBoundingClientRect();
  if (screenRect.width === 0 || screenRect.height === 0) return null;

  const left   = screenRect.left + cursorX * cellWidth;
  const top    = screenRect.top  + cursorY * cellHeight;
  const height = cellHeight;
  const bottom = top + height;

  return { left, top, bottom, height };
}

function focusPane(refs: PaneRefs): void {
  refs.paneStart.promote();
  refs.xtermRef.current?.focus();
}

function useOpenOnActivation(
  windowActive: boolean,
  requestOpenRef: MutableRefObject<(() => boolean) | null>,
) {
  useEffect(() => {
    if (!windowActive) return;
    requestOpenRef.current?.();
  }, [windowActive]);
}

function searchPane(searchAddon: SearchAddon | null, term: XTerm | null, query: string): void {
  if (!searchAddon) return;
  if (!term || !isXtermOpened(term)) return;
  if (!query) {
    return;
  }
  searchAddon.findNext(query, {
    regex: false,
    wholeWord: false,
    caseSensitive: false,
    incremental: false,
  });
}

const REFRESH_MIN_GAP_MS = 1000;

function refreshRenderOf(p: {
  refs: PaneRefs;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
  isReplayingRef: MutableRefObject<boolean>;
  socketStatusRef: MutableRefObject<SocketStatus>;
  lastRefreshRef: MutableRefObject<number>;
  getPtySize: () => {cols: number; rows: number} | null;
  sendRedrawForced: (cols: number, rows: number) => void;
}): void {
  const {refs, safeFit, sendResizeRef, isReplayingRef, socketStatusRef, lastRefreshRef, getPtySize, sendRedrawForced} = p;
  const {windowActiveRef, xtermRef} = refs;
  const term = fitTargetOf(windowActiveRef, xtermRef, isReplayingRef);
  if (!term || socketStatusRef.current !== "connected") return;
  const now = performance.now();
  if (now - lastRefreshRef.current < REFRESH_MIN_GAP_MS) return;
  lastRefreshRef.current = now;
  term.clearTextureAtlas();
  if (!safeFit({forceDummy: true})) return;
  const pty = getPtySize();
  if (pty !== null && (pty.cols !== term.cols || pty.rows !== term.rows)) sendResizeRef.current?.(term.cols, term.rows);
  else sendRedrawForced(term.cols, term.rows);
}

function buildTerminalHandle(p: {
  refs: PaneRefs;
  safeFit: (opts?: {forceDummy?: boolean}) => boolean;
  sendResizeRef: MutableRefObject<(cols: number, rows: number) => void>;
  screenRepaintedRef: MutableRefObject<boolean>;
  sendInput: (data: string) => void;
  sendInputNow: (data: string) => boolean;
  isReplayingRef: MutableRefObject<boolean>;
  socketStatusRef: MutableRefObject<SocketStatus>;
  lastRefreshRef: MutableRefObject<number>;
  getPtySize: () => {cols: number; rows: number} | null;
  sendRedrawForced: (cols: number, rows: number) => void;
}): TerminalHandle {
  const {refs, safeFit, sendResizeRef, screenRepaintedRef, sendInput, sendInputNow} = p;
  const {xtermRef, windowActiveRef, searchAddonRef, containerRef} = refs;
  return {
    focus() {
      focusPane(refs);
    },
    getPromptLine() {
      const term = xtermRef.current;
      if (!term) return "";
      return promptLineOf(readPromptTailLines(term.buffer.active, term.rows));
    },
    snapshotScreen(): ScreenSnapshot | null { return snapshotOf(xtermRef.current, screenRepaintedRef.current); },
    getViewAnchor() { return captureViewAnchor(xtermRef.current); },
    fit() { fitAndSend(xtermRef.current, windowActiveRef.current, () => safeFit(), sendResizeRef.current); },
    redraw() { fitAndSend(xtermRef.current, windowActiveRef.current, () => safeFit({forceDummy: true}), sendResizeRef.current); },
    refreshRender() {
      refreshRenderOf(p);
    },
    sendInput(data: string) {
      sendInput(data);
    },
    trySendInput(data: string) {
      return sendInputNow(data);
    },
    search(query: string) {
      searchPane(searchAddonRef.current, xtermRef.current, query);
    },
    getCaretRect(): CaretRect | null {
      return caretRectOf(xtermRef.current, containerRef.current);
    },
    clear() {
      xtermRef.current?.clear();
    },
    hasSelection() {
      return xtermRef.current?.hasSelection() ?? false;
    },
    getSelection() {
      return xtermRef.current?.getSelection() ?? "";
    },
    getSelectionOneLine() {
      const t = xtermRef.current;
      return t ? joinWrappedLines(t.getSelection(), t.cols) : "";
    },
    selectAll() {
      xtermRef.current?.selectAll();
    },
    isMouseTrackingActive() {
      const mode = xtermRef.current?.modes.mouseTrackingMode;
      return !!mode && mode !== "none";
    },
  };
}

const PANE_OPEN_ERROR_STYLE = {
  position: "absolute",
  inset: 0,
  display: "flex",
  flexDirection: "column",
  alignItems: "center",
  justifyContent: "center",
  gap: 8,
  padding: 8,
  boxSizing: "border-box",
  textAlign: "center",
} as const;

export function PaneOpenError({
  onRetry,
  retryDisabled = false,
  exhausted = false,
}: {
  onRetry: () => void;
  retryDisabled?: boolean;
  exhausted?: boolean;
}) {
  return (
    <div style={PANE_OPEN_ERROR_STYLE}>
      <p role="alert">
        {exhausted
          ? `The terminal could not start after ${OPEN_ATTEMPT_LIMIT} attempts.`
          : "The terminal could not start."}
      </p>
      <button type="button" onClick={onRetry} disabled={retryDisabled || exhausted}>
        Retry
      </button>
    </div>
  );
}

export function disconnectedPeerOf(sessionId: string, status: SocketStatus, exited: boolean): string | null {
  if (status !== "closed" || exited) return null;
  return parsePeerSessionId(sessionId)?.peer ?? null;
}

export function PaneDisconnected({ peer, onReconnect }: { peer: string; onReconnect: () => void }) {
  return (
    <div style={PANE_OPEN_ERROR_STYLE} data-testid="pane-peer-disconnected">
      <p role="status">Disconnected from {peer}</p>
      <button type="button" onClick={onReconnect}>
        Reconnect
      </button>
    </div>
  );
}

function PaneOverlays({
  showSkeleton,
  reattachWaiting,
  openFailed,
  openRetryReady,
  openExhausted,
  onRetryOpen,
  disconnectedPeer,
  onReconnect,
}: {
  showSkeleton: boolean;
  reattachWaiting: boolean;
  openFailed: boolean;
  openRetryReady: boolean;
  openExhausted: boolean;
  onRetryOpen: () => void;
  disconnectedPeer: string | null;
  onReconnect: () => void;
}) {
  return (
    <>
      {showSkeleton ? <PaneSkeleton /> : null}
      {reattachWaiting ? <PaneReattachBar /> : null}
      {disconnectedPeer !== null ? <PaneDisconnected peer={disconnectedPeer} onReconnect={onReconnect} /> : null}
      {openFailed ? (
        <PaneOpenError
          onRetry={onRetryOpen}
          retryDisabled={!openRetryReady}
          exhausted={openExhausted}
        />
      ) : null}
    </>
  );
}

const PEER_BAR_STYLE = {
  position: "absolute",
  bottom: 4,
  right: 14,
  zIndex: 5,
  display: "flex",
  alignItems: "center",
  gap: 6,
} as const;

function usePeerControl(sessionId: string) {
  const [control, setControl] = useState(false);
  useEffect(() => setControl(false), [sessionId]);
  return {
    peer: parsePeerSessionId(sessionId)?.peer ?? null,
    control,
    readOnly: isPeerSessionId(sessionId) && !control,
    toggle: () => setControl((on) => !on),
  };
}

export function PeerControlBar({ctl}: {ctl: ReturnType<typeof usePeerControl>}) {
  if (ctl.peer === null) return null;
  return (
    <div style={PEER_BAR_STYLE}>
      <span className="ghostmux-header-chip" aria-label={`Remote host: ${ctl.peer}`}>
        {ctl.peer}
      </span>
      <span className="ghostmux-header-chip">{ctl.control ? "control" : "view only"}</span>
      <button type="button" aria-pressed={ctl.control} onClick={ctl.toggle}>
        {ctl.control ? "Release control" : "Take control"}
      </button>
    </div>
  );
}

function useOpenFailureState(sessionId: string) {
  const [openFailed, setOpenFailed] = useState(false);
  const [openFailures, setOpenFailures] = useState(0);
  const [openRetryReady, setOpenRetryReady] = useState(true);
  const openFailuresRef = useRef(0);
  const [openAttempt, setOpenAttempt] = useState(0);
  const openExhausted = openFailed && openFailures >= OPEN_ATTEMPT_LIMIT;
  const retryOpen = (): void => {
    setOpenAttempt((attempt) => attempt + 1);
  };
  const recordOpenFailure = (): void => {
    openFailuresRef.current += 1;
    setOpenFailures(openFailuresRef.current);
    setOpenRetryReady(openRetryDelayMs(openFailuresRef.current) === 0);
  };

  useEffect(() => {
    openFailuresRef.current = 0;
    setOpenFailed(false);
    setOpenFailures(0);
    setOpenRetryReady(true);
  }, [sessionId]);

  useEffect(() => {
    if (!openFailed || openRetryReady || openFailures >= OPEN_ATTEMPT_LIMIT) return;
    return after(openRetryDelayMs(openFailures), () => setOpenRetryReady(true));
  }, [openFailed, openFailures, openRetryReady]);

  return {
    openFailed,
    setOpenFailed,
    openRetryReady,
    openAttempt,
    openExhausted,
    retryOpen,
    recordOpenFailure,
  };
}

export const Terminal = forwardRef<TerminalHandle, TerminalProps>(
  function Terminal(
    {
      sessionId,
      windowActive = true,
      attachPriority,
      theme: themeProp,
      fontFamily = DEFAULT_XTERM_FONT_FAMILY,
      fontSize = 13,
      onTitle,
      onFocus,
      onStatusChange,
      onSessionState,
      onBellPending,
      onCommandCompleted,
      onOutputTick,
      onPrintableKey,
      className,
      opacity: opacityProp = 0.48,
    },
    ref,
  ) {
    const spaTheme = useSpaTheme();
    const theme = themeForSpaTheme(themeProp, spaTheme);
    const opacity = theme !== themeProp ? 1 : opacityProp;
    const refs = usePaneRefs(windowActive);
    refs.paneStart.focused = attachPriority === undefined || attachPriority === PRIORITY_FOCUSED;
    const {wrapperRef, xtermRef, containerRef} = refs;
    const {webglPaneId, disposeWebglAddon, retainWebglAddon, safeFit, sessionIdRef} = usePaneRenderer(refs, sessionId);

    const [terminalInstance, setTerminalInstance] = useState<XTerm | null>(
      null,
    );
    const {
      openFailed,
      setOpenFailed,
      openRetryReady,
      openAttempt,
      openExhausted,
      retryOpen,
      recordOpenFailure,
    } = useOpenFailureState(sessionId);

    const signals = useSessionSignals({
      sessionId,
      onPrintableKey,
      onSessionState,
      onBellPending,
      onCommandCompleted,
    });

    const [frameHold] = useState(() =>
      createFirstFrameHold({setHeld: (held) => applyFirstFrameHold(containerRef.current, held)}),
    );

    const peerControl = usePeerControl(sessionId);
    const {socket, sendResizeRef} = usePaneSocket({
      readOnly: peerControl.readOnly,
      sessionId,
      terminalInstance,
      windowActive,
      attachPriority,
      onTitle,
      onStatusChange,
      xtermRef,
      exitedRef: signals.exitedRef,
      frameHold,
    });
    const {
      status: socketStatus,
      reattachWaiting,
      replayed,
      sendRedraw,
      sendRedrawForced,
      getPtySize,
      sendInput,
      sendInputNow,
      close: closeSocket,
      lastOutputMsRef,
      isReplayingRef,
      reconnect,
    } = socket;

    const screenRepaintedRef = useScreenRepaintedRef(socketStatus);

    useOpenOnActivation(windowActive, refs.requestOpenRef);

    usePostReplayFit({
      socketStatus,
      windowActive,
      xtermRef,
      safeFit,
      sendResizeRef,
      sendRedraw,
      screenRepaintedRef,
      paneStart: refs.paneStart,
    });
    useWebglFocus({refs, webglPaneId, retainWebglAddon, windowActive, attachPriority});
    useWindowActiveTransition({
      xtermRef,
      selectionGateRef: refs.selectionGateRef,
      windowActive,
      webglHoldRef: refs.webglHoldRef,
      disposeWebglAddon,
      retainWebglAddon,
      safeFit,
      sendResizeRef,
    });
    const socketStatusRef = useSessionStatePoll({sessionId, socketStatus, lastOutputMsRef, signals, onOutputTick});
    const lastRefreshRef = useRef(Number.NEGATIVE_INFINITY);

    useXtermMount(sessionId, openAttempt, {
      refs,
      signals,
      isReplayingRef,
      sendResizeRef,
      look: {theme, fontFamily: resolveXtermFontFamily(fontFamily), fontSize, opacity},
      windowActive,
      webglPaneId,
      sessionIdRef,
      retainWebglAddon,
      disposeWebglAddon,
      safeFit,
      closeSocket,
      setTerminalInstance,
      setOpenFailed,
      recordOpenFailure,
      frameHold,
      onFocus,
    });

    useDropController({refs, terminalInstance, sessionId, socketStatusRef});

    useEffect(() => {
      applyPaneLook(xtermRef.current, theme, opacity);
    }, [theme, opacity]);

    useEffect(() => {
      const term = xtermRef.current;
      if (!term) return;
      term.options.fontFamily = resolveXtermFontFamily(fontFamily);
    }, [fontFamily]);

    useEffect(() => {
      const term = xtermRef.current;
      if (!term) return;
      term.options.fontSize = fontSize;
      fitThenSend(
        refs.windowActiveRef.current,
        term,
        () => safeFit(),
        sendResizeRef.current,
      );
    }, [fontSize, safeFit]);

    useFitObservers({refs, isReplayingRef, safeFit, sendResizeRef, retainWebglAddon});

    useImperativeHandle(ref, () =>
      buildTerminalHandle({
        refs,
        safeFit,
        sendResizeRef,
        screenRepaintedRef,
        sendInput,
        sendInputNow,
        isReplayingRef,
        socketStatusRef,
        lastRefreshRef,
        getPtySize,
        sendRedrawForced,
      }),
    );

    const showSkeleton = !openFailed && shouldShowPaneSkeleton(socketStatus, replayed);

    return (
      <div
        ref={wrapperRef}
        className={className}
        data-terminal-tour="terminal"
        style={terminalWrapperStyle(theme, opacity)}
        onClick={() => focusPane(refs)}
        aria-busy={showSkeleton || reattachWaiting ? true : undefined}
      >
        <div ref={containerRef} style={TERMINAL_CONTAINER_STYLE} />
        <PaneOverlays
          showSkeleton={showSkeleton}
          reattachWaiting={reattachWaiting}
          openFailed={openFailed}
          openRetryReady={openRetryReady}
          openExhausted={openExhausted}
          onRetryOpen={retryOpen}
          disconnectedPeer={disconnectedPeerOf(sessionId, socketStatus, signals.exitedRef.current)}
          onReconnect={reconnect}
        />
        <PeerControlBar ctl={peerControl} />
      </div>
    );
  },
);

Terminal.displayName = "Terminal";
