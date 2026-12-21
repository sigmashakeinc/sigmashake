import { bannerCopy } from "./restoreBanner";
import { Glyph } from "./chrome/Glyph";
import { useAttnClass, AttentionCountdown } from "./AttentionCountdown";

export interface InterruptedSessionsBannerProps {
  dormantCount: number;
  busy: boolean;
  failedIds: string[] | null;
  restoreAllError: string | null;
  autoRestore: boolean | null;
  autoRestoreError: string | null;
  onRestoreAll: () => void;
  onDismiss: () => void;
  onExpire?: () => void;
  onToggleAutoRestore: (next: boolean) => void;
}

function countdownHeld(
  busy: boolean,
  failedIds: string[] | null,
  restoreAllError: string | null,
  autoRestoreError: string | null,
): boolean {
  return busy || Boolean(restoreAllError) || Boolean(autoRestoreError) || (failedIds?.length ?? 0) > 0;
}

interface RestoreBannerNotesProps {
  failedIds: string[] | null;
  restoreAllError: string | null;
  autoRestoreError: string | null;
}

function RestoreBannerNotes({ failedIds, restoreAllError, autoRestoreError }: RestoreBannerNotesProps) {
  return (
    <>
      {failedIds && failedIds.length > 0 && (
        <div style={{ width: "100%", color: "var(--color-fg-3)", fontSize: 11 }}>
          Could not restore: {failedIds.join(", ")}
        </div>
      )}
      {restoreAllError && (
        <div style={{ width: "100%", color: "var(--ds-text-primary)", borderLeft: "2px solid var(--color-error)", paddingLeft: 6, fontSize: 11 }}>
          {restoreAllError}
        </div>
      )}
      {autoRestoreError && (
        <div style={{ width: "100%", color: "var(--color-fg-3)", fontSize: 11 }}>
          {autoRestoreError}
        </div>
      )}
    </>
  );
}

export function InterruptedSessionsBanner({
  dormantCount,
  busy,
  failedIds,
  restoreAllError,
  autoRestore,
  autoRestoreError,
  onRestoreAll,
  onDismiss,
  onExpire,
  onToggleAutoRestore,
}: InterruptedSessionsBannerProps) {
  const ring = useAttnClass();
  const autoRestoreLabel = `Auto-restore: ${autoRestore === true ? "on" : "off"}`;
  const copy = bannerCopy(dormantCount);
  return (
    <div
      role="status"
      aria-live="polite"
      data-restore-banner=""
      className={ring}
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "center",
        columnGap: 10,
        rowGap: 4,
        padding: "6px 14px",
        fontSize: "var(--ss-fs-sm)",
        fontFamily: "var(--ss-font-ui)",
        color: "var(--color-fg-1)",
        background: "var(--color-surface-1)",
        borderBottom: "1px solid var(--color-border)",
      }}
    >
      <span
        style={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}
        title={copy}
      >
        {copy}
      </span>
      <button
        type="button"
        onClick={onRestoreAll}
        disabled={busy}
        className="ss-btn ss-btn--primary ss-btn--sm"
      >
        {busy ? "Restoring…" : "Restore all"}
      </button>
      <button
        type="button"
        className="ss-btn ss-btn--link"
        aria-pressed={autoRestore === true}
        disabled={autoRestore === null}
        title="Start agent sessions again after a restart"
        onClick={() => onToggleAutoRestore(autoRestore !== true)}
      >
        {autoRestoreLabel}
      </button>
      <button
        type="button"
        className="ss-iconbtn"
        aria-label="Dismiss"
        title="Dismiss"
        onClick={onDismiss}
      >
        <Glyph name="close" size={16} />
      </button>
      <RestoreBannerNotes
        failedIds={failedIds}
        restoreAllError={restoreAllError}
        autoRestoreError={autoRestoreError}
      />
      {onExpire !== undefined && (
        <AttentionCountdown
          onExpire={onExpire}
          paused={countdownHeld(busy, failedIds, restoreAllError, autoRestoreError)}
        />
      )}
    </div>
  );
}
