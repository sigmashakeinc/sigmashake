import { useState } from "react";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { DECISION_BORDER_L_CLASS, DECISION_TEXT_CLASS } from "./ui/tone";
import { useFetch } from "../hooks/useFetch";
import { useSseEvents } from "../hooks/useSseEvents";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { assertCallAllowed, callLimit, useCallDisabled } from "../lib/whoami";
import type { DashboardNotification } from "../hooks/useDashboardNotifications";
import { useDashboardNotifications } from "../hooks/useDashboardNotifications";
import { Eyebrow } from "./ui/section-header";

interface MaintenanceAction {
	label: string;
	method: "POST";
	url: string;
	confirm?: string;
}

interface MaintenanceLink {
	label: string;
	href: string;
}

interface MaintenanceNotification {
	id: string;
	severity: "critical" | "warning" | "info";
	title: string;
	detail: string;
	action?: MaintenanceAction;
	link?: MaintenanceLink | undefined;
}

interface MaintenancePayload {
	notifications: MaintenanceNotification[];
	generated_at: number;
}

function liftClientNotification(n: DashboardNotification): MaintenanceNotification {
	return {
		id: n.id,
		severity: n.severity,
		title: n.title,
		detail: n.detail,
		link: n.link,
	};
}

const SSE_EVENTS = [
	"rules-changed",
	"activity-updated",
	"pending-changed",
	"runtime-tick",
	"limits-breach",
];

const SEVERITY_STYLES: Record<
	MaintenanceNotification["severity"],
	{
		border: string;
		iconBg: string;
		iconFg: string;
		badge: "red" | "amber" | "blue";
		label: string;
	}
> = {
	critical: {
		border: DECISION_BORDER_L_CLASS.block,
		iconBg: "bg-[color-mix(in_srgb,var(--ds-decision-block)_15%,transparent)]",
		iconFg: DECISION_TEXT_CLASS.block,
		badge: "red",
		label: "Critical",
	},
	warning: {
		border: DECISION_BORDER_L_CLASS.ask,
		iconBg: "bg-[color-mix(in_srgb,var(--ds-decision-ask)_15%,transparent)]",
		iconFg: DECISION_TEXT_CLASS.ask,
		badge: "amber",
		label: "Heads up",
	},
	info: {
		border: DECISION_BORDER_L_CLASS.force,
		iconBg: "bg-[color-mix(in_srgb,var(--ds-decision-force)_15%,transparent)]",
		iconFg: DECISION_TEXT_CLASS.force,
		badge: "blue",
		label: "Tip",
	},
};

function SeverityIcon({
	severity,
}: {
	severity: MaintenanceNotification["severity"];
}) {
	if (severity === "critical") {
		return (
			<svg
				width="14"
				height="14"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="2.5"
				strokeLinecap="round"
				strokeLinejoin="round"
			>
				<circle cx="12" cy="12" r="10" />
				<line x1="12" y1="8" x2="12" y2="12" />
				<line x1="12" y1="16" x2="12.01" y2="16" />
			</svg>
		);
	}
	if (severity === "warning") {
		return (
			<svg
				width="14"
				height="14"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="2.5"
				strokeLinecap="round"
				strokeLinejoin="round"
			>
				<path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
				<line x1="12" y1="9" x2="12" y2="13" />
				<line x1="12" y1="17" x2="12.01" y2="17" />
			</svg>
		);
	}
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
			strokeLinecap="round"
			strokeLinejoin="round"
		>
			<circle cx="12" cy="12" r="10" />
			<line x1="12" y1="16" x2="12" y2="12" />
			<line x1="12" y1="8" x2="12.01" y2="8" />
		</svg>
	);
}

type RowStatus = "idle" | "loading" | "done" | "error";

async function runRowAction(
	notification: MaintenanceNotification,
	onAction: (n: MaintenanceNotification) => Promise<void>,
	setStatus: (s: RowStatus) => void,
	setErrorMsg: (m: string | null) => void,
): Promise<void> {
	if (!notification.action) return;
	if (notification.action.confirm) {
		if (!confirm(notification.action.confirm)) return;
	}
	setStatus("loading");
	setErrorMsg(null);
	try {
		await onAction(notification);
		setStatus("done");
	} catch (err) {
		setStatus("error");
		setErrorMsg(err instanceof Error ? err.message : String(err));
	}
}

function ActionLabel({ status, label }: { status: RowStatus; label: string }) {
	if (status === "loading") {
		return (
			<>
				<span className="animate-spin motion-reduce:animate-none">⟳</span> working…
			</>
		);
	}
	if (status === "done") return <>✓ done</>;
	return <>{label}</>;
}

export function RowAction({
	notification,
	status,
	onClick,
}: {
	notification: MaintenanceNotification;
	status: RowStatus;
	onClick: () => void;
}) {
	const action = notification.action;
	const off = useCallDisabled(action?.method ?? "GET", action?.url ?? "", status === "loading" || status === "done");
	if (action) {
		return (
			<Button
				type="button"
				variant="secondary"
				size="sm"
				onClick={onClick}
				disabled={off}
				title={callLimit(action.method, action.url, `${action.label} — fix this maintenance item`)}
				className="uppercase tracking-wider"
			>
				<ActionLabel status={status} label={action.label} />
			</Button>
		);
	}
	if (notification.link) {
		return (
			<a
				href={notification.link.href}
				className="inline-flex min-h-8 items-center gap-1 rounded-[var(--ss-radius-md)] border border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)] px-2 text-xs font-medium uppercase tracking-wider whitespace-nowrap text-[var(--ds-text-primary)] hover:bg-[var(--ds-bg-subtle)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
			>
				{notification.link.label} →
			</a>
		);
	}
	return null;
}

function NotificationRow({
	notification,
	onAction,
}: {
	notification: MaintenanceNotification;
	onAction(n: MaintenanceNotification): Promise<void>;
}) {
	const [status, setStatus] = useState<RowStatus>("idle");
	const [errorMsg, setErrorMsg] = useState<string | null>(null);
	const style = SEVERITY_STYLES[notification.severity];

	const handleClick = () =>
		runRowAction(notification, onAction, setStatus, setErrorMsg);

	return (
		<Card
			className={`flex-row items-start gap-3 border-l-2 px-3 py-2.5 ${style.border}`}
		>
			<span
				className={`shrink-0 mt-0.5 inline-flex items-center justify-center w-6 h-6 rounded-full ${style.iconBg} ${style.iconFg}`}
				aria-hidden
			>
				<SeverityIcon severity={notification.severity} />
			</span>

			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 flex-wrap">
					<Badge variant={style.badge}>{style.label}</Badge>
					<h3 className="text-[13px] font-medium text-[var(--ds-text-primary)] leading-tight">
						{notification.title}
					</h3>
				</div>
				<p className="mt-1 text-[12px] text-[var(--ds-text-secondary)] leading-relaxed">
					{notification.detail}
				</p>
				{status === "error" && errorMsg && (
					<p className="mt-1.5 text-[11px] font-mono text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2">
						Failed: {errorMsg}
					</p>
				)}
				{status === "done" && (
					<p className="mt-1.5 text-[11px] font-mono text-[var(--ds-decision-allow)]">
						✓ Done — refreshing…
					</p>
				)}
			</div>

			<div className="shrink-0 self-center">
				<RowAction
					notification={notification}
					status={status}
					onClick={handleClick}
				/>
			</div>
		</Card>
	);
}

function mergeNotifications(
	clientNotifications: DashboardNotification[],
	serverNotifications: MaintenanceNotification[],
): MaintenanceNotification[] {
	const seenIds = new Set<string>();
	const notifications: MaintenanceNotification[] = [];
	for (const n of [
		...clientNotifications.map(liftClientNotification),
		...serverNotifications,
	]) {
		if (!seenIds.has(n.id)) {
			seenIds.add(n.id);
			notifications.push(n);
		}
	}
	return notifications;
}

async function postMaintenanceAction(n: MaintenanceNotification): Promise<boolean> {
	if (!n.action) return false;
	assertCallAllowed(n.action.method, n.action.url);
	const res = await fetch(n.action.url, {
		method: n.action.method,
		headers: {
			Accept: "application/json",
			"Content-Type": "application/json",
			...csrfHeaders(),
		},
	});
	if (!res.ok) {
		const text = await res.text().catch(() => "");
		throw new Error(text || `HTTP ${res.status}`);
	}
	return true;
}

const FLOATING_CLASS = [
	"fixed z-50 rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)] shadow-[var(--ds-shadow-mid)]",
	"top-3 left-3 right-3 p-3",
	"sm:left-auto sm:top-auto sm:bottom-4 sm:right-4 sm:w-80 sm:p-3",
	"max-h-[60vh] overflow-y-auto flex flex-col gap-2",
].join(" ");

function sectionAttrs(floating: boolean) {
	return floating ? { className: FLOATING_CLASS } : { "data-reveal": "" };
}

function itemsHeading(count: number): string {
	if (count === 0) return "maintenance · all clear";
	return `maintenance · ${count} item${count === 1 ? "" : "s"}`;
}

function PanelHeader({ count, onRefresh }: { count: number; onRefresh: () => void }) {
	return (
		<div className="flex items-center justify-between mb-3">
			<Eyebrow as="h2">{itemsHeading(count)}</Eyebrow>
			<button
				type="button"
				onClick={onRefresh}
				className="text-[10px] font-mono uppercase tracking-wider text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)] transition-colors cursor-pointer"
				title="Re-check now"
			>
				refresh
			</button>
		</div>
	);
}

function AllClearCard() {
	return (
		<Card className={`flex-row items-center gap-3 border-l-2 px-4 py-5 ${DECISION_BORDER_L_CLASS.allow}`}>
			<span className={`inline-flex items-center justify-center w-8 h-8 rounded-full bg-[color-mix(in_srgb,var(--ds-decision-allow)_15%,transparent)] ${DECISION_TEXT_CLASS.allow} shrink-0`}>
				<svg
					width="16"
					height="16"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2.5"
					strokeLinecap="round"
					strokeLinejoin="round"
				>
					<path d="M20 6L9 17l-5-5" />
				</svg>
			</span>
			<div>
				<h3 className="text-[13px] font-medium text-[var(--ds-text-primary)] leading-tight">
					Everything looks good
				</h3>
				<p className="mt-1 text-[12px] text-[var(--ds-text-secondary)] leading-relaxed">
					No drift, no capacity warnings, no stalled daemons. We'll let you
					know if anything changes.
				</p>
			</div>
		</Card>
	);
}

interface MaintenanceNotificationsProps {
	showEmptyState?: boolean;
	hideHeader?: boolean;
	floating?: boolean;
}

function useMaintenancePayload() {
	const counters = useSseEvents(SSE_EVENTS);
	const { data, refetch } = useFetch<MaintenancePayload>("/api/json/maintenance", [
		counters["rules-changed"],
		counters["activity-updated"],
		counters["pending-changed"],
		counters["runtime-tick"],
		counters["limits-breach"],
	]);
	return { serverNotifications: data?.notifications ?? [], refetch };
}

export function MaintenanceNotifications({
	showEmptyState = false,
	hideHeader = false,
	floating = false,
}: MaintenanceNotificationsProps = {}) {
	const { serverNotifications, refetch } = useMaintenancePayload();

	const clientNotifications = useDashboardNotifications();

	const runAction = async (n: MaintenanceNotification) => {
		if (!(await postMaintenanceAction(n))) return;
		after(600, () => refetch());
	};

	const notifications = mergeNotifications(clientNotifications, serverNotifications);

	if (notifications.length === 0 && !showEmptyState) return null;

	return (
		<section {...sectionAttrs(floating)}>
			{!hideHeader && (
				<PanelHeader count={notifications.length} onRefresh={() => refetch()} />
			)}
			{notifications.length === 0 ? (
				<AllClearCard />
			) : (
				<div className="space-y-2">
					{notifications.map((n) => (
						<NotificationRow key={n.id} notification={n} onAction={runAction} />
					))}
				</div>
			)}
		</section>
	);
}
