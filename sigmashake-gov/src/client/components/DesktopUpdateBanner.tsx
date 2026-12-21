import { useEffect, useState } from "react";

import { useDesktopUpdate } from "../hooks/useDesktopUpdate";
import { isMASWebview } from "../lib/mas";
import { Alert } from "./ui/alert";
import { IconButton } from "./ui/button";

const DISMISS_LS_KEY = "ssg:desktop-update:dismissed-hash";

function readDismissedHash(): string {
	if (typeof window === "undefined") return "";
	try {
		return window.localStorage?.getItem(DISMISS_LS_KEY) ?? "";
	} catch {
		return "";
	}
}

function clearDismissedHash(): void {
	try {
		window.localStorage?.removeItem(DISMISS_LS_KEY);
	} catch {
	}
}

function storeDismissedHash(hash: string): void {
	try {
		window.localStorage?.setItem(DISMISS_LS_KEY, hash);
	} catch {
	}
}

function DismissButton({ onClick }: { onClick: () => void }) {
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

export function DesktopUpdateBanner() {
	const update = useDesktopUpdate();
	const [dismissedHash, setDismissedHash] = useState<string>(readDismissedHash);

	useEffect(() => {
		if (!update) return;
		if (update.hash === dismissedHash) return;
		clearDismissedHash();
	}, [update, dismissedHash]);

	if (isMASWebview()) return null;

	if (!update) return null;
	if (update.hash === dismissedHash) return null;

	const dismiss = () => {
		setDismissedHash(update.hash);
		storeDismissedHash(update.hash);
	};

	return (
		<Alert
			role="status"
			aria-live="polite"
			tone="info"
			action={<DismissButton onClick={dismiss} />}
		>
			<span title={`Update hash ${update.hash.slice(0, 12)}`}>
				SigmaShake Desktop v{update.version} is downloaded — open the tray and
				choose <strong>Restart to apply</strong>.
			</span>
		</Alert>
	);
}
