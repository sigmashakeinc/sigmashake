import { usePendingAskNotify } from "../hooks/usePendingAskNotify";
import { Button } from "./ui/button";
import { Toggle } from "./ui/toggle";

function hasNotificationApi(): boolean {
  return typeof Notification !== "undefined";
}

export function PendingAskNotifyToggle() {
  const { enabled, permission, toggle } = usePendingAskNotify();

  if (!hasNotificationApi()) return null;

  const permissionDenied = permission === "denied";
  const needsPermission = permission === "default";
  const active = enabled && permission === "granted";

  if (needsPermission) {
    return (
      <div className="flex items-start gap-3 py-2">
        <Button
          type="button"
          variant="primary"
          size="sm"
          className="shrink-0"
          onClick={() => void toggle()}
          title="Enable browser notifications so you get a toast the instant a session is blocked waiting for your approval. Your browser will ask for permission."
        >
          Enable notifications
        </Button>
        <div className="flex flex-col gap-0.5 min-w-0">
          <span className="text-[13px] font-medium text-[var(--ds-text-primary)] leading-tight">
            Session approval notifications
          </span>
          <span className="text-[12px] text-[var(--ds-text-secondary)] leading-relaxed">
            On by default once enabled — you&apos;ll get a browser notification
            whenever a session is waiting for your approval.
          </span>
        </div>
      </div>
    );
  }

  const title = permissionDenied
    ? "Browser has blocked notifications for this site — update your browser site-settings to allow them, then re-enable here."
    : active
      ? "Session approval notifications are ON (default) — you receive a browser toast when a session is blocked on a pending SSG ASK approval. Click to mute."
      : "Muted — click to turn session approval notifications back on. They are on by default.";

  return (
    <div className="flex items-start gap-3 py-2">
      <Toggle
        checked={active}
        disabled={permissionDenied}
        onChange={() => void toggle()}
        label="Session approval notifications"
        title={title}
      />
      <div className="flex flex-col gap-0.5 min-w-0">
        <span className="text-[13px] font-medium text-[var(--ds-text-primary)] leading-tight">
          Session approval notifications
        </span>
        <span className="text-[12px] text-[var(--ds-text-secondary)] leading-relaxed">
          {permissionDenied
            ? "Browser permission denied — update site settings to allow notifications."
            : active
              ? "On by default — you get a browser notification when a session is waiting for approval. Click to mute."
              : "Muted — turn back on to receive browser notifications for pending approvals."}
        </span>
      </div>
    </div>
  );
}
