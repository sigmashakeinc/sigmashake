import { useEffect, useRef, useState } from "react";
import { animate, shouldReduceMotion } from "../../lib/anima";
import { csrfHeaders } from "../../lib/csrf";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import {
	explainToolCall,
	friendlyClient,
	isInternalTool,
} from "../../lib/tool-explainer";
import {
	extractCommand,
	formatFullTimestamp,
	relativeTime,
} from "../../lib/utils";
import { Badge } from "./badge";
import { DECISION_BORDER_L_CLASS } from "./tone";
import { FieldTable } from "./formatted-input";
import { canRevertAllow, runRevertToggle } from "./revert-allow";
import { Eyebrow } from "./section-header";
import { after } from "../../lib/timers";

export interface LogEntryData {
	id: string;
	tool: string;
	input: string;
	decision: string;
	rule_id: string | null;
	source_file: string | null;
	timestamp: number;
	client: string | null;
	duration_ns?: number | null;
	rules_evaluated?: number | null;
	rule_message?: string | null;
}

const DECISION_VARIANT: Record<
	string,
	"green" | "red" | "amber" | "blue" | "gray"
> = {
	allow: "green",
	block: "red",
	force: "blue",
	ask: "amber",
	log: "gray",
};

const DECISION_LABEL: Record<string, string> = {
	allow: "Allowed",
	block: "Blocked",
	force: "Forced",
	ask: "Held",
	log: "Logged",
};

const DECISION_BORDER: Record<string, string> = {
	allow: DECISION_BORDER_L_CLASS.allow,
	block: DECISION_BORDER_L_CLASS.block,
	force: DECISION_BORDER_L_CLASS.force,
	ask: DECISION_BORDER_L_CLASS.ask,
	log: "border-l-[var(--ds-border-strong)]",
};

function formatLatency(ns: number | null | undefined): string | null {
	if (ns == null) return null;
	if (ns < 1_000_000) return `${(ns / 1000).toFixed(0)}µs`;
	return `${(ns / 1_000_000).toFixed(1)}ms`;
}

function MetaField({
	label,
	value,
	mono,
	children,
}: {
	label: string;
	value?: string;
	mono?: boolean;
	children?: React.ReactNode;
}) {
	return (
		<div>
			<Eyebrow as="div" className="mb-1">{label}</Eyebrow>
			{children ?? (
				<span
					className={`text-[var(--color-fg-1)] text-xs ${mono ? "font-mono" : ""} break-all`}
				>
					{value ?? "—"}
				</span>
			)}
		</div>
	);
}

function CopyButton({ text }: { text: string }) {
	const [copied, setCopied] = useState(false);
	return (
		<button
			type="button"
			title="Copy this entry's raw tool-call JSON to the clipboard"
			onClick={async (e) => {
				e.stopPropagation();
				try {
					await navigator.clipboard.writeText(text);
					setCopied(true);
					after(1500, () => setCopied(false));
				} catch {
				}
			}}
			className="text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] hover:text-[var(--color-fg-1)] border border-[var(--color-line-1)] hover:border-[var(--color-line-2)] rounded-sm px-2 py-1 transition-colors cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
		>
			{copied ? "✓ copied" : "copy json"}
		</button>
	);
}

type AllowState = "idle" | "saving" | "done" | "error";

const ALLOW_LABEL: Record<AllowState, string> = {
	idle: "Allow through",
	saving: "allowing…",
	done: "✓ allowed through",
	error: "failed — retry",
};

const ALLOW_COLORS: Record<AllowState, string> = {
	idle: "border border-[var(--ds-border-strong)] text-[var(--ds-decision-allow)] bg-[var(--ds-bg-surface)] hover:bg-[color-mix(in_srgb,var(--ds-decision-allow)_12%,var(--ds-bg-surface))]",
	saving:
		"border border-[var(--ds-border-strong)] text-[var(--ds-decision-allow)] bg-[var(--ds-bg-surface)] hover:bg-[color-mix(in_srgb,var(--ds-decision-allow)_12%,var(--ds-bg-surface))]",
	done: "border border-[var(--ds-decision-allow)] text-[var(--ds-decision-allow)] bg-[color-mix(in_srgb,var(--ds-decision-allow)_12%,var(--ds-bg-surface))]",
	error:
		"border border-[var(--ds-decision-block)] text-[var(--ds-text-primary)] hover:bg-[color-mix(in_srgb,var(--ds-decision-block)_12%,var(--ds-bg-surface))]",
};

async function postAllowThrough(row: LogEntryData): Promise<AllowState> {
	try {
		const r = await fetch("/api/autopilot/allow-through", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				...csrfHeaders(),
			},
			body: JSON.stringify({
				tool: row.tool,
				input: row.input,
				rule_id: row.rule_id,
			}),
		});
		return r.ok ? "done" : "error";
	} catch {
		return "error";
	}
}

function AllowThroughButton({ row }: { row: LogEntryData }) {
	const [state, setState] = useState<AllowState>("idle");
	const label = ALLOW_LABEL[state];
	const locked = useRoleDisabled("approve", state === "saving" || state === "done");
	return (
		<button
			type="button"
			disabled={locked}
			title={roleLimit(
				"approve",
				"Allow this blocked action through from now on — writes a high-priority allow rule that overrides the block. Reversible from Rules.",
			)}
			onClick={async (e) => {
				e.stopPropagation();
				if (state === "saving" || state === "done") return;
				setState("saving");
				setState(await postAllowThrough(row));
			}}
			className={`inline-flex items-center gap-1 text-[10px] font-mono uppercase tracking-wider rounded-sm px-2 py-1 transition-colors cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)] disabled:cursor-default ${ALLOW_COLORS[state]}`}
		>
			{label}
		</button>
	);
}

function RevertAllowButton({ row }: { row: LogEntryData }) {
	const [state, setState] = useState<
		"idle" | "saving" | "reverted" | "error"
	>("idle");
	const locked = useRoleDisabled("rules_write", state === "saving");

	if (!canRevertAllow(row)) return null;
	const ruleId = row.rule_id;
	const sourceFile = row.source_file;

	async function toggle(): Promise<void> {
		const next = await runRevertToggle(
			state,
			async () => {
				const r = await fetch("/api/rules/toggle", {
					method: "POST",
					headers: {
						"Content-Type": "application/json",
						Accept: "application/json",
						"X-SSG-Human-Confirm": "1",
						...csrfHeaders(),
					},
					body: JSON.stringify({ ruleId, file: sourceFile }),
				});
				return r.ok;
			},
			() => setState("saving"),
		);
		setState(next);
	}

	if (state === "reverted") {
		return (
			<span className="inline-flex items-center gap-1.5 text-[10px] font-mono">
				<span
					className="text-[var(--ds-decision-ask)]"
					title={`Disabled rule ${ruleId} — it no longer allows this pattern. Other rules or the default policy may still apply.`}
				>
					✓ rule disabled
				</span>
				<button
					type="button"
					disabled={locked}
					title={roleLimit("rules_write", `Re-enable rule ${ruleId}`)}
					onClick={(e) => {
						e.stopPropagation();
						void toggle();
					}}
					className="underline text-[var(--color-fg-3)] hover:text-[var(--color-fg-1)] cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
				>
					undo
				</button>
			</span>
		);
	}

	return (
		<button
			type="button"
			disabled={locked}
			title={roleLimit(
				"rules_write",
				`Disable the rule (${ruleId}) that allowed this — future matches fall through to other rules/default policy. Reversible.`,
			)}
			onClick={(e) => {
				e.stopPropagation();
				if (state === "saving") return;
				void toggle();
			}}
			className={`inline-flex items-center gap-1 text-[10px] font-mono uppercase tracking-wider rounded-sm px-2 py-1 transition-colors cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)] disabled:cursor-default ${
				state === "error"
					? "border border-[var(--ds-decision-block)] text-[var(--ds-text-primary)] hover:bg-[color-mix(in_srgb,var(--ds-decision-block)_12%,var(--ds-bg-surface))]"
					: "border border-[var(--ds-border-strong)] text-[var(--ds-decision-ask)] bg-[var(--ds-bg-surface)] hover:bg-[color-mix(in_srgb,var(--ds-decision-ask)_12%,var(--ds-bg-surface))]"
			}`}
		>
			{state === "saving"
				? "reverting…"
				: state === "error"
					? "failed — retry"
					: "Revert (disable rule)"}
		</button>
	);
}

function detailTimestamp(timestamp: number): string {
	const tsSec = Number.isFinite(timestamp) ? timestamp : 0;
	return tsSec > 0
		? formatFullTimestamp(tsSec).replace(/ (AM|PM)$/i, "\u00a0$1")
		: "—";
}

function prettyInput(input: string): string {
	try {
		return JSON.stringify(JSON.parse(input), null, 2);
	} catch {
		return input;
	}
}

type Explanation = ReturnType<typeof explainToolCall>;

function DetailMeta({
	row,
	explanation,
}: {
	row: LogEntryData;
	explanation: Explanation;
}) {
	const variant = DECISION_VARIANT[row.decision] ?? "gray";
	const latency = formatLatency(row.duration_ns);
	return (
		<div className="grid grid-cols-2 @lg:grid-cols-3 @2xl:grid-cols-4 gap-x-6 gap-y-3">
			<MetaField label="When" value={detailTimestamp(row.timestamp)} />
			<MetaField label="Decision">
				<Badge variant={variant}>
					{DECISION_LABEL[row.decision] ?? row.decision}
				</Badge>
			</MetaField>
			<MetaField label="Action">
				<span className="text-xs text-[var(--color-fg-1)]">
					{explanation.headline}
					<span className="ml-2 text-[10px] font-mono text-[var(--ds-text-muted)]">
						({row.tool})
					</span>
				</span>
			</MetaField>
			{row.client && (
				<MetaField label="AI agent" value={friendlyClient(row.client)} />
			)}
			{row.rule_id && (
				<MetaField label="Rule ID">
					<a
						href={`/rules?highlight=${encodeURIComponent(row.rule_id)}`}
						className="text-xs text-[var(--color-brand-text)] hover:underline font-mono"
						onClick={(e) => e.stopPropagation()}
					>
						{row.rule_id}
					</a>
				</MetaField>
			)}
			{row.source_file && (
				<MetaField label="Source File" value={row.source_file} mono />
			)}
			{latency && <MetaField label="Latency" value={latency} mono />}
			{row.rules_evaluated != null && (
				<MetaField
					label="Rules Evaluated"
					value={`${row.rules_evaluated}`}
					mono
				/>
			)}
		</div>
	);
}

function DetailActions({ row }: { row: LogEntryData }) {
	const blocked = row.decision === "block" || row.decision === "deny";
	return (
		<div className="flex items-center justify-between gap-2">
			<div className="flex items-center gap-2 min-w-0">
				{blocked && <AllowThroughButton row={row} />}
				{row.decision === "allow" && <RevertAllowButton row={row} />}
				{row.rule_id && (
					<a
						href={`/rules?highlight=${encodeURIComponent(row.rule_id)}`}
						className="text-[10px] font-mono uppercase tracking-wider text-[var(--color-brand-text)]/70 hover:text-[var(--color-brand-text)] transition-colors"
						onClick={(e) => e.stopPropagation()}
					>
						→ view rule
					</a>
				)}
			</div>
			<CopyButton text={prettyInput(row.input)} />
		</div>
	);
}

export function LogEntryDetail({ row }: { row: LogEntryData }) {
	const explanation = explainToolCall(row.tool, row.input);

	return (
		<div className="@container px-3 py-3 space-y-4">
			<DetailMeta row={row} explanation={explanation} />

			{row.rule_message && (
				<div className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-0)] px-3 py-2.5">
					<Eyebrow as="div" className="mb-1">Rule reason</Eyebrow>
					<p className="text-xs text-[var(--color-fg-1)] leading-relaxed break-words">
						{row.rule_message}
					</p>
				</div>
			)}

			<div className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-0)] px-3 py-2.5">
				<Eyebrow as="div" className="mb-1">In plain English</Eyebrow>
				<div className="text-xs font-medium text-[var(--color-fg-1)] mb-1">
					{explanation.headline}
				</div>
				<p className="text-xs text-[var(--color-fg-2)] leading-relaxed">
					{explanation.detail}
				</p>
			</div>

			<div>
				<Eyebrow as="div" className="mb-2">Tool Input</Eyebrow>
				<FieldTable inputJson={row.input} />
			</div>

			<DetailActions row={row} />
		</div>
	);
}

function previewOf(row: LogEntryData): string {
	const previewRaw = extractCommand(row.tool, row.input);
	if (previewRaw && previewRaw.length > 0) return previewRaw;
	return row.input && row.input !== "{}" && row.input !== "" ? row.input : "—";
}

function isoTime(tsSec: number): string | undefined {
	const d = new Date(tsSec * 1000);
	return Number.isFinite(d.getTime()) ? d.toISOString() : undefined;
}

function animateDetail(el: HTMLDivElement, expanded: boolean): void {
	if (shouldReduceMotion()) {
		el.style.maxHeight = expanded ? "none" : "0";
		el.style.opacity = expanded ? "1" : "0";
		return;
	}
	if (expanded) {
		const target = el.scrollHeight;
		animate(el, {
			"max-height": [`0px`, `${target}px`],
			opacity: [0, 1],
			translateY: [-6, 0],
			duration: 260,
			ease: "outCubic",
			onComplete: () => {
				el.style.maxHeight = "none";
			},
		});
		return;
	}
	const current = el.scrollHeight;
	animate(el, {
		"max-height": [`${current}px`, `0px`],
		opacity: [1, 0],
		duration: 180,
		ease: "outCubic",
	});
}

function useDetailAnimation(
	detailRef: React.RefObject<HTMLDivElement | null>,
	expanded: boolean,
) {
	const firstRenderRef = useRef(true);
	useEffect(() => {
		const el = detailRef.current;
		if (!el) return;
		if (firstRenderRef.current) {
			firstRenderRef.current = false;
			if (!expanded) {
				el.style.maxHeight = "0";
				el.style.opacity = "0";
			}
			return;
		}
		animateDetail(el, expanded);
	}, [expanded]);
}

function RowChevron({ expanded }: { expanded: boolean }) {
	return (
		<svg
			className={`shrink-0 w-3 text-[var(--ds-text-muted)] group-hover:text-[var(--color-fg-2)] transition-all ${
				expanded ? "rotate-90" : ""
			}`}
			width="10"
			height="10"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
			strokeLinecap="round"
			strokeLinejoin="round"
		>
			<polyline points="9 18 15 12 9 6" />
		</svg>
	);
}

function RowTime({ timestamp }: { timestamp: number }) {
	const tsSec = Number.isFinite(timestamp) ? timestamp : 0;
	const tsValid = tsSec > 0;
	const tsIso = tsValid ? isoTime(tsSec) : undefined;
	const fullTs = tsValid ? formatFullTimestamp(tsSec) : "—";
	const relTs = tsValid ? relativeTime(tsSec) : "—";
	return (
		<time
			className="shrink-0 font-mono text-[11px] text-[var(--color-fg-3)] w-14 tabular-nums"
			title={fullTs}
			{...(tsIso ? { dateTime: tsIso } : {})}
		>
			{relTs}
		</time>
	);
}

function RowHeader({
	row,
	expanded,
	onToggle,
}: {
	row: LogEntryData;
	expanded: boolean;
	onToggle: () => void;
}) {
	const preview = previewOf(row);
	const variant = DECISION_VARIANT[row.decision] ?? "gray";
	const latency = formatLatency(row.duration_ns);
	const explanation = explainToolCall(row.tool, row.input);
	return (
		<div
			className="flex items-center gap-2 px-3 py-2 cursor-pointer select-none group focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--ds-focus-ring)]"
			onClick={onToggle}
			onKeyDown={(e) => {
				if (e.target !== e.currentTarget) return;
				if (e.key === "Enter" || e.key === " ") {
					e.preventDefault();
					onToggle();
				}
			}}
			role="button"
			tabIndex={0}
			aria-expanded={expanded}
		>
			<RowChevron expanded={expanded} />

			<RowTime timestamp={row.timestamp} />

			<Badge variant={variant} className="shrink-0 w-20 justify-center">
				{DECISION_LABEL[row.decision] ?? row.decision}
			</Badge>

			<span
				className="flex-1 min-w-0 flex items-baseline gap-2"
				title={`${explanation.headline} · ${row.tool}`}
			>
				<span className="text-[12px] text-[var(--color-fg-0)] font-medium truncate">
					{explanation.headline}
				</span>
				{!isInternalTool(row.tool) && preview !== "—" && (
					<span
						className="text-[11px] text-[var(--color-fg-3)] font-mono truncate hidden sm:inline"
						title={preview}
					>
						{preview}
					</span>
				)}
			</span>

			{latency && (
				<span
					className="shrink-0 hidden md:inline w-12 text-right font-mono text-[10px] text-[var(--ds-text-muted)] tabular-nums"
					title={`Eval latency: ${latency}`}
				>
					{latency}
				</span>
			)}

			<span
				className="shrink-0 w-24 text-right text-[10px] text-[var(--color-fg-3)] truncate"
				title={row.client ? `Adapter: ${row.client}` : "Unidentified caller"}
			>
				{friendlyClient(row.client)}
			</span>
		</div>
	);
}

export function LogEntry({
	row,
	defaultExpanded = false,
}: {
	row: LogEntryData;
	defaultExpanded?: boolean;
}) {
	const [expanded, setExpanded] = useState(defaultExpanded);
	const detailRef = useRef<HTMLDivElement | null>(null);
	const borderColor =
		DECISION_BORDER[row.decision] ?? "border-l-[var(--color-line-2)]";

	useDetailAnimation(detailRef, expanded);

	return (
		<div
			className={`border border-[var(--ds-border-subtle)] border-l-2 ${borderColor} rounded-[var(--ss-radius-md)] bg-[var(--ds-bg-surface)] overflow-hidden transition-colors hover:border-[var(--ds-border-strong)] hover:border-l-2`}
		>
			<RowHeader
				row={row}
				expanded={expanded}
				onToggle={() => setExpanded((e) => !e)}
			/>

			<div
				ref={detailRef}
				className="border-t border-[var(--color-line-0)] overflow-hidden"
				style={{
					maxHeight: expanded ? "none" : "0",
					opacity: expanded ? 1 : 0,
				}}
				aria-hidden={!expanded}
			>
				{expanded && <LogEntryDetail row={row} />}
			</div>
		</div>
	);
}
