import {useEffect, useState} from 'react';

import {useSsgUpdate} from '../hooks/useSsgUpdate';
import {after} from '../lib/timers';
import {roleLimit, useRoleDisabled} from '../lib/whoami';
import {Alert} from './ui/alert';
import {Button, IconButton} from './ui/button';

const DISMISS_LS_KEY = 'ssg:ssg-update:dismissed-version';

function readDismissedVersion(): string {
  if (typeof window === 'undefined') return '';
  try {
    return window.localStorage?.getItem(DISMISS_LS_KEY) ?? '';
  } catch {
    return '';
  }
}

function clearDismissedVersion(): void {
  try {
    window.localStorage?.removeItem(DISMISS_LS_KEY);
  } catch {
  }
}

function storeDismissedVersion(version: string): void {
  try {
    window.localStorage?.setItem(DISMISS_LS_KEY, version);
  } catch {
  }
}

function useArmedConfirm() {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    return after(4000, () => setArmed(false));
  }, [armed]);
  return [armed, setArmed] as const;
}

function phaseFlags(phase: string, staleAfterApply: boolean) {
  const inFlight = phase === 'running' || phase === 'restarting';
  const finished = phase === 'done';
  const errored = phase === 'error';
  const unsupported = phase === 'unsupported';
  const incomplete = phase === 'failed' || staleAfterApply;
  return {
    inFlight,
    finished,
    unsupported,
    incomplete,
    isErrorLike: errored || incomplete,
  };
}

function updateButtonLabel(inFlight: boolean, finished: boolean, armed: boolean): string {
  if (inFlight) return 'Updating…';
  if (finished) return 'Updated';
  return armed ? 'Yes, update & restart' : 'Update now';
}

function DismissIconButton({onClick}: {onClick: () => void}) {
  return (
    <IconButton
      size="sm"
      aria-label="Dismiss update banner"
      title="Dismiss this update notification"
      onClick={onClick}
    >
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        aria-hidden="true"
      >
        <line x1="6" y1="6" x2="18" y2="18" />
        <line x1="18" y1="6" x2="6" y2="18" />
      </svg>
    </IconButton>
  );
}

interface BannerActionsProps {
  armed: boolean;
  inFlight: boolean;
  finished: boolean;
  incomplete: boolean;
  onUpdateClick: () => void;
  onDismiss: () => void;
}

export function BannerActions({
  armed,
  inFlight,
  finished,
  incomplete,
  onUpdateClick,
  onDismiss,
}: BannerActionsProps) {
  const locked = useRoleDisabled('exec', inFlight);
  return (
    <span className="flex items-center gap-2">
      {!finished && !incomplete && (
        <Button
          variant="primary"
          size="sm"
          data-armed={armed ? 'true' : 'false'}
          disabled={locked}
          onClick={onUpdateClick}
          aria-label="Update SSG now (restarts the daemon and reloads the dashboard)"
          title={roleLimit(
            'exec',
            'Download and apply the latest SSG, then restart the daemon and reload this dashboard',
          )}
        >
          {updateButtonLabel(inFlight, finished, armed)}
        </Button>
      )}
      {!inFlight && !finished && <DismissIconButton onClick={onDismiss} />}
    </span>
  );
}

function messageTitle(
  incomplete: boolean,
  incompleteMessage: string,
  latestVersion: string | null | undefined,
): string {
  if (incomplete) return incompleteMessage;
  return latestVersion
    ? `ssg v${latestVersion} is available`
    : 'ssg update available';
}

interface MessageProps {
  finished: boolean;
  incomplete: boolean;
  armed: boolean;
  incompleteMessage: string;
  latestVersion: string | null | undefined;
  runningVersion: string | null | undefined;
}

function BannerMessage({
  finished,
  incomplete,
  armed,
  incompleteMessage,
  latestVersion,
  runningVersion,
}: MessageProps) {
  if (finished) {
    return (
      <>
        SSG was updated to <strong>v{latestVersion}</strong> — reloading the
        dashboard…
      </>
    );
  }
  if (incomplete) {
    return (
      <>
        <strong>{incompleteMessage}</strong>{' '}
        <span>The last update attempt didn't change the version.</span>
      </>
    );
  }
  return (
    <>
      <strong>SSG v{latestVersion}</strong> is available
      {runningVersion ? ` — you're on v${runningVersion}` : ''}.{' '}
      {armed ? (
        <span>
          This restarts SSG and reloads the dashboard. Click again to
          confirm.
        </span>
      ) : (
        <span>Update now restarts SSG and reloads this dashboard.</span>
      )}
    </>
  );
}

function StatusLine({
  isErrorLike,
  incomplete,
  recoveryHint,
  statusLine,
  unsupported,
  howToUpdate,
}: {
  isErrorLike: boolean;
  incomplete: boolean;
  recoveryHint: string;
  statusLine: string | null | undefined;
  unsupported: boolean;
  howToUpdate: string | null | undefined;
}) {
  return (
    <span
      className={`mt-1 block text-xs ${
        isErrorLike
          ? 'text-[var(--ds-text-primary)] underline decoration-[var(--ds-color-danger)] decoration-2 underline-offset-2'
          : 'text-[var(--ds-text-secondary)]'
      }`}
    >
      {incomplete ? recoveryHint : statusLine}
      {!incomplete && unsupported && howToUpdate ? ` — ${howToUpdate}` : ''}
    </span>
  );
}

function useDismissedVersion(
  updateAvailable: boolean,
  latestVersion: string | null | undefined,
) {
  const [dismissedVersion, setDismissedVersion] = useState<string>(readDismissedVersion);

  useEffect(() => {
    if (!updateAvailable || !latestVersion) return;
    if (latestVersion === dismissedVersion) return;
    clearDismissedVersion();
  }, [updateAvailable, latestVersion, dismissedVersion]);

  return [dismissedVersion, setDismissedVersion] as const;
}

function isOfferHidden(
  updateAvailable: boolean,
  latestVersion: string | null | undefined,
  dismissedVersion: string,
): boolean {
  if (!updateAvailable || !latestVersion) return true;
  return latestVersion === dismissedVersion;
}

function dismissBanner(
  incomplete: boolean,
  dismissStale: () => void,
  latestVersion: string | null | undefined,
  setDismissedVersion: (v: string) => void,
): void {
  if (incomplete) dismissStale();
  if (latestVersion) {
    setDismissedVersion(latestVersion);
    storeDismissedVersion(latestVersion);
  }
}

interface ClickCtx {
  inFlight: boolean;
  finished: boolean;
  incomplete: boolean;
  armed: boolean;
  setArmed: (v: boolean) => void;
  applyNow: () => Promise<unknown> | unknown;
}

function clickUpdate(c: ClickCtx): void {
  if (c.inFlight || c.finished || c.incomplete) return;
  if (!c.armed) {
    c.setArmed(true);
    return;
  }
  c.setArmed(false);
  void c.applyNow();
}

export function SsgUpdateBanner() {
  const {
    updateAvailable,
    latestVersion,
    runningVersion,
    storeManaged,
    applyNow,
    applyState,
    staleAfterApply,
    dismissStale,
  } = useSsgUpdate();

  const [armed, setArmed] = useArmedConfirm();
  const [dismissedVersion, setDismissedVersion] = useDismissedVersion(
    updateAvailable,
    latestVersion,
  );

  if (storeManaged) return null;

  const phase = applyState.phase;
  const applyActive = phase !== 'idle' || staleAfterApply;
  if (!applyActive && isOfferHidden(updateAvailable, latestVersion, dismissedVersion)) {
    return null;
  }

  const { inFlight, finished, unsupported, incomplete, isErrorLike } =
    phaseFlags(phase, staleAfterApply);

  const dismiss = () =>
    dismissBanner(incomplete, dismissStale, latestVersion, setDismissedVersion);

  const onUpdateClick = () =>
    clickUpdate({ inFlight, finished, incomplete, armed, setArmed, applyNow });

  const incompleteMessage = runningVersion
    ? `Update didn't complete — still on v${runningVersion}.`
    : "Update didn't complete — the version didn't change.";

  return (
    <Alert
      role="status"
      aria-live="polite"
      tone={incomplete ? 'warn' : 'info'}
      action={
        <BannerActions
          armed={armed}
          inFlight={inFlight}
          finished={finished}
          incomplete={incomplete}
          onUpdateClick={onUpdateClick}
          onDismiss={dismiss}
        />
      }
    >
      <span title={messageTitle(incomplete, incompleteMessage, latestVersion)}>
        <BannerMessage
          finished={finished}
          incomplete={incomplete}
          armed={armed}
          incompleteMessage={incompleteMessage}
          latestVersion={latestVersion}
          runningVersion={runningVersion}
        />
        {(applyState.statusLine || incomplete) && (
          <StatusLine
            isErrorLike={isErrorLike}
            incomplete={incomplete}
            recoveryHint={
              applyState.recovery ||
              'Run `ssg update` in a terminal, or reinstall from https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh.'
            }
            statusLine={applyState.statusLine}
            unsupported={unsupported}
            howToUpdate={applyState.howToUpdate}
          />
        )}
      </span>
    </Alert>
  );
}
