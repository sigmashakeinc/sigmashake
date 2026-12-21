import { after } from "../timers";
import {
	type AnimHandle,
	type AnimOptions,
	type AnimTarget,
	animate,
} from "./index";

export interface TimelineDefaults {
	duration?: number;
	ease?: AnimOptions["ease"];
	delay?: number;
}

export interface TimelineOptions {
	defaults?: TimelineDefaults;
	onComplete?: () => void;
}

type Position = number | string | undefined;

interface Clip {
	kind: "anim";
	targets: AnimTarget;
	options: AnimOptions;
	start: number;
	end: number;
}
interface Gap {
	kind: "gap";
	start: number;
	end: number;
}
type Entry = Clip | Gap;

export interface Timeline {
	add(targets: AnimTarget, options: AnimOptions, position?: Position): Timeline;
	add(gap: number): Timeline;
	play(): AnimHandle;
	readonly duration: number;
}

function resolvePosition(
	pos: Position,
	cursor: number,
	lastStart: number,
	lastEnd: number,
): number {
	if (pos === undefined) return cursor;
	if (typeof pos === "number") return Math.max(0, pos);
	if (pos === "<" || pos === "<<") return lastStart;
	if (pos === ">") return lastEnd;
	if (pos.startsWith("+=")) {
		const n = parseFloat(pos.slice(2));
		return cursor + (Number.isFinite(n) ? n : 0);
	}
	if (pos.startsWith("-=")) {
		const n = parseFloat(pos.slice(2));
		return Math.max(0, cursor - (Number.isFinite(n) ? n : 0));
	}
	return cursor;
}

function clockNow(): number {
	return typeof performance !== "undefined" ? performance.now() : Date.now();
}

interface TimelineState {
	defaults: TimelineDefaults;
	entries: Entry[];
	cursor: number;
	lastStart: number;
	lastEnd: number;
}

function addGap(st: TimelineState, length: number): void {
	const start = st.cursor;
	const end = start + Math.max(0, length);
	st.entries.push({ kind: "gap", start, end });
	st.cursor = end;
	st.lastStart = start;
	st.lastEnd = end;
}

function mergeDefaults(
	opts: AnimOptions,
	defaults: TimelineDefaults,
): AnimOptions {
	const merged: AnimOptions = { ...opts };
	if (merged.duration === undefined && defaults.duration !== undefined) {
		merged.duration = defaults.duration;
	}
	if (merged.ease === undefined && defaults.ease !== undefined) {
		merged.ease = defaults.ease;
	}
	if (merged.delay === undefined && defaults.delay !== undefined) {
		merged.delay = defaults.delay;
	}
	return merged;
}

function addClip(
	st: TimelineState,
	targets: AnimTarget,
	opts: AnimOptions,
	position: Position,
): void {
	const merged = mergeDefaults(opts, st.defaults);
	const start = resolvePosition(position, st.cursor, st.lastStart, st.lastEnd);
	const duration = merged.duration ?? 400;
	const delay = typeof merged.delay === "number" ? merged.delay : 0;
	const end = start + duration + delay;
	st.entries.push({ kind: "anim", targets, options: merged, start, end });
	st.cursor = Math.max(st.cursor, end);
	st.lastStart = start;
	st.lastEnd = end;
}

function scheduleClips(entries: readonly Entry[]): {
	handles: AnimHandle[];
	pendingTimers: (() => void)[];
} {
	const handles: AnimHandle[] = [];
	const basetime = clockNow();
	const pendingTimers: (() => void)[] = [];

	for (const entry of entries) {
		if (entry.kind === "gap") continue;
		const wait = Math.max(0, basetime + entry.start - clockNow());
		if (wait === 0) {
			handles.push(animate(entry.targets, entry.options));
		} else {
			pendingTimers.push(
				after(wait, () => {
					handles.push(animate(entry.targets, entry.options));
				}),
			);
		}
	}
	return { handles, pendingTimers };
}

function playClips(
	entries: readonly Entry[],
	totalDuration: number,
	options: TimelineOptions,
): AnimHandle {
	const { handles, pendingTimers } = scheduleClips(entries);

	let finishedResolve: () => void = () => {};
	const finished = new Promise<void>((resolve) => {
		finishedResolve = resolve;
	});

	const completeTimer = after(totalDuration, () => {
		options.onComplete?.();
		finishedResolve();
	});
	pendingTimers.push(completeTimer);

	let cancelled = false;
	return {
		cancel() {
			if (cancelled) return;
			cancelled = true;
			for (const cancelTimer of pendingTimers) cancelTimer();
			for (const h of handles) h.cancel();
		},
		finished,
		get done() {
			return cancelled || handles.every((h) => h.done);
		},
	};
}

function entriesDuration(entries: readonly Entry[]): number {
	let max = 0;
	for (const e of entries) if (e.end > max) max = e.end;
	return max;
}

export function createTimeline(options: TimelineOptions = {}): Timeline {
	const st: TimelineState = {
		defaults: options.defaults ?? {},
		entries: [],
		cursor: 0,
		lastStart: 0,
		lastEnd: 0,
	};

	const tl: Timeline = {
		add(
			a: AnimTarget | number,
			b?: AnimOptions,
			position?: Position,
		): Timeline {
			if (typeof a === "number" && b === undefined) {
				addGap(st, a);
			} else {
				addClip(st, a as AnimTarget, b as AnimOptions, position);
			}
			return tl;
		},
		play(): AnimHandle {
			return playClips(st.entries, tl.duration, options);
		},
		get duration() {
			return entriesDuration(st.entries);
		},
	};

	return tl;
}
