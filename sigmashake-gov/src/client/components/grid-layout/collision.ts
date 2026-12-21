import type { PanelLayout } from "./types";

export function doRectsOverlap(a: PanelLayout, b: PanelLayout): boolean {
	return (
		a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y
	);
}

function clone(p: PanelLayout): PanelLayout {
	return { id: p.id, x: p.x, y: p.y, w: p.w, h: p.h };
}

function comparePanelOrder(a: PanelLayout, b: PanelLayout): number {
	if (a.y !== b.y) return a.y - b.y;
	if (a.x !== b.x) return a.x - b.x;
	return a.id.localeCompare(b.id);
}

function pushBelowOverlaps(p: PanelLayout, placedRects: readonly PanelLayout[]): boolean {
	let pushed = false;
	for (const placed of placedRects) {
		if (!doRectsOverlap(p, placed)) continue;
		const newY = placed.y + placed.h;
		if (newY > p.y) {
			p.y = newY;
			pushed = true;
		}
	}
	return pushed;
}

export function pushDown(
	moved: PanelLayout,
	others: readonly PanelLayout[],
): PanelLayout[] {
	const result: PanelLayout[] = [clone(moved)];
	const queue: PanelLayout[] = others.map(clone);
	queue.sort((a, b) => (a.y !== b.y ? a.y - b.y : a.x - b.x));

	for (const p of queue) {
		let pushed = true;
		while (pushed) pushed = pushBelowOverlaps(p, result);
		result.push(p);
	}
	return result;
}

function separate(
	a: PanelLayout,
	b: PanelLayout,
	i: number,
	j: number,
	rank: Map<PanelLayout["id"], number>,
): boolean {
	if (!doRectsOverlap(a, b)) return false;
	const aRank = rank.get(a.id) ?? i;
	const bRank = rank.get(b.id) ?? j;
	const mover = aRank > bRank ? a : b;
	const anchor = mover === a ? b : a;
	const y = anchor.y + anchor.h;
	if (y <= mover.y) return false;
	mover.y = y;
	return true;
}

function compactPass(
	next: PanelLayout[],
	rank: Map<PanelLayout["id"], number>,
): boolean {
	let changed = false;
	for (let i = 0; i < next.length; i++) {
		for (let j = i + 1; j < next.length; j++) {
			if (separate(next[i]!, next[j]!, i, j, rank)) changed = true;
		}
	}
	return changed;
}

export function compact(panels: readonly PanelLayout[]): PanelLayout[] {
	if (panels.length === 0) return [];
	const next = [...panels].map(clone).sort(comparePanelOrder);
	const rank = new Map<PanelLayout["id"], number>();
	next.forEach((panel, index) => rank.set(panel.id, index));
	const maxPasses = Math.max(1, next.length * next.length);

	for (let pass = 0; pass < maxPasses; pass++) {
		if (!compactPass(next, rank)) break;
	}
	return next.sort(comparePanelOrder);
}

export interface MoveResult {
	panels: PanelLayout[];
}

export function moveAndCompact(
	panels: readonly PanelLayout[],
	id: PanelLayout["id"],
	target: Pick<PanelLayout, "x" | "y" | "w" | "h">,
): MoveResult {
	const idx = panels.findIndex((p) => p.id === id);
	if (idx === -1) return { panels: panels.map(clone) };
	const moved: PanelLayout = {
		id: panels[idx]!.id,
		x: target.x,
		y: target.y,
		w: target.w,
		h: target.h,
	};
	const others = panels.filter((_, i) => i !== idx);
	const pushed = pushDown(moved, others);
	const byId = new Map(pushed.map((p) => [p.id, p]));
	const reordered = panels.map((p) => byId.get(p.id)!).filter(Boolean);
	return { panels: compact(reordered) };
}
