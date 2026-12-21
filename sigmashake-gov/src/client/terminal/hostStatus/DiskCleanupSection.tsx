import {useState, type ReactElement} from 'react';
import {
  CLEANUP_SCHEDULE_TEXT,
  DISK_CLEANUP_PANEL_MAX_POLL_MS,
  DISK_CLEANUP_PANEL_POLL_MS,
  agoText,
  classFreedText,
  cleanupSuggested,
  cleanupUsable,
  freedText,
  realDiskCleanupApi,
  untilText,
  type DiskCleanupApi,
  type DiskCleanupRun,
  type DiskCleanupStatus,
} from './diskCleanup';
import {NA, formatCount, formatMs} from './format';
import {usePolledBackoff} from './usePolled';

export const UNSUPPORTED_HINT = 'Auto cleanup is not available on this system.';
export const SUGGEST_TEXT = 'Disk low. Turn on auto cleanup?';
export const CLEAN_NOW_CONFIRM_TEXT =
  'Run a cleanup check now? It removes only what the cleanup rules allow. ' +
  'The full pass runs only when one is due.';
export const CLEAN_NOW_OFF_HINT = 'Turn on auto cleanup to use Clean now.';
export const CLEAN_NOW_STARTED = 'Cleanup check started.';

export function lastPassLine(run: DiskCleanupRun, now: number): string {
  return (
    `Last pass: ${run.mode === '' ? NA : run.mode}, started ${agoText(run.at, now)}, ` +
    `took ${formatMs(run.durationMs)}, removed ${formatCount(run.removed)}, ` +
    `archived ${formatCount(run.archived)}, kept ${formatCount(run.kept)}, ` +
    `errors ${formatCount(run.errors)}.`
  );
}

export function classFreedLine(run: DiskCleanupRun): string {
  return `Freed by class: ${classFreedText(run.freedByClass)}.`;
}

export function worktreesLine(s: DiskCleanupStatus): string {
  return `Linked worktrees: ${formatCount(s.worktrees)}.`;
}

export function statusLine(s: DiskCleanupStatus, now: number): string {
  const last =
    s.lastRun === null
      ? 'Last run: none yet'
      : `Last run: ${agoText(s.lastRun.at, now)}, freed ${freedText(s.lastRun.freedBytes)}` +
        `, ${formatCount(s.lastRun.removed)} removed` +
        (s.lastRun.errors !== null && s.lastRun.errors > 0
          ? `, ${s.lastRun.errors} errors`
          : '');
  if (s.running) return `${last}. Running now.`;
  if (!s.enabled) return `${last}. Next run: ${NA} (auto cleanup is off).`;
  return `${last}. Next run: ${untilText(s.nextRunAt, now)}.`;
}

function blockedHint(s: DiskCleanupStatus): string | null {
  if (!s.supported) return UNSUPPORTED_HINT;
  return null;
}

export interface CleanNowControl {
  confirming: boolean;
  busy: boolean;
  notice: string | null;
  error: string | null;
  onAsk: () => void;
  onConfirm: () => void;
  onCancel: () => void;
}

export interface DiskCleanupViewProps {
  status: DiskCleanupStatus | null | undefined;
  now: number;
  busy: boolean;
  error: string | null;
  onToggle: (enabled: boolean) => void;
  cleanNow?: CleanNowControl;
}

function CleanNowView({
  status,
  busy,
  control,
}: {
  status: DiskCleanupStatus;
  busy: boolean;
  control: CleanNowControl;
}): ReactElement {
  const working = control.busy || status.running;
  return (
    <div className="hs-clean-now" data-testid="disk-clean-now">
      {control.confirming ? (
        <>
          <p className="hs-note">{CLEAN_NOW_CONFIRM_TEXT}</p>
          <button
            type="button"
            className="hs-action"
            disabled={control.busy}
            onClick={control.onConfirm}
          >
            Confirm
          </button>{' '}
          <button
            type="button"
            className="hs-action"
            disabled={control.busy}
            onClick={control.onCancel}
          >
            Cancel
          </button>
        </>
      ) : (
        <button
          type="button"
          className="hs-action"
          aria-busy={working}
          disabled={!status.enabled || working || busy}
          onClick={control.onAsk}
        >
          {working ? 'Cleaning...' : 'Clean now'}
        </button>
      )}
      {status.enabled ? null : <p className="hs-note">{CLEAN_NOW_OFF_HINT}</p>}
      {control.notice === null ? null : (
        <p className="hs-note" role="status">
          {control.notice}
        </p>
      )}
      {control.error === null ? null : (
        <p className="hs-error" role="alert">
          Could not start the cleanup: {control.error}.
        </p>
      )}
    </div>
  );
}

export function DiskCleanupView({
  status,
  now,
  busy,
  error,
  onToggle,
  cleanNow,
}: DiskCleanupViewProps): ReactElement {
  if (status === undefined) {
    return <p className="hs-note">Auto cleanup: loading</p>;
  }
  if (status === null) {
    return <p className="hs-note">Auto cleanup status is not available.</p>;
  }
  const usable = cleanupUsable(status);
  const hint = blockedHint(status);
  return (
    <section className="hs-cleanup" aria-label="Auto cleanup">
      {cleanupSuggested(status) ? (
        <p className="hs-suggest" data-testid="disk-cleanup-suggest">
          {SUGGEST_TEXT}{' '}
          <button
            type="button"
            className="hs-action"
            disabled={busy}
            onClick={() => onToggle(true)}
          >
            Turn on
          </button>
        </p>
      ) : null}
      <button
        type="button"
        role="switch"
        className="hs-switch"
        aria-checked={status.enabled}
        aria-describedby="hs-cleanup-status"
        disabled={!usable || busy}
        onClick={() => onToggle(!status.enabled)}
      >
        <span className="hs-switch-track" aria-hidden="true" />
        <span>Auto cleanup</span>
      </button>
      <p className="hs-note" data-testid="disk-cleanup-schedule">
        {CLEANUP_SCHEDULE_TEXT}
      </p>
      {hint === null ? null : <p className="hs-note">{hint}</p>}
      <p id="hs-cleanup-status" className="hs-note">
        {statusLine(status, now)}
      </p>
      {usable ? (
        <div data-testid="disk-cleanup-details">
          {status.lastRun === null ? null : (
            <>
              <p className="hs-note">{lastPassLine(status.lastRun, now)}</p>
              <p className="hs-note">{classFreedLine(status.lastRun)}</p>
            </>
          )}
          <p className="hs-note">{worktreesLine(status)}</p>
        </div>
      ) : null}
      {usable && cleanNow !== undefined ? (
        <CleanNowView status={status} busy={busy} control={cleanNow} />
      ) : null}
      {error === null ? null : (
        <p className="hs-error" role="alert">
          Could not change auto cleanup: {error}.
        </p>
      )}
    </section>
  );
}

const readFailed = (v: DiskCleanupStatus | null): boolean => v === null;

export function DiskCleanupSection({
  api = realDiskCleanupApi,
  pollMs = DISK_CLEANUP_PANEL_POLL_MS,
  now = Date.now,
}: {
  api?: DiskCleanupApi;
  pollMs?: number;
  now?: () => number;
}): ReactElement {
  const polled = usePolledBackoff(
    api.fetch,
    pollMs,
    Math.max(pollMs, DISK_CLEANUP_PANEL_MAX_POLL_MS),
    readFailed,
  );
  const [fresh, setFresh] = useState<{
    base: DiskCleanupStatus | null | undefined;
    status: DiskCleanupStatus;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [cleanBusy, setCleanBusy] = useState(false);
  const [cleanNotice, setCleanNotice] = useState<string | null>(null);
  const [cleanError, setCleanError] = useState<string | null>(null);
  const status = fresh !== null && fresh.base === polled ? fresh.status : polled;

  const onAsk = (): void => {
    setCleanNotice(null);
    setCleanError(null);
    setConfirming(true);
  };

  const onConfirm = (): void => {
    setConfirming(false);
    setCleanBusy(true);
    void (async () => {
      const res = await api.cleanNow();
      if (res.ok) setCleanNotice(CLEAN_NOW_STARTED);
      else setCleanError(res.message);
      const read = await api.fetch();
      if (read !== null) setFresh({base: polled, status: read});
      setCleanBusy(false);
    })();
  };

  const onToggle = (enabled: boolean): void => {
    setBusy(true);
    setError(null);
    void (async () => {
      const put = await api.put(enabled);
      const read = put.ok ? ((await api.fetch()) ?? put.status) : null;
      if (put.ok && read !== null) setFresh({base: polled, status: read});
      if (!put.ok) setError(put.message);
      setBusy(false);
    })();
  };

  return (
    <DiskCleanupView
      status={status}
      now={now()}
      busy={busy}
      error={error}
      onToggle={onToggle}
      cleanNow={{
        confirming,
        busy: cleanBusy,
        notice: cleanNotice,
        error: cleanError,
        onAsk,
        onConfirm,
        onCancel: () => setConfirming(false),
      }}
    />
  );
}
