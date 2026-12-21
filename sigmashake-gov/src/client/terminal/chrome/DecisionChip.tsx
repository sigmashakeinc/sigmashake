import {createContext, useEffect, useState, type ReactElement} from "react";
import {allLeaves} from "../paneTree";
import type {MuxState} from "../paneTree";
import {
  decisionLabel,
  formatCountdown,
  type DecisionEntry,
} from "../../lib/decisionSignals";
import "./decision.css";

export const ANSWERED_VISIBLE_MS = 5_000;

export type DecisionBySession = Readonly<Record<string, DecisionEntry>>;

export const DecisionBySessionContext = createContext<DecisionBySession>({});

export type DecisionVariant = "row" | "pane" | "toast";

export function decisionVisible(entry: DecisionEntry, now: number): boolean {
  if (entry.state === "manual") return false;
  if (entry.state === "answered") return now - entry.since < ANSWERED_VISIBLE_MS;
  return true;
}

export function decisionNeedsClock(entry: DecisionEntry | undefined): boolean {
  if (!entry) return false;
  return (
    entry.state === "answered" || (entry.state === "waiting" && entry.autoAt !== null)
  );
}

export function decisionText(entry: DecisionEntry, now: number): string | null {
  return decisionVisible(entry, now) ? decisionLabel(entry, now) : null;
}

export function decisionStableText(entry: DecisionEntry, now: number): string | null {
  if (!decisionVisible(entry, now)) return null;
  if (entry.state === "waiting" && entry.autoAt !== null) return "Auto-answer pending";
  return decisionLabel(entry, now);
}

function DecisionText({entry, now, text}: {entry: DecisionEntry; now: number; text: string}): ReactElement {
  const stable = decisionStableText(entry, now);
  if (stable === null || stable === text) return <span>{text}</span>;
  return (
    <>
      <span className="term-decision-sr">{stable}</span>
      <span aria-hidden="true">{text}</span>
    </>
  );
}

export function decisionRowText(entry: DecisionEntry, now: number): string | null {
  if (!decisionVisible(entry, now)) return null;
  switch (entry.state) {
    case "deciding":
      return "Deciding…";
    case "waiting":
      return entry.autoAt === null ? null : formatCountdown(entry.autoAt - now);
    case "answered":
      return "Answered";
    default:
      return null;
  }
}

const PRIORITY: Record<string, number> = {deciding: 4, waiting: 3, answered: 2, paused: 1};

export function pickWindowDecisions(
  mux: Pick<MuxState, "windows">,
  bySession: DecisionBySession,
  now: number,
): Record<string, DecisionEntry> {
  const out: Record<string, DecisionEntry> = {};
  for (const win of mux.windows) {
    let best: DecisionEntry | undefined;
    for (const leaf of allLeaves(win.root)) {
      const entry = bySession[leaf.sessionId];
      if (!entry || !decisionVisible(entry, now)) continue;
      if (!best || (PRIORITY[entry.state] ?? 0) > (PRIORITY[best.state] ?? 0)) best = entry;
    }
    if (best) out[win.id] = best;
  }
  return out;
}

function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [active]);
  return now;
}

function rowIcon(state: DecisionEntry["state"]): ReactElement | null {
  if (state === "deciding") return <span className="term-decision-spin" aria-hidden="true" />;
  if (state === "waiting") return <ClockIcon />;
  return null;
}

function rowChip(entry: DecisionEntry, t: number, text: string): ReactElement {
  return (
    <span
      className="term-decision term-decision--row"
      data-decision-state={entry.state}
      title={decisionLabel(entry, t) ?? undefined}
    >
      {rowIcon(entry.state)}
      <span>{text}</span>
    </span>
  );
}

function paneChip(entry: DecisionEntry, t: number, text: string): ReactElement {
  return (
    <span
      className="term-decision term-decision--pane"
      data-decision-state={entry.state}
      role="status"
      aria-live="polite"
    >
      {entry.state === "deciding" && <span className="term-decision-spin" aria-hidden="true" />}
      <DecisionText entry={entry} now={t} text={text} />
    </span>
  );
}

function toastChip(entry: DecisionEntry, t: number, text: string): ReactElement {
  return (
    <span className="term-decision term-decision--toast" data-decision-state={entry.state}>
      <DecisionText entry={entry} now={t} text={text} />
    </span>
  );
}

export function DecisionChip({
  variant,
  entry,
  now,
}: {
  variant: DecisionVariant;
  entry: DecisionEntry | undefined;
  now?: number;
}): ReactElement | null {
  const clock = useNow(now === undefined && decisionNeedsClock(entry));
  if (!entry) return null;
  const t = now ?? clock;
  const text = variant === "row" ? decisionRowText(entry, t) : decisionText(entry, t);
  if (text === null) return null;

  if (variant === "row") return rowChip(entry, t, text);
  if (variant === "pane") return paneChip(entry, t, text);
  return toastChip(entry, t, text);
}

function ClockIcon(): ReactElement {
  return (
    <svg
      className="term-decision-clock"
      width="12"
      height="12"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      aria-hidden="true"
      focusable="false"
    >
      <circle cx="8" cy="8" r="6" />
      <path d="M8 4.5V8l2.5 1.5" strokeLinecap="round" />
    </svg>
  );
}
