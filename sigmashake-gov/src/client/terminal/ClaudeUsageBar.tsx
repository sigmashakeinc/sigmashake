import {
  useEffect,
  useId,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { StatusGlyph } from "../components/run/StatusGlyph";
import type { JobStatus } from "../components/run/run-status";
import type { ApiResult } from "./apiResult";
import {
  claudeErrorMessage,
  createClaudeAccount,
  fetchClaudeActivity,
  putClaudeSettings,
  switchSessionClaudeAccount,
  type ClaudeAccount,
  type ClaudeAccountSettings,
  type ClaudeAccountStatus,
  type ClaudeActivitySnapshot,
  type ClaudeStaggerSettings,
  type ClaudeSwitchResult,
  type ClaudeUsageAccount,
} from "./claudeAccountsClient";
import {
  CLAUDE_DEFAULT_ACCOUNT_ID,
  CLAUDE_WINDOW_MS,
  NO_WEEKLY_LIMIT_TEXT,
  buildUsageEntries,
  formatClock,
  formatResetDayTime,
  formatResetTime,
  isWindowIdle,
  markNextPick,
  usageLevel,
  weeklyName,
  type ClaudeNext,
  type TimeFormatOptions,
  type UsageBarEntry,
  type UsageLevel,
} from "./claudeAccountsModel";
import { AddAccountDialog } from "./ClaudeAccountsPanel";
import { ClaudeActivityTable } from "./ClaudeActivityTable";
import { Glyph } from "./chrome/Glyph";
import { caHint, caPrimaryBtn, caSmallBtn } from "./claudeAccountsStyles";
import {
  useClaudeActivity,
  useClaudeSettings,
  useClaudeUsage,
  useNow,
  type ClaudeResource,
} from "./useClaudeAccounts";

const CLOCK_TICK_MS = 30_000;
const NARROW_BELOW_PX = 640;
export const USAGE_BAR_UNAVAILABLE_TEXT = "Claude usage unavailable";
export const USAGE_NO_FOCUS_TEXT = "Focus a Claude pane to switch";
const SWITCH_FAILED_TEXT = "Could not switch the account — try again.";
const DEFAULT_FAILED_TEXT = "Could not change the default account — try again.";
const STAGGER_NEEDS_TEXT = "Needs 2 or more signed-in accounts";
const STAGGER_EXPLAIN_TEXT =
  "Sends one short message with an idle account to start its 5-hour window. Uses a little of that account's usage.";
const ADD_FAILED_TEXT = "Could not add the account — try again.";
const STAGGER_FAILED_TEXT = "Could not change the stagger setting — try again.";

export function formatCountdown(resetsAt: number, now: number): string {
  const ms = resetsAt - now;
  if (!Number.isFinite(ms) || ms <= 0) return "now";
  const mins = Math.max(1, Math.round(ms / 60_000));
  const d = Math.floor(mins / 1440);
  const h = Math.floor((mins % 1440) / 60);
  const m = mins % 60;
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

function shownPct(pct: number | null): number | null {
  if (typeof pct !== "number" || !Number.isFinite(pct)) return null;
  return Math.round(Math.min(100, Math.max(0, pct)));
}

interface EntryText {
  chip: string;
  spoken: string;
  level: UsageLevel;
  muted: boolean;
}

function limitReported(entry: UsageBarEntry): boolean {
  return entry.limitSource === "mark" || entry.limitSource === "mark_unconfirmed";
}

function staleSuffix(entry: UsageBarEntry): string {
  if (!entry.stale) return "";
  return entry.staleMinutes === null ? " · stale" : ` · stale ${entry.staleMinutes}m`;
}

function freshnessSpoken(entry: UsageBarEntry): string {
  const age = !entry.stale
    ? ""
    : entry.staleMinutes === null
      ? ", usage is stale"
      : `, usage is ${entry.staleMinutes} minutes old`;
  const failed = entry.usageError === null ? "" : `, last refresh failed: ${entry.usageError}`;
  return `${age}${failed}`;
}

function limitedWithReset(pct: number | null, when: string, narrow: boolean): string {
  if (pct === null) return narrow ? `⛔ ${when}` : `⛔ resets ${when}`;
  return narrow ? `⛔ ${pct}% ${when}` : `⛔ ${pct}% · resets ${when}`;
}

function limitedChipText(
  pct: number | null,
  when: string | null,
  narrow: boolean,
  reported: boolean,
): string {
  const noReset = pct === null ? "⛔ limited" : `⛔ ${pct}% limited`;
  const base = when === null ? noReset : limitedWithReset(pct, when, narrow);
  return reported && !narrow ? `${base} · limit reported` : base;
}

function limitedSpoken(pct: number | null, when: string | null, reported: boolean): string {
  return [
    "limit reached",
    ...(pct === null ? [] : [`${pct}% of the 5-hour window used`]),
    ...(when === null ? [] : [`resets ${when}`]),
    ...(reported ? ["limit reported"] : []),
  ].join(", ");
}

function describeLimited(entry: UsageBarEntry, time: TimeFormatOptions, narrow: boolean): EntryText {
  const pct = entry.usageKnown ? shownPct(entry.sessionPct) : null;
  const when = entry.nextResetAt === null ? null : formatResetTime(entry.nextResetAt, time);
  const reported = limitReported(entry);
  return {
    chip: `${limitedChipText(pct, when, narrow, reported)}${staleSuffix(entry)}`,
    spoken: `${limitedSpoken(pct, when, reported)}${freshnessSpoken(entry)}`,
    level: "crit",
    muted: false,
  };
}

function describeActive(entry: UsageBarEntry): EntryText {
  const pct = shownPct(entry.sessionPct);
  return {
    chip: `${pct === null ? "—" : `${pct}%`}${staleSuffix(entry)}`,
    spoken: `${pct === null ? "usage unknown" : `${pct}% of the 5-hour window used`}${freshnessSpoken(entry)}`,
    level: usageLevel(pct),
    muted: false,
  };
}

function describeEntry(
  entry: UsageBarEntry,
  time: TimeFormatOptions,
  narrow: boolean,
): EntryText {
  switch (entry.status) {
    case "limited":
      return describeLimited(entry, time, narrow);
    case "signed_out":
      return { chip: "signed out", spoken: "not signed in", level: "unknown", muted: true };
    case "disabled":
      return { chip: "disabled", spoken: "disabled", level: "unknown", muted: true };
    case "active":
      return describeActive(entry);
  }
}

function switchBlocker(entry: UsageBarEntry): string | null {
  switch (entry.status) {
    case "active":
    case "limited":
      return null;
    case "signed_out":
      return "not signed in";
    case "disabled":
      return "disabled";
  }
}

function chipAction(entry: UsageBarEntry, blocker: string | null): string {
  const who = entry.fullName;
  if (blocker !== null) return `Cannot switch to ${who}: ${blocker}.`;
  return entry.status === "limited"
    ? `Switch focused pane to ${who} after a warning.`
    : `Switch focused pane to ${who}.`;
}

function chipLabel(entry: UsageBarEntry, text: EntryText): string {
  const tag = entry.isDefault ? " (default)" : "";
  const pick = entry.nextPick === undefined ? "" : ` ${entry.nextPick}.`;
  return `${entry.fullName}${tag}, ${text.spoken}.${pick} ${chipAction(entry, switchBlocker(entry))}`;
}

function weeklyWarningLines(entry: UsageBarEntry, resetPart: (at: number | null) => string): string[] {
  const lines: string[] = [];
  if (entry.weeklyLimits.length === 0) lines.push(NO_WEEKLY_LIMIT_TEXT);
  for (const w of entry.weeklyLimits) {
    const used = shownPct(w.pct);
    lines.push(
      `${weeklyName(w.label)}: ${used === null ? "usage unknown" : `${used}% used`}${resetPart(w.resetsAt)}`,
    );
  }
  return lines;
}

function limitWarningLines(entry: UsageBarEntry, time: TimeFormatOptions): string[] {
  const resetPart = (at: number | null): string =>
    at === null ? "" : `, resets ${formatResetTime(at, time)}`;
  const weeklyResetPart = (at: number | null): string =>
    at === null ? "" : `, resets ${formatResetDayTime(at, time)}`;
  const pct = entry.usageKnown ? shownPct(entry.sessionPct) : null;
  const lines = [
    `${pct === null ? "5-hour window: usage unknown" : `5-hour window: ${pct}% used`}${resetPart(entry.sessionResetsAt)}`,
  ];
  if (entry.usageKnown) lines.push(...weeklyWarningLines(entry, weeklyResetPart));
  if (limitReported(entry)) lines.push("Limit reported");
  return lines;
}

const MUTED_CHIP_STYLE: CSSProperties = { borderStyle: "dashed", background: "transparent" };

const LEVEL_COLOR: Record<UsageLevel, string> = {
  ok: "var(--color-success)",
  warn: "var(--color-warning)",
  crit: "var(--color-error)",
  unknown: "var(--color-fg-4)",
};

const nameStyle = (narrow: boolean): CSSProperties => ({
  minWidth: 0,
  maxWidth: narrow ? "6ch" : "14ch",
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
});

const thStyle: CSSProperties = { fontWeight: 500, padding: "2px 8px 4px 0", textAlign: "left" };

const PCTBAR_STYLE: CSSProperties = { display: "contents" };
const PCT_TRACK_STYLE: CSSProperties = { flex: "0 1000000 auto", minWidth: "0.75em" };
const RESET_HINT_STYLE: CSSProperties = { flex: "1 1 auto" };

function MiniMeter({ pct, name }: { pct: number | null; name: string }): ReactElement {
  const shown = shownPct(pct);
  const track: CSSProperties = {
    display: "inline-block",
    flex: "0 0 auto",
    width: 36,
    height: 6,
    borderRadius: 3,
    background: "var(--color-fill-3)",
    overflow: "hidden",
  };
  if (shown === null) {
    return <span aria-hidden="true" className="claude-usage-meter" style={track} />;
  }
  return (
    <span
      role="meter"
      aria-label={`${name} 5-hour usage ${shown}%`}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={shown}
      className="claude-usage-meter"
      style={track}
    >
      <span
        style={{
          display: "block",
          width: `${shown}%`,
          height: "100%",
          background: LEVEL_COLOR[usageLevel(shown)],
        }}
      />
    </span>
  );
}

function chipTitle(entry: UsageBarEntry, blocker: string | null): string {
  if (blocker !== null) return `Cannot switch: ${blocker}`;
  return entry.status === "limited"
    ? `Switch the focused pane to ${entry.fullName} (limit reached; asks to confirm)`
    : `Switch the focused pane to ${entry.fullName}`;
}

function Chip({
  entry,
  time,
  narrow,
  onSwitch,
  register,
}: {
  entry: UsageBarEntry;
  time: TimeFormatOptions;
  narrow: boolean;
  onSwitch: (entry: UsageBarEntry) => void;
  register: (key: string, node: HTMLButtonElement | null) => void;
}): ReactElement {
  const text = describeEntry(entry, time, narrow);
  const blocker = switchBlocker(entry);
  const usable = entry.status === "active" || entry.status === "limited";
  return (
    <button
      ref={(node) => register(entry.key, node)}
      type="button"
      className="ghostmux-header-chip ghostmux-header-chip--interactive claude-usage-seg"
      data-metric="claude-usage"
      data-level={text.level}
      data-status={entry.status}
      data-account={entry.id}
      data-stale={entry.stale ? "true" : undefined}
      aria-label={chipLabel(entry, text)}
      aria-disabled={blocker === null ? undefined : "true"}
      title={chipTitle(entry, blocker)}
      style={{
        ...(text.muted || entry.stale ? MUTED_CHIP_STYLE : null),
        cursor: blocker === null ? "pointer" : "not-allowed",
      }}
      onClick={() => onSwitch(entry)}
    >
      {entry.isDefault && (
        <span aria-hidden="true" className="claude-usage-star" style={{ flex: "none" }}>
          ★
        </span>
      )}
      <span className="claude-usage-name" style={nameStyle(narrow)} title={entry.fullName}>
        {entry.name}
      </span>
      {entry.nextPick !== undefined && (
        <span
          className="claude-usage-note"
          role="img"
          data-next="true"
          title={entry.nextPick}
          aria-label={entry.nextPick}
          style={{ flex: "none" }}
        >
          next
        </span>
      )}
      <MiniMeter pct={usable ? entry.sessionPct : null} name={entry.name} />
      <strong className="claude-usage-pct" style={{ whiteSpace: "nowrap" }}>
        {text.chip}
      </strong>
    </button>
  );
}

interface Notice {
  kind: "info" | "error";
  text: string;
}

function NoticeText({
  notice,
  onDismiss,
  className,
}: {
  notice: Notice;
  onDismiss?: () => void;
  className: string;
}): ReactElement {
  return (
    <span
      role={notice.kind === "error" ? "alert" : "status"}
      className={className}
      data-kind={notice.kind}
    >
      <span className="claude-usage-message-text">{notice.text}</span>
      {onDismiss !== undefined && (
        <button
          type="button"
          className="claude-usage-message-dismiss"
          aria-label="Dismiss message"
          title="Dismiss message"
          onClick={onDismiss}
        >
          <Glyph name="close" size={14} />
        </button>
      )}
    </span>
  );
}

export function trapTab(e: ReactKeyboardEvent<HTMLElement>, card: HTMLElement | null): boolean {
  if (e.key !== "Tab" || card === null) return false;
  const items = card.querySelectorAll<HTMLElement>("button:not([disabled])");
  const first = items[0];
  const last = items[items.length - 1];
  if (first === undefined || last === undefined) return false;
  const active = document.activeElement;
  if (!card.contains(active)) {
    e.preventDefault();
    first.focus();
  } else if (e.shiftKey && active === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && active === last) {
    e.preventDefault();
    first.focus();
  }
  return true;
}

function SwitchConfirm({
  entry,
  time,
  onConfirm,
  onCancel,
}: {
  entry: UsageBarEntry;
  time: TimeFormatOptions;
  onConfirm: () => void;
  onCancel: () => void;
}): ReactElement {
  const name = entry.name;
  const limited = entry.status === "limited";
  const titleId = useId();
  const descId = useId();
  const cardRef = useRef<HTMLDivElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    cancelRef.current?.focus();
  }, []);

  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>): void => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onCancel();
      return;
    }
    trapTab(e, cardRef.current);
  };

  return (
    <div className="ghostmux-chooser-backdrop" style={{ position: "fixed" }} onClick={onCancel}>
      <div
        ref={cardRef}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={descId}
        className="ghostmux-chooser-card"
        style={{ width: "min(90vw, 420px)", height: "auto" }}
        onKeyDown={onKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={titleId} className="ghostmux-chooser-title">
            Switch Claude account
          </h2>
        </div>
        <div style={{ padding: 12, fontSize: 12 }}>
          <div id={descId} style={{ margin: "0 0 12px" }}>
            <p style={{ margin: 0 }}>
              {limited
                ? `${name} has reached its limit. Switch this pane to ${name} anyway? The conversation resumes on ${name}.`
                : `Switch this pane to ${name}? The conversation resumes on ${name}.`}
            </p>
            {limited && (
              <ul style={{ margin: "8px 0 0", paddingLeft: 18 }}>
                {limitWarningLines(entry, time).map((line) => (
                  <li key={line}>{line}</li>
                ))}
              </ul>
            )}
          </div>
          <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
            <button ref={cancelRef} type="button" className={caSmallBtn} onClick={onCancel}>
              Cancel
            </button>
            <button
              type="button"
              className={caPrimaryBtn}
              onClick={onConfirm}
            >
              {limited ? "Switch anyway" : "Switch"}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

function PctBar({ pct, label }: { pct: number | null; label: string }): ReactElement {
  const shown = shownPct(pct);
  if (shown === null) {
    return (
      <span className={`${caHint} claude-usage-window__pct ss-num`} title={`${label} unknown`}>
        —
      </span>
    );
  }
  return (
    <span className="claude-usage-pctbar" style={PCTBAR_STYLE}>
      <span
        role="meter"
        aria-label={`${label} ${shown}%`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={shown}
        className="claude-usage-window__track"
        style={PCT_TRACK_STYLE}
      >
        <span
          className="claude-usage-window__fill"
          style={{ width: `${shown}%`, background: LEVEL_COLOR[usageLevel(shown)] }}
        />
      </span>
      <span className="claude-usage-window__pct ss-num">{shown}%</span>
    </span>
  );
}

function resetHintLine(at: number | null, now: number, when: (ms: number) => string): ReactNode {
  if (at === null || at <= now) return null;
  const text = `resets ${when(at)}`;
  return (
    <div className={`${caHint} claude-usage-window__reset ss-truncate`} title={text} style={RESET_HINT_STYLE}>
      {text}
    </div>
  );
}

function WeeklyCell({
  entry,
  time,
  now,
}: {
  entry: UsageBarEntry;
  time: TimeFormatOptions;
  now: number;
}): ReactElement {
  if (!entry.usageKnown) {
    return <PctBar pct={null} label={`${entry.name} weekly usage`} />;
  }
  if (entry.weeklyLimits.length === 0) {
    return (
      <span className={`${caHint} claude-usage-window__note ss-truncate`} title={NO_WEEKLY_LIMIT_TEXT}>
        {NO_WEEKLY_LIMIT_TEXT}
      </span>
    );
  }
  return (
    <div className="claude-usage-windows">
      {entry.weeklyLimits.map((w, index) => (
        <div key={`${w.label}:${index}`} className="claude-usage-window">
          {w.label !== "" && (
            <span className={`${caHint} claude-usage-window__label ss-truncate`} title={w.label}>
              {w.label}
            </span>
          )}
          <PctBar
            pct={w.pct}
            label={`${entry.name} weekly usage${w.label === "" ? "" : ` ${w.label}`}`}
          />
          {resetHintLine(w.resetsAt, now, (ms) => formatResetDayTime(ms, time))}
        </div>
      ))}
    </div>
  );
}

function statusText(entry: UsageBarEntry): string {
  const base = entry.status === "signed_out" ? "signed out" : entry.status;
  return entry.isDefault ? `${base} (default)` : base;
}

const STATUS_GLYPH_OF: Readonly<Record<ClaudeAccountStatus, JobStatus>> = {
  active: "success",
  limited: "waiting",
  signed_out: "neutral",
  disabled: "neutral",
};

function StatusCell({ entry }: { entry: UsageBarEntry }): ReactElement {
  const text = statusText(entry);
  return (
    <td data-label="Status">
      <span className="claude-usage-status" data-status={entry.status}>
        <StatusGlyph status={STATUS_GLYPH_OF[entry.status]} size={14} decorative />
        <span className="claude-usage-status__text ss-truncate" title={text}>
          {text}
        </span>
      </span>
    </td>
  );
}

function nameTitle(entry: UsageBarEntry): string | undefined {
  if (entry.fullName.includes("@")) return entry.fullName;
  return entry.email.length > 0 ? entry.email : undefined;
}

function primedTitleOf(entry: UsageBarEntry, now: number, time: TimeFormatOptions): string | undefined {
  const primedAgo = now - entry.lastPrimeAt;
  return entry.lastPrimeAt > 0 && primedAgo >= 0 && primedAgo < CLAUDE_WINDOW_MS
    ? `Window started by stagger at ${formatClock(entry.lastPrimeAt, time)}`
    : undefined;
}

function resetCellContent(
  startsAt: string,
  reset: number | null,
  time: TimeFormatOptions,
  now: number,
): ReactElement {
  if (startsAt.length > 0) {
    const text = `starts ${startsAt}`;
    return (
      <div className={`${caHint} claude-usage-value ss-truncate`} title={text}>
        {text}
      </div>
    );
  }
  if (reset === null) return <div className="claude-usage-value ss-truncate">—</div>;
  const clock = formatResetTime(reset, time);
  const left = formatCountdown(reset, now);
  return (
    <div className="claude-usage-value ss-truncate" title={`${clock} · ${left}`}>
      {clock}
      <span className={caHint}> · {left}</span>
    </div>
  );
}

const ROW_STYLE = { color: "var(--color-fg-1)" } as const;
const MUTED_ROW_STYLE = { color: "var(--color-fg-1)", background: "var(--ds-bg-subtle)" } as const;

function isMutedSlot(entry: UsageBarEntry): boolean {
  return entry.status === "signed_out" || entry.status === "disabled";
}

function NameCell({ entry }: { entry: UsageBarEntry }): ReactElement {
  return (
    <th
      scope="row"
      className="claude-usage-account-name"
      title={nameTitle(entry) === undefined ? entry.name : undefined}
    >
      <span className="claude-usage-account-name__text ss-truncate" title={nameTitle(entry)}>
        {entry.name}
      </span>
    </th>
  );
}

function DefaultCell({
  entry,
  busy,
  onMakeDefault,
}: {
  entry: UsageBarEntry;
  busy: boolean;
  onMakeDefault: (entry: UsageBarEntry) => void;
}): ReactElement {
  const canDefault = !isMutedSlot(entry) && !entry.isDefault;
  return (
    <td data-label="Default">
      {canDefault ? (
        <button
          type="button"
          className={caSmallBtn}
          disabled={busy}
          aria-label={`Make ${entry.name} the default account`}
          onClick={() => onMakeDefault(entry)}
        >
          Make default
        </button>
      ) : null}
    </td>
  );
}

function PanelRow({
  entry,
  time,
  now,
  busy,
  onMakeDefault,
}: {
  entry: UsageBarEntry;
  time: TimeFormatOptions;
  now: number;
  busy: boolean;
  onMakeDefault: (entry: UsageBarEntry) => void;
}): ReactElement {
  const idle = isWindowIdle(entry, now);
  const startsAt = idle && entry.nextPrimeAt > 0 ? formatClock(entry.nextPrimeAt, time) : "";
  return (
    <tr
      data-status={entry.status}
      data-muted={isMutedSlot(entry) ? "true" : undefined}
      style={isMutedSlot(entry) ? MUTED_ROW_STYLE : ROW_STYLE}
    >
      <NameCell entry={entry} />
      <td data-label="5h">
        <div className="claude-usage-window">
          <PctBar pct={entry.sessionPct} label={`${entry.name} 5-hour usage`} />
          {entry.usageKnown && resetHintLine(entry.sessionResetsAt, now, (ms) => formatResetTime(ms, time))}
        </div>
      </td>
      <td data-label="Weekly">
        <WeeklyCell entry={entry} time={time} now={now} />
      </td>
      <td title={primedTitleOf(entry, now, time)} data-label="Resets">
        {resetCellContent(startsAt, entry.nextResetAt, time, now)}
      </td>
      <StatusCell entry={entry} />
      <DefaultCell entry={entry} busy={busy} onMakeDefault={onMakeDefault} />
    </tr>
  );
}

export function UsagePanel({
  entries,
  time,
  now,
  notice,
  busy,
  stagger,
  onToggleStagger,
  onMakeDefault,
  onDismissNotice,
  onClose,
  activity,
}: {
  activity: ClaudeResource<ClaudeActivitySnapshot>;
  entries: readonly UsageBarEntry[];
  time: TimeFormatOptions;
  now: number;
  notice: Notice | null;
  busy: boolean;
  stagger: ClaudeStaggerSettings | undefined;
  onToggleStagger: (enabled: boolean) => void;
  onMakeDefault: (entry: UsageBarEntry) => void;
  onDismissNotice: () => void;
  onClose: () => void;
}): ReactElement {
  const titleId = useId();
  const cardRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    closeRef.current?.focus();
  }, []);

  useEffect(() => {
    const onDocumentKeyDown = (e: KeyboardEvent): void => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onDocumentKeyDown);
    return () => document.removeEventListener("keydown", onDocumentKeyDown);
  }, [onClose]);

  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>): void => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    trapTab(e, cardRef.current);
  };

  return (
    <div
      className="ghostmux-chooser-backdrop claude-usage-panel-backdrop"
      style={{ position: "fixed" }}
      onClick={onClose}
    >
      <div
        ref={cardRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="ghostmux-chooser-card claude-usage-panel"
        onKeyDown={onKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={titleId} className="ghostmux-chooser-title">
            Claude usage — all accounts
          </h2>
          <button
            ref={closeRef}
            type="button"
            onClick={onClose}
            className="ghostmux-chooser-icon-btn"
            aria-label="Close usage panel (Esc)"
            title="Close (Esc)"
          >
            <Glyph name="close" size={14} />
          </button>
        </div>
        <div className="claude-usage-panel__body">
          {notice !== null && (
            <NoticeText
              notice={notice}
              onDismiss={onDismissNotice}
              className="claude-usage-message claude-usage-message--panel"
            />
          )}
          {stagger !== undefined && (
            <div
              className="claude-usage-stagger"
              style={{ display: "flex", alignItems: "center", flexWrap: "wrap", gap: 8, paddingBottom: 8 }}
            >
              <button
                type="button"
                role="switch"
                aria-checked={stagger.enabled}
                disabled={busy || stagger.eligibleAccounts < 2}
                className={caSmallBtn}
                onClick={() => onToggleStagger(!stagger.enabled)}
              >
                Stagger 5h windows
              </button>
              <span className={caHint}>{stagger.enabled ? "On" : "Off"}</span>
              {stagger.eligibleAccounts < 2 && <span className={caHint}>{STAGGER_NEEDS_TEXT}</span>}
              {stagger.enabled && stagger.effectiveGapMinutes > 0 && (
                <span className={caHint}>One reset about every {stagger.effectiveGapMinutes} min</span>
              )}
              {stagger.enabled && <div className={`${caHint} term-ca-hint--wide`}>{STAGGER_EXPLAIN_TEXT}</div>}
            </div>
          )}
          <table className="claude-usage-accounts">
            <caption className={`${caHint} term-ca-hint--caption`}>
              Used % of each window. One row for each account. Same order as the account choice.
            </caption>
            <thead>
              <tr style={{ color: "var(--color-fg-3)" }}>
                <th scope="col" style={thStyle}>Account</th>
                <th scope="col" style={thStyle}>5h</th>
                <th scope="col" style={thStyle}>Weekly</th>
                <th scope="col" style={thStyle}>Resets</th>
                <th scope="col" style={thStyle}>Status</th>
                <th scope="col" style={{ ...thStyle, paddingRight: 0 }}>Default</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((entry) => (
                <PanelRow
                  key={entry.key}
                  entry={entry}
                  time={time}
                  now={now}
                  busy={busy}
                  onMakeDefault={onMakeDefault}
                />
              ))}
            </tbody>
          </table>
          <ClaudeActivityTable
            entries={entries}
            snapshot={activity.data}
            failed={activity.error !== null}
          />
        </div>
      </div>
    </div>
  );
}

function useNarrow(ref: RefObject<HTMLElement | null>): boolean {
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (el === null || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((records) => {
      const width = records[0]?.contentRect.width;
      if (typeof width === "number") setNarrow(width < NARROW_BELOW_PX);
    });
    observer.observe(el.parentElement ?? el);
    return () => observer.disconnect();
  }, [ref]);
  return narrow;
}

interface PendingSwitch {
  entry: UsageBarEntry;
  sessionId: string;
}

type SwitchFn = (
  sessionId: string,
  accountId: string,
) => Promise<ApiResult<ClaudeSwitchResult>>;
type SetDefaultFn = (accountId: string) => Promise<ApiResult<ClaudeAccountSettings>>;

const defaultSwitch: SwitchFn = (sessionId, accountId) =>
  switchSessionClaudeAccount(sessionId, accountId);
type SetStaggerFn = (enabled: boolean) => Promise<ApiResult<ClaudeAccountSettings>>;
const defaultSetStagger: SetStaggerFn = (enabled) => putClaudeSettings({ stagger: { enabled } });
const defaultSetDefault: SetDefaultFn = (accountId) =>
  putClaudeSettings({ defaultAccount: accountId });

function detailsAvailable(entryCount: number, singleAccount: boolean): boolean {
  return entryCount > 0 && !singleAccount;
}

interface BarOps {
  setRowNotice: (notice: Notice | null) => void;
  setPanelNotice: (notice: Notice | null) => void;
  setPending: (pending: PendingSwitch | null) => void;
  setBusyDefault: (busy: boolean) => void;
  setAdding: (adding: boolean) => void;
  setAddBusy: (busy: boolean) => void;
  setAddError: (message: string | null) => void;
  chipRefs: { current: Map<string, HTMLButtonElement> };
  getFocusedSessionId: (() => string | null) | undefined;
  switchAccount: SwitchFn;
  setDefaultAccount: SetDefaultFn;
  setStaggerEnabled: SetStaggerFn;
  createAccount: (body: { id: string; label: string }) => Promise<ApiResult<ClaudeAccount>>;
  onAdded: (() => void) | undefined;
  onSwitched: (() => void) | undefined;
  onDefaultChanged: ((settings: ClaudeAccountSettings) => void) | undefined;
  onStaggerChanged: ((settings: ClaudeAccountSettings) => void) | undefined;
}

function requestSwitchOp(ops: BarOps, entry: UsageBarEntry): void {
  const blocker = switchBlocker(entry);
  if (blocker !== null) {
    ops.setRowNotice({ kind: "error", text: `Cannot switch to ${entry.name}: ${blocker}.` });
    return;
  }
  const sessionId = ops.getFocusedSessionId?.() ?? null;
  if (sessionId === null || sessionId.length === 0) {
    ops.setRowNotice({ kind: "error", text: USAGE_NO_FOCUS_TEXT });
    return;
  }
  ops.setRowNotice(null);
  ops.setPending({ entry, sessionId });
}

function cancelSwitchOp(ops: BarOps, target: PendingSwitch): void {
  ops.setPending(null);
  ops.chipRefs.current.get(target.entry.key)?.focus();
}

async function confirmSwitchOp(ops: BarOps, target: PendingSwitch): Promise<void> {
  ops.setPending(null);
  ops.chipRefs.current.get(target.entry.key)?.focus();
  const name = target.entry.name;
  ops.setRowNotice({ kind: "info", text: `Switching this pane to ${name}…` });
  try {
    const result = await ops.switchAccount(target.sessionId, target.entry.id);
    if (result.kind === "success") {
      ops.setRowNotice({ kind: "info", text: `This pane now uses ${name}.` });
      ops.onSwitched?.();
    } else {
      ops.setRowNotice({ kind: "error", text: claudeErrorMessage(result) });
    }
  } catch {
    ops.setRowNotice({ kind: "error", text: SWITCH_FAILED_TEXT });
  }
}

async function makeDefaultOp(ops: BarOps, entry: UsageBarEntry): Promise<void> {
  const target = entry.id === CLAUDE_DEFAULT_ACCOUNT_ID ? "" : entry.id;
  ops.setBusyDefault(true);
  ops.setPanelNotice(null);
  try {
    const result = await ops.setDefaultAccount(target);
    if (result.kind === "success") {
      ops.setPanelNotice({ kind: "info", text: `${entry.name} is now the default account.` });
      ops.onDefaultChanged?.(result.data);
    } else {
      ops.setPanelNotice({ kind: "error", text: claudeErrorMessage(result) });
    }
  } catch {
    ops.setPanelNotice({ kind: "error", text: DEFAULT_FAILED_TEXT });
  }
  ops.setBusyDefault(false);
}

async function toggleStaggerOp(ops: BarOps, enabled: boolean): Promise<void> {
  ops.setBusyDefault(true);
  ops.setPanelNotice(null);
  try {
    const result = await ops.setStaggerEnabled(enabled);
    if (result.kind === "success") {
      ops.onStaggerChanged?.(result.data);
    } else {
      ops.setPanelNotice({ kind: "error", text: claudeErrorMessage(result) });
    }
  } catch {
    ops.setPanelNotice({ kind: "error", text: STAGGER_FAILED_TEXT });
  }
  ops.setBusyDefault(false);
}

async function addAccountOp(ops: BarOps, id: string, label: string): Promise<void> {
  ops.setAddBusy(true);
  ops.setAddError(null);
  try {
    const result = await ops.createAccount({ id, label });
    if (result.kind === "success") {
      ops.setAdding(false);
      ops.onAdded?.();
    } else {
      ops.setAddError(claudeErrorMessage(result));
    }
  } catch {
    ops.setAddError(ADD_FAILED_TEXT);
  }
  ops.setAddBusy(false);
}

function emptyBody(
  accounts: readonly ClaudeUsageAccount[] | null,
  error: string | null,
  loading: boolean,
): ReactElement {
  if (accounts === null && error === null && loading) {
    return <span className="claude-usage-note">Loading Claude usage…</span>;
  }
  if (accounts === null && error === null) return <span className="claude-usage-note" />;
  return (
    <span className="claude-usage-note" title={error ?? undefined}>
      {USAGE_BAR_UNAVAILABLE_TEXT}
    </span>
  );
}

interface BarBodyInput {
  accounts: readonly ClaudeUsageAccount[] | null;
  entries: readonly UsageBarEntry[];
  loading: boolean;
  error: string | null;
  singleAccount: boolean;
  open: boolean;
  time: TimeFormatOptions;
  narrow: boolean;
  triggerRef: RefObject<HTMLButtonElement | null>;
  onSwitch: (entry: UsageBarEntry) => void;
  register: (key: string, node: HTMLButtonElement | null) => void;
  onToggleOpen: () => void;
  onAdd: () => void;
}

function chipsBody(b: BarBodyInput): ReactElement {
  return (
    <>
      {b.entries.map((entry) => (
        <Chip
          key={entry.key}
          entry={entry}
          time={b.time}
          narrow={b.narrow}
          onSwitch={b.onSwitch}
          register={b.register}
        />
      ))}
      <button
        ref={b.triggerRef}
        type="button"
        className="claude-usage-details"
        aria-label="Open Claude usage details for all accounts"
        aria-haspopup="dialog"
        aria-expanded={b.open}
        onClick={b.onToggleOpen}
      >
        Details
      </button>
      {b.error !== null && (
        <span
          className="claude-usage-note claude-usage-error"
          role="status"
          data-state="error"
          title={b.error}
        >
          ⚠ usage update failed
        </span>
      )}
    </>
  );
}

function barBody(b: BarBodyInput): ReactElement {
  if (b.singleAccount) {
    return (
      <button
        type="button"
        className="claude-usage-details"
        aria-haspopup="dialog"
        onClick={b.onAdd}
      >
        Add Claude account
      </button>
    );
  }
  if (b.entries.length > 0) return chipsBody(b);
  return emptyBody(b.accounts, b.error, b.loading);
}

function addDialogNode(
  addBusy: boolean,
  addError: string | null,
  onSubmit: (id: string, label: string) => void,
  onClose: () => void,
): ReactElement {
  return (
    <div className="ghostmux-chooser-backdrop" style={{ position: "fixed" }} onClick={onClose}>
      <div style={{ width: "min(90vw, 420px)" }} onClick={(e) => e.stopPropagation()}>
        <AddAccountDialog
          busy={addBusy}
          serverError={addError}
          onSubmit={onSubmit}
          onCancel={onClose}
        />
      </div>
    </div>
  );
}

function portalNode(node: ReactElement | null): ReactElement | null {
  return node !== null && typeof document !== "undefined" ? createPortal(node, document.body) : node;
}

export interface UsageBarProps {
  accounts: readonly ClaudeUsageAccount[] | null;
  loading: boolean;
  error: string | null;
  now: number;
  locale?: string;
  timeZone?: string;
  narrow?: boolean;
  defaultAccount?: string;
  stagger?: ClaudeStaggerSettings;
  next?: ClaudeNext | null;
  getFocusedSessionId?: () => string | null;
  switchAccount?: SwitchFn;
  setDefaultAccount?: SetDefaultFn;
  setStaggerEnabled?: SetStaggerFn;
  fetchActivity?: (signal: AbortSignal) => Promise<ApiResult<ClaudeActivitySnapshot>>;
  createAccount?: (body: { id: string; label: string }) => Promise<ApiResult<ClaudeAccount>>;
  onAdded?: () => void;
  onSwitched?: () => void;
  onDefaultChanged?: (settings: ClaudeAccountSettings) => void;
  onStaggerChanged?: (settings: ClaudeAccountSettings) => void;
}

function resolveBarProps({
  defaultAccount = "",
  createAccount = createClaudeAccount,
  switchAccount = defaultSwitch,
  setDefaultAccount = defaultSetDefault,
  setStaggerEnabled = defaultSetStagger,
  fetchActivity = fetchClaudeActivity,
}: UsageBarProps) {
  return {
    defaultAccount,
    createAccount,
    switchAccount,
    setDefaultAccount,
    setStaggerEnabled,
    fetchActivity,
  };
}

function usageTime(now: number, locale: string | undefined, timeZone: string | undefined): TimeFormatOptions {
  const time: TimeFormatOptions = { now };
  if (locale !== undefined) time.locale = locale;
  if (timeZone !== undefined) time.timeZone = timeZone;
  return time;
}

function isSingleAccount(
  accounts: readonly ClaudeUsageAccount[] | null,
  entries: readonly UsageBarEntry[],
): boolean {
  return (
    accounts !== null &&
    entries.length > 0 &&
    !entries.some((entry) => entry.id !== CLAUDE_DEFAULT_ACCOUNT_ID)
  );
}

function registerChip(
  chipRefs: { current: Map<string, HTMLButtonElement> },
  key: string,
  node: HTMLButtonElement | null,
): void {
  if (node === null) chipRefs.current.delete(key);
  else chipRefs.current.set(key, node);
}

interface BarOverlays {
  open: boolean;
  hasDetails: boolean;
  adding: boolean;
  addBusy: boolean;
  addError: string | null;
  pending: PendingSwitch | null;
  entries: readonly UsageBarEntry[];
  time: TimeFormatOptions;
  now: number;
  panelNotice: Notice | null;
  busyDefault: boolean;
  stagger: ClaudeStaggerSettings | undefined;
  activity: ClaudeResource<ClaudeActivitySnapshot>;
  ops: BarOps;
  onClosePanel: () => void;
  onDismissPanelNotice: () => void;
  onCloseAdd: () => void;
}

function barOverlays(o: BarOverlays): ReactElement {
  const { ops } = o;
  const panel =
    o.open && o.hasDetails ? (
      <UsagePanel
        entries={o.entries}
        time={o.time}
        now={o.now}
        notice={o.panelNotice}
        busy={o.busyDefault}
        stagger={o.stagger}
        activity={o.activity}
        onToggleStagger={(enabled) => void toggleStaggerOp(ops, enabled)}
        onMakeDefault={(entry) => void makeDefaultOp(ops, entry)}
        onDismissNotice={o.onDismissPanelNotice}
        onClose={o.onClosePanel}
      />
    ) : null;

  const addDialog =
    o.adding
      ? addDialogNode(
          o.addBusy,
          o.addError,
          (id, label) => void addAccountOp(ops, id, label),
          o.onCloseAdd,
        )
      : null;

  const { pending } = o;
  const confirm =
    pending !== null ? (
      <SwitchConfirm
        entry={pending.entry}
        time={o.time}
        onConfirm={() => void confirmSwitchOp(ops, pending)}
        onCancel={() => cancelSwitchOp(ops, pending)}
      />
    ) : null;

  return (
    <>
      {portalNode(panel)}
      {portalNode(confirm)}
      {portalNode(addDialog)}
    </>
  );
}

export function ClaudeUsageBarView(props: UsageBarProps): ReactElement {
  const { accounts, loading, error, now, locale, timeZone, narrow: narrowOverride, stagger } = props;
  const resolved = resolveBarProps(props);
  const { defaultAccount, createAccount, switchAccount } = resolved;
  const { setDefaultAccount, setStaggerEnabled, fetchActivity } = resolved;
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState<PendingSwitch | null>(null);
  const [rowNotice, setRowNotice] = useState<Notice | null>(null);
  const [panelNotice, setPanelNotice] = useState<Notice | null>(null);
  const [busyDefault, setBusyDefault] = useState(false);
  const [adding, setAdding] = useState(false);
  const [addBusy, setAddBusy] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const chipRefs = useRef(new Map<string, HTMLButtonElement>());
  const measured = useNarrow(wrapRef);
  const narrow = narrowOverride ?? measured;

  const time = usageTime(now, locale, timeZone);
  const entries =
    accounts === null ? [] : markNextPick(buildUsageEntries(accounts, now, defaultAccount), props.next, time);

  const ops: BarOps = {
    setRowNotice,
    setPanelNotice,
    setPending,
    setBusyDefault,
    setAdding,
    setAddBusy,
    setAddError,
    chipRefs,
    getFocusedSessionId: props.getFocusedSessionId,
    switchAccount,
    setDefaultAccount,
    setStaggerEnabled,
    createAccount,
    onAdded: props.onAdded,
    onSwitched: props.onSwitched,
    onDefaultChanged: props.onDefaultChanged,
    onStaggerChanged: props.onStaggerChanged,
  };

  const close = (): void => {
    setOpen(false);
    triggerRef.current?.focus();
  };

  const singleAccount = isSingleAccount(accounts, entries);

  const hasDetails = detailsAvailable(entries.length, singleAccount);
  const activity = useClaudeActivity(hasDetails, fetchActivity, open);

  const body = barBody({
    accounts,
    entries,
    loading,
    error,
    singleAccount,
    open,
    time,
    narrow,
    triggerRef,
    onSwitch: (entry) => requestSwitchOp(ops, entry),
    register: (key, node) => registerChip(chipRefs, key, node),
    onToggleOpen: () => setOpen((v) => !v),
    onAdd: () => {
      setAddError(null);
      setAdding(true);
    },
  });

  return (
    <div
      ref={wrapRef}
      className={narrow ? "claude-usage-bar claude-usage-bar--narrow" : "claude-usage-bar"}
      role="region"
      aria-label="Claude account usage"
      data-state={entries.length > 0 ? "ready" : "empty"}
      data-narrow={narrow ? "true" : "false"}
    >
      {body}
      {rowNotice !== null && (
        <NoticeText
          notice={rowNotice}
          onDismiss={() => setRowNotice(null)}
          className="claude-usage-message"
        />
      )}
      {barOverlays({
        open,
        hasDetails,
        adding,
        addBusy,
        addError,
        pending,
        entries,
        time,
        now,
        panelNotice,
        busyDefault,
        stagger,
        activity,
        ops,
        onClosePanel: close,
        onDismissPanelNotice: () => setPanelNotice(null),
        onCloseAdd: () => setAdding(false),
      })}
    </div>
  );
}

export function ClaudeUsageBar({
  getFocusedSessionId,
}: {
  getFocusedSessionId?: () => string | null;
}): ReactElement {
  const usage = useClaudeUsage(true);
  const settings = useClaudeSettings(true);
  const now = useNow(CLOCK_TICK_MS);
  const [override, setOverride] = useState<string | null>(null);
  const loaded = settings.data;
  useEffect(() => {
    setOverride(null);
  }, [loaded]);
  const defaultAccount = override ?? loaded?.defaultAccount ?? "";
  const [staggerOverride, setStaggerOverride] = useState<ClaudeStaggerSettings | null>(null);
  useEffect(() => {
    setStaggerOverride(null);
  }, [loaded]);
  const stagger = staggerOverride ?? loaded?.stagger;
  return (
    <ClaudeUsageBarView
      accounts={usage.data}
      next={usage.next}
      loading={usage.loading}
      error={usage.error}
      now={now}
      defaultAccount={defaultAccount}
      onAdded={() => {
        usage.refresh();
        settings.refresh();
      }}
      {...(stagger !== undefined ? { stagger } : {})}
      {...(getFocusedSessionId !== undefined ? { getFocusedSessionId } : {})}
      onSwitched={usage.refresh}
      onDefaultChanged={(next) => {
        setOverride(next.defaultAccount ?? "");
        settings.refresh();
      }}
      onStaggerChanged={(next) => {
        if (next.stagger !== undefined) setStaggerOverride(next.stagger);
        settings.refresh();
      }}
    />
  );
}
