interface SparklineProps {
	data: number[];
	width?: number;
	height?: number;
	color?: string;
	threshold?: number | undefined;
	maxValue?: number | undefined;
}

export function Sparkline({
	data,
	width = 80,
	height = 24,
	color = "var(--ds-text-primary)",
	threshold,
	maxValue,
}: SparklineProps) {
	if (data.length < 2) {
		return (
			<svg width={width} height={height} className="shrink-0">
				<line
					x1={0}
					y1={height / 2}
					x2={width}
					y2={height / 2}
					stroke="var(--ds-border-strong)"
					strokeWidth={1}
				/>
			</svg>
		);
	}

	const max = maxValue ?? Math.max(...data, 1);
	const pad = 1;
	const w = width - pad * 2;
	const h = height - pad * 2;

	const points = data.map((v, i) => {
		const x = pad + (i / (data.length - 1)) * w;
		const y = pad + h - (v / max) * h;
		return `${x.toFixed(1)},${y.toFixed(1)}`;
	});

	const thresholdY =
		threshold !== undefined
			? pad + h - (Math.min(threshold, max) / max) * h
			: null;

	return (
		<svg width={width} height={height} className="shrink-0">
			<polyline
				points={points.join(" ")}
				fill="none"
				stroke={color}
				strokeWidth={1.5}
				strokeLinejoin="round"
				strokeLinecap="round"
			/>
			{thresholdY !== null && (
				<line
					x1={pad}
					y1={thresholdY}
					x2={width - pad}
					y2={thresholdY}
					stroke="var(--ds-decision-ask)"
					strokeWidth={1}
					strokeDasharray="3,2"
					opacity={0.7}
				/>
			)}
		</svg>
	);
}
