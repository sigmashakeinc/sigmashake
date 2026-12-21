import { createDrawKit, type LivingCanvasCtx } from "./living-canvas-kit";
import { type LivingCanvasViewModel } from "./living-canvas-view";
import {
	type LivingGraphCanvasProps,
	resolveCanvasProps,
	ROOT_BG_LAYERED,
	ROOT_BG_ORGANIC,
	ROOT_CLASS,
} from "./living-canvas-shared";
import { useLivingCanvasRefs, useLivingCanvasState } from "./living-canvas-state";
import {
	useLivingCaption,
	useLivingFollow,
	useLivingMotion,
	useLivingPaletteBridge,
} from "./living-canvas-controls";
import { useLivingFrameLoop } from "./living-canvas-loop";
import {
	useLivingIngest,
	useLivingIngestTail,
	useLivingReconcile,
	useLivingTreeSeed,
} from "./living-canvas-feed";
import { useLivingPointer } from "./living-canvas-pointer";
import { useLivingSizing, useLivingWheelZoom } from "./living-canvas-sizing";
import { NO_EDGES, NO_NODES, type LivingRunBridge } from "./living-run-model";
import { useMemo } from "react";

export type LivingCanvasHookResult = LivingCanvasViewModel & { runBridge: LivingRunBridge };

export function useLivingGraphCanvas(props: LivingGraphCanvasProps): LivingCanvasHookResult {
	const p = resolveCanvasProps(props);
	const { hideHud, minHeightPx, paused, hudSlot, className } = p;
	const st = useLivingCanvasState(p);
	const r = useLivingCanvasRefs(p, st);

	r.pausedRef.current = paused === true;

	const follow = useLivingFollow(st, r);
	const { motion } = useLivingMotion(p, st, r);
	const bridge = useLivingPaletteBridge(st, r);
	const { showCaption } = useLivingCaption(st);
	const { reconcileFeed } = useLivingReconcile(r);
	const { ingestFeedTail } = useLivingIngestTail(r, reconcileFeed, showCaption);
	useLivingIngest(p, r, ingestFeedTail, reconcileFeed);
	useLivingTreeSeed(p, r);
	useLivingSizing(r);
	useLivingWheelZoom(r);

	const kit = useMemo(() => createDrawKit(r), []);
	const { refreshPalette } = bridge;
	const { exitFollowAgent } = follow;
	const { setSummary, setIsEmpty } = st;
	const lc: LivingCanvasCtx = useMemo(
		() => ({
			...r,
			...kit,
			refreshPalette,
			exitFollowAgent,
			setSummary,
			setIsEmpty,
		}),
		[kit, refreshPalette, exitFollowAgent, setSummary, setIsEmpty],
	);
	useLivingFrameLoop(lc, paused);
	const pointer = useLivingPointer(lc, follow.enterFollowAgent);

	const { handleFocusNode } = pointer;
	const { modelRef, nowOverrideRef } = r;
	const runBridge: LivingRunBridge = useMemo(
		() => ({
			nodes: () => modelRef.current?.nodes() ?? NO_NODES,
			edges: () => modelRef.current?.edges() ?? NO_EDGES,
			nowMs: () => nowOverrideRef.current ?? Date.now(),
			focusNode: handleFocusNode,
		}),
		[handleFocusNode],
	);

	const { mode } = st;
	const rootStyle = useMemo(
		() => ({
			minHeight: minHeightPx,
			background: mode === "organic" ? ROOT_BG_ORGANIC : ROOT_BG_LAYERED,
		}),
		[minHeightPx, mode],
	);
	const rootClassName = className ? `${ROOT_CLASS} ${className}` : ROOT_CLASS;

	return {
		runBridge,
		containerRef: r.containerRef,
		canvasRef: r.canvasRef,
		tooltipRef: r.tooltipRef,
		lastUserInputAtRef: r.lastUserInputAtRef,
		rootClassName,
		rootStyle,
		isEmpty: st.isEmpty,
		feedSettled: p.feedSettled,
		hideHud,
		hudSlot,
		mode,
		handleSetMode: follow.handleSetMode,
		searchInputId: st.searchInputId,
		searchQuery: st.searchQuery,
		setSearchQuery: st.setSearchQuery,
		emphasisKinds: st.emphasisKinds,
		setEmphasisKinds: st.setEmphasisKinds,
		followEnabled: st.followEnabled,
		followedAgentLabel: st.followedAgentLabel,
		handleToggleFollow: follow.handleToggleFollow,
		handleResetView: pointer.handleResetView,
		motionPreference: st.motionPreference,
		setMotionPreference: st.setMotionPreference,
		reducedMotion: motion.reducedMotion,
		reducedByAutoMediaQuery: motion.reducedByAutoMediaQuery,
		paletteSelectId: st.paletteSelectId,
		paletteId: st.paletteId,
		handleSetPalette: bridge.handleSetPalette,
		hueCycle: st.hueCycle,
		handleToggleHueCycle: bridge.handleToggleHueCycle,
		attract: st.attract,
		handleToggleAttract: bridge.handleToggleAttract,
		caption: st.caption,
		summary: st.summary,
		handlePointerDown: pointer.handlePointerDown,
		handlePointerMove: pointer.handlePointerMove,
		handlePointerUp: pointer.handlePointerUp,
		handlePointerLeave: pointer.handlePointerLeave,
		handleClick: pointer.handleClick,
		handleDoubleClick: pointer.handleDoubleClick,
		handleKeyDown: pointer.handleKeyDown,
	};
}
