import type { Decision } from "../../core/types";
import type { GateJobState } from "../../terminal/chrome/gateModel";
import type { RunEntry, RunStep } from "../../terminal/factoryBoard/boardModel";
import type { SessionState } from "../../terminal/sessionState";

export type JobStatus = "queued" | "in_progress" | "waiting" | "success" | "failure" | "neutral";

export type JobItem = {
	id: string;
	label: string;
	status: JobStatus;
	durationMs: number;
	group?: string;
};

export const STATUS_META: Readonly<
	Record<JobStatus, { glyph: string; label: string; tokenVar: string }>
> = {
	success: { glyph: "✓", label: "Succeeded", tokenVar: "--ss-status-success" },
	failure: { glyph: "✕", label: "Failed", tokenVar: "--ss-status-failure" },
	in_progress: { glyph: "◐", label: "Running", tokenVar: "--ss-status-in-progress" },
	waiting: { glyph: "◷", label: "Waiting", tokenVar: "--ss-status-waiting" },
	queued: { glyph: "○", label: "Queued", tokenVar: "--ss-status-queued" },
	neutral: { glyph: "⊖", label: "Neutral", tokenVar: "--ss-status-neutral" },
};

export const STATUS_ORDER: readonly JobStatus[] = [
	"failure",
	"waiting",
	"in_progress",
	"queued",
	"success",
	"neutral",
];

export function jobStatusOfRun(run: RunEntry): JobStatus {
	if (run.verdict === "fail") return "failure";
	if (run.state === "stale" && run.fixNowOpen > 0) return "failure";
	if (run.verdict === "blocked") return "waiting";
	if (run.state === "stale") return "neutral";
	if (run.state === "active") return "in_progress";
	if (run.state === "done" && run.verdict === "pass") return "success";
	return "neutral";
}

export function jobStatusOfStep(step: RunStep): JobStatus {
	if (step.state === "done") return "success";
	if (step.state === "current") return "in_progress";
	return "queued";
}

export function jobStatusOfGate(state: GateJobState): JobStatus {
	switch (state) {
		case "queued":
			return "queued";
		case "running":
			return "in_progress";
		case "passed":
			return "success";
		case "failed":
		case "timeout":
			return "failure";
	}
}

export function jobStatusOfDecision(d: Decision | undefined): JobStatus {
	switch (d) {
		case "block":
		case "force":
			return "failure";
		case "ask":
			return "waiting";
		case "allow":
			return "success";
		default:
			return "neutral";
	}
}

export function jobStatusOfSession(state: SessionState): JobStatus {
	switch (state) {
		case "working":
			return "in_progress";
		case "awaiting":
			return "waiting";
		case "dead":
		case "idle":
			return "neutral";
	}
}

export type StatusCounts = Record<JobStatus, number>;

export function countStatuses(statuses: readonly JobStatus[]): StatusCounts {
	const counts: StatusCounts = {
		failure: 0,
		waiting: 0,
		in_progress: 0,
		queued: 0,
		success: 0,
		neutral: 0,
	};
	for (const status of statuses) counts[status] += 1;
	return counts;
}

export function compareStatus(a: JobStatus, b: JobStatus): number {
	return STATUS_ORDER.indexOf(a) - STATUS_ORDER.indexOf(b);
}

export function sortJobs(jobs: readonly JobItem[]): JobItem[] {
	return jobs
		.map((job, index) => ({ job, index }))
		.sort((a, b) => compareStatus(a.job.status, b.job.status) || a.index - b.index)
		.map((entry) => entry.job);
}

export function opensByDefault(status: JobStatus): boolean {
	return status === "failure" || status === "waiting";
}

export function formatDurationMs(ms: number): string {
	const total = Math.max(0, Math.floor((Number.isFinite(ms) ? ms : 0) / 1000));
	if (total < 60) return `${total}s`;
	const minutes = Math.floor(total / 60);
	if (minutes < 60) return `${minutes}m ${total % 60}s`;
	const hours = Math.floor(minutes / 60);
	return `${hours}h ${minutes % 60}m`;
}
