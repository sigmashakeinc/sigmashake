export interface TimeTick {
	timeMs: number;
	label: string;
	pct: number;
	major: boolean;
}

export interface TimeAxis {
	startMs: number;
	endMs: number;
	spanMs: number;
	ticks: TimeTick[];
	timeToPct(timeMs: number): number;
	timeToX(timeMs: number, widthPx: number): number;
}

const TICK_STEPS_MS = [
	100, 250, 500, 1000, 2000, 5000, 10000, 15000, 30000, 60000, 120000,
	300000, 600000, 900000, 1800000, 3600000, 7200000, 21600000, 43200000,
	86400000,
] as const;

function clamp01(v: number): number {
	if (!Number.isFinite(v)) return 0;
	return Math.min(1, Math.max(0, v));
}

export function formatTimeTick(timeMs: number, spanMs: number): string {
	const d = new Date(timeMs);
	const hh = String(d.getHours()).padStart(2, "0");
	const mm = String(d.getMinutes()).padStart(2, "0");
	const ss = String(d.getSeconds()).padStart(2, "0");
	if (spanMs < 10000) {
		return `${hh}:${mm}:${ss}.${String(d.getMilliseconds()).padStart(3, "0")}`;
	}
	if (spanMs < 3600000) return `${hh}:${mm}:${ss}`;
	return `${hh}:${mm}`;
}

export function buildTimeAxis(
	startMs: number,
	endMs: number,
	widthPx = 640,
	targetTickPx = 96,
): TimeAxis {
	const start = Math.min(startMs, endMs);
	const end = Math.max(startMs, endMs);
	const span = Math.max(1, end - start);
	const targetTicks = Math.max(2, Math.floor(widthPx / targetTickPx));
	const rawStep = span / targetTicks;
	const step =
		TICK_STEPS_MS.find((candidate) => candidate >= rawStep) ??
		TICK_STEPS_MS[TICK_STEPS_MS.length - 1]!;

	const toPct = (timeMs: number): number => clamp01((timeMs - start) / span);
	const ticks: TimeTick[] = [];
	const first = Math.ceil(start / step) * step;
	for (let t = first; t <= end; t += step) {
		ticks.push({
			timeMs: t,
			label: formatTimeTick(t, span),
			pct: toPct(t),
			major: t % (step * 2) === 0,
		});
	}
	if (ticks.length === 0 || ticks[0]!.timeMs > start) {
		ticks.unshift({
			timeMs: start,
			label: formatTimeTick(start, span),
			pct: 0,
			major: true,
		});
	}
	const last = ticks[ticks.length - 1]!;
	if (last.timeMs < end) {
		ticks.push({
			timeMs: end,
			label: formatTimeTick(end, span),
			pct: 1,
			major: true,
		});
	}

	return {
		startMs: start,
		endMs: end,
		spanMs: span,
		ticks,
		timeToPct: (timeMs: number) => toPct(timeMs),
		timeToX: (timeMs: number, w: number) => toPct(timeMs) * Math.max(0, w),
	};
}
