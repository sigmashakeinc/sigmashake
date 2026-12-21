import { useState } from "react";
import { episodeKey, type WaitingEpisode } from "./needsInputToasts";
import { DecisionChip, type DecisionBySession } from "./chrome/DecisionChip";
import { useAttnClass, AttentionCountdown } from "./AttentionCountdown";

const REGION_LABEL = "Sessions waiting for input";

export function NeedsInputToastStack({
  shown,
  overflow,
  decisions,
  decisionNow,
  onActivate,
  onExpire,
  live = true,
}: {
  shown: readonly WaitingEpisode[];
  overflow: number;
  decisions?: DecisionBySession;
  decisionNow?: number;
  onActivate: (sessionId: string) => void;
  onExpire?: (sessionId: string) => void;
  live?: boolean;
}) {
  const ring = useAttnClass();
  if (shown.length === 0) return null;
  const region = live
    ? { role: "status", "aria-live": "polite" as const, "aria-label": REGION_LABEL }
    : {};
  return (
    <div {...region} data-needs-input-toasts="" className="term-needs-stack">
      {shown.map((t) => (
        <button
          key={`${t.sessionId}:${t.since}`}
          type="button"
          className={`ghostmux-popup term-needs-toast ${ring}`}
          data-needs-input-toast={t.sessionId}
          title={`Go to ${t.windowName}`}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => onActivate(t.sessionId)}
        >
          <span className="term-needs-name">{t.windowName} needs input</span>
          {t.line !== "" && <span className="term-needs-line">{t.line}</span>}
          {decisions?.[t.sessionId] && (
            <DecisionChip
              variant="toast"
              entry={decisions[t.sessionId]}
              {...(decisionNow !== undefined ? { now: decisionNow } : {})}
            />
          )}
          <AttentionCountdown onExpire={() => onExpire?.(t.sessionId)} />
        </button>
      ))}
      {overflow > 0 && <div className="term-needs-more">{`+${overflow} more`}</div>}
    </div>
  );
}

export interface PillCountdown {
  keys: readonly string[];
  epoch: number;
}

export function nextPillCountdown(prev: PillCountdown, keys: readonly string[]): PillCountdown {
  if (prev.keys.length === keys.length && prev.keys.every((k, i) => k === keys[i])) return prev;
  const fresh = keys.some((k) => !prev.keys.includes(k));
  return { keys, epoch: fresh ? prev.epoch + 1 : prev.epoch };
}

export function PillCountdownLine({
  keys,
  onExpire,
  paused = false,
}: {
  keys: readonly string[];
  onExpire: () => void;
  paused?: boolean;
}) {
  const [state, setState] = useState<PillCountdown>(() => ({ keys, epoch: 0 }));
  const next = nextPillCountdown(state, keys);
  if (next !== state) setState(next);
  return <AttentionCountdown key={next.epoch} onExpire={onExpire} paused={paused} />;
}

export function NeedsInputPill({
  shown,
  overflow,
  overflowKeys = [],
  onOpen,
  onExpire,
  paused = false,
}: {
  shown: readonly WaitingEpisode[];
  overflow: number;
  overflowKeys?: readonly string[];
  onOpen: () => void;
  paused?: boolean;
  onExpire?: (sessionIds: readonly string[]) => void;
}) {
  const ring = useAttnClass();
  const first = shown[0];
  if (first === undefined) return null;
  const count = shown.length + overflow;
  const pillText = `${count} ${count === 1 ? "session needs" : "sessions need"} input. Show the session list.`;
  return (
    <div
      role="status"
      aria-live="polite"
      aria-label={REGION_LABEL}
      data-needs-input-pill=""
      className="term-needs-pill-region"
    >
      <button
        type="button"
        className={`term-needs-pill ${ring}`}
        title={pillText}
        aria-label={pillText}
        onMouseDown={(e) => e.preventDefault()}
        onClick={onOpen}
      >
        <span className="term-needs-pill-count">
          <span className="term-needs-pill-n">{count}</span>
          <span className="term-needs-pill-label"> need input</span>
        </span>
        <span className="term-needs-pill-name">{first.windowName}</span>
        <PillCountdownLine
          keys={[...shown.map(episodeKey), ...overflowKeys]}
          onExpire={() => onExpire?.(shown.map((t) => t.sessionId))}
          paused={paused}
        />
      </button>
    </div>
  );
}
