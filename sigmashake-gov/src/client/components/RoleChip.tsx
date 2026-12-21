import { useEffect } from "react";
import {
	ROLE_TOAST_MS,
	clearRoleDenied,
	retryWhoami,
	roleDeniedText,
	useRoleDenied,
	useWhoami,
	useWhoamiFailed,
} from "../lib/whoami";
import { after } from "../lib/timers";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Toast } from "./ui/toast";

export function RoleChip() {
	const { role } = useWhoami();
	if (role === "owner") return null;
	return (
		<Badge
			data-role={role}
			title={`Your role is ${role}. Some controls are off for this role.`}
		>
			{role}
		</Badge>
	);
}

export function RoleDeniedToast() {
	const denied = useRoleDenied();
	useEffect(() => {
		if (!denied) return;
		return after(ROLE_TOAST_MS, clearRoleDenied);
	}, [denied]);
	if (!denied) return null;
	return (
		<Toast tone="error" position="bottom-center">
			{roleDeniedText(denied)}
		</Toast>
	);
}

export function WhoamiRetryButton() {
	return (
		<Button variant="secondary" size="sm" onClick={() => void retryWhoami()}>
			Retry
		</Button>
	);
}

export function WhoamiFailedNotice() {
	if (!useWhoamiFailed()) return null;
	return (
		<Toast position="bottom-left" action={<WhoamiRetryButton />}>
			Could not read your role. Controls that need a role stay off.
		</Toast>
	);
}

export function RoleToastHost() {
	return (
		<>
			<RoleDeniedToast />
			<WhoamiFailedNotice />
		</>
	);
}
