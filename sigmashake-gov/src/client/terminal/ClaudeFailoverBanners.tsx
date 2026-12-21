import { createContext, useEffect, useRef, useState } from "react";
import { caBanner, caError, caSmallBtn } from "./claudeAccountsStyles";
import { useAttnClass, AttentionCountdown } from "./AttentionCountdown";
import { continueOnApiConfirmText, continueOnApiLabel, type ContinueOnApiOffer } from "./continueOnApi";
import { refreshInference } from "./useInference";
import {
  cancelSessionClaudeFailover,
  claudeErrorMessage,
  forceSessionClaudeFailoverNow,
  isWaitEnded,
} from "./claudeAccountsClient";
import { autoWaitView, type AutoWait, type AutoWaitView } from "./claudeAccountsModel";

export const ClaudeAccountChipContext = createContext<(sessionId: string) => string | null>(
  () => null,
);

function nameFor(windowName: string | undefined, withName: string, fallback: string): string {
  return windowName === undefined ? fallback : `${withName} ${windowName}`;
}

function ShowWindowButton({
  onFocusWindow,
  windowName,
}: {
  onFocusWindow: () => void;
  windowName?: string | undefined;
}) {
  return (
    <button
      type="button"
      onClick={onFocusWindow}
      className={caSmallBtn}
      aria-label={nameFor(windowName, "Show", "Show window of this notice")}
    >
      Show window
    </button>
  );
}

export function ClaudeSwitchedBanner({
  text,
  kind = "waiting",
  onDismiss,
  onExpire,
  onCancel,
  onFocusWindow,
  windowName,
  autoWait,
}: {
  text: string;
  kind?: "waiting" | "switching" | "failed" | "usage-back";
  onDismiss: () => void;
  onExpire?: () => void;
  onCancel?: () => void;
  onFocusWindow?: () => void;
  windowName?: string;
  autoWait?: AutoWait | undefined;
}) {
  const ring = useAttnClass();
  return (
    <div
      role="status"
      aria-live="polite"
      data-claude-banner={kind}
      onKeyDown={(e) => {
        if (e.key === "Escape") onDismiss();
      }}
      className={`${caBanner} ${ring}`}
    >
      {autoWait === undefined ? (
        <span className="term-ca-row--fill">{text}</span>
      ) : (
        <WaitCountdownParts autoWait={autoWait} text={text} windowName={windowName} />
      )}
      {onFocusWindow !== undefined && (
        <ShowWindowButton onFocusWindow={onFocusWindow} windowName={windowName} />
      )}
      {onCancel !== undefined && (
        <button
          type="button"
          onClick={onCancel}
          className={caSmallBtn}
          aria-label={nameFor(windowName, "Cancel the account switch of", "Cancel the account switch")}
        >
          Cancel
        </button>
      )}
      <button
        type="button"
        onClick={onDismiss}
        className={caSmallBtn}
        aria-label={nameFor(windowName, "Dismiss notice of", "Dismiss account switch notice")}
      >
        Dismiss
      </button>
      {onExpire !== undefined && onCancel === undefined && autoWait === undefined && (
        <AttentionCountdown onExpire={onExpire} />
      )}
    </div>
  );
}

const NEW_COUNTDOWN_GAP_MS = 3_000;

function isNewCountdown(first: number | null, deadline: number | null): boolean {
  if (deadline === first) return false;
  if (deadline === null || first === null) return true;
  return Math.abs(deadline - first) > NEW_COUNTDOWN_GAP_MS;
}

function nowLabelOf(autoWait: AutoWait): string {
  return autoWait.kind === "countdown" && autoWait.action === "recheck" ? "Check now" : "Switch now";
}

type WaitOutcome = { kind: "ended" } | { kind: "cancelled" } | { kind: "error"; text: string };

function waitOutcome(
  action: "now" | "cancel",
  result: Awaited<ReturnType<typeof forceSessionClaudeFailoverNow>>,
): WaitOutcome {
  if (result.kind === "success") return action === "cancel" ? { kind: "cancelled" } : { kind: "ended" };
  if (isWaitEnded(result)) return { kind: "ended" };
  return { kind: "error", text: claudeErrorMessage(result) };
}

function callWait(
  action: "now" | "cancel",
  sessionId: string,
): Promise<Awaited<ReturnType<typeof forceSessionClaudeFailoverNow>>> {
  return action === "now" ? forceSessionClaudeFailoverNow(sessionId) : cancelSessionClaudeFailover(sessionId);
}

function useCountdownClock(counting: boolean, setNow: (ms: number) => void): void {
  useEffect(() => {
    if (!counting) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [counting, setNow]);
}

function useAutoWaitState(autoWait: AutoWait) {
  const [now, setNow] = useState(() => Date.now());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [ended, setEnded] = useState(false);
  const [cancelled, setCancelled] = useState(false);
  const inFlight = useRef(false);

  const deadline = autoWait.kind === "countdown" ? autoWait.deadlineMs : null;
  const [firstDeadline, setFirstDeadline] = useState(deadline);
  if (isNewCountdown(firstDeadline, deadline)) {
    setFirstDeadline(deadline);
    setError(null);
    setEnded(false);
    setCancelled(false);
  }

  const shown: AutoWait = cancelled ? { kind: "cancelled", sessionId: autoWait.sessionId } : autoWait;
  const view = autoWaitView(shown, now, ended);
  useCountdownClock(view.counting, setNow);

  const run = async (action: "now" | "cancel"): Promise<void> => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      const outcome = waitOutcome(action, await callWait(action, autoWait.sessionId));
      if (outcome.kind === "error") setError(outcome.text);
      else if (outcome.kind === "cancelled") setCancelled(true);
      else setEnded(true);
    } catch {
      setError(claudeErrorMessage({ kind: "transport", data: null, status: null, reason: "unknown" }));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };

  return { shown, view, busy, error, run };
}

function AutoWaitLine({ view, shown, text }: { view: AutoWaitView; shown: AutoWait; text: string }) {
  return (
    <span className="term-ca-row--fill">
      <span>
        {view.head}
        {view.seconds !== null && <span aria-hidden="true">{view.seconds}</span>}
        {view.tail}
      </span>
      {shown.kind === "countdown" && (
        <>
          <br />
          {text}
        </>
      )}
    </span>
  );
}

function AutoWaitButtons({
  nowLabel,
  busy,
  windowName,
  onNow,
  onCancel,
}: {
  nowLabel: string;
  busy: boolean;
  windowName?: string | undefined;
  onNow: () => void;
  onCancel: () => void;
}) {
  return (
    <>
      <button
        type="button"
        onClick={onNow}
        disabled={busy}
        className={caSmallBtn}
        aria-label={nameFor(windowName, `${nowLabel} for`, nowLabel)}
      >
        {nowLabel}
      </button>
      <button
        type="button"
        onClick={onCancel}
        disabled={busy}
        className={caSmallBtn}
        aria-label={nameFor(windowName, "Cancel the automatic switch of", "Cancel the automatic switch")}
      >
        Cancel
      </button>
    </>
  );
}

function AutoWaitParts({
  autoWait,
  text,
  windowName,
}: {
  autoWait: AutoWait;
  text: string;
  windowName?: string | undefined;
}) {
  const { shown, view, busy, error, run } = useAutoWaitState(autoWait);
  return (
    <>
      <AutoWaitLine view={view} shown={shown} text={text} />
      {view.actions && (
        <AutoWaitButtons
          nowLabel={nowLabelOf(autoWait)}
          busy={busy}
          windowName={windowName}
          onNow={() => void run("now")}
          onCancel={() => void run("cancel")}
        />
      )}
      {error !== null && <div className={`${caError} term-ca-error--wide`}>{error}</div>}
    </>
  );
}

function HeldWaitParts({ autoWait, text }: { autoWait: AutoWait; text: string }) {
  const [now, setNow] = useState(() => Date.now());
  const view = autoWaitView(autoWait, now);
  useCountdownClock(view.counting, setNow);
  return <AutoWaitLine view={view} shown={autoWait} text={text} />;
}

function WaitCountdownParts({
  autoWait,
  text,
  windowName,
}: {
  autoWait: AutoWait;
  text: string;
  windowName?: string | undefined;
}) {
  if (autoWait.kind === "countdown" && autoWait.held === true) return <HeldWaitParts autoWait={autoWait} text={text} />;
  return <AutoWaitParts autoWait={autoWait} text={text} windowName={windowName} />;
}

function ApiContinueParts({
  offer,
  busy,
  confirming,
  setConfirming,
  onConfirm,
  windowName,
}: {
  offer: ContinueOnApiOffer;
  busy: boolean;
  confirming: boolean;
  setConfirming: (on: boolean) => void;
  onConfirm: () => void | Promise<boolean>;
  windowName?: string | undefined;
}) {
  const label = continueOnApiLabel(offer.backend);
  if (!confirming) {
    return (
      <button
        type="button"
        data-testid="exhausted-continue-api"
        onClick={() => {
          refreshInference();
          setConfirming(true);
        }}
        disabled={busy}
        className={caSmallBtn}
        aria-label={nameFor(windowName, `${label} for`, label)}
      >
        {busy ? "Switching…" : label}
      </button>
    );
  }
  return (
    <>
      <span className="term-ca-row--fill" data-testid="exhausted-continue-api-confirm">
        {continueOnApiConfirmText(offer)}
      </span>
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          void Promise.resolve(onConfirm()).then((again) => {
            if (again !== true) return;
            refreshInference();
            setConfirming(true);
          });
        }}
        disabled={busy}
        className={caSmallBtn}
      >
        Continue
      </button>
      <button type="button" onClick={() => setConfirming(false)} className={caSmallBtn}>
        Cancel
      </button>
    </>
  );
}

export function ClaudeExhaustedBanner({
  text,
  candidateLabel,
  busy,
  error,
  onContinue,
  onDismiss,
  onExpire,
  onFocusWindow,
  windowName,
  apiOffer,
  onContinueOnApi,
}: {
  text: string;
  candidateLabel: string | null;
  busy: boolean;
  error: string | null;
  onContinue: () => void;
  onDismiss: () => void;
  onExpire?: () => void;
  onFocusWindow?: () => void;
  windowName?: string;
  apiOffer?: ContinueOnApiOffer | undefined;
  onContinueOnApi?: (() => void | Promise<boolean>) | undefined;
}) {
  const ring = useAttnClass();
  const [confirmingApi, setConfirmingApi] = useState(false);
  return (
    <div
      role="status"
      aria-live="polite"
      data-claude-banner="exhausted"
      onKeyDown={(e) => {
        if (e.key === "Escape") onDismiss();
      }}
      className={`${caBanner} ${ring}`}
    >
      <span className="term-ca-row--fill">{text}</span>
      {onFocusWindow !== undefined && (
        <ShowWindowButton onFocusWindow={onFocusWindow} windowName={windowName} />
      )}
      {candidateLabel !== null && (
        <button
          type="button"
          onClick={onContinue}
          disabled={busy}
          className={caSmallBtn}
          {...(windowName !== undefined && !busy
            ? { "aria-label": `Continue with ${candidateLabel} for ${windowName}` }
            : {})}
        >
          {busy ? "Switching…" : `Continue with ${candidateLabel}`}
        </button>
      )}
      {apiOffer !== undefined && onContinueOnApi !== undefined && (
        <ApiContinueParts
          offer={apiOffer}
          busy={busy}
          confirming={confirmingApi}
          setConfirming={setConfirmingApi}
          onConfirm={onContinueOnApi}
          windowName={windowName}
        />
      )}
      <button
        type="button"
        onClick={onDismiss}
        className={caSmallBtn}
        aria-label={nameFor(windowName, "Dismiss notice of", "Dismiss out-of-usage notice")}
      >
        Dismiss
      </button>
      {error !== null && <div className={`${caError} term-ca-error--wide`}>{error}</div>}
      {onExpire !== undefined && (
        <AttentionCountdown onExpire={onExpire} paused={busy || error !== null || confirmingApi} />
      )}
    </div>
  );
}

export function ClaudeMoreNoticesBanner({
  count,
  noticeKeys,
}: {
  count: number;
  noticeKeys?: readonly string[];
}) {
  if (count <= 0) return null;
  return <MoreNoticesView count={count} setId={noticeSetId(count, noticeKeys)} />;
}

export function noticeSetId(count: number, noticeKeys: readonly string[] | undefined): string {
  return noticeKeys === undefined ? `#${count}` : [...noticeKeys].sort().join("\n");
}

function MoreNoticesView({ count, setId }: { count: number; setId: string }) {
  const [hiddenFor, setHiddenFor] = useState<string | null>(null);
  const ring = useAttnClass();
  if (hiddenFor !== null && hiddenFor !== setId) setHiddenFor(null);
  if (hiddenFor === setId) return null;
  return (
    <div role="status" data-claude-banner="more" className={`${caBanner} ${ring}`}>
      <span className="term-ca-row--fill">
        {`+${count} more ${count === 1 ? "window has" : "windows have"} an account notice. See the notice on its row in the window list.`}
      </span>
      <AttentionCountdown key={setId} onExpire={() => setHiddenFor(setId)} />
    </div>
  );
}
