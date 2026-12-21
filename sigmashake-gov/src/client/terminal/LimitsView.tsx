import {
  useEffect,
  useId,
  useRef,
  useState,
  type CSSProperties,
  type Dispatch,
  type KeyboardEvent as ReactKeyboardEvent,
  type SetStateAction,
} from "react";
import type { ClaudeUsageAccount } from "./claudeAccountsClient";
import {
  NO_WEEKLY_LIMIT_TEXT,
  SESSION_WINDOW_KEY,
  buildPooledWindows,
  formatResetDayTime,
  formatResetTime,
  type PooledWindow,
  type TimeFormatOptions,
} from "./claudeAccountsModel";
import { caHint, caError, leftFillColor } from "./claudeAccountsStyles";
import { useClaudeUsage, useNow } from "./useClaudeAccounts";

export const LIMITS_EMPTY_TEXT = "No Claude account reports subscription limits.";

const CLOCK_TICK_MS = 30_000;

const cardStyle: CSSProperties = {
  border: "1px solid var(--color-line-1)",
  borderRadius: 8,
  padding: 12,
  background: "var(--color-fill-4)",
  display: "flex",
  flexDirection: "column",
  gap: 10,
};

type SetActiveId = Dispatch<SetStateAction<string | null>>;

function clearIfActive(setActiveId: SetActiveId, id: string): void {
  setActiveId((cur) => (cur === id ? null : cur));
}

function cardHeading(w: PooledWindow, headingId: string) {
  return (
    <div style={{ display: "flex", alignItems: "baseline", gap: 8 }}>
      <h3
        id={headingId}
        style={{ margin: 0, fontSize: 13, fontWeight: 600, color: "var(--color-fg-0)" }}
      >
        {w.title}
      </h3>
      <span className={caHint}>{w.caption}</span>
    </div>
  );
}

function segmentNode(
  seg: PooledWindow["segments"][number],
  activeId: string | null,
  setActiveId: SetActiveId,
) {
  const unknown = seg.leftPct === null;
  const segText = `${seg.label}: ${unknown ? "usage unknown" : `${seg.leftPct}% left`}`;
  return (
    <div
      key={seg.id}
      tabIndex={0}
      role={unknown ? "img" : "meter"}
      title={segText}
      aria-label={segText}
      aria-valuemin={unknown ? undefined : 0}
      aria-valuemax={unknown ? undefined : 100}
      aria-valuenow={seg.leftPct === null ? undefined : seg.leftPct}
      onMouseEnter={() => setActiveId(seg.id)}
      onMouseLeave={() => clearIfActive(setActiveId, seg.id)}
      onFocus={() => setActiveId(seg.id)}
      onBlur={() => clearIfActive(setActiveId, seg.id)}
      style={{
        flex: 1,
        height: 10,
        borderRadius: 3,
        background: "var(--color-fill-3)",
        border: unknown ? "1px dashed var(--color-line-1)" : "1px solid transparent",
        outlineOffset: 2,
        overflow: "hidden",
        boxShadow: activeId === seg.id ? "0 0 0 2px var(--color-hig-blue)" : "none",
      }}
    >
      {seg.leftPct !== null && (
        <div
          style={{
            width: `${seg.leftPct}%`,
            height: "100%",
            background: leftFillColor(seg.leftPct),
          }}
        />
      )}
    </div>
  );
}

type ResetFormatter = (ms: number, time: TimeFormatOptions) => string;

function accountRowNode(
  row: PooledWindow["rows"][number],
  time: TimeFormatOptions,
  activeId: string | null,
  setActiveId: SetActiveId,
  formatReset: ResetFormatter,
) {
  return (
    <tr
      key={row.id}
      style={{
        color: "var(--color-fg-1)",
        background:
          activeId === row.id
            ? "color-mix(in oklab, var(--color-hig-blue) 10%, transparent)"
            : "transparent",
      }}
      onMouseEnter={() => setActiveId(row.id)}
      onMouseLeave={() => clearIfActive(setActiveId, row.id)}
    >
      <th scope="row" style={{ fontWeight: 600, textAlign: "left", padding: "3px 6px 3px 0" }}>
        {row.label}
      </th>
      <td style={{ padding: "3px 6px" }}>{row.plan.length > 0 ? row.plan : "—"}</td>
      <td style={{ padding: "3px 6px" }}>{row.signedIn ? "Yes" : "No"}</td>
      <td style={{ padding: "3px 6px" }}>
        {row.leftPct === null ? "—" : `${row.leftPct}%`}
      </td>
      <td style={{ padding: "3px 0 3px 6px" }}>
        {row.resetsAt === null ? "—" : formatReset(row.resetsAt, time)}
      </td>
    </tr>
  );
}

function WindowCard({ window: w, time }: { window: PooledWindow; time: TimeFormatOptions }) {
  const headingId = useId();
  const [activeId, setActiveId] = useState<string | null>(null);
  const heading = cardHeading(w, headingId);
  const formatReset: ResetFormatter = w.key === SESSION_WINDOW_KEY ? formatResetTime : formatResetDayTime;
  if (w.pooledLeftPct === null) {
    return (
      <section aria-labelledby={headingId} style={cardStyle}>
        {heading}
        <div role="status" style={{ fontSize: 12, color: "var(--color-fg-2)" }}>
          {NO_WEEKLY_LIMIT_TEXT}
        </div>
      </section>
    );
  }
  return (
    <section aria-labelledby={headingId} style={cardStyle}>
      {heading}

      <div
        style={{ fontSize: 30, fontWeight: 700, lineHeight: 1.1, color: "var(--color-fg-0)" }}
      >
        {w.pooledLeftPct}% left
      </div>

      <div
        role="group"
        aria-label={`${w.title} usage left, one segment per account`}
        style={{ display: "flex", gap: 3 }}
      >
        {w.segments.map((seg) => segmentNode(seg, activeId, setActiveId))}
      </div>

      <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 11 }}>
        <caption className={`${caHint} term-ca-hint--caption`}>
          Accounts, soonest reset first
        </caption>
        <thead>
          <tr style={{ color: "var(--color-fg-3)", textAlign: "left" }}>
            <th scope="col" style={{ fontWeight: 500, padding: "2px 6px 2px 0" }}>Account</th>
            <th scope="col" style={{ fontWeight: 500, padding: "2px 6px" }}>Plan</th>
            <th scope="col" style={{ fontWeight: 500, padding: "2px 6px" }}>Signed in</th>
            <th scope="col" style={{ fontWeight: 500, padding: "2px 6px" }}>Left</th>
            <th scope="col" style={{ fontWeight: 500, padding: "2px 0 2px 6px" }}>Resets</th>
          </tr>
        </thead>
        <tbody>
          {w.rows.map((row) => accountRowNode(row, time, activeId, setActiveId, formatReset))}
        </tbody>
      </table>
    </section>
  );
}

export function LimitsViewBody({
  accounts,
  loading,
  error,
  now,
  locale,
  timeZone,
}: {
  accounts: readonly ClaudeUsageAccount[] | null;
  loading: boolean;
  error: string | null;
  now: number;
  locale?: string;
  timeZone?: string;
}) {
  const windows = accounts === null ? [] : buildPooledWindows(accounts);
  const time: TimeFormatOptions = { now };
  if (locale !== undefined) time.locale = locale;
  if (timeZone !== undefined) time.timeZone = timeZone;
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
      {error !== null && (
        <div role="alert" className={caError}>
          {error}
        </div>
      )}
      {accounts === null && error === null && loading && (
        <div role="status" className={caHint}>
          Loading limits…
        </div>
      )}
      {accounts !== null && windows.length === 0 && (
        <div role="status" style={{ fontSize: 12, color: "var(--color-fg-2)" }}>
          {LIMITS_EMPTY_TEXT}
        </div>
      )}
      {windows.map((w) => (
        <WindowCard key={w.key} window={w} time={time} />
      ))}
    </div>
  );
}

const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]), [tabindex]:not([tabindex="-1"])';

function trapTabKey(e: ReactKeyboardEvent<HTMLDivElement>, card: HTMLDivElement | null): void {
  const nodes = Array.from(card?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []);
  const first = nodes[0];
  const last = nodes[nodes.length - 1];
  if (first === undefined || last === undefined) return;
  const active = document.activeElement;
  if (e.shiftKey && active === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && active === last) {
    e.preventDefault();
    first.focus();
  }
}

export function LimitsView({ onClose }: { onClose: () => void }) {
  const usage = useClaudeUsage(true);
  const now = useNow(CLOCK_TICK_MS);
  const titleId = useId();
  const cardRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    closeRef.current?.focus();
  }, []);

  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    trapTabKey(e, cardRef.current);
  };

  return (
    <div
      className="ghostmux-chooser-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={cardRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="ghostmux-chooser-card"
        style={{ width: "min(90vw, 760px)", height: "auto", maxHeight: "min(85vh, 760px)" }}
        onKeyDown={onKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={titleId} className="ghostmux-chooser-title">
            Claude usage limits
          </h2>
          <div style={{ display: "flex", gap: 6, alignItems: "center" }}>
            <button
              type="button"
              onClick={usage.refresh}
              className="ghostmux-chooser-icon-btn"
              aria-label="Refresh limits"
              title="Refresh"
            >
              ↺
            </button>
            <button
              ref={closeRef}
              type="button"
              onClick={onClose}
              className="ghostmux-chooser-icon-btn"
              aria-label="Close limits (Esc)"
              title="Close (Esc)"
            >
              ×
            </button>
          </div>
        </div>
        <div style={{ flex: 1, overflow: "auto", padding: 12 }}>
          <LimitsViewBody
            accounts={usage.data}
            loading={usage.loading}
            error={usage.error}
            now={now}
          />
        </div>
      </div>
    </div>
  );
}
