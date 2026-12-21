import type * as React from "react";
import { StatusGlyph } from "./StatusGlyph";
import { STATUS_META, formatDurationMs, sortJobs, type JobItem } from "./run-status";

export type JobListProps = {
	jobs: readonly JobItem[];
	selectedId: string | null;
	onSelect: (id: string) => void;
};

export function nextJobIndex(key: string, index: number, length: number): number {
	if (length <= 0) return -1;
	if (key === "Home") return 0;
	if (key === "End") return length - 1;
	if (key === "ArrowDown") return Math.min(length - 1, Math.max(0, index + 1));
	if (key === "ArrowUp") return Math.max(0, index - 1);
	return index;
}

export function JobList({ jobs, selectedId, onSelect }: JobListProps) {
	const sorted = sortJobs(jobs);
	if (sorted.length === 0) {
		return (
			<div className="ss-joblist" role="status">
				No activity
			</div>
		);
	}
	const selectedIndex = sorted.findIndex((job) => job.id === selectedId);
	const onKeyDown = (event: React.KeyboardEvent<HTMLUListElement>) => {
		const current = sorted[selectedIndex];
		if (event.key === "Enter" && current) {
			event.preventDefault();
			onSelect(current.id);
			return;
		}
		const next = nextJobIndex(event.key, selectedIndex, sorted.length);
		const target = sorted[next];
		if (target && next !== selectedIndex) {
			event.preventDefault();
			onSelect(target.id);
		}
	};
	return (
		<ul
			className="ss-joblist"
			role="listbox"
			aria-label="Jobs"
			tabIndex={0}
			aria-activedescendant={sorted[selectedIndex] ? `job-${sorted[selectedIndex].id}` : undefined}
			onKeyDown={onKeyDown}
		>
			{sorted.map((job) => (
				<li
					key={job.id}
					id={`job-${job.id}`}
					className="ss-joblist-item"
					role="option"
					aria-selected={job.id === selectedId}
					aria-label={`${job.label}, ${STATUS_META[job.status].label}`}
					title={job.label}
					onClick={() => onSelect(job.id)}
				>
					<StatusGlyph status={job.status} showLabel />
					<span
						className="ss-joblist-label"
						style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}
					>
						{job.label}
					</span>
					<span className="ss-joblist-time">{formatDurationMs(job.durationMs)}</span>
				</li>
			))}
		</ul>
	);
}
