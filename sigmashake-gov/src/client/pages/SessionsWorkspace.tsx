import { ThreadPortal } from "../components/shell/ThreadPanel";
import { navigate } from "../lib/commands";
import { SessionDetailPage } from "./SessionDetailPage";
import { SessionsPage } from "./SessionsPage";

export function sessionPath(key: string): string {
	return `/sessions/${encodeURIComponent(key)}`;
}

export function sessionPanelTitle(key: string): string {
	const tail = key.slice(key.lastIndexOf(":") + 1);
	return `Session ${tail.slice(0, 8)}`;
}

export function SessionsWorkspace({
	sessionKey = null,
}: {
	sessionKey?: string | null;
}) {
	return (
		<div className="flex flex-col">
			<SessionsPage
				selectedKey={sessionKey}
				onOpenSession={(key) => navigate(sessionPath(key))}
			/>
			<ThreadPortal
				open={sessionKey !== null}
				title={sessionPanelTitle(sessionKey ?? "")}
				wide
				onClose={() => navigate("/sessions")}
			>
				{sessionKey !== null && <SessionDetailPage sessionKey={sessionKey} />}
			</ThreadPortal>
		</div>
	);
}
