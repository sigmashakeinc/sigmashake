import { type ActionCaption } from "./living-fx";
import { Button } from "../../ui/button";
import { Input, Select } from "../../ui/field";
import {
	captionDotColor,
	KIND_TOGGLES,
	MODE_TOGGLES,
	ORGANIC_KIND_TOGGLES,
	TOOLTIP_STYLE,
} from "./living-canvas-shared";
import {
	LIVING_PALETTE_IDS,
	LIVING_PALETTE_PRESETS,
	type LivingPaletteId,
	parseLivingPalette,
} from "./living-palette";
import { type LivingCanvasRefs } from "./living-canvas-state";
import { type LivingGraphMode, showLivingEmptyOverlay } from "./living-render";
import { type LivingNodeKind } from "./living-graph-model";
import { MOTION_PREFERENCE_OPTIONS, type MotionPreference } from "./motion-preference";
import { Noise } from "../../bits";
import { toggleKindEmphasis } from "./living-search";
import { detectDesktopHost } from "../../../terminal/desktopHost";

interface LivingMotionControlsProps {
	hudSlot: React.ReactNode;
	motionPreference: MotionPreference;
	setMotionPreference: (value: MotionPreference) => void;
	reducedMotion: boolean;
	reducedByAutoMediaQuery: boolean;
	paletteSelectId: string;
	paletteId: LivingPaletteId;
	onSetPalette: (next: LivingPaletteId) => void;
	hueCycle: boolean;
	onToggleHueCycle: () => void;
	attract: boolean;
	onToggleAttract: () => void;
}

function LivingMotionControls({
	hudSlot,
	motionPreference,
	setMotionPreference,
	reducedMotion,
	reducedByAutoMediaQuery,
	paletteSelectId,
	paletteId,
	onSetPalette,
	hueCycle,
	onToggleHueCycle,
	attract,
	onToggleAttract,
}: LivingMotionControlsProps) {
	return (
		<div className="flex min-h-0 max-w-[56%] flex-1 flex-col items-start gap-1">
			{hudSlot}
			<div className="pointer-events-auto mt-auto flex shrink-0 flex-col items-start gap-1">
				<div role="group" aria-label="Motion preference" className="flex items-center gap-1">
					{MOTION_PREFERENCE_OPTIONS.map(({ value, label, aria }) => (
						<Button
							variant={motionPreference === value ? "primary" : "outline"}
							size="sm"
							key={value}
							type="button"
							aria-pressed={motionPreference === value}
							aria-label={aria}
							onClick={() => setMotionPreference(value)}
							className="h-6 min-h-6 px-1.5 text-[10px]"
						>
							{label}
						</Button>
					))}
				</div>
				{reducedByAutoMediaQuery && (
					<p className="text-[10px] font-mono text-[var(--color-fg-4)] pointer-events-none">
						{detectDesktopHost() === "linux"
							? "motion limited on this host"
							: "motion paused — system reduced-motion"}
					</p>
				)}
				<div
					role="group"
					aria-label="Graph appearance"
					className="flex flex-wrap items-center gap-1"
				>
					<label htmlFor={paletteSelectId} className="sr-only">
						Graph color palette
					</label>
					<Select
						controlSize="sm"
						id={paletteSelectId}
						value={paletteId}
						onChange={(e) => onSetPalette(parseLivingPalette(e.target.value))}
						className="h-6 min-h-6 w-auto px-1 pr-6 text-[10px] font-mono"
					>
						{LIVING_PALETTE_IDS.map((id) => (
							<option key={id} value={id}>
								{LIVING_PALETTE_PRESETS[id].label}
							</option>
						))}
					</Select>
					<Button
						variant={hueCycle && !reducedMotion ? "primary" : "outline"}
						size="sm"
						type="button"
						aria-pressed={hueCycle}
						aria-label="Slow hue cycle: drift the palette hue over several minutes"
						disabled={reducedMotion}
						title={reducedMotion ? "Off while motion is reduced" : "Drift the palette hue slowly"}
						onClick={onToggleHueCycle}
						className="h-6 min-h-6 px-1.5 text-[10px]"
					>
						hue cycle
					</Button>
					<Button
						variant={attract && !reducedMotion ? "primary" : "outline"}
						size="sm"
						type="button"
						aria-pressed={attract}
						aria-label="Idle camera: glide to the newest activity after 10 seconds without input"
						disabled={reducedMotion}
						title={
							reducedMotion
								? "Off while motion is reduced"
								: "Glide to the newest activity when idle"
						}
						onClick={onToggleAttract}
						className="h-6 min-h-6 px-1.5 text-[10px]"
					>
						idle cam
					</Button>
				</div>
			</div>
		</div>
	);
}

export interface LivingCanvasViewModel {
	containerRef: LivingCanvasRefs["containerRef"];
	canvasRef: LivingCanvasRefs["canvasRef"];
	tooltipRef: LivingCanvasRefs["tooltipRef"];
	lastUserInputAtRef: LivingCanvasRefs["lastUserInputAtRef"];
	rootClassName: string;
	rootStyle: React.CSSProperties;
	isEmpty: boolean;
	feedSettled: boolean;
	hideHud: boolean;
	hudSlot: React.ReactNode;
	mode: LivingGraphMode;
	handleSetMode: (next: LivingGraphMode) => void;
	searchInputId: string;
	searchQuery: string;
	setSearchQuery: (next: string) => void;
	emphasisKinds: ReadonlySet<LivingNodeKind>;
	setEmphasisKinds: (
		update: (cur: ReadonlySet<LivingNodeKind>) => ReadonlySet<LivingNodeKind>,
	) => void;
	followEnabled: boolean;
	followedAgentLabel: string | null;
	handleToggleFollow: () => void;
	handleResetView: () => void;
	motionPreference: MotionPreference;
	setMotionPreference: (value: MotionPreference) => void;
	reducedMotion: boolean;
	reducedByAutoMediaQuery: boolean;
	paletteSelectId: string;
	paletteId: LivingPaletteId;
	handleSetPalette: (next: LivingPaletteId) => void;
	hueCycle: boolean;
	handleToggleHueCycle: () => void;
	attract: boolean;
	handleToggleAttract: () => void;
	caption: ActionCaption | null;
	summary: string;
	handlePointerDown: (e: React.PointerEvent<HTMLCanvasElement>) => void;
	handlePointerMove: (e: React.PointerEvent<HTMLCanvasElement>) => void;
	handlePointerUp: (e: React.PointerEvent<HTMLCanvasElement>) => void;
	handlePointerLeave: () => void;
	handleClick: (e: React.MouseEvent<HTMLCanvasElement>) => void;
	handleDoubleClick: (e: React.MouseEvent<HTMLCanvasElement>) => void;
	handleKeyDown: (e: React.KeyboardEvent<HTMLCanvasElement>) => void;
}

function LivingEmptyOverlay() {
	return (
		<>
			<div className="absolute inset-0 opacity-[0.06] pointer-events-none">
				<Noise patternAlpha={12} patternRefreshInterval={4} />
			</div>
			<div className="absolute inset-0 flex items-center justify-center pointer-events-none">
				<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
					waiting for governed activity…
				</p>
			</div>
		</>
	);
}

function LivingModeToggles({ vm }: { vm: LivingCanvasViewModel }) {
	const { mode, handleSetMode } = vm;
	return (
		<div
			role="group"
			aria-label="Living graph layout engine"
			className="pointer-events-auto flex items-center gap-1"
		>
			{MODE_TOGGLES.map((option) => (
				<Button
					variant={mode === option.mode ? "primary" : "outline"}
					size="sm"
					key={option.mode}
					type="button"
					aria-pressed={mode === option.mode}
					aria-label={option.aria}
					onClick={() => handleSetMode(option.mode)}
					className="h-6 min-h-6 px-1.5 text-[10px]"
				>
					{option.label}
				</Button>
			))}
		</div>
	);
}

function LivingKindToggles({ vm }: { vm: LivingCanvasViewModel }) {
	const { mode, emphasisKinds, setEmphasisKinds } = vm;
	return (
		<div role="group" aria-label="Highlight nodes by kind" className="flex items-center gap-1">
			{(mode === "organic" ? ORGANIC_KIND_TOGGLES : KIND_TOGGLES).map(({ kind, label }) => (
				<Button
					variant={emphasisKinds.has(kind) ? "primary" : "outline"}
					size="sm"
					key={kind}
					type="button"
					aria-pressed={emphasisKinds.has(kind)}
					aria-label={`Highlight ${label} nodes`}
					onClick={() => setEmphasisKinds((cur) => toggleKindEmphasis(cur, kind))}
					className="h-6 min-h-6 px-1.5 text-[10px]"
				>
					{label}
				</Button>
			))}
		</div>
	);
}

function LivingSearchInput({ vm }: { vm: LivingCanvasViewModel }) {
	const { searchInputId, searchQuery, setSearchQuery, lastUserInputAtRef } = vm;
	return (
		<>
			<label htmlFor={searchInputId} className="sr-only">
				Search living graph nodes by name
			</label>
			<Input
				controlSize="sm"
				id={searchInputId}
				type="search"
				value={searchQuery}
				onChange={(e) => {
					setSearchQuery(e.target.value);
					lastUserInputAtRef.current = performance.now();
				}}
				onKeyDown={(e) => {
					if (e.key === "Escape" && searchQuery) {
						e.stopPropagation();
						setSearchQuery("");
						lastUserInputAtRef.current = performance.now();
					}
				}}
				placeholder="search nodes…"
				className="w-32 min-h-6 h-6 px-1.5 text-[10px] font-mono"
			/>
		</>
	);
}

function LivingFollowButton({ vm }: { vm: LivingCanvasViewModel }) {
	const { followEnabled, followedAgentLabel, handleToggleFollow } = vm;
	return (
		<Button
			variant={followEnabled ? "primary" : "outline"}
			size="sm"
			type="button"
			aria-pressed={followEnabled}
			aria-label="Follow"
			onClick={handleToggleFollow}
			className="h-6 min-h-6 px-1.5 text-[10px]"
		>
			{followedAgentLabel ? `follow: ${followedAgentLabel}` : "follow"}
		</Button>
	);
}

function LivingSearchControls({ vm }: { vm: LivingCanvasViewModel }) {
	const { mode, handleResetView } = vm;
	return (
		<div className="pointer-events-auto ml-auto flex min-w-0 max-w-full flex-wrap items-center justify-end gap-1.5">
			<LivingSearchInput vm={vm} />
			<LivingKindToggles vm={vm} />
			{mode === "organic" && <LivingFollowButton vm={vm} />}
			<Button
				type="button"
				variant="outline"
				size="sm"
				onClick={handleResetView}
				aria-label="Reset graph view (zoom and pan)"
				className="h-6 min-h-6 px-1.5 text-[10px]"
			>
				reset view
			</Button>
		</div>
	);
}

function LivingHudColumn({ vm }: { vm: LivingCanvasViewModel }) {
	const {
		hudSlot,
		motionPreference,
		setMotionPreference,
		reducedMotion,
		reducedByAutoMediaQuery,
		paletteSelectId,
		paletteId,
		handleSetPalette,
		hueCycle,
		handleToggleHueCycle,
		attract,
		handleToggleAttract,
	} = vm;
	return (
		<div className="pointer-events-none absolute inset-2 z-20 flex flex-col gap-1.5">
			<div className="flex shrink-0 flex-wrap items-start gap-1.5 pointer-events-none">
				<LivingModeToggles vm={vm} />
				<LivingSearchControls vm={vm} />
			</div>
			<LivingMotionControls
				hudSlot={hudSlot}
				motionPreference={motionPreference}
				setMotionPreference={setMotionPreference}
				reducedMotion={reducedMotion}
				reducedByAutoMediaQuery={reducedByAutoMediaQuery}
				paletteSelectId={paletteSelectId}
				paletteId={paletteId}
				onSetPalette={handleSetPalette}
				hueCycle={hueCycle}
				onToggleHueCycle={handleToggleHueCycle}
				attract={attract}
				onToggleAttract={handleToggleAttract}
			/>
		</div>
	);
}

function LivingCaptionLine({ caption }: { caption: ActionCaption | null }) {
	return (
		<div
			aria-live="polite"
			aria-atomic="true"
			className="absolute bottom-2 right-2 z-10 max-w-[40%] pointer-events-none"
		>
			{caption && (
				<p className="truncate rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)]/90 px-2 py-0.5 text-[10px] font-mono text-[var(--color-fg-2)]">
					<span
						aria-hidden="true"
						className="mr-1.5 inline-block h-1.5 w-1.5 rounded-full align-middle"
						style={{ background: captionDotColor(caption.decision) }}
					/>
					<span title={caption.text}>{caption.text}</span>
					<span className="sr-only"> {caption.decision}</span>
				</p>
			)}
		</div>
	);
}

function LivingCanvasElement({ vm }: { vm: LivingCanvasViewModel }) {
	const {
		canvasRef,
		handlePointerDown,
		handlePointerMove,
		handlePointerUp,
		handlePointerLeave,
		handleClick,
		handleDoubleClick,
		handleKeyDown,
	} = vm;
	return (
		<canvas
			ref={canvasRef}
			tabIndex={0}
			role="img"
			aria-label="Living graph of governed AI agent activity. Scroll to zoom, drag to pan. Press Escape to clear the selection."
			className="absolute inset-0 w-full h-full focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
			onPointerDown={handlePointerDown}
			onPointerMove={handlePointerMove}
			onPointerUp={handlePointerUp}
			onPointerCancel={handlePointerUp}
			onPointerLeave={handlePointerLeave}
			onClick={handleClick}
			onDoubleClick={handleDoubleClick}
			onKeyDown={handleKeyDown}
		/>
	);
}

export function LivingCanvasView({ vm }: { vm: LivingCanvasViewModel }) {
	const {
		containerRef,
		tooltipRef,
		rootClassName,
		rootStyle,
		isEmpty,
		feedSettled,
		hideHud,
		caption,
		summary,
	} = vm;
	return (
		<div
			ref={containerRef}
			className={rootClassName}
			data-living-quality="0"
			style={rootStyle}
		>
			{showLivingEmptyOverlay(isEmpty, feedSettled) && (
				<LivingEmptyOverlay />
			)}
			<LivingCanvasElement vm={vm} />
			<div
				ref={tooltipRef}
				aria-hidden
				className="absolute top-0 left-0 pointer-events-none z-10 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] px-1.5 py-0.5 text-[10px] font-mono text-[var(--color-fg-2)] whitespace-nowrap transition-opacity duration-100"
				style={TOOLTIP_STYLE}
			/>
			{!hideHud && <LivingHudColumn vm={vm} />}
			{!hideHud && <LivingCaptionLine caption={caption} />}
			<span className="sr-only" aria-live="polite">
				{summary}
			</span>
		</div>
	);
}
