export type LogPanelProps = {
	stepId: string;
	lines: readonly string[];
};

export function LogPanel({ stepId, lines }: LogPanelProps) {
	return (
		<div className="ss-log" role="log" aria-live="polite" aria-label={`Log for ${stepId}`} tabIndex={0}>
			{lines.length === 0 ? (
				<div>No output</div>
			) : (
				lines.map((line, index) => <div key={`${stepId}-${index}`}>{line}</div>)
			)}
		</div>
	);
}
