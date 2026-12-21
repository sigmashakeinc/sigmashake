import {Glyph} from "./Glyph";
import {BrandLogo} from "../../brand/BrandLogo";

export interface SidebarUserPanelProps {
  claudeAccount: string;
  status: string;
  online: boolean;
  onOpenGettingStarted: () => void;
  onOpenSettings: () => void;
}

export function SidebarUserPanel({
  claudeAccount,
  status,
  online,
  onOpenGettingStarted,
  onOpenSettings,
}: SidebarUserPanelProps) {
  const name = claudeAccount !== "" ? `Claude · ${claudeAccount}` : "SS Terminal";
  return (
    <div className="ss-userpanel" data-testid="terminal-user-panel">
      <div className="ss-avatar" data-tone="1">
        <BrandLogo size={32} className="term-avatar-logo" />
        <span
          className={`ss-presence ${online ? "ss-presence--online" : "ss-presence--offline"}`}
        />
      </div>
      <div className="ss-userpanel-text">
        <span className="ss-userpanel-name" title={name}>
          {name}
        </span>
        <span className="ss-userpanel-status" role="status">
          {status}
        </span>
      </div>
      <button
        type="button"
        className="ss-iconbtn"
        aria-label="Getting started"
        title="Getting started"
        onClick={onOpenGettingStarted}
      >
        <Glyph name="book" />
      </button>
      <button
        type="button"
        className="ss-iconbtn"
        aria-label="Terminal settings"
        title="Terminal settings"
        onClick={onOpenSettings}
      >
        <Glyph name="gear" />
      </button>
    </div>
  );
}
