export type StaggerFrom = "first" | "last" | "center" | number;

export interface StaggerOptions {
	start?: number;
	from?: StaggerFrom;
	direction?: "normal" | "reverse";
}

export type StaggerFn = (index: number, total: number) => number;

function resolveFromIndex(
	from: StaggerFrom | undefined,
	total: number,
): number {
	if (total <= 1) return 0;
	if (from === undefined || from === "first") return 0;
	if (from === "last") return total - 1;
	if (from === "center") return (total - 1) / 2;
	const n = Math.floor(from);
	if (n < 0) return 0;
	if (n > total - 1) return total - 1;
	return n;
}

export function stagger(
	value: number | [number, number],
	options: StaggerOptions = {},
): StaggerFn {
	const start = options.start ?? 0;
	const reverse = options.direction === "reverse";

	return (index, total) => {
		if (total <= 0) return start;
		const fromIdx = resolveFromIndex(options.from, total);
		const distance = Math.abs(index - fromIdx);
		const maxDistance = Math.max(fromIdx, total - 1 - fromIdx);
		const norm = maxDistance === 0 ? 0 : distance / maxDistance;
		const signed = reverse ? 1 - norm : norm;

		let delay: number;
		if (Array.isArray(value)) {
			const [a, b] = value;
			delay = a + signed * (b - a);
		} else {
			const effectiveDistance = reverse ? maxDistance - distance : distance;
			delay = effectiveDistance * value;
		}
		return start + delay;
	};
}

export interface GridStaggerOptions extends StaggerOptions {
	grid: [number, number];
	axis?: "x" | "y";
}
function gridOrigin(
	from: StaggerOptions["from"],
	cols: number,
	rows: number,
): { ox: number; oy: number } {
	if (from === undefined || from === "first") return { ox: 0, oy: 0 };
	if (from === "last") return { ox: cols - 1, oy: rows - 1 };
	if (from === "center") return { ox: (cols - 1) / 2, oy: (rows - 1) / 2 };
	const n = Math.floor(from);
	return { ox: n % cols, oy: Math.floor(n / cols) };
}

function axisDistance(
	axis: GridStaggerOptions["axis"],
	dx: number,
	dy: number,
): number {
	if (axis === "x") return Math.abs(dx);
	if (axis === "y") return Math.abs(dy);
	return Math.hypot(dx, dy);
}

function axisMaxDistance(
	axis: GridStaggerOptions["axis"],
	maxX: number,
	maxY: number,
): number {
	if (axis === "x") return maxX;
	if (axis === "y") return maxY;
	return Math.hypot(maxX, maxY);
}

export function staggerGrid(
	value: number | [number, number],
	options: GridStaggerOptions,
): StaggerFn {
	const [cols, rows] = options.grid;
	const reverse = options.direction === "reverse";
	const start = options.start ?? 0;

	return (index, _total) => {
		const fx = index % cols;
		const fy = Math.floor(index / cols);

		const { ox, oy } = gridOrigin(options.from, cols, rows);

		const dx = fx - ox;
		const dy = fy - oy;
		const distance = axisDistance(options.axis, dx, dy);

		const maxX = Math.max(ox, cols - 1 - ox);
		const maxY = Math.max(oy, rows - 1 - oy);
		const maxDistance = axisMaxDistance(options.axis, maxX, maxY);

		const norm = maxDistance === 0 ? 0 : distance / maxDistance;
		const signed = reverse ? 1 - norm : norm;

		let delay: number;
		if (Array.isArray(value)) {
			const [a, b] = value;
			delay = a + signed * (b - a);
		} else {
			delay = distance * value;
		}
		return start + delay;
	};
}
