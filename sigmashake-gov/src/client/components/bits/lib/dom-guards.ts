import {
	detectDesktopHost,
	type DesktopHostKind,
} from "../../../terminal/desktopHost";

export function canUseDOM(): boolean {
	return (
		typeof document !== "undefined" &&
		typeof document.createElement === "function"
	);
}

export function hasResizeObserver(): boolean {
	return typeof ResizeObserver === "function";
}

export function hasIntersectionObserver(): boolean {
	return typeof IntersectionObserver === "function";
}

export function hasMatchMedia(): boolean {
	return (
		typeof window !== "undefined" && typeof window.matchMedia === "function"
	);
}

export function hasRAF(): boolean {
	return (
		typeof requestAnimationFrame === "function" &&
		typeof cancelAnimationFrame === "function"
	);
}

export function hasGetComputedStyle(): boolean {
	return typeof getComputedStyle === "function";
}

export function decorativeMotionAllowed(
	hostOverride?: DesktopHostKind | null,
): boolean {
	if (hasMatchMedia() && window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
		return false;
	}
	const host = hostOverride !== undefined ? hostOverride : detectDesktopHost();
	return host !== "linux";
}

export function getCanvas2DContext(
	canvas: HTMLCanvasElement | null | undefined,
	options?: CanvasRenderingContext2DSettings,
): CanvasRenderingContext2D | null {
	if (!canvas || typeof canvas.getContext !== "function") return null;
	try {
		return canvas.getContext("2d", options);
	} catch {
		return null;
	}
}

const ZERO_RECT = {
	width: 0,
	height: 0,
	top: 0,
	left: 0,
	right: 0,
	bottom: 0,
	x: 0,
	y: 0,
} as const;

export function getBoundingRectSafe(
	el: Element | null | undefined,
): { width: number; height: number; top: number; left: number; right: number; bottom: number; x: number; y: number } {
	if (el && typeof el.getBoundingClientRect === "function") {
		try {
			return el.getBoundingClientRect();
		} catch {
		}
	}
	return ZERO_RECT;
}

export function getComputedStyleSafe(
	el: Element | null | undefined,
): CSSStyleDeclaration | null {
	if (!el || typeof getComputedStyle !== "function") return null;
	try {
		return getComputedStyle(el);
	} catch {
		return null;
	}
}
