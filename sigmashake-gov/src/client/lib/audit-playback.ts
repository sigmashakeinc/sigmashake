import type { Decision } from "../core/types";
import { isAudioEnabled, playDecisionChime } from "./audio-chimes";
import { after } from "./timers";

const MIN_GAP_MS = 80;

const MAX_GAP_MS = 600;

export interface AuditPlaybackEntry {
	ts_ms: number;
	decision: string;
	tool?: string;
}

export interface AuditPlaybackHandle {
	stop(): void;
	count: number;
}

const NOOP_HANDLE: AuditPlaybackHandle = Object.freeze({
	stop: () => {},
	count: 0,
});

const KNOWN_DECISIONS: ReadonlySet<string> = new Set([
	"allow",
	"block",
	"ask",
	"log",
	"force",
	"shadow",
]);

function compressedGapMs(prev: AuditPlaybackEntry, cur: AuditPlaybackEntry): number {
	const rawGap = Math.max(0, cur.ts_ms - prev.ts_ms);
	const compressed = MIN_GAP_MS + Math.log2(1 + rawGap) * 14;
	return Math.max(MIN_GAP_MS, Math.min(MAX_GAP_MS, compressed));
}

function scheduleChimes(
	entries: readonly AuditPlaybackEntry[],
	state: { cancelled: boolean },
): (() => void)[] {
	const timeouts: (() => void)[] = [];
	let elapsed = 0;
	for (let i = 0; i < entries.length; i++) {
		const cur = entries[i]!;
		if (i > 0) elapsed += compressedGapMs(entries[i - 1]!, cur);
		const decision = KNOWN_DECISIONS.has(cur.decision)
			? (cur.decision as Decision)
			: null;
		if (!decision) continue;
		timeouts.push(
			after(elapsed, () => {
				if (state.cancelled) return;
				playDecisionChime(decision);
			}),
		);
	}
	return timeouts;
}

export function startAuditPlayback(
	entries: readonly AuditPlaybackEntry[],
): AuditPlaybackHandle {
	if (!isAudioEnabled()) return NOOP_HANDLE;
	if (entries.length === 0) return NOOP_HANDLE;

	const state = { cancelled: false };
	const timeouts = scheduleChimes(entries, state);

	return {
		count: timeouts.length,
		stop(): void {
			if (state.cancelled) return;
			state.cancelled = true;
			for (const cancelTimer of timeouts) cancelTimer();
			timeouts.length = 0;
		},
	};
}
