import {
	type ReactNode,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import { cn } from "../../lib/utils";
import { Badge, DecisionTag } from "./badge";
import { DECISION_COLOR, type DecisionId } from "./tone";
import { after } from "../../lib/timers";

export interface RuleExplanation {
	ok: true;
	ruleId: string;
	file: string | null;
	enabled: boolean;
	decision: string;
	target: string;
	severity: string;
	message: string;
	prompt: string | null;
	headline: string;
	summary: string;
	conditions: string[];
	hints: string[];
	branches?: RuleBranch[];
}

interface RuleBranch {
	n: number;
	decision: string;
	conditions: string[];
}

export function branchLine(b: RuleBranch): string {
	const conds = Array.isArray(b.conditions) ? b.conditions : [];
	const when = conds.length > 0 ? conds.join(" OR ") : "otherwise";
	return `${when} -> ${b.decision}`;
}

type CacheEntry =
	| { status: "loading"; promise: Promise<RuleExplanation | null> }
	| { status: "ok"; data: RuleExplanation }
	| { status: "error"; error: string };

const cache = new Map<string, CacheEntry>();

async function fetchExplanation(
	ruleId: string,
): Promise<RuleExplanation | null> {
	const existing = cache.get(ruleId);
	if (existing) {
		if (existing.status === "ok") return existing.data;
		if (existing.status === "error") return null;
		return existing.promise;
	}

	const promise = (async () => {
		try {
			const res = await fetch(
				`/api/json/rule-explain?ruleId=${encodeURIComponent(ruleId)}`,
				{ headers: { Accept: "application/json" } },
			);
			if (!res.ok) {
				cache.set(ruleId, { status: "error", error: `HTTP ${res.status}` });
				return null;
			}
			const data = (await res.json()) as RuleExplanation;
			if (
				!data ||
				!Array.isArray(data.conditions) ||
				!Array.isArray(data.hints)
			) {
				cache.set(ruleId, { status: "error", error: "malformed explanation" });
				return null;
			}
			cache.set(ruleId, { status: "ok", data });
			return data;
		} catch (e) {
			cache.set(ruleId, { status: "error", error: String(e) });
			return null;
		}
	})();

	cache.set(ruleId, { status: "loading", promise });
	return promise;
}

const HOVER_DELAY_MS = 220;
const LEAVE_GRACE_MS = 90;

interface RulePopoverProps {
	ruleId: string;
	children: ReactNode;
	className?: string;
}

function usePopoverGuards(
	open: boolean,
	computePos: () => void,
	setOpen: (v: boolean) => void,
) {
	useEffect(() => {
		if (!open) return;
		const onScroll = () => computePos();
		const onResize = () => computePos();
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== "Escape" || e.defaultPrevented) return;
			e.preventDefault();
			setOpen(false);
		};
		window.addEventListener("scroll", onScroll, true);
		window.addEventListener("resize", onResize);
		document.addEventListener("keydown", onKey, true);
		return () => {
			window.removeEventListener("scroll", onScroll, true);
			window.removeEventListener("resize", onResize);
			document.removeEventListener("keydown", onKey, true);
		};
	}, [open, computePos]);
}

function popoverPosition(r: DOMRect): { top: number; left: number } {
	const popW = 320;
	let left = r.left;
	if (left + popW > window.innerWidth - 12) {
		left = Math.max(12, window.innerWidth - popW - 12);
	}
	let top = r.bottom + 8;
	if (top + 200 > window.innerHeight - 12) {
		top = Math.max(12, r.top - 200 - 8);
	}
	return { top, left };
}

type Pos = { top: number; left: number };

function useHoverTimers(
	ruleId: string,
	computePos: () => void,
	setOpen: (v: boolean) => void,
	setData: (d: RuleExplanation) => void,
) {
	const openTimer = useRef<(() => void) | null>(null);
	const closeTimer = useRef<(() => void) | null>(null);

	const clearTimers = () => {
		if (openTimer.current) openTimer.current();
		if (closeTimer.current) closeTimer.current();
		openTimer.current = null;
		closeTimer.current = null;
	};

	const beginOpen = useCallback(() => {
		clearTimers();
		openTimer.current = after(HOVER_DELAY_MS, () => {
			computePos();
			setOpen(true);
			void fetchExplanation(ruleId).then((d) => {
				if (d) setData(d);
			});
			const c = cache.get(ruleId);
			if (c && c.status === "ok") setData(c.data);
		});
	}, [ruleId, computePos, clearTimers]);

	const beginClose = useCallback(() => {
		clearTimers();
		closeTimer.current = after(LEAVE_GRACE_MS, () => {
			setOpen(false);
		});
	}, [clearTimers]);

	return { clearTimers, beginOpen, beginClose };
}

function PopoverCard({
	ruleId,
	pos,
	data,
	onEnter,
	onLeave,
}: {
	ruleId: string;
	pos: Pos;
	data: RuleExplanation | null;
	onEnter: () => void;
	onLeave: () => void;
}) {
	return (
		<span
			id={`rule-popover-${ruleId}`}
			role="tooltip"
			className={cn(
				"fixed z-[600] flex w-80 flex-col gap-2 rounded-[var(--ss-radius-md)] border p-3",
				"border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)]",
				"text-xs leading-snug shadow-[var(--ds-shadow-mid)] pointer-events-auto",
				"animate-[ss-rule-popover-in_var(--ds-duration-base)_var(--ds-ease-out)_both] motion-reduce:animate-none",
			)}
			style={{ top: pos.top, left: pos.left }}
			onMouseEnter={onEnter}
			onMouseLeave={onLeave}
		>
			{data ? (
				<RulePopoverBody data={data} />
			) : (
				<span className="font-mono text-[11px] uppercase tracking-[0.14em] text-[var(--ds-text-secondary)]">
					loading rule…
				</span>
			)}
		</span>
	);
}

export function RulePopover({ ruleId, children, className }: RulePopoverProps) {
	const [open, setOpen] = useState(false);
	const [data, setData] = useState<RuleExplanation | null>(null);
	const [pos, setPos] = useState<Pos | null>(null);
	const triggerRef = useRef<HTMLSpanElement | null>(null);

	const computePos = useCallback(() => {
		const node = triggerRef.current;
		if (!node) return;
		setPos(popoverPosition(node.getBoundingClientRect()));
	}, []);

	const { clearTimers, beginOpen, beginClose } = useHoverTimers(
		ruleId,
		computePos,
		setOpen,
		setData,
	);

	usePopoverGuards(open, computePos, setOpen);

	useEffect(() => () => clearTimers(), [clearTimers]);

	return (
		<span
			ref={triggerRef}
			className={cn(
				"inline-block cursor-help rounded-[var(--ss-radius-xs)] outline-none transition-colors",
				"hover:bg-[var(--ds-bg-subtle)] focus-visible:outline-2 focus-visible:outline-[var(--ds-focus-ring)]",
				className,
			)}
			onMouseEnter={beginOpen}
			onMouseLeave={beginClose}
			onFocus={beginOpen}
			onBlur={beginClose}
			aria-describedby={open ? `rule-popover-${ruleId}` : undefined}
		>
			{children}
			{open && pos && (
				<PopoverCard
					ruleId={ruleId}
					pos={pos}
					data={data}
					onEnter={() => clearTimers()}
					onLeave={beginClose}
				/>
			)}
		</span>
	);
}

function toDecisionId(decision: string): DecisionId | null {
	const d = decision === "deny" ? "block" : decision;
	return d in DECISION_COLOR ? (d as DecisionId) : null;
}

export function RulePopoverBody({ data }: { data: RuleExplanation }) {
	const conditions = Array.isArray(data.conditions) ? data.conditions : [];
	const hints = Array.isArray(data.hints) ? data.hints : [];
	const branches = Array.isArray(data.branches) ? data.branches : [];
	const decision = toDecisionId(data.decision);
	return (
		<>
			<span className="flex flex-wrap items-center gap-1.5">
				<code className="min-w-0 flex-auto break-all font-mono text-[11.5px] text-[var(--ds-text-primary)]">
					{data.ruleId}
				</code>
				{decision ? (
					<DecisionTag decision={decision} />
				) : (
					<Badge>{data.decision}</Badge>
				)}
				<Badge variant={data.enabled ? "green" : "gray"}>
					{data.enabled ? "ON" : "OFF"}
				</Badge>
			</span>
			<strong className="block text-[13.5px] font-semibold text-[var(--ds-text-primary)]">
				{data.headline}
			</strong>
			<span className="block text-[var(--ds-text-secondary)]">{data.summary}</span>
			{conditions.length > 1 && (
				<span className="mt-0.5 block">
					<span className="mb-1 block font-mono text-[9.5px] uppercase tracking-[0.14em] text-[var(--ds-text-secondary)]">
						Matches when
					</span>
					<ul className="m-0 list-disc pl-3.5 text-xs text-[var(--ds-text-secondary)]">
						{conditions.map((c, i) => (
							<li key={i} className="py-px">
								{c}
							</li>
						))}
					</ul>
				</span>
			)}
			{branches.length > 0 && (
				<span className="mt-0.5 block">
					<span className="mb-1 block font-mono text-[9.5px] uppercase tracking-[0.14em] text-[var(--ds-text-secondary)]">
						Branches, first match decides
					</span>
					<ol className="m-0 list-decimal pl-3.5 text-xs text-[var(--ds-text-secondary)]">
						{branches.map((b) => (
							<li key={b.n} className="py-px">
								{branchLine(b)}
							</li>
						))}
					</ol>
				</span>
			)}
			{hints.length > 0 && (
				<span className="flex flex-col gap-0.5 border-t border-dashed border-[var(--ds-border-subtle)] pt-1">
					{hints.map((h, i) => (
						<span key={i} className="text-[11.5px] text-[var(--ds-text-secondary)]">
							{h}
						</span>
					))}
				</span>
			)}
			<span className="flex justify-end border-t border-[var(--ds-border-subtle)] pt-1">
				<a
					href={`/rules?highlight=${encodeURIComponent(data.ruleId)}`}
					className="font-mono text-[11px] tracking-[0.08em] text-[var(--ds-text-primary)] underline-offset-[3px] hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
				>
					Open in Rules →
				</a>
			</span>
		</>
	);
}
