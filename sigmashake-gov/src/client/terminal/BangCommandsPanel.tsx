import { delay } from "../lib/timers";
import {
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MutableRefObject,
  type ReactElement,
  type RefObject,
} from "react";
import {
  NO_BANG,
  bangPanelStore,
  bangRunBlocker,
  closeBangPanel,
  fetchBangOnce,
  getBangStore,
  guardWaitMessage,
  normalizeBang,
  openBangPanel,
  pendingCount,
  runBangItem,
  type BangDeps,
  type BangItem,
  type BangRunOptions,
  type BangResponse,
} from "./bangCommands";
import { trapTab } from "./ClaudeUsageBar";
import type { PollingStore } from "./emergency";
import type { TerminalHandle } from "./Terminal";

export type BangStatus = "pending" | "waiting" | "running" | "replying" | "done" | "failed" | "skipped";

const STATUS_TEXT: Readonly<Record<BangStatus, string>> = {
  pending: "Pending",
  waiting: "Waiting",
  running: "Running",
  replying: "Waiting for reply",
  done: "Done",
  failed: "Failed",
  skipped: "Skipped",
};

export const STOP_NOTE = "Stop prevents the next command. It does not end a command that is running.";

const commandStyle: CSSProperties = {
  margin: 0,
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
  whiteSpace: "pre-wrap",
  overflowWrap: "anywhere",
  flex: "1 1 auto",
  minWidth: 0,
};

const rowStyle: CSSProperties = {
  display: "flex",
  alignItems: "flex-start",
  gap: 8,
  padding: "6px 0",
  borderBottom: "1px solid var(--ss-border-default)",
};

const stripStyle: CSSProperties = {
  flexShrink: 0,
  display: "flex",
  alignItems: "center",
  justifyContent: "flex-end",
  boxSizing: "border-box",
  height: 24,
  padding: "0 6px",
  background: "color-mix(in srgb, var(--ghostmux-chrome-opaque) 88%, transparent)",
  borderTop: "1px solid color-mix(in srgb, var(--ghostmux-chrome-stroke) 65%, var(--ghostmux-glow))",
};

function BangChip({ sessionId, count, className }: { sessionId: string; count: number; className: string }): ReactElement {
  const label = `${count} ${count === 1 ? "command" : "commands"} recommended by the agent. Open the run panel.`;
  return (
    <button
      type="button"
      className={className}
      style={{ pointerEvents: "auto", minWidth: "auto", padding: "0 6px", fontSize: 10, fontWeight: 600 }}
      aria-label={label}
      aria-haspopup="dialog"
      title={label}
      data-testid="pane-bang-chip"
      onClick={(e) => {
        e.stopPropagation();
        openBangPanel(sessionId, e.currentTarget);
      }}
    >
      <span aria-hidden="true">{`! ${count}`}</span>
    </button>
  );
}

function BangStripBody({ sessionId }: { sessionId: string }): ReactElement | null {
  const store = getBangStore(sessionId);
  const res = useSyncExternalStore(store.subscribe, store.getSnapshot, () => NO_BANG);
  const count = pendingCount(res);
  if (count === 0) return null;
  return (
    <div
      className="ghostmux-pane-bang-strip"
      style={stripStyle}
      role="region"
      aria-label="Commands recommended by the agent"
      data-testid="pane-bang-strip"
    >
      <BangChip sessionId={sessionId} count={count} className="ss-iconbtn term-pane-btn" />
    </div>
  );
}

export function BangStrip({
  sessionId,
  sessionMissing,
}: {
  sessionId: string | undefined;
  sessionMissing: boolean | undefined;
}): ReactElement | null {
  if (sessionMissing || sessionId === undefined || sessionId === "") return null;
  return <BangStripBody sessionId={sessionId} />;
}

export type BangSender = Pick<TerminalHandle, "trySendInput">;

interface LocalStatus {
  turnId: string;
  map: Readonly<Record<string, BangStatus>>;
}

const NO_STATUS: Readonly<Record<string, BangStatus>> = Object.freeze({});

function effectiveStatus(item: BangItem, local: BangStatus | undefined): BangStatus {
  if (local === "waiting" || local === "running" || local === "replying") return local;
  if (item.ran) return "done";
  return local ?? "pending";
}

function sleep(ms: number): Promise<void> {
  return delay(ms);
}

function ItemRow({
  item,
  status,
  busy,
  onRun,
}: {
  item: BangItem;
  status: BangStatus;
  busy: boolean;
  onRun: () => void;
}): ReactElement {
  const blocker = bangRunBlocker(item);
  const disabled = busy || blocker !== null;
  return (
    <li style={rowStyle} data-testid="bang-item" data-status={status}>
      <pre style={commandStyle}>{item.command}</pre>
      {item.ruleId !== "" && (
        <span className="ss-badge" data-testid="bang-rule" title="The SSG rule that blocked this command">
          {item.ruleId}
        </span>
      )}
      <span data-testid="bang-status" style={{ fontSize: 11, minWidth: 100 }}>
        {STATUS_TEXT[status]}
      </span>
      <button
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        aria-label={`Run command ${item.index + 1}`}
        disabled={disabled}
        aria-disabled={disabled ? true : undefined}
        title={blocker ?? "Type this command into the pane"}
        onClick={onRun}
      >
        Run
      </button>
      {blocker !== null && !item.ran && (
        <span role="note" style={{ fontSize: 11 }}>
          {blocker}
        </span>
      )}
    </li>
  );
}

function ConfirmBox({
  commands,
  onConfirm,
  onCancel,
}: {
  commands: BangItem[];
  onConfirm: () => void;
  onCancel: () => void;
}): ReactElement {
  return (
    <div role="group" aria-label="Confirm run all" data-testid="bang-confirm" style={{ padding: "8px 0" }}>
      <p style={{ margin: "0 0 4px", fontSize: 12 }}>
        {`Type these ${commands.length} commands into the pane, one after the other:`}
      </p>
      <ol style={{ margin: "0 0 8px", paddingLeft: 20 }}>
        {commands.map((it) => (
          <li key={it.index}>
            <pre style={commandStyle}>{it.command}</pre>
          </li>
        ))}
      </ol>
      <button type="button" className="ss-btn ss-btn--secondary ss-btn--sm" onClick={onConfirm}>
        {`Confirm: run ${commands.length}`}
      </button>
      <button type="button" className="ss-btn ss-btn--ghost ss-btn--sm" onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}

interface PanelProps {
  sessionId: string;
  opener: HTMLElement | null;
  resolveHandle: (sessionId: string) => BangSender | null;
  restoreFocus: () => void;
}

function usePanelLife(cardRef: RefObject<HTMLDivElement | null>) {
  const stopped = useRef(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    cardRef.current?.focus();
    return () => {
      alive.current = false;
      stopped.current = true;
    };
  }, [cardRef]);
  return { stopped, alive };
}

export interface ListCtx {
  sessionId: string;
  turnId: string;
  list: BangItem[];
  resolveHandle: (sessionId: string) => BangSender | null;
  stopped: MutableRefObject<boolean>;
  setStatus: (command: string, status: BangStatus) => void;
  setMessage: (message: string) => void;
}

export function bangDeps(c: Pick<ListCtx, "sessionId" | "resolveHandle" | "stopped">): BangDeps {
  return {
    fetchBang: (sid, timeoutMs) => fetchBangOnce(sid, undefined, timeoutMs),
    trySend: (data) => c.resolveHandle(c.sessionId)?.trySendInput(data) ?? false,
    sleep,
    now: () => Date.now(),
    isStopped: () => c.stopped.current,
  };
}

async function runOneItem(c: ListCtx, item: BangItem, at: number): Promise<boolean> {
  if (c.resolveHandle(c.sessionId) === null) {
    c.setStatus(item.command, "failed");
    c.setMessage("The pane is not open.");
    return true;
  }
  c.setStatus(item.command, "running");
  let guardWaited = false;
  const opts: BangRunOptions = {
    awaitReply: at < c.list.length - 1,
    onGuardWait: (waitMs) => {
      guardWaited = true;
      c.setMessage(guardWaitMessage(waitMs));
    },
    onReplyWait: () => {
      c.setStatus(item.command, "replying");
      c.setMessage(`Waiting for the reply to command ${at + 1}.`);
    },
  };
  const out = await runBangItem(bangDeps(c), c.sessionId, item, c.turnId, opts);
  const ran = out.kind === "done" || out.ran === true;
  c.setStatus(item.command, ran ? "done" : "failed");
  if (out.kind === "done") {
    if (opts.awaitReply || guardWaited) c.setMessage("");
    return false;
  }
  const many = c.list.length > 1;
  if (!many) c.setMessage(out.message);
  else if (out.ran === true) c.setMessage(`Stopped after command ${at + 1}: ${out.message}`);
  else c.setMessage(`Command ${at + 1} failed: ${out.message}`);
  return true;
}

async function runBangList(c: ListCtx): Promise<void> {
  if (c.list.length > 1) for (const it of c.list) c.setStatus(it.command, "waiting");
  let failed = false;
  for (const [at, item] of c.list.entries()) {
    if (failed || c.stopped.current) c.setStatus(item.command, "skipped");
    else failed = await runOneItem(c, item, at);
  }
}

function useLocalStatus(alive: MutableRefObject<boolean>, currentTurnId: string) {
  const [local, setLocal] = useState<LocalStatus>({ turnId: "", map: NO_STATUS });
  const setStatusFor = (turnId: string, command: string, status: BangStatus): void => {
    if (!alive.current) return;
    const key = normalizeBang(command);
    setLocal((prev) => ({ turnId, map: { ...(prev.turnId === turnId ? prev.map : NO_STATUS), [key]: status } }));
  };
  return { statuses: local.turnId === currentTurnId ? local.map : NO_STATUS, setStatusFor };
}

function useBangRun(p: PanelProps, res: BangResponse, store: PollingStore<BangResponse>, life: ReturnType<typeof usePanelLife>) {
  const { sessionId, resolveHandle } = p;
  const { stopped, alive } = life;
  const { statuses, setStatusFor } = useLocalStatus(alive, res.turnId);
  const [message, setMessage] = useState("");
  const [confirming, setConfirming] = useState<{ turnId: string; list: BangItem[] } | null>(null);
  const [busy, setBusy] = useState(false);

  const runList = async (list: BangItem[], turnId: string): Promise<void> => {
    stopped.current = false;
    setBusy(true);
    setConfirming(null);
    setMessage("");
    await runBangList({
      sessionId,
      turnId,
      list,
      resolveHandle,
      stopped,
      setStatus: (command, status) => setStatusFor(turnId, command, status),
      setMessage: (m) => {
        if (alive.current) setMessage(m);
      },
    });
    if (alive.current) setBusy(false);
    store.refresh();
  };

  const confirm = (): void => {
    if (confirming === null) return;
    if (confirming.turnId === res.turnId) {
      void runList(confirming.list, confirming.turnId);
      return;
    }
    setConfirming(null);
    setMessage("The agent turn changed. Check the list and ask again.");
  };

  return {
    statuses,
    message,
    confirming: confirming?.list ?? null,
    busy,
    runOne: (item: BangItem) => void runList([item], res.turnId),
    ask: (list: BangItem[]) => setConfirming({ turnId: res.turnId, list }),
    confirm,
    cancel: () => setConfirming(null),
    stop: () => {
      stopped.current = true;
    },
  };
}

function BangPanel(props: PanelProps): ReactElement {
  const { sessionId, opener, restoreFocus } = props;
  const store = getBangStore(sessionId);
  const res: BangResponse = useSyncExternalStore(store.subscribe, store.getSnapshot, () => NO_BANG);
  const cardRef = useRef<HTMLDivElement>(null);
  const life = usePanelLife(cardRef);
  const run = useBangRun(props, res, store, life);

  const close = (): void => {
    closeBangPanel();
    if (opener !== null && opener.isConnected !== false) opener.focus();
    else restoreFocus();
  };
  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>): void => {
    if (e.key !== "Escape") {
      trapTab(e, cardRef.current);
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    close();
  };
  const runnable = res.items.filter((it) => bangRunBlocker(it) === null);

  return (
    <div className="ghostmux-chooser-backdrop" style={{ position: "fixed" }} onClick={close}>
      <div
        ref={cardRef}
        role="dialog"
        aria-modal="true"
        aria-label="Commands recommended by the agent"
        tabIndex={-1}
        className="ghostmux-chooser-card"
        style={{ width: "min(90vw, 720px)", height: "auto", maxHeight: "min(85vh, 720px)" }}
        onKeyDown={onKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <PanelHeader onClose={close} />
        <div style={{ flex: 1, overflow: "auto", padding: 12, fontSize: 12 }}>
          <PanelBody
            res={res}
            statuses={run.statuses}
            busy={run.busy}
            message={run.message}
            confirming={run.confirming}
            runnable={runnable}
            onRun={run.runOne}
            onAsk={() => run.ask(runnable)}
            onConfirm={run.confirm}
            onCancel={run.cancel}
            onStop={run.stop}
          />
        </div>
      </div>
    </div>
  );
}

function PanelHeader({ onClose }: { onClose: () => void }): ReactElement {
  return (
    <div className="ghostmux-chooser-header">
      <h2 className="ghostmux-chooser-title">Commands from the agent</h2>
      <button
        type="button"
        className="ghostmux-chooser-icon-btn"
        aria-label="Close commands panel (Esc)"
        title="Close (Esc)"
        onClick={onClose}
      >
        ×
      </button>
    </div>
  );
}

interface BodyProps {
  res: BangResponse;
  statuses: Readonly<Record<string, BangStatus>>;
  busy: boolean;
  message: string;
  confirming: BangItem[] | null;
  runnable: BangItem[];
  onRun: (item: BangItem) => void;
  onAsk: () => void;
  onConfirm: () => void;
  onCancel: () => void;
  onStop: () => void;
}

function Toolbar(p: Pick<BodyProps, "busy" | "runnable" | "confirming" | "onAsk" | "onStop">): ReactElement {
  const askDisabled = p.busy || p.runnable.length === 0 || p.confirming !== null;
  return (
    <div style={{ display: "flex", gap: 8, alignItems: "center", marginBottom: 8 }}>
      <button type="button" className="ss-btn ss-btn--primary ss-btn--sm" disabled={askDisabled} onClick={p.onAsk}>
        {`Run all (${p.runnable.length})`}
      </button>
      {p.busy && (
        <button type="button" className="ss-btn ss-btn--secondary ss-btn--sm" onClick={p.onStop}>
          Stop
        </button>
      )}
    </div>
  );
}

function BusyNote({ busy, ready }: { busy: boolean; ready: boolean }): ReactElement | null {
  if (busy) return <p style={{ margin: "0 0 8px" }}>{STOP_NOTE}</p>;
  if (ready) return null;
  return <p style={{ margin: "0 0 8px" }}>The pane is not at an empty Claude prompt. Run works when it is.</p>;
}

function RejectedNote({ count }: { count: number }): ReactElement | null {
  if (count <= 0) return null;
  const subject = count === 1 ? "command was" : "commands were";
  return (
    <p style={{ margin: "8px 0 0" }}>{`${count} recommended ${subject} hidden: the text has control or hidden characters.`}</p>
  );
}

function OmittedNote({ count }: { count: number }): ReactElement | null {
  if (count <= 0) return null;
  const subject = count === 1 ? "more command is" : "more commands are";
  return (
    <p data-testid="bang-omitted" style={{ margin: "8px 0 0" }}>{`${count} ${subject} not shown.`}</p>
  );
}

function PanelBody(p: BodyProps): ReactElement {
  const { res } = p;
  if (!res.supported || res.items.length === 0) {
    return <p data-testid="bang-empty">No commands to run.</p>;
  }
  return (
    <>
      <Toolbar busy={p.busy} runnable={p.runnable} confirming={p.confirming} onAsk={p.onAsk} onStop={p.onStop} />
      {p.confirming !== null && <ConfirmBox commands={p.confirming} onConfirm={p.onConfirm} onCancel={p.onCancel} />}
      <BusyNote busy={p.busy} ready={res.prompt.ready} />
      <div role="status" aria-live="polite" data-testid="bang-message">
        {p.message}
      </div>
      <ol style={{ listStyle: "none", margin: 0, padding: 0 }}>
        {res.items.map((item) => (
          <ItemRow
            key={`${item.index}:${item.command}`}
            item={item}
            status={effectiveStatus(item, p.statuses[normalizeBang(item.command)])}
            busy={p.busy}
            onRun={() => p.onRun(item)}
          />
        ))}
      </ol>
      <RejectedNote count={res.rejected} />
      <OmittedNote count={res.omitted} />
    </>
  );
}

export function BangCommandsHost({
  resolveHandle,
  restoreFocus,
}: {
  resolveHandle: (sessionId: string) => BangSender | null;
  restoreFocus: () => void;
}): ReactElement | null {
  const open = useSyncExternalStore(bangPanelStore.subscribe, bangPanelStore.getSnapshot, () => null);
  if (open === null) return null;
  return (
    <BangPanel
      key={open.sessionId}
      sessionId={open.sessionId}
      opener={open.opener}
      resolveHandle={resolveHandle}
      restoreFocus={restoreFocus}
    />
  );
}
