import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Feed } from "../components/shell/FeedMessage";
import { ThreadPortal } from "../components/shell/ThreadPanel";
import { Input } from "../components/ui/field";
import { Tabs } from "../components/ui/tabs";
import { Badge } from "../components/ui/badge";
import { Button, IconButton } from "../components/ui/button";
import { ListGroup, ListRow, ListRowButton } from "../components/ui/card";
import { Alert } from "../components/ui/alert";
import { EmptyState } from "../components/ui/empty-state";
import { Eyebrow } from "../components/ui/section-header";
import { Toast } from "../components/ui/toast";
import { DECISION_COLOR, DECISION_TEXT_CLASS, toneTextStyle } from "../components/ui/tone";
import { RulePopover } from "../components/ui/rule-popover";
import { Sheet } from "../components/ui/sheet";
import { CountUp, ElectricBorder, Noise } from "../components/bits";
import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { useSseEvents } from "../hooks/useSseEvents";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonBody } from "../lib/utils";
import { roleLimit, useCan, useRoleDisabled } from "../lib/whoami";
import {
	AdjustIcon,
	HistoryDetail,
	HistoryMessage,
	PendingDetail,
	PendingMessage,
	SweepNotice,
} from "./approvals-feed";
import {
	type AllowBatchResult,
	type ApprovalRow,
	DECISION_VARIANT,
	type Outcome,
	type PendingItem,
	type RuleAction,
	type SweepScope,
	allowCommitSweepScope,
	getCommandSnippet,
	ruleSweepScope,
	resolveWaitingCall,
	ruleChangeStatus,
	summarizeAllowCommit,
} from "./approvals-model";

type Selected = { kind: "pending" | "history"; id: string };

interface SetEnabledResult {
	ok?: boolean;
	changed?: boolean;
	rule?: { id: string; enabled: boolean };
	file?: string;
	error?: string;
}

interface UpdateDecisionResult {
	ok?: boolean;
	error?: string | undefined;
	synced?: boolean | undefined;
	warning?: string | undefined;
}

const FILTER_OPTIONS = ["all", "allow", "block", "ask", "force", "log"] as const;

const DECISION_TONE: Record<string, string> = {
	allow: DECISION_TEXT_CLASS.allow,
	block: DECISION_TEXT_CLASS.block,
	ask: DECISION_TEXT_CLASS.ask,
	force: DECISION_TEXT_CLASS.force,
	log: "text-[var(--ds-text-muted)]",
};

const ACTION_ORDER: RuleAction[] = ["allow", "ask", "block", "disable"];

const ACTION_META: Record<
	RuleAction,
	{ label: string; blurb: string; toast: string; tone: string }
> = {
	allow: {
		label: "Always allow",
		blurb: "Auto-approve matching tool calls — no prompt.",
		toast: "Now always allowing",
		tone: DECISION_COLOR.allow,
	},
	ask: {
		label: "Ask every time",
		blurb: "Pause and wait for a manual approval each time.",
		toast: "Now asking before",
		tone: DECISION_COLOR.ask,
	},
	block: {
		label: "Always block",
		blurb: "Auto-deny matching tool calls — no prompt.",
		toast: "Now always blocking",
		tone: DECISION_COLOR.block,
	},
	disable: {
		label: "Disable rule",
		blurb: "Turn the rule off — it stops evaluating entirely.",
		toast: "Disabled",
		tone: DECISION_COLOR.shadow,
	},
};

interface RuleStateInfo {
	decision: string;
	enabled: boolean;
	file: string;
}

interface RulesJson {
	rulesets?: Array<{
		file: string;
		rules?: Array<{ id: string; decision: string; enabled: boolean }>;
	}>;
}

export async function setRuleEnabled(
	ruleId: string,
	enabled: boolean,
): Promise<SetEnabledResult> {
	try {
		const r = await fetch("/api/rules/set-enabled", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				"X-SSG-Human-Confirm": "1",
				...csrfHeaders(),
			},
			body: JSON.stringify({ ruleId, enabled }),
		});
		const j = (await readJsonBody<SetEnabledResult>(r)) ?? {};
		if (!r.ok) return { ...j, error: j.error ?? `HTTP ${r.status}` };
		return j;
	} catch (e) {
		return { error: String(e) };
	}
}

async function updateRuleDecision(
	ruleId: string,
	file: string,
	decision: string,
): Promise<UpdateDecisionResult> {
	try {
		const r = await fetch("/api/rules/update-decision", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				"X-SSG-Human-Confirm": "1",
				...csrfHeaders(),
			},
			body: JSON.stringify({ ruleId, file, decision }),
		});
		const j = (await r.json().catch(() => ({}))) as UpdateDecisionResult;
		if (!r.ok) return { ok: false, error: j.error ?? `HTTP ${r.status}` };
		return {
			ok: j.ok !== false,
			error: j.error,
			synced: j.synced,
			warning: j.warning,
		};
	} catch (e) {
		return { ok: false, error: String(e) };
	}
}

function endStateFor(
	action: RuleAction,
	current: RuleStateInfo,
): { decision: string; enabled: boolean } {
	if (action === "disable") {
		return { decision: current.decision, enabled: false };
	}
	return { decision: action, enabled: true };
}

function currentActionOf(current: RuleStateInfo): RuleAction | null {
	if (!current.enabled) return "disable";
	if (current.decision === "allow") return "allow";
	if (current.decision === "ask") return "ask";
	if (current.decision === "block") return "block";
	return null;
}

function describeChange(action: RuleAction, current: RuleStateInfo): string {
	if (action === "disable") {
		return "This rule will stop evaluating tool calls.";
	}
	const parts: string[] = [];
	if (current.decision !== action) {
		parts.push(`decision ${current.decision} → ${action}`);
	}
	if (!current.enabled) parts.push("rule switched back on");
	return parts.length ? parts.join(" · ") : "No change.";
}

function StatCell({
	label,
	value,
	tone,
	unavailable,
}: {
	label: string;
	value: number | null;
	tone?: string | undefined;
	unavailable?: boolean | undefined;
}) {
	return (
		<div className="flex items-baseline gap-1.5">
			<span
				className={`font-mono text-sm tabular-nums ${tone ?? "text-[var(--color-fg-0)]"}`}
			>
				{value === null ? (
					unavailable ? "unavailable" : "—"
				) : (
					<CountUp to={value} duration={0.6} />
				)}
			</span>
			<span className="font-mono text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
				{label}
			</span>
		</div>
	);
}

interface NoisyRule {
	ruleId: string;
	ruleMessage: string;
	count: number;
	lastSeen: number;
}

function newNoisyRule(ruleId: string, ruleMessage: string, lastSeen: number): NoisyRule {
	return { ruleId, ruleMessage, count: 1, lastSeen };
}

function countAskRows(bucket: Map<string, NoisyRule>, rows: ApprovalRow[], since: number) {
	for (const r of rows) {
		if (r.decision !== "ask") continue;
		if (r.created_at < since) continue;
		if (!r.rule_id) continue;
		const cur = bucket.get(r.rule_id);
		if (!cur) {
			bucket.set(r.rule_id, newNoisyRule(r.rule_id, r.rule_message || r.rule_id, r.created_at));
			continue;
		}
		cur.count += 1;
		if (r.created_at > cur.lastSeen) cur.lastSeen = r.created_at;
	}
}

function countPending(bucket: Map<string, NoisyRule>, pending: PendingItem[], now: number) {
	for (const p of pending) {
		if (!p.ruleId) continue;
		const cur = bucket.get(p.ruleId);
		if (!cur) {
			bucket.set(p.ruleId, newNoisyRule(p.ruleId, p.ruleMessage || p.ruleId, now));
			continue;
		}
		cur.count += 1;
		cur.lastSeen = now;
	}
}

function computeNoisyRules(
	rows: ApprovalRow[],
	pending: PendingItem[],
): NoisyRule[] {
	const now = Math.floor(Date.now() / 1000);
	const since = now - 86400;
	const bucket = new Map<string, NoisyRule>();

	countAskRows(bucket, rows, since);

	countPending(bucket, pending, now);

	return Array.from(bucket.values())
		.filter((b) => b.count >= 3)
		.sort((a, b) => b.count - a.count || b.lastSeen - a.lastSeen)
		.slice(0, 5);
}
function relativeTime(epochSec: number): string {
	const delta = Math.max(0, Math.floor(Date.now() / 1000) - epochSec);
	if (delta < 60) return `${delta}s ago`;
	if (delta < 3600) return `${Math.floor(delta / 60)}m ago`;
	if (delta < 86400) return `${Math.floor(delta / 3600)}h ago`;
	return `${Math.floor(delta / 86400)}d ago`;
}

const UNDO_VISIBLE_MS = 10_000;

const OUTCOME_VISIBLE_MS = 12_000;

function OutcomeToast({
	outcome,
	onDismiss,
}: {
	outcome: Outcome;
	onDismiss: () => void;
}) {
	useEffect(() => {
		if (outcome.tone !== "success") return;
		return after(OUTCOME_VISIBLE_MS, onDismiss);
	}, [outcome, onDismiss]);

	return (
		<Toast
			tone={outcome.tone}
			position="top-center"
			action={
				<IconButton
					size="sm"
					onClick={onDismiss}
					aria-label="Dismiss"
					title="Dismiss this notification"
				>
					<svg
						width="14"
						height="14"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2"
						strokeLinecap="round"
					>
						<line x1="6" y1="6" x2="18" y2="18" />
						<line x1="18" y1="6" x2="6" y2="18" />
					</svg>
				</IconButton>
			}
		>
			{outcome.text}
		</Toast>
	);
}

export function UndoBanner({
	toast,
	ruleMessage,
	ruleId,
	status,
	onDismiss,
	onUndo,
}: {
	toast: string;
	ruleMessage: string;
	ruleId: string;
	status: string;
	onDismiss: () => void;
	onUndo: () => Promise<void>;
}) {
	const [busy, setBusy] = useState(false);
	const locked = useRoleDisabled("rules_write", busy);
	const timerRef = useRef<(() => void) | null>(null);

	useEffect(() => {
		timerRef.current = after(UNDO_VISIBLE_MS, onDismiss);
		return () => {
			if (timerRef.current) timerRef.current();
		};
	}, [onDismiss]);

	return (
		<Toast
			tone="success"
			position="bottom-center"
			action={
				<span className="flex items-center gap-2">
			<Button
				type="button"
				variant="secondary"
				size="sm"
				disabled={locked}
				onClick={async () => {
					setBusy(true);
					await onUndo();
					onDismiss();
				}}
				aria-label={`Undo change to ${ruleId}`}
				title={roleLimit("rules_write", `Undo the last rule change for ${ruleId}`)}
			>
				{busy ? "undoing…" : "undo"}
			</Button>
			<IconButton
				size="sm"
				onClick={onDismiss}
				aria-label="Dismiss"
				title="Dismiss this notification"
			>
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
					strokeLinecap="round"
				>
					<line x1="6" y1="6" x2="18" y2="18" />
					<line x1="18" y1="6" x2="6" y2="18" />
				</svg>
			</IconButton>
				</span>
			}
		>
			{toast}{" "}
			<span className="font-mono text-[var(--ds-text-primary)]">
				{ruleMessage}
			</span>
			<span className="mt-1 block text-xs text-[var(--ds-text-muted)]">
				{status}
			</span>
		</Toast>
	);
}

interface RuleControlTarget {
	ruleId: string;
	ruleMessage: string;
	fireCount: number;
	pendingId?: string;
	suggest?: RuleAction;
}

interface UndoState {
	ruleId: string;
	ruleMessage: string;
	file: string;
	action: RuleAction;
	prior: { decision: string; enabled: boolean };
	end: { decision: string; enabled: boolean };
}

function pendingNoteFor(
	target: RuleControlTarget,
	selected: RuleAction | null,
	isNoOp: boolean,
): string | null {
	if (!target.pendingId || !selected || isNoOp) return null;
	if (selected === "allow") {
		return "The tool call waiting on this rule will be approved.";
	}
	if (selected === "ask") {
		return "The waiting tool call stays pending for you to decide.";
	}
	return "The tool call waiting on this rule will be denied.";
}

function confirmLabel(busy: boolean, selected: RuleAction | null, isNoOp: boolean): string {
	if (busy) return "Applying…";
	return selected && !isNoOp ? ACTION_META[selected].label : "Confirm";
}

function confirmTitle(selected: RuleAction | null, isNoOp: boolean): string {
	return selected && !isNoOp
		? `Apply: ${ACTION_META[selected].label} — ${ACTION_META[selected].blurb}`
		: "Select an action above to confirm";
}

function sheetState(
	current: RuleStateInfo | null,
	selected: RuleAction | null,
	busy: boolean,
) {
	const liveAction = current ? currentActionOf(current) : null;
	const isNoOp = selected !== null && selected === liveAction;
	const canConfirm = selected !== null && current !== null && !isNoOp && !busy;
	return { liveAction, isNoOp, canConfirm };
}

type ConfirmFn = (
	target: RuleControlTarget,
	current: RuleStateInfo,
	action: RuleAction,
) => Promise<{ ok: boolean; message?: string }>;

function RuleInfoRows({ target, current }: { target: RuleControlTarget; current: RuleStateInfo | null }) {
	return (
		<ListGroup>
			<ListRow>
				<div style={{ flex: 1, minWidth: 0 }}>
					<Eyebrow className="mb-1">
						rule
					</Eyebrow>
					<div className="text-sm text-[var(--color-fg-0)]">
						{target.ruleMessage}
					</div>
					<div className="flex items-center gap-2 mt-1.5 flex-wrap">
						<RulePopover ruleId={target.ruleId}>
							<code className="text-[11px] font-mono text-[var(--color-fg-3)] break-all">
								{target.ruleId}
							</code>
						</RulePopover>
						{current && (
							<>
								<Badge variant={DECISION_VARIANT[current.decision] ?? "gray"}>
									{current.decision}
								</Badge>
								<span className="text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-3)]">
									{current.enabled ? "enabled" : "disabled"}
								</span>
							</>
						)}
					</div>
				</div>
			</ListRow>
			<ListRow>
				<div style={{ flex: 1, minWidth: 0 }}>
					<Eyebrow className="mb-1">
						recent activity
					</Eyebrow>
					<div className="text-sm text-[var(--color-fg-1)]">
						Triggered{" "}
						<strong className="text-[var(--color-fg-0)] tabular-nums">
							{target.fireCount}
						</strong>{" "}
						{target.fireCount === 1 ? "time" : "times"} in the last 24 hours.
					</div>
				</div>
			</ListRow>
		</ListGroup>
	);
}

function ActionOption({
	actionKey,
	isCurrent,
	isSelected,
	busy,
	onSelect,
}: {
	actionKey: RuleAction;
	isCurrent: boolean;
	isSelected: boolean;
	busy: boolean;
	onSelect: (key: RuleAction) => void;
}) {
	const meta = ACTION_META[actionKey];
	const locked = useRoleDisabled("rules_write", busy);
	return (
		<ListRowButton
			variant="item"
			selected={isSelected}
			type="button"
			role="radio"
			aria-checked={isSelected}
			disabled={isCurrent || locked}
			onClick={() => onSelect(actionKey)}
			title={roleLimit(
				"rules_write",
				isCurrent
					? `${meta.label} — already set`
					: `${meta.label}: ${meta.blurb}`,
			)}
			className="items-start gap-3 px-3 py-2.5 text-sm"
		>
			<span
				className={`mt-0.5 shrink-0 flex items-center justify-center w-3.5 h-3.5 rounded-full border ${
					isSelected
						? "border-[var(--color-brand)]"
						: "border-[var(--color-fg-4)]"
				}`}
			>
				{isSelected && (
					<span className="w-1.5 h-1.5 rounded-full bg-[var(--color-brand)]" />
				)}
			</span>
			<span className="flex-1 min-w-0">
				<span className="flex items-center gap-2">
					<span
						className="text-sm font-medium"
						style={toneTextStyle(meta.tone)}
					>
						{meta.label}
					</span>
					{isCurrent && <Badge variant="gray">current</Badge>}
				</span>
				<span className="block text-xs text-[var(--color-fg-3)] mt-0.5">
					{meta.blurb}
				</span>
			</span>
		</ListRowButton>
	);
}

interface ActionChoicesProps {
	current: RuleStateInfo;
	liveAction: RuleAction | null;
	selected: RuleAction | null;
	isNoOp: boolean;
	pendingNote: string | null;
	busy: boolean;
	onSelect: (key: RuleAction) => void;
}

export function ActionChoices({ current, liveAction, selected, isNoOp, pendingNote, busy, onSelect }: ActionChoicesProps) {
	return (
		<>
			<Eyebrow className="mt-4 mb-2">what should it do?</Eyebrow>
			<div
				role="radiogroup"
				aria-label="Choose what this rule does"
				className="space-y-1.5"
			>
				{ACTION_ORDER.map((key) => (
					<ActionOption
						key={key}
						actionKey={key}
						isCurrent={key === liveAction}
						isSelected={key === selected}
						busy={busy}
						onSelect={onSelect}
					/>
				))}
			</div>

			{selected && !isNoOp && (
				<p className="mt-3 text-xs font-mono text-[var(--color-fg-2)]">
					{describeChange(selected, current)}
				</p>
			)}
			{isNoOp && (
				<p className="mt-3 text-xs text-[var(--color-fg-3)]">
					The rule is already set this way — pick a different option.
				</p>
			)}
			{pendingNote && (
				<p className="mt-1.5 text-xs text-[var(--color-fg-3)]">
					{pendingNote}
				</p>
			)}
		</>
	);
}

function RuleChoicesBody({ rulesLoaded, current, ...rest }: { rulesLoaded: boolean; current: RuleStateInfo | null } & Omit<ActionChoicesProps, "current">) {
	if (!rulesLoaded) {
		return (
			<p className="mt-3 text-xs text-[var(--color-fg-3)]">
				Loading this rule's current state…
			</p>
		);
	}
	if (!current) {
		return (
			<Alert tone="warn" className="mt-3">
				This rule is no longer present in your ruleset, so it can't be
				adjusted. It may have been deleted.
			</Alert>
		);
	}
	return <ActionChoices current={current} {...rest} />;
}

function RuleControlSheet({
	target,
	current,
	rulesLoaded,
	onClose,
	onConfirm,
}: {
	target: RuleControlTarget | null;
	current: RuleStateInfo | null;
	rulesLoaded: boolean;
	onClose: () => void;
	onConfirm: ConfirmFn;
}) {
	const [selected, setSelected] = useState<RuleAction | null>(
		target?.suggest ?? null,
	);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const canWrite = useCan("rules_write");

	if (!target) return null;

	const { liveAction, isNoOp, canConfirm } = sheetState(current, selected, busy);
	const pendingNote = pendingNoteFor(target, selected, isNoOp);

	async function confirmChange(t: RuleControlTarget) {
		if (!selected || !current) return;
		setBusy(true);
		setError(null);
		const res = await onConfirm(t, current, selected);
		setBusy(false);
		if (!res.ok) {
			setError(res.message ?? "Could not apply the change.");
			return;
		}
		onClose();
	}

	return (
		<Sheet
			open={!!target}
			onClose={onClose}
			size="sm"
			title="Adjust this rule"
			subtitle="Change what this rule does when it matches — or switch it off. Every change here is reversible."
			footer={
				<>
					<Button
						type="button"
						variant="secondary"
						disabled={busy}
						onClick={onClose}
						title="Cancel without making any changes"
					>
						Cancel
					</Button>
					<Button
						type="button"
						variant={selected === "block" && !isNoOp ? "danger" : "primary"}
						disabled={!canConfirm || !canWrite}
						title={roleLimit("rules_write", confirmTitle(selected, isNoOp))}
						onClick={() => confirmChange(target)}
					>
						{confirmLabel(busy, selected, isNoOp)}
					</Button>
				</>
			}
		>
			<RuleInfoRows target={target} current={current} />

			<RuleChoicesBody
				rulesLoaded={rulesLoaded}
				current={current}
				liveAction={liveAction}
				selected={selected}
				isNoOp={isNoOp}
				pendingNote={pendingNote}
				busy={busy}
				onSelect={setSelected}
			/>

			<p className="text-xs text-[var(--color-fg-3)] mt-3 leading-relaxed">
				Reversible — undo straight after, or open{" "}
				<a href="/rules" className="text-[var(--color-brand-text)] hover:underline">
					Rules
				</a>{" "}
				anytime.
			</p>
			{error && (
				<Alert tone="critical" className="mt-3">
					{error}
				</Alert>
			)}
		</Sheet>
	);
}

function indexRuleStates(
	rulesData: RulesJson | null | undefined,
): Map<string, RuleStateInfo> {
	const m = new Map<string, RuleStateInfo>();
	for (const rs of rulesData?.rulesets ?? []) {
		for (const r of rs.rules ?? []) {
			if (m.has(r.id)) continue;
			m.set(r.id, { decision: r.decision, enabled: r.enabled, file: rs.file });
		}
	}
	return m;
}

function rowMatchesSearch(r: ApprovalRow, search: string): boolean {
	const q = search.toLowerCase();
	return (
		r.tool.toLowerCase().includes(q) ||
		r.rule_id.toLowerCase().includes(q) ||
		(r.rule_message ?? "").toLowerCase().includes(q) ||
		getCommandSnippet(r.input).toLowerCase().includes(q)
	);
}

function filterRows(
	rows: ApprovalRow[] | null | undefined,
	filter: string,
	search: string,
): ApprovalRow[] {
	return (rows ?? []).filter(
		(r) =>
			(filter === "all" || r.decision === filter) &&
			(!search || rowMatchesSearch(r, search)),
	);
}

async function ruleChangeProblems(
	pendingId: string | undefined,
	action: RuleAction,
	decisionSync: UpdateDecisionResult | null,
): Promise<string[]> {
	const problems: string[] = [];
	const res = pendingId ? await resolveWaitingCall(pendingId, action) : null;
	if (res && !res.ok && !res.gone) {
		problems.push(
			`The rule change is saved, but the waiting call is still pending. ${res.error ?? ""}`.trim(),
		);
	}
	if (decisionSync && decisionSync.synced === false) {
		problems.push(
			decisionSync.warning ??
				"The rule file changed, but the running daemon has not loaded it yet. Run the rule sync command in a terminal.",
		);
	}
	return problems;
}

interface SweepState {
	scope: SweepScope;
	key: number;
}

function allowRuleSweep(
	ruleId: string,
	action: RuleAction,
	decisionSync: UpdateDecisionResult | null,
): SweepState | null {
	if (action !== "allow" || decisionSync?.synced === false) return null;
	return { scope: ruleSweepScope(ruleId), key: Date.now() };
}

function allowCommitSweep(
	pending: PendingItem | undefined,
	results: AllowBatchResult[],
): SweepState | null {
	const scope = pending && allowCommitSweepScope(pending.ruleId, results);
	return scope ? { scope, key: Date.now() } : null;
}

function useSweepState() {
	const [sweep, setSweep] = useState<SweepState | null>(null);
	const offer = useCallback(
		(next: SweepState | null) => setSweep((prev) => next ?? prev),
		[],
	);
	const dismiss = useCallback(() => setSweep(null), []);
	return { sweep, offer, dismiss };
}

function SweepSlot({
	sweep,
	pending,
	onApproved,
	onDismiss,
}: {
	sweep: SweepState | null;
	pending: PendingItem[] | null | undefined;
	onApproved: () => void;
	onDismiss: () => void;
}) {
	if (!sweep) return null;
	return (
		<SweepNotice
			key={sweep.key}
			scope={sweep.scope}
			pending={pending ?? []}
			onApproved={onApproved}
			onDismiss={onDismiss}
		/>
	);
}

function summarizeRows(rows: ApprovalRow[] | null | undefined) {
	const since = Math.floor(Date.now() / 1000) - 86400;
	const counts: Record<string, number> = {};
	let last24h = 0;
	for (const r of rows ?? []) {
		if (r.created_at >= since) last24h += 1;
		counts[r.decision] = (counts[r.decision] ?? 0) + 1;
	}
	return { last24h, counts };
}

function findSelected(
	selected: Selected | null,
	pending: PendingItem[] | null | undefined,
	rows: ApprovalRow[] | null | undefined,
) {
	const pick = <T extends { id: string }>(
		kind: Selected["kind"],
		list: T[] | null | undefined,
	) =>
		selected?.kind === kind
			? (list ?? []).find((item) => item.id === selected.id)
			: undefined;
	return {
		selectedPending: pick("pending", pending),
		selectedRow: pick("history", rows),
	};
}

function problemsOutcome(problems: string[]): Outcome | null {
	return problems.length > 0 ? { tone: "error", text: problems.join(" ") } : null;
}

function ApprovalsToasts({
	undo,
	outcome,
	onDismissUndo,
	onUndo,
	onDismissOutcome,
}: {
	undo: UndoState | null;
	outcome: Outcome | null;
	onDismissUndo: () => void;
	onUndo: (undo: UndoState) => Promise<void>;
	onDismissOutcome: () => void;
}) {
	return (
		<>
			{undo && (
				<UndoBanner
					toast={ACTION_META[undo.action].toast}
					ruleMessage={undo.ruleMessage}
					ruleId={undo.ruleId}
					status={ruleChangeStatus(undo.ruleId, undo.end)}
					onDismiss={onDismissUndo}
					onUndo={() => onUndo(undo)}
				/>
			)}
			{outcome && <OutcomeToast outcome={outcome} onDismiss={onDismissOutcome} />}
		</>
	);
}

type RuleWriteResult =
	| { ok: false; message: string }
	| { ok: true; decisionSync: UpdateDecisionResult | null };

async function writeRuleChange(
	target: RuleControlTarget,
	current: RuleStateInfo,
	end: { decision: string; enabled: boolean },
): Promise<RuleWriteResult> {
	let decisionSync: UpdateDecisionResult | null = null;

	if (end.decision !== current.decision) {
		const res = await updateRuleDecision(target.ruleId, current.file, end.decision);
		if (!res.ok) {
			return {
				ok: false,
				message: res.error ?? "Could not change the rule decision.",
			};
		}
		decisionSync = res;
	}
	if (end.enabled !== current.enabled) {
		const res = await setRuleEnabled(target.ruleId, end.enabled);
		if (res.error || res.ok === false) {
			return {
				ok: false,
				message: res.error ?? "Could not change the rule state.",
			};
		}
	}
	return { ok: true, decisionSync };
}

function ApprovalsStats({
	pendingCount,
	pendingUnavailable,
	counts,
	last24h,
	rowsUnavailable,
}: {
	pendingCount: number | null;
	pendingUnavailable: boolean;
	counts: Record<string, number> | null;
	last24h: number | null;
	rowsUnavailable: boolean;
}) {
	return (
		<div
			data-tutorial="appr-stats"
			className="sigma-glass flex flex-wrap items-center gap-5 px-3 py-2.5 rounded-sm border border-[var(--color-line-0)]/60"
		>
			<StatCell
				label="pending"
				value={pendingCount}
				tone={DECISION_TEXT_CLASS.ask}
				unavailable={pendingUnavailable}
			/>
			<span className="text-[var(--color-line-2)]">|</span>
			{(["allow", "block", "ask", "force", "log"] as const).map((d) => (
				<StatCell
					key={d}
					label={d}
					value={counts ? (counts[d] ?? 0) : null}
					tone={DECISION_TONE[d]}
					unavailable={rowsUnavailable}
				/>
			))}
			<span className="text-[var(--color-line-2)]">|</span>
			<StatCell label="last 24h" value={last24h} unavailable={rowsUnavailable} />
		</div>
	);
}

function NoisyRuleRow({ n, onAdjust }: { n: NoisyRule; onAdjust: (target: RuleControlTarget) => void }) {
	const locked = useRoleDisabled("rules_write", false);
	return (
		<div className="ss-noisy-row">
			<span className="ss-noisy-count" aria-label={`${n.count} fires`}>
				{n.count}
			</span>
			<div className="ss-noisy-text">
				<span className="ss-noisy-title">{n.ruleMessage}</span>
				<span className="ss-noisy-sub">
					<RulePopover ruleId={n.ruleId}>
						<code className="font-mono">{n.ruleId}</code>
					</RulePopover>
					<span style={{ margin: "0 6px" }}>·</span>
					last fired {relativeTime(n.lastSeen)}
				</span>
			</div>
			<Button
				type="button"
				variant="outline"
				size="sm"
				className="shrink-0"
				onClick={() =>
					onAdjust({
						ruleId: n.ruleId,
						ruleMessage: n.ruleMessage,
						fireCount: n.count,
						suggest: "disable",
					})
				}
				aria-label={`Adjust rule ${n.ruleId}`}
				disabled={locked}
				title={roleLimit("rules_write", `Adjust rule "${n.ruleMessage}" — change its decision or disable it`)}
			>
				<AdjustIcon />
				Adjust
			</Button>
		</div>
	);
}

function NoisyRulesCard({
	noisyRules,
	onAdjust,
}: {
	noisyRules: NoisyRule[];
	onAdjust: (target: RuleControlTarget) => void;
}) {
	if (noisyRules.length === 0) return null;
	return (
		<ElectricBorder
			color="var(--color-decision-ask)"
			borderRadius={10}
			chaos={0}
		>
		<section className="ss-noisy-card" aria-label="Noisy rules">
			<div className="ss-noisy-card-head">
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<path d="M12 9v4" />
					<path d="M12 17h.01" />
					<path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
				</svg>
				asking too often · last 24h
			</div>
			{noisyRules.map((n) => (
				<NoisyRuleRow key={n.ruleId} n={n} onAdjust={onAdjust} />
			))}
		</section>
		</ElectricBorder>
	);
}

function PendingSection({
	pending,
	selected,
	onSelect,
	onDecided,
	onError,
}: {
	pending: PendingItem[] | null | undefined;
	selected: Selected | null;
	onSelect: (s: Selected) => void;
	onDecided: () => void;
	onError: (message: string) => void;
}) {
	if (!pending || pending.length === 0) return null;
	return (
		<section data-tutorial="appr-pending">
			<div className="mb-3 flex items-center justify-between">
				<Eyebrow as="h2">pending · {pending.length}</Eyebrow>
			</div>
			<Feed label="Pending approvals">
				{pending.map((p) => (
					<PendingMessage
						key={p.id}
						item={p}
						selected={selected?.kind === "pending" && selected.id === p.id}
						onOpen={() => onSelect({ kind: "pending", id: p.id })}
						onDecided={onDecided}
						onError={onError}
					/>
				))}
			</Feed>
		</section>
	);
}

function filterTabTitle(d: string): string {
	return d === "all" ? "Show all decisions" : `Filter history to ${d} decisions only`;
}

function HistoryFeed({
	rows,
	rowsError,
	filtered,
	selected,
	onSelect,
}: {
	rows: ApprovalRow[] | null | undefined;
	rowsError: boolean;
	filtered: ApprovalRow[];
	selected: Selected | null;
	onSelect: (s: Selected) => void;
}) {
	if (!rows && !rowsError) {
		return (
			<div role="status" aria-busy="true" className="p-6 text-[var(--color-fg-3)]">
				Loading approval history…
			</div>
		);
	}
	if (!rows) {
		return <EmptyState title="approval history unavailable" />;
	}
	if (rows.length === 0) {
		return (
			<div className="relative overflow-hidden rounded-[var(--ss-radius-xl)]">
				<Noise patternAlpha={6} />
				<EmptyState className="relative z-10" title="no approval history yet" />
			</div>
		);
	}
	if (filtered.length === 0) {
		return <EmptyState title="no results match your filter" />;
	}
	return (
		<Feed label="Approval history">
			{filtered.map((row) => (
				<HistoryMessage
					key={row.id}
					row={row}
					selected={selected?.kind === "history" && selected.id === row.id}
					onOpen={() => onSelect({ kind: "history", id: row.id })}
				/>
			))}
		</Feed>
	);
}

interface HistorySectionProps {
	rows: ApprovalRow[] | null | undefined;
	rowsError: boolean;
	filtered: ApprovalRow[];
	filter: string;
	setFilter: (f: string) => void;
	search: string;
	setSearch: (s: string) => void;
	selected: Selected | null;
	onSelect: (s: Selected) => void;
}

function HistorySection(props: HistorySectionProps) {
	return (
		<section data-tutorial="appr-history">
			<div className="flex items-center justify-between mb-3 gap-3 flex-wrap">
				<Eyebrow as="h2">history</Eyebrow>
				<div className="flex items-center gap-2 flex-wrap">
					<Tabs
						aria-label="Filter history by decision"
						items={FILTER_OPTIONS.map((d) => ({
							value: d,
							label: d,
							title: filterTabTitle(d),
						}))}
						value={props.filter}
						onChange={(d) => props.setFilter(d)}
					/>
					<Input
						type="text"
						controlSize="sm"
						aria-label="Search approval history"
						placeholder="search tool, rule, command…"
						value={props.search}
						onChange={(e) => props.setSearch(e.target.value)}
						className="w-48 font-mono"
					/>
				</div>
			</div>

			<HistoryFeed
				rows={props.rows}
				rowsError={props.rowsError}
				filtered={props.filtered}
				selected={props.selected}
				onSelect={props.onSelect}
			/>
		</section>
	);
}

interface ThreadSectionProps {
	selectedPending: PendingItem | undefined;
	selectedRow: ApprovalRow | undefined;
	noisyCountByRule: Map<string, number>;
	onClose: () => void;
	onDecided: () => void;
	onAdjust: (target: RuleControlTarget) => void;
	onError: (message: string) => void;
	onAllowCommitted: (results: AllowBatchResult[], resolved: boolean) => void;
}

function ThreadSection(props: ThreadSectionProps) {
	const { selectedPending, selectedRow, noisyCountByRule } = props;
	return (
		<ThreadPortal
			open={selectedPending !== undefined || selectedRow !== undefined}
			title={selectedPending ? "Pending approval" : "Past decision"}
			onClose={props.onClose}
		>
			{selectedPending && (
				<PendingDetail
					item={selectedPending}
					noisyCount={noisyCountByRule.get(selectedPending.ruleId) ?? 0}
					onDecided={props.onDecided}
					onAdjust={props.onAdjust}
					onError={props.onError}
					onAllowCommitted={props.onAllowCommitted}
				/>
			)}
			{selectedRow && (
				<HistoryDetail
					row={selectedRow}
					noisyCount={noisyCountByRule.get(selectedRow.rule_id) ?? 0}
					onAdjust={props.onAdjust}
				/>
			)}
		</ThreadPortal>
	);
}

function countByRule(noisyRules: NoisyRule[]): Map<string, number> {
	const m = new Map<string, number>();
	for (const n of noisyRules) m.set(n.ruleId, n.count);
	return m;
}

function statsProps(
	pending: PendingItem[] | null | undefined,
	pendingError: unknown,
	rows: ApprovalRow[] | null | undefined,
	rowsError: unknown,
	summary: { counts: Record<string, number>; last24h: number },
) {
	return {
		pendingCount: pending ? pending.length : null,
		pendingUnavailable: !pending && !!pendingError,
		counts: rows ? summary.counts : null,
		last24h: rows ? summary.last24h : null,
		rowsUnavailable: !rows && !!rowsError,
	};
}

function useApprovalsData() {
	const counters = useSseEvents(["pending-changed", "rules-changed"]);
	const {
		data: pending,
		error: pendingError,
		refetch: refetchPending,
	} = useFetch<PendingItem[]>("/api/json/pending", [counters["pending-changed"]]);
	const historyTick = useLiveRefetch(
		["activity-updated"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);
	const { data: rows, error: rowsError } = useFetch<ApprovalRow[]>("/api/json/approvals", [
		counters["pending-changed"],
		historyTick,
	]);
	const { data: rulesData, refetch: refetchRules } = useFetch<RulesJson>(
		"/api/json/rules",
		[counters["rules-changed"]],
	);
	return {
		pending,
		pendingError,
		refetchPending,
		rows,
		rowsError,
		rulesData,
		refetchRules,
	};
}

export function ApprovalsPage() {
	const {
		pending,
		pendingError,
		refetchPending,
		rows,
		rowsError,
		rulesData,
		refetchRules,
	} = useApprovalsData();

	const [filter, setFilter] = useState<string>("all");
	const [search, setSearch] = useState("");
	const [selected, setSelected] = useState<Selected | null>(null);
	const [controlTarget, setControlTarget] = useState<RuleControlTarget | null>(
		null,
	);
	const [undo, setUndo] = useState<UndoState | null>(null);
	const [outcome, setOutcome] = useState<Outcome | null>(null);
	const dismissOutcome = useCallback(() => setOutcome(null), []);
	const { sweep, offer: offerSweep, dismiss: dismissSweep } = useSweepState();

	const ruleStateById = useMemo(() => indexRuleStates(rulesData), [rulesData]);
	const rulesLoaded = rulesData != null;

	const noisyRules = useMemo(
		() => computeNoisyRules(rows ?? [], pending ?? []),
		[rows, pending],
	);
	const noisyCountByRule = useMemo(() => countByRule(noisyRules), [noisyRules]);

	const { last24h, counts } = summarizeRows(rows);

	const filtered = filterRows(rows, filter, search);

	const { selectedPending, selectedRow } = findSelected(selected, pending, rows);

	async function handleApplyRuleControl(
		target: RuleControlTarget,
		current: RuleStateInfo,
		action: RuleAction,
	): Promise<{ ok: boolean; message?: string }> {
		const end = endStateFor(action, current);
		const prior = { decision: current.decision, enabled: current.enabled };

		const written = await writeRuleChange(target, current, end);
		if (!written.ok) return { ok: false, message: written.message };
		const { decisionSync } = written;

		const problems = await ruleChangeProblems(
			target.pendingId,
			action,
			decisionSync,
		);
		setOutcome(problemsOutcome(problems));
		offerSweep(allowRuleSweep(target.ruleId, action, decisionSync));

		setUndo({
			ruleId: target.ruleId,
			ruleMessage: target.ruleMessage,
			file: current.file,
			action,
			prior,
			end,
		});
		refetchPending();
		refetchRules();
		return { ok: true };
	}

	function handleAllowCommitted(
		results: AllowBatchResult[],
		resolved: boolean,
		item: PendingItem | undefined,
	) {
		setOutcome(summarizeAllowCommit(results, resolved));
		offerSweep(allowCommitSweep(item, results));
		refetchPending();
		refetchRules();
	}

	function handleDecideError(message: string) {
		setOutcome({ tone: "error", text: message });
	}

	async function handleUndoRuleControl(u: UndoState) {
		if (u.end.decision !== u.prior.decision) {
			await updateRuleDecision(u.ruleId, u.file, u.prior.decision);
		}
		if (u.end.enabled !== u.prior.enabled) {
			await setRuleEnabled(u.ruleId, u.prior.enabled);
		}
		refetchPending();
		refetchRules();
	}

	return (
		<div className="space-y-6">
			<div>
				<Eyebrow as="h1">approvals</Eyebrow>
				<p className="text-xs text-[var(--color-fg-3)] mt-1 font-mono">
					approve or deny pending tool calls · review past decisions · adjust or
					disable noisy rules
				</p>
			</div>

			<ApprovalsStats
				{...statsProps(pending, pendingError, rows, rowsError, {
					counts,
					last24h,
				})}
			/>

			<NoisyRulesCard noisyRules={noisyRules} onAdjust={setControlTarget} />

			<SweepSlot
				sweep={sweep}
				pending={pending}
				onApproved={refetchPending}
				onDismiss={dismissSweep}
			/>

			<PendingSection
				pending={pending}
				selected={selected}
				onSelect={setSelected}
				onDecided={refetchPending}
				onError={handleDecideError}
			/>

			<HistorySection
				rows={rows}
				rowsError={!!rowsError}
				filtered={filtered}
				filter={filter}
				setFilter={setFilter}
				search={search}
				setSearch={setSearch}
				selected={selected}
				onSelect={setSelected}
			/>

			<ThreadSection
				selectedPending={selectedPending}
				selectedRow={selectedRow}
				noisyCountByRule={noisyCountByRule}
				onClose={() => setSelected(null)}
				onDecided={refetchPending}
				onAdjust={setControlTarget}
				onError={handleDecideError}
				onAllowCommitted={(results, resolved) =>
					handleAllowCommitted(results, resolved, selectedPending)
				}
			/>

			<RuleControlSheet
				key={controlTarget?.ruleId ?? "closed"}
				target={controlTarget}
				current={
					controlTarget
						? (ruleStateById.get(controlTarget.ruleId) ?? null)
						: null
				}
				rulesLoaded={rulesLoaded}
				onClose={() => setControlTarget(null)}
				onConfirm={handleApplyRuleControl}
			/>

			<ApprovalsToasts
				undo={undo}
				outcome={outcome}
				onDismissUndo={() => setUndo(null)}
				onUndo={handleUndoRuleControl}
				onDismissOutcome={dismissOutcome}
			/>
		</div>
	);
}
