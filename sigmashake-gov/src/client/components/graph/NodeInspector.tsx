import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { ElectricBorder } from "../bits";
import { Badge, badgeClass } from "../ui/badge";
import { IconButton } from "../ui/button";
import type {
	LivingNode,
	LivingNodeKind,
} from "./living/living-graph-model";
import { Eyebrow } from "../ui/section-header";
import { DECISION_COLOR } from "../ui/tone";
import { ToneText } from "../ui/tone-text";

const LINK_CHIP = badgeClass({
	variant: "outline",
	className:
		"no-underline hover:bg-[var(--ds-bg-subtle)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
});

const CARD_WIDTH = 320;
const MARGIN = 8;
const OFFSET = 12;

interface NodeInspectorProps {
	burst: EvalBurst | null;
	livingNode?: LivingNode | null;
	anchor: { x: number; y: number } | null;
	onClose(): void;
}

function clampCardPosition(
	anchor: { x: number; y: number },
	rect: { width: number; height: number },
	vw: number,
	vh: number,
): { left: number; top: number } {
	const cardH = rect.height > 0 ? rect.height : 280;
	const cardW = rect.width > 0 ? rect.width : CARD_WIDTH;

	let left =
		anchor.x + OFFSET + cardW > vw
			? anchor.x - OFFSET - cardW
			: anchor.x + OFFSET;
	let top =
		anchor.y + OFFSET + cardH > vh
			? anchor.y - OFFSET - cardH
			: anchor.y + OFFSET;

	left = Math.min(Math.max(MARGIN, left), vw - cardW - MARGIN);
	top = Math.min(Math.max(MARGIN, top), vh - cardH - MARGIN);
	return { left, top };
}

function useCloseOnDismiss(
	hasTarget: boolean,
	cardRef: React.RefObject<HTMLDivElement | null>,
	onClose: () => void,
): void {
	useEffect(() => {
		if (!hasTarget) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") onClose();
		};
		const onDown = (e: MouseEvent) => {
			if (cardRef.current && !cardRef.current.contains(e.target as Node)) {
				onClose();
			}
		};
		document.addEventListener("keydown", onKey);
		document.addEventListener("mousedown", onDown);
		return () => {
			document.removeEventListener("keydown", onKey);
			document.removeEventListener("mousedown", onDown);
		};
	}, [hasTarget, onClose, cardRef]);
}

function Dt({ children }: { children: React.ReactNode }): React.ReactElement {
	return <dt className="text-[var(--color-fg-4)]">{children}</dt>;
}

function LivingSection({ node }: { node: LivingNode }): React.ReactElement {
	return (
		<div className="flex flex-col gap-2">
			<div className="flex items-center gap-2 min-w-0">
				<Badge variant="outline" className="uppercase tracking-wider shrink-0">
					{livingKindLabel(node)}
				</Badge>
				<span className="text-[var(--color-fg-1)] break-all">{node.label}</span>
			</div>
			<dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-[11px]">
				<Dt>touches</Dt>
				<dd className="text-[var(--color-fg-2)] tabular-nums">{node.count}</dd>
				{node.sessionKey && (
					<>
						<Dt>session</Dt>
						<dd className="text-[var(--color-fg-2)] break-all">
							{node.sessionKey}
						</dd>
					</>
				)}
				{node.model && (
					<>
						<Dt>model</Dt>
						<dd className="text-[var(--color-fg-2)] break-all">
							<Badge variant="purple">{node.model}</Badge>
						</dd>
					</>
				)}
				<Dt>last touched</Dt>
				<dd className="text-[var(--color-fg-2)]">
					{formatAge(Date.now() - node.lastSeenMs)}
				</dd>
			</dl>
		</div>
	);
}

function formatEvalDuration(durationMs: number): string {
	return durationMs < 1
		? `${(durationMs * 1000).toFixed(0)}µs`
		: `${durationMs.toFixed(2)}ms`;
}

function formatToolDuration(ms: number): string {
	return ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${ms.toFixed(0)}ms`;
}

function BurstDetails({
	burst,
	durationMs,
	age,
}: {
	burst: EvalBurst;
	durationMs: number;
	age: number;
}): React.ReactElement {
	return (
		<dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-[11px]">
			<Dt>rule</Dt>
			<dd className="text-[var(--color-fg-2)] break-all">
				{burst.rule_id ?? "—"}
			</dd>

			<Dt>client</Dt>
			<dd className="text-[var(--color-fg-2)]">{burst.client}</dd>

			<Dt>agent</Dt>
			<dd className="text-[var(--color-fg-2)]">
				{burst.agent_id ? (
					<Badge variant="purple">{burst.agent_id}</Badge>
				) : (
					<span className="text-[var(--color-fg-4)]">—</span>
				)}
			</dd>

			<Dt>eval duration</Dt>
			<dd className="text-[var(--color-fg-2)]">{formatEvalDuration(durationMs)}</dd>

			{burst.complete_duration_ms != null && burst.complete_duration_ms > 0 && (
				<>
					<Dt>tool duration</Dt>
					<dd className="text-[var(--color-fg-2)]">
						{formatToolDuration(burst.complete_duration_ms)}
					</dd>
				</>
			)}

			{burst.message && (
				<>
					<Dt>reason</Dt>
					<dd className="text-[var(--color-fg-2)] break-words">
						{burst.message}
					</dd>
				</>
			)}

			{(burst.input_tokens != null || burst.output_tokens != null) && (
				<>
					<Dt>tokens</Dt>
					<dd className="text-[var(--color-fg-2)]">
						{formatTokens(burst.input_tokens, burst.output_tokens)}
					</dd>
				</>
			)}

			<Dt>age</Dt>
			<dd className="text-[var(--color-fg-2)]">{formatAge(age)}</dd>

			<Dt>timestamp</Dt>
			<dd className="text-[var(--color-fg-2)]">
				{new Date(burst.ts_ms).toLocaleString()}
			</dd>
		</dl>
	);
}

function BurstLinks({ burst }: { burst: EvalBurst }): React.ReactElement {
	return (
		<div className="flex flex-wrap gap-1">
			{burst.audit_id && (
				<a
					href={`/audit?id=${encodeURIComponent(burst.audit_id)}`}
					className={LINK_CHIP}
					title="Open full audit record"
				>
					audit ↗
				</a>
			)}
			{burst.rule_id && (
				<a
					href={`/rules#${encodeURIComponent(burst.rule_id)}`}
					className={LINK_CHIP}
					title="Jump to rule"
				>
					rule ↗
				</a>
			)}
		</div>
	);
}

function BurstSection({
	burst,
	color,
	durationMs,
	age,
}: {
	burst: EvalBurst;
	color: string;
	durationMs: number;
	age: number;
}): React.ReactElement {
	return (
		<>
			<div className="flex items-center gap-2">
				<span
					className="w-2 h-2 rounded-full"
					style={{ background: color }}
					aria-hidden
				/>
				<ToneText color={color} className="uppercase tracking-wider">
					{burst.decision}
				</ToneText>
				<span className="text-[var(--color-fg-4)]">·</span>
				<span className="text-[var(--color-fg-1)]">{burst.tool}</span>
			</div>

			<BurstDetails burst={burst} durationMs={durationMs} age={age} />

			{burst.input_preview && (
				<div>
					<Eyebrow as="div" className="mb-1">
						input
					</Eyebrow>
					<pre className="bg-[var(--color-surface-0)] border border-[var(--color-line-0)] rounded-sm p-2 text-[10px] text-[var(--color-fg-2)] whitespace-pre-wrap break-all max-h-48 overflow-y-auto">
						{burst.input_preview}
					</pre>
				</div>
			)}

			<BurstLinks burst={burst} />
		</>
	);
}

function NoEvalNotice({ hasLivingNode }: { hasLivingNode: boolean }): React.ReactElement {
	return (
		<p className="text-[11px] text-[var(--color-fg-4)]">
			{hasLivingNode
				? "This session is not live — its last tool call is no longer in the graph window."
				: "No eval for this node is in the loaded window — its most recent tool call has aged out of the graph's burst buffer."}
		</p>
	);
}

type CardPos = { left: number; top: number };

const OFFSCREEN: CardPos = { left: -9999, top: -9999 };

function useClampedPosition(
	hasTarget: boolean,
	anchor: { x: number; y: number } | null,
	cardRef: React.RefObject<HTMLDivElement | null>,
	setPos: (pos: CardPos) => void,
	deps: { burst: EvalBurst | null; livingNode: LivingNode | null },
): void {
	const { burst, livingNode } = deps;
	useLayoutEffect(() => {
		if (!hasTarget || !anchor || !cardRef.current) return;
		const rect = cardRef.current.getBoundingClientRect();
		setPos(clampCardPosition(anchor, rect, window.innerWidth, window.innerHeight));
	}, [hasTarget, burst, livingNode, anchor]);
}

function isEmphasized(livingNode: LivingNode | null): boolean {
	return (
		livingNode?.lastDecision === "block" || livingNode?.lastDecision === "ask"
	);
}

function inspectorColor(
	burst: EvalBurst | null,
	livingNode: LivingNode | null,
): string {
	const decision = burst?.decision ?? livingNode?.lastDecision ?? null;
	return (decision && DECISION_COLOR[decision]) || "var(--ds-decision-shadow)";
}

function InspectorBody({
	burst,
	livingNode,
	onClose,
}: {
	burst: EvalBurst | null;
	livingNode: LivingNode | null;
	onClose(): void;
}): React.ReactElement {
	const color = inspectorColor(burst, livingNode);
	const durationMs = burst ? burst.duration_ns / 1_000_000 : 0;
	const age = burst ? Date.now() - burst.ts_ms : 0;

	return (
		<div
			className="flex flex-col gap-3 text-[12px] font-mono rounded-md border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-4"
			style={{ maxHeight: "80vh", overflowY: "auto" }}
		>
			<div className="flex items-center justify-between">
				<Eyebrow as="span">node · inspect</Eyebrow>
				<IconButton
					size="sm"
					onClick={onClose}
					aria-label="Close inspector"
					title="Close inspector"
				>
					✕
				</IconButton>
			</div>

			{livingNode && <LivingSection node={livingNode} />}

			{burst ? (
				<BurstSection
					burst={burst}
					color={color}
					durationMs={durationMs}
					age={age}
				/>
			) : (
				<NoEvalNotice hasLivingNode={livingNode !== null} />
			)}
		</div>
	);
}

export function NodeInspector(
	props: NodeInspectorProps,
): React.ReactElement | null {
	const { burst, anchor, onClose } = props;
	const livingNode = props.livingNode ?? null;
	const hasTarget = burst !== null || livingNode !== null;
	const emphasize = isEmphasized(livingNode);
	const cardRef = useRef<HTMLDivElement>(null);
	const [pos, setPos] = useState<CardPos>(OFFSCREEN);

	useCloseOnDismiss(hasTarget, cardRef, onClose);
	useClampedPosition(hasTarget, anchor, cardRef, setPos, { burst, livingNode });

	useEffect(() => {
		setPos({ left: -9999, top: -9999 });
	}, []);

	if (!hasTarget || !anchor) return null;

	const body = (
		<InspectorBody burst={burst} livingNode={livingNode} onClose={onClose} />
	);

	return (
		<div
			ref={cardRef}
			className="fixed z-50 shadow-[var(--ds-shadow-high)] rounded-md"
			style={{
				left: pos.left,
				top: pos.top,
				width: `min(${CARD_WIDTH}px, calc(100vw - 16px))`,
			}}
		>
			{emphasize ? (
				<ElectricBorder
					color={
						livingNode?.lastDecision === "ask"
							? "var(--ds-decision-ask)"
							: "var(--ds-decision-block)"
					}
					speed={1.2}
					chaos={0.14}
					borderRadius={8}
					className="rounded-md"
				>
					{body}
				</ElectricBorder>
			) : (
				body
			)}
		</div>
	);
}

function livingKindLabel(node: LivingNode): string {
	switch (node.tree) {
		case "repo":
			return "repository";
		case "dir":
			return "directory";
		case "file":
			return "file";
		default:
			return LIVING_KIND_LABELS[node.kind];
	}
}

const LIVING_KIND_LABELS: Readonly<Record<LivingNodeKind, string>> =
	Object.freeze({
		agent: "agent",
		tool: "tool",
		fs: "path",
		net: "host",
		rule: "rule",
		host: "machine",
	});

function formatAge(ms: number): string {
	if (ms < 1500) return "just now";
	const s = Math.floor(ms / 1000);
	if (s < 60) return `${s}s ago`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m${s % 60}s ago`;
	const h = Math.floor(m / 60);
	return `${h}h${m % 60}m ago`;
}

function formatTokenCount(n: number): string {
	if (n < 1000) return String(n);
	if (n < 10_000) return `${(n / 1000).toFixed(1)}K`;
	if (n < 1_000_000) return `${Math.round(n / 1000)}K`;
	return `${(n / 1_000_000).toFixed(1)}M`;
}

function formatTokens(
	inputTokens: number | undefined,
	outputTokens: number | undefined,
): string {
	const parts: string[] = [];
	if (inputTokens != null) parts.push(`${formatTokenCount(inputTokens)} in`);
	if (outputTokens != null) parts.push(`${formatTokenCount(outputTokens)} out`);
	return parts.length > 0 ? parts.join(" · ") : "—";
}
