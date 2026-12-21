export interface RowWindow {
	startIndex: number;
	endIndex: number;
	offsetTop: number;
	totalHeight: number;
}

export function computeRowWindow(
	scrollTop: number,
	viewportHeight: number,
	rowHeight: number,
	totalRows: number,
	overscan = 3,
): RowWindow {
	if (totalRows <= 0 || rowHeight <= 0) {
		return { startIndex: 0, endIndex: 0, offsetTop: 0, totalHeight: 0 };
	}

	const totalHeight = totalRows * rowHeight;
	const clampedScrollTop = Math.max(0, scrollTop);
	const firstVisible = Math.floor(clampedScrollTop / rowHeight);
	const visibleCount = Math.ceil(Math.max(0, viewportHeight) / rowHeight) + 1;

	const startIndex = Math.max(0, firstVisible - overscan);
	const endIndex = Math.min(totalRows, firstVisible + visibleCount + overscan);

	return {
		startIndex,
		endIndex,
		offsetTop: startIndex * rowHeight,
		totalHeight,
	};
}
