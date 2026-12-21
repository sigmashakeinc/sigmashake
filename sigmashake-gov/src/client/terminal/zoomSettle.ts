import { after } from "../lib/timers";
export const ZOOM_SETTLE_MS = 120;

export interface SettleTimers {
	set(run: () => void, ms: number): unknown;
	clear(handle: unknown): void;
	frame(run: () => void): unknown;
	cancelFrame(handle: unknown): void;
}

const realTimers: SettleTimers = {
	set: (run, ms) => after(ms, run),
	clear: (handle) => (handle as () => void)(),
	frame(run) {
		if (typeof requestAnimationFrame !== "function") {
			run();
			return null;
		}
		return requestAnimationFrame(run);
	},
	cancelFrame(handle) {
		if (typeof cancelAnimationFrame === "function")
			cancelAnimationFrame(handle as number);
	},
};

export interface ZoomSettle {
	restart(run: () => void): void;
	cancel(): void;
	isPending(): boolean;
}

interface FrameJob {
	run: () => void;
	rank: () => number;
}

interface FrameQueue {
	jobs: FrameJob[];
	frame: unknown;
	scheduled: boolean;
}

const frameQueues = new WeakMap<SettleTimers, FrameQueue>();

function frameQueueOf(timers: SettleTimers): FrameQueue {
	let queue = frameQueues.get(timers);
	if (!queue) {
		queue = { jobs: [], frame: null, scheduled: false };
		frameQueues.set(timers, queue);
	}
	return queue;
}

function takeNextJob(jobs: FrameJob[]): FrameJob | undefined {
	let best = -1;
	let bestRank = Number.POSITIVE_INFINITY;
	for (let i = 0; i < jobs.length; i++) {
		const rank = jobs[i]?.rank() ?? Number.POSITIVE_INFINITY;
		if (rank < bestRank) {
			best = i;
			bestRank = rank;
		}
	}
	return best < 0 ? undefined : jobs.splice(best, 1)[0];
}

function scheduleQueueFrame(timers: SettleTimers, queue: FrameQueue): void {
	if (queue.scheduled || queue.jobs.length === 0) return;
	queue.scheduled = true;
	let ran = false;
	const handle = timers.frame(() => {
		ran = true;
		queue.scheduled = false;
		queue.frame = null;
		try {
			takeNextJob(queue.jobs)?.run();
		} finally {
			scheduleQueueFrame(timers, queue);
		}
	});
	if (!ran) queue.frame = handle;
}

function enqueueJob(timers: SettleTimers, job: FrameJob): void {
	const queue = frameQueueOf(timers);
	queue.jobs.push(job);
	scheduleQueueFrame(timers, queue);
}

function dequeueJob(timers: SettleTimers, job: FrameJob): void {
	const queue = frameQueueOf(timers);
	const at = queue.jobs.indexOf(job);
	if (at < 0) return;
	queue.jobs.splice(at, 1);
	if (queue.jobs.length === 0 && queue.scheduled) {
		timers.cancelFrame(queue.frame);
		queue.scheduled = false;
		queue.frame = null;
	}
}

export function createZoomSettle(
	before: () => void,
	timers: SettleTimers = realTimers,
	rank: () => number = () => 0,
): ZoomSettle {
	let timer: unknown = null;
	let job: FrameJob | null = null;
	const cancel = (): void => {
		if (timer !== null) timers.clear(timer);
		timer = null;
		if (job !== null) dequeueJob(timers, job);
		job = null;
	};
	return {
		restart(run) {
			cancel();
			timer = timers.set(() => {
				timer = null;
				const queued: FrameJob = {
					rank,
					run: () => {
						job = null;
						before();
						run();
					},
				};
				job = queued;
				enqueueJob(timers, queued);
			}, ZOOM_SETTLE_MS);
		},
		cancel,
		isPending: () => timer !== null || job !== null,
	};
}

const DPR_MEMBER = "handleDevicePixelRatioChange";

interface RenderServiceLike {
	handleDevicePixelRatioChange: () => void;
	handleCharSizeChanged?: () => void;
}

function isRenderServiceLike(value: unknown): value is RenderServiceLike {
	return (
		typeof value === "object" &&
		value !== null &&
		DPR_MEMBER in value &&
		typeof value.handleDevicePixelRatioChange === "function"
	);
}

function renderServiceOf(term: object): RenderServiceLike | null {
	if (!("_core" in term)) return null;
	const core = term._core;
	if (typeof core !== "object" || core === null || !("_renderService" in core))
		return null;
	const service = core._renderService;
	return isRenderServiceLike(service) ? service : null;
}

export interface DprDefer {
	bind(onDeferred: () => void): void;
	hasPending(): boolean;
	noteAtlasChange(): void;
	flush(): void;
}

const installed = new WeakMap<object, DprDefer>();

export function dprDeferOf(term: object): DprDefer | null {
	return installed.get(term) ?? null;
}

export function installDprDefer(term: object): DprDefer | null {
	const existing = installed.get(term);
	if (existing) return existing;
	const service = renderServiceOf(term);
	if (!service) return null;
	const original = service.handleDevicePixelRatioChange;
	let hook: (() => void) | null = null;
	let pending = false;
	let atlasChanged = false;
	let running = false;
	let handlerAtlasEvents = 0;
	const runOriginal = (): void => {
		const needRebuild = atlasChanged;
		atlasChanged = false;
		handlerAtlasEvents = 0;
		running = true;
		try {
			original.call(service);
		} finally {
			running = false;
		}
		if (needRebuild && handlerAtlasEvents === 0)
			service.handleCharSizeChanged?.();
	};
	const wrapper = (): void => {
		if (hook === null) {
			pending = false;
			runOriginal();
			return;
		}
		pending = true;
		hook();
	};
	if (!Reflect.set(service, DPR_MEMBER, wrapper)) return null;
	const defer: DprDefer = {
		bind(onDeferred) {
			hook = onDeferred;
		},
		hasPending: () => pending,
		noteAtlasChange() {
			if (running) handlerAtlasEvents++;
			else if (pending) atlasChanged = true;
		},
		flush() {
			if (!pending) return;
			pending = false;
			runOriginal();
		},
	};
	installed.set(term, defer);
	return defer;
}
