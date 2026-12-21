import { useEffect, useState } from "react";
import { after } from "./timers";

export const FIRST_ROWS = 50;
export const ROW_STEP = 75;

export interface ProgressiveOptions {
	first?: number;
	step?: number;
	paused?: () => boolean;
}

function afterNextPaint(run: () => void): () => void {
	if (typeof requestAnimationFrame !== "function") {
		return after(32, run);
	}
	let second = 0;
	const first = requestAnimationFrame(() => {
		second = requestAnimationFrame(run);
	});
	return () => {
		cancelAnimationFrame(first);
		cancelAnimationFrame(second);
	};
}

export function useProgressiveCount(
	total: number,
	options: ProgressiveOptions = {},
): number {
	const { first = FIRST_ROWS, step = ROW_STEP, paused } = options;
	const [count, setCount] = useState(first);
	const shown = Math.min(count, total);
	useEffect(() => {
		if (count > total) {
			setCount(Math.max(first, total));
			return;
		}
		if (count >= total) return;
		let cancel = () => {};
		const wait = () => {
			cancel = afterNextPaint(() => {
				if (paused?.()) wait();
				else setCount((c) => Math.min(c + step, total));
			});
		};
		wait();
		return () => cancel();
	}, [count, total, first, step, paused]);
	return shown;
}
