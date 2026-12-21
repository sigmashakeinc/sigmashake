export interface RailLayoutPlan<T> {
	grid: T[];
	rail: T[];
	overflow: T[];
}

export function planFullGridRailLayout<T>(
	entries: readonly T[],
	showAllRail: boolean,
	fullGridLimit: number,
	railDefaultLimit: number,
): RailLayoutPlan<T> {
	const grid = entries.slice(0, fullGridLimit);
	const beyondGrid = entries.slice(fullGridLimit);
	if (showAllRail) {
		return { grid, rail: beyondGrid, overflow: [] };
	}
	return {
		grid,
		rail: beyondGrid.slice(0, railDefaultLimit),
		overflow: beyondGrid.slice(railDefaultLimit),
	};
}
