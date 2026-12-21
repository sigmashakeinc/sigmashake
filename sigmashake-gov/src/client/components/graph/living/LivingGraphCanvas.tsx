import { memo, useCallback, useState } from "react";
import { useLivingGraphCanvas } from "./living-canvas-hook";
import { LivingRunLayout, resolveRunDefaultMode } from "./LivingRunPanel";
import { type LivingGraphCanvasProps } from "./living-canvas-shared";
import { LivingCanvasView } from "./living-canvas-view";

export type {
	BubbleSlot,
	BubbleTextEntry,
	EmbedBeamCandidate,
	FollowAgentId,
	LivingGraphCanvasProps,
	LivingTreeSpec,
	Palette,
} from "./living-canvas-shared";
export {
	CAPTION_MIN_GAP_MS,
	MAX_DT_MS,
	ENGINE_MAX_DT_MS,
	PHYSICS_STEP_BUDGET_MS,
	MOTION_PROBE_MS,
	MOTION_SPEED_EPS_PX_S,
	MOTION_HOLD_MS,
	BLOOM_HOLD_MS,
	ATTRACT_FRAME_MS,
	REDUCED_IDLE_FRAME_MS,
	TRAIL_LIVE_ORGANIC_MS,
	TRAIL_LIVE_LAYERED_MS,
	GLOW_HOT_HEAT,
	GLOW_HOT_VITALITY,
	REDUCED_MOTION_FRAME_MS,
	TRAIL_FADE_ALPHA,
	TRAIL_FADE_MIN_ALPHA,
	TRAIL_RESIDUE_GAP_PX,
	EDGE_BOW,
	HIT_PAD_PX,
	LABEL_MAX_CHARS,
	LABEL_FONT,
	LABEL_PILL_H,
	LABEL_PILL_PAD_X,
	FS_MORE_MARK,
	BEAM_DRAW_LIFE_MS,
	BEAM_STATIC_PROGRESS,
	ORGANIC_EDGE_BOW,
	REDUCED_SETTLE_FRAMES,
	REDUCED_SETTLE_DT_MS,
	REDUCED_SETTLE_MIN_GAP_MS,
	CULL_PAD_PX,
	CULL_NODE_EXTRA_PX,
	GLOW_MIN_SCREEN_PX,
	OS_GLYPHS,
	OS_MIN_PX,
	OS_SIZE_SLOTS,
	BUBBLE_H,
	BUBBLE_PAD_X,
	BUBBLE_TAIL_H,
	BUBBLE_TAIL_W,
	BUBBLE_GAP_PX,
	BUBBLE_RADIUS_PX,
	BUBBLE_TEXT_CACHE_MAX,
	FLOAT_FONT,
	FLOAT_CRIT_FONT,
	FLOAT_PAIR_GAP_PX,
	MODE_TOGGLES,
	SUMMARY_INTERVAL_MS,
	LAYOUT_REFRESH_FRAMES,
	LIVING_IDLE_MS,
	LABEL_WIDTH_CACHE_MAX,
	ROOT_CLASS,
	ROOT_BG_ORGANIC,
	ROOT_BG_LAYERED,
	TOOLTIP_STYLE,
	WHEEL_ZOOM_SENSITIVITY,
	DRAG_CLICK_THRESHOLD_PX,
	VIEWPORT_EASE_HALF_LIFE_MS,
	VIEWPORT_SNAP_SCALE_EPS,
	VIEWPORT_SNAP_PX_EPS,
	SEARCH_FIT_PADDING_PX,
	DIM_ALPHA_FACTOR,
	FOLLOW_STORAGE_KEY,
	FOLLOW_RESUME_MS,
	EMBED_FOLLOW_HUD_PAD_PX,
	EMBED_FOLLOW_MIN_SPAN,
	EMBED_TIGHT_MIN_SPAN,
	EMBED_TIGHT_HUD_PAD_PX,
	collectEmbedBeamCandidates,
	pickEmbedFollowAgent,
	readStoredFollowEnabled,
	writeStoredFollowEnabled,
	isFollowSuspended,
	collectFollowPoints,
	collectAllNodePoints,
	collectAgentFollowPoints,
	nextFollowAgentOnClick,
	nextFollowAgentOnDespawn,
	shouldRunFollowCamera,
	KIND_TOGGLES,
	ORGANIC_KIND_TOGGLES,
	LOD_TAILS_MAX_ORGANISMS,
	LOD_LABELS_MAX_NODES,
	LOD_HALO_MAX_NODES,
	ICON_KINDS,
	HOST_CLASS_IDX,
	TOOL_CLASS_IDX,
	ICON_MIN_PX,
	ICON_SIZE_SLOTS,
	GLOBE_SLOT_CACHE_MAX,
	GLOBE_COLOR_BASE,
	ICON_COLOR_SLOTS,
	GLOW_HUE_SLOTS,
	GLOW_RADIUS_SLOTS,
	TAIL_BATCH_HUES,
	AMBIENT_BATCH,
	isLightScheme,
	readPalette,
	captionForSpawn,
	nodeAtPath,
	organicCaption,
	captionDotColor,
	keepsDecisionHue,
	decisionColorSlot,
	leafDotColor,
	newBubbleSlot,
	bubbleTextFor,
	bubbleColorFor,
	tailBatchOf,
	truncateLabel,
	prefersReducedMotion,
	applyWorldTransform,
	applyTrailWorldTransform,
	TRAIL_PIXELS,
	trailPixelBox,
	trailBoxesNear,
	clearTrailResidue,
	fadeTrailBox,
	blitTrailBox,
	BRANCH_ALPHA_MAX,
	BATCH_MIN_ALPHA,
	flushBranchBatch,
	strokeBranchGroup,
	traceBranchGroup,
	flushDotBatch,
} from "./living-canvas-shared";

const IN_PANEL_CANVAS_CLASS = "min-h-0 min-w-0 flex-1";

function LivingGraphCanvasImpl(props: LivingGraphCanvasProps): React.ReactElement {
	const panelOn = props.runPanel === true;
	const [localSelected, setLocalSelected] = useState<string | null>(null);
	const [runDefaultMode] = useState(() => (props.runPanel === true ? resolveRunDefaultMode() : undefined));
	const { onSelect } = props;
	const selectedNodeId = props.selectedNodeId !== undefined ? props.selectedNodeId : localSelected;
	const handleSelect = useCallback<LivingGraphCanvasProps["onSelect"]>(
		(node, latestBurst, anchor) => {
			setLocalSelected(node ? node.id : null);
			onSelect(node, latestBurst, anchor);
		},
		[onSelect],
	);
	const canvasProps: LivingGraphCanvasProps = panelOn
		? {
				...props,
				className: IN_PANEL_CANVAS_CLASS,
				defaultMode: props.defaultMode ?? runDefaultMode,
				selectedNodeId,
				onSelect: handleSelect,
			}
		: props;
	const vm = useLivingGraphCanvas(canvasProps);
	const view = <LivingCanvasView vm={vm} />;
	if (!panelOn) return view;
	return (
		<LivingRunLayout
			bridge={vm.runBridge}
			bursts={props.bursts}
			selectedNodeId={selectedNodeId}
			className={props.className}
		>
			{view}
		</LivingRunLayout>
	);
}

export const LivingGraphCanvas = memo(LivingGraphCanvasImpl);
