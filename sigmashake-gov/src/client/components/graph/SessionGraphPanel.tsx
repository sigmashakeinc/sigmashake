import { memo, useEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { friendlyClient } from "../../lib/tool-explainer";
import { ShinyText } from "../bits";
import { BlockHero } from "./BlockHero";
import { ChartTypeMenu } from "./charts/ChartTypeMenu";
import { type ChartType, DEFAULT_CHART_TYPE } from "./charts/chart-types";
import { SessionChart } from "./charts/SessionChart";
import { NowWorkingBanner } from "./NowWorkingBanner";
import { PANEL_SPIRAL_CAP, sessionKeyOf } from "./types";
import { Button } from "../ui/button";
import { DECISION_COLOR } from "../ui/tone";

export type GraphViewMode = "full" | "feed" | "stream" | "broadcast";

interface SessionGraphPanelProps {
	sessionKey: string;
	bursts: readonly EvalBurst[];
	paused: boolean;
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	burstSeq: number;
	isStale: boolean;
	isFadingOut: boolean;
	minHeight: number;
	pinned: boolean;
	minimized: boolean;
	isFullscreen: boolean;
	viewMode?: GraphViewMode;
	thumbnail?: boolean;
	onPromote?(): void;
	activePanelCount?: number;
	onTogglePin(): void;
	onToggleMinimize(): void;
	onToggleFullscreen(): void;
	onClose?(): void;
	onFrameTime?(emaMs: number): void;
	chartType?: ChartType;
	onChartTypeChange?(next: ChartType): void;
}

type ResolvedPanelProps = Required<
	Pick<
		SessionGraphPanelProps,
		"viewMode" | "thumbnail" | "activePanelCount" | "chartType"
	>
> &
	Omit<
		SessionGraphPanelProps,
		"viewMode" | "thumbnail" | "activePanelCount" | "chartType"
	>;

function withDefaults(props: SessionGraphPanelProps): ResolvedPanelProps {
	return {
		...props,
		viewMode: props.viewMode === undefined ? "full" : props.viewMode,
		thumbnail: props.thumbnail === undefined ? false : props.thumbnail,
		activePanelCount:
			props.activePanelCount === undefined ? 1 : props.activePanelCount,
		chartType:
			props.chartType === undefined ? DEFAULT_CHART_TYPE : props.chartType,
	};
}

function labelDensityFor(
	thumbnail: boolean,
	viewMode: GraphViewMode,
	isFullscreen: boolean,
): "large" | "normal" {
	return !thumbnail &&
		(viewMode === "stream" || viewMode === "broadcast" || isFullscreen)
		? "large"
		: "normal";
}

function capSpiralBursts(bursts: readonly EvalBurst[]): readonly EvalBurst[] {
	return bursts.length > PANEL_SPIRAL_CAP
		? bursts.slice(bursts.length - PANEL_SPIRAL_CAP)
		: bursts;
}

function assertBurstsMatchSession(
	bursts: readonly EvalBurst[],
	sessionKey: string,
): void {
	if (import.meta.env.MODE === "production") return;
	for (const b of bursts) {
		const k = sessionKeyOf(b);
		if (k !== sessionKey) {
			throw new Error(
				`[SessionGraphPanel] burst session ${k} does not match panel ${sessionKey}`,
			);
		}
	}
}

function splitSessionKey(sessionKey: string): {
	client: string;
	agentId: string;
} {
	const colonIdx = sessionKey.indexOf(":");
	return {
		client: colonIdx >= 0 ? sessionKey.slice(0, colonIdx) : sessionKey,
		agentId: colonIdx >= 0 ? sessionKey.slice(colonIdx + 1) : "",
	};
}

interface SnapshotApi {
	snapshotUrl: string | null;
	canCopy: boolean;
	handleSnapshot(): void;
	handleSnapshotDownload(): void;
	handleSnapshotCopy(): void;
	closeSnapshot(): void;
}

function useSnapshot(
	containerRef: React.RefObject<HTMLDivElement | null>,
	sessionKey: string,
): SnapshotApi {
	const [snapshotUrl, setSnapshotUrl] = useState<string | null>(null);

	const handleSnapshot = (): void => {
		const root = containerRef.current;
		if (!root) return;
		const canvas = root.querySelector("canvas");
		if (!(canvas instanceof HTMLCanvasElement)) return;
		setSnapshotUrl(canvas.toDataURL("image/png"));
	};

	const handleSnapshotDownload = (): void => {
		if (!snapshotUrl) return;
		const a = document.createElement("a");
		const safeKey = sessionKey.replace(/[^a-z0-9._-]+/gi, "-");
		a.href = snapshotUrl;
		a.download = `ssg-graph-${safeKey}-${Date.now()}.png`;
		document.body.appendChild(a);
		a.click();
		a.remove();
	};

	const handleSnapshotCopy = (): void => {
		if (!snapshotUrl || !navigator.clipboard?.write) return;
		fetch(snapshotUrl)
			.then((r) => r.blob())
			.then((blob) => {
				const item = new ClipboardItem({ "image/png": blob });
				return navigator.clipboard.write([item]);
			})
			.catch(() => {
			});
	};

	const canCopy =
		typeof navigator !== "undefined" &&
		typeof navigator.clipboard?.write === "function" &&
		typeof ClipboardItem !== "undefined";

	return {
		snapshotUrl,
		canCopy,
		handleSnapshot,
		handleSnapshotDownload,
		handleSnapshotCopy,
		closeSnapshot: () => setSnapshotUrl(null),
	};
}

function usePanelVisible(
	containerRef: React.RefObject<HTMLDivElement | null>,
	isFullscreen: boolean,
): boolean {
	const [isVisible, setIsVisible] = useState(true);
	useEffect(() => {
		if (isFullscreen) {
			setIsVisible(true);
			return undefined;
		}
		const el = containerRef.current;
		if (!el) return undefined;
		const io = new IntersectionObserver(
			(entries) => {
				for (const e of entries) setIsVisible(e.isIntersecting);
			},
			{ threshold: 0.01 },
		);
		io.observe(el);
		return () => io.disconnect();
	}, [isFullscreen, containerRef]);
	return isVisible;
}

function HeaderTitle({
	pinned,
	clientLabel,
	agentId,
}: {
	pinned: boolean;
	clientLabel: string;
	agentId: string;
}): React.ReactElement {
	return (
		<div className="flex items-center gap-2 text-[11px] font-mono min-w-0">
			{pinned && (
				<span className="text-[var(--ds-decision-ask)]" title="Pinned">
					▲
				</span>
			)}
			<ShinyText
				text={clientLabel}
				color="var(--color-fg-2)"
				className="uppercase tracking-wider"
			/>
			{agentId && (
				<>
					<span className="text-[var(--color-fg-4)]">·</span>
					<span className="text-[var(--color-fg-3)] truncate">{agentId}</span>
				</>
			)}
		</div>
	);
}

function LatestToolChip({
	latest,
}: {
	latest: EvalBurst | null;
}): React.ReactElement | null {
	const latestTool = latest?.tool ?? null;
	if (!latestTool) return null;
	const latestDecision = latest?.decision ?? null;
	const latestColor = latest
		? (DECISION_COLOR[latest.decision] ?? "var(--ds-decision-shadow)")
		: "var(--ds-decision-shadow)";
	return (
		<span
			className="flex items-center gap-1.5 max-w-[180px] min-w-0"
			title={
				latestDecision
					? `latest: ${latestTool} → ${latestDecision}`
					: `latest: ${latestTool}`
			}
		>
			<span
				className="w-1.5 h-1.5 rounded-full shrink-0"
				style={{ background: latestColor }}
			/>
			<span className="truncate text-[var(--color-fg-2)]">{latestTool}</span>
		</span>
	);
}

function LiveIdleChip({ isStale }: { isStale: boolean }): React.ReactElement {
	if (isStale) {
		return (
			<span className="flex items-center gap-1.5 text-[var(--ds-decision-ask)] shrink-0">
				<span className="status-dot bg-[var(--ds-decision-ask)]" />
				<span className="hidden sm:inline">idle</span>
			</span>
		);
	}
	return (
		<span className="flex items-center gap-1.5 text-[var(--ds-decision-allow)] shrink-0">
			<span className="status-dot bg-[var(--ds-decision-allow)] pulse-soft" />
			<span className="hidden sm:inline">live</span>
		</span>
	);
}

interface HeaderButtonsProps {
	sessionKey: string;
	pinned: boolean;
	minimized: boolean;
	isFullscreen: boolean;
	viewMode: GraphViewMode;
	chartType: ChartType;
	onChartTypeChange: ((next: ChartType) => void) | undefined;
	onTogglePin(): void;
	onToggleMinimize(): void;
	onSnapshot(): void;
	onToggleFullscreen(): void;
	onClose: (() => void) | undefined;
}

function PinButton({
	pinned,
	onTogglePin,
}: {
	pinned: boolean;
	onTogglePin(): void;
}): React.ReactElement {
	return (
		<Button variant="outline" size="sm"
			type="button"
			onClick={onTogglePin}
			aria-label={pinned ? "Unpin session panel" : "Pin session panel"}
			className={`min-w-8 text-[10px] uppercase tracking-wider ${pinned ? "text-[var(--ds-decision-ask)] border-[var(--ds-decision-ask)]" : ""}`}
			title={pinned ? "Unpin" : "Pin to top"}
		>
			{pinned ? "pin" : "pin"}
		</Button>
	);
}

function MinimizeButton({
	minimized,
	onToggleMinimize,
}: {
	minimized: boolean;
	onToggleMinimize(): void;
}): React.ReactElement {
	return (
		<Button variant="outline" size="sm" className="min-w-8 text-[10px]"
			type="button"
			onClick={onToggleMinimize}
			aria-label={minimized ? "Expand session panel" : "Minimize session panel"}
			title={minimized ? "Expand" : "Minimize"}
		>
			{minimized ? "+" : "–"}
		</Button>
	);
}

function FullscreenButton({
	isFullscreen,
	onToggleFullscreen,
}: {
	isFullscreen: boolean;
	onToggleFullscreen(): void;
}): React.ReactElement {
	return (
		<Button variant="outline" size="sm" className="min-w-8 text-[10px]"
			type="button"
			onClick={onToggleFullscreen}
			aria-label={
				isFullscreen ? "Exit session fullscreen" : "Open session fullscreen"
			}
			title={isFullscreen ? "Exit fullscreen" : "Fullscreen"}
		>
			{isFullscreen ? "×" : "⛶"}
		</Button>
	);
}

function HeaderButtons({
	sessionKey,
	pinned,
	minimized,
	isFullscreen,
	viewMode,
	chartType,
	onChartTypeChange,
	onTogglePin,
	onToggleMinimize,
	onSnapshot,
	onToggleFullscreen,
	onClose,
}: HeaderButtonsProps): React.ReactElement {
	return (
		<div className="relative z-50 ml-1 flex shrink-0 items-center gap-1.5">
			{onChartTypeChange && (
				<ChartTypeMenu
					value={chartType}
					onChange={onChartTypeChange}
					large={viewMode === "stream" || isFullscreen}
				/>
			)}
			<PinButton pinned={pinned} onTogglePin={onTogglePin} />
			<MinimizeButton minimized={minimized} onToggleMinimize={onToggleMinimize} />
			<Button variant="outline" size="sm" className="min-w-8 text-[10px]"
				type="button"
				onClick={onSnapshot}
				aria-label="Preview PNG snapshot of this panel"
				title="Preview PNG snapshot of this panel"
			>
				▣
			</Button>
			<FullscreenButton
				isFullscreen={isFullscreen}
				onToggleFullscreen={onToggleFullscreen}
			/>
			{onClose && (
				<Button variant="outline" size="sm" className="min-w-8 text-[10px] hover:shadow-[inset_0_-2px_0_var(--ds-decision-block)]"
					type="button"
					onClick={onClose}
					aria-label={`Close session ${sessionKey}`}
					title="End this session on the graph"
				>
					╳
				</Button>
			)}
		</div>
	);
}

function SnapshotOverlay({
	snapshot,
}: {
	snapshot: SnapshotApi & { snapshotUrl: string };
}): React.ReactElement {
	return (
		<div className="absolute inset-0 z-40 flex flex-col items-center justify-center gap-3 bg-[var(--ds-material-popover)] p-4">
			<img
				src={snapshot.snapshotUrl}
				alt="Panel snapshot"
				className="max-w-full max-h-[60%] rounded-sm border border-[var(--color-line-1)] object-contain"
			/>
			<div className="flex items-center gap-2">
				{snapshot.canCopy && (
					<Button variant="outline" size="sm"
						type="button"
						onClick={snapshot.handleSnapshotCopy}
						title="Copy snapshot image to clipboard"
					>
						copy
					</Button>
				)}
				<Button variant="outline" size="sm"
					type="button"
					onClick={snapshot.handleSnapshotDownload}
					title="Download snapshot as a PNG file"
				>
					download
				</Button>
				<Button variant="outline" size="sm" className="min-w-8 text-[10px] hover:shadow-[inset_0_-2px_0_var(--ds-decision-block)]"
					type="button"
					onClick={snapshot.closeSnapshot}
					title="Dismiss snapshot preview"
				>
					close
				</Button>
			</div>
		</div>
	);
}

function panelShellStyle(
	minimized: boolean,
	isFullscreen: boolean,
	minHeight: number,
	isFadingOut: boolean,
): React.CSSProperties {
	return {
		minHeight: minimized || isFullscreen ? undefined : minHeight,
		opacity: isFadingOut ? 0 : 1,
		transform: isFadingOut ? "scale(0.985)" : "scale(1)",
		transformOrigin: "center center",
		transition:
			"opacity 1100ms cubic-bezier(0.22, 1, 0.36, 1), transform 1100ms cubic-bezier(0.22, 1, 0.36, 1)",
	};
}

interface PanelBodyProps {
	props: ResolvedPanelProps;
	visibleBursts: readonly EvalBurst[];
	effectivePaused: boolean;
	labelDensity: "large" | "normal";
	clientLabel: string;
	agentId: string;
}

function PanelBody({
	props,
	visibleBursts,
	effectivePaused,
	labelDensity,
	clientLabel,
	agentId,
}: PanelBodyProps): React.ReactElement {
	const {
		sessionKey,
		bursts,
		selectedId,
		onSelect,
		burstSeq,
		minHeight,
		viewMode,
		thumbnail,
		onPromote,
		activePanelCount,
		onFrameTime,
		chartType,
	} = props;
	const broadcast = viewMode === "broadcast";
	return (
		<div className="flex-1 min-h-0 relative">
			{!thumbnail && !broadcast && (
				<NowWorkingBanner
					sessionKey={sessionKey}
					compact={activePanelCount > 1 || minHeight < 260}
					className="absolute top-0 left-0 right-0 z-20 rounded-none border-x-0 border-t-0 border-b border-[var(--color-line-1)] pointer-events-none"
				/>
			)}
			<BlockHero
				sessionKey={sessionKey}
				compact={thumbnail || activePanelCount > 2}
			/>
			<SessionChart
				chartType={chartType}
				bursts={bursts}
				spiralBursts={visibleBursts}
				paused={effectivePaused}
				selectedId={selectedId}
				onSelect={onSelect}
				burstSeq={burstSeq}
				compact={true}
				activePanelCount={activePanelCount}
				labelDensity={labelDensity}
				onFrameTime={onFrameTime}
			/>
			{thumbnail && (
				<button
					type="button"
					onClick={onPromote}
					aria-label={`Promote ${clientLabel} to spotlight`}
					title={`Spotlight ${clientLabel}${agentId ? ` · ${agentId}` : ""}`}
					className="absolute inset-0 cursor-pointer bg-transparent hover:bg-[color-mix(in_srgb,var(--ds-decision-force)_5%,transparent)] transition-colors"
				/>
			)}
		</div>
	);
}

function PanelHeaderBar({
	props,
	snapshot,
	clientLabel,
	agentId,
}: {
	props: ResolvedPanelProps;
	snapshot: SnapshotApi;
	clientLabel: string;
	agentId: string;
}): React.ReactElement {
	const {
		sessionKey,
		bursts,
		isStale,
		pinned,
		minimized,
		isFullscreen,
		viewMode,
		thumbnail,
		onTogglePin,
		onToggleMinimize,
		onToggleFullscreen,
		onClose,
		chartType,
		onChartTypeChange,
	} = props;
	const latest = bursts.length > 0 ? (bursts[bursts.length - 1] ?? null) : null;
	return (
		<header className="group relative z-40 flex items-center justify-between px-3 py-1.5 border-b border-[var(--color-line-1)] bg-[var(--ds-bg-subtle)] shrink-0 gap-3">
			<HeaderTitle pinned={pinned} clientLabel={clientLabel} agentId={agentId} />
			<div className="relative z-40 flex items-center gap-2 text-[11px] font-mono text-[var(--color-fg-4)] min-w-0">
				<LatestToolChip latest={latest} />
				<span className="hidden md:inline text-[var(--color-fg-4)] shrink-0">
					{bursts.length}n
				</span>
				<LiveIdleChip isStale={isStale} />
				{!thumbnail && (
					<HeaderButtons
						sessionKey={sessionKey}
						pinned={pinned}
						minimized={minimized}
						isFullscreen={isFullscreen}
						viewMode={viewMode}
						chartType={chartType}
						onChartTypeChange={onChartTypeChange}
						onTogglePin={onTogglePin}
						onToggleMinimize={onToggleMinimize}
						onSnapshot={snapshot.handleSnapshot}
						onToggleFullscreen={onToggleFullscreen}
						onClose={onClose}
					/>
				)}
			</div>
		</header>
	);
}

export const SessionGraphPanel = memo(function SessionGraphPanel(
	rawProps: SessionGraphPanelProps,
): React.ReactElement {
	const props = withDefaults(rawProps);
	const {
		sessionKey,
		bursts,
		paused,
		isFadingOut,
		minHeight,
		minimized,
		isFullscreen,
		viewMode,
		thumbnail,
	} = props;
	const broadcast = viewMode === "broadcast";
	const labelDensity = labelDensityFor(thumbnail, viewMode, isFullscreen);

	assertBurstsMatchSession(bursts, sessionKey);

	const { client, agentId } = splitSessionKey(sessionKey);
	const clientLabel = friendlyClient(client);

	const containerRef = useRef<HTMLDivElement>(null);
	const isVisible = usePanelVisible(containerRef, isFullscreen);
	const snapshot = useSnapshot(containerRef, sessionKey);

	const effectivePaused = paused || !isVisible || minimized;

	const visibleBursts = useMemo(() => capSpiralBursts(bursts), [bursts]);

	return (
		<div
			ref={containerRef}
			className={`relative z-0 flex flex-col shrink-0 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] overflow-hidden${
				isFullscreen ? " z-30 flex-1 min-h-0" : ""
			}`}
			style={panelShellStyle(minimized, isFullscreen, minHeight, isFadingOut)}
		>
			{!broadcast && (
				<PanelHeaderBar
					props={props}
					snapshot={snapshot}
					clientLabel={clientLabel}
					agentId={agentId}
				/>
			)}
			{snapshot.snapshotUrl && (
				<SnapshotOverlay
					snapshot={{ ...snapshot, snapshotUrl: snapshot.snapshotUrl }}
				/>
			)}
			{!minimized && (
				<PanelBody
					props={props}
					visibleBursts={visibleBursts}
					effectivePaused={effectivePaused}
					labelDensity={labelDensity}
					clientLabel={clientLabel}
					agentId={agentId}
				/>
			)}
		</div>
	);
});
