export interface BackingCanvasLike {
	width: number;
	height: number;
}

export type BackingResize = "same" | "written";

export function setBackingSize(
	canvas: BackingCanvasLike,
	w: number,
	h: number,
): BackingResize {
	if (canvas.width === w && canvas.height === h) return "same";
	canvas.width = w;
	canvas.height = h;
	return "written";
}
