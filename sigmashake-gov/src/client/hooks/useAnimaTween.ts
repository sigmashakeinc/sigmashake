import { useEffect, useRef, useState } from "react";
import { type AnimHandle, animate, shouldReduceMotion } from "../lib/anima";

interface TweenOptions {
	duration?: number;
	ease?: string;
	epsilon?: number;
}

export function useAnimaTween(target: number, opts: TweenOptions = {}): number {
	const { duration = 240, ease = "outCubic", epsilon = 1e-4 } = opts;
	const [rendered, setRendered] = useState(target);
	const handleRef = useRef<AnimHandle | null>(null);
	const lastTarget = useRef(target);
	const latest = useRef(target);

	useEffect(() => {
		if (Math.abs(target - lastTarget.current) <= epsilon) return;
		const from = latest.current;
		const to = target;
		lastTarget.current = to;

		if (shouldReduceMotion()) {
			latest.current = to;
			setRendered(to);
			return;
		}

		handleRef.current?.cancel();

		const host = document.createElement("div");
		handleRef.current = animate(host, {
			"--v": [from, to],
			duration,
			ease,
			onUpdate: (progress) => {
				const v = from + (to - from) * progress;
				latest.current = v;
				setRendered(v);
			},
			onComplete: () => {
				latest.current = to;
				setRendered(to);
			},
		});

		return () => {
			handleRef.current?.cancel();
		};
	}, [target, duration, ease, epsilon]);

	return rendered;
}
