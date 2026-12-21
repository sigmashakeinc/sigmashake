export interface MetricsSample {
	ts: number;
	cpuPct: number;
	memMb: number;
	p50Ms: number;
	p95Ms: number;
}

export const METRICS_TIMELINE_WINDOW_MS = 5 * 60 * 1000;

export const METRICS_TIMELINE_GAP_MS = 15_000;

export interface AppendMetricsSampleResult {
	samples: MetricsSample[];
	gapDetected: boolean;
}

export function appendMetricsSample(
	prev: readonly MetricsSample[],
	sample: MetricsSample,
	windowMs: number = METRICS_TIMELINE_WINDOW_MS,
	gapMs: number = METRICS_TIMELINE_GAP_MS,
): AppendMetricsSampleResult {
	const last = prev[prev.length - 1];
	const gapDetected = last !== undefined && sample.ts - last.ts > gapMs;
	const base = gapDetected ? [] : prev;
	const next = [...base, sample];
	const cutoff = sample.ts - windowMs;
	return {
		samples: next.filter((s) => s.ts >= cutoff),
		gapDetected,
	};
}
