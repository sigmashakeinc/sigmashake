export interface LatencyTraceLayout {
	gaugeSize: number;
	gaugeColumnMaxWidth: number;
	scatterMinHeight: number;
	showTrendRows: boolean;
	showScatterHeader: boolean;
	showLegend: boolean;
	variant: "compact" | "normal" | "wide";
}

const CHROME = {
	containerPaddingY: 24,
	containerPaddingX: 24,
	topToTrendGap: 12,
	scatterHeaderH: 18,
	scatterLegendH: 16,
	scatterInnerGap: 8,
	trendRowH: 28,
	trendRowGap: 6,
	trendTopPad: 9,
	scatterAbsoluteMin: 60,
	scatterAcceptableMin: 70,
	gaugeFootprintFactor: 1.36,
	gaugeAbsoluteMin: 84,
	gaugeAbsoluteMax: 240,
} as const;

export function computeLatencyTraceLayout(
	width: number,
	height: number,
	gaugeSizeHint = 200,
): LatencyTraceLayout {
	const w = Math.max(0, Math.floor(width));
	const h = Math.max(0, Math.floor(height));
	const availW = Math.max(0, w - CHROME.containerPaddingX);
	const availH = Math.max(0, h - CHROME.containerPaddingY);

	const trendRowsH =
		CHROME.trendRowH * 3 +
		CHROME.trendRowGap * 2 +
		CHROME.trendTopPad +
		CHROME.topToTrendGap;

	const topWithTrend = availH - trendRowsH;
	const scatterMinWithTrend =
		topWithTrend -
		CHROME.scatterHeaderH -
		CHROME.scatterLegendH -
		CHROME.scatterInnerGap;

	const showTrendRows = scatterMinWithTrend >= CHROME.scatterAcceptableMin;
	const topH = showTrendRows ? topWithTrend : availH;

	const headerBudget =
		topH -
		CHROME.scatterHeaderH -
		CHROME.scatterLegendH -
		CHROME.scatterInnerGap;
	const showScatterHeader = headerBudget >= CHROME.scatterAbsoluteMin;
	const showLegend = headerBudget >= CHROME.scatterAbsoluteMin && topH >= 140;

	const gaugeFromHeight = Math.floor(topH / CHROME.gaugeFootprintFactor);
	const gaugeFromWidth = Math.floor(
		(availW * 0.45) / CHROME.gaugeFootprintFactor,
	);
	const gaugeSize = Math.max(
		CHROME.gaugeAbsoluteMin,
		Math.min(
			CHROME.gaugeAbsoluteMax,
			gaugeSizeHint,
			gaugeFromHeight,
			gaugeFromWidth,
		),
	);

	const gaugeColumnMaxWidth = Math.ceil(
		gaugeSize * CHROME.gaugeFootprintFactor + 8,
	);

	const scatterRemaining =
		topH -
		(showScatterHeader ? CHROME.scatterHeaderH : 0) -
		(showLegend ? CHROME.scatterLegendH : 0) -
		CHROME.scatterInnerGap;
	const scatterMinHeight = Math.max(
		CHROME.scatterAbsoluteMin,
		Math.min(160, scatterRemaining),
	);

	const variant: LatencyTraceLayout["variant"] =
		availH >= 480 ? "wide" : availH >= 300 ? "normal" : "compact";

	return {
		gaugeSize,
		gaugeColumnMaxWidth,
		scatterMinHeight,
		showTrendRows,
		showScatterHeader,
		showLegend,
		variant,
	};
}
