import { useEffect, useMemo, useRef, type ReactNode } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { animate } from "../../lib/anima";
import {
	friendlyClient,
	friendlyToolVerb,
	isInternalTool,
} from "../../lib/tool-explainer";
import { Noise } from "../bits";
import { formatTokenCount, sessionKeyOf } from "./types";
import { ListRowButton } from "../ui/card";
import { Eyebrow } from "../ui/section-header";
import { DECISION_COLOR, toneTextStyle } from "../ui/tone";

function FeedRow({ children }: { children: ReactNode }): React.ReactElement {
	const ref = useRef<HTMLDivElement>(null);
	useEffect(() => {
		const el = ref.current;
		if (!el) return;
		animate(el, { opacity: [0, 1], scale: [0.96, 1], duration: 180 });
	}, []);
	return (
		<div
			ref={ref}
			className="relative"
			style={{ opacity: 0, transform: "scale(0.96)" }}
		>
			{children}
		</div>
	);
}

interface ActivityFeedProps {
	bursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null): void;
}

const MAX_FEED_CARDS = 200;

function relativeTime(tsMs: number): string {
	const delta = Date.now() - tsMs;
	if (delta < 2000) return "now";
	if (delta < 60_000) return `${Math.floor(delta / 1000)}s ago`;
	if (delta < 3_600_000) return `${Math.floor(delta / 60_000)}m ago`;
	return `${Math.floor(delta / 3_600_000)}h ago`;
}

function formatDuration(ns: number): string {
	const ms = ns / 1_000_000;
	if (ms < 1000) return `${Math.round(ms)}ms`;
	if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
	return `${Math.floor(ms / 60_000)}m${Math.floor((ms % 60_000) / 1000)}s`;
}

const DECISION_PILL_LABEL: Readonly<Record<string, string>> = {
	allow: "Allowed",
	block: "Blocked",
	ask: "Held",
	force: "Forced",
	log: "Logged",
};

export function decisionPillLabel(decision: string): string {
	return Object.hasOwn(DECISION_PILL_LABEL, decision)
		? (DECISION_PILL_LABEL[decision] as string)
		: decision;
}

function groupSessions(
	bursts: readonly EvalBurst[],
): [string, EvalBurst[]][] {
	const map = new Map<string, EvalBurst[]>();
	for (const b of bursts) {
		if (isInternalTool(b.tool)) continue;
		const key = sessionKeyOf(b);
		let list = map.get(key);
		if (!list) {
			list = [];
			map.set(key, list);
		}
		list.push(b);
	}
	const entries = Array.from(map.entries());
	entries.sort((a, b) => {
		const aLast = a[1][a[1].length - 1]?.ts_ms ?? 0;
		const bLast = b[1][b[1].length - 1]?.ts_ms ?? 0;
		return bLast - aLast;
	});
	return entries;
}

function EmptyFeed(): React.ReactElement {
	return (
		<div className="bits-empty-state-surface flex-1 flex flex-col items-center justify-center text-center px-4">
			<div className="absolute inset-0 opacity-15 pointer-events-none">
				<Noise patternAlpha={8} />
			</div>
			<Eyebrow className="relative mb-2">feed · idle</Eyebrow>
			<p className="relative text-[11px] font-mono text-[var(--color-fg-4)] max-w-[260px]">
				Each entry is one tool call your AI agent made.
				<br />
				Color = the ssg rule decision.
			</p>
		</div>
	);
}

function TokenBadge({
	inTok,
	outTok,
}: {
	inTok: number;
	outTok: number;
}): React.ReactElement | null {
	if (!(inTok > 0 || outTok > 0)) return null;
	return (
		<span
			className="font-mono"
			title={`Input: ${inTok} tokens · Output: ${outTok} tokens`}
		>
			↓{formatTokenCount(inTok)} ↑
			{formatTokenCount(outTok)}
		</span>
	);
}

interface FeedCardProps {
	burst: EvalBurst;
	selectedId: string | null;
	onSelect(id: string | null): void;
}

function FeedCard({
	burst: b,
	selectedId,
	onSelect,
}: FeedCardProps): React.ReactElement {
	const cardId = b.audit_id ?? `${b.ts_ms}:${b.tool}`;
	const isSelected = cardId === selectedId;
	const decisionColor =
		DECISION_COLOR[b.decision] ?? "var(--ds-decision-shadow)";
	const inTok = b.input_tokens ?? 0;
	const outTok = b.output_tokens ?? 0;

	return (
		<FeedRow>
			<span
				className="absolute -left-[9px] top-1/2 -translate-y-1/2 w-[6px] h-[6px] rounded-full border border-[var(--color-surface-1)]"
				style={{ background: decisionColor }}
			/>
			<ListRowButton
				variant="item"
				selected={isSelected}
				title={isSelected ? `Hide details for "${b.tool}"` : `Show details for "${b.tool}"`}
				onClick={() => onSelect(isSelected ? null : cardId)}
				className="text-[11.5px]"
			>
				<span
					className="flex-1 font-medium truncate text-[var(--color-fg-1)]"
					title={b.tool}
				>
					{friendlyToolVerb(b.tool)}
				</span>

				<span className="shrink-0 flex items-center gap-2 text-[9px] text-[var(--color-fg-4)]">
					<TokenBadge inTok={inTok} outTok={outTok} />
					{b.duration_ns > 0 && <span>{formatDuration(b.duration_ns)}</span>}
					<span
						className="px-1.5 py-px rounded text-[9px] font-semibold tracking-wide"
						style={{
							...toneTextStyle(decisionColor),
							background: `${decisionColor}22`,
						}}
					>
						{decisionPillLabel(b.decision)}
					</span>
					<span className="text-[var(--color-fg-4)]">
						{relativeTime(b.ts_ms)}
					</span>
				</span>
			</ListRowButton>
		</FeedRow>
	);
}

interface SessionGroupProps {
	sessionKey: string;
	sessionBursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null): void;
}

function SessionGroup({
	sessionKey,
	sessionBursts,
	selectedId,
	onSelect,
}: SessionGroupProps): React.ReactElement {
	const colonIdx = sessionKey.indexOf(":");
	const client = colonIdx >= 0 ? sessionKey.slice(0, colonIdx) : sessionKey;
	const latest = sessionBursts[sessionBursts.length - 1];
	const latestColor = latest
		? (DECISION_COLOR[latest.decision] ?? "var(--ds-decision-shadow)")
		: "var(--ds-decision-shadow)";
	const displayed = sessionBursts.slice(-MAX_FEED_CARDS).reverse();

	return (
		<div>
			<div className="flex items-center gap-2 mb-2 pb-1 border-b border-[var(--color-line-1)] text-[11px]">
				<span
					className="w-2 h-2 rounded-full shrink-0"
					style={{ background: latestColor }}
				/>
				<span className="text-[var(--color-fg-1)] font-medium">
					{friendlyClient(client)}
				</span>
				<span className="ml-auto text-[10px] text-[var(--color-fg-4)]">
					{sessionBursts.length}{" "}
					{sessionBursts.length === 1 ? "action" : "actions"}
				</span>
			</div>

			<div className="relative pl-4">
				<div
					className="absolute left-[7px] top-0 bottom-0 w-px"
					style={{ background: `${latestColor}33` }}
				/>
				<div className="space-y-1.5">
					{displayed.map((b) => (
						<FeedCard
							key={b.audit_id ?? `${b.ts_ms}:${b.tool}`}
							burst={b}
							selectedId={selectedId}
							onSelect={onSelect}
						/>
					))}
				</div>
			</div>
		</div>
	);
}

export function ActivityFeed(props: ActivityFeedProps): React.ReactElement {
	const { bursts, selectedId, onSelect } = props;

	const sessions = useMemo(() => groupSessions(bursts), [bursts]);

	if (bursts.length === 0) return <EmptyFeed />;

	return (
		<div className="flex-1 min-h-0 overflow-y-auto px-3 py-3 space-y-5">
			{sessions.map(([sessionKey, sessionBursts]) => (
				<SessionGroup
					key={sessionKey}
					sessionKey={sessionKey}
					sessionBursts={sessionBursts}
					selectedId={selectedId}
					onSelect={onSelect}
				/>
			))}
		</div>
	);
}
