import { STATUS_META, type JobStatus } from "./run-status";

export type StatusGlyphProps = {
	status: JobStatus;
	size?: number;
	showLabel?: boolean;
	decorative?: boolean;
};

export function StatusGlyph({
	status,
	size = 16,
	showLabel = false,
	decorative = false,
}: StatusGlyphProps) {
	const meta = STATUS_META[status];
	const hidden = decorative || showLabel;
	return (
		<span className="ss-status" data-status={status}>
			<span
				className="ss-status-glyph"
				{...(hidden
					? { "aria-hidden": true }
					: { role: "img", "aria-label": meta.label, title: meta.label })}
				style={{ minWidth: size, minHeight: size, fontSize: size }}
			>
				{meta.glyph}
			</span>
			{showLabel ? <span>{meta.label}</span> : null}
		</span>
	);
}
