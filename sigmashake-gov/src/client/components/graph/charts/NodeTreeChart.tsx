import { memo, useMemo } from "react";
import type { EvalBurst } from "../../../core/eval-burst";
import { sessionKeyOf } from "../types";
import { DECISION_COLOR } from "../../ui/tone";
import { buildTreeModel, type TreeNode } from "./chart-data";

export interface NodeTreeChartProps {
	bursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	labelDensity?: "normal" | "large";
}

function nodeColor(n: TreeNode): string {
	if (n.depth === 0) return "var(--color-surface-2)";
	return DECISION_COLOR[n.decision ?? "shadow"] ?? "var(--ds-decision-shadow)";
}

function isSelectedNode(n: TreeNode, selectedId: string | null): boolean {
	return n.burstId != null && selectedId != null && selectedId === n.burstId;
}

function TreeEdge({
	node: n,
	byId,
	selectedId,
}: {
	node: TreeNode;
	byId: ReadonlyMap<string, TreeNode>;
	selectedId: string | null;
}): React.ReactElement | null {
	if (n.parent == null) return null;
	const p = byId.get(n.parent);
	if (!p) return null;
	const sel = isSelectedNode(n, selectedId);
	return (
		<line
			x1={p.x * 100}
			y1={p.y * 100}
			x2={n.x * 100}
			y2={n.y * 100}
			stroke={sel ? "var(--ds-decision-force)" : "var(--ds-border-subtle)"}
			strokeWidth={sel ? 1.6 : 0.8}
			vectorEffect="non-scaling-stroke"
		/>
	);
}

function treeNodeClass(n: TreeNode, sel: boolean): string {
	const shape =
		n.depth === 2
			? "rounded-full"
			: "rounded border border-[color:color-mix(in_srgb,var(--ss-brand-on)_30%,transparent)]";
	const cursor = n.burstId ? "cursor-pointer" : "cursor-default";
	const ring = sel ? "z-10 ring-2 ring-[var(--ds-decision-force)]" : "";
	return `absolute flex -translate-x-1/2 -translate-y-1/2 items-center justify-center overflow-hidden ${shape} ${cursor} ${ring}`;
}

function treeNodeStyle(n: TreeNode, large: boolean): React.CSSProperties {
	const dotSize = large ? 12 : 9;
	return {
		left: `${n.x * 100}%`,
		top: `${n.y * 100}%`,
		background: nodeColor(n),
		...(n.depth === 2
			? { width: dotSize, height: dotSize }
			: { maxWidth: "26%", padding: "2px 6px" }),
	};
}

function TreeNodeButton({
	node: n,
	selectedId,
	large,
	onPick,
}: {
	node: TreeNode;
	selectedId: string | null;
	large: boolean;
	onPick(n: TreeNode, e: React.MouseEvent): void;
}): React.ReactElement {
	const isLeaf = n.depth === 2;
	const sel = isSelectedNode(n, selectedId);
	return (
		<button
			type="button"
			onClick={(e) => onPick(n, e)}
			title={`${n.label} · ${n.value} call${n.value === 1 ? "" : "s"}`}
			className={treeNodeClass(n, sel)}
			style={treeNodeStyle(n, large)}
		>
			{!isLeaf && (
				<span
					className={`truncate font-mono ${
						large ? "text-[11px]" : "text-[9px]"
					} ${
						n.depth === 0 ? "text-[var(--color-fg-1)]" : "text-[var(--ss-brand-on)]"
					}`}
				>
					{n.depth === 0 ? n.label : `${n.label} · ${n.value}`}
				</span>
			)}
		</button>
	);
}

export const NodeTreeChart = memo(function NodeTreeChart({
	bursts,
	selectedId,
	onSelect,
	labelDensity = "normal",
}: NodeTreeChartProps): React.ReactElement {
	const large = labelDensity === "large";
	const rootName = useMemo(
		() => (bursts.length > 0 ? sessionKeyOf(bursts[0]!) : "session"),
		[bursts],
	);
	const model = useMemo(
		() => buildTreeModel(bursts, rootName),
		[bursts, rootName],
	);

	if (bursts.length === 0 || model.nodes.length <= 1) {
		return (
			<div className="flex h-full items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)]">
				no tool calls in window
			</div>
		);
	}

	const byId = new Map<string, TreeNode>();
	for (const n of model.nodes) byId.set(n.id, n);

	const handlePick = (n: TreeNode, e: React.MouseEvent): void => {
		if (n.burstId) onSelect(n.burstId, { x: e.clientX, y: e.clientY });
	};

	return (
		<div className="flex h-full flex-col overflow-hidden p-2">
			<div
				className={`mb-1 flex shrink-0 items-center justify-between font-mono uppercase tracking-wider ${
					large ? "text-[11px]" : "text-[10px]"
				} text-[var(--color-fg-4)]`}
			>
				<span>tree · root → tool → decision</span>
				<span className="normal-case tracking-normal">
					{model.nodes.length} nodes
				</span>
			</div>
			<div className="relative min-h-0 flex-1">
				<svg
					className="pointer-events-none absolute inset-0 h-full w-full"
					viewBox="0 0 100 100"
					preserveAspectRatio="none"
					aria-hidden="true"
				>
					{model.nodes.map((n) => (
						<TreeEdge key={`e-${n.id}`} node={n} byId={byId} selectedId={selectedId} />
					))}
				</svg>
				{model.nodes.map((n) => (
					<TreeNodeButton
						key={n.id}
						node={n}
						selectedId={selectedId}
						large={large}
						onPick={handlePick}
					/>
				))}
			</div>
		</div>
	);
});
