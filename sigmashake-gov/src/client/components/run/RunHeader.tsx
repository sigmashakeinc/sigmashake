import type { ReactNode } from "react";
import { StatusGlyph } from "./StatusGlyph";
import { STATUS_META, STATUS_ORDER, formatDurationMs, type JobStatus } from "./run-status";

export type RunHeaderCountItem = {
	key: string;
	status: JobStatus;
	label: string;
	count: number;
};

export type RunHeaderProps = {
	title: string;
	trigger: string;
	status: JobStatus;
	durationMs?: number;
	statusLabel?: string;
	countItems?: readonly RunHeaderCountItem[];
	actions?: ReactNode;
	headingLevel?: 2 | 3 | 4 | "none";
	counts: {
		failure: number;
		waiting: number;
		in_progress: number;
		success: number;
		queued?: number;
		neutral?: number;
	};
};

export const EMPTY_TITLE = "No activity";

function defaultItems(counts: RunHeaderProps["counts"]): RunHeaderCountItem[] {
	return STATUS_ORDER.map((status) => ({
		key: status,
		status,
		label: STATUS_META[status].label.toLowerCase(),
		count: counts[status] ?? 0,
	}));
}

function titleTagOf(level: RunHeaderProps["headingLevel"]): "span" | "h2" | "h3" | "h4" {
	if (level === "none") return "span";
	if (level === 4) return "h4";
	if (level === 3) return "h3";
	return "h2";
}

function RunHeaderTitle({
	level,
	children,
}: {
	level: RunHeaderProps["headingLevel"];
	children: string;
}) {
	const TitleTag = titleTagOf(level);
	return (
		<TitleTag className="ss-run-header-title" title={children}>
			{children}
		</TitleTag>
	);
}

function RunHeaderCounts({ items }: { items: readonly RunHeaderCountItem[] }) {
	return (
		<>
			{items.map((item) => (
				<span key={item.key} className="ss-run-header-count">
					<span aria-hidden="true">{STATUS_META[item.status].glyph}</span> {item.count}{" "}
					{item.label}
				</span>
			))}
		</>
	);
}

export function RunHeader({
	title,
	trigger,
	status,
	durationMs,
	statusLabel,
	countItems,
	actions,
	counts,
	headingLevel = 2,
}: RunHeaderProps) {
	const items = (countItems ?? defaultItems(counts)).filter((item) => item.count > 0);
	const total = STATUS_ORDER.reduce((sum, key) => sum + (counts[key] ?? 0), 0);
	const empty = total === 0 && items.length === 0;
	const shownStatus: JobStatus = empty ? "neutral" : status;
	const shownTitle = empty ? EMPTY_TITLE : title;
	const statusWord = statusLabel ?? STATUS_META[shownStatus].label;
	const durationText = empty || durationMs === undefined ? null : formatDurationMs(durationMs);
	const summary = [trigger, statusWord, durationText ?? "", ...items.map((item) => `${item.count} ${item.label}`)]
		.filter((part) => part !== "")
		.join(" · ");
	return (
		<header className="ss-run-header" aria-label="Run summary">
			<div className="ss-run-header-main">
				<StatusGlyph status={shownStatus} size={24} decorative={statusLabel !== undefined} />
				<div className="ss-run-header-text">
					<RunHeaderTitle level={headingLevel}>{shownTitle}</RunHeaderTitle>
					<div className="ss-run-header-meta" title={summary}>
						<span title={trigger}>{trigger}</span>
						<span>{statusWord}</span>
						{durationText === null ? null : <span>{durationText}</span>}
						<RunHeaderCounts items={items} />
					</div>
				</div>
			</div>
			{actions === undefined || actions === null ? null : (
				<div className="ss-run-header-actions">{actions}</div>
			)}
		</header>
	);
}
