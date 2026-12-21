function clampDelay(ms: number): number {
	const n = Number(ms);
	return Number.isNaN(n) ? 0 : Math.min(Math.max(0, n), Number.MAX_SAFE_INTEGER);
}

export function after(ms: number, fn: () => void): () => void {
	const clamped = clampDelay(ms);
	if (typeof AbortSignal.timeout !== "function") {
		const id = setInterval(() => {
			clearInterval(id);
			fn();
		}, clamped);
		return () => clearInterval(id);
	}
	const c = new AbortController();
	AbortSignal.timeout(clamped).addEventListener("abort", () => fn(), {
		once: true,
		signal: c.signal,
	});
	return () => c.abort();
}

export function delay(ms: number, signal?: AbortSignal): Promise<void> {
	return new Promise<void>((resolve, reject) => {
		if (signal?.aborted) {
			reject(signal.reason);
			return;
		}
		const onAbort = () => {
			cancel();
			reject(signal?.reason);
		};
		const cancel = after(clampDelay(ms), () => {
			signal?.removeEventListener("abort", onAbort);
			resolve();
		});
		signal?.addEventListener("abort", onAbort, { once: true });
	});
}
