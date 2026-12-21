import { useEffect, useRef, useState } from "react";
import { shouldReduceMotion } from "../../lib/anima";
import { cubic, type Easing, quart, spring } from "../../lib/anima/easings";
import { cn } from "../../lib/utils";
import { linuxHostAnimationThrottled } from "../graph/raf-coordinator";

type CurveName = "cubic" | "quart" | "spring";

interface LiveCounterProps {
	value: number;
	duration?: number;
	format?: ((n: number) => string) | undefined;
	className?: string;
	curve?: CurveName;
}

const PULSE_GLOW = "color-mix(in srgb, var(--ds-text-primary) 55%, transparent)";
const PULSE_CLEAR = "color-mix(in srgb, var(--ds-text-primary) 0%, transparent)";

function pulseAllowed(): boolean {
	return document.documentElement.dataset.theme !== "contrast";
}

let groupedFormat: Intl.NumberFormat | undefined;
const defaultFormat = (n: number) => {
	groupedFormat ??= new Intl.NumberFormat(undefined, { useGrouping: true });
	return groupedFormat.format(Math.max(0, Math.round(n)));
};

function buildCurve(
	curve: CurveName,
	duration: number,
): { ease: Easing; durationMs: number } {
	if (curve === "spring") {
		const s = spring();
		return { ease: s.fn, durationMs: s.duration };
	}
	if (curve === "quart") return { ease: quart.out, durationMs: duration };
	return { ease: cubic.out, durationMs: duration };
}

interface CounterRefs {
	fromRef: React.MutableRefObject<number>;
	targetRef: React.MutableRefObject<number>;
	startRef: React.MutableRefObject<number>;
	frameRef: React.MutableRefObject<number | null>;
	shownRef: React.MutableRefObject<number>;
}

function adoptValue(
	refs: CounterRefs,
	setDisplay: (n: number) => void,
	value: number,
): void {
	refs.targetRef.current = value;
	refs.fromRef.current = value;
	refs.shownRef.current = value;
	setDisplay(value);
}

function firePulse(el: HTMLElement): void {
	for (const anim of el.getAnimations()) {
		if (anim.id === "lc-value-pulse") anim.cancel();
	}
	const pulse = el.animate(
		[
			{ textShadow: `0 0 0 ${PULSE_CLEAR}` },
			{ textShadow: `0 0 10px ${PULSE_GLOW}`, offset: 0.2 },
			{ textShadow: `0 0 0 ${PULSE_CLEAR}` },
		],
		{ duration: 520, easing: "ease-out" },
	);
	pulse.id = "lc-value-pulse";
}

function startTween(
	refs: CounterRefs,
	setDisplay: (n: number) => void,
	ease: Easing,
	durationMs: number,
): void {
	const tick = (now: number) => {
		const t = Math.min(1, (now - refs.startRef.current) / durationMs);
		const eased = ease(t);
		const next =
			refs.fromRef.current +
			(refs.targetRef.current - refs.fromRef.current) * eased;
		refs.shownRef.current = next;
		setDisplay(next);
		if (t < 1) {
			refs.frameRef.current = requestAnimationFrame(tick);
		} else {
			refs.frameRef.current = null;
		}
	};
	refs.frameRef.current = requestAnimationFrame(tick);
}

function cancelTween(frameRef: CounterRefs["frameRef"]): void {
	if (frameRef.current !== null) {
		cancelAnimationFrame(frameRef.current);
		frameRef.current = null;
	}
}

export function LiveCounter({
	value,
	duration = 320,
	format = defaultFormat,
	className,
	curve = "cubic",
}: LiveCounterProps) {
	const [display, setDisplay] = useState(value);
	const fromRef = useRef(value);
	const targetRef = useRef(value);
	const startRef = useRef(0);
	const frameRef = useRef<number | null>(null);
	const shownRef = useRef(value);
	const reduced = useRef(shouldReduceMotion());
	const spanRef = useRef<HTMLSpanElement | null>(null);
	const settledRef = useRef(false);

	useEffect(() => {
		if (targetRef.current === value) return;
		const refs: CounterRefs = {
			fromRef,
			targetRef,
			startRef,
			frameRef,
			shownRef,
		};

		if (!settledRef.current) {
			settledRef.current = true;
			adoptValue(refs, setDisplay, value);
			return;
		}

		const hostThrottled = linuxHostAnimationThrottled();

		const el = spanRef.current;
		if (el && !reduced.current && !hostThrottled && pulseAllowed()) firePulse(el);

		if (reduced.current || hostThrottled) {
			adoptValue(refs, setDisplay, value);
			return;
		}

		fromRef.current = shownRef.current;
		targetRef.current = value;
		startRef.current = performance.now();

		cancelTween(frameRef);

		const { ease, durationMs } = buildCurve(curve, duration);
		startTween(refs, setDisplay, ease, durationMs);

		return () => cancelTween(frameRef);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [value, duration, curve]);

	return (
		<span ref={spanRef} className={cn("tabular-nums", className)}>
			{format(display)}
		</span>
	);
}
