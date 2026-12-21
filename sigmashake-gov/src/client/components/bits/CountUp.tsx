import {
	useEffect,
	useMemo,
	useRef,
	useState,
	type MutableRefObject,
} from "react";
import { shouldReduceMotion } from "../../lib/anima";
import { spring } from "../../lib/anima/easings";
import { isRouteSwitching } from "../../lib/route-nav";
import { hasRAF } from "./lib/dom-guards";
import { useInViewOnce } from "./lib/use-in-view";
import { after } from "../../lib/timers";

export interface CountUpProps {
	to: number;
	from?: number;
	direction?: "up" | "down";
	delay?: number;
	duration?: number;
	className?: string;
	startWhen?: boolean;
	separator?: string;
	onStart?: () => void;
	onEnd?: () => void;
}

function getDecimalPlaces(num: number): number {
	const str = num.toString();
	if (str.includes(".")) {
		const decimals = str.split(".")[1] ?? "";
		if (parseInt(decimals, 10) !== 0) return decimals.length;
	}
	return 0;
}

export interface CountUpRetweenOptions {
	baseDurationSec: number;
	maxDurationSec?: number;
}

export interface CountUpRetweenPlan {
	from: number;
	to: number;
	durationSec: number;
}

export function planCountUpRetween(
	currentValue: number,
	nextValue: number,
	opts: CountUpRetweenOptions,
): CountUpRetweenPlan | null {
	if (currentValue === nextValue) return null;
	const maxDurationSec = opts.maxDurationSec ?? 0.6;
	return {
		from: currentValue,
		to: nextValue,
		durationSec: Math.min(opts.baseDurationSec, maxDurationSec),
	};
}

interface TweenCtx {
	el: HTMLElement;
	formatValue: (n: number) => string;
	displayedValueRef: MutableRefObject<number>;
	frameRef: MutableRefObject<number | null>;
}

function startSpringTween(
	ctx: TweenCtx,
	fromValue: number,
	toValue: number,
	durationSec: number,
	onDone?: () => void,
): void {
	const { fn: ease, duration: springDurationMs } = spring({
		stiffness: 100 / durationSec,
		damping: 20 + 40 / durationSec,
	});
	const startTime = performance.now();
	const tick = (now: number) => {
		const t = Math.min(1, (now - startTime) / springDurationMs);
		const eased = ease(t);
		const value = fromValue + (toValue - fromValue) * eased;
		ctx.displayedValueRef.current = value;
		ctx.el.textContent = ctx.formatValue(value);
		if (t < 1) {
			ctx.frameRef.current = requestAnimationFrame(tick);
		} else {
			ctx.frameRef.current = null;
			ctx.displayedValueRef.current = toValue;
			ctx.el.textContent = ctx.formatValue(toValue);
			onDone?.();
		}
	};
	ctx.frameRef.current = requestAnimationFrame(tick);
}

function cancelFrame(frameRef: MutableRefObject<number | null>): void {
	if (frameRef.current !== null) {
		cancelAnimationFrame(frameRef.current);
		frameRef.current = null;
	}
}

interface CountUpRefs {
	ref: MutableRefObject<HTMLSpanElement | null>;
	hasAnimatedRef: MutableRefObject<boolean>;
	frameRef: MutableRefObject<number | null>;
	displayedValueRef: MutableRefObject<number>;
	prevTargetRef: MutableRefObject<number | null>;
}

type Formatter = (n: number) => string;

interface RangeOpts {
	from: number;
	to: number;
	direction: "up" | "down";
	duration: number;
}

function useCountFormatter(
	from: number,
	to: number,
	separator: string,
): Formatter {
	const maxDecimals = useMemo(
		() => Math.max(getDecimalPlaces(from), getDecimalPlaces(to)),
		[from, to],
	);

	return useMemo(() => {
		const hasDecimals = maxDecimals > 0;
		const formatter = new Intl.NumberFormat("en-US", {
			useGrouping: !!separator,
			minimumFractionDigits: hasDecimals ? maxDecimals : 0,
			maximumFractionDigits: hasDecimals ? maxDecimals : 0,
		});
		return (latest: number) => {
			const formatted = formatter.format(latest);
			return separator ? formatted.replace(/,/g, separator) : formatted;
		};
	}, [maxDecimals, separator]);
}

function usePreEntrancePaint(
	r: CountUpRefs,
	o: RangeOpts,
	formatValue: Formatter,
) {
	const { from, to, direction } = o;
	useEffect(() => {
		if (r.hasAnimatedRef.current) return;
		const el = r.ref.current;
		if (!el) return;
		const initial = direction === "down" ? to : from;
		r.displayedValueRef.current = initial;
		el.textContent = formatValue(initial);
	}, [from, to, direction, formatValue]);
}

interface EntranceOpts extends RangeOpts {
	isInView: boolean;
	startWhen: boolean;
	delay: number;
	snap: boolean;
	onStart: (() => void) | undefined;
	onEnd: (() => void) | undefined;
}

export function entranceSnapsOnMount(mountedDuringSwitch: boolean): boolean {
	return mountedDuringSwitch;
}

function useEntranceTween(
	r: CountUpRefs,
	o: EntranceOpts,
	formatValue: Formatter,
) {
	const { isInView, startWhen, delay, direction, from, to, duration } = o;
	const { onStart, onEnd, snap } = o;
	useEffect(() => {
		if (!isInView || !startWhen || r.hasAnimatedRef.current) return;
		r.hasAnimatedRef.current = true;
		onStart?.();

		const el = r.ref.current;
		const fromValue = direction === "down" ? to : from;
		const toValue = direction === "down" ? from : to;
		r.prevTargetRef.current = toValue;

		const cancelStart = after(delay * 1000, () => {
			if (snap || shouldReduceMotion() || !el || !hasRAF()) {
				r.displayedValueRef.current = toValue;
				if (el) el.textContent = formatValue(toValue);
				onEnd?.();
				return;
			}
			startSpringTween(
				{
					el,
					formatValue,
					displayedValueRef: r.displayedValueRef,
					frameRef: r.frameRef,
				},
				fromValue,
				toValue,
				duration,
				onEnd,
			);
		});

		return () => {
			cancelStart();
			cancelFrame(r.frameRef);
		};
	}, [isInView, startWhen, delay, direction, from, to, duration, formatValue, onStart, onEnd, snap]);
}

function useRetween(r: CountUpRefs, o: RangeOpts, formatValue: Formatter) {
	const { to, direction, from, duration } = o;
	useEffect(() => {
		if (!r.hasAnimatedRef.current) return;
		const el = r.ref.current;
		if (!el) return;

		const nextTarget = direction === "down" ? from : to;
		if (r.prevTargetRef.current === nextTarget) return;
		r.prevTargetRef.current = nextTarget;

		const plan = planCountUpRetween(r.displayedValueRef.current, nextTarget, {
			baseDurationSec: duration,
		});
		if (!plan) return;

		if (shouldReduceMotion() || !hasRAF()) {
			r.displayedValueRef.current = plan.to;
			el.textContent = formatValue(plan.to);
			return;
		}

		startSpringTween(
			{
				el,
				formatValue,
				displayedValueRef: r.displayedValueRef,
				frameRef: r.frameRef,
			},
			plan.from,
			plan.to,
			plan.durationSec,
		);

		return () => cancelFrame(r.frameRef);
	}, [to, direction, from, duration, formatValue]);
}

export default function CountUp({
	to,
	from = 0,
	direction = "up",
	delay = 0,
	duration = 2,
	className = "",
	startWhen = true,
	separator = "",
	onStart,
	onEnd,
}: CountUpProps) {
	const ref = useRef<HTMLSpanElement>(null);
	const hasAnimatedRef = useRef(false);
	const frameRef = useRef<number | null>(null);
	const displayedValueRef = useRef<number>(direction === "down" ? to : from);
	const prevTargetRef = useRef<number | null>(null);
	const refs: CountUpRefs = {
		ref,
		hasAnimatedRef,
		frameRef,
		displayedValueRef,
		prevTargetRef,
	};
	const range: RangeOpts = { from, to, direction, duration };

	const formatValue = useCountFormatter(from, to, separator);
	const isInView = useInViewOnce(ref, 0, "0px");
	const [mountedDuringSwitch] = useState(() => isRouteSwitching());
	usePreEntrancePaint(refs, range, formatValue);
	useEntranceTween(
		refs,
		{
			...range,
			isInView,
			startWhen,
			delay,
			snap: entranceSnapsOnMount(mountedDuringSwitch),
			onStart,
			onEnd,
		},
		formatValue,
	);
	useRetween(refs, range, formatValue);

	return <span className={className} ref={ref} />;
}
