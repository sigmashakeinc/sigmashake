import * as React from "react";
import { StatusGlyph } from "./StatusGlyph";
import { STATUS_META, formatDurationMs, type JobStatus } from "./run-status";

export type StepRowProps = {
	id: string;
	title: string;
	status: JobStatus;
	durationMs?: number;
	expanded: boolean;
	onToggle: (id: string) => void;
	children?: React.ReactNode;
};

export function StepRow({ id, title, status, durationMs, expanded, onToggle, children }: StepRowProps) {
	const panelId = `${React.useId()}-step-panel`;
	return (
		<div>
			<button
				type="button"
				className="ss-step-row"
				aria-expanded={expanded}
				aria-controls={panelId}
				aria-label={`${title}, ${STATUS_META[status].label}`}
				title={title}
				onClick={() => onToggle(id)}
			>
				<StatusGlyph status={status} showLabel />
				<span
					className="ss-step-title"
					style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}
				>
					{title}
				</span>
				{durationMs === undefined ? null : (
					<span className="ss-joblist-time">{formatDurationMs(durationMs)}</span>
				)}
			</button>
			<div id={panelId} hidden={!expanded}>
				{expanded ? children : null}
			</div>
		</div>
	);
}
