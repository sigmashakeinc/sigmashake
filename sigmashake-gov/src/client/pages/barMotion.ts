import {useEffect, useLayoutEffect, useRef, type RefObject} from "react";
import {
	ANIMATED_LIST_ENTER_MS,
	animatedListEnterFrames,
	animatedListLeaveFrames,
} from "../components/bits/lib/animated-list-motion";

export const FLIP_MS = 200;
export const ENTER_MS = ANIMATED_LIST_ENTER_MS;
export const LEAVE_MS = 140;
export const LEAVE_EASING = "cubic-bezier(0.4, 0, 1, 1)";
export const ENTER_STAGGER_MS = 20;
export const ENTER_STAGGER_LIMIT = 12;
export const FLIP_EASING = "cubic-bezier(0.34, 1.4, 0.64, 1)";
export const ENTER_EASING = "cubic-bezier(0.2, 0, 0, 1)";
export const FLIP_MIN_MOVE_PX = 0.5;
export const FLIP_SELECTOR = "[data-flip]";
export const FLIP_ANIMATION_ID = "bar-flip";
export const ITEM_KEY_PREFIX = "item:";

export interface FlipPoint {
	x: number;
	y: number;
}

export function flipDelta(prev: FlipPoint | undefined, next: FlipPoint): FlipPoint | null {
	if (prev === undefined) return null;
	const x = prev.x - next.x;
	const y = prev.y - next.y;
	if (!Number.isFinite(x) || !Number.isFinite(y)) return null;
	return Math.abs(x) < FLIP_MIN_MOVE_PX && Math.abs(y) < FLIP_MIN_MOVE_PX ? null : {x, y};
}

export function motionAllowed(): boolean {
	if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
	return !window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

export function enterDelay(index: number): number {
	return Math.min(index, ENTER_STAGGER_LIMIT) * ENTER_STAGGER_MS;
}

function runningFlips(el: HTMLElement): Animation[] {
	if (typeof el.getAnimations !== "function") return [];
	return el.getAnimations().filter((animation) => animation.id === FLIP_ANIMATION_ID);
}

interface Measured {
	el: HTMLElement;
	key: string;
	point: FlipPoint;
	width: number;
	height: number;
	parent: Element | null;
	home: Node | null;
}

function flipKey(el: HTMLElement): string {
	return el.getAttribute("data-flip") ?? "";
}

function measure(els: readonly HTMLElement[]): Measured[] {
	const out: Measured[] = [];
	for (const el of els) {
		const key = flipKey(el);
		if (key === "" || (el.offsetWidth === 0 && el.offsetHeight === 0)) continue;
		out.push({
			el,
			key,
			point: {x: el.offsetLeft, y: el.offsetTop},
			width: el.offsetWidth,
			height: el.offsetHeight,
			parent: el.offsetParent ?? null,
			home: el.parentNode,
		});
	}
	return out;
}

function playEnter(el: HTMLElement, delay: number): void {
	el.animate(animatedListEnterFrames(), {duration: ENTER_MS, delay, easing: ENTER_EASING, fill: "backwards"});
}

function playFlip(el: HTMLElement, delta: FlipPoint): void {
	const running = runningFlips(el);
	let from = delta;
	if (running.length > 0) {
		const drawn = el.getBoundingClientRect();
		for (const animation of running) animation.cancel();
		const settled = el.getBoundingClientRect();
		from = {x: drawn.left - settled.left, y: drawn.top - settled.top};
	}
	el.animate([{transform: `translate(${from.x}px, ${from.y}px)`}, {transform: "none"}], {
		duration: FLIP_MS,
		easing: FLIP_EASING,
		id: FLIP_ANIMATION_ID,
	});
}

const lastParent = new WeakMap<Map<string, FlipPoint>, Element | null>();
const lastSeen = new WeakMap<Map<string, FlipPoint>, Map<string, Measured>>();

function seenOf(prev: Map<string, FlipPoint>): Map<string, Measured> {
	const known = lastSeen.get(prev);
	if (known !== undefined) return known;
	const fresh = new Map<string, Measured>();
	lastSeen.set(prev, fresh);
	return fresh;
}

function resetOnParentChange(now: readonly Measured[], prev: Map<string, FlipPoint>): void {
	const first = now[0];
	if (first === undefined) return;
	const parent = first.parent;
	if (lastParent.has(prev) && lastParent.get(prev) !== parent) {
		prev.clear();
		seenOf(prev).clear();
	}
	lastParent.set(prev, parent);
}

function leaveGhost(gone: Measured): HTMLElement | null {
	if (gone.parent === null || typeof gone.el.cloneNode !== "function") return null;
	const ghost = gone.el.cloneNode(true) as HTMLElement;
	if (typeof ghost.animate !== "function") return null;
	for (const name of ["data-flip", "data-bar-handle", "role", "tabindex", "draggable", "aria-pressed"]) ghost.removeAttribute(name);
	ghost.querySelectorAll("[id],[data-bar-handle]").forEach((node) => {
		node.removeAttribute("id");
		node.removeAttribute("data-bar-handle");
	});
	ghost.removeAttribute("id");
	ghost.setAttribute("aria-hidden", "true");
	ghost.setAttribute("inert", "");
	Object.assign(ghost.style, {
		position: "absolute",
		left: `${gone.point.x}px`,
		top: `${gone.point.y}px`,
		width: `${gone.width}px`,
		height: `${gone.height}px`,
		margin: "0",
		pointerEvents: "none",
	});
	return ghost;
}

function playLeave(gone: Measured): void {
	if (gone.home === null || !gone.home.isConnected) return;
	const ghost = leaveGhost(gone);
	if (ghost === null) return;
	gone.home.appendChild(ghost);
	const done = () => ghost.remove();
	const animation = ghost.animate(animatedListLeaveFrames(), {duration: LEAVE_MS, easing: LEAVE_EASING, fill: "forwards"});
	animation.onfinish = done;
	animation.oncancel = done;
}

function playLeaves(seen: ReadonlyMap<string, Measured>, present: ReadonlySet<string>): void {
	for (const [key, gone] of seen) {
		if (key.startsWith(ITEM_KEY_PREFIX) && !present.has(key)) playLeave(gone);
	}
}

function playEntering(el: HTMLElement, index: number): void {
	for (const animation of runningFlips(el)) animation.cancel();
	playEnter(el, enterDelay(index));
}

function playMoved(el: HTMLElement, before: FlipPoint | undefined, point: FlipPoint, seen: boolean): void {
	if (before === undefined) {
		if (seen) playEnter(el, 0);
		return;
	}
	const delta = flipDelta(before, point);
	if (delta !== null) playFlip(el, delta);
}

function playAll(now: readonly Measured[], prev: Map<string, FlipPoint>, enter: boolean, seen: boolean): void {
	now.forEach(({el, key, point}, index) => {
		if (enter) playEntering(el, index);
		else playMoved(el, prev.get(key), point, seen);
	});
}

export function settleBar(root: HTMLElement, prev: Map<string, FlipPoint>, enter: boolean, allowed: boolean): void {
	const els = Array.from(root.querySelectorAll<HTMLElement>(FLIP_SELECTOR));
	const now = measure(els);
	resetOnParentChange(now, prev);
	const seen = prev.size > 0;
	const canAnimate = allowed && now.length > 0 && typeof now[0]?.el.animate === "function";
	if (canAnimate) playAll(now, prev, enter, seen);
	const seenBefore = seenOf(prev);
	if (allowed && !enter) playLeaves(seenBefore, new Set(els.map(flipKey)));
	prev.clear();
	seenBefore.clear();
	for (const measured of now) {
		prev.set(measured.key, measured.point);
		seenBefore.set(measured.key, measured);
	}
}

export function useBarMotion(rootRef: RefObject<HTMLElement | null>, editing: boolean): void {
	const prev = useRef(new Map<string, FlipPoint>());
	const wasEditing = useRef(false);
	useLayoutEffect(() => {
		const root = rootRef.current;
		if (root === null) return;
		settleBar(root, prev.current, editing && !wasEditing.current, motionAllowed());
		wasEditing.current = editing;
	});
	useEffect(() => {
		const root = rootRef.current;
		const host = root?.parentElement ?? root;
		if (root === null || host === null || typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(() => settleBar(root, prev.current, false, motionAllowed()));
		observer.observe(host);
		return () => observer.disconnect();
	}, [rootRef]);
}
