import { Button } from "../ui/button";
import { CountPill } from "../ui/count-pill";
import { INBOX_PANEL_ID, registerInboxButton, toggleInboxPanel, useInboxPanel } from "./inbox-store";

export const INBOX_BUTTON_ID = "ssg-rule-inbox-button";

export function unreadLabel(unread: number): string {
	if (unread <= 0) return "Inbox";
	return `Inbox, ${unread} unread`;
}

function EnvelopeIcon() {
	return (
		<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true" focusable="false">
			<rect x="1.75" y="3.25" width="12.5" height="9.5" rx="1.5" />
			<path d="M2.25 4.25 8 8.75l5.75-4.5" strokeLinecap="round" strokeLinejoin="round" />
		</svg>
	);
}

export function InboxButton({ className }: { className?: string }) {
	const { open, unread } = useInboxPanel();
	return (
		<Button
			ref={registerInboxButton}
			id={INBOX_BUTTON_ID}
			type="button"
			variant="outline"
			size="sm"
			aria-haspopup="dialog"
			aria-expanded={open}
			aria-controls={INBOX_PANEL_ID}
			aria-label={unreadLabel(unread)}
			title="SSG rule inbox"
			className={`${className ?? ""} ri-dm-button`.trim()}
			onClick={toggleInboxPanel}
		>
			<EnvelopeIcon />
			<span aria-hidden="true">Inbox</span>
			{unread > 0 && (
				<span aria-hidden="true" className="ri-dm-badge">
					<CountPill count={unread} label={`${unread} unread`} />
				</span>
			)}
		</Button>
	);
}
