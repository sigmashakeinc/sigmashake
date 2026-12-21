import { type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from "react";

export const WIDTH_KEY = "ssg.ruleInbox.listWidth";

export const MIN_WIDTH = 300;
export const MAX_WIDTH = 520;
export const DEFAULT_WIDTH = 380;
const STEP = 24;
const PAGE = 120;

export function clampWidth(value: number): number {
	return Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, Math.round(value)));
}

export function parseWidth(raw: string | null): number | null {
	if (raw === null || raw.trim() === "") return null;
	const value = Number(raw);
	return Number.isFinite(value) && value > 0 ? value : null;
}

export function keyTarget(key: string, current: number): number | null {
	switch (key) {
		case "ArrowRight":
			return current + STEP;
		case "ArrowLeft":
			return current - STEP;
		case "PageUp":
			return current + PAGE;
		case "PageDown":
			return current - PAGE;
		case "Home":
			return MIN_WIDTH;
		case "End":
			return MAX_WIDTH;
		default:
			return null;
	}
}

export function readStored(key: string): string | null {
	try {
		return localStorage.getItem(key);
	} catch {
		return null;
	}
}

export function writeStored(key: string, value: string): void {
	try {
		localStorage.setItem(key, value);
	} catch {
	}
}

export interface ResizablePanel {
	readonly width: number;
	readonly onKeyDown: (event: KeyboardEvent<HTMLElement>) => void;
	readonly onPointerDown: (event: PointerEvent<HTMLElement>) => void;
	readonly onPointerMove: (event: PointerEvent<HTMLElement>) => void;
	readonly onPointerEnd: () => void;
}

export function useResizablePanel(): ResizablePanel {
	const [width, setWidth] = useState<number>(() => clampWidth(parseWidth(readStored(WIDTH_KEY)) ?? DEFAULT_WIDTH));
	const drag = useRef<{ x: number; start: number } | null>(null);
	useEffect(() => {
		if (width !== DEFAULT_WIDTH || readStored(WIDTH_KEY) !== null) writeStored(WIDTH_KEY, String(width));
	}, [width]);
	return {
		width,
		onKeyDown(event) {
			const next = keyTarget(event.key, width);
			if (next === null) return;
			event.preventDefault();
			setWidth(clampWidth(next));
		},
		onPointerDown(event) {
			if (event.button !== 0) return;
			event.currentTarget.setPointerCapture?.(event.pointerId);
			drag.current = { x: event.clientX, start: width };
		},
		onPointerMove(event) {
			const d = drag.current;
			if (d !== null) setWidth(clampWidth(d.start + event.clientX - d.x));
		},
		onPointerEnd() {
			drag.current = null;
		},
	};
}
