import {
  useCallback,
  useEffect,
  useId,
  useState,
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
} from "react";
import type { Terminal } from "@xterm/xterm";
import { csrfToken } from "../lib/csrf";
import { after } from "../lib/timers";
import {
  FAST_WINDOW_MS,
  QUIET_RECONNECT_MS,
  reconnectDelayMs,
  slowBackoffMs,
} from "../lib/reconnectPolicy";
import {
  captureViewAnchor,
  restoreViewAnchor,
  stripOrphanSyncOutputBytes,
  type ViewAnchor,
} from "./Terminal";
import { SCROLL_ANCHOR_MAX_AGE_MS, takeScrollAnchor } from "./scrollAnchorStore";
import { attachMountQueryOf } from "./attachMount";
import { isPeerSessionId, parsePeerSessionId } from "./paneTree";
import {
  PRIORITY_BACKGROUND,
  PRIORITY_FOCUSED,
  RESTART_HIDDEN_DOC_DELAY_MS,
  attachScheduler,
  attachTierQuery,
  replayBytesFor,
} from "./attachScheduler";
import { drainRenderEvents, onRenderEvent, recordRenderEvent } from "./renderTelemetry";
import { createSizeMarkerScanner, type ReplaySegment, type SizeMarkerScanner } from "./replaySizeMarkers";
import type { FirstFrameHold } from "./firstFrameHold";
import { createWriteCoalescer, type WriteCoalescer } from "./writeCoalescer";
import { termTimings } from "./termTimings";
import { InputQueue } from "./terminalInputQueue";
import {
  parseReplayCompleteOffset,
  parseReplayStart,
  STRICT_ATTACH_QUERY,
  resumeQuery,
} from "./terminalResume";

export type SocketStatus =
  | "connecting"
  | "connected"
  | "reconnecting"
  | "closed"
  | "error";

export interface PtyErrorInfo {
  message: string;
  fatal: boolean;
}

export function isFatalPtyErrorMessage(message: string): boolean {
  if (/inherit/i.test(message)) return false;
  return (
    message === "session was killed" ||
    message.startsWith("session spawn failed:")
  );
}

export interface UseTerminalSocketOptions {
  sessionId: string;
  terminal: Terminal | null;
  onTitle?: (title: string) => void;
  onExit?: (code: number) => void;
  onPtyError?: (info: PtyErrorInfo) => void;
  attachPriority?: number;
  visible?: boolean;
  frameHold?: FirstFrameHold;
  readOnly?: boolean;
  shouldRepaint?: () => boolean;
}

export interface UseTerminalSocket {
  status: SocketStatus;
  reattachWaiting: boolean;
  replayed: boolean;
  sendResize: (cols: number, rows: number) => void;
  sendRedraw: (cols: number, rows: number) => void;
  sendRedrawForced: (cols: number, rows: number) => void;
  getPtySize: () => { cols: number; rows: number } | null;
  sendInput: (data: string) => void;
  sendInputNow: (data: string) => boolean;
  close: () => void;
  lastOutputMsRef: MutableRefObject<number>;
  isReplayingRef: MutableRefObject<boolean>;
  reconnect: () => void;
}

function encodeInput(data: string): string {
  const bytes = new TextEncoder().encode(data);
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin);
}

const MAX_PTY_DIM = 1000;

function parseSizeFrame(
  msg: Record<string, unknown>,
): { cols: number; rows: number } | null {
  const cols = msg["cols"];
  const rows = msg["rows"];
  if (
    typeof cols !== "number" ||
    typeof rows !== "number" ||
    !Number.isInteger(cols) ||
    !Number.isInteger(rows) ||
    cols < 1 ||
    rows < 1 ||
    cols > MAX_PTY_DIM ||
    rows > MAX_PTY_DIM
  ) {
    return null;
  }
  return { cols, rows };
}

const MAX_ATTEMPTS = 10;
const PEER_MAX_FAILED_TRIES = 3;
const PEER_MIN_OPEN_MS = 1_000;

export function peerConnectDecision(isPeer: boolean, failedTries: number): "retry" | "stop" {
  return isPeer && failedTries >= PEER_MAX_FAILED_TRIES ? "stop" : "retry";
}
const WS_CLOSE_SERVICE_RESTART = 1012;
const FIRST_RETRY_JITTER_MS = 50;

const ATTACH_SLOT_TIMEOUT_MS = 5_000;
const REATTACH_GRACE_MS = 2_000;
const REATTACH_BAR_MS = 150;
const REPLAY_FLUSH_TIMEOUT_MS = 3_000;
const HELD_INPUT_NOTICE_MS = 1_000;
const ATTACH_GUARD_MS = 8_000;
let reattachGraceMs = REATTACH_GRACE_MS;
let replayFlushTimeoutMs = REPLAY_FLUSH_TIMEOUT_MS;
let quietReconnectMs = QUIET_RECONNECT_MS;
let heldInputMs = HELD_INPUT_NOTICE_MS;
let attachGuardMs = ATTACH_GUARD_MS;

function orDefault(value: number | undefined, fallback: number): number {
  return value ?? fallback;
}

export function setTerminalSocketTimersForTests(t?: {
  reattachGraceMs: number;
  replayFlushTimeoutMs: number;
  quietReconnectMs: number;
  heldInputMs?: number;
  attachGuardMs?: number;
}): void {
  const o: Partial<NonNullable<typeof t>> = t ?? {};
  reattachGraceMs = orDefault(o.reattachGraceMs, REATTACH_GRACE_MS);
  replayFlushTimeoutMs = orDefault(
    o.replayFlushTimeoutMs,
    REPLAY_FLUSH_TIMEOUT_MS,
  );
  quietReconnectMs = orDefault(o.quietReconnectMs, QUIET_RECONNECT_MS);
  heldInputMs = orDefault(o.heldInputMs, HELD_INPUT_NOTICE_MS);
  attachGuardMs = orDefault(o.attachGuardMs, ATTACH_GUARD_MS);
}

export function terminalSocketTimersForTests(): {
  reattachGraceMs: number;
  replayFlushTimeoutMs: number;
  quietReconnectMs: number;
} {
  return {reattachGraceMs, replayFlushTimeoutMs, quietReconnectMs};
}
const SYNC_BEGIN = new Uint8Array([0x1b, 0x5b, 0x3f, 0x32, 0x30, 0x32, 0x36, 0x68]);
const SYNC_END = new Uint8Array([0x1b, 0x5b, 0x3f, 0x32, 0x30, 0x32, 0x36, 0x6c]);

function wsPathOf(sessionId: string): string {
  const peer = parsePeerSessionId(sessionId);
  if (peer === null) return "/api/terminal/connect";
  return `/api/terminal/peers/${peer.peer}/connect`;
}

function wsIdOf(sessionId: string): string {
  return parsePeerSessionId(sessionId)?.sessionId ?? sessionId;
}

export function buildWsUrl(sessionId: string, term: Terminal | null): string {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const encoded = encodeURIComponent(wsIdOf(sessionId));
  const token = csrfToken();
  return `${proto}//${location.host}${wsPathOf(sessionId)}?id=${encoded}&token=${encodeURIComponent(token)}${attachMountQueryOf(term)}`;
}

function sendReplayFrames(
  ws: WebSocket,
  term: Terminal | null,
  o: {
    nudge: boolean;
    readOnly: boolean;
    delta: boolean;
    shouldRepaint: (() => boolean) | undefined;
    pendingSize: { cols: number; rows: number } | null;
    sentSizeRef: Ref<PtySize | null>;
  },
): void {
  if (ws.readyState !== WebSocket.OPEN) return;
  const size = nudgeSize(term, o.pendingSize);
  if (o.nudge && size) {
    ws.send(JSON.stringify({ type: "resize", cols: size.cols, rows: size.rows }));
    o.sentSizeRef.current = { cols: size.cols, rows: size.rows };
    ws.send(JSON.stringify({ type: "redraw" }));
  }
  if (o.readOnly && !o.delta && o.shouldRepaint?.() === true) {
    ws.send(JSON.stringify({ type: "redraw" }));
  }
}

function nudgeSize(
  term: Terminal | null,
  pendingSize: { cols: number; rows: number } | null,
): { cols: number; rows: number } | null {
  const size = pendingSize ?? (term ? { cols: term.cols, rows: term.rows } : null);
  return size && size.cols > 0 && size.rows > 0 ? size : null;
}

function hasReplayBytes(segs: ReplaySegment[]): boolean {
  return segs.some((s) => "bytes" in s);
}

function isEmptyFullReplay(
  delta: boolean,
  attachEpoch: string | null,
  held: ReplaySegment[] | null,
): boolean {
  return !delta && attachEpoch !== null && held !== null && !hasReplayBytes(held);
}

function resumePointOf(
  endOffset: number | null,
  attachEpoch: string | null,
): { epoch: string | null; offset: number | null } {
  if (endOffset === null || attachEpoch === null) return { epoch: null, offset: null };
  return { epoch: attachEpoch, offset: endOffset };
}

type Ref<T> = MutableRefObject<T>;
type Timer = () => void;
type PtySize = { cols: number; rows: number };
type ControlMsg = Record<string, unknown>;
type ReplayStart = NonNullable<ReturnType<typeof parseReplayStart>>;

const SIZE_MARKER_OSC = 5522;

interface ReplayWriter {
  queue: ReplaySegment[];
  pending: number;
  resized: boolean;
  paneSize: PtySize | null;
  applying: boolean;
  onIdle: (() => void) | null;
  anchor: ViewAnchor | null;
}

function createReplayWriter(): ReplayWriter {
  return { queue: [], pending: 0, resized: false, paneSize: null, applying: false, onIdle: null, anchor: null };
}

interface SavedAnchor {
  anchor: ViewAnchor;
  takenAt: number;
}

interface HeldReplay {
  from: number;
  ringFrom: number;
  ringCap: number;
}

interface SocketRefs {
  barTimerRef: Ref<Timer | null>;
  readOnlyRef: Ref<boolean>;
  frameHoldRef: Ref<FirstFrameHold | undefined>;
  shouldRepaintRef: Ref<(() => boolean) | undefined>;
  visibleRef: Ref<boolean>;
  pendingSizeRef: Ref<PtySize | null>;
  priorityRef: Ref<number>;
  prevPriorityRef: Ref<number>;
  cappedRef: Ref<boolean>;
  slotTimerRef: Ref<Timer | null>;
  restartDropRef: Ref<boolean>;
  quietDropRef: Ref<boolean>;
  savedAnchorRef: Ref<SavedAnchor | null>;
  termRef: Ref<Terminal | null>;
  writeBatchRef: Ref<WriteCoalescer>;
  wsRef: Ref<WebSocket | null>;
  attemptRef: Ref<number>;
  retryTimerRef: Ref<Timer | null>;
  stoppedRef: Ref<boolean>;
  fatalErrorRef: Ref<boolean>;
  everConnectedRef: Ref<boolean>;
  failedTriesRef: Ref<number>;
  openedAtRef: Ref<number>;
  fastAttemptRef: Ref<number>;
  slowAttemptRef: Ref<number>;
  dropStartRef: Ref<number>;
  graceTimerRef: Ref<Timer | null>;
  heldTimerRef: Ref<Timer | null>;
  heldNoticeShownRef: Ref<boolean>;
  attachGuardRef: Ref<Timer | null>;
  replayBufRef: Ref<ReplaySegment[] | null>;
  replayWriterRef: Ref<ReplayWriter>;
  renderWatchRef: Ref<(() => void) | null>;
  sizeScannerRef: Ref<SizeMarkerScanner>;
  heldReplayRef: Ref<HeldReplay | null>;
  sessionIdRef: Ref<string>;
  flushTimerRef: Ref<Timer | null>;
  nudgePendingRef: Ref<boolean>;
  sizedRef: Ref<boolean>;
  ptySizeRef: Ref<PtySize | null>;
  sentSizeRef: Ref<PtySize | null>;
  redrawPendingRef: Ref<boolean>;
  serverEpochRef: Ref<string | null>;
  streamOffsetRef: Ref<number | null>;
  attachEpochRef: Ref<string | null>;
  spawnRef: Ref<number | null>;
  attachSpawnRef: Ref<number | null | undefined>;
  spawnChangedRef: Ref<boolean>;
  deltaActiveRef: Ref<boolean>;
  skipResumeRef: Ref<boolean>;
  inputHeldRef: Ref<boolean>;
  lastOutputMsRef: Ref<number>;
  isReplayingRef: Ref<boolean>;
  onTitleRef: Ref<UseTerminalSocketOptions["onTitle"]>;
  onExitRef: Ref<UseTerminalSocketOptions["onExit"]>;
  onPtyErrorRef: Ref<UseTerminalSocketOptions["onPtyError"]>;
}

interface SocketRefsInit {
  sessionId: string;
  terminal: Terminal | null;
  onTitle: UseTerminalSocketOptions["onTitle"];
  onExit: UseTerminalSocketOptions["onExit"];
  onPtyError: UseTerminalSocketOptions["onPtyError"];
  attachPriority: number;
  readOnly: boolean;
  frameHold: FirstFrameHold | undefined;
  shouldRepaint: (() => boolean) | undefined;
  visible: boolean;
}

function createWriteBatch(termRef: Ref<Terminal | null>): WriteCoalescer {
  return createWriteCoalescer({
    write: (data) => termRef.current?.write(data),
    requestFrame: (cb) => requestAnimationFrame(cb),
    cancelFrame: (id) => cancelAnimationFrame(id),
    isHidden: () => document.hidden || typeof requestAnimationFrame !== "function",
  });
}

function createSocketRefs(o: SocketRefsInit): SocketRefs {
  const termRef: Ref<Terminal | null> = { current: o.terminal };
  return {
    barTimerRef: { current: null },
    readOnlyRef: { current: o.readOnly },
    frameHoldRef: { current: o.frameHold },
    shouldRepaintRef: { current: o.shouldRepaint },
    visibleRef: { current: o.visible },
    pendingSizeRef: { current: null },
    priorityRef: { current: o.attachPriority },
    prevPriorityRef: { current: o.attachPriority },
    cappedRef: { current: false },
    slotTimerRef: { current: null },
    restartDropRef: { current: false },
    quietDropRef: { current: false },
    savedAnchorRef: { current: null },
    termRef,
    writeBatchRef: { current: createWriteBatch(termRef) },
    wsRef: { current: null },
    attemptRef: { current: 0 },
    retryTimerRef: { current: null },
    stoppedRef: { current: false },
    fatalErrorRef: { current: false },
    everConnectedRef: { current: false },
    failedTriesRef: { current: 0 },
    openedAtRef: { current: 0 },
    fastAttemptRef: { current: 0 },
    slowAttemptRef: { current: 0 },
    dropStartRef: { current: 0 },
    graceTimerRef: { current: null },
    heldTimerRef: { current: null },
    heldNoticeShownRef: { current: false },
    attachGuardRef: { current: null },
    replayBufRef: { current: null },
    replayWriterRef: { current: createReplayWriter() },
    renderWatchRef: { current: null },
    sizeScannerRef: { current: createSizeMarkerScanner() },
    heldReplayRef: { current: null },
    sessionIdRef: { current: o.sessionId },
    flushTimerRef: { current: null },
    nudgePendingRef: { current: false },
    sizedRef: { current: false },
    ptySizeRef: { current: null },
    sentSizeRef: { current: null },
    redrawPendingRef: { current: false },
    serverEpochRef: { current: null },
    streamOffsetRef: { current: null },
    attachEpochRef: { current: null },
    spawnRef: { current: null },
    attachSpawnRef: { current: undefined },
    spawnChangedRef: { current: false },
    deltaActiveRef: { current: false },
    skipResumeRef: { current: false },
    inputHeldRef: { current: true },
    lastOutputMsRef: { current: 0 },
    isReplayingRef: { current: true },
    onTitleRef: { current: o.onTitle },
    onExitRef: { current: o.onExit },
    onPtyErrorRef: { current: o.onPtyError },
  };
}

function useSocketRefs(o: SocketRefsInit): SocketRefs {
  const [r] = useState(() => createSocketRefs(o));
  r.readOnlyRef.current = o.readOnly;
  r.frameHoldRef.current = o.frameHold;
  r.shouldRepaintRef.current = o.shouldRepaint;
  r.visibleRef.current = o.visible;
  r.sessionIdRef.current = o.sessionId;
  return r;
}

function replayingViewOf(r: SocketRefs): MutableRefObject<boolean> {
  return {
    get current(): boolean {
      return r.isReplayingRef.current || replayWriterBusy(r);
    },
  };
}

interface SocketCtx {
  r: SocketRefs;
  sessionId: string;
  slotKey: string;
  inputQueue: InputQueue;
  setStatus: Dispatch<SetStateAction<SocketStatus>>;
  setReplayed: (v: boolean) => void;
  setReattachWaiting: (v: boolean) => void;
  clearRetryTimer: () => void;
  clearGraceTimer: () => void;
  clearFlushTimer: () => void;
  clearReattachBar: () => void;
  releaseSlot: () => void;
  flushReplay: () => void;
  flushInputQueue: () => void;
  applyPendingSize: () => void;
  reconnect: () => void;
}

function clearTimerRef(ref: Ref<Timer | null>): void {
  if (ref.current !== null) {
    const cancel = ref.current;
    ref.current = null;
    cancel();
  }
}

function mergeByteSegments(segs: ReplaySegment[]): ReplaySegment[] {
  const out: ReplaySegment[] = [];
  let run: Uint8Array[] = [];
  const closeRun = () => {
    if (run.length === 0) return;
    let total = 0;
    for (const c of run) total += c.length;
    const bytes = new Uint8Array(total);
    let at = 0;
    for (const c of run) {
      bytes.set(c, at);
      at += c.length;
    }
    out.push({ bytes });
    run = [];
  };
  for (const s of segs) {
    if ("bytes" in s) {
      run.push(s.bytes);
    } else {
      closeRun();
      out.push(s);
    }
  }
  closeRun();
  return out;
}

function wrapReplaySegments(segs: ReplaySegment[]): ReplaySegment[] {
  return mergeByteSegments([{ bytes: SYNC_BEGIN }, ...segs, { bytes: SYNC_END }]);
}

function appendSegments(list: ReplaySegment[], segs: ReplaySegment[]): void {
  for (const s of segs) {
    const last = list[list.length - 1];
    if ("resize" in s && last !== undefined && "resize" in last) list[list.length - 1] = s;
    else list.push(s);
  }
}

function replayWriterBlocked(r: SocketRefs): boolean {
  return r.replayWriterRef.current.queue.length > 0;
}

function markerBurstUnparsed(w: ReplayWriter): boolean {
  const hasMarker = w.resized || w.queue.some((s) => "resize" in s);
  return hasMarker && (w.queue.length > 0 || w.pending > 0);
}

function replayWriterBusy(r: SocketRefs): boolean {
  const w = r.replayWriterRef.current;
  return w.applying || markerBurstUnparsed(w);
}

function discardReplayQueue(r: SocketRefs): void {
  r.replayWriterRef.current.queue.length = 0;
}

function resizeForReplay(w: ReplayWriter, term: Terminal, size: PtySize): void {
  if (term.cols === size.cols && term.rows === size.rows) return;
  w.applying = true;
  try {
    term.resize(size.cols, size.rows);
  } finally {
    w.applying = false;
  }
}

function applyMarkerResize(r: SocketRefs, w: ReplayWriter, term: Terminal, size: PtySize): void {
  if (!r.visibleRef.current) {
    r.pendingSizeRef.current = size;
    return;
  }
  w.resized = true;
  w.paneSize ??= { cols: term.cols, rows: term.rows };
  resizeForReplay(w, term, size);
}

function settleReplayWriter(w: ReplayWriter, term: Terminal): void {
  if (w.queue.length > 0 || w.pending > 0) return;
  if (w.onIdle !== null) {
    const run = w.onIdle;
    w.onIdle = null;
    run();
    w.resized = false;
    w.paneSize = null;
  }
  if (w.anchor === null) return;
  const anchor = w.anchor;
  w.anchor = null;
  const buf = term.buffer.active;
  if (buf.viewportY < buf.baseY) return;
  restoreViewAnchor(term, anchor, "bottom");
}

function restoreAnchorWhenParsed(r: SocketRefs, term: Terminal, anchor: ViewAnchor | null): void {
  if (anchor === null) return;
  const w = r.replayWriterRef.current;
  w.anchor = anchor;
  settleReplayWriter(w, term);
}

function takeSavedAnchor(r: SocketRefs): ViewAnchor | null {
  const saved = r.savedAnchorRef.current;
  r.savedAnchorRef.current = null;
  if (saved === null || r.cappedRef.current || r.readOnlyRef.current) return null;
  if (Date.now() - saved.takenAt > SCROLL_ANCHOR_MAX_AGE_MS) return null;
  return saved.anchor;
}

function captureLiveAnchor(r: SocketRefs, term: Terminal): ViewAnchor | null {
  if (r.cappedRef.current || r.readOnlyRef.current) return null;
  return captureViewAnchor(term);
}

function drainReplayWriter(r: SocketRefs): void {
  const w = r.replayWriterRef.current;
  const term = r.termRef.current;
  if (!term) {
    w.queue.length = 0;
    return;
  }
  for (let seg = w.queue[0]; seg !== undefined; seg = w.queue[0]) {
    if ("resize" in seg) {
      if (w.pending > 0) return;
      w.queue.shift();
      applyMarkerResize(r, w, term, seg.resize);
    } else {
      w.queue.shift();
      w.pending += 1;
      term.write(seg.bytes, () => {
        w.pending -= 1;
        if (w.pending === 0) drainReplayWriter(r);
      });
    }
  }
  settleReplayWriter(w, term);
}

function writeReplaySegments(r: SocketRefs, segs: ReplaySegment[]): void {
  appendSegments(r.replayWriterRef.current.queue, segs);
  drainReplayWriter(r);
}

function routeReplaySegments(r: SocketRefs, segs: ReplaySegment[]): void {
  const held = r.replayBufRef.current;
  if (held) appendSegments(held, segs);
  else writeReplaySegments(r, segs);
}

function whenReplayParsed(r: SocketRefs, fn: () => void): void {
  const w = r.replayWriterRef.current;
  if (markerBurstUnparsed(w)) {
    w.onIdle = fn;
    return;
  }
  fn();
  w.resized = false;
  w.paneSize = null;
}

function flushRenderEvents(r: SocketRefs): void {
  if (r.readOnlyRef.current) return;
  const ws = r.wsRef.current;
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  for (const ev of drainRenderEvents(r.sessionIdRef.current)) {
    ws.send(
      JSON.stringify({
        type: "render-event",
        kind: ev.kind,
        at: ev.at,
        ...(ev.detail !== undefined ? { detail: ev.detail } : {}),
      }),
    );
  }
}

function unwatchRenderEvents(r: SocketRefs): void {
  r.renderWatchRef.current?.();
  r.renderWatchRef.current = null;
}

function watchRenderEvents(r: SocketRefs): void {
  unwatchRenderEvents(r);
  if (r.readOnlyRef.current) return;
  r.renderWatchRef.current = onRenderEvent((sessionId) => {
    if (sessionId !== r.sessionIdRef.current) return;
    if (r.isReplayingRef.current || replayWriterBusy(r)) return;
    flushRenderEvents(r);
  });
}

function useSocketTimers(
  r: SocketRefs,
  slotKey: string,
  setReattachWaiting: (v: boolean) => void,
) {
  const clearRetryTimer = useCallback(() => clearTimerRef(r.retryTimerRef), [r]);
  const clearGraceTimer = useCallback(() => clearTimerRef(r.graceTimerRef), [r]);
  const clearReattachBar = useCallback(() => {
    clearTimerRef(r.barTimerRef);
    setReattachWaiting(false);
  }, [r, setReattachWaiting]);
  const releaseSlot = useCallback(() => {
    clearTimerRef(r.slotTimerRef);
    attachScheduler.release(slotKey);
  }, [r, slotKey]);
  const clearFlushTimer = useCallback(() => clearTimerRef(r.flushTimerRef), [r]);
  return { clearRetryTimer, clearGraceTimer, clearReattachBar, releaseSlot, clearFlushTimer };
}

function useSocketIo(
  r: SocketRefs,
  inputQueue: InputQueue,
  clearFlushTimer: () => void,
  setStatus: Dispatch<SetStateAction<SocketStatus>>,
) {
  const flushReplay = useCallback(() => {
    clearFlushTimer();
    const segs = r.replayBufRef.current;
    r.replayBufRef.current = null;
    const term = r.termRef.current;
    if (!term || !segs || !hasReplayBytes(segs)) return;
    const live = captureLiveAnchor(r, term);
    const saved = takeSavedAnchor(r);
    const anchor = live ?? saved;
    discardReplayQueue(r);
    term.reset();
    writeReplaySegments(r, wrapReplaySegments(segs));
    restoreAnchorWhenParsed(r, term, anchor);
  }, [r, clearFlushTimer]);

  const flushInputQueue = useCallback(() => flushHeldInput(r, inputQueue), [r, inputQueue]);

  const sendOrQueueInput = useCallback(
    (data: string) => sendOrHoldInput(r, inputQueue, flushInputQueue, setStatus, data),
    [r, flushInputQueue, inputQueue, setStatus],
  );

  const sendInputNow = useCallback(
    (data: string) => sendNowOrRefuse(r, flushInputQueue, data),
    [r, flushInputQueue],
  );

  const applyPendingSize = useCallback(() => applyHeldSize(r), [r]);

  return { flushReplay, flushInputQueue, sendOrQueueInput, sendInputNow, applyPendingSize };
}

function flushHeldInput(r: SocketRefs, inputQueue: InputQueue): void {
  const ws = r.wsRef.current;
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  clearTimerRef(r.heldTimerRef);
  r.heldNoticeShownRef.current = false;
  for (const held of inputQueue.drain(Date.now())) {
    ws.send(JSON.stringify({ type: "input", data: encodeInput(held) }));
  }
  showDroppedKeys(r, inputQueue.takeDropped());
}

const noticeEncoder = new TextEncoder();

function writeLocalNotice(r: SocketRefs, text: string): void {
  const term = r.termRef.current;
  if (!term) return;
  r.writeBatchRef.current.flush();
  term.write(noticeEncoder.encode(`\r\n\x1b[33m${text}\x1b[0m\r\n`));
}

function showDroppedKeys(r: SocketRefs, keys: number): void {
  if (keys <= 0) return;
  const noun = keys === 1 ? "key" : "keys";
  writeLocalNotice(
    r,
    `[ssg] ${keys} ${noun} not sent: the server was restarting. Type them again.`,
  );
}

function heldDelayMs(r: SocketRefs): number {
  if (!r.quietDropRef.current || r.dropStartRef.current === 0) return heldInputMs;
  return Math.max(heldInputMs, graceMsOf(r) - (Date.now() - r.dropStartRef.current));
}

function armHeldInputTimer(
  r: SocketRefs,
  inputQueue: InputQueue,
  setStatus: Dispatch<SetStateAction<SocketStatus>>,
): void {
  if (r.heldTimerRef.current !== null || !r.everConnectedRef.current) return;
  r.heldTimerRef.current = after(heldDelayMs(r), () => {
    r.heldTimerRef.current = null;
    const ws = r.wsRef.current;
    if (r.stoppedRef.current || inputQueue.length === 0) return;
    if (ws && ws.readyState === WebSocket.OPEN) return;
    setStatus("reconnecting");
    if (r.heldNoticeShownRef.current) return;
    r.heldNoticeShownRef.current = true;
    writeLocalNotice(r, "[ssg] Reconnecting. Typed keys are held.");
  });
}

function sendOrHoldInput(
  r: SocketRefs,
  inputQueue: InputQueue,
  flushInputQueue: () => void,
  setStatus: Dispatch<SetStateAction<SocketStatus>>,
  data: string,
): void {
  if (r.readOnlyRef.current || data === "") return;
  const ws = r.wsRef.current;
  if (ws && ws.readyState === WebSocket.OPEN && !r.inputHeldRef.current) {
    r.writeBatchRef.current.flush();
    flushInputQueue();
    ws.send(JSON.stringify({ type: "input", data: encodeInput(data) }));
    return;
  }
  if (r.stoppedRef.current) return;
  const refusing = inputQueue.refusing;
  if (inputQueue.push(data, Date.now())) {
    armHeldInputTimer(r, inputQueue, setStatus);
    return;
  }
  if (!refusing) showDroppedKeys(r, inputQueue.takeDropped());
}

function sendNowOrRefuse(r: SocketRefs, flushInputQueue: () => void, data: string): boolean {
  if (r.readOnlyRef.current || data === "") return false;
  const ws = r.wsRef.current;
  if (!ws || ws.readyState !== WebSocket.OPEN || r.inputHeldRef.current) return false;
  r.writeBatchRef.current.flush();
  flushInputQueue();
  ws.send(JSON.stringify({ type: "input", data: encodeInput(data) }));
  return true;
}

function applyHeldSize(r: SocketRefs): void {
  const size = r.pendingSizeRef.current;
  const term = r.termRef.current;
  if (!size || !term || !r.visibleRef.current || r.isReplayingRef.current) return;
  if (replayWriterBusy(r)) return;
  r.pendingSizeRef.current = null;
  r.writeBatchRef.current.flush();
  if (term.cols !== size.cols || term.rows !== size.rows) {
    term.resize(size.cols, size.rows);
    r.redrawPendingRef.current = true;
  }
}

function detachSocket(r: SocketRefs): void {
  r.writeBatchRef.current.dispose();
  unwatchRenderEvents(r);
  r.frameHoldRef.current?.release();
  const ws = r.wsRef.current;
  if (ws) {
    ws.onclose = null;
    ws.onerror = null;
    ws.onmessage = null;
    ws.onopen = null;
    if (ws.readyState < WebSocket.CLOSING) {
      ws.close();
    }
  }
  r.wsRef.current = null;
}

function resetAttachState(r: SocketRefs): void {
  r.writeBatchRef.current.dispose();
  r.isReplayingRef.current = true;
  r.inputHeldRef.current = true;
  r.deltaActiveRef.current = false;
  r.attachEpochRef.current = null;
  r.ptySizeRef.current = null;
  r.sentSizeRef.current = null;
  r.pendingSizeRef.current = null;
  r.redrawPendingRef.current = false;
  r.sizeScannerRef.current = createSizeMarkerScanner();
  const w = r.replayWriterRef.current;
  w.onIdle = null;
  w.anchor = null;
  w.resized = false;
  w.paneSize = null;
}

function closeStaleSocket(r: SocketRefs): void {
  const old = r.wsRef.current;
  if (old && old.readyState < WebSocket.CLOSING) {
    old.onclose = null;
    old.onmessage = null;
    old.onopen = null;
    old.onerror = null;
    old.close();
  }
}

function isBurstAttach(r: SocketRefs): boolean {
  return (
    r.restartDropRef.current &&
    r.priorityRef.current >= PRIORITY_BACKGROUND &&
    !r.skipResumeRef.current &&
    r.everConnectedRef.current &&
    r.serverEpochRef.current !== null &&
    r.streamOffsetRef.current !== null
  );
}

function beginAttach(c: SocketCtx): void {
  const r = c.r;
  if (r.stoppedRef.current) return;
  r.fatalErrorRef.current = false;
  resetAttachState(r);
  closeStaleSocket(r);

  if (!r.everConnectedRef.current) {
    c.setStatus(r.attemptRef.current === 0 ? "connecting" : "reconnecting");
  }
  c.clearFlushTimer();
  r.replayBufRef.current = null;

  c.releaseSlot();
  const burst = isBurstAttach(r);
  attachScheduler.request(c.slotKey, r.priorityRef.current, (priority) => openSocket(c, priority), burst);
}

function takeResumePoint(r: SocketRefs): { epoch: string; offset: number } | null {
  const epoch = r.serverEpochRef.current;
  const offset = r.streamOffsetRef.current;
  const resume =
    !r.skipResumeRef.current &&
    r.everConnectedRef.current &&
    epoch !== null &&
    offset !== null;
  r.skipResumeRef.current = false;
  return resume ? { epoch, offset } : null;
}

function buildAttachUrl(
  c: SocketCtx,
  priority: number,
  replayBytes: number | undefined,
  resume: { epoch: string; offset: number } | null,
): string {
  return (
    buildWsUrl(c.sessionId, c.r.termRef.current) +
    (replayBytes === undefined ? "" : `&replay=${replayBytes}`) +
    (resume ? resumeQuery(resume.epoch, resume.offset) : STRICT_ATTACH_QUERY) +
    (c.r.readOnlyRef.current ? "&readonly=1" : "") +
    attachTierQuery(priority)
  );
}

function tryOpenWebSocket(url: string): WebSocket | null {
  try {
    return new WebSocket(url);
  } catch {
    return null;
  }
}

function armAttachGuard(c: SocketCtx): void {
  const r = c.r;
  clearTimerRef(r.attachGuardRef);
  r.attachGuardRef.current = after(attachGuardMs, () => {
    r.attachGuardRef.current = null;
    const ws = r.wsRef.current;
    if (r.stoppedRef.current || !ws || ws.readyState !== WebSocket.CONNECTING) return;
    if (c.inputQueue.length === 0) {
      armAttachGuard(c);
      return;
    }
    detachSocket(r);
    onSocketClose(c, { code: 1006 });
  });
}

function openSocket(c: SocketCtx, priority: number): void {
  const r = c.r;
  r.restartDropRef.current = false;
  const replayBytes = replayBytesFor(priority);
  r.cappedRef.current = replayBytes !== undefined;
  r.slotTimerRef.current = after(ATTACH_SLOT_TIMEOUT_MS, () => {
    r.slotTimerRef.current = null;
    attachScheduler.release(c.slotKey);
  });
  const resume = takeResumePoint(r);
  const ws = tryOpenWebSocket(buildAttachUrl(c, priority, replayBytes, resume));
  armAttachGuard(c);
  if (!ws) {
    onSocketClose(c, { code: 1006 });
    return;
  }
  ws.binaryType = "arraybuffer";
  r.wsRef.current = ws;

  ws.onopen = () => onSocketOpen(c, ws);
  ws.onmessage = (evt) => onSocketMessage(c, ws, evt, resume !== null);
  ws.onerror = () => {
    r.frameHoldRef.current?.release();
    if (!r.everConnectedRef.current) c.setStatus("error");
  };
  ws.onclose = (ev) => onSocketClose(c, ev);
}

function onReplayFlushTimeout(c: SocketCtx): void {
  c.clearGraceTimer();
  c.setStatus((s) => (s === "reconnecting" ? "connected" : s));
  c.clearReattachBar();
  recordRenderEvent(c.sessionId, "replay-timeout", {
    waitedMs: replayFlushTimeoutMs,
    heldSegments: c.r.replayBufRef.current?.length ?? 0,
  });
  c.flushReplay();
  c.r.inputHeldRef.current = false;
  c.flushInputQueue();
  flushRenderEvents(c.r);
}

function holdReplayForReattach(c: SocketCtx): void {
  const r = c.r;
  r.replayBufRef.current = [];
  r.nudgePendingRef.current = !r.readOnlyRef.current;
  c.clearGraceTimer();
  c.clearFlushTimer();
  r.flushTimerRef.current = after(replayFlushTimeoutMs, () => onReplayFlushTimeout(c));
}

function onSocketOpen(c: SocketCtx, ws: WebSocket): void {
  const r = c.r;
  if (r.stoppedRef.current) {
    ws.close();
    return;
  }
  clearTimerRef(r.attachGuardRef);
  watchRenderEvents(r);
  r.attemptRef.current = 0;
  r.slowAttemptRef.current = 0;
  r.openedAtRef.current = Date.now();
  const reattach = r.everConnectedRef.current;
  r.everConnectedRef.current = true;
  const term = r.termRef.current;
  if (reattach) {
    holdReplayForReattach(c);
    return;
  }
  if (term && r.isReplayingRef.current) {
    discardReplayQueue(r);
    term.reset();
  }
}

function onBinaryFrame(r: SocketRefs, data: ArrayBuffer): void {
  r.lastOutputMsRef.current = Date.now();
  const term = r.termRef.current;
  if (!term) return;
  const raw = new Uint8Array(data);
  const clean = stripOrphanSyncOutputBytes(raw);
  if (r.isReplayingRef.current) {
    r.writeBatchRef.current.flush();
    routeReplaySegments(r, r.sizeScannerRef.current.push(clean));
  } else if (replayWriterBlocked(r)) {
    r.writeBatchRef.current.flush();
    writeReplaySegments(r, [{ bytes: clean }]);
  } else r.writeBatchRef.current.push(clean);
  if (!r.isReplayingRef.current) r.frameHoldRef.current?.outputArrived();
  if (
    r.streamOffsetRef.current !== null &&
    (!r.isReplayingRef.current || r.deltaActiveRef.current)
  ) {
    r.streamOffsetRef.current += raw.length;
  }
}

function onTitleFrame(c: SocketCtx, _ws: WebSocket, msg: ControlMsg): void {
  c.r.onTitleRef.current?.(msg["data"] as string);
}

function onExitFrame(c: SocketCtx, _ws: WebSocket, msg: ControlMsg): void {
  c.r.onExitRef.current?.(msg["code"] as number);
  c.inputQueue.clear();
  c.clearReattachBar();
  c.setStatus("closed");
}

function sizeFrameResizes(r: SocketRefs, resume: boolean): boolean {
  return (
    r.replayBufRef.current === null ||
    r.readOnlyRef.current ||
    (!r.sizedRef.current && !resume)
  );
}

function onSizeFrame(c: SocketCtx, _ws: WebSocket, msg: ControlMsg, resume: boolean): void {
  const r = c.r;
  const size = parseSizeFrame(msg);
  const term = r.termRef.current;
  if (!size || !r.isReplayingRef.current) return;
  r.ptySizeRef.current = size;
  if (!term || !sizeFrameResizes(r, resume)) return;
  if (r.visibleRef.current) {
    r.pendingSizeRef.current = null;
    term.resize(size.cols, size.rows);
  } else {
    r.pendingSizeRef.current = size;
  }
}

function spawnChangedAt(r: SocketRefs, spawn: number | null): boolean {
  return (
    (r.spawnRef.current !== null && spawn !== r.spawnRef.current) ||
    (r.attachSpawnRef.current !== undefined && spawn !== r.attachSpawnRef.current)
  );
}

function startDelta(c: SocketCtx, ws: WebSocket, start: ReplayStart): void {
  const r = c.r;
  const held = r.replayBufRef.current;
  const valid =
    held !== null &&
    held.length === 0 &&
    r.serverEpochRef.current === start.epoch &&
    r.streamOffsetRef.current === start.from;
  if (valid) {
    r.deltaActiveRef.current = true;
    r.replayBufRef.current = null;
    r.nudgePendingRef.current = false;
    return;
  }
  r.serverEpochRef.current = null;
  r.streamOffsetRef.current = null;
  ws.close();
}

function onReplayStartFrame(c: SocketCtx, ws: WebSocket, msg: ControlMsg): void {
  const r = c.r;
  const start = parseReplayStart(msg);
  if (!start || !r.isReplayingRef.current) return;
  r.attachEpochRef.current = start.epoch;
  if (spawnChangedAt(r, start.spawn)) {
    c.inputQueue.clear();
    r.spawnChangedRef.current = true;
  }
  r.attachSpawnRef.current = start.spawn;
  if (start.mode === "full") r.heldReplayRef.current = heldReplayOf(start.from, msg);
  if (start.mode === "delta") startDelta(c, ws, start);
}

function offsetOrNull(v: unknown): number | null {
  return typeof v === "number" && Number.isSafeInteger(v) && v >= 0 ? v : null;
}

function heldReplayOf(from: number, msg: ControlMsg): HeldReplay | null {
  const ringFrom = offsetOrNull(msg["ringFrom"]);
  const ringCap = offsetOrNull(msg["ringCap"]);
  if (ringFrom === null || ringCap === null || ringCap === 0) return null;
  return { from, ringFrom, ringCap };
}

function replayKind(delta: boolean, attachEpoch: string | null): "delta" | "full" | "unknown" {
  if (delta) return "delta";
  return attachEpoch !== null ? "full" : "unknown";
}

function recordResumePoint(r: SocketRefs, msg: ControlMsg): void {
  const resumeAt = resumePointOf(parseReplayCompleteOffset(msg), r.attachEpochRef.current);
  r.serverEpochRef.current = resumeAt.epoch;
  r.streamOffsetRef.current = resumeAt.offset;
  if (resumeAt.epoch !== null) r.spawnRef.current = r.attachSpawnRef.current ?? null;
}

function reportReplayTimings(c: SocketCtx, delta: boolean): void {
  const r = c.r;
  termTimings.reattachDone(c.slotKey, replayKind(delta, r.attachEpochRef.current));
  if (!r.readOnlyRef.current) {
    termTimings.paneUsable(c.slotKey, r.priorityRef.current === PRIORITY_FOCUSED);
  }
}

function deltaNeedsResize(
  r: SocketRefs,
  ws: WebSocket,
  term: Terminal | null,
  delta: boolean,
): term is Terminal {
  return (
    delta &&
    !r.readOnlyRef.current &&
    r.sizedRef.current &&
    term !== null &&
    term.cols > 0 &&
    term.rows > 0 &&
    ws.readyState === WebSocket.OPEN
  );
}

function replaySizeUnknown(r: SocketRefs): boolean {
  return !r.sizedRef.current && !r.visibleRef.current && r.ptySizeRef.current == null;
}

function replayPendingSize(r: SocketRefs): PtySize | null {
  return (
    r.pendingSizeRef.current ??
    (!r.sizedRef.current && !r.visibleRef.current ? r.ptySizeRef.current : null)
  );
}

function redrawPendingAfterReplay(delta: boolean, nudgeRepainted: boolean, readOnly: boolean): boolean {
  return !delta && !nudgeRepainted && !readOnly;
}

function sendPostReplayFrames(c: SocketCtx, ws: WebSocket, term: Terminal | null, delta: boolean): void {
  const r = c.r;
  const nudge = r.nudgePendingRef.current && !replaySizeUnknown(r);
  r.nudgePendingRef.current = false;
  const pendingSize = replayPendingSize(r);
  const nudgeRepainted = nudge && nudgeSize(term, pendingSize) !== null;
  r.redrawPendingRef.current = redrawPendingAfterReplay(delta, nudgeRepainted, r.readOnlyRef.current);
  sendReplayFrames(ws, term, {
    nudge,
    readOnly: r.readOnlyRef.current,
    delta,
    shouldRepaint: r.shouldRepaintRef.current,
    pendingSize,
    sentSizeRef: r.sentSizeRef,
  });
  if (deltaNeedsResize(r, ws, term, delta)) {
    ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
    r.sentSizeRef.current = { cols: term.cols, rows: term.rows };
  }
}

function onReplayCompleteFrame(c: SocketCtx, ws: WebSocket, msg: ControlMsg): void {
  const r = c.r;
  const delta = r.deltaActiveRef.current;
  routeReplaySegments(r, r.sizeScannerRef.current.flush());
  const emptyFull = isEmptyFullReplay(delta, r.attachEpochRef.current, r.replayBufRef.current);
  r.isReplayingRef.current = false;
  r.inputHeldRef.current = false;
  c.applyPendingSize();
  c.flushReplay();
  if (emptyFull) {
    discardReplayQueue(r);
    r.termRef.current?.reset();
  }
  recordResumePoint(r, msg);
  c.clearGraceTimer();
  c.clearReattachBar();
  c.setReplayed(true);
  r.dropStartRef.current = 0;
  r.quietDropRef.current = false;
  r.fastAttemptRef.current = 0;
  c.releaseSlot();
  reportReplayTimings(c, delta);
  const taken = takeSavedAnchor(r);
  const savedAnchor = emptyFull ? null : taken;
  whenReplayParsed(r, () => finishReplay(c, ws, delta, savedAnchor));
}

function restorePaneSize(r: SocketRefs, term: Terminal): void {
  const w = r.replayWriterRef.current;
  const size = w.paneSize;
  if (!size || !r.sizedRef.current || !r.visibleRef.current) return;
  resizeForReplay(w, term, size);
}

function finishReplay(c: SocketCtx, ws: WebSocket, delta: boolean, savedAnchor: ViewAnchor | null): void {
  const r = c.r;
  const term = r.termRef.current;
  if (term) restorePaneSize(r, term);
  c.applyPendingSize();
  if (!delta && term && term.rows > 0) {
    term.refresh(0, term.rows - 1);
  }
  c.setStatus("connected");
  sendPostReplayFrames(c, ws, term, delta);
  if (r.spawnChangedRef.current) {
    r.spawnChangedRef.current = false;
    c.inputQueue.clear();
  }
  c.flushInputQueue();
  flushRenderEvents(r);
  if (term) restoreAnchorWhenParsed(r, term, savedAnchor);
}

type ControlHandler = (c: SocketCtx, ws: WebSocket, msg: ControlMsg, resume: boolean) => void;

const CONTROL_FRAMES: ReadonlyArray<readonly [(msg: ControlMsg) => boolean, ControlHandler]> = [
  [(msg) => msg["type"] === "title" && typeof msg["data"] === "string", onTitleFrame],
  [(msg) => msg["type"] === "exit" && typeof msg["code"] === "number", onExitFrame],
  [(msg) => msg["type"] === "size", onSizeFrame],
  [(msg) => msg["type"] === "replay-start", onReplayStartFrame],
  [(msg) => msg["type"] === "replay-complete", onReplayCompleteFrame],
  [(msg) => msg["type"] === "error" && typeof msg["message"] === "string", onErrorFrame],
];

function onErrorFrame(c: SocketCtx, _ws: WebSocket, msg: ControlMsg): void {
  const message = msg["message"] as string;
  const fatal = isFatalPtyErrorMessage(message);
  if (fatal) {
    c.r.fatalErrorRef.current = true;
    c.inputQueue.clear();
  }
  c.r.onPtyErrorRef.current?.({ message, fatal });
}

function dispatchControlFrame(c: SocketCtx, ws: WebSocket, msg: ControlMsg, resume: boolean): void {
  c.r.writeBatchRef.current.flush();
  for (const [matches, handle] of CONTROL_FRAMES) {
    if (matches(msg)) {
      handle(c, ws, msg, resume);
      return;
    }
  }
}

function onSocketMessage(c: SocketCtx, ws: WebSocket, evt: MessageEvent, resume: boolean): void {
  if (c.r.stoppedRef.current || ws !== c.r.wsRef.current) return;

  if (evt.data instanceof ArrayBuffer) {
    onBinaryFrame(c.r, evt.data);
    return;
  }

  try {
    const msg = JSON.parse(evt.data as string) as ControlMsg;
    dispatchControlFrame(c, ws, msg, resume);
  } catch {
  }
}

function graceMsOf(r: SocketRefs): number {
  return r.serverEpochRef.current !== null ? quietReconnectMs : reattachGraceMs;
}

function armBarTimer(c: SocketCtx): void {
  const r = c.r;
  if (r.barTimerRef.current !== null) return;
  const barMs = r.restartDropRef.current ? graceMsOf(r) : REATTACH_BAR_MS;
  r.barTimerRef.current = after(barMs, () => {
    r.barTimerRef.current = null;
    c.setReattachWaiting(true);
  });
}

function armGraceTimer(c: SocketCtx): void {
  const r = c.r;
  if (r.graceTimerRef.current !== null) return;
  r.graceTimerRef.current = after(graceMsOf(r), () => {
    r.graceTimerRef.current = null;
    c.setStatus("reconnecting");
  });
}

function retryDelayAfterDrop(r: SocketRefs, sinceDropMs: number): number {
  const firstRetry = r.fastAttemptRef.current === 0 && r.slowAttemptRef.current === 0;
  const hiddenRestartMs =
    r.restartDropRef.current &&
    typeof document !== "undefined" &&
    document.visibilityState === "hidden"
      ? RESTART_HIDDEN_DOC_DELAY_MS
      : 0;
  if (firstRetry) return Math.round(Math.random() * FIRST_RETRY_JITTER_MS) + hiddenRestartMs;
  return reconnectDelayMs({
    sinceDropMs,
    fastAttempt: r.fastAttemptRef.current,
    slowAttempt: Math.min(r.slowAttemptRef.current, MAX_ATTEMPTS - 1),
    priority: r.priorityRef.current,
  });
}

function delayAfterEstablishedDrop(c: SocketCtx): number {
  const r = c.r;
  const now = Date.now();
  if (r.dropStartRef.current === 0) {
    r.dropStartRef.current = now;
    r.quietDropRef.current = r.restartDropRef.current;
  }
  armBarTimer(c);
  armGraceTimer(c);
  const sinceDropMs = now - r.dropStartRef.current;
  termTimings.reattachStart(c.slotKey);
  const delay = retryDelayAfterDrop(r, sinceDropMs);
  if (r.restartDropRef.current && r.priorityRef.current < PRIORITY_BACKGROUND) {
    attachScheduler.expectVisibleRestart(c.slotKey, delay);
  }
  if (sinceDropMs < FAST_WINDOW_MS) r.fastAttemptRef.current += 1;
  else r.slowAttemptRef.current += 1;
  return delay;
}

function closeAfterStop(c: SocketCtx): void {
  c.inputQueue.clear();
  c.clearReattachBar();
  c.setStatus("closed");
}

function closeAfterFatalError(c: SocketCtx): void {
  c.r.stoppedRef.current = true;
  c.clearRetryTimer();
  c.clearReattachBar();
  c.setStatus("closed");
}

function releaseClosedSocket(c: SocketCtx, ev?: { code?: number }): void {
  const r = c.r;
  r.writeBatchRef.current.dispose();
  r.restartDropRef.current = ev?.code === WS_CLOSE_SERVICE_RESTART;
  unwatchRenderEvents(r);
  r.frameHoldRef.current?.release();
  clearTimerRef(r.attachGuardRef);
  c.releaseSlot();
}

function peerGaveUp(c: SocketCtx): boolean {
  const r = c.r;
  const openedAt = r.openedAtRef.current;
  r.openedAtRef.current = 0;
  const ranMs = openedAt === 0 ? 0 : Date.now() - openedAt;
  r.failedTriesRef.current = ranMs >= PEER_MIN_OPEN_MS ? 0 : r.failedTriesRef.current + 1;
  if (peerConnectDecision(isPeerSessionId(c.sessionId), r.failedTriesRef.current) === "retry") return false;
  r.stoppedRef.current = true;
  c.inputQueue.clear();
  c.clearRetryTimer();
  c.clearGraceTimer();
  c.clearReattachBar();
  c.setStatus("closed");
  return true;
}

function onSocketClose(c: SocketCtx, ev?: { code?: number }): void {
  const r = c.r;
  releaseClosedSocket(c, ev);
  if (r.stoppedRef.current) {
    closeAfterStop(c);
    return;
  }
  if (r.fatalErrorRef.current) {
    closeAfterFatalError(c);
    return;
  }
  if (peerGaveUp(c)) return;
  const attempt = r.attemptRef.current;
  if (attempt >= MAX_ATTEMPTS && !r.everConnectedRef.current) {
    c.setStatus("closed");
    return;
  }
  r.attemptRef.current = attempt >= MAX_ATTEMPTS ? MAX_ATTEMPTS : attempt + 1;
  c.clearFlushTimer();
  r.replayBufRef.current = null;
  const delay = r.everConnectedRef.current ? delayAfterEstablishedDrop(c) : delayBeforeFirstOpen(c, attempt);
  r.retryTimerRef.current = after(delay, () => {
    r.retryTimerRef.current = null;
    c.reconnect();
  });
}

function delayBeforeFirstOpen(c: SocketCtx, attempt: number): number {
  c.setStatus("reconnecting");
  return slowBackoffMs(Math.min(attempt, MAX_ATTEMPTS - 1));
}

interface ConnectDeps {
  r: SocketRefs;
  sessionId: string;
  slotKey: string;
  inputQueue: InputQueue;
  setStatus: Dispatch<SetStateAction<SocketStatus>>;
  setReplayed: (v: boolean) => void;
  setReattachWaiting: (v: boolean) => void;
  timers: ReturnType<typeof useSocketTimers>;
  io: ReturnType<typeof useSocketIo>;
}

function useSocketConnect(d: ConnectDeps): () => void {
  const { r, sessionId, slotKey, inputQueue, setStatus, setReplayed, setReattachWaiting } = d;
  const { clearRetryTimer, clearGraceTimer, clearFlushTimer, clearReattachBar, releaseSlot } = d.timers;
  const { flushReplay, flushInputQueue, applyPendingSize } = d.io;
  const connect: () => void = useCallback(() => {
    beginAttach({
      r,
      sessionId,
      slotKey,
      inputQueue,
      setStatus,
      setReplayed,
      setReattachWaiting,
      clearRetryTimer,
      clearGraceTimer,
      clearFlushTimer,
      clearReattachBar,
      releaseSlot,
      flushReplay,
      flushInputQueue,
      applyPendingSize,
      reconnect: connect,
    });
  }, [
    r,
    sessionId,
    slotKey,
    inputQueue,
    setStatus,
    setReplayed,
    setReattachWaiting,
    clearRetryTimer,
    clearGraceTimer,
    clearFlushTimer,
    clearReattachBar,
    releaseSlot,
    flushReplay,
    flushInputQueue,
    applyPendingSize,
  ]);
  return connect;
}

function upgradeWouldLoseHistory(r: SocketRefs): boolean {
  const held = r.heldReplayRef.current;
  const offset = r.streamOffsetRef.current;
  if (held === null || offset === null) return false;
  const ringFromNow = Math.max(held.ringFrom, offset - held.ringCap);
  return held.from <= ringFromNow;
}

function followAttachTier(
  r: SocketRefs,
  slotKey: string,
  attachPriority: number,
  terminal: Terminal | null,
  connect: () => void,
  clearRetryTimer: () => void,
): void {
  r.priorityRef.current = attachPriority;
  const before = r.prevPriorityRef.current;
  r.prevPriorityRef.current = attachPriority;
  if (before === attachPriority) return;
  attachScheduler.setPriority(slotKey, attachPriority);
  if (
    attachPriority < PRIORITY_BACKGROUND &&
    r.cappedRef.current &&
    !r.stoppedRef.current &&
    terminal
  ) {
    r.cappedRef.current = false;
    if (upgradeWouldLoseHistory(r)) return;
    r.skipResumeRef.current = true;
    clearRetryTimer();
    connect();
  }
}

function resetForNewTerminal(r: SocketRefs): void {
  r.stoppedRef.current = false;
  r.attemptRef.current = 0;
  r.fatalErrorRef.current = false;
  r.everConnectedRef.current = false;
  r.failedTriesRef.current = 0;
  r.openedAtRef.current = 0;
  r.slowAttemptRef.current = 0;
  r.fastAttemptRef.current = 0;
  r.dropStartRef.current = 0;
  r.quietDropRef.current = false;
  r.replayBufRef.current = null;
  r.replayWriterRef.current = createReplayWriter();
  r.nudgePendingRef.current = false;
}

function forgetStreamPosition(r: SocketRefs): void {
  r.serverEpochRef.current = null;
  r.streamOffsetRef.current = null;
  r.attachEpochRef.current = null;
  r.spawnRef.current = null;
  r.attachSpawnRef.current = undefined;
  r.spawnChangedRef.current = false;
  r.deltaActiveRef.current = false;
  r.skipResumeRef.current = false;
  r.heldReplayRef.current = null;
  r.sizedRef.current = false;
  r.pendingSizeRef.current = null;
}

interface LifecycleDeps {
  r: SocketRefs;
  slotKey: string;
  inputQueue: InputQueue;
  setReplayed: (v: boolean) => void;
  timers: ReturnType<typeof useSocketTimers>;
  connect: () => void;
}

function startSocketLifecycle(d: LifecycleDeps): () => void {
  const { r, slotKey, inputQueue, setReplayed, timers, connect } = d;
  resetForNewTerminal(r);
  timers.clearReattachBar();
  setReplayed(false);
  forgetStreamPosition(r);
  const takenAt = Date.now();
  const taken = r.readOnlyRef.current ? null : takeScrollAnchor(r.sessionIdRef.current, takenAt);
  r.savedAnchorRef.current = taken === null ? null : { anchor: taken, takenAt };
  if (!r.readOnlyRef.current) termTimings.paneRegistered(slotKey);
  connect();

  return () => {
    r.stoppedRef.current = true;
    inputQueue.clear();
    timers.releaseSlot();
    attachScheduler.cancelVisibleRestart(slotKey);
    if (!r.readOnlyRef.current) termTimings.paneGone(slotKey);
    timers.clearRetryTimer();
    timers.clearGraceTimer();
    timers.clearFlushTimer();
    timers.clearReattachBar();
    clearTimerRef(r.heldTimerRef);
    r.heldNoticeShownRef.current = false;
    clearTimerRef(r.attachGuardRef);
    detachSocket(r);
  };
}

function frameSocket(r: SocketRefs): WebSocket | null {
  if (r.isReplayingRef.current || r.readOnlyRef.current || replayWriterBusy(r)) return null;
  const ws = r.wsRef.current;
  if (!ws || ws.readyState !== WebSocket.OPEN) return null;
  return ws;
}

function sendResizeFrame(r: SocketRefs, cols: number, rows: number): void {
  r.sizedRef.current = true;
  flushRenderEvents(r);
  const ws = frameSocket(r);
  if (!ws) return;
  ws.send(JSON.stringify({ type: "resize", cols, rows }));
  r.sentSizeRef.current = { cols, rows };
  r.frameHoldRef.current?.resizeSent(cols, rows, r.ptySizeRef.current);
}

function currentPtySize(r: SocketRefs): PtySize | null {
  return r.sentSizeRef.current ?? r.ptySizeRef.current;
}

function sendRedrawForcedFrame(r: SocketRefs, cols: number, rows: number): void {
  flushRenderEvents(r);
  const ws = frameSocket(r);
  if (!ws) return;
  const pty = currentPtySize(r);
  if (pty && (pty.cols !== cols || pty.rows !== rows)) return;
  ws.send(JSON.stringify({ type: "redraw" }));
  r.redrawPendingRef.current = false;
}

function sendRedrawFrame(r: SocketRefs, cols: number, rows: number): void {
  flushRenderEvents(r);
  const ws = frameSocket(r);
  if (!ws) return;
  if (!r.redrawPendingRef.current) return;
  r.redrawPendingRef.current = false;
  const pty = r.ptySizeRef.current;
  if (pty && (pty.cols !== cols || pty.rows !== rows)) return;
  ws.send(JSON.stringify({ type: "redraw" }));
}

function useSocketSenders(
  r: SocketRefs,
  slotKey: string,
  inputQueue: InputQueue,
  timers: ReturnType<typeof useSocketTimers>,
  setStatus: Dispatch<SetStateAction<SocketStatus>>,
) {
  const sendResize = useCallback((cols: number, rows: number) => sendResizeFrame(r, cols, rows), [r]);
  const sendRedraw = useCallback((cols: number, rows: number) => sendRedrawFrame(r, cols, rows), [r]);
  const sendRedrawForced = useCallback(
    (cols: number, rows: number) => sendRedrawForcedFrame(r, cols, rows),
    [r],
  );
  const getPtySize = useCallback(() => currentPtySize(r), [r]);

  const { releaseSlot, clearRetryTimer, clearGraceTimer, clearFlushTimer, clearReattachBar } = timers;
  const close = useCallback(() => {
    r.stoppedRef.current = true;
    inputQueue.clear();
    releaseSlot();
    attachScheduler.cancelVisibleRestart(slotKey);
    clearRetryTimer();
    clearGraceTimer();
    clearFlushTimer();
    detachSocket(r);
    clearReattachBar();
    setStatus("closed");
  }, [
    r,
    inputQueue,
    slotKey,
    releaseSlot,
    clearRetryTimer,
    clearGraceTimer,
    clearFlushTimer,
    clearReattachBar,
    setStatus,
  ]);

  return { sendResize, sendRedraw, sendRedrawForced, getPtySize, close };
}

function useSocketReconnect(
  r: SocketRefs,
  connect: () => void,
  setStatus: Dispatch<SetStateAction<SocketStatus>>,
): () => void {
  return useCallback(() => {
    r.failedTriesRef.current = 0;
    r.attemptRef.current = 0;
    r.stoppedRef.current = false;
    r.fatalErrorRef.current = false;
    setStatus("reconnecting");
    connect();
  }, [r, connect, setStatus]);
}

export function useTerminalSocket({
  sessionId,
  terminal,
  onTitle,
  onExit,
  onPtyError,
  attachPriority = PRIORITY_FOCUSED,
  readOnly = false,
  frameHold,
  shouldRepaint,
  visible = true,
}: UseTerminalSocketOptions): UseTerminalSocket {
  const [status, setStatus] = useState<SocketStatus>("connecting");
  const [reattachWaiting, setReattachWaiting] = useState(false);
  const [replayed, setReplayed] = useState(false);
  const r = useSocketRefs({
    sessionId,
    terminal,
    onTitle,
    onExit,
    onPtyError,
    attachPriority,
    readOnly,
    frameHold,
    shouldRepaint,
    visible,
  });
  const slotKey = useId();
  const [replayingView] = useState(() => replayingViewOf(r));
  const [inputQueue] = useState(() => new InputQueue());

  const timers = useSocketTimers(r, slotKey, setReattachWaiting);
  const io = useSocketIo(r, inputQueue, timers.clearFlushTimer, setStatus);

  useEffect(() => {
    r.termRef.current = terminal;
  }, [r, terminal]);

  useEffect(() => {
    if (!terminal) return;
    const parser = terminal.parser;
    if (typeof parser?.registerOscHandler !== "function") return;
    const handler = parser.registerOscHandler(SIZE_MARKER_OSC, () => true);
    return () => handler.dispose();
  }, [terminal]);

  useEffect(() => {
    r.onTitleRef.current = onTitle;
    r.onExitRef.current = onExit;
    r.onPtyErrorRef.current = onPtyError;
  }, [r, onTitle, onExit, onPtyError]);

  const connect = useSocketConnect({
    r,
    sessionId,
    slotKey,
    inputQueue,
    setStatus,
    setReplayed,
    setReattachWaiting,
    timers,
    io,
  });

  useEffect(
    () => followAttachTier(r, slotKey, attachPriority, terminal, connect, timers.clearRetryTimer),
    [r, attachPriority, slotKey, terminal, connect, timers.clearRetryTimer],
  );

  useEffect(() => {
    const onVisibility = () => {
      if (document.hidden) r.writeBatchRef.current.flush();
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [r]);

  useEffect(() => {
    if (visible) io.applyPendingSize();
  }, [visible, io.applyPendingSize]);

  useEffect(() => {
    if (!terminal || readOnly) return;
    const disposable = terminal.onData(io.sendOrQueueInput);
    return () => {
      disposable.dispose();
    };
  }, [terminal, readOnly, io.sendOrQueueInput]);

  useEffect(() => {
    if (!terminal) return;
    return startSocketLifecycle({ r, slotKey, inputQueue, setReplayed, timers, connect });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- key on
  }, [sessionId, terminal, readOnly]);

  const reconnect = useSocketReconnect(r, connect, setStatus);

  const { sendResize, sendRedraw, sendRedrawForced, getPtySize, close } = useSocketSenders(
    r,
    slotKey,
    inputQueue,
    timers,
    setStatus,
  );

  return {
    status,
    reattachWaiting,
    replayed,
    sendResize,
    sendRedraw,
    sendRedrawForced,
    getPtySize,
    sendInput: io.sendOrQueueInput,
    sendInputNow: io.sendInputNow,
    close,
    lastOutputMsRef: r.lastOutputMsRef,
    isReplayingRef: replayingView,
    reconnect,
  };
}
