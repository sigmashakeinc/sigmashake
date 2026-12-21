import { useEffect } from "react";
import { PERF_CAPTURE_EVENT, startPerfMonitor } from "../lib/perfMonitor";
import { sseStoreOnPerfCapture, sseStoreRegister } from "./sseStore";

export interface PagePerfMonitorDeps {
	readonly register: (names: ReadonlyArray<string>) => () => void;
	readonly onCapture: typeof sseStoreOnPerfCapture;
	readonly start: typeof startPerfMonitor;
}

const LIVE_DEPS: PagePerfMonitorDeps = {
	register: sseStoreRegister,
	onCapture: sseStoreOnPerfCapture,
	start: startPerfMonitor,
};

export function startPagePerfMonitor(deps: PagePerfMonitorDeps = LIVE_DEPS): () => void {
	const release = deps.register([PERF_CAPTURE_EVENT]);
	const stop = deps.start((onData) => deps.onCapture(onData));
	return () => {
		stop();
		release();
	};
}

export function usePerfMonitor(): void {
	useEffect(() => startPagePerfMonitor(), []);
}
