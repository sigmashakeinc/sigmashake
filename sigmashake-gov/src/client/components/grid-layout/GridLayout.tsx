import { useCallback, useMemo, useRef } from "react";
import { moveAndCompact } from "./collision";
import { GridPanel } from "./GridPanel";
import type { PanelId, PanelLayout } from "./types";
import { type CommitPayload, useDragResize } from "./useDragResize";

interface GridLayoutProps {
	panels: PanelLayout[];
	isEditing: boolean;
	renderers: Partial<Record<PanelId, () => React.ReactNode>>;
	onPanelsChange: (panels: PanelLayout[]) => void;
	onRemovePanel: (id: PanelId) => void;
}

export function GridLayout({
	panels,
	isEditing,
	renderers,
	onPanelsChange,
	onRemovePanel,
}: GridLayoutProps) {
	const gridRef = useRef<HTMLDivElement | null>(null);
	const panelsRef = useRef(panels);
	panelsRef.current = panels;

	const panelMap = useMemo(() => {
		const m = new Map<PanelId, PanelLayout>();
		for (const p of panels) m.set(p.id, p);
		return m;
	}, [panels]);

	const getPanel = useCallback((id: PanelId) => panelMap.get(id), [panelMap]);

	const onCommit = useCallback(
		(payload: CommitPayload) => {
			const current = panelsRef.current;
			const { panels: next } = moveAndCompact(current, payload.id, {
				x: payload.x,
				y: payload.y,
				w: payload.w,
				h: payload.h,
			});
			onPanelsChange(next);
		},
		[onPanelsChange],
	);

	const drag = useDragResize({
		gridRef,
		getPanel,
		onCommit,
		enabled: isEditing,
	});

	const canRemove = panels.length > 1;

	return (
		<div
			ref={gridRef}
			className={`grid-layout ${isEditing ? "grid-layout--editing" : ""}`}
			aria-live={isEditing ? "polite" : undefined}
		>
			{panels.map((p) => (
				<GridPanel
					key={p.id}
					panel={p}
					isEditing={isEditing}
					drag={drag}
					onRemove={onRemovePanel}
					canRemove={canRemove}
				>
					{renderers[p.id]?.()}
				</GridPanel>
			))}
		</div>
	);
}
