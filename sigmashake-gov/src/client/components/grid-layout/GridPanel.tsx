import { GripHorizontal, X } from "../../lib/icons";
import { memo, useRef } from "react";
import { PANEL_LABELS, type PanelId, type PanelLayout } from "./types";
import type { UseDragResizeReturn } from "./useDragResize";

interface GridPanelProps {
	panel: PanelLayout;
	isEditing: boolean;
	children: React.ReactNode;
	drag: UseDragResizeReturn;
	onRemove?: (id: PanelId) => void;
	canRemove: boolean;
}

function isRemoveKey(
	e: React.KeyboardEvent<HTMLDivElement>,
	isEditing: boolean,
	canRemove: boolean,
): boolean {
	if (!isEditing || !canRemove) return false;
	if (e.key !== "Delete" && e.key !== "Backspace") return false;
	return e.target === e.currentTarget;
}

function editAttrs(
	id: PanelId,
	isEditing: boolean,
	onKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => void,
) {
	if (!isEditing) return {};
	return {
		role: "region",
		"aria-label": PANEL_LABELS[id],
		tabIndex: 0,
		onKeyDown,
	};
}

function ResizeCorner() {
	return (
		<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden>
			<path d="M10 0 L10 10 L0 10 Z" fill="currentColor" fillOpacity="0.4" />
			<path
				d="M3 10 L10 3 M6 10 L10 6 M9 10 L10 9"
				stroke="currentColor"
				strokeWidth="0.8"
				fill="none"
			/>
		</svg>
	);
}

function GridPanelInner({
	panel,
	isEditing,
	children,
	drag,
	onRemove,
	canRemove,
}: GridPanelProps) {
	const ref = useRef<HTMLDivElement | null>(null);

	const style: React.CSSProperties = {
		gridColumn: `${panel.x + 1} / span ${panel.w}`,
		gridRow: `${panel.y + 1} / span ${panel.h}`,
	};

	function handleKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
		if (isRemoveKey(e, isEditing, canRemove)) {
			e.preventDefault();
			onRemove?.(panel.id);
			return;
		}
		drag.onPanelKeyDown(e, panel.id);
	}

	return (
		<div
			ref={ref}
			className={`grid-panel ${isEditing ? "grid-panel--edit" : ""}`}
			style={style}
			{...editAttrs(panel.id, isEditing, handleKeyDown)}
			data-panel-id={panel.id}
		>
			{isEditing && (
				<button
					type="button"
					className="grid-panel__drag-handle"
					title={`Drag ${PANEL_LABELS[panel.id]} (or Arrow keys)`}
					aria-label={`Drag ${PANEL_LABELS[panel.id]}`}
					onPointerDown={(e) => {
						const el = ref.current;
						if (el) drag.onDragPointerDown(e, panel.id, el);
					}}
				>
					<GripHorizontal size={12} strokeWidth={2} />
				</button>
			)}
			{isEditing && canRemove && (
				<button
					type="button"
					className="grid-panel__remove-handle"
					title={`Remove ${PANEL_LABELS[panel.id]}`}
					aria-label={`Remove ${PANEL_LABELS[panel.id]}`}
					onClick={() => onRemove?.(panel.id)}
				>
					<X size={10} strokeWidth={2.5} />
				</button>
			)}
			<div
				className="grid-panel__content"
				data-reveal={isEditing ? undefined : ""}
			>
				{children}
			</div>
			{isEditing && (
				<button
					type="button"
					className="grid-panel__resize-handle"
					title={`Resize ${PANEL_LABELS[panel.id]} (or Shift+Arrow keys)`}
					aria-label={`Resize ${PANEL_LABELS[panel.id]}`}
					onPointerDown={(e) => {
						const el = ref.current;
						if (el) drag.onResizePointerDown(e, panel.id, el);
					}}
				>
					<ResizeCorner />
				</button>
			)}
		</div>
	);
}

export const GridPanel = memo(GridPanelInner);
