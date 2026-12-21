import type { LivingEdge, LivingNode } from "./living-graph-model";

export interface EnginePoint {
	readonly x: number;
	readonly y: number;
	readonly r: number;
}

export interface LayoutEngine {
	update(
		nodes: readonly LivingNode[],
		edges: readonly LivingEdge[],
		w: number,
		h: number,
		labelHalfWidths?: ReadonlyMap<string, number>,
		dtMs?: number,
	): void;

	get(id: string): EnginePoint | undefined;

	forEach(cb: (id: string, point: EnginePoint) => void): void;

	syntheticCount(id: string): number | undefined;

	reset(): void;
}
