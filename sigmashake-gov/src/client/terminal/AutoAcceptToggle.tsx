import { useSyncExternalStore, type CSSProperties, type ReactElement } from "react";
import {
  disabledReason,
  getAcceptStore,
  judgeWarning,
  toggleTitle,
  type AcceptOutcome,
  type AcceptSnapshot,
  type AcceptStatus,
} from "./autoAccept";

export function useAcceptSnapshot(): AcceptSnapshot {
  const store = getAcceptStore();
  return useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
}

const REASON_ID = "auto-accept-reason";

const toggleStyle: CSSProperties = {
  fontWeight: 600,
  letterSpacing: "0.04em",
};

const badgeStyle: CSSProperties = {
  fontSize: 10,
  lineHeight: "14px",
  padding: "0 5px",
  borderRadius: 999,
  border: "1px solid currentColor",
};

const warnStyle: CSSProperties = {
  fontSize: 11,
  fontWeight: 700,
  color: "var(--color-warning)",
};

export const UNSUPPORTED_REASON = "not supported on this OS";

export function visibleReason(status: AcceptStatus | null, error: string | null = null): string | null {
  const reason = disabledReason(status);
  if (reason === null) return null;
  if (status === null) return error === null ? null : reason;
  return !status.supported ? UNSUPPORTED_REASON : reason;
}

const reasonStyle: CSSProperties = {
  fontSize: 11,
  fontWeight: 400,
  letterSpacing: 0,
};

export interface AutoAcceptToggleViewProps {
  status: AcceptStatus | null;
  error: string | null;
  busy: boolean;
  onToggle: (enabled: boolean) => unknown;
}

export function AutoAcceptToggleView({
  status,
  error,
  busy,
  onToggle,
}: AutoAcceptToggleViewProps): ReactElement {
  const pressed = status?.enabled === true;
  const blocked = disabledReason(status) !== null;
  const reason = visibleReason(status, error);
  const warning = judgeWarning(status);
  const title = error === null ? toggleTitle(status) : `${toggleTitle(status)}\nError: ${error}`;
  return (
    <button
      type="button"
      className="ss-channel term-auto-accept"
      style={toggleStyle}
      aria-pressed={pressed}
      disabled={blocked || busy}
      aria-disabled={blocked ? true : undefined}
      aria-describedby={reason === null ? undefined : REASON_ID}
      title={title}
      data-testid="auto-accept-toggle"
      data-warning={warning === null ? undefined : "judge"}
      onClick={() => onToggle(!pressed)}
    >
      <span className="ss-channel-glyph" aria-hidden="true">{pressed ? "✓" : "○"}</span>
      <span className="ss-channel-name"><span>AUTO-ACCEPT</span></span>
      {reasonNode(reason)}
      {badgeNode(status)}
      {warningNode(warning)}
    </button>
  );
}

function reasonNode(reason: string | null): ReactElement | false {
  return (
    reason !== null && (
      <span id={REASON_ID} className="term-accept-reason" style={reasonStyle}>
        {reason}
      </span>
    )
  );
}

function badgeNode(status: AcceptStatus | null): ReactElement | false {
  return (
    status !== null &&
    status.accepted > 0 && (
      <span style={badgeStyle} aria-label={`${status.accepted} accepted`}>
        {status.accepted}
      </span>
    )
  );
}

function warningNode(warning: string | null): ReactElement | false {
  return (
    warning !== null && (
      <span style={warnStyle} role="img" aria-label={warning}>
        !
      </span>
    )
  );
}

export function toggleGlobal(enabled: boolean): Promise<AcceptOutcome> {
  return getAcceptStore().setEnabled(enabled);
}

export function AutoAcceptToggle(): ReactElement {
  const { status, error, busy } = useAcceptSnapshot();
  return <AutoAcceptToggleView status={status} error={error} busy={busy} onToggle={toggleGlobal} />;
}
