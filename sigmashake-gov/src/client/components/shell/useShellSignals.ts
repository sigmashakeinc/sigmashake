import { useEffect, useMemo, useState } from "react";
import { useNotificationCounts } from "../../hooks/useDashboardNotifications";
import { useFetch } from "../../hooks/useFetch";
import { useSecretsBadgeCount } from "../../hooks/useSecretsReport";
import { useNeedsInputCount } from "../../lib/needs-input-store";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../../hooks/useLiveRefetch";
import { presenceFor, type Presence, type UnreadByPath } from "./shell-model";

const PENDING_EVENTS = ["pending-changed"];
const ACTIVITY_EVENTS = ["activity-updated"];
const DAEMON_EVENTS = ["counters-updated"];

export const AUDIT_SEEN_KEY = "ssg:audit-seen-ts:v1";

function readSeen(): number | null {
	try {
		const raw = localStorage.getItem(AUDIT_SEEN_KEY);
		if (raw === null) return null;
		const n = Number(raw);
		return Number.isFinite(n) ? n : null;
	} catch {
		return null;
	}
}

function writeSeen(sec: number): void {
	try {
		localStorage.setItem(AUDIT_SEEN_KEY, String(sec));
	} catch {
	}
}

interface PendingRow {
	id: string;
}

interface UnseenCount {
	count?: unknown;
}

export function useShellBadges(
	pathname: string,
	gapMs: number = SLOW_REFETCH_GAP_MS,
): UnreadByPath {
	const pendingTick = useLiveRefetch(PENDING_EVENTS, MIN_DEBOUNCE_MS, gapMs);
	const { data: pending } = useFetch<PendingRow[]>("/api/json/pending", [
		pendingTick,
	]);
	const { total: notifications } = useNotificationCounts();
	const needsInput = useNeedsInputCount();

	const activityTick = useLiveRefetch(ACTIVITY_EVENTS, MIN_DEBOUNCE_MS, gapMs);

	const [seen, setSeen] = useState<number>(() => {
		const stored = readSeen();
		if (stored !== null) return stored;
		const now = Math.floor(Date.now() / 1000);
		writeSeen(now);
		return now;
	});
	const { data: unseen } = useFetch<UnseenCount>(
		`/api/state/activity/unseen-count?since=${Math.floor(seen)}`,
		[activityTick],
	);
	const onAudit = pathname === "/audit" || pathname.startsWith("/audit/");
	useEffect(() => {
		if (!onAudit) return;
		const now = Math.floor(Date.now() / 1000);
		writeSeen(now);
		setSeen(now);
	}, [onAudit, activityTick]);

	const secrets = useSecretsBadgeCount();

	const count = unseen?.count;
	const unseenBlocks =
		onAudit || typeof count !== "number" || !Number.isFinite(count)
			? 0
			: count;

	return useMemo(
		() => ({
			"/approvals": Array.isArray(pending) ? pending.length : 0,
			"/notifications": notifications,
			"/audit": unseenBlocks,
			"/terminal": needsInput,
			"/secrets": secrets,
		}),
		[pending, notifications, unseenBlocks, needsInput, secrets],
	);
}

interface DaemonStatusRow {
	status?: string;
}

export function useDaemonPresence(
	gapMs: number = SLOW_REFETCH_GAP_MS,
): Presence {
	const tick = useLiveRefetch(DAEMON_EVENTS, MIN_DEBOUNCE_MS, gapMs);
	const { data, error } = useFetch<DaemonStatusRow>("/api/json/daemon-status", [
		tick,
	]);
	return presenceFor(data?.status ?? null, error !== null);
}
