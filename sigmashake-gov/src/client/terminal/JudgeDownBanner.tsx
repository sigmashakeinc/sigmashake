import { useState, useSyncExternalStore } from "react";
import { useAttnClass } from "./AttentionCountdown";
import { getAcceptStore } from "./autoAccept";
import { caBanner, caSmallBtn } from "./claudeAccountsStyles";

export function judgeDownShown(since: string | null, dismissedFor: string | null): boolean {
  return since !== null && since !== dismissedFor;
}

const LAST_ERROR_MAX = 200;

export function judgeDownText(since: string, lastError: string | null): string {
  const when = new Date(since);
  const localTime = Number.isNaN(when.getTime()) ? since : when.toLocaleString();
  const error = lastError === null ? "no error text" : capText(lastError, LAST_ERROR_MAX);
  return `Auto-approve judge is down since ${localTime}: ${error}`;
}

function capText(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

export function JudgeDownNotice({
  since,
  lastError,
  onDismiss,
}: {
  since: string;
  lastError: string | null;
  onDismiss: () => void;
}) {
  const ring = useAttnClass();
  return (
    <div
      role="status"
      aria-live="polite"
      data-judge-banner="down"
      onKeyDown={(e) => {
        if (e.key === "Escape") onDismiss();
      }}
      className={`${caBanner} ${ring}`}
    >
      <span className="term-ca-row--fill">{judgeDownText(since, lastError)}</span>
      <button
        type="button"
        onClick={onDismiss}
        className={caSmallBtn}
        aria-label="Dismiss notice that the auto-approve judge is down"
      >
        Dismiss
      </button>
    </div>
  );
}

export function JudgeDownBanner() {
  const store = getAcceptStore();
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  const [dismissedFor, setDismissedFor] = useState<string | null>(null);
  const since = snapshot.status?.judgeDownSince ?? null;
  if (since === null || !judgeDownShown(since, dismissedFor)) return null;
  return (
    <JudgeDownNotice
      since={since}
      lastError={snapshot.status?.judgeLastError ?? null}
      onDismiss={() => setDismissedFor(since)}
    />
  );
}
