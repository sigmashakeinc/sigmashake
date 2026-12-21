import { useEffect, useRef, useState } from "react";
import type {
	LivingFileStat,
	LivingModelMix,
	LivingStats,
	LivingToolStat,
} from "./living-graph-model";
import { resolveMotion, useMotionPreference } from "./motion-preference";
import { LiveCounter } from "../../ui/live-counter";
import { Eyebrow } from "../../ui/section-header";

export const HUD_FILES_LIMIT = 8;

export function hudFileRows(
	stats: LivingStats | null,
	limit: number = HUD_FILES_LIMIT,
): readonly LivingFileStat[] {
	if (!stats || limit <= 0) return [];
	return stats.files.slice(0, limit);
}

export function hudToolRows(stats: LivingStats | null): readonly LivingToolStat[] {
	return stats ? stats.tools : [];
}

export interface HudTotals {
	readonly calls: number;
	readonly added: number;
	readonly removed: number;
	readonly blocks: number;
}

const ZERO_TOTALS: HudTotals = Object.freeze({
	calls: 0,
	added: 0,
	removed: 0,
	blocks: 0,
});

export function hudTotals(stats: LivingStats | null): HudTotals {
	return stats ? stats.totals : ZERO_TOTALS;
}

const ZERO_MODELS: LivingModelMix = Object.freeze({
	grok45: 0,
	grok46: 0,
	other: 0,
	unknown: 0,
});

export function hudModelMix(stats: LivingStats | null): LivingModelMix {
	return stats ? stats.models : ZERO_MODELS;
}

export function hudModelMixVisible(mix: LivingModelMix): boolean {
	return mix.grok45 + mix.grok46 + mix.other + mix.unknown > 0;
}

export function hudFileBasename(path: string): string {
	if (!path) return path;
	const idx = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
	if (idx === -1) return path;
	const tail = path.slice(idx + 1);
	return tail.length > 0 ? tail : path;
}

export interface LivingHudProps {
	stats: LivingStats | null;
	className?: string;
	reducedMotion?: boolean;
}

function useMediaReducedMotion(): boolean {
	const [mediaReduced, setMediaReduced] = useState(false);
	useEffect(() => {
		if (typeof window === "undefined" || !window.matchMedia) return undefined;
		const mql = window.matchMedia("(prefers-reduced-motion: reduce)");
		setMediaReduced(mql.matches);
		const onChange = (e: MediaQueryListEvent): void => setMediaReduced(e.matches);
		mql.addEventListener("change", onChange);
		return () => mql.removeEventListener("change", onChange);
	}, []);
	return mediaReduced;
}

function ToolRow({ stat }: { stat: LivingToolStat }): React.ReactElement {
	return (
		<li className="flex items-center justify-between gap-2">
			<span className="truncate text-[var(--color-fg-2)]" title={stat.tool}>
				{stat.tool}
			</span>
			<span className="flex items-center gap-1 tabular-nums text-[var(--color-fg-3)]">
				{stat.count}
				{stat.blocks > 0 && (
					<span
						className="rounded-sm bg-[var(--ds-decision-block)]/20 px-1 text-[var(--ds-text-primary)]"
						title={`${stat.blocks} blocked`}
					>
						{stat.blocks}
					</span>
				)}
			</span>
		</li>
	);
}

function FileRow({ stat }: { stat: LivingFileStat }): React.ReactElement {
	return (
		<li className="flex items-center justify-between gap-2" title={stat.path}>
			<span className="truncate text-[var(--color-fg-2)]">
				{hudFileBasename(stat.path)}
			</span>
			<span className="shrink-0 tabular-nums text-[10px]">
				{stat.added > 0 && (
					<span className="text-[var(--color-decision-allow)]">+{stat.added}</span>
				)}
				{stat.added > 0 && stat.removed > 0 && (
					<span className="text-[var(--color-fg-4)]">/</span>
				)}
				{stat.removed > 0 && (
					<span className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2">−{stat.removed}</span>
				)}
				{stat.added === 0 && stat.removed === 0 && (
					<span className="text-[var(--color-fg-4)]">·</span>
				)}
			</span>
		</li>
	);
}

function TotalCount({
	value,
	reduced,
	className,
}: {
	value: number;
	reduced: boolean;
	className: string;
}): React.ReactElement {
	if (reduced) {
		return <span className={className}>{value.toLocaleString()}</span>;
	}
	return <LiveCounter value={value} className={className} />;
}

export const HUD_FADE_PX = 28;

export function hudScrollState(box: {
	scrollHeight: number;
	clientHeight: number;
	scrollTop: number;
}): { scrollable: boolean; atEnd: boolean } {
	const scrollable = box.scrollHeight - box.clientHeight > 1;
	const atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 1;
	return { scrollable, atEnd };
}

const SECTION_CLASS =
	"pointer-events-auto max-w-[190px] rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] px-2 py-1.5";

function ModelsSection({
	models,
}: {
	models: ReturnType<typeof hudModelMix>;
}): React.ReactElement {
	return (
		<section className={SECTION_CLASS}>
			<Eyebrow className="mb-1">models</Eyebrow>
			<div className="flex flex-wrap gap-x-2 gap-y-0.5 tabular-nums text-[var(--color-fg-3)]">
				{models.grok45 > 0 && <span title="grok-4.5">4.5·{models.grok45}</span>}
				{models.grok46 > 0 && <span title="grok-4.6">4.6·{models.grok46}</span>}
				{models.other > 0 && <span title="other model">o·{models.other}</span>}
				{models.unknown > 0 && (
					<span title="unknown / omitted model">?·{models.unknown}</span>
				)}
			</div>
		</section>
	);
}

function ToolsSection({
	tools,
}: {
	tools: ReturnType<typeof hudToolRows>;
}): React.ReactElement {
	return (
		<section className={SECTION_CLASS}>
			<Eyebrow className="mb-1">tools</Eyebrow>
			{tools.length === 0 ? (
				<p className="text-[var(--color-fg-4)]">—</p>
			) : (
				<ul className="space-y-0.5">
					{tools.map((t) => (
						<ToolRow key={t.tool} stat={t} />
					))}
				</ul>
			)}
		</section>
	);
}

function FilesSection({
	files,
}: {
	files: ReturnType<typeof hudFileRows>;
}): React.ReactElement {
	return (
		<section className={SECTION_CLASS}>
			<Eyebrow className="mb-1">files</Eyebrow>
			{files.length === 0 ? (
				<p className="text-[var(--color-fg-4)]">—</p>
			) : (
				<ul className="space-y-0.5">
					{files.map((f) => (
						<FileRow key={f.fileId} stat={f} />
					))}
				</ul>
			)}
		</section>
	);
}

function LinesSection({
	totals,
	reduced,
}: {
	totals: ReturnType<typeof hudTotals>;
	reduced: boolean;
}): React.ReactElement {
	return (
		<section className={SECTION_CLASS}>
			<Eyebrow className="mb-1">lines</Eyebrow>
			<div className="flex items-center gap-3 tabular-nums">
				<span className="flex items-center gap-0.5 text-[var(--color-decision-allow)]">
					+
					<TotalCount
						value={totals.added}
						reduced={reduced}
						className="text-[var(--color-decision-allow)]"
					/>
				</span>
				<span className="flex items-center gap-0.5 text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2">
					−
					<TotalCount
						value={totals.removed}
						reduced={reduced}
						className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
					/>
				</span>
			</div>
		</section>
	);
}

function useHudScroll(): {
	boxRef: React.RefObject<HTMLDivElement | null>;
	scrollable: boolean;
	atEnd: boolean;
	measure: () => void;
} {
	const boxRef = useRef<HTMLDivElement>(null);
	const [scrollable, setScrollable] = useState(false);
	const [atEnd, setAtEnd] = useState(true);
	const measure = () => {
		const box = boxRef.current;
		if (!box) return;
		const next = hudScrollState(box);
		setScrollable(next.scrollable);
		setAtEnd(next.atEnd);
	};
	useEffect(measure);
	useEffect(() => {
		const box = boxRef.current;
		if (!box || typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(box);
		return () => observer.disconnect();
	}, []);
	return { boxRef, scrollable, atEnd, measure };
}

export function LivingHud({
	stats,
	className,
	reducedMotion,
}: LivingHudProps): React.ReactElement {
	const { preference } = useMotionPreference();
	const mediaReduced = useMediaReducedMotion();
	const motion = resolveMotion({
		explicitProp: reducedMotion,
		preference,
		mediaQueryReduced: mediaReduced,
	});

	const tools = hudToolRows(stats);
	const files = hudFileRows(stats);
	const totals = hudTotals(stats);
	const models = hudModelMix(stats);
	const showModels = hudModelMixVisible(models);

	const { boxRef, scrollable, atEnd, measure } = useHudScroll();

	return (
		<div
			ref={boxRef}
			role="region"
			aria-label="Activity metrics"
			tabIndex={scrollable ? 0 : undefined}
			onScroll={measure}
			className={`pointer-events-auto flex flex-col gap-1.5 text-[10px] font-mono [overflow-anchor:none] [scrollbar-color:var(--color-line-2)_transparent] [scrollbar-width:thin] focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)] ${className ?? ""}`}
			style={
				scrollable && !atEnd
					? {
							maskImage: `linear-gradient(to bottom, black calc(100% - ${HUD_FADE_PX}px), transparent)`,
						}
					: undefined
			}
		>
			{showModels && <ModelsSection models={models} />}
			<ToolsSection tools={tools} />
			<FilesSection files={files} />
			<LinesSection totals={totals} reduced={motion.reducedMotion} />
		</div>
	);
}
