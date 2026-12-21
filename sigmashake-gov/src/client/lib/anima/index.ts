import { linuxHostAnimationThrottled } from "../../components/graph/raf-coordinator";
import {
	spring as buildSpring,
	type Easing,
	resolveEasing,
	type SpringParams,
} from "./easings";
import type { StaggerFn } from "./stagger";

export type AnimTarget =
	| Element
	| NodeList
	| Element[]
	| readonly Element[]
	| string
	| null
	| undefined;

export type DelayFn = (index: number, total: number) => number;

type TweenValue = number | string;

export type TweenSpec = TweenValue | [TweenValue, TweenValue];

export type EasingSpec = Easing | string | { spring: SpringParams };

interface AnimControlProps {
	duration?: number;
	delay?: number | DelayFn | StaggerFn;
	ease?: EasingSpec;
	loop?: boolean | number;
	alternate?: boolean;
	onBegin?: (target: Element, index: number) => void;
	onUpdate?: (progress: number, target: Element, index: number) => void;
	onComplete?: (target: Element, index: number) => void;
}

export type AnimOptions = AnimControlProps & { [key: string]: unknown };

const CONTROL_KEYS = new Set<string>([
	"duration",
	"delay",
	"ease",
	"loop",
	"alternate",
	"onBegin",
	"onUpdate",
	"onComplete",
]);

function coerceTween(v: unknown): TweenSpec | null {
	if (typeof v === "number") return v;
	if (typeof v === "string") return v;
	if (Array.isArray(v) && v.length === 2) {
		const [a, b] = v;
		if (
			(typeof a === "number" || typeof a === "string") &&
			(typeof b === "number" || typeof b === "string")
		) {
			return [a, b];
		}
	}
	return null;
}

export interface AnimHandle {
	cancel(): void;
	finished: Promise<void>;
	readonly done: boolean;
}

function resolveTargets(targets: AnimTarget): Element[] {
	if (!targets) return [];
	if (typeof targets === "string") {
		if (typeof document === "undefined") return [];
		return Array.from(document.querySelectorAll(targets));
	}
	if (targets instanceof Element) return [targets];
	if ("length" in targets) return Array.from(targets as ArrayLike<Element>);
	return [];
}

export function shouldReduceMotion(): boolean {
	if (typeof window === "undefined" || !window.matchMedia) return false;
	return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

const UNIT_RE = /^(-?\d*\.?\d+)([a-z%]*)$/i;

interface ParsedValue {
	value: number;
	unit: string;
}

function parseValue(v: TweenValue): ParsedValue {
	if (typeof v === "number") return { value: v, unit: "" };
	const m = v.trim().match(UNIT_RE);
	if (!m) return { value: 0, unit: "" };
	return { value: parseFloat(m[1]!), unit: m[2] ?? "" };
}

function formatValue(p: ParsedValue): string {
	if (p.unit === "") return `${p.value}`;
	return `${p.value}${p.unit}`;
}

const TRANSFORM_PROPS = new Set([
	"translate",
	"translateX",
	"translateY",
	"translateZ",
	"scale",
	"scaleX",
	"scaleY",
	"scaleZ",
	"rotate",
	"rotateX",
	"rotateY",
	"rotateZ",
	"skew",
	"skewX",
	"skewY",
]);

interface TransformState {
	values: Record<string, ParsedValue>;
}
const transformStore = new WeakMap<Element, TransformState>();

function getTransformState(el: Element): TransformState {
	let s = transformStore.get(el);
	if (!s) {
		s = { values: {} };
		transformStore.set(el, s);
	}
	return s;
}

function composeTransform(state: TransformState): string {
	const parts: string[] = [];
	for (const [prop, pv] of Object.entries(state.values)) {
		const unit =
			pv.unit ||
			(prop.startsWith("rotate") || prop.startsWith("skew")
				? "deg"
				: prop.startsWith("translate")
					? "px"
					: "");
		parts.push(`${prop}(${pv.value}${unit})`);
	}
	return parts.join(" ");
}

function writeProperty(el: Element, prop: string, pv: ParsedValue): void {
	if (TRANSFORM_PROPS.has(prop)) {
		const state = getTransformState(el);
		state.values[prop] = pv;
		(el as HTMLElement).style.transform = composeTransform(state);
		return;
	}
	if (prop === "opacity") {
		(el as HTMLElement).style.opacity = `${pv.value}`;
		return;
	}
	(el as HTMLElement).style.setProperty(prop, formatValue(pv));
}

function readProperty(el: Element, prop: string): ParsedValue {
	if (TRANSFORM_PROPS.has(prop)) {
		const state = getTransformState(el);
		const existing = state.values[prop];
		if (existing) return existing;
		const seed = prop.startsWith("scale") ? 1 : 0;
		return { value: seed, unit: "" };
	}
	const style =
		(el as HTMLElement).style.getPropertyValue(prop) ||
		(typeof window !== "undefined"
			? window.getComputedStyle(el).getPropertyValue(prop)
			: "");
	return parseValue(style || (prop === "opacity" ? "1" : "0"));
}

function lerp(a: number, b: number, t: number): number {
	return a + (b - a) * t;
}

interface PropPlan {
	name: string;
	from: ParsedValue;
	to: ParsedValue;
	ease: Easing;
}

interface TargetPlan {
	el: Element | null;
	index: number;
	props: PropPlan[];
	duration: number;
	delay: number;
}

function resolveDelay(
	d: AnimOptions["delay"],
	index: number,
	total: number,
): number {
	if (d === undefined) return 0;
	if (typeof d === "number") return d;
	return d(index, total);
}

function resolveEase(ease: EasingSpec | undefined): {
	ease: Easing;
	duration: number | null;
} {
	if (ease && typeof ease === "object" && "spring" in ease) {
		const resolved = buildSpring(ease.spring);
		return { ease: resolved.fn, duration: resolved.duration };
	}
	return { ease: resolveEasing(ease), duration: null };
}

interface ActiveAnim {
	target: TargetPlan;
	start: number;
	options: AnimOptions;
	done: boolean;
}

let rafId = 0;
const active = new Set<ActiveAnim>();

function maxLoopsOf(options: AnimOptions): number {
	const loopSpec = options.loop ?? false;
	if (loopSpec === true) return Infinity;
	return typeof loopSpec === "number" ? Math.max(1, loopSpec) : 1;
}

function settleAnimation(
	a: ActiveAnim,
	alternate: boolean,
	maxLoops: number,
): void {
	const { target, options } = a;
	for (const p of target.props) {
		writeProperty(
			target.el!,
			p.name,
			lerp2(p.from, p.to, alternate && maxLoops % 2 === 0 ? 0 : 1),
		);
	}
	options.onUpdate?.(1, target.el!, target.index);
	options.onComplete?.(target.el!, target.index);
	a.done = true;
}

function writeFrame(a: ActiveAnim, rawT: number): void {
	const { target, options } = a;
	for (const p of target.props) {
		const eased = p.ease(Math.max(0, Math.min(1, rawT)));
		if (target.el !== null) {
			writeProperty(target.el, p.name, lerp2(p.from, p.to, eased));
		}
	}
	if (target.el !== null) {
		options.onUpdate?.(rawT, target.el, target.index);
	}
}

function advanceAnimation(a: ActiveAnim, now: number): void {
	if (a.done) return;
	if (now < a.start) return;
	const { target, options } = a;
	const elapsed = now - a.start;
	const dur = Math.max(1, target.duration);

	const alternate = options.alternate === true;
	const maxLoops = maxLoopsOf(options);

	const loopIndex = Math.floor(elapsed / dur);
	const loopT = (elapsed - loopIndex * dur) / dur;
	const reversed = alternate && loopIndex % 2 === 1;
	const rawT = reversed ? 1 - loopT : loopT;

	if (loopIndex >= maxLoops) {
		settleAnimation(a, alternate, maxLoops);
		return;
	}
	writeFrame(a, rawT);
}

function tick(now: number): void {
	for (const a of active) advanceAnimation(a, now);

	for (const a of [...active]) if (a.done) active.delete(a);

	if (active.size === 0) {
		rafId = 0;
		return;
	}
	rafId = requestAnimationFrame(tick);
}

function lerp2(from: ParsedValue, to: ParsedValue, t: number): ParsedValue {
	const unit = from.unit || to.unit;
	return { value: lerp(from.value, to.value, t), unit };
}

function ensureRaf(): void {
	if (rafId !== 0) return;
	if (typeof requestAnimationFrame === "undefined") return;
	rafId = requestAnimationFrame(tick);
}

interface PlanCtx {
	options: AnimOptions;
	propNames: string[];
	total: number;
	defaultEase: Easing;
	requestedDuration: number;
}

function planTarget(el: Element, index: number, ctx: PlanCtx): TargetPlan {
	const { options } = ctx;
	const plans: PropPlan[] = [];
	for (const name of ctx.propNames) {
		const raw = options[name];
		if (raw === undefined) continue;
		const spec = coerceTween(raw);
		if (spec === null) continue;
		let from: ParsedValue;
		let to: ParsedValue;
		if (Array.isArray(spec)) {
			from = parseValue(spec[0]);
			to = parseValue(spec[1]);
		} else {
			from = readProperty(el, name);
			to = parseValue(spec);
		}
		plans.push({ name, from, to, ease: ctx.defaultEase });
	}
	const delay = resolveDelay(options.delay, index, ctx.total);
	return {
		el,
		index,
		props: plans,
		duration: ctx.requestedDuration,
		delay,
	};
}

function playReducedMotion(
	el: Element,
	index: number,
	plan: TargetPlan,
	options: AnimOptions,
): Promise<void> {
	for (const p of plan.props) {
		writeProperty(el, p.name, p.to);
	}
	options.onUpdate?.(1, el, index);
	options.onComplete?.(el, index);
	return Promise.resolve();
}

function startTarget(
	el: Element,
	plan: TargetPlan,
	animStart: number,
	options: AnimOptions,
	handles: ActiveAnim[],
): Promise<void> {
	for (const p of plan.props) {
		writeProperty(el, p.name, p.from);
	}

	const entry: ActiveAnim = {
		target: plan,
		start: animStart,
		options,
		done: false,
	};
	handles.push(entry);
	active.add(entry);

	return new Promise<void>((resolve) => {
		const originalComplete = options.onComplete;
		const wrapped: NonNullable<AnimOptions["onComplete"]> = (target, idx) => {
			try {
				originalComplete?.(target, idx);
			} finally {
				resolve();
			}
		};
		entry.options = { ...options, onComplete: wrapped };
	});
}

function makeAnimHandle(
	handles: ActiveAnim[],
	finished: Promise<void>,
): AnimHandle {
	let cancelled = false;
	return {
		cancel() {
			if (cancelled) return;
			cancelled = true;
			for (const h of handles) {
				h.done = true;
				active.delete(h);
			}
		},
		finished,
		get done() {
			return cancelled || handles.every((h) => h.done);
		},
	};
}

export function animate(targets: AnimTarget, options: AnimOptions): AnimHandle {
	const els = resolveTargets(targets);

	const { ease: defaultEase, duration: springDuration } = resolveEase(
		options.ease,
	);
	const ctx: PlanCtx = {
		options,
		propNames: Object.keys(options).filter((k) => !CONTROL_KEYS.has(k)),
		total: els.length,
		defaultEase,
		requestedDuration: options.duration ?? springDuration ?? 400,
	};
	const reduced = shouldReduceMotion() || linuxHostAnimationThrottled();

	const handles: ActiveAnim[] = [];
	const finishedPromises: Array<Promise<void>> = [];

	const startNow =
		typeof performance !== "undefined" ? performance.now() : Date.now();

	if (els.length === 0) {
		return {
			cancel: () => {},
			finished: Promise.resolve(),
			get done() {
				return true;
			},
		};
	}

	for (let i = 0; i < els.length; i++) {
		const el = els[i]!;
		const plan = planTarget(el, i, ctx);
		const animStart = startNow + plan.delay;

		options.onBegin?.(el, i);

		finishedPromises.push(
			reduced
				? playReducedMotion(el, i, plan, options)
				: startTarget(el, plan, animStart, options, handles),
		);
	}

	ensureRaf();

	const finished = Promise.all(finishedPromises).then(() => undefined);
	return makeAnimHandle(handles, finished);
}

export type { Easing, SpringParams } from "./easings";
export {
	cubicBezier,
	outBack,
	outBounce,
	outElastic,
	resolveEasing,
	spring,
} from "./easings";
export type { StaggerFn, StaggerOptions } from "./stagger";
export { stagger, staggerGrid } from "./stagger";
export { createTimeline } from "./timeline";
export type { Timer, TimerOptions } from "./timer";
export { createTimer } from "./timer";
