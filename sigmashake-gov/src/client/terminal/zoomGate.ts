import { after } from "../lib/timers";
import { setGlowZoomLive } from "./chrome/glowPause";

export const ZOOM_LIVE_ATTR = "data-zoom-live";

export const ZOOM_GATE_TIMEOUT_MS = 2000;

export interface ZoomGateDeps {
	setLive(live: boolean): void;
	setTimer(run: () => void, ms: number): unknown;
	clearTimer(handle: unknown): void;
}

export interface ZoomGate {
	step(pane: object): void;
	end(pane: object): void;
	isLive(): boolean;
}

export function createZoomGate(deps: ZoomGateDeps): ZoomGate {
	const panes = new Set<object>();
	let timer: unknown = null;
	const stopTimer = (): void => {
		if (timer === null) return;
		deps.clearTimer(timer);
		timer = null;
	};
	const finish = (): void => {
		stopTimer();
		panes.clear();
		deps.setLive(false);
	};
	return {
		step(pane) {
			const wasLive = panes.size > 0;
			panes.add(pane);
			stopTimer();
			timer = deps.setTimer(() => {
				timer = null;
				finish();
			}, ZOOM_GATE_TIMEOUT_MS);
			if (!wasLive) deps.setLive(true);
		},
		end(pane) {
			if (!panes.delete(pane)) return;
			if (panes.size === 0) finish();
		},
		isLive: () => panes.size > 0,
	};
}

export interface ZoomRoot {
	setAttribute(name: string, value: string): void;
	removeAttribute(name: string): void;
}

export function applyZoomLive(root: ZoomRoot | null, live: boolean): void {
	if (root) {
		if (live) root.setAttribute(ZOOM_LIVE_ATTR, "");
		else root.removeAttribute(ZOOM_LIVE_ATTR);
	}
	setGlowZoomLive(live);
}

const pageGate = createZoomGate({
	setLive: (live) =>
		applyZoomLive(
			typeof document === "undefined" ? null : document.documentElement,
			live,
		),
	setTimer: (run, ms) => after(ms, run),
	clearTimer: (handle) => (handle as () => void)(),
});

export function noteZoomStep(pane: object): void {
	pageGate.step(pane);
}

export function endZoomPane(pane: object): void {
	pageGate.end(pane);
}

export function isZoomLive(): boolean {
	return pageGate.isLive();
}
