import { useCallback, useEffect, useRef } from "react";
import { animate, shouldReduceMotion, stagger } from "../lib/anima";
import { after } from "../lib/timers";

function forceReveal(el: HTMLElement): void {
	el.style.opacity = "1";
	el.style.transform = "";
	el.style.willChange = "";
}

interface RevealSettings {
	staggerMs: number | undefined;
	maxStaggerMs: number | undefined;
	durationMs: number | undefined;
	translateY: number | undefined;
	from: "first" | "last" | "center" | undefined;
}

export interface UseRevealOptions {
	staggerMs?: number;
	maxStaggerMs?: number;
	durationMs?: number;
	translateY?: number;
	from?: "first" | "last" | "center";
}

function showNodesAtOnce(nodes: NodeListOf<HTMLElement>): void {
	nodes.forEach((n) => {
		n.style.opacity = "1";
		n.style.transform = "";
	});
}

function primeNodes(nodes: NodeListOf<HTMLElement>, dy: number): void {
	nodes.forEach((n) => {
		n.style.opacity = "0";
		n.style.transform = `translateY(${dy}px)`;
		n.style.willChange = "transform, opacity";
	});
}

function settleRevealed(target: Element): void {
	const el = target as HTMLElement;
	el.style.willChange = "";
	el.style.transform = "";
}

function playReveal(
	nodes: NodeListOf<HTMLElement>,
	settings: RevealSettings,
): void {
	if (shouldReduceMotion()) {
		showNodesAtOnce(nodes);
		return;
	}

	const stagBase = settings.staggerMs ?? 40;
	const stagMax = settings.maxStaggerMs ?? 320;
	const effective = Math.min(stagBase, Math.max(10, stagMax / nodes.length));
	const dy = settings.translateY ?? 14;
	const dur = settings.durationMs ?? 520;
	const from = settings.from ?? "center";

	primeNodes(nodes, dy);

	animate(Array.from(nodes), {
		opacity: [0, 1],
		translateY: [dy, 0],
		duration: dur,
		ease: "outBack(1.2)",
		delay: stagger(effective, { from }),
		onComplete: settleRevealed,
	});
}

function isInViewport(host: HTMLElement): boolean {
	const rect = host.getBoundingClientRect();
	return (
		rect.top < (window.innerHeight || document.documentElement.clientHeight) &&
		rect.bottom > 0
	);
}

interface RevealWatchSettings {
	translateY: number | undefined;
	durationMs: number | undefined;
	maxStaggerMs: number | undefined;
}

function watchReveal(
	host: HTMLElement,
	play: () => void,
	playedRef: { current: boolean },
	settings: RevealWatchSettings,
): (() => void) | undefined {
	if (typeof IntersectionObserver === "undefined") {
		play();
		return;
	}

	let disposed = false;
	const io = new IntersectionObserver(
		(entries) => {
			for (const e of entries) {
				if (e.isIntersecting && !disposed) {
					play();
					io.disconnect();
					return;
				}
			}
		},
		{ threshold: 0, rootMargin: "0px 0px 200px 0px" },
	);
	io.observe(host);

	const primeTargets = host.querySelectorAll<HTMLElement>("[data-reveal]");
	if (!shouldReduceMotion()) {
		const dy = settings.translateY ?? 14;
		primeTargets.forEach((n) => {
			n.style.opacity = "0";
			n.style.transform = `translateY(${dy}px)`;
		});
	}

	if (isInViewport(host)) {
		play();
		io.disconnect();
	}

	const safetyMs =
		(settings.durationMs ?? 520) + (settings.maxStaggerMs ?? 320) + 400;
	const cancelSafety = after(safetyMs, () => {
		if (disposed || playedRef.current) return;
		playedRef.current = true;
		io.disconnect();
		const stuck = host.querySelectorAll<HTMLElement>("[data-reveal]");
		stuck.forEach(forceReveal);
	});

	return () => {
		disposed = true;
		io.disconnect();
		cancelSafety();
	};
}

export function useReveal<T extends HTMLElement>(
	options: UseRevealOptions = {},
) {
	const ref = useRef<T | null>(null);
	const playedRef = useRef(false);

	const play = useCallback(() => {
		if (playedRef.current) return;
		const host = ref.current;
		if (!host) return;
		const nodes = host.querySelectorAll<HTMLElement>("[data-reveal]");
		if (nodes.length === 0) return;
		playedRef.current = true;
		playReveal(nodes, {
			staggerMs: options.staggerMs,
			maxStaggerMs: options.maxStaggerMs,
			durationMs: options.durationMs,
			translateY: options.translateY,
			from: options.from,
		});
	}, [
		options.staggerMs,
		options.maxStaggerMs,
		options.durationMs,
		options.translateY,
		options.from,
	]);

	useEffect(() => {
		const host = ref.current;
		if (!host) return;
		return watchReveal(host, play, playedRef, {
			translateY: options.translateY,
			durationMs: options.durationMs,
			maxStaggerMs: options.maxStaggerMs,
		});
	}, [play, options.translateY, options.durationMs, options.maxStaggerMs]);

	return ref;
}
