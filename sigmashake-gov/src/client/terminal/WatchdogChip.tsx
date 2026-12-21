import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
} from "react";
import { createPortal } from "react-dom";
import type { ApiResult } from "./apiResult";
import { trapTab } from "./ClaudeUsageBar";
import { useClaudeResource, useNow } from "./useClaudeAccounts";
import {
  WATCHDOG_POLL_MS,
  attentionCount,
  fetchWatchdog,
  formatSince,
  paneNeedsAttention,
  sortedPanes,
  verdictText,
  type WatchdogPane,
  type WatchdogReport,
} from "./watchdogClient";

export function chipLabel(count: number): string {
  return `${count} need attention`;
}

function PaneRow({
  pane,
  now,
  onPick,
}: {
  pane: WatchdogPane;
  now: number;
  onPick: (sessionId: string) => void;
}): ReactElement {
  const title = pane.title.length > 0 ? pane.title : pane.sessionId;
  const lastAction =
    pane.lastActionAt === ""
      ? "never"
      : `${pane.lastAction.length > 0 ? pane.lastAction : "action"} · ${formatSince(pane.lastActionAt, now)}`;
  return (
    <li className="watchdog-row-item">
      <button
        type="button"
        className="watchdog-row"
        data-attention={paneNeedsAttention(pane) ? "true" : "false"}
        data-session-id={pane.sessionId}
        aria-label={`${title}: ${verdictText(pane.verdict)}. Focus this pane`}
        onClick={() => onPick(pane.sessionId)}
      >
        <span className="watchdog-row-title">{title}</span>
        <span className="watchdog-row-verdict">{verdictText(pane.verdict)}</span>
        {pane.answered === true && (
          <span className="watchdog-row-answered">Answered — checking again</span>
        )}
        {pane.reason.length > 0 && <span className="watchdog-row-reason">{pane.reason}</span>}
        <span className="watchdog-row-meta">
          Since {formatSince(pane.since, now)} · Last action: {lastAction}
        </span>
      </button>
    </li>
  );
}

function WatchdogPanel({
  report,
  now,
  onPick,
  onClose,
}: {
  report: WatchdogReport;
  now: number;
  onPick: (sessionId: string) => void;
  onClose: () => void;
}): ReactElement {
  const titleId = useId();
  const cardRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    closeRef.current?.focus();
  }, []);
  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>): void => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    trapTab(e, cardRef.current);
  };
  const panes = sortedPanes(report.panes);
  return (
    <div
      className="ghostmux-chooser-backdrop"
      style={{ position: "fixed" }}
      onClick={onClose}
    >
      <div
        ref={cardRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="ghostmux-chooser-card"
        style={{ width: "min(90vw, 640px)", height: "auto", maxHeight: "min(85vh, 640px)" }}
        onKeyDown={onKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={titleId} className="ghostmux-chooser-title">
            Panes that need you
          </h2>
          <button
            ref={closeRef}
            type="button"
            onClick={onClose}
            className="ghostmux-chooser-icon-btn"
            aria-label="Close pane watchdog panel (Esc)"
            title="Close (Esc)"
          >
            ×
          </button>
        </div>
        <div style={{ flex: 1, overflow: "auto", padding: 12, fontSize: 12 }}>
          <p className="watchdog-swept">
            Last check: {formatSince(report.sweptAt, now)}
          </p>
          {panes.length === 0 ? (
            <p className="watchdog-empty">No pane needs you.</p>
          ) : (
            <ul className="watchdog-list">
              {panes.map((pane) => (
                <PaneRow key={pane.sessionId} pane={pane} now={now} onPick={onPick} />
              ))}
            </ul>
          )}
        </div>
      </div>
    </div>
  );
}

export function WatchdogChipView({
  report,
  now,
  onFocusSession,
  onOpen,
}: {
  report: WatchdogReport | null;
  now: number;
  onFocusSession?: (sessionId: string) => void;
  onOpen?: () => void;
}): ReactElement | null {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const count = attentionCount(report);

  const close = (): void => {
    setOpen(false);
    triggerRef.current?.focus();
  };
  const pick = (sessionId: string): void => {
    onFocusSession?.(sessionId);
    setOpen(false);
  };

  if (report === null || (count === 0 && !open)) return null;
  const panel =
    open && typeof document !== "undefined"
      ? createPortal(
          <WatchdogPanel report={report} now={now} onPick={pick} onClose={close} />,
          document.body,
        )
      : null;
  return (
    <div className="watchdog-chip-wrap">
      {count > 0 && (
        <button
          ref={triggerRef}
          type="button"
          className="claude-usage-details watchdog-chip"
          data-level="warn"
          aria-label={`${chipLabel(count)}. Open the list of panes`}
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={() => {
            if (!open) onOpen?.();
            setOpen(!open);
          }}
        >
          {chipLabel(count)}
        </button>
      )}
      {panel}
    </div>
  );
}

export function WatchdogChip({
  onFocusSession,
  fetcher = fetchWatchdog,
}: {
  onFocusSession?: (sessionId: string) => void;
  fetcher?: (signal: AbortSignal) => Promise<ApiResult<WatchdogReport>>;
}): ReactElement | null {
  const resource = useClaudeResource(fetcher, true, WATCHDOG_POLL_MS);
  const now = useNow(WATCHDOG_POLL_MS);
  return (
    <WatchdogChipView
      report={resource.data}
      now={now}
      onOpen={resource.refresh}
      {...(onFocusSession !== undefined ? { onFocusSession } : {})}
    />
  );
}
