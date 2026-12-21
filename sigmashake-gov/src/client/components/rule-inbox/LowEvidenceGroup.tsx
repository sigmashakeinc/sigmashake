import type { ReactNode } from "react";

export const LOW_EVIDENCE_TEXT = "No match in the last 7 days of activity.";

const BODY_ID = "ssg-rule-inbox-low-evidence";

export interface LowEvidenceGroupProps {
	count: number;
	open: boolean;
	onToggle(): void;
	children: ReactNode;
}

export function LowEvidenceGroup({ count, open, onToggle, children }: LowEvidenceGroupProps) {
	if (count <= 0) return null;
	return (
		<div className="flex flex-col gap-2">
			<button
				type="button"
				aria-expanded={open}
				aria-controls={open ? BODY_ID : undefined}
				onClick={onToggle}
				className="flex min-h-[var(--ss-row-h)] w-full items-center rounded-[var(--ss-radius-md)] px-2 text-left text-sm font-medium text-[var(--ds-text-primary)] hover:bg-[var(--ds-bg-subtle)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
			>
				{`Low evidence (${count})`}
			</button>
			{open && (
				<div id={BODY_ID} className="flex flex-col gap-2">
					<p className="m-0 px-2 text-sm text-[var(--ds-text-secondary)]">{LOW_EVIDENCE_TEXT}</p>
					{children}
				</div>
			)}
		</div>
	);
}
