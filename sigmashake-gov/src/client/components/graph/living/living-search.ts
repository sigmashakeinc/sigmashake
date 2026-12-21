import type { LivingNode, LivingNodeKind } from "./living-graph-model";

export function matchNodes(
	nodes: readonly LivingNode[],
	query: string,
): Set<string> {
	const matched = new Set<string>();
	const q = query.trim().toLowerCase();
	if (!q) return matched;
	for (const n of nodes) {
		if (
			n.label.toLowerCase().includes(q) ||
			n.id.toLowerCase().includes(q) ||
			n.kind.toLowerCase().includes(q)
		) {
			matched.add(n.id);
		}
	}
	return matched;
}

export function isEmphasized(
	node: LivingNode,
	emphasisKinds: ReadonlySet<LivingNodeKind>,
	searchMatches: ReadonlySet<string>,
	searchActive: boolean,
): boolean {
	const searchOk = !searchActive || searchMatches.has(node.id);
	const kindOk = emphasisKinds.size === 0 || emphasisKinds.has(node.kind);
	return searchOk && kindOk;
}

export function toggleKindEmphasis(
	current: ReadonlySet<LivingNodeKind>,
	kind: LivingNodeKind,
): Set<LivingNodeKind> {
	const next = new Set(current);
	if (next.has(kind)) next.delete(kind);
	else next.add(kind);
	return next;
}
