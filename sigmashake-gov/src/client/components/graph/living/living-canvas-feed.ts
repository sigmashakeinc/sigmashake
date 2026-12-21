import { type ActionCaption, FX_RECENT_MS, spawnCallFx } from "./living-fx";
import { type EvalBurst } from "../../../core/eval-burst";
import { type LivingCanvasRefs } from "./living-canvas-state";
import { captionForSpawn, type LivingCanvasResolvedProps } from "./living-canvas-shared";
import { LivingGraphModel } from "./living-graph-model";
import { OrganismSystem } from "./organisms";
import { advanceIngestCursor, ingestTail, resetIngestCursor } from "./living-render";
import { burstSelectionId } from "../selection";
import { livingBurstKey, livingFeedLiveOf } from "./useLivingFeed";
import { useCallback, useEffect } from "react";

type SpawnList = ReturnType<LivingGraphModel["ingest"]>;

function ingestTailRows(
	r: LivingCanvasRefs,
	model: LivingGraphModel,
	bugs: OrganismSystem,
	bursts: readonly EvalBurst[],
	now: number,
	showCaption: (next: ActionCaption) => void,
): void {
	const { ingestCursorRef } = r;
	const tail = ingestTail(bursts, ingestCursorRef.current, livingBurstKey);
	if (tail.length === 0) return;
	const spawns = model.ingest(tail, now);
	startSpawnEffects(r, model, bugs, spawns, now, showCaption);
	noteIngestedTail(r, tail, spawns);
}

function startSpawnEffects(
	r: LivingCanvasRefs,
	model: LivingGraphModel,
	bugs: OrganismSystem,
	spawns: SpawnList,
	now: number,
	showCaption: (next: ActionCaption) => void,
): void {
	const { fxRef, reducedRef } = r;
	const fxWall = performance.now();
	const fxOn = !reducedRef.current;
	let captionEv: SpawnList[number] | null = null;
	for (let i = 0; i < spawns.length; i++) {
		const ev = spawns[i];
		if (!ev) continue;
		bugs.spawn(ev, now);
		if (now - ev.atMs > FX_RECENT_MS) continue;
		captionEv = ev;
		if (fxOn) spawnCallFx(fxRef.current, ev.path, ev.decision, fxWall);
	}
	if (captionEv) {
		const next = captionForSpawn(model, captionEv);
		if (next) showCaption(next);
	}
}

function noteIngestedTail(
	r: LivingCanvasRefs,
	tail: readonly EvalBurst[],
	spawns: SpawnList,
): void {
	const { ingestCursorRef, dirtyRef, lastActivityMsRef } = r;
	advanceIngestCursor(ingestCursorRef.current, tail, livingBurstKey);
	if (spawns.length > 0) dirtyRef.current = true;
	if (spawns.length > 0) {
		lastActivityMsRef.current = typeof performance !== "undefined" ? performance.now() : Date.now();
	}
}

export function useLivingReconcile(r: LivingCanvasRefs) {
	const { modelRef, dirtyRef } = r;
	const reconcileFeed = useCallback((rows: readonly EvalBurst[]): void => {
		const model = modelRef.current;
		if (!model) return;
		const present = new Set<string>();
		for (const b of rows) present.add(burstSelectionId(b));
		if (model.reconcileLiveAgents(present)) dirtyRef.current = true;
	}, []);
	return { reconcileFeed };
}

export function useLivingIngestTail(
	r: LivingCanvasRefs,
	reconcileFeed: (rows: readonly EvalBurst[]) => void,
	showCaption: (next: ActionCaption) => void,
) {
	const { modelRef, bugsRef } = r;
	const ingestFeedTail = useCallback(
		(bursts: readonly EvalBurst[], now: number): void => {
			const model = modelRef.current;
			const bugs = bugsRef.current;
			if (!model || !bugs) return;
			ingestTailRows(r, model, bugs, bursts, now, showCaption);
			reconcileFeed(bursts);
		},
		[reconcileFeed, showCaption],
	);
	return { ingestFeedTail };
}

function wakeLoop(r: LivingCanvasRefs): void {
	r.lastActivityMsRef.current = typeof performance !== "undefined" ? performance.now() : Date.now();
}

function replayWindow(
	r: LivingCanvasRefs,
	model: LivingGraphModel,
	bursts: readonly EvalBurst[],
	now: number,
): void {
	const { ingestCursorRef, wasReplayingRef, dirtyRef } = r;
	model.reset();
	model.ingest(bursts, now);
	resetIngestCursor(ingestCursorRef.current, bursts, livingBurstKey);
	wasReplayingRef.current = true;
	dirtyRef.current = true;
	if (bursts.length > 0) wakeLoop(r);
}

function resumeWindow(
	r: LivingCanvasRefs,
	model: LivingGraphModel,
	bursts: readonly EvalBurst[],
	now: number,
): void {
	const { ingestCursorRef, wasReplayingRef, dirtyRef } = r;
	wasReplayingRef.current = false;
	model.reset();
	model.ingest(bursts, now);
	resetIngestCursor(ingestCursorRef.current, bursts, livingBurstKey);
	dirtyRef.current = true;
	if (bursts.length > 0) wakeLoop(r);
}

function syncPageBursts(
	r: LivingCanvasRefs,
	bursts: LivingCanvasResolvedProps["bursts"],
	nowMs: number | undefined,
	replaying: boolean | undefined,
	ingestFeedTail: (bursts: readonly EvalBurst[], now: number) => void,
	reconcileFeed: (rows: readonly EvalBurst[]) => void,
): void {
	const { burstsRef, modelRef, bugsRef, wasReplayingRef } = r;
	const live = replaying ? undefined : livingFeedLiveOf(bursts);
	const rows = live ? live.rows() : bursts;
	burstsRef.current = rows;
	const model = modelRef.current;
	const bugs = bugsRef.current;
	if (!model || !bugs) return;
	const now = nowMs ?? Date.now();

	if (replaying) replayWindow(r, model, bursts, now);
	else if (wasReplayingRef.current) resumeWindow(r, model, bursts, now);
	else {
		ingestFeedTail(rows, now);
		return;
	}
	reconcileFeed(bursts);
}

function followLiveFeed(
	r: LivingCanvasRefs,
	feedLive: ReturnType<typeof livingFeedLiveOf>,
	nowMs: number | undefined,
	ingestFeedTail: (bursts: readonly EvalBurst[], now: number) => void,
): (() => void) | undefined {
	if (!feedLive) return undefined;
	const sync = (): void => {
		const rows = feedLive.rows();
		r.burstsRef.current = rows;
		ingestFeedTail(rows, nowMs ?? Date.now());
	};
	sync();
	return feedLive.subscribe(sync);
}

export function useLivingIngest(
	p: LivingCanvasResolvedProps,
	r: LivingCanvasRefs,
	ingestFeedTail: (bursts: readonly EvalBurst[], now: number) => void,
	reconcileFeed: (rows: readonly EvalBurst[]) => void,
) {
	const { bursts, nowMs, replaying } = p;
	useEffect(() => {
		syncPageBursts(r, bursts, nowMs, replaying, ingestFeedTail, reconcileFeed);
	}, [bursts, nowMs, replaying, ingestFeedTail, reconcileFeed]);

	const feedLive = replaying ? undefined : livingFeedLiveOf(bursts);
	useEffect(
		() => followLiveFeed(r, feedLive, nowMs, ingestFeedTail),
		[feedLive, nowMs, ingestFeedTail],
	);
}

function seedTrees(r: LivingCanvasRefs, trees: LivingCanvasResolvedProps["trees"]): void {
	const { dirtyRef, modelRef, nowOverrideRef } = r;
	const model = modelRef.current;
	if (!model || !trees || trees.length === 0) return;
	const now = nowOverrideRef.current ?? Date.now();
	for (let i = 0; i < trees.length; i++) {
		const spec = trees[i];
		if (!spec) continue;
		model.seedTree(
			spec.projectId,
			spec.label,
			spec.files,
			now,
			spec.root !== undefined ? { root: spec.root } : undefined,
		);
	}
	dirtyRef.current = true;
}

function pushMountStats(r: LivingCanvasRefs): void {
	const { lastStatsMsRef, modelRef, nowOverrideRef, onStatsRef } = r;
	const model = modelRef.current;
	const cb = onStatsRef.current;
	if (!model || !cb) return;
	lastStatsMsRef.current = typeof performance === "undefined" ? 0 : performance.now();
	cb(model.stats(nowOverrideRef.current ?? Date.now()));
}

export function useLivingTreeSeed(p: LivingCanvasResolvedProps, r: LivingCanvasRefs) {
	const { trees } = p;

	useEffect(() => {
		seedTrees(r, trees);
	}, [trees]);

	useEffect(() => {
		pushMountStats(r);
	}, []);
}
