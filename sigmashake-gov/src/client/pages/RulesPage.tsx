import {
	type ComponentProps,
	type FocusEvent as ReactFocusEvent,
	memo,
	type ReactNode,
	type Ref,
	type RefObject,
	useCallback,
	useDeferredValue,
	useEffect,
	useId,
	useMemo,
	useRef,
	useState,
} from "react";
import {
	type CategoryCoverage,
	computeCoverage,
	type CoverageReport,
	getCategoryMeta,
	RULE_CATEGORIES,
} from "../core/categories";
import { CountUp, SpotlightCard } from "../components/bits";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button, IconButton } from "../components/ui/button";
import { Card, CardContent, ListRowButton } from "../components/ui/card";
import { Checkbox } from "../components/ui/check";
import { CodeBlock } from "../components/ui/code-block";
import { EmptyState } from "../components/ui/empty-state";
import { Input, Select } from "../components/ui/field";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { Tabs } from "../components/ui/tabs";
import {
	DECISION_COLOR as DS_DECISION_COLOR,
	DECISION_TEXT_CLASS,
	toneTextStyle,
} from "../components/ui/tone";
import { Toast } from "../components/ui/toast";
import { DecisionMix } from "../components/ui/decision-mix";
import { LiveCounter } from "../components/ui/live-counter";
import { RulePopover } from "../components/ui/rule-popover";
import { Sparkline } from "../components/ui/sparkline";
import { Toggle } from "../components/ui/toggle";
import { RecommendedRules } from "../components/RecommendedRules";
import { InvalidRulesFromData, RulesEmptyState } from "./RulesPageParts";
import { useFetch } from "../hooks/useFetch";
import { useLiveRefetch } from "../hooks/useLiveRefetch";
import { useRuleWriteProtection } from "../hooks/useRuleWriteProtection";
import { csrfHeaders } from "../lib/csrf";
import { useProgressiveCount } from "../lib/progressive-count";
import { after } from "../lib/timers";
import { isRouteSwitching } from "../lib/route-nav";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { readJson, readJsonAny } from "../lib/utils";
import {
	bounded,
	DECISION_TIMEOUT_MESSAGE,
	decisionKey,
	FORCE_NEEDS_SUBSTITUTE,
	FORCE_OPTION_LABEL,
	forceBlocked,
	runDecisionChange,
	useDecisionFeedback,
	verifyDecision,
	withDecisionTimeout,
} from "./rule-decision-feedback";
import {
	clearDraft,
	draftKey,
	loadDraft,
	mergeDraft,
	saveDraft,
} from "../lib/nav-state";

interface Rule {
	id: string;
	decision: string;
	message: string;
	enabled: boolean;
	ambient?: boolean;
	target?: string;
	category?: string;
	categoryInferred?: boolean;
	tags?: string[];
	substitute?: string | null;
}

type RuleWithFile = Rule & { file: string };

interface DisplayGroup {
	key: string;
	kind: "file" | "category";
	label: string;
	rules: RuleWithFile[];
	content?: string;
	accent?: string;
	icon?: string;
	sublabel?: string;
}

interface RulesetEntry {
	file: string;
	content: string;
	rules: Rule[];
}

interface RulesData {
	files: string[];
	rulesets: RulesetEntry[];
	invalid?: unknown;
}

interface RuleStat {
	hits: number;
	lastSeen: number;
	avgDurationMs: number;
	lastBlockAskSeen?: number;
}

interface RulesStatsResponse {
	window: string;
	stats: Record<string, RuleStat>;
}

export interface RulesPerformance {
	totalRules: number;
	activeRules: number;
	disabledRules: number;
	avgEvalMs: number;
	p95EvalMs: number;
	perRuleMs: number;
	evalsToday: number;
	evalsAllTime: number;
}

interface RuleAuditRow {
	id: string;
	tool: string;
	input: string;
	decision: string;
	timestamp: number;
	duration_ns: number | null;
}

interface RuleAuditResponse {
	ruleId: string;
	total: number;
	rows: RuleAuditRow[];
}

interface TriggerRow {
	id: string;
	timestamp: number;
	tool: string;
	input: string;
	ruleId: string | null;
	decision: string;
	durationMs: number | null;
	rulesEvaluated: number | null;
}

interface RecentTriggersResponse {
	rows: TriggerRow[];
	evalsLast60s: number;
	evalsLastHour: number;
	generatedAt: number;
}

type QuickChip =
	| "none"
	| "hot"
	| "blocked"
	| "slow"
	| "never"
	| "disabled"
	| "noisy";

type SortKey = "default" | "hits" | "slowest" | "recent" | "alpha";

const ACTIONABLE_DECISIONS = new Set(["block", "ask", "force", "deny"]);

const SSE_EVENTS = ["rules-changed"];

const DECISIONS = ["block", "ask", "log", "allow", "force", "shadow"];

const DECISION_COLOR: Record<string, string> = {
	block: DECISION_TEXT_CLASS.block,
	deny: DECISION_TEXT_CLASS.block,
	ask: DECISION_TEXT_CLASS.ask,
	allow: DECISION_TEXT_CLASS.allow,
	log: DECISION_TEXT_CLASS.log,
	force: DECISION_TEXT_CLASS.force,
	shadow: DECISION_TEXT_CLASS.shadow,
	ambient: "text-[var(--ds-text-secondary)]",
};

const DECISION_HEX: Record<string, string> = {
	block: DS_DECISION_COLOR.block,
	deny: DS_DECISION_COLOR.block,
	ask: DS_DECISION_COLOR.ask,
	allow: DS_DECISION_COLOR.allow,
	log: DS_DECISION_COLOR.log,
	force: DS_DECISION_COLOR.force,
	shadow: DS_DECISION_COLOR.shadow,
};

const WINDOW_OPTIONS = [
	{ value: "today", label: "today" },
	{ value: "7d", label: "7d" },
	{ value: "30d", label: "30d" },
	{ value: "all", label: "all" },
];

const POLL_INTERVAL_MS = 5000;

function humanHeaders(): Record<string, string> {
	return {
		"Content-Type": "application/json",
		"X-SSG-Human-Confirm": "1",
		...csrfHeaders(),
	};
}

async function toggleRule(ruleId: string, file: string) {
	await fetch("/api/rules/toggle", {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			"X-SSG-Human-Confirm": "1",
			...csrfHeaders(),
		},
		body: JSON.stringify({ ruleId, file }),
	});
}

interface DecisionReply {
	error?: string;
	warning?: string;
	synced?: boolean;
}

function parseDecisionReply(text: string): DecisionReply | null {
	try {
		return JSON.parse(text) as DecisionReply;
	} catch {
		return null;
	}
}

export function updateDecision(
	ruleId: string,
	file: string,
	decision: string,
): Promise<string | null> {
	return withDecisionTimeout((signal) =>
		postDecision(ruleId, file, decision, signal),
	);
}

async function postDecision(
	ruleId: string,
	file: string,
	decision: string,
	signal: AbortSignal,
): Promise<string | null> {
	try {
		const res = await fetch("/api/rules/update-decision", {
			method: "POST",
			headers: humanHeaders(),
			body: JSON.stringify({ ruleId, file, decision }),
			signal,
		});
		const text = await res.text();
		const body = parseDecisionReply(text);
		if (!res.ok) {
			return (
				body?.error ||
				text.trim() ||
				`The decision change failed (HTTP ${res.status}).`
			);
		}
		if (!body) {
			return "The daemon sent a reply that is not JSON, so the decision change is unconfirmed.";
		}
		if (body.synced === false || body.warning) {
			return body.warning || "The decision change is not active yet.";
		}
		return null;
	} catch {
		return "The decision change failed: the daemon did not answer.";
	}
}

function DecisionError({ message }: { message: string | null }) {
	if (!message) return null;
	return (
		<Toast
			floating={false}
			tone="error"
			aria-live="assertive"
			className="!p-1.5 text-xs"
		>
			{message}
		</Toast>
	);
}

function useDecisionChange(
	file: string,
	ruleId: string,
	listed: string,
	onChanged: () => void,
) {
	const key = decisionKey(file, ruleId);
	const feedback = useDecisionFeedback(key, listed);
	const change = (value: string) =>
		void runDecisionChange({
			key,
			from: listed,
			requested: value,
			submit: () => updateDecision(ruleId, file, value),
			verify: () => verifyDecision(file, ruleId, value),
			onChanged,
		});
	return { ...feedback, change };
}

function DecisionOptions({ blockForce }: { blockForce: boolean }) {
	return (
		<>
			{DECISIONS.map((d) => {
				const blocked = blockForce && d === "force";
				return (
					<option
						key={d}
						value={d}
						disabled={blocked}
						title={blocked ? FORCE_NEEDS_SUBSTITUTE : undefined}
					>
						{blocked ? FORCE_OPTION_LABEL : d}
					</option>
				);
			})}
		</>
	);
}

function ForceHint({ id, show }: { id: string; show: boolean }) {
	if (!show) return null;
	return (
		<span id={id} className="sr-only">
			{FORCE_NEEDS_SUBSTITUTE}
		</span>
	);
}

function SavingHint() {
	return (
		<span
			role="status"
			className="text-xs uppercase tracking-wider text-[var(--ds-text-secondary)]"
		>
			saving…
		</span>
	);
}

export async function bulkSetEnabled(
	targets: Array<{ ruleId: string; file: string }>,
	enabled: boolean,
) {
	return fetch("/api/rules/bulk-set-enabled", {
		method: "POST",
		headers: humanHeaders(),
		body: JSON.stringify({ targets, enabled }),
	}).then((r) => readJson<unknown>(r));
}

interface BulkDecisionReply {
	error?: string;
	changed?: number;
	errors?: Array<{ ruleId?: string; error?: string }>;
	warnings?: Array<{ ruleId?: string; warning?: string }>;
}

export function bulkUpdateDecision(
	targets: Array<{ ruleId: string; file: string }>,
	decision: string,
): Promise<string | null> {
	return withDecisionTimeout((signal) =>
		postBulkDecision(targets, decision, signal),
	);
}

async function postBulkDecision(
	targets: Array<{ ruleId: string; file: string }>,
	decision: string,
	signal: AbortSignal,
): Promise<string | null> {
	try {
		const res = await fetch("/api/rules/bulk-update-decision", {
			method: "POST",
			headers: humanHeaders(),
			body: JSON.stringify({ targets, decision }),
			signal,
		});
		const text = await res.text();
		const body = parseDecisionReply(text) as BulkDecisionReply | null;
		if (!res.ok) {
			return (
				body?.error ||
				text.trim() ||
				`The decision change failed (HTTP ${res.status}).`
			);
		}
		if (!body) {
			return "The daemon sent a reply that is not JSON, so the decision change is unconfirmed.";
		}
		const problems = [
			...(body.errors ?? []).map((e) => `${e.ruleId ?? "rule"}: ${e.error ?? "skipped"}`),
			...(body.warnings ?? []).map((w) => `${w.ruleId ?? "rule"}: ${w.warning ?? "not active yet"}`),
		];
		return problems.length > 0 ? problems.join(" ") : null;
	} catch {
		return "The decision change failed: the daemon did not answer.";
	}
}

async function bulkDelete(targets: Array<{ ruleId: string; file: string }>) {
	return fetch("/api/rules/bulk-delete", {
		method: "POST",
		headers: humanHeaders(),
		body: JSON.stringify({ targets }),
	}).then((r) => readJson<unknown>(r));
}

export async function firewallAction(
	path: "disable-all" | "enable-all" | "uninstall-all" | "reset-db",
	body: Record<string, unknown> = {},
) {
	return fetch(`/api/rules/${path}`, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			"X-SSG-Human-Confirm": "1",
			...csrfHeaders(),
		},
		body: JSON.stringify(body),
	}).then((r) => readJson<unknown>(r));
}

function formatRelativeTime(epoch: number): string {
	if (!epoch) return "never";
	const now = Date.now() / 1000;
	const diff = now - epoch;
	if (diff < 60) return `${Math.floor(diff)}s ago`;
	if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
	if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
	return `${Math.floor(diff / 86400)}d ago`;
}

function bucketTriggers(
	triggers: TriggerRow[] | undefined,
	bucketCount: number,
	windowMs: number,
	predicate?: (t: TriggerRow) => boolean,
): number[] {
	const buckets = new Array(bucketCount).fill(0);
	if (!triggers || triggers.length === 0) return buckets;
	const nowMs = Date.now();
	const start = nowMs - windowMs;
	const span = windowMs / bucketCount;
	for (const t of triggers) {
		const ts = t.timestamp * 1000;
		if (ts < start || ts > nowMs) continue;
		if (predicate && !predicate(t)) continue;
		const idx = Math.min(bucketCount - 1, Math.floor((ts - start) / span));
		buckets[idx] += 1;
	}
	return buckets;
}

function LivePulse({ active }: { active: boolean }) {
	return (
		<StatusPill tone={active ? "ok" : "idle"} pulse={active}>
			{active ? "live" : "paused"}
		</StatusPill>
	);
}

export function RuleToggle({
	rule,
	file: _file,
	onToggle,
}: {
	rule: Rule;
	file: string;
	onToggle: () => Promise<void>;
}) {
	const [pending, setPending] = useState(false);
	const locked = useRoleDisabled("rules_write", pending);
	return (
		<div className="flex items-center gap-2 shrink-0">
			<span
				className={`text-xs uppercase tracking-wider ${
					rule.enabled
						? "text-[var(--ds-text-primary)]"
						: "text-[var(--ds-text-muted)]"
				}`}
			>
				{rule.enabled ? "on" : "off"}
			</span>
			<Toggle
				size="sm"
				checked={rule.enabled}
				disabled={locked}
				title={roleLimit("rules_write")}
				label={`${rule.enabled ? "Disable" : "Enable"} rule ${rule.id}`}
				onChange={async () => {
					setPending(true);
					try {
						await onToggle();
					} finally {
						setPending(false);
					}
				}}
			/>
		</div>
	);
}

interface RuleWriteCardCopy {
	cardClass: string | undefined;
	badgeVariant: "amber" | "green";
	badgeLabel: string;
	text: string;
	buttonVariant: "primary" | "secondary";
	buttonLabel: string;
	buttonTitle: string;
}

const RULE_WRITE_OFF: RuleWriteCardCopy = {
	cardClass:
		"border-[var(--ds-decision-ask)] bg-[color-mix(in_srgb,var(--ds-decision-ask)_8%,var(--ds-bg-surface))]",
	badgeVariant: "amber",
	badgeLabel: "disabled",
	text: "Agents can currently Write/Edit .rules files. Turn this back on — preferred authoring path is ssg_apply_rule (MCP) with protection ON.",
	buttonVariant: "primary",
	buttonLabel: "enable",
	buttonTitle:
		"Enable rule-write protection — block agents from editing .rules files",
};

const RULE_WRITE_ON: RuleWriteCardCopy = {
	cardClass: undefined,
	badgeVariant: "green",
	badgeLabel: "enforced",
	text: "Agents cannot Write/Edit .sigmashake/rules directly. Author via ssg_apply_rule (MCP) or Apply files now — do not disable enforcement to update policy.",
	buttonVariant: "secondary",
	buttonLabel: "disable",
	buttonTitle:
		"Disable rule-write protection — allow agents to edit .rules files (shows a confirmation step)",
};

function RuleWriteControls({
	confirming,
	copy,
	saving,
	locked,
	update,
	setConfirming,
	onToggleClick,
}: {
	confirming: boolean;
	copy: RuleWriteCardCopy;
	saving: boolean;
	locked: boolean;
	update: (next: boolean) => Promise<void>;
	setConfirming: (value: boolean) => void;
	onToggleClick: () => void;
}) {
	const off = saving || locked;
	return (
		<div className="shrink-0">
			{confirming ? (
				<div className="flex items-center gap-1.5">
					<Button
						variant="danger"
						size="sm"
						onClick={() => update(false)}
						disabled={off}
						title={roleLimit(
							"config_admin",
							"Confirm: disable rule-write protection — agents will be able to edit .rules files",
						)}
					>
						disable
					</Button>
					<Button
						variant="ghost"
						size="sm"
						onClick={() => setConfirming(false)}
						disabled={saving}
						title="Cancel — keep rule-write protection enforced"
					>
						cancel
					</Button>
				</div>
			) : (
				<Button
					variant={copy.buttonVariant}
					size="sm"
					onClick={onToggleClick}
					disabled={off}
					title={roleLimit("config_admin", copy.buttonTitle)}
				>
					{copy.buttonLabel}
				</Button>
			)}
		</div>
	);
}

function RuleWriteEnforcementCard() {
	const { enforced, loaded, saving, locked, setEnforced } = useRuleWriteProtection();
	const [confirming, setConfirming] = useState(false);

	async function update(next: boolean) {
		await setEnforced(next);
		setConfirming(false);
	}

	function onToggleClick() {
		if (enforced) setConfirming(true);
		else void update(true);
	}

	if (!loaded) return null;

	const copy = enforced ? RULE_WRITE_ON : RULE_WRITE_OFF;
	return (
		<Card className={copy.cardClass}>
			<CardContent className="px-3 py-2.5">
				<div className="flex items-center gap-3">
					<div className="flex-1 min-w-0">
						<div className="flex items-center gap-2">
							<Eyebrow>rule-write protection</Eyebrow>
							<Badge variant={copy.badgeVariant}>{copy.badgeLabel}</Badge>
						</div>
						<p className="text-xs text-[var(--ds-text-secondary)] mt-1 leading-snug">
							{copy.text}
						</p>
					</div>
					<RuleWriteControls
						confirming={confirming}
						copy={copy}
						saving={saving}
						locked={locked}
						update={update}
						setConfirming={setConfirming}
						onToggleClick={onToggleClick}
					/>
				</div>
			</CardContent>
		</Card>
	);
}

type MixCounters = Record<
	"allow" | "block" | "ask" | "log" | "force" | "shadow",
	number
>;

function toMixCounters(hits: Record<string, number>): MixCounters {
	return {
		allow: hits.allow ?? 0,
		block: hits.block ?? 0,
		ask: hits.ask ?? 0,
		log: hits.log ?? 0,
		force: hits.force ?? 0,
		shadow: hits.shadow ?? 0,
	};
}

function HeroCounters({
	perf,
	triggers,
	livePoll,
	sparkBuckets,
}: {
	perf: RulesPerformance | null;
	triggers: RecentTriggersResponse | null;
	livePoll: boolean;
	sparkBuckets: number[];
}) {
	const evalsLast60s = triggers?.evalsLast60s ?? 0;
	const evalsLastHour = triggers?.evalsLastHour ?? 0;

	const totalRules = perf?.totalRules ?? 0;
	const activeRules = perf?.activeRules ?? 0;
	const pctActive = totalRules > 0 ? (activeRules / totalRules) * 100 : 0;

	const evalRatePerSec = evalsLast60s / 60;

	return (
		<>
			<div>
				<Eyebrow>rules active</Eyebrow>
				<div className="font-mono text-2xl text-[var(--ds-text-primary)] tabular-nums leading-none mt-0.5">
					<LiveCounter value={activeRules} />
					<span className="text-[var(--ds-text-muted)] text-base">
						/{totalRules}
					</span>
				</div>
				<Eyebrow className="mt-1">{pctActive.toFixed(0)}% on</Eyebrow>
			</div>

			<div className="h-12 w-px bg-[var(--ds-border-subtle)] hidden md:block" />

			<div>
				<div className="flex items-center gap-2">
					<Eyebrow>evals · last 60s</Eyebrow>
					<LivePulse active={livePoll} />
				</div>
				<div className="font-mono text-2xl text-[var(--ds-decision-allow)] tabular-nums leading-none mt-0.5">
					<LiveCounter value={evalsLast60s} curve="spring" />
				</div>
				<Eyebrow className="mt-1">~{evalRatePerSec.toFixed(1)}/s</Eyebrow>
			</div>

			<div className="h-12 w-px bg-[var(--ds-border-subtle)] hidden md:block" />

			<div>
				<Eyebrow>last hour</Eyebrow>
				<div className="flex items-center gap-2 mt-0.5">
					<span className="font-mono text-2xl text-[var(--ds-text-primary)] tabular-nums leading-none">
						<LiveCounter value={evalsLastHour} />
					</span>
					<Sparkline
						data={sparkBuckets}
						width={120}
						height={32}
						color="var(--ds-color-primary)"
					/>
				</div>
				<Eyebrow className="mt-1">evals · 2-min buckets</Eyebrow>
			</div>
		</>
	);
}

function HeroControls({
	livePoll,
	onTogglePoll,
	statsWindow,
	onWindowChange,
}: {
	livePoll: boolean;
	onTogglePoll: () => void;
	statsWindow: string;
	onWindowChange: (w: string) => void;
}) {
	return (
		<div className="ml-auto flex items-center gap-2">
			<Button
				type="button"
				variant="ghost"
				size="sm"
				onClick={onTogglePoll}
				title={livePoll ? "Pause auto-refresh" : "Resume auto-refresh"}
			>
				{livePoll ? "⏸ pause" : "▶ resume"}
			</Button>
			<Tabs
				aria-label="Stats window"
				activation="manual"
				items={WINDOW_OPTIONS.map((w) => ({
					...w,
					title: `Show stats for window: ${w.label}`,
				}))}
				value={statsWindow}
				onChange={onWindowChange}
			/>
		</div>
	);
}

function HeroDecisionPanels({
	totalHits,
	mixCounters,
	statsWindow,
	actionableBuckets,
}: {
	totalHits: number;
	mixCounters: MixCounters;
	statsWindow: string;
	actionableBuckets: number[];
}) {
	return (
		<div className="grid grid-cols-1 lg:grid-cols-[1.4fr_1fr] gap-4 pt-2 border-t border-[var(--ds-border-subtle)]">
			<div>
				<div className="flex items-center justify-between mb-1.5">
					<Eyebrow>decision mix · {statsWindow}</Eyebrow>
					<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
						{totalHits.toLocaleString()} hits
					</span>
				</div>
				<DecisionMix counters={mixCounters} showLegend={true} />
			</div>
			<div>
				<div className="flex items-center justify-between mb-1.5">
					<Eyebrow>block/ask/force · last hour</Eyebrow>
					<span className="text-xs font-mono text-[var(--ds-decision-ask)] tabular-nums">
						{actionableBuckets.reduce((s, b) => s + b, 0)} actionable
					</span>
				</div>
				<Sparkline
					data={actionableBuckets}
					width={400}
					height={48}
					color={DS_DECISION_COLOR.block}
				/>
			</div>
		</div>
	);
}

function HeroStatsBar({
	perf,
	triggers,
	decisionAggregates,
	livePoll,
	onTogglePoll,
	statsWindow,
	onWindowChange,
}: {
	perf: RulesPerformance | null;
	triggers: RecentTriggersResponse | null;
	decisionAggregates: {
		ruleCount: Record<string, number>;
		hits: Record<string, number>;
	};
	livePoll: boolean;
	onTogglePoll: () => void;
	statsWindow: string;
	onWindowChange: (w: string) => void;
}) {
	const sparkBuckets = useMemo(
		() => bucketTriggers(triggers?.rows, 30, 60 * 60 * 1000),
		[triggers?.rows],
	);

	const actionableBuckets = useMemo(
		() =>
			bucketTriggers(triggers?.rows, 30, 60 * 60 * 1000, (t) =>
				ACTIONABLE_DECISIONS.has(t.decision),
			),
		[triggers?.rows],
	);

	const mixCounters = toMixCounters(decisionAggregates.hits);
	const totalHits = Object.values(mixCounters).reduce((a, b) => a + b, 0);

	return (
		<Card>
			<CardContent className="px-4 py-3 space-y-3">
				<div className="flex items-center gap-4 flex-wrap">
					<HeroCounters
						perf={perf}
						triggers={triggers}
						livePoll={livePoll}
						sparkBuckets={sparkBuckets}
					/>
					<HeroControls
						livePoll={livePoll}
						onTogglePoll={onTogglePoll}
						statsWindow={statsWindow}
						onWindowChange={onWindowChange}
					/>
				</div>

				{(totalHits > 0 || actionableBuckets.some((b) => b > 0)) && (
					<HeroDecisionPanels
						totalHits={totalHits}
						mixCounters={mixCounters}
						statsWindow={statsWindow}
						actionableBuckets={actionableBuckets}
					/>
				)}
			</CardContent>
		</Card>
	);
}

export function PerformanceCard({ perf }: { perf: RulesPerformance | null }) {
	if (!perf) return null;
	const loadColor =
		perf.avgEvalMs > 100
			? DECISION_TEXT_CLASS.block
			: perf.avgEvalMs > 50
				? DECISION_TEXT_CLASS.ask
				: DECISION_TEXT_CLASS.allow;
	return (
		<Card>
			<CardContent className="px-3 py-2.5">
				<div className="flex items-baseline gap-4 flex-wrap">
					<div>
						<Eyebrow>avg eval</Eyebrow>
						<div className={`font-mono text-sm tabular-nums ${loadColor}`}>
							{perf.avgEvalMs.toFixed(1)}
							<span className="text-[var(--ds-text-muted)] ml-0.5 text-xs">
								ms
							</span>
						</div>
					</div>
					<div>
						<Eyebrow>p95</Eyebrow>
						<div className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
							{perf.p95EvalMs.toFixed(1)}
							<span className="text-[var(--ds-text-muted)] ml-0.5 text-xs">
								ms
							</span>
						</div>
					</div>
					<div>
						<Eyebrow>per-rule</Eyebrow>
						<div className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
							~{perf.perRuleMs.toFixed(3)}
							<span className="text-[var(--ds-text-muted)] ml-0.5 text-xs">
								ms
							</span>
						</div>
					</div>
					<div>
						<Eyebrow>evals today</Eyebrow>
						<div className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
							{perf.evalsToday.toLocaleString()}
						</div>
					</div>
					<div className="ml-auto text-right">
						<Eyebrow>all-time evals</Eyebrow>
						<div className="font-mono text-sm text-[var(--ds-text-secondary)] tabular-nums">
							{perf.evalsAllTime.toLocaleString()}
						</div>
					</div>
				</div>
				{perf.avgEvalMs > 50 && (
					<p className="mt-2 text-xs text-[var(--ds-decision-ask)]">
						⚡ avg eval &gt; 50ms — consider trimming or disabling low-value
						rules.
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function TopRulesChart({
	stats,
	ruleIndex,
	triggers,
	statsWindow,
	onJump,
}: {
	stats: Record<string, RuleStat>;
	ruleIndex: Map<string, { rule: Rule; file: string }>;
	triggers: TriggerRow[] | undefined;
	statsWindow: string;
	onJump: (ruleId: string) => void;
}) {
	const rows = useMemo(() => {
		const entries = Object.entries(stats)
			.filter(([, s]) => s.hits > 0)
			.sort(([, a], [, b]) => b.hits - a.hits)
			.slice(0, 10);
		const maxHits = entries[0]?.[1].hits ?? 1;
		return entries.map(([id, s]) => {
			const entry = ruleIndex.get(id);
			const sparkData = bucketTriggers(
				triggers,
				20,
				60 * 60 * 1000,
				(t) => t.ruleId === id,
			);
			return {
				id,
				stat: s,
				entry,
				pct: (s.hits / maxHits) * 100,
				sparkData,
				color: entry
					? (DECISION_HEX[entry.rule.decision] ?? DS_DECISION_COLOR.log)
					: DS_DECISION_COLOR.log,
			};
		});
	}, [stats, ruleIndex, triggers]);

	if (rows.length === 0) {
		return (
			<Card>
				<CardContent className="px-3 py-3">
					<Eyebrow className="mb-1">
						top rules · {statsWindow}
					</Eyebrow>
					<p className="text-xs font-mono text-[var(--ds-text-secondary)]">
											no rules have fired in this window yet
					</p>
				</CardContent>
			</Card>
		);
	}

	return (
		<Card>
			<CardContent className="px-3 py-3">
				<div className="flex items-center justify-between mb-2">
					<Eyebrow>
						top rules · {statsWindow}
					</Eyebrow>
					<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
						top {rows.length} · click to jump
					</span>
				</div>
				<div className="space-y-1">
					{rows.map((r) => (
						<ListRowButton
							key={r.id}
							variant="bare"
							onClick={() => onJump(r.id)}
							title={`Jump to rule ${r.id} — ${r.stat.hits} hit${r.stat.hits !== 1 ? "s" : ""}, avg ${r.stat.avgDurationMs.toFixed(1)}ms`}
							className="group flex-col items-stretch gap-0 px-1 py-1 rounded-[var(--ss-radius-xs)]"
						>
							<div className="flex items-center gap-2 text-[11px] font-mono">
								<span
									className={`uppercase tracking-wider w-12 shrink-0 ${
										r.entry
											? (DECISION_COLOR[r.entry.rule.decision] ??
												"text-[var(--ds-text-secondary)]")
											: "text-[var(--ds-text-muted)]"
									}`}
								>
									{r.entry?.rule.decision ?? "—"}
								</span>
								<code className="text-[var(--ds-text-primary)] group-hover:text-[var(--ds-text-primary)] truncate flex-1 min-w-0">
									{r.id}
								</code>
								<Sparkline
									data={r.sparkData}
									width={60}
									height={16}
									color={r.color}
								/>
								<span className="text-[var(--ds-text-primary)] tabular-nums shrink-0 w-10 text-right">
									{r.stat.hits}
								</span>
								<span className="text-[var(--ds-text-secondary)] tabular-nums shrink-0 w-14 text-right">
									{r.stat.avgDurationMs.toFixed(1)}ms
								</span>
								<span className="text-[var(--ds-text-muted)] tabular-nums shrink-0 w-14 text-right">
									{formatRelativeTime(r.stat.lastSeen)}
								</span>
							</div>
							<div className="relative h-1 mt-1 mb-1 bg-[var(--ds-bg-subtle)] rounded-sm overflow-hidden">
								<div
									className="absolute inset-y-0 left-0 rounded-sm transition-[width] duration-500 ease-out"
									style={{
										width: `${r.pct}%`,
										background: r.color,
										opacity: 0.6,
									}}
								/>
							</div>
						</ListRowButton>
					))}
				</div>
			</CardContent>
		</Card>
	);
}

type FirewallRunAction = "disable" | "enable" | "uninstall" | "reset";

interface FirewallCounts {
	totalRules: number;
	activeRules: number;
}

interface FirewallActionSpec {
	action: FirewallRunAction;
	variant: "secondary" | "danger";
	tone: "amber" | "emerald" | "red";
	idleLabel: string;
	busyLabel: string;
	confirmLabel: (counts: FirewallCounts) => string;
	title: (counts: FirewallCounts) => string;
	blocked: (counts: FirewallCounts) => boolean;
}

const FIREWALL_ACTIONS: readonly FirewallActionSpec[] = [
	{
		action: "disable",
		variant: "secondary",
		tone: "amber",
		idleLabel: "disable all",
		busyLabel: "disabling…",
		confirmLabel: (c) => `disable ${c.activeRules} rules`,
		title: (c) => `Disable all ${c.activeRules} active rules — reversible`,
		blocked: (c) => c.activeRules === 0,
	},
	{
		action: "enable",
		variant: "secondary",
		tone: "emerald",
		idleLabel: "enable all",
		busyLabel: "enabling…",
		confirmLabel: (c) => `enable ${c.totalRules - c.activeRules} rules`,
		title: (c) => `Enable all ${c.totalRules - c.activeRules} disabled rules`,
		blocked: (c) => c.activeRules === c.totalRules,
	},
	{
		action: "uninstall",
		variant: "danger",
		tone: "red",
		idleLabel: "uninstall all",
		busyLabel: "uninstalling…",
		confirmLabel: (c) => `UNINSTALL ${c.totalRules} rules`,
		title: (c) =>
			`Uninstall all ${c.totalRules} rules — wipes ~/.sigmashake/rules/ (irreversible)`,
		blocked: (c) => c.totalRules === 0,
	},
	{
		action: "reset",
		variant: "secondary",
		tone: "amber",
		idleLabel: "reset DB",
		busyLabel: "resetting…",
		confirmLabel: () => "reset rules DB",
		title: () =>
			"Clear the rules table in the database and re-import from .rules files. Audit log + cost history are preserved.",
		blocked: () => false,
	},
];

const FIREWALL_PATH = {
	disable: "disable-all",
	enable: "enable-all",
	reset: "reset-db",
} as const;

function runFirewallAction(action: FirewallRunAction): Promise<unknown> {
	if (action === "uninstall") {
		return firewallAction("uninstall-all", {
			confirm: "UNINSTALL_ALL_RULES",
		});
	}
	return firewallAction(FIREWALL_PATH[action]);
}

function FirewallActionControl({
	spec,
	counts,
	pending,
	confirming,
	onAsk,
	onCancel,
	onConfirm,
}: {
	spec: FirewallActionSpec;
	counts: FirewallCounts;
	pending: string | null;
	confirming: boolean;
	onAsk: () => void;
	onCancel: () => void;
	onConfirm: () => void;
}) {
	if (confirming) {
		return (
			<ConfirmRow
				onConfirm={onConfirm}
				onCancel={onCancel}
				tone={spec.tone}
				label={spec.confirmLabel(counts)}
				disabled={pending !== null}
			/>
		);
	}
	return (
		<Button
			variant={spec.variant}
			size="sm"
			onClick={onAsk}
			disabled={pending !== null || spec.blocked(counts)}
			title={spec.title(counts)}
		>
			{pending === spec.action ? spec.busyLabel : spec.idleLabel}
		</Button>
	);
}

function FirewallCard({
	totalRules,
	activeRules,
	onChanged,
}: {
	totalRules: number;
	activeRules: number;
	onChanged: () => void;
}) {
	const [pending, setPending] = useState<string | null>(null);
	const [confirmAction, setConfirmAction] = useState<null | FirewallRunAction>(
		null,
	);

	async function run(action: FirewallRunAction) {
		setPending(action);
		try {
			await runFirewallAction(action);
			onChanged();
		} finally {
			setPending(null);
			setConfirmAction(null);
		}
	}

	const counts: FirewallCounts = { totalRules, activeRules };

	return (
		<Card>
			<CardContent className="px-3 py-2.5">
				<div className="flex items-center gap-3 flex-wrap">
					<div className="flex-1 min-w-0">
						<div className="flex items-center gap-2">
							<Eyebrow className="text-[var(--ds-text-primary)]">
								rule firewall
							</Eyebrow>
							<Eyebrow>
								{activeRules}/{totalRules} active
							</Eyebrow>
						</div>
						<p className="text-xs text-[var(--ds-text-secondary)] mt-1 leading-snug">
							Master switches across every installed ruleset. Disable / enable
							are reversible; uninstall wipes <code>~/.sigmashake/rules/</code>.
							Reset DB clears the rules table (audit log + cost history kept)
							and re-imports <code>.rules</code> files. Optional: Apply files
							now force-applies disk → DB; the daemon already auto-applies.
						</p>
					</div>
					<div className="flex items-center gap-1.5 flex-wrap">
						{FIREWALL_ACTIONS.map((spec) => (
							<FirewallActionControl
								key={spec.action}
								spec={spec}
								counts={counts}
								pending={pending}
								confirming={confirmAction === spec.action}
								onAsk={() => setConfirmAction(spec.action)}
								onCancel={() => setConfirmAction(null)}
								onConfirm={() => void run(spec.action)}
							/>
						))}
					</div>
				</div>
			</CardContent>
		</Card>
	);
}

function ConfirmRow({
	onConfirm,
	onCancel,
	tone,
	label,
	disabled,
}: {
	onConfirm: () => void;
	onCancel: () => void;
	tone: "amber" | "emerald" | "red";
	label: string;
	disabled: boolean;
}) {
	const confirmVariant = {
		amber: "secondary",
		emerald: "primary",
		red: "danger",
	}[tone] as "secondary" | "primary" | "danger";
	return (
		<div className="flex items-center gap-1.5">
			<Button
				variant={confirmVariant}
				size="sm"
				onClick={onConfirm}
				disabled={disabled}
				title={`Confirm: ${label}`}
			>
				confirm: {label}
			</Button>
			<Button
				variant="ghost"
				size="sm"
				onClick={onCancel}
				disabled={disabled}
				title="Cancel — go back without applying this action"
			>
				cancel
			</Button>
		</div>
	);
}

function revealFocusedControl(e: ReactFocusEvent<HTMLDivElement>): void {
	if (e.target instanceof HTMLElement) {
		e.target.scrollIntoView({ block: "nearest", inline: "nearest" });
	}
}

function BulkActionBar({
	selected,
	onClear,
	onApply,
}: {
	selected: Array<{ ruleId: string; file: string }>;
	onClear: () => void;
	onApply: (
		action: "enable" | "disable" | "delete" | "decision",
		decision?: string,
	) => Promise<string | null>;
}) {
	const [pending, setPending] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [decisionDraft, setDecisionDraft] = useState("block");
	const [confirmingDelete, setConfirmingDelete] = useState(false);
	const locked = useRoleDisabled("config_admin", pending !== null);

	if (selected.length === 0) return null;

	const plural = selected.length !== 1 ? "s" : "";

	async function fire(
		action: "enable" | "disable" | "delete" | "decision",
		decision?: string,
	) {
		setPending(action);
		setError(null);
		try {
			setError(await onApply(action, decision));
		} finally {
			setPending(null);
			setConfirmingDelete(false);
		}
	}

	return (
		<div data-rules-bulk-bar>
			<Card className="border-[var(--ds-border-strong)]">
				<CardContent className="px-3 py-2">
					<div
						className="flex flex-nowrap items-center gap-2 overflow-x-auto whitespace-nowrap"
						onFocusCapture={revealFocusedControl}
					>
						<Eyebrow className="text-[var(--ds-text-primary)]">
							{selected.length} selected
						</Eyebrow>
						<span className="text-[var(--ds-text-muted)]">·</span>
						<Button
							variant="secondary"
							size="sm"
							onClick={() => void fire("enable")}
							disabled={locked}
							title={roleLimit("config_admin", `Enable ${selected.length} selected rule${plural}`)}
						>
							{pending === "enable" ? "…" : "enable"}
						</Button>
						<Button
							variant="secondary"
							size="sm"
							onClick={() => void fire("disable")}
							disabled={locked}
							title={roleLimit("config_admin", `Disable ${selected.length} selected rule${plural}`)}
						>
							{pending === "disable" ? "…" : "disable"}
						</Button>
						<div className="flex items-center gap-1">
							<Select
								aria-label="Decision to apply"
								controlSize="sm"
								className={`w-auto uppercase tracking-wider ${
									DECISION_COLOR[decisionDraft] ?? ""
								}`}
								value={decisionDraft}
								onChange={(e) => setDecisionDraft(e.target.value)}
								disabled={pending !== null}
							>
								{DECISIONS.map((d) => (
									<option key={d} value={d}>
										{d}
									</option>
								))}
							</Select>
							<Button
								variant="secondary"
								size="sm"
								onClick={() => void fire("decision", decisionDraft)}
								disabled={locked}
								title={roleLimit("config_admin", `Set decision to "${decisionDraft}" on ${selected.length} selected rule${plural}`)}
							>
								{pending === "decision" ? "…" : "set decision"}
							</Button>
						</div>
						{confirmingDelete ? (
							<ConfirmRow
								onConfirm={() => void fire("delete")}
								onCancel={() => setConfirmingDelete(false)}
								tone="red"
								label={`delete ${selected.length}`}
								disabled={pending !== null}
							/>
						) : (
							<Button
								variant="danger"
								size="sm"
								onClick={() => setConfirmingDelete(true)}
								disabled={locked}
								title={roleLimit("config_admin", `Delete ${selected.length} selected rule${plural} — requires confirmation`)}
							>
								delete…
							</Button>
						)}
						<Button
							variant="ghost"
							size="sm"
							className="ml-auto"
							onClick={onClear}
							disabled={pending !== null}
							title="Clear selection — deselect all rules"
						>
							clear
						</Button>
					</div>
					<DecisionError message={error} />
				</CardContent>
			</Card>
		</div>
	);
}

interface CustomizeToast {
	msg: string;
	type: "ok" | "error";
}

interface CustomizeResponse {
	ok?: boolean;
	error?: string;
	detail?: string;
	exceptions?: string[];
	synced?: boolean;
	warning?: string;
}

function fieldLabel(field: string): string {
	if (field === "command") return "command";
	if (field === "path") return "file path";
	if (field === "content") return "file contents";
	if (field === "tool") return "tool name";
	return "command";
}

type ExceptionField = "command" | "path" | "content" | "tool";

const EXCEPTION_FIELDS: readonly ExceptionField[] = [
	"command",
	"path",
	"content",
	"tool",
];

function restoreExceptionField(key: string): ExceptionField {
	const merged = mergeDraft(
		{ exceptionField: "command" as ExceptionField },
		loadDraft(key),
	);
	const found = EXCEPTION_FIELDS.find((f) => f === merged.exceptionField);
	return found ?? "command";
}

function customizeRequest(
	ruleId: string,
	body: Record<string, unknown>,
): RequestInit {
	return {
		method: "POST",
		headers: { ...humanHeaders(), Accept: "application/json" },
		body: JSON.stringify({ ruleId, ...body }),
	};
}

const DELETE_RULE_TITLE =
	"Permanently delete this rule — removes it from the .rules file and the database";

function DeleteRuleButton({
	saving,
	onDelete,
}: {
	saving: boolean;
	onDelete: () => void;
}) {
	const locked = useRoleDisabled("rules_write", saving);
	return (
		<Button
			type="button"
			variant="danger"
			size="sm"
			onClick={onDelete}
			disabled={locked}
			title={roleLimit("rules_write", DELETE_RULE_TITLE)}
		>
			{saving ? "…" : "delete rule"}
		</Button>
	);
}

export interface CustomizeEnv {
	rule: RuleWithFile;
	draftKey: string;
	setSaving: (saving: boolean) => void;
	showToast: (msg: string, type: "ok" | "error") => void;
	setExceptions: (exceptions: string[]) => void;
	onChanged: () => void;
}

interface CustomizeReply {
	ok: boolean;
	body: CustomizeResponse;
}

async function postCustomize(
	ruleId: string,
	body: Record<string, unknown>,
	signal: AbortSignal,
): Promise<CustomizeReply> {
	const r = await fetch("/api/rules/customize", {
		...customizeRequest(ruleId, body),
		signal,
	});
	return { ok: r.ok, body: await readJsonAny<CustomizeResponse>(r) };
}

function customizeNoAnswer(body: Record<string, unknown>): CustomizeReply {
	const error =
		"decision" in body
			? DECISION_TIMEOUT_MESSAGE
			: "The daemon did not answer the change.";
	return { ok: false, body: { error } };
}

async function customizeCall(
	env: CustomizeEnv,
	body: Record<string, unknown>,
): Promise<CustomizeResponse | null> {
	env.setSaving(true);
	try {
		const reply = await bounded<CustomizeReply>(
			(signal) => postCustomize(env.rule.id, body, signal),
			customizeNoAnswer(body),
		);
		const d = reply.body;
		if (!reply.ok || d.error) {
			const msg = d.detail ?? d.error ?? "Unknown error";
			env.showToast(msg, "error");
			return d;
		}
		if (Array.isArray(d.exceptions)) env.setExceptions(d.exceptions);
		return d;
	} catch (e) {
		env.showToast(e instanceof Error ? e.message : "Request failed", "error");
		return null;
	} finally {
		env.setSaving(false);
	}
}

function persistRuleDraft(key: string, patch: Record<string, unknown>) {
	const prev = loadDraft(key) ?? {};
	saveDraft(key, { ...prev, ...patch });
}

export async function saveRuleField(
	env: CustomizeEnv,
	label: string,
	body: Record<string, unknown>,
): Promise<boolean> {
	const d = await customizeCall(env, body);
	if (!d?.ok) return false;
	if ("message" in body) clearDraft(env.draftKey);
	const active = d.synced !== false && !d.warning;
	if (active) {
		env.showToast(`${label} updated`, "ok");
	} else {
		env.showToast(
			d.warning || `${label} was saved to the file but is not active yet.`,
			"error",
		);
	}
	const stale = active ? await staleDecisionAfterSave(env, body) : null;
	if (stale !== null) env.showToast(stale, "error");
	env.onChanged();
	return stale === null;
}

function staleDecisionAfterSave(
	env: CustomizeEnv,
	body: Record<string, unknown>,
): Promise<string | null> {
	const requested = body["decision"];
	if (typeof requested !== "string") return Promise.resolve(null);
	return verifyDecision(env.rule.file, env.rule.id, requested);
}

async function saveDecisionDraft(
	env: CustomizeEnv,
	decision: string,
	reset: (value: string) => void,
): Promise<void> {
	const saved = await saveRuleField(env, "Decision", { decision });
	if (!saved) reset(env.rule.decision);
}

async function addRuleException(
	env: CustomizeEnv,
	input: string,
	exceptionField: ExceptionField,
	clearInput: () => void,
): Promise<void> {
	const value = input.trim();
	if (!value) return;
	const d = await customizeCall(env, {
		addExceptions: [value],
		exceptionField,
		exceptionOperator: "CONTAINS",
	});
	if (d?.ok) {
		clearInput();
		clearDraft(env.draftKey);
		env.showToast(`Exception added — rule will skip "${value}"`, "ok");
		env.onChanged();
	}
}

async function removeRuleException(
	env: CustomizeEnv,
	value: string,
): Promise<void> {
	const d = await customizeCall(env, { removeException: value });
	if (d?.ok) {
		env.showToast(`Exception removed`, "ok");
		env.onChanged();
	}
}

async function deleteRuleCall(
	env: CustomizeEnv,
	closePanel: () => void,
): Promise<void> {
	const d = await customizeCall(env, { delete: true });
	if (d?.ok) {
		clearDraft(env.draftKey);
		env.showToast(`Rule ${env.rule.id} deleted`, "ok");
		closePanel();
		env.onChanged();
	}
}

function normalizePriority(v: string): string {
	if (v === "") return "";
	return String(Math.min(100, Math.max(0, parseInt(v, 10) || 0)));
}

const EXCEPTION_FIELD_LABELS = [
	["command", "command text"],
	["path", "file path"],
	["content", "file contents"],
	["tool", "tool name"],
] as const;

function CustomizeHeader({
	ruleId,
	toast,
}: {
	ruleId: string;
	toast: CustomizeToast | null;
}) {
	return (
		<div className="px-3 py-2 flex items-center gap-2 flex-wrap">
			<Eyebrow className="text-[var(--ds-text-primary)]">customize</Eyebrow>
			<code className="text-xs font-mono text-[var(--ds-text-secondary)] truncate max-w-[200px]">
				{ruleId}
			</code>
			{toast && (
				<Toast
					floating={false}
					tone={toast.type === "ok" ? "success" : "error"}
					aria-live={toast.type === "error" ? "assertive" : "polite"}
					className="ml-auto !p-1.5 text-xs"
				>
					{toast.msg}
				</Toast>
			)}
		</div>
	);
}

function ExceptionList({
	exceptions,
	locked,
	onRemove,
}: {
	exceptions: string[] | null;
	locked: boolean;
	onRemove: (value: string) => void;
}) {
	if (exceptions === null || exceptions.length === 0) {
		return (
			<p className="text-xs text-[var(--ds-text-secondary)]">
				No exceptions yet — add one above to allow specific values through.
			</p>
		);
	}
	return (
		<div className="space-y-1">
			<Eyebrow>Current exceptions</Eyebrow>
			<div className="rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] divide-y divide-[var(--ds-border-subtle)] overflow-hidden">
				{exceptions.map((ex) => (
					<div
						key={ex}
						className="flex items-center gap-2 px-2.5 py-1.5 text-xs font-mono group"
					>
						<span className="text-[var(--ds-decision-allow)] shrink-0">Allowed:</span>
						<code className="flex-1 min-w-0 text-[var(--ds-text-primary)] truncate">
							{ex}
						</code>
						<IconButton
							type="button"
							size="sm"
							variant="danger"
							onClick={() => onRemove(ex)}
							disabled={locked}
							title={roleLimit(
								"rules_write",
								`Remove this exception — the rule will fire again when it sees "${ex}"`,
							)}
							className="shrink-0 opacity-0 group-hover:opacity-100 focus:opacity-100"
							aria-label={`Remove exception "${ex}"`}
						>
							✕
						</IconButton>
					</div>
				))}
			</div>
		</div>
	);
}

function ExceptionsSection({
	exceptionField,
	exceptionInput,
	exceptions,
	saving,
	locked,
	onPickField,
	onInput,
	onAdd,
	onRemove,
}: {
	exceptionField: ExceptionField;
	exceptionInput: string;
	exceptions: string[] | null;
	saving: boolean;
	locked: boolean;
	onPickField: (field: ExceptionField) => void;
	onInput: (value: string) => void;
	onAdd: () => void;
	onRemove: (value: string) => void;
}) {
	return (
		<div className="px-3 py-2.5 space-y-2">
			<div>
				<p className="text-xs font-medium text-[var(--ds-text-primary)]">
					Exceptions — skip this rule when the{" "}
					<span className="font-semibold underline">
						{fieldLabel(exceptionField)}
					</span>{" "}
					contains:
				</p>
				<p className="text-xs text-[var(--ds-text-secondary)] mt-0.5">
					Add specific values that should always be allowed through, even
					though this rule normally blocks or asks. Use this sparingly — a
					too-broad exception will be rejected to keep the rule effective.
				</p>
			</div>

			<div className="flex items-center gap-2 flex-wrap text-xs">
				<Eyebrow>applies to</Eyebrow>
				{EXCEPTION_FIELD_LABELS.map(([val, lbl]) => (
					<Button
						key={val}
						type="button"
						size="sm"
						variant={exceptionField === val ? "secondary" : "ghost"}
						aria-pressed={exceptionField === val}
						onClick={() => onPickField(val)}
						title={`Match exceptions against the ${lbl}`}
					>
						{lbl}
					</Button>
				))}
			</div>

			<div className="flex items-center gap-2">
				<Input
					controlSize="sm"
					type="text"
					value={exceptionInput}
					onChange={(e) => onInput(e.target.value)}
					onKeyDown={(e) => {
						if (e.key === "Enter") onAdd();
					}}
					placeholder={`e.g. rm -rf ./build`}
					title={roleLimit(
						"rules_write",
						`Type a value — the rule will never fire when the ${fieldLabel(exceptionField)} contains this exact text`,
					)}
					disabled={locked}
					aria-label={`Exception value for ${fieldLabel(exceptionField)}`}
					className="flex-1 min-w-0 w-auto font-mono"
				/>
				<Button
					type="button"
					variant="primary"
					size="sm"
					onClick={onAdd}
					disabled={locked || !exceptionInput.trim()}
					title={roleLimit(
						"rules_write",
						"Add this exception — the rule will never fire when the value matches",
					)}
				>
					{saving ? "…" : "Add"}
				</Button>
			</div>

			<ExceptionList
				exceptions={exceptions}
				locked={locked}
				onRemove={onRemove}
			/>
		</div>
	);
}

export function DecisionField({
	value,
	current,
	locked,
	saving = false,
	blockForce = false,
	onChange,
	onSave,
}: {
	value: string;
	current: string;
	locked: boolean;
	saving?: boolean;
	blockForce?: boolean;
	onChange: (value: string) => void;
	onSave: () => void;
}) {
	const hintId = useId();
	return (
		<label
			className="flex flex-col gap-1"
			title="Change what happens when this rule matches a tool call"
		>
			<Eyebrow>Decision</Eyebrow>
			<div className="flex items-center gap-1.5">
				<Select
					controlSize="sm"
					aria-label="Customize decision"
					aria-describedby={blockForce ? hintId : undefined}
					value={value}
					onChange={(e) => onChange(e.target.value)}
					disabled={locked}
					className={`flex-1 w-auto uppercase tracking-wider ${
						DECISION_COLOR[value] ?? ""
					}`}
				>
					<DecisionOptions blockForce={blockForce} />
				</Select>
				<ForceHint id={hintId} show={blockForce} />
				<Button
					type="button"
					variant="secondary"
					size="sm"
					onClick={onSave}
					disabled={locked || saving || value === current}
					title={roleLimit(
						"rules_write",
						`Save decision change to "${value}" for this rule`,
					)}
				>
					{saving ? "saving…" : "save"}
				</Button>
			</div>
		</label>
	);
}

function SeverityField({
	value,
	locked,
	onChange,
	onSave,
}: {
	value: string;
	locked: boolean;
	onChange: (value: string) => void;
	onSave: () => void;
}) {
	return (
		<label
			className="flex flex-col gap-1"
			title="Set how serious a violation of this rule is — affects alert routing and SIEM export"
		>
			<Eyebrow>Severity</Eyebrow>
			<div className="flex items-center gap-1.5">
				<Select
					controlSize="sm"
					value={value}
					onChange={(e) => onChange(e.target.value)}
					disabled={locked}
					className="flex-1 w-auto uppercase tracking-wider"
				>
					<option value="">keep current</option>
					<option value="info">info — low noise</option>
					<option value="warning">warning — moderate</option>
					<option value="error">error — critical</option>
				</Select>
				<Button
					type="button"
					variant="secondary"
					size="sm"
					onClick={onSave}
					disabled={locked || value === ""}
					title={roleLimit(
						"rules_write",
						value === ""
							? "Pick a severity to change it"
							: `Save severity "${value}" for this rule`,
					)}
				>
					save
				</Button>
			</div>
		</label>
	);
}

function PriorityField({
	value,
	locked,
	onChange,
	onSave,
}: {
	value: string;
	locked: boolean;
	onChange: (value: string) => void;
	onSave: () => void;
}) {
	return (
		<label
			className="flex flex-col gap-1"
			title="Higher priority rules are evaluated first — 0 = lowest, 100 = highest"
		>
			<Eyebrow>Priority (0–100)</Eyebrow>
			<div className="flex items-center gap-1.5">
				<Input
					controlSize="sm"
					type="number"
					min={0}
					max={100}
					value={value}
					onChange={(e) => onChange(normalizePriority(e.target.value))}
					placeholder="keep current"
					disabled={locked}
					aria-label="Rule priority 0 to 100"
					className="flex-1 min-w-0 w-auto font-mono"
				/>
				<Button
					type="button"
					variant="secondary"
					size="sm"
					onClick={onSave}
					disabled={locked || value === ""}
					title={roleLimit(
						"rules_write",
						value === ""
							? "Enter a priority to change it"
							: `Save priority ${value} for this rule`,
					)}
				>
					save
				</Button>
			</div>
		</label>
	);
}

function MessageField({
	value,
	current,
	locked,
	onChange,
	onSave,
}: {
	value: string;
	current: string;
	locked: boolean;
	onChange: (value: string) => void;
	onSave: () => void;
}) {
	return (
		<label
			className="flex flex-col gap-1"
			title="The human-readable message shown when this rule fires — explain why the action was blocked or needs review"
		>
			<Eyebrow>Message</Eyebrow>
			<div className="flex items-center gap-1.5">
				<Input
					controlSize="sm"
					type="text"
					value={value}
					onChange={(e) => onChange(e.target.value)}
					disabled={locked}
					placeholder="Why is this rule here?"
					aria-label="Rule message shown when this rule fires"
					className="flex-1 min-w-0 w-auto font-mono"
				/>
				<Button
					type="button"
					variant="secondary"
					size="sm"
					onClick={onSave}
					disabled={locked || value === current}
					title={roleLimit("rules_write", "Save the updated message for this rule")}
				>
					save
				</Button>
			</div>
		</label>
	);
}

export function CustomizePanel({
	rule,
	onChanged,
}: {
	rule: RuleWithFile;
	onChanged: () => void;
}) {
	const [open, setOpen] = useState(false);
	const [armed, setArmed] = useState(false);
	return (
		<div className="mt-1.5">
			<Button
				type="button"
				variant="ghost"
				size="sm"
				onClick={() => {
					setArmed(true);
					setOpen((v) => !v);
				}}
				aria-expanded={open}
				title={open ? "Close the Customize panel for this rule" : "Open the Customize panel — tune decision, severity, priority, message, and add exceptions"}
			>
				{open ? "▲ close" : "customize ▼"}
			</Button>
			{armed && (
				<CustomizePanelBody
					rule={rule}
					onChanged={onChanged}
					open={open}
					onClose={() => setOpen(false)}
				/>
			)}
		</div>
	);
}

function CustomizePanelBody({
	rule,
	onChanged,
	open,
	onClose,
}: {
	rule: RuleWithFile;
	onChanged: () => void;
	open: boolean;
	onClose: () => void;
}) {
	const _draftKey = draftKey("/rules", rule.id);

	const [decision, setDecision] = useState(rule.decision);
	const [severity, setSeverity] = useState("");
	const [priority, setPriority] = useState("");
	const [message, setMessage] = useState(() => {
		const saved = loadDraft(_draftKey);
		return mergeDraft({ message: rule.message }, saved).message as string;
	});
	const [exceptionField, setExceptionField] = useState<ExceptionField>(() =>
		restoreExceptionField(_draftKey),
	);

	const [exceptions, setExceptions] = useState<string[] | null>(null);
	const [exceptionInput, setExceptionInput] = useState(() => {
		const saved = loadDraft(_draftKey);
		return mergeDraft({ exceptionInput: "" }, saved).exceptionInput as string;
	});

	const [saving, setSaving] = useState(false);
	const [decisionSaving, setDecisionSaving] = useState(false);
	const decisionBusy = useRef(false);
	const locked = useRoleDisabled("rules_write", saving);
	const saveDecision = async () => {
		if (decisionBusy.current) return;
		decisionBusy.current = true;
		setDecisionSaving(true);
		try {
			await saveDecisionDraft(env, decision, setDecision);
		} finally {
			decisionBusy.current = false;
			setDecisionSaving(false);
		}
	};
	const [toast, setToast] = useState<CustomizeToast | null>(null);

	useEffect(() => {
		if (!toast) return;
		return after(4000, () => setToast(null));
	}, [toast]);

	const env: CustomizeEnv = {
		rule,
		draftKey: _draftKey,
		setSaving,
		showToast: (msg, type) => setToast({ msg, type }),
		setExceptions,
		onChanged,
	};

	return (
				<div
					hidden={!open}
					className="mt-2 rounded-[var(--ss-radius-md)] border border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)] divide-y divide-[var(--ds-border-subtle)]"
				>
					<CustomizeHeader ruleId={rule.id} toast={toast} />

					<ExceptionsSection
						exceptionField={exceptionField}
						exceptionInput={exceptionInput}
						exceptions={exceptions}
						saving={saving}
						locked={locked}
						onPickField={(val) => {
							setExceptionField(val);
							persistRuleDraft(_draftKey, { exceptionField: val });
						}}
						onInput={(value) => {
							setExceptionInput(value);
							persistRuleDraft(_draftKey, { exceptionInput: value });
						}}
						onAdd={() =>
							void addRuleException(env, exceptionInput, exceptionField, () =>
								setExceptionInput(""),
							)
						}
						onRemove={(value) => void removeRuleException(env, value)}
					/>

					<div className="px-3 py-2.5">
						<Eyebrow className="mb-2">Adjust behavior</Eyebrow>
						<div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
							<DecisionField
								value={decision}
								current={rule.decision}
								locked={locked}
								saving={decisionSaving}
								blockForce={forceBlocked(rule)}
								onChange={setDecision}
								onSave={() => void saveDecision()}
							/>
							<SeverityField
								value={severity}
								locked={locked}
								onChange={setSeverity}
								onSave={() => void saveRuleField(env, "Severity", { severity })}
							/>
							<PriorityField
								value={priority}
								locked={locked}
								onChange={setPriority}
								onSave={() =>
									void saveRuleField(env, "Priority", {
										priority: Number(priority),
									})
								}
							/>
							<MessageField
								value={message}
								current={rule.message}
								locked={locked}
								onChange={(value) => {
									setMessage(value);
									persistRuleDraft(_draftKey, { message: value });
								}}
								onSave={() => void saveRuleField(env, "Message", { message })}
							/>
						</div>
					</div>

					<div className="px-3 py-2 flex items-center gap-3">
						<Eyebrow>danger zone</Eyebrow>
						<DeleteRuleButton
							saving={saving}
							onDelete={() => void deleteRuleCall(env, onClose)}
						/>
					</div>
				</div>
	);
}

function RuleAuditTrail({ ruleId }: { ruleId: string }) {
	const [data, setData] = useState<RuleAuditResponse | null>(null);
	const [loading, setLoading] = useState(true);

	useEffect(() => {
		let cancelled = false;
		setLoading(true);
		fetch(`/api/json/rule-audit?ruleId=${encodeURIComponent(ruleId)}&limit=25`)
			.then((r) => readJson<RuleAuditResponse>(r))
			.then((d) => {
				if (!cancelled) setData(d);
			})
			.catch(() => {
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [ruleId]);

	if (loading)
		return (
			<p className="mt-1.5 text-xs text-[var(--ds-text-secondary)]">
							loading audit…
			</p>
		);

	if (!data || data.rows.length === 0)
		return (
			<p className="mt-1.5 text-xs text-[var(--ds-text-secondary)]">
							no audit entries for this rule
			</p>
		);

	return (
		<div className="mt-2 border border-[var(--ds-border-subtle)] rounded-[var(--ss-radius-md)] overflow-hidden">
			<div className="bg-[var(--ds-bg-subtle)] px-2 py-1 flex items-center gap-2">
				<Eyebrow>
					audit log — last {data.rows.length} of {data.total}
				</Eyebrow>
			</div>
			<div className="divide-y divide-[var(--ds-border-subtle)] max-h-64 overflow-y-auto">
				{data.rows.map((row) => (
					<div
						key={row.id}
						className="px-2 py-1.5 flex items-center gap-3 text-[11px] font-mono"
					>
						<span
							className={`uppercase tracking-wider w-14 shrink-0 ${
								DECISION_COLOR[row.decision] ?? "text-[var(--ds-text-secondary)]"
							}`}
						>
							{row.decision}
						</span>
						<span className="text-[var(--ds-text-secondary)] w-20 shrink-0 truncate">
							{row.tool}
						</span>
						<span className="text-[var(--ds-text-primary)] flex-1 min-w-0 truncate">
							{row.input}
						</span>
						<span className="text-[var(--ds-text-secondary)] tabular-nums shrink-0">
							{row.duration_ns ? `${Math.round(row.duration_ns / 1e6)}ms` : "–"}
						</span>
						<span className="text-[var(--ds-text-muted)] tabular-nums shrink-0 w-16 text-right">
							{formatRelativeTime(row.timestamp)}
						</span>
					</div>
				))}
			</div>
		</div>
	);
}

function AiHintCard() {
	const [open, setOpen] = useState(false);
	return (
		<Card>
			<details
				open={open}
				onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}
			>
				<summary
					title="Expand to see curl recipes for every rule action — for AI agents and scripting"
					className="px-3 py-2 cursor-pointer list-none select-none flex items-center gap-2 hover:bg-[var(--ds-bg-subtle)]"
				>
					<Eyebrow className="text-[var(--ds-text-primary)]">
						ai-native config
					</Eyebrow>
					<span className="text-xs text-[var(--ds-text-secondary)]">
						curl recipes — every UI action is also a JSON endpoint
					</span>
					<svg
						className="ml-auto text-[var(--ds-text-secondary)]"
						width="10"
						height="10"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2"
					>
						<polyline points={open ? "6 15 12 9 18 15" : "6 9 12 15 18 9"} />
					</svg>
				</summary>
				<CardContent className="py-2">
					<p className="text-xs text-[var(--ds-text-secondary)] mb-2 leading-snug">
											Point an agent at <code>http://127.0.0.1:7901</code>. Every bulk
						action below is one POST — no UI scraping required.
					</p>
					<CodeBlock className="whitespace-pre break-normal">
						{`# list rules + stats
curl :7901/api/json/rules
curl :7901/api/json/rules-stats?window=7d
curl :7901/api/json/rules-performance

# per-rule audit trail
curl ':7901/api/json/rule-audit?ruleId=<id>&limit=25'

# bulk enable / disable / decision / delete
curl -X POST :7901/api/rules/bulk-set-enabled \\
  -H 'content-type: application/json' \\
  -d '{"enabled":false,"targets":[{"ruleId":"r1"},{"ruleId":"r2"}]}'

curl -X POST :7901/api/rules/bulk-update-decision \\
  -H 'content-type: application/json' \\
  -d '{"decision":"ask","targets":[{"ruleId":"r1"}]}'

# firewall master switches
curl -X POST :7901/api/rules/disable-all
curl -X POST :7901/api/rules/enable-all
curl -X POST :7901/api/rules/uninstall-all \\
  -H 'content-type: application/json' \\
  		-d '{"confirm":"UNINSTALL_ALL_RULES"}'`}
							</CodeBlock>
				</CardContent>
			</details>
		</Card>
	);
}

interface AnnoyanceGroup {
	ruleId: string;
	decision: string;
	hits: number;
	lastSeen: number;
	sample: TriggerRow;
}

function useQuickDecision(
	entry: { rule: Rule; file: string } | undefined,
	ruleId: string | null,
	onChanged: () => void,
) {
	return useDecisionChange(
		entry?.file ?? "",
		ruleId ?? "",
		entry?.rule.decision ?? "",
		onChanged,
	);
}

function RuleQuickActions({
	entry,
	ruleId,
	onJump,
	onChanged,
}: {
	entry: { rule: Rule; file: string } | undefined;
	ruleId: string | null;
	onJump: (id: string) => void;
	onChanged: () => void;
}) {
	const { pending, error, change } = useQuickDecision(entry, ruleId, onChanged);
	if (!entry || !ruleId) {
		return (
			<Eyebrow className="shrink-0 text-[var(--ds-text-muted)]">no rule</Eyebrow>
		);
	}
	return (
		<div className="flex items-center gap-1 shrink-0">
			<DecisionError message={error} />
			<Button
				type="button"
				variant="outline"
				size="sm"
				onClick={() => change("log")}
				disabled={pending !== null}
				title="Soften this rule to log-only — keeps the rule running but stops blocking/asking"
			>
				{pending === null ? "→ log" : "saving…"}
			</Button>
			<Button
				type="button"
				variant="outline"
				size="sm"
				onClick={async () => {
					if (entry.rule.enabled) {
						await toggleRule(ruleId, entry.file);
						onChanged();
					}
				}}
				disabled={!entry.rule.enabled}
				title={
					entry.rule.enabled
						? "Disable this rule entirely"
						: "Rule is already disabled"
				}
			>
				{entry.rule.enabled ? "disable" : "disabled"}
			</Button>
			<Button
				type="button"
				variant="secondary"
				size="sm"
				onClick={() => onJump(ruleId)}
				title="Scroll to this rule below — clears search and filter"
			>
				view
			</Button>
		</div>
	);
}

function BlockAskActivityCard({
	stats,
	ruleIndex,
	onJump,
	onChanged,
}: {
	stats: Record<string, RuleStat>;
	ruleIndex: Map<string, { rule: Rule; file: string }>;
	onJump: (id: string) => void;
	onChanged: () => void;
}) {
	const items = useMemo(() => {
		const out: Array<{
			ruleId: string;
			lastBlockAskSeen: number;
			entry: { rule: Rule; file: string } | undefined;
		}> = [];
		for (const [ruleId, s] of Object.entries(stats)) {
			const t = s.lastBlockAskSeen ?? 0;
			if (t <= 0) continue;
			out.push({
				ruleId,
				lastBlockAskSeen: t,
				entry: ruleIndex.get(ruleId),
			});
		}
		out.sort((a, b) => b.lastBlockAskSeen - a.lastBlockAskSeen);
		return out.slice(0, 5);
	}, [stats, ruleIndex]);

	if (items.length === 0) return null;

	return (
		<Card>
			<details open>
				<summary
					title="Expand to see the rules that most recently fired a block or ask decision"
					className="px-3 py-2 cursor-pointer list-none select-none flex items-center gap-3 hover:bg-[var(--ds-bg-subtle)]"
				>
					<Eyebrow>recent block/ask activity</Eyebrow>
					<span className="text-xs text-[var(--ds-text-secondary)]">
						{items.length} rule{items.length === 1 ? "" : "s"} — newest first
					</span>
				</summary>
				<CardContent className="py-2">
					<div className="divide-y divide-[var(--ds-border-subtle)]">
						{items.map((it) => {
							const decision = it.entry?.rule.decision ?? "—";
							const message = it.entry?.rule.message ?? "";
							return (
								<div
									key={it.ruleId}
									className="flex items-center gap-2 text-[11px] font-mono py-1.5"
								>
									<span
										className={`uppercase tracking-wider w-12 shrink-0 ${
											DECISION_COLOR[decision] ?? "text-[var(--ds-text-secondary)]"
										}`}
									>
										{decision}
									</span>
									<code className="text-[var(--ds-text-primary)] shrink-0 truncate w-48">
										{it.ruleId}
									</code>
									<span className="text-[var(--ds-text-secondary)] truncate flex-1 min-w-0 hidden md:inline">
										{message}
									</span>
									<span className="text-[var(--ds-text-secondary)] tabular-nums shrink-0 w-16 text-right">
										{formatRelativeTime(it.lastBlockAskSeen)}
									</span>
									<RuleQuickActions
										entry={it.entry}
										ruleId={it.ruleId}
										onJump={onJump}
										onChanged={onChanged}
									/>
								</div>
							);
						})}
					</div>
				</CardContent>
			</details>
		</Card>
	);
}

function collectAnnoyances(
	actionable: TriggerRow[],
	since: number,
): AnnoyanceGroup[] {
	const groups = new Map<string, AnnoyanceGroup>();
	for (const t of actionable) {
		if (t.timestamp < since) continue;
		if (!t.ruleId) continue;
		const cur = groups.get(t.ruleId);
		if (cur) {
			cur.hits++;
			if (t.timestamp > cur.lastSeen) {
				cur.lastSeen = t.timestamp;
				cur.sample = t;
			}
		} else {
			groups.set(t.ruleId, {
				ruleId: t.ruleId,
				decision: t.decision,
				hits: 1,
				lastSeen: t.timestamp,
				sample: t,
			});
		}
	}
	return [...groups.values()]
		.filter((g) => g.hits >= 3)
		.sort((a, b) => b.hits - a.hits)
		.slice(0, 5);
}

function RecentDecisionsSummary({
	last,
	annoyanceCount,
}: {
	last: TriggerRow | null;
	annoyanceCount: number;
}) {
	return (
		<summary
			title="Expand to see the last actionable decision and any rules firing ≥3 times in the past 24h"
			className="px-3 py-2 cursor-pointer list-none select-none flex items-center gap-3 hover:bg-[var(--ds-bg-subtle)] flex-wrap"
		>
			<Eyebrow>recent decisions</Eyebrow>
			{last && (
				<span className="text-[11px] font-mono text-[var(--ds-text-secondary)]">
					last:{" "}
					<span
						className={
							DECISION_COLOR[last.decision] ??
							"text-[var(--ds-text-secondary)]"
						}
					>
						{last.decision}
					</span>{" "}
					· {formatRelativeTime(last.timestamp)}
				</span>
			)}
			{annoyanceCount > 0 && (
				<span className="text-xs text-[var(--ds-decision-ask)] ml-auto">
					{annoyanceCount} rule{annoyanceCount === 1 ? "" : "s"} fired
					≥3× in 24h
				</span>
			)}
		</summary>
	);
}

function LastDecisionPanel({
	last,
	ruleIndex,
	onJump,
	onChanged,
}: {
	last: TriggerRow;
	ruleIndex: Map<string, { rule: Rule; file: string }>;
	onJump: (ruleId: string) => void;
	onChanged: () => void;
}) {
	return (
		<div className="space-y-1">
			<Eyebrow>last decision</Eyebrow>
			<div className="flex items-center gap-2 text-[11px] font-mono">
				<span
					className={`uppercase tracking-wider w-12 shrink-0 ${
						DECISION_COLOR[last.decision] ??
						"text-[var(--ds-text-secondary)]"
					}`}
				>
					{last.decision}
				</span>
				<span className="text-[var(--ds-text-secondary)] w-20 shrink-0 truncate">
					{last.tool}
				</span>
				<code className="text-[var(--ds-text-primary)] flex-1 min-w-0 truncate">
					{last.input || "—"}
				</code>
				<span className="text-[var(--ds-text-secondary)] tabular-nums shrink-0 w-16 text-right">
					{formatRelativeTime(last.timestamp)}
				</span>
				<RuleQuickActions
					entry={last.ruleId ? ruleIndex.get(last.ruleId) : undefined}
					ruleId={last.ruleId}
					onJump={onJump}
					onChanged={onChanged}
				/>
			</div>
			{last.ruleId && (
				<div className="text-xs text-[var(--ds-text-secondary)] pl-14">
					rule{" "}
					<code className="text-[var(--ds-text-secondary)]">{last.ruleId}</code>
				</div>
			)}
		</div>
	);
}

function AnnoyancePanel({
	annoyances,
	ruleIndex,
	onJump,
	onChanged,
}: {
	annoyances: AnnoyanceGroup[];
	ruleIndex: Map<string, { rule: Rule; file: string }>;
	onJump: (ruleId: string) => void;
	onChanged: () => void;
}) {
	return (
		<div className="space-y-1">
			<Eyebrow>
				top fired in 24h (≥3 hits) — soften or disable to reduce noise
			</Eyebrow>
			<div className="divide-y divide-[var(--ds-border-subtle)]">
				{annoyances.map((g) => {
					const entry = ruleIndex.get(g.ruleId);
					return (
						<div
							key={g.ruleId}
							className="flex items-center gap-2 text-[11px] font-mono py-1.5"
						>
							<span className="text-[var(--ds-decision-ask)] tabular-nums shrink-0 w-10">
								{g.hits}×
							</span>
							<span
								className={`uppercase tracking-wider w-12 shrink-0 ${
									DECISION_COLOR[g.decision] ??
									"text-[var(--ds-text-secondary)]"
								}`}
							>
								{g.decision}
							</span>
							<code className="text-[var(--ds-text-primary)] truncate flex-1 min-w-0">
								{g.ruleId}
							</code>
							<span className="text-[var(--ds-text-secondary)] truncate shrink-0 w-32 text-right hidden md:inline">
								{g.sample.tool}
							</span>
							<span className="text-[var(--ds-text-secondary)] tabular-nums shrink-0 w-16 text-right">
								{formatRelativeTime(g.lastSeen)}
							</span>
							<RuleQuickActions
								entry={entry}
								ruleId={g.ruleId}
								onJump={onJump}
								onChanged={onChanged}
							/>
						</div>
					);
				})}
			</div>
		</div>
	);
}

function RecentDecisionsStrip({
	triggers,
	ruleIndex,
	onJump,
	onChanged,
}: {
	triggers: TriggerRow[] | undefined;
	ruleIndex: Map<string, { rule: Rule; file: string }>;
	onJump: (ruleId: string) => void;
	onChanged: () => void;
}) {
	const now = Math.floor(Date.now() / 1000);
	const last24h = now - 24 * 3600;
	const last4h = now - 4 * 3600;

	const actionable = (triggers ?? []).filter(
		(t) => t.ruleId && ACTIONABLE_DECISIONS.has(t.decision),
	);
	const lastDecision = actionable[0] ?? null;
	const annoyances = collectAnnoyances(actionable, last24h);

	const shownLast =
		lastDecision && lastDecision.timestamp >= last4h ? lastDecision : null;

	if (!shownLast && annoyances.length === 0) {
		return (
			<Card>
				<CardContent className="py-2 flex items-center gap-3 text-[11px] font-mono flex-wrap">
					<Eyebrow>recent decisions</Eyebrow>
					<span className="text-[var(--ds-text-secondary)]">
						no blocks or asks in the last 4h — search below to find any rule by
						id, message, or what it last blocked
					</span>
				</CardContent>
			</Card>
		);
	}

	return (
		<Card>
			<details open>
				<RecentDecisionsSummary
					last={shownLast}
					annoyanceCount={annoyances.length}
				/>
				<CardContent className="py-2 space-y-3">
					{shownLast && (
						<LastDecisionPanel
							last={shownLast}
							ruleIndex={ruleIndex}
							onJump={onJump}
							onChanged={onChanged}
						/>
					)}
					{annoyances.length > 0 && (
						<AnnoyancePanel
							annoyances={annoyances}
							ruleIndex={ruleIndex}
							onJump={onJump}
							onChanged={onChanged}
						/>
					)}
				</CardContent>
			</details>
		</Card>
	);
}

function QuickFilterChips({
	chip,
	onChange,
	counts,
}: {
	chip: QuickChip;
	onChange: (c: QuickChip) => void;
	counts: Record<Exclude<QuickChip, "none">, number>;
}) {
	const chips: Array<{
		key: Exclude<QuickChip, "none">;
		label: string;
		hint: string;
	}> = [
		{
			key: "hot",
			label: "🔥 hot now",
			hint: "Rules that fired in the last hour",
			},
		{
			key: "blocked",
			label: "⛔ blocking",
			hint: "Rules set to block and currently enabled",
			},
		{
			key: "noisy",
			label: "📢 noisy",
			hint: "Fired ≥3 times in 24h — candidates to soften",
			},
		{
			key: "slow",
			label: "🐢 slow >50ms",
			hint: "Rules with avg eval time over 50ms",
			},
		{
			key: "never",
			label: "💤 never fired",
			hint: "Enabled rules that have never matched — possible dead code",
			},
		{
			key: "disabled",
			label: "⏸ disabled",
			hint: "Rules toggled off — not currently enforced",
			},
	];

	return (
		<div className="flex items-center gap-1.5 flex-wrap">
			<Eyebrow className="mr-1">quick filters</Eyebrow>
			{chips.map((c) => {
				const selected = chip === c.key;
				const count = counts[c.key];
				return (
					<Button
						key={c.key}
						type="button"
						size="sm"
						variant={selected ? "secondary" : "outline"}
						aria-pressed={selected}
						onClick={() => onChange(selected ? "none" : c.key)}
						title={c.hint}
					>
						{c.label}
						<span className="tabular-nums text-[var(--ds-text-secondary)]">
							{count}
						</span>
					</Button>
				);
			})}
			{chip !== "none" && (
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={() => onChange("none")}
					title="Clear the active quick filter — show all rules"
				>
					✕ clear
				</Button>
			)}
		</div>
	);
}

function SearchBar({
	value,
	onChange,
	matchCount,
	sortKey,
	onSortChange,
	inputRef,
}: {
	value: string;
	onChange: (v: string) => void;
	matchCount: number | null;
	sortKey: SortKey;
	onSortChange: (s: SortKey) => void;
	inputRef?: Ref<HTMLInputElement>;
}) {
	return (
		<div className="flex items-center gap-2 flex-wrap">
			<div className="relative flex-1 min-w-[260px]">
				<svg
					width="18"
					height="18"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
					className="absolute left-3 top-1/2 -translate-y-1/2 text-[var(--ds-text-muted)] pointer-events-none"
										aria-hidden="true"
				>
					<circle cx="11" cy="11" r="8" />
					<path d="m21 21-4.3-4.3" />
				</svg>
				<Input
					ref={inputRef}
					type="text"
					placeholder="Search rules — id, message, or paste a blocked command…"
					title="Searches rule id, message, AND recent audit-log inputs/tools — paste a blocked command to find its rule"
					aria-label="Search rules"
					value={value}
					onChange={(e) => onChange(e.target.value)}
					className="pl-10 pr-28 font-mono"
				/>
				{value && (
					<div className="absolute right-2 top-1/2 -translate-y-1/2 flex items-center gap-2">
						{matchCount !== null && (
							<span className="text-xs uppercase tracking-wider text-[var(--ds-text-secondary)] tabular-nums">
								{matchCount} match{matchCount === 1 ? "" : "es"}
							</span>
						)}
						<IconButton
							type="button"
							size="sm"
							onClick={() => onChange("")}
							title="Clear search"
							aria-label="Clear search"
						>
							✕
						</IconButton>
					</div>
				)}
			</div>
			<label className="flex items-center gap-1.5">
				<Eyebrow>sort</Eyebrow>
				<Select
					controlSize="sm"
					className="w-auto"
					value={sortKey}
					onChange={(e) => onSortChange(e.target.value as SortKey)}
				>
					<option value="default">default · by file</option>
					<option value="hits">most hits</option>
					<option value="slowest">slowest</option>
					<option value="recent">recently fired</option>
					<option value="alpha">alphabetical</option>
				</Select>
			</label>
		</div>
	);
}

function DecisionFilterCard({
	decisionFilter,
	onChange,
	totalRules,
	ruleCount,
	hits,
	window,
}: {
	decisionFilter: string;
	onChange: (value: string) => void;
	totalRules: number;
	ruleCount: Record<string, number>;
	hits: Record<string, number>;
	window: string;
}) {
	const totalHits = Object.values(hits).reduce((a, b) => a + b, 0);
	return (
		<Card>
			<CardContent className="px-3 py-2">
				<div className="flex items-center gap-3 flex-wrap">
					<div className="flex flex-col">
						<Eyebrow>filter by decision</Eyebrow>
						<span className="text-xs text-[var(--ds-text-secondary)] uppercase tracking-wider">
							rules · applied in {window}
						</span>
					</div>
					<SegmentedControl
						aria-label="Filter rules by decision"
						value={decisionFilter}
						onChange={onChange}
						items={[
							{
								value: "all",
								title: `Show all ${totalRules} rules — ${totalHits.toLocaleString()} applied in ${window}`,
								label: (
									<span className="inline-flex items-center gap-1 whitespace-nowrap">
										all
										<span className="text-[var(--ds-text-secondary)] tabular-nums">
											{totalRules}
										</span>
										{totalHits > 0 && (
											<span className="text-[var(--ds-text-secondary)] tabular-nums">
												· {totalHits.toLocaleString()}
											</span>
										)}
									</span>
								),
							},
							...DECISIONS.map((d) => {
								const rc = ruleCount[d] ?? 0;
								const hc = hits[d] ?? 0;
								return {
									value: d,
									disabled: rc === 0,
									title: `${rc} rule${rc === 1 ? "" : "s"} set to ${d} · ${hc.toLocaleString()} applied in ${window}`,
									label: (
										<span className="inline-flex items-center gap-1 whitespace-nowrap">
											<span className={`uppercase tracking-wider ${DECISION_COLOR[d] ?? ""}`}>
												{d}
											</span>
											<span className="text-[var(--ds-text-secondary)] tabular-nums normal-case">
												{rc}
											</span>
											{hc > 0 && (
												<span className="text-[var(--ds-text-secondary)] tabular-nums normal-case">
													· {hc.toLocaleString()}
												</span>
											)}
										</span>
									),
								};
							}),
						]}
					/>
				</div>
			</CardContent>
		</Card>
	);
}

const COVERAGE_STATUS: Record<
	CategoryCoverage["status"],
	{ label: string; hue: string }
> = {
	covered: { label: "covered", hue: "var(--ds-decision-allow)" },
	inactive: { label: "all off", hue: "var(--ds-decision-ask)" },
	gap: { label: "no rules", hue: "var(--ds-decision-block)" },
};

function CoverageCard({
	cov,
	active,
	onClick,
}: {
	cov: CategoryCoverage;
	active: boolean;
	onClick: () => void;
}) {
	const st = COVERAGE_STATUS[cov.status];
	return (
		<ListRowButton
			variant="item"
			selected={active}
			onClick={onClick}
			title={cov.meta.description}
			aria-pressed={active}
			className={`flex-col items-stretch gap-0 px-2 ${active ? "border-[var(--ds-accent-mark)]" : ""}`}
		>
			<div className="flex items-center gap-1.5">
				<span aria-hidden>{cov.meta.icon}</span>
				<span className="text-xs text-[var(--ds-text-primary)] font-medium truncate flex-1">
					{cov.meta.title}
				</span>
			</div>
			<div className="flex items-center justify-between mt-1 gap-1">
				<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
									{cov.total} rule{cov.total !== 1 ? "s" : ""}
					{cov.enabledShell > 0 && (
						<span className="text-[var(--ds-text-muted)]">
													{" · "}
							{cov.enabledShell} shell
						</span>
					)}
				</span>
				<span
					className="text-xs uppercase tracking-wider font-mono"
										style={toneTextStyle(st.hue)}
				>
					{st.label}
				</span>
			</div>
			{cov.meta.attack && (
				<div className="text-xs font-mono text-[var(--ds-text-muted)] mt-0.5 truncate">
					{cov.meta.attack.id} {cov.meta.attack.name}
				</div>
			)}
		</ListRowButton>
	);
}

function CoverageMatrix({
	coverage,
	activeCategory,
	onPick,
}: {
	coverage: CoverageReport;
	activeCategory: string;
	onPick: (categoryId: string) => void;
}) {
	const pct =
		coverage.total > 0
			? Math.round((coverage.covered / coverage.total) * 100)
			: 0;
	const cards = coverage.categories.filter(
		(c) => c.meta.security || c.total > 0,
	);
	const shellRules = coverage.categories.reduce(
		(s, c) => s + c.enabledShell,
		0,
	);
	return (
		<Card>
			<CardContent className="px-3 py-2.5 space-y-3">
				<div className="flex items-baseline justify-between gap-3 flex-wrap">
					<div>
						<Eyebrow role="heading" aria-level={2}>tool-use coverage</Eyebrow>
						<p className="text-xs text-[var(--ds-text-secondary)] mt-0.5">
							rules categorized like Sigma detections · mapped to MITRE
							ATT&amp;CK tactics
						</p>
					</div>
					<div className="flex items-baseline gap-2">
						<span className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
							{coverage.covered}
							<span className="text-[var(--ds-text-muted)]">
															/{coverage.total}
							</span>
						</span>
						<span className="text-xs uppercase tracking-wider text-[var(--ds-text-secondary)]">
													aspects governed
						</span>
					</div>
				</div>
				<div className="h-1.5 rounded-full bg-[var(--ds-bg-subtle)] overflow-hidden">
					<div
						className="h-full rounded-full transition-all"
						style={{
							width: `${pct}%`,
							background:
								pct >= 80
									? "var(--ds-decision-allow)"
									: pct >= 50
										? "var(--ds-decision-ask)"
										: "var(--ds-decision-block)",
						}}
					/>
				</div>
				<p className="text-xs text-[var(--ds-text-secondary)]">
									{shellRules} active rule{shellRules !== 1 ? "s" : ""} govern shell /
					command execution
					{coverage.uncategorized > 0 && (
						<>
							{" · "}
							<span className="text-[var(--ds-decision-ask)]">
															{coverage.uncategorized} uncategorized
							</span>
						</>
					)}
				</p>
				<div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-1.5">
					{cards.map((c) => (
						<CoverageCard
							key={c.id}
							cov={c}
							active={activeCategory === c.id}
							onClick={() => onPick(c.id)}
						/>
					))}
				</div>
			</CardContent>
		</Card>
	);
}

function CategoryBadge({
	category,
	inferred,
	onPick,
}: {
	category: string;
	inferred?: boolean | undefined;
	onPick: (categoryId: string) => void;
}) {
	const m = getCategoryMeta(category);
	return (
		<button
			type="button"
			onClick={() => onPick(category)}
			title={`${m.title}${inferred ? " (inferred — add an explicit CATEGORY directive)" : ""} — ${m.description}`}
			className="text-xs font-mono uppercase tracking-wider px-1 py-px rounded-sm border border-[var(--ds-border-subtle)] text-[var(--ds-text-secondary)] cursor-pointer shrink-0 inline-flex items-center gap-0.5"
		>
			<span aria-hidden>{m.icon}</span>
			<span>{m.title}</span>
			{inferred && <span className="opacity-50">~</span>}
		</button>
	);
}

type ShortcutKeyEvent = Pick<
	KeyboardEvent,
	| "key"
	| "ctrlKey"
	| "metaKey"
	| "altKey"
	| "defaultPrevented"
	| "isComposing"
	| "repeat"
>;

const OPEN_MODAL_SELECTOR = '[aria-modal="true"], dialog[open]';

const NON_TEXT_INPUT_TYPES = new Set([
	"checkbox",
	"radio",
	"button",
	"submit",
	"reset",
	"range",
	"color",
	"file",
	"image",
]);

function isPlainSlash(e: ShortcutKeyEvent): boolean {
	if (e.key !== "/") return false;
	if (e.repeat) return false;
	if (e.ctrlKey || e.metaKey || e.altKey) return false;
	return !e.defaultPrevented && !e.isComposing;
}

function isTextTarget(target: EventTarget | null): boolean {
	const el = target as HTMLElement | null;
	if (!el) return false;
	const tag = el.tagName;
	if (tag === "INPUT") {
		const type = (el as Partial<HTMLInputElement>).type ?? "";
		return !NON_TEXT_INPUT_TYPES.has(type.toLowerCase());
	}
	return tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
}

function hasOpenModal(doc: Pick<Document, "querySelector"> | undefined): boolean {
	return !!doc?.querySelector(OPEN_MODAL_SELECTOR);
}

export function isRuleSearchShortcut(
	e: ShortcutKeyEvent,
	target: EventTarget | null,
	doc: Pick<Document, "querySelector"> | undefined = typeof document ===
	"undefined"
		? undefined
		: document,
): boolean {
	return isPlainSlash(e) && !hasOpenModal(doc) && !isTextTarget(target);
}

function focusRuleSearch(
	section: HTMLElement | null,
	toolbar: HTMLElement | null,
	input: HTMLInputElement | null,
): boolean {
	if (!input) return false;
	input.focus({ preventScroll: true });
	if (section && toolbar) {
		const stuck =
			toolbar.getBoundingClientRect().top - section.getBoundingClientRect().top >= 1;
		if (!stuck) section.scrollIntoView({ block: "start" });
	}
	return true;
}

interface LiveRef<T> {
	current: T | null;
}

export function isHeldSlashRepeat(e: ShortcutKeyEvent, held: boolean): boolean {
	return held && e.key === "/" && e.repeat;
}

export function slashHeldAfterKeyUp(held: boolean, key: string): boolean {
	return key === "/" ? false : held;
}

function useRuleSearchShortcut(
	section: LiveRef<HTMLElement>,
	toolbar: LiveRef<HTMLElement>,
	input: LiveRef<HTMLInputElement>,
): void {
	useEffect(() => {
		let slashHeld = false;
		function onKey(e: KeyboardEvent) {
			if (isHeldSlashRepeat(e, slashHeld)) {
				e.preventDefault();
				return;
			}
			if (!isRuleSearchShortcut(e, e.target)) return;
			if (focusRuleSearch(section.current, toolbar.current, input.current)) {
				e.preventDefault();
				slashHeld = true;
			}
		}
		function onKeyUp(e: KeyboardEvent) {
			slashHeld = slashHeldAfterKeyUp(slashHeld, e.key);
		}
		function onBlur() {
			slashHeld = false;
		}
		document.addEventListener("keydown", onKey);
		document.addEventListener("keyup", onKeyUp);
		window.addEventListener("blur", onBlur);
		return () => {
			document.removeEventListener("keydown", onKey);
			document.removeEventListener("keyup", onKeyUp);
			window.removeEventListener("blur", onBlur);
		};
	}, [section, toolbar, input]);
}

function RuleSearchToolbar({
	toolbarRef,
	inputRef,
	search,
	onSearch,
	matchCount,
	sortKey,
	onSortChange,
	selected,
	onClear,
	onApply,
}: {
	toolbarRef: Ref<HTMLDivElement>;
	inputRef: Ref<HTMLInputElement>;
	search: string;
	onSearch: (v: string) => void;
	matchCount: number | null;
	sortKey: SortKey;
	onSortChange: (s: SortKey) => void;
	selected: ComponentProps<typeof BulkActionBar>["selected"];
	onClear: () => void;
	onApply: ComponentProps<typeof BulkActionBar>["onApply"];
}) {
	return (
		<div
			ref={toolbarRef}
			className="sticky -top-6 z-20 space-y-2.5 border-b border-[var(--ds-border-subtle)] bg-[var(--ds-bg-canvas)] py-3"
		>
			<SearchBar
				value={search}
				onChange={onSearch}
				matchCount={matchCount}
				sortKey={sortKey}
				onSortChange={onSortChange}
				inputRef={inputRef}
			/>
			<BulkActionBar selected={selected} onClear={onClear} onApply={onApply} />
		</div>
	);
}

type StateFilter = "all" | "enabled" | "disabled" | "hit" | "never";
type GroupBy = "file" | "category";

const STATE_FILTER_TITLES: Record<StateFilter, string> = {
	all: "Show all rules regardless of state",
	enabled: "Show only enabled rules",
	disabled: "Show only disabled rules",
	hit: "Show only rules that have fired at least once",
	never: "Show only enabled rules that have never fired",
};

const GROUP_BY_TITLES: Record<GroupBy, string> = {
	file: "Group rules by .rules file",
	category:
		"Group rules by tool-use category (mapped to MITRE ATT&CK tactics)",
};

function CategoryFilterChip({
	category,
	onClear,
}: {
	category: string;
	onClear: () => void;
}) {
	const meta = getCategoryMeta(category);
	return (
		<div className="flex items-center gap-2 flex-wrap">
			<Eyebrow>category</Eyebrow>
			<span
				className="text-xs font-mono px-1.5 py-0.5 rounded-[var(--ss-radius-xs)] border border-[var(--ds-border-subtle)] text-[var(--ds-text-secondary)]"
			>
				{meta.icon} {meta.title}
			</span>
			<Button
				type="button"
				variant="ghost"
				size="sm"
				onClick={onClear}
				title="Clear category filter — show rules from all categories"
			>
				clear ✕
			</Button>
		</div>
	);
}

function RuleFilterRow({
	quickChip,
	onQuickChip,
	chipCounts,
	filter,
	onFilter,
	groupBy,
	onGroupBy,
	categoryFilter,
	onClearCategory,
}: {
	quickChip: QuickChip;
	onQuickChip: (c: QuickChip) => void;
	chipCounts: Record<Exclude<QuickChip, "none">, number>;
	filter: StateFilter;
	onFilter: (f: StateFilter) => void;
	groupBy: GroupBy;
	onGroupBy: (g: GroupBy) => void;
	categoryFilter: string;
	onClearCategory: () => void;
}) {
	return (
		<div className="flex items-center gap-x-4 gap-y-2 flex-wrap">
			<QuickFilterChips
				chip={quickChip}
				onChange={onQuickChip}
				counts={chipCounts}
			/>
			<div className="flex items-center gap-2 flex-wrap">
				<Eyebrow>state</Eyebrow>
				<Tabs
					aria-label="Rule state filter"
					items={(Object.keys(STATE_FILTER_TITLES) as StateFilter[]).map(
						(f) => ({ value: f, label: f, title: STATE_FILTER_TITLES[f] }),
					)}
					value={filter}
					onChange={onFilter}
				/>
				<Eyebrow className="ml-1">group</Eyebrow>
				<Tabs
					aria-label="Group rules by"
					items={(Object.keys(GROUP_BY_TITLES) as GroupBy[]).map((g) => ({
						value: g,
						label: `by ${g}`,
						title: GROUP_BY_TITLES[g],
					}))}
					value={groupBy}
					onChange={onGroupBy}
				/>
			</div>
			{categoryFilter && (
				<CategoryFilterChip
					category={categoryFilter}
					onClear={onClearCategory}
				/>
			)}
		</div>
	);
}

const SPARK_BUCKETS = 20;
const SPARK_WINDOW_MS = 60 * 60 * 1000;
const NO_SPARK: readonly number[] = Object.freeze(
	new Array<number>(SPARK_BUCKETS).fill(0),
);

export function bucketTriggersByRule(
	triggers: TriggerRow[] | undefined,
): Map<string, number[]> {
	const byRule = new Map<string, number[]>();
	if (!triggers) return byRule;
	const nowMs = Date.now();
	const start = nowMs - SPARK_WINDOW_MS;
	const span = SPARK_WINDOW_MS / SPARK_BUCKETS;
	for (const t of triggers) {
		if (!t.ruleId) continue;
		const ts = t.timestamp * 1000;
		if (ts < start || ts > nowMs) continue;
		let buckets = byRule.get(t.ruleId);
		if (!buckets) {
			buckets = new Array<number>(SPARK_BUCKETS).fill(0);
			byRule.set(t.ruleId, buckets);
		}
		const idx = Math.min(SPARK_BUCKETS - 1, Math.floor((ts - start) / span));
		buckets[idx] = (buckets[idx] ?? 0) + 1;
	}
	return byRule;
}

function sumSparks(
	rules: readonly RuleWithFile[],
	byRule: ReadonlyMap<string, number[]>,
): number[] | null {
	let sum: number[] | null = null;
	for (const r of rules) {
		const buckets = byRule.get(r.id);
		if (!buckets) continue;
		sum ??= new Array<number>(SPARK_BUCKETS).fill(0);
		for (let i = 0; i < SPARK_BUCKETS; i++) {
			sum[i] = (sum[i] ?? 0) + (buckets[i] ?? 0);
		}
	}
	return sum;
}

function sameTags(a: string[] | undefined, b: string[] | undefined): boolean {
	if (a === b) return true;
	if (!a || !b || a.length !== b.length) return false;
	return a.every((t, i) => t === b[i]);
}

function sameRule(prev: RuleWithFile, r: Rule, file: string): boolean {
	return (
		prev.file === file &&
		prev.id === r.id &&
		prev.decision === r.decision &&
		prev.message === r.message &&
		prev.enabled === r.enabled &&
		prev.ambient === r.ambient &&
		prev.target === r.target &&
		prev.category === r.category &&
		prev.categoryInferred === r.categoryInferred &&
		sameTags(prev.tags, r.tags)
	);
}

export function shareRules(
	prev: ReadonlyMap<string, RuleWithFile>,
	data: RulesData | null,
): { rules: RuleWithFile[]; next: Map<string, RuleWithFile> } {
	const rules: RuleWithFile[] = [];
	const next = new Map<string, RuleWithFile>();
	if (!data) return { rules, next };
	for (const rs of data.rulesets) {
		for (const r of rs.rules) {
			const key = `${rs.file}\u0000${r.id}`;
			const old = prev.get(key);
			const rule = old && sameRule(old, r, rs.file) ? old : { ...r, file: rs.file };
			next.set(key, rule);
			rules.push(rule);
		}
	}
	return { rules, next };
}

function useStableCallback<A extends unknown[], R>(
	fn: (...args: A) => R,
): (...args: A) => R {
	const ref = useRef(fn);
	ref.current = fn;
	return useCallback((...args: A) => ref.current(...args), []);
}

export interface RuleRowProps {
	rule: RuleWithFile;
	isHighlighted: boolean;
	isSelected: boolean;
	isAuditOpen: boolean;
	isAdvanced: boolean;
	groupBy: "file" | "category";
	hits: number;
	avgMs: number;
	lastSeen: string;
	spark: readonly number[] | null;
	rowRef: RefObject<HTMLDivElement | null> | null;
	onToggleSelect: (id: string) => void;
	onToggleAudit: (id: string) => void;
	onPickCategory: (id: string) => void;
	onChanged: () => void;
}

function sameSpark(
	a: readonly number[] | null,
	b: readonly number[] | null,
): boolean {
	if (a === b) return true;
	if (!a || !b || a.length !== b.length) return false;
	return a.every((n, i) => n === b[i]);
}

export function sameRowProps(a: RuleRowProps, b: RuleRowProps): boolean {
	for (const k of Object.keys(a) as Array<keyof RuleRowProps>) {
		if (k === "spark") {
			if (!sameSpark(a.spark, b.spark)) return false;
		} else if (!Object.is(a[k], b[k])) {
			return false;
		}
	}
	return true;
}

function rowClass(isHighlighted: boolean, isSelected: boolean): string {
	if (isHighlighted) {
		return "bg-[color-mix(in_srgb,var(--ds-decision-ask)_10%,transparent)] border-l-2 border-l-[var(--ds-decision-ask)] -mx-3 px-3 -my-px";
	}
	return isSelected ? "bg-[var(--ds-bg-subtle)]" : "";
}

function RuleDecisionControl({
	rule,
	onChanged,
}: {
	rule: RuleWithFile;
	onChanged: () => void;
}) {
	const { pending, error, shown, change } = useDecisionChange(
		rule.file,
		rule.id,
		rule.decision,
		onChanged,
	);
	const hintId = useId();
	if (rule.ambient) {
		return (
			<Badge
				variant="blue"
				title="Ambient knowledge rule — carries always-on project context surfaced to the agent at session start. It never gates a tool call, so it has no decision."
			>
				ambient
			</Badge>
		);
	}
	const blockForce = forceBlocked(rule);
	return (
		<>
			<Select
				controlSize="sm"
				aria-label={`Decision for rule ${rule.id}`}
				aria-describedby={blockForce ? hintId : undefined}
				aria-disabled={pending !== null}
				value={shown}
				onChange={(e) => {
					if (pending === null) change(e.target.value);
				}}
				className={`w-auto uppercase tracking-wider ${
					pending !== null ? "opacity-60 " : ""
				}${DECISION_COLOR[shown] ?? ""}`}
			>
				<DecisionOptions blockForce={blockForce} />
			</Select>
			<ForceHint id={hintId} show={blockForce} />
			{pending !== null && <SavingHint />}
			<DecisionError message={error} />
		</>
	);
}

function RuleTagBadges({ tags }: { tags: readonly string[] | undefined }) {
	if (!tags || tags.length === 0) return null;
	return (
		<>
			{tags.slice(0, 5).map((t) => (
				<Badge key={t} variant="gray" className="shrink-0">
					{t}
				</Badge>
			))}
		</>
	);
}

function RowHitStats({
	hits,
	avgMs,
	lastSeen,
}: {
	hits: number;
	avgMs: number;
	lastSeen: string;
}) {
	if (hits === 0) {
		return (
			<span className="text-xs text-[var(--ds-text-secondary)] uppercase tracking-wider">
				· never fired
			</span>
		);
	}
	if (!(hits > 0)) return null;
	return (
		<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
			·{" "}
			<span className="text-[var(--ds-text-primary)]">{hits}</span>{" "}
			hit{hits !== 1 ? "s" : ""}
			{avgMs > 0 && (
				<>
					{" · "}
					<span
						className={
							avgMs > 50
								? "text-[var(--ds-decision-ask)]"
								: "text-[var(--ds-text-primary)]"
						}
					>
						{avgMs.toFixed(1)}ms
					</span>{" "}
					avg
				</>
			)}
			{" · "}
			{lastSeen}
		</span>
	);
}

function AuditToggleButton({
	isAuditOpen,
	onToggle,
}: {
	isAuditOpen: boolean;
	onToggle: () => void;
}) {
	return (
		<Button
			type="button"
			variant="ghost"
			size="sm"
			className="ml-auto"
			onClick={onToggle}
			aria-expanded={isAuditOpen}
			title={isAuditOpen ? "Hide audit trail for this rule" : "Show the last 25 audit-log entries for this rule"}
		>
			{isAuditOpen ? "hide audit" : "audit"}
		</Button>
	);
}

function RuleRowView({
	rule,
	isHighlighted,
	isSelected,
	isAuditOpen,
	isAdvanced,
	groupBy,
	hits,
	avgMs,
	lastSeen,
	spark,
	rowRef,
	onToggleSelect,
	onToggleAudit,
	onPickCategory,
	onChanged,
}: RuleRowProps) {
	return (
		<div ref={rowRef} className={`py-2.5 ${rowClass(isHighlighted, isSelected)}`}>
			<div className="flex items-start justify-between gap-4">
				<div className="flex items-start gap-2 min-w-0 flex-1">
					<Checkbox
						checked={isSelected}
						onChange={() => onToggleSelect(rule.id)}
						className="mt-1"
						aria-label={`Select rule ${rule.id}`}
					/>
					<div className="min-w-0 flex-1">
						<div className="flex items-center gap-2 mb-1 flex-wrap">
							<RuleDecisionControl rule={rule} onChanged={onChanged} />
							<RulePopover ruleId={rule.id}>
								<code className="text-xs font-mono text-[var(--ds-text-primary)] break-all">
									{rule.id}
								</code>
							</RulePopover>
							{groupBy === "file" && rule.category && (
								<CategoryBadge
									category={rule.category}
									inferred={rule.categoryInferred}
									onPick={onPickCategory}
								/>
							)}
							{isAdvanced && <RuleTagBadges tags={rule.tags} />}
							{spark && (
								<Sparkline
									data={spark as number[]}
									width={50}
									height={14}
									color={DECISION_HEX[rule.decision] ?? DS_DECISION_COLOR.log}
								/>
							)}
							<RowHitStats hits={hits} avgMs={avgMs} lastSeen={lastSeen} />
							{isAdvanced && (
								<AuditToggleButton
									isAuditOpen={isAuditOpen}
									onToggle={() => onToggleAudit(rule.id)}
								/>
							)}
						</div>
						<p className="text-xs text-[var(--ds-text-secondary)] truncate">
							{rule.message}
						</p>
						{isAdvanced && isAuditOpen && <RuleAuditTrail ruleId={rule.id} />}
						{!rule.ambient && (
							<CustomizePanel rule={rule} onChanged={onChanged} />
						)}
					</div>
				</div>
				<RuleToggle
					rule={rule}
					file={rule.file}
					onToggle={async () => {
						await toggleRule(rule.id, rule.file);
						onChanged();
					}}
				/>
			</div>
		</div>
	);
}

export const RuleRow = memo(RuleRowView, sameRowProps);

export const FIRST_GROUPS = 8;
export const GROUP_STEP = 32;

export const CARDS_AFTER_PAINTS = 2;

export const CARDS_BLOCK_TOP_MIN = 940;

export function AfterPaints({
	paints,
	paused = isRouteSwitching,
	immediate = false,
	children,
}: {
	paints: number;
	paused?: () => boolean;
	immediate?: boolean;
	children: ReactNode;
}) {
	const painted = useProgressiveCount(paints, { first: 0, step: 1, paused });
	const [tall] = useState(() => window.innerHeight > CARDS_BLOCK_TOP_MIN);
	if (painted >= paints || tall || immediate) return <>{children}</>;
	return <div aria-hidden="true" data-rules-cards-pending className="min-h-[50vh]" />;
}

type RuleGroupListProps = RuleListContext & {
	groups: DisplayGroup[];
	forceOpen: boolean;
};

function hasRule(g: DisplayGroup, id: string): boolean {
	return id !== "" && g.rules.some((r) => r.id === id);
}

function nextToggled(
	prev: Record<string, boolean>,
	key: string,
	now: boolean,
	byProp: boolean,
): Record<string, boolean> {
	const cur = prev[key];
	if (now === byProp) {
		if (cur === undefined) return prev;
		const { [key]: _gone, ...rest } = prev;
		return rest;
	}
	return cur === now ? prev : { ...prev, [key]: now };
}

function mountCounts(
	groups: readonly DisplayGroup[],
	isOpen: (g: DisplayGroup) => boolean,
	budget: number,
): number[] {
	let left = budget;
	return groups.map((g) => {
		const mount = isOpen(g) ? Math.min(g.rules.length, left) : 0;
		left -= mount;
		return mount;
	});
}

function rowStatProps(
	id: string,
	stats: Record<string, RuleStat>,
	ruleSpark: ReadonlyMap<string, number[]>,
) {
	const stat = stats[id];
	const hits = stat ? stat.hits : 0;
	return {
		hits,
		avgMs: stat?.avgDurationMs ?? 0,
		lastSeen: hits > 0 && stat ? formatRelativeTime(stat.lastSeen) : "",
		spark: hits > 0 ? (ruleSpark.get(id) ?? NO_SPARK) : null,
	};
}

function GroupIcon({ group }: { group: DisplayGroup }) {
	if (group.kind === "category") {
		return (
			<span aria-hidden className="shrink-0 text-xs">
				{group.icon}
			</span>
		);
	}
	return (
		<svg
			className="text-[var(--ds-text-secondary)] shrink-0"
			aria-hidden="true"
			width="12"
			height="12"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2"
		>
			<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
			<polyline points="14 2 14 8 20 8" />
		</svg>
	);
}

function GroupSummary({
	group,
	active,
	allSelected,
	someSelected,
	spark,
	onToggleGroup,
}: {
	group: DisplayGroup;
	active: number;
	allSelected: boolean;
	someSelected: boolean;
	spark: number[] | null | undefined;
	onToggleGroup: (rules: RuleWithFile[]) => void;
}) {
	const total = group.rules.length;
	return (
		<summary
			title={`${group.label} — ${active}/${total} active rule${total !== 1 ? "s" : ""}`}
			className="flex items-center gap-2 px-3 py-2 cursor-pointer list-none select-none hover:bg-[var(--ds-bg-subtle)] border-b border-[var(--ds-border-subtle)]"
		>
			<Checkbox
				checked={allSelected}
				ref={(el) => {
					if (el) el.indeterminate = someSelected;
				}}
				onChange={() => onToggleGroup(group.rules)}
				onClick={(e) => e.stopPropagation()}
				aria-label={`Select all rules in ${group.label}`}
			/>
			<GroupIcon group={group} />
			<code className="text-xs text-[var(--ds-text-primary)] font-mono">
				{group.label}
			</code>
			{group.sublabel && (
				<span className="text-xs uppercase tracking-wider text-[var(--ds-text-secondary)] shrink-0">
					{group.sublabel}
				</span>
			)}
			{spark && (
				<Sparkline
					data={spark}
					width={60}
					height={16}
					color="var(--ds-color-primary)"
				/>
			)}
			<span className="ml-auto font-mono text-xs text-[var(--ds-text-secondary)] tabular-nums">
				{active}
				<span className="text-[var(--ds-text-muted)]">/{total}</span>
			</span>
		</summary>
	);
}

type GroupRowsProps = Pick<
	RuleGroupListProps,
	| "highlightId"
	| "highlightRef"
	| "selected"
	| "expandedAudit"
	| "stats"
	| "ruleSpark"
	| "groupBy"
	| "isAdvanced"
	| "onToggleSelect"
	| "onToggleAudit"
	| "onPickCategory"
	| "onChanged"
> & { group: DisplayGroup; mounted: RuleWithFile[] };

function GroupRows(props: GroupRowsProps) {
	const { group, mounted, highlightId, highlightRef, selected, expandedAudit } = props;
	return (
		<div className="divide-y divide-[var(--ds-border-subtle)]">
			{mounted.map((rule) => {
				const isHighlighted = rule.id === highlightId;
				return (
					<RuleRow
						key={rule.id}
						rule={rule}
						isHighlighted={isHighlighted}
						isSelected={selected.has(rule.id)}
						isAuditOpen={expandedAudit.has(rule.id)}
						isAdvanced={props.isAdvanced}
						groupBy={props.groupBy}
						{...rowStatProps(rule.id, props.stats, props.ruleSpark)}
						rowRef={isHighlighted ? highlightRef : null}
						onToggleSelect={props.onToggleSelect}
						onToggleAudit={props.onToggleAudit}
						onPickCategory={props.onPickCategory}
						onChanged={props.onChanged}
					/>
				);
			})}
			{mounted.length < group.rules.length && (
				<p
					data-rules-more=""
					className="py-2.5 text-xs text-[var(--ds-text-secondary)]"
				>
					showing {mounted.length} of {group.rules.length} rules…
				</p>
			)}
		</div>
	);
}

function GroupBody(props: GroupRowsProps) {
	const { group, isAdvanced } = props;
	return (
		<CardContent className="py-0">
			{group.rules.length === 0 ? (
				<p className="text-xs text-[var(--ds-text-secondary)] py-3">
					no rules in this {group.kind}
				</p>
			) : (
				<GroupRows {...props} />
			)}
			{isAdvanced && group.content && (
				<details className="mt-3 pb-3">
					<summary
						title="Expand to view the raw .rules source for this file"
						className="text-xs font-bold uppercase tracking-[0.12em] text-[var(--ds-text-secondary)] cursor-pointer hover:text-[var(--ds-text-primary)] select-none"
					>
						raw source
					</summary>
					<CodeBlock className="mt-2">{group.content}</CodeBlock>
				</details>
			)}
		</CardContent>
	);
}

type RuleGroupProps = Omit<RuleGroupListProps, "groups"> & {
	group: DisplayGroup;
	isOpen: boolean;
	mount: number;
	onToggleOpen: (key: string, now: boolean, byProp: boolean) => void;
};

function RuleGroup(props: RuleGroupProps) {
	const { group, isOpen, mount, highlightId, forceOpen, selected, onToggleOpen } = props;
	const byProp = hasRule(group, highlightId) || forceOpen;
	const allSelected =
		group.rules.length > 0 && group.rules.every((r) => selected.has(r.id));
	const someSelected = !allSelected && group.rules.some((r) => selected.has(r.id));
	const mounted = isOpen
		? group.rules.filter((r, i) => i < mount || r.id === highlightId)
		: [];
	return (
		<SpotlightCard className="!border-0 !bg-transparent !p-0">
			<Card>
				<details
					open={byProp}
					onToggle={(e) => {
						if (e.target !== e.currentTarget) return;
						onToggleOpen(group.key, e.currentTarget.open, byProp);
					}}
				>
					<GroupSummary
						group={group}
						active={group.rules.filter((r) => r.enabled).length}
						allSelected={allSelected}
						someSelected={someSelected}
						spark={sumSparks(group.rules, props.ruleSpark)}
						onToggleGroup={props.onToggleGroup}
					/>
					{isOpen && <GroupBody {...props} mounted={mounted} />}
				</details>
			</Card>
		</SpotlightCard>
	);
}

export function RuleGroupList(props: RuleGroupListProps) {
	const { groups, highlightId, forceOpen } = props;
	const [toggled, setToggled] = useState<Record<string, boolean>>({});
	const openOf = (g: DisplayGroup): boolean =>
		toggled[g.key] ?? (forceOpen || hasRule(g, highlightId));
	const onToggleOpen = useCallback(
		(key: string, now: boolean, byProp: boolean) =>
			setToggled((prev) => nextToggled(prev, key, now, byProp)),
		[],
	);
	const groupCount = useProgressiveCount(groups.length, {
		first: FIRST_GROUPS,
		step: GROUP_STEP,
		paused: isRouteSwitching,
	});
	const shownGroups = groups.filter(
		(g, i) => i < groupCount || hasRule(g, highlightId),
	);
	const openRules = shownGroups.reduce(
		(sum, g) => sum + (openOf(g) ? g.rules.length : 0),
		0,
	);
	const budget = useProgressiveCount(openRules, { paused: isRouteSwitching });
	const mounts = mountCounts(shownGroups, openOf, budget);
	return (
		<div className="space-y-3">
			{shownGroups.map((group, i) => (
				<RuleGroup
					key={group.key}
					{...props}
					group={group}
					isOpen={openOf(group)}
					mount={mounts[i] ?? 0}
					onToggleOpen={onToggleOpen}
				/>
			))}
		</div>
	);
}

type QuickChipCounts = Record<Exclude<QuickChip, "none">, number>;

interface DecisionAggregates {
	ruleCount: Record<string, number>;
	hits: Record<string, number>;
}

interface RuleFilters {
	search: string;
	filter: StateFilter;
	decisionFilter: string;
	categoryFilter: string;
	quickChip: QuickChip;
	sortKey: SortKey;
	groupBy: GroupBy;
	stats: Record<string, RuleStat>;
	recentHotIds: Set<string>;
	noisyIds: Set<string>;
	triggersData: RecentTriggersResponse | null;
}

function buildRuleIndex(data: RulesData | null) {
	const idx = new Map<string, { rule: Rule; file: string }>();
	if (!data) return idx;
	for (const rs of data.rulesets) {
		for (const r of rs.rules) idx.set(r.id, { rule: r, file: rs.file });
	}
	return idx;
}

function buildCoverage(data: RulesData | null): CoverageReport {
	const all: Array<{
		id: string;
		target: string;
		decision: string;
		category?: string | undefined;
		enabled: boolean;
	}> = [];
	if (data) {
		for (const rs of data.rulesets) {
			for (const r of rs.rules) {
				all.push({
					id: r.id,
					target: r.target ?? "any",
					decision: r.decision,
					category: r.category,
					enabled: r.enabled,
				});
			}
		}
	}
	return computeCoverage(all);
}

function hotRuleIds(triggersData: RecentTriggersResponse | null): Set<string> {
	const ids = new Set<string>();
	if (!triggersData) return ids;
	const cutoff = Math.floor(Date.now() / 1000) - 3600;
	for (const r of triggersData.rows) {
		if (r.ruleId && r.timestamp >= cutoff) ids.add(r.ruleId);
	}
	return ids;
}

function noisyRuleIds(triggersData: RecentTriggersResponse | null): Set<string> {
	const ids = new Set<string>();
	if (!triggersData) return ids;
	const cutoff = Math.floor(Date.now() / 1000) - 24 * 3600;
	const counts = new Map<string, number>();
	for (const r of triggersData.rows) {
		if (!r.ruleId || r.timestamp < cutoff) continue;
		if (!ACTIONABLE_DECISIONS.has(r.decision)) continue;
		counts.set(r.ruleId, (counts.get(r.ruleId) ?? 0) + 1);
	}
	for (const [id, c] of counts) if (c >= 3) ids.add(id);
	return ids;
}

function symptomMatches(
	q: string,
	triggersData: RecentTriggersResponse | null,
): Set<string> {
	const ids = new Set<string>();
	if (!q || !triggersData) return ids;
	for (const row of triggersData.rows) {
		if (!row.ruleId) continue;
		const inp = (row.input ?? "").toLowerCase();
		const tool = (row.tool ?? "").toLowerCase();
		if (inp.includes(q) || tool.includes(q)) ids.add(row.ruleId);
	}
	return ids;
}

function passesStateFilter(rule: Rule, filter: StateFilter, hits: number): boolean {
	if (filter === "enabled") return rule.enabled;
	if (filter === "disabled") return !rule.enabled;
	if (filter === "hit") return hits !== 0;
	if (filter === "never") return !(hits > 0);
	return true;
}

const QUICK_CHIP_TESTS: Record<
	Exclude<QuickChip, "none">,
	(rule: Rule, stat: RuleStat | undefined, f: RuleFilters) => boolean
> = {
	hot: (rule, _stat, f) => f.recentHotIds.has(rule.id),
	noisy: (rule, _stat, f) => f.noisyIds.has(rule.id),
	blocked: (rule) => rule.decision === "block" && rule.enabled,
	slow: (_rule, stat) => !!(stat && stat.avgDurationMs > 50),
	never: (rule, stat) => rule.enabled && (!stat || stat.hits === 0),
	disabled: (rule) => !rule.enabled,
};

function ruleMatchesFilters(rule: Rule, f: RuleFilters): boolean {
	const stat = f.stats[rule.id];
	if (!passesStateFilter(rule, f.filter, stat?.hits ?? 0)) return false;
	if (f.decisionFilter !== "all" && rule.decision !== f.decisionFilter) {
		return false;
	}
	if (
		f.categoryFilter &&
		(rule.category ?? "uncategorized") !== f.categoryFilter
	) {
		return false;
	}
	return quickChipPasses(rule, stat, f);
}

function quickChipPasses(
	rule: Rule,
	stat: RuleStat | undefined,
	f: RuleFilters,
): boolean {
	if (f.quickChip === "none" || !Object.hasOwn(QUICK_CHIP_TESTS, f.quickChip)) {
		return true;
	}
	return QUICK_CHIP_TESTS[f.quickChip](rule, stat, f);
}

function matchesSearch(rule: Rule, q: string, symptoms: Set<string>): boolean {
	if (!q) return true;
	return (
		rule.id.toLowerCase().includes(q) ||
		rule.message.toLowerCase().includes(q) ||
		symptoms.has(rule.id)
	);
}

function isAnyFilterActive(q: string, f: RuleFilters): boolean {
	return (
		!!q ||
		f.filter !== "all" ||
		f.decisionFilter !== "all" ||
		f.quickChip !== "none" ||
		f.categoryFilter !== ""
	);
}

type Stats = Record<string, RuleStat>;

const SORT_COMPARE: Record<
	Exclude<SortKey, "default">,
	(a: RuleWithFile, b: RuleWithFile, stats: Stats) => number
> = {
	hits: (a, b, stats) => (stats[b.id]?.hits ?? 0) - (stats[a.id]?.hits ?? 0),
	slowest: (a, b, stats) =>
		(stats[b.id]?.avgDurationMs ?? 0) - (stats[a.id]?.avgDurationMs ?? 0),
	recent: (a, b, stats) =>
		(stats[b.id]?.lastSeen ?? 0) - (stats[a.id]?.lastSeen ?? 0),
	alpha: (a, b) => a.id.localeCompare(b.id),
};

function sortRules(
	rules: RuleWithFile[],
	sortKey: SortKey,
	stats: Stats,
): RuleWithFile[] {
	if (sortKey === "default" || !Object.hasOwn(SORT_COMPARE, sortKey)) {
		return rules;
	}
	const compare = SORT_COMPARE[sortKey];
	return [...rules].sort((a, b) => compare(a, b, stats));
}

function aggregateDecisions(data: RulesData, stats: Stats): DecisionAggregates {
	const ruleCount: Record<string, number> = {};
	const hits: Record<string, number> = {};
	for (const rs of data.rulesets) {
		for (const r of rs.rules) {
			ruleCount[r.decision] = (ruleCount[r.decision] ?? 0) + 1;
			const h = stats[r.id]?.hits ?? 0;
			if (h > 0) hits[r.decision] = (hits[r.decision] ?? 0) + h;
		}
	}
	return { ruleCount, hits };
}

function bumpChipCounts(
	counts: QuickChipCounts,
	r: Rule,
	s: RuleStat | undefined,
	isHot: boolean,
): void {
	if (isHot) counts.hot++;
	if (r.decision === "block" && r.enabled) counts.blocked++;
	if (s && s.avgDurationMs > 50) counts.slow++;
	if (r.enabled && (!s || s.hits === 0)) counts.never++;
	if (!r.enabled) counts.disabled++;
}

function countChips(
	data: RulesData,
	stats: Stats,
	recentHotIds: Set<string>,
	noisyCount: number,
): QuickChipCounts {
	const counts: QuickChipCounts = {
		hot: 0,
		blocked: 0,
		noisy: noisyCount,
		slow: 0,
		never: 0,
		disabled: 0,
	};
	for (const rs of data.rulesets) {
		for (const r of rs.rules) {
			bumpChipCounts(counts, r, stats[r.id], recentHotIds.has(r.id));
		}
	}
	return counts;
}

function bucketRules(
	rules: RuleWithFile[],
	keyOf: (r: RuleWithFile) => string,
): Map<string, RuleWithFile[]> {
	const out = new Map<string, RuleWithFile[]>();
	for (const r of rules) {
		const key = keyOf(r);
		const arr = out.get(key);
		if (arr) arr.push(r);
		else out.set(key, [r]);
	}
	return out;
}

type SortFn = (rules: RuleWithFile[]) => RuleWithFile[];

function groupByCategory(visibleRules: RuleWithFile[], sort: SortFn): DisplayGroup[] {
	const byCat = bucketRules(visibleRules, (r) => r.category ?? "uncategorized");
	return RULE_CATEGORIES.filter((c) => byCat.has(c.id)).map((c) => ({
		key: c.id,
		kind: "category" as const,
		label: c.title,
		icon: c.icon,
		accent: c.color,
		sublabel: c.attack
			? `${c.attack.id} · ${c.attack.name}`
			: `D3FEND · ${c.d3fend}`,
		rules: sort(byCat.get(c.id) ?? []),
	}));
}

function groupByFile(
	visibleRules: RuleWithFile[],
	data: RulesData,
	sort: SortFn,
	anyFilterActive: boolean,
): DisplayGroup[] {
	const byFile = bucketRules(visibleRules, (r) => r.file);
	return data.rulesets
		.map((rs) => ({
			key: rs.file,
			kind: "file" as const,
			label: rs.file,
			content: rs.content,
			rules: sort(byFile.get(rs.file) ?? []),
		}))
		.filter((g) => g.rules.length > 0 || !anyFilterActive);
}

interface RulesListModel {
	displayGroups: DisplayGroup[];
	decisionAggregates: DecisionAggregates;
	chipCounts: QuickChipCounts;
	anyFilterActive: boolean;
	visibleIds: Set<string>;
	matchCount: number | null;
	totalRules: number;
	activeRules: number;
}

function buildRulesListModel(
	data: RulesData,
	allRules: RuleWithFile[],
	f: RuleFilters,
): RulesListModel {
	const q = f.search.toLowerCase();
	const symptoms = symptomMatches(q, f.triggersData);
	const visibleRules = allRules.filter(
		(r) => matchesSearch(r, q, symptoms) && ruleMatchesFilters(r, f),
	);
	const anyFilterActive = isAnyFilterActive(q, f);
	const sort: SortFn = (rules) => sortRules(rules, f.sortKey, f.stats);

	const displayGroups =
		f.groupBy === "category"
			? groupByCategory(visibleRules, sort)
			: groupByFile(visibleRules, data, sort, anyFilterActive);

	const visibleIds = new Set<string>();
	for (const g of displayGroups) for (const r of g.rules) visibleIds.add(r.id);

	return {
		displayGroups,
		decisionAggregates: aggregateDecisions(data, f.stats),
		chipCounts: countChips(data, f.stats, f.recentHotIds, f.noisyIds.size),
		anyFilterActive,
		visibleIds,
		matchCount: anyFilterActive ? visibleIds.size : null,
		totalRules: allRules.length,
		activeRules: allRules.filter((x) => x.enabled).length,
	};
}

function selectedTargetsOf(
	selected: Set<string>,
	ruleIndex: Map<string, { rule: Rule; file: string }>,
): Array<{ ruleId: string; file: string }> {
	const targets: Array<{ ruleId: string; file: string }> = [];
	for (const id of selected) {
		const entry = ruleIndex.get(id);
		if (entry) targets.push({ ruleId: id, file: entry.file });
	}
	return targets;
}

function toggleInSet(prev: Set<string>, id: string): Set<string> {
	const next = new Set(prev);
	if (next.has(id)) next.delete(id);
	else next.add(id);
	return next;
}

function toggleGroupInSet(
	prev: Set<string>,
	groupRules: RuleWithFile[],
): Set<string> {
	const next = new Set(prev);
	const allSelected =
		groupRules.length > 0 && groupRules.every((r) => next.has(r.id));
	if (allSelected) for (const r of groupRules) next.delete(r.id);
	else for (const r of groupRules) next.add(r.id);
	return next;
}

function addAllToSet(prev: Set<string>, ids: Set<string>): Set<string> {
	const next = new Set(prev);
	for (const id of ids) next.add(id);
	return next;
}

type BulkAction = "enable" | "disable" | "delete" | "decision";

async function runBulkAction(
	targets: Array<{ ruleId: string; file: string }>,
	action: BulkAction,
	decision: string | undefined,
	clearSelection: () => void,
): Promise<string | null> {
	if (action === "enable") await bulkSetEnabled(targets, true);
	else if (action === "disable") await bulkSetEnabled(targets, false);
	else if (action === "delete") {
		await bulkDelete(targets);
		clearSelection();
	} else if (action === "decision" && decision) {
		return bulkUpdateDecision(targets, decision);
	}
	return null;
}

function useRulesLiveData() {
	const sseTick = useLiveRefetch(SSE_EVENTS);

	const [livePoll, setLivePoll] = useState(true);
	const [pollTick, setPollTick] = useState(0);

	useEffect(() => {
		if (!livePoll) return;
		const id = setInterval(() => {
			setPollTick((t) => t + 1);
		}, POLL_INTERVAL_MS);
		return () => clearInterval(id);
	}, [livePoll]);

	const { data, error, refetch } = useFetch<RulesData>(
		"/api/json/rules",
		[sseTick, pollTick],
	);
	const [statsWindow, setStatsWindow] = useState<string>("7d");

	const { data: statsNow, refetch: refetchStats } =
		useFetch<RulesStatsResponse>(
			`/api/json/rules-stats?window=${statsWindow}`,
			[sseTick, statsWindow, pollTick],
		);
	const { data: perfNow, refetch: refetchPerf } = useFetch<RulesPerformance>(
		"/api/json/rules-performance",
		[sseTick, pollTick],
	);
	const { data: triggersNow, refetch: refetchTriggers } =
		useFetch<RecentTriggersResponse>(
			"/api/json/rule-triggers/recent?limit=500",
			[sseTick, pollTick],
		);
	const statsData = useDeferredValue(statsNow);
	const perfData = useDeferredValue(perfNow);
	const triggersData = useDeferredValue(triggersNow);

	const refetchAll = useCallback(() => {
		refetch();
		refetchStats();
		refetchPerf();
		refetchTriggers();
		setPollTick((t) => t + 1);
	}, [refetch, refetchStats, refetchPerf, refetchTriggers]);

	return {
		sseTick,
		pollTick,
		livePoll,
		setLivePoll,
		statsWindow,
		setStatsWindow,
		data,
		error,
		statsData,
		perfData,
		triggersData,
		refetchAll,
	};
}

function useRuleFilters() {
	const [search, setSearch] = useState("");
	const [filter, setFilter] = useState<StateFilter>("all");
	const [decisionFilter, setDecisionFilter] = useState<string>("all");
	const [quickChip, setQuickChip] = useState<QuickChip>("none");
	const [sortKey, setSortKey] = useState<SortKey>("default");
	const [groupBy, setGroupBy] = useState<GroupBy>("file");
	const [categoryFilter, setCategoryFilter] = useState<string>("");

	function clearForJump() {
		setSearch("");
		setFilter("all");
		setDecisionFilter("all");
		setQuickChip("none");
		setCategoryFilter("");
	}

	return {
		search,
		setSearch,
		filter,
		setFilter,
		decisionFilter,
		setDecisionFilter,
		quickChip,
		setQuickChip,
		sortKey,
		setSortKey,
		groupBy,
		setGroupBy,
		categoryFilter,
		setCategoryFilter,
		clearForJump,
	};
}

function useSharedRules(
	data: RulesData | null,
	triggersData: RecentTriggersResponse | null,
) {
	const ruleCache = useRef<Map<string, RuleWithFile>>(new Map());
	const allRules = useMemo(() => {
		const { rules, next } = shareRules(ruleCache.current, data);
		ruleCache.current = next;
		return rules;
	}, [data]);
	const ruleSpark = useMemo(
		() => bucketTriggersByRule(triggersData?.rows),
		[triggersData],
	);
	return { allRules, ruleSpark };
}

function useRowSelection() {
	const [selected, setSelected] = useState<Set<string>>(new Set());
	const [expandedAudit, setExpandedAudit] = useState<Set<string>>(new Set());
	const toggleSelect = useCallback(
		(id: string) => setSelected((p) => toggleInSet(p, id)),
		[],
	);
	const toggleAudit = useCallback(
		(id: string) => setExpandedAudit((p) => toggleInSet(p, id)),
		[],
	);
	const toggleGroup = useCallback(
		(rules: RuleWithFile[]) => setSelected((p) => toggleGroupInSet(p, rules)),
		[],
	);
	return {
		selected,
		setSelected,
		expandedAudit,
		toggleSelect,
		toggleAudit,
		toggleGroup,
	};
}

type RulesLive = ReturnType<typeof useRulesLiveData>;
type RuleFilterBag = ReturnType<typeof useRuleFilters>;
type RuleIndex = Map<string, { rule: Rule; file: string }>;

export function RulesPage() {
	const isAdvanced = true;

	const live = useRulesLiveData();
	const { data, error, statsData, triggersData, sseTick, pollTick, refetchAll } =
		live;
	const filters = useRuleFilters();

	const {
		selected,
		setSelected,
		expandedAudit,
		toggleSelect,
		toggleAudit,
		toggleGroup,
	} = useRowSelection();
	const [highlightId, setHighlightId] = useState<string>(
		() => new URLSearchParams(window.location.search).get("highlight") ?? "",
	);
	const highlightRef = useRef<HTMLDivElement | null>(null);
	const sectionRef = useRef<HTMLElement | null>(null);
	const toolbarRef = useRef<HTMLDivElement | null>(null);
	const searchRef = useRef<HTMLInputElement | null>(null);

	useRuleSearchShortcut(sectionRef, toolbarRef, searchRef);

	useEffect(() => {
		if (highlightRef.current) {
			highlightRef.current.scrollIntoView({
				behavior: "smooth",
				block: "center",
			});
		}
	}, []);

	const stats = statsData?.stats ?? {};
	const ruleIndex = useMemo(() => buildRuleIndex(data), [data]);
	const coverage = useMemo<CoverageReport>(() => buildCoverage(data), [data]);
	const recentHotIds = useMemo(() => hotRuleIds(triggersData), [triggersData]);
	const noisyIds = useMemo(() => noisyRuleIds(triggersData), [triggersData]);
	const { allRules, ruleSpark } = useSharedRules(data, triggersData);
	const pickCategory = useStableCallback((categoryId: string) => {
		if (filters.categoryFilter === categoryId) {
			filters.setCategoryFilter("");
			return;
		}
		filters.setCategoryFilter(categoryId);
		filters.setGroupBy("category");
		setHighlightId("");
	});

	function jumpToRule(ruleId: string) {
		filters.clearForJump();
		setHighlightId(ruleId);
		const url = new URL(window.location.href);
		url.searchParams.set("highlight", ruleId);
		window.history.replaceState(null, "", url.toString());
	}

	if (!data) {
		return (
			<p
				role="status"
				aria-busy={error ? undefined : "true"}
				className="text-xs uppercase tracking-wider text-[var(--ds-text-secondary)]"
			>
				loading rules…
			</p>
		);
	}

	if (data.rulesets.length === 0) {
		return (
			<RulesEmptyState
				data={data}
				coverage={coverage}
				onChanged={refetchAll}
				refreshTick={sseTick + pollTick}
			/>
		);
	}

	const list = buildRulesListModel(data, allRules, {
		...filters,
		stats,
		recentHotIds,
		noisyIds,
		triggersData,
	});
	const selectedTargets = selectedTargetsOf(selected, ruleIndex);

	async function applyBulk(
		action: BulkAction,
		decision?: string,
	): Promise<string | null> {
		if (selectedTargets.length === 0) return null;
		const message = await runBulkAction(selectedTargets, action, decision, () =>
			setSelected(new Set()),
		);
		refetchAll();
		return message;
	}

	return (
		<div className="space-y-4">
			<RulesHeader
				activeRules={list.activeRules}
				totalRules={list.totalRules}
				fileCount={data.files.length}
				sectionRef={sectionRef}
				toolbarRef={toolbarRef}
				searchRef={searchRef}
			/>
			<InvalidRulesFromData data={data} />
			<RulesOverview
				list={list}
				live={live}
				filters={filters}
				coverage={coverage}
				onPickCategory={pickCategory}
			/>
			<AfterPaints paints={CARDS_AFTER_PAINTS} immediate={highlightId !== ""}>
				<RulesActivityCards
					live={live}
					stats={stats}
					ruleIndex={ruleIndex}
					isAdvanced={isAdvanced}
					onJump={jumpToRule}
				/>
				<RuleListSection
					sectionRef={sectionRef}
					toolbarRef={toolbarRef}
					searchRef={searchRef}
					filters={filters}
					list={list}
					selectedTargets={selectedTargets}
					selectedCount={selected.size}
					onClearSelection={() => setSelected(new Set())}
					onSelectAllVisible={() =>
						setSelected((prev) => addAllToSet(prev, list.visibleIds))
					}
					onApplyBulk={applyBulk}
					rows={{
						highlightId,
						highlightRef,
						selected,
						expandedAudit,
						stats,
						ruleSpark,
						isAdvanced,
						groupBy: filters.groupBy,
						onToggleSelect: toggleSelect,
						onToggleGroup: toggleGroup,
						onToggleAudit: toggleAudit,
						onPickCategory: pickCategory,
						onChanged: refetchAll,
					}}
				/>
			</AfterPaints>
		</div>
	);
}

function RulesHeader({
	activeRules,
	totalRules,
	fileCount,
	sectionRef,
	toolbarRef,
	searchRef,
}: {
	activeRules: number;
	totalRules: number;
	fileCount: number;
	sectionRef: LiveRef<HTMLElement>;
	toolbarRef: LiveRef<HTMLElement>;
	searchRef: LiveRef<HTMLInputElement>;
}) {
	return (
		<div className="flex items-center gap-4 flex-wrap">
			<div className="min-w-0">
				<SectionHeader level={1} title="Rules" />
				<div className="flex items-baseline gap-3 mt-1">
					<span className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
						<CountUp to={activeRules} duration={0.6} />
						<span className="text-[var(--ds-text-muted)]">
							/<CountUp to={totalRules} duration={0.6} />
						</span>
						<span className="text-[var(--ds-text-secondary)] ml-1.5 text-xs uppercase tracking-wider">
							active
						</span>
					</span>
					<span className="text-[var(--ds-text-muted)]">·</span>
					<span className="font-mono text-xs text-[var(--ds-text-secondary)] uppercase tracking-wider">
						{fileCount} file{fileCount !== 1 ? "s" : ""}
					</span>
				</div>
			</div>
			<Button
				type="button"
				variant="outline"
				size="sm"
				className="ml-auto"
				aria-keyshortcuts="/"
				title="Jump to the rule search (press /)"
				onClick={() =>
					focusRuleSearch(sectionRef.current, toolbarRef.current, searchRef.current)
				}
			>
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
					aria-hidden="true"
				>
					<circle cx="11" cy="11" r="8" />
					<path d="m21 21-4.3-4.3" />
				</svg>
				Search rules
				<kbd
					aria-hidden="true"
					className="rounded-[var(--ss-radius-xs)] border border-[var(--ds-border-strong)] px-1.5 font-mono text-xs text-[var(--ds-text-secondary)]"
				>
					/
				</kbd>
			</Button>
		</div>
	);
}

function RulesOverview({
	list,
	live,
	filters,
	coverage,
	onPickCategory,
}: {
	list: RulesListModel;
	live: RulesLive;
	filters: RuleFilterBag;
	coverage: CoverageReport;
	onPickCategory: (categoryId: string) => void;
}) {
	const { sseTick, pollTick, refetchAll, triggersData, perfData } = live;
	return (
		<>
			<div data-tutorial="rules-firewall">
				<FirewallCard
					totalRules={list.totalRules}
					activeRules={list.activeRules}
					onChanged={refetchAll}
				/>
			</div>
			<RuleWriteEnforcementCard />

			<div data-tutorial="rules-coverage">
				<CoverageMatrix
					coverage={coverage}
					activeCategory={filters.categoryFilter}
					onPick={onPickCategory}
				/>
			</div>

			<div data-tutorial="rules-recommend">
				<RecommendedRules
					coverage={coverage}
					onChanged={refetchAll}
					onPickCategory={onPickCategory}
					refreshTick={sseTick + pollTick}
				/>
			</div>

			<div data-tutorial="rules-stats">
				<HeroStatsBar
					perf={perfData}
					triggers={triggersData}
					decisionAggregates={list.decisionAggregates}
					livePoll={live.livePoll}
					onTogglePoll={() => live.setLivePoll((v) => !v)}
					statsWindow={live.statsWindow}
					onWindowChange={live.setStatsWindow}
				/>
			</div>

			<DecisionFilterCard
				decisionFilter={filters.decisionFilter}
				onChange={filters.setDecisionFilter}
				totalRules={list.totalRules}
				ruleCount={list.decisionAggregates.ruleCount}
				hits={list.decisionAggregates.hits}
				window={live.statsWindow}
			/>
		</>
	);
}

function RulesActivityCards({
	live,
	stats,
	ruleIndex,
	isAdvanced,
	onJump,
}: {
	live: RulesLive;
	stats: Stats;
	ruleIndex: RuleIndex;
	isAdvanced: boolean;
	onJump: (ruleId: string) => void;
}) {
	const { refetchAll, triggersData, perfData } = live;
	return (
		<>
			{isAdvanced && (
				<div data-tutorial="rules-top">
					<TopRulesChart
						stats={stats}
						ruleIndex={ruleIndex}
						triggers={triggersData?.rows}
						statsWindow={live.statsWindow}
						onJump={onJump}
					/>
				</div>
			)}

			<div data-tutorial="rules-activity">
				<BlockAskActivityCard
					stats={stats}
					ruleIndex={ruleIndex}
					onJump={onJump}
					onChanged={refetchAll}
				/>
			</div>

			<div data-tutorial="rules-recent">
				<RecentDecisionsStrip
					triggers={triggersData?.rows}
					ruleIndex={ruleIndex}
					onJump={onJump}
					onChanged={refetchAll}
				/>
			</div>

			{isAdvanced && (
				<>
					<PerformanceCard perf={perfData} />
					<AiHintCard />
				</>
			)}
		</>
	);
}

interface RuleListContext {
	highlightId: string;
	highlightRef: React.RefObject<HTMLDivElement | null>;
	selected: Set<string>;
	expandedAudit: Set<string>;
	stats: Stats;
	ruleSpark: ReadonlyMap<string, number[]>;
	isAdvanced: boolean;
	groupBy: GroupBy;
	onToggleSelect: (id: string) => void;
	onToggleGroup: (rules: RuleWithFile[]) => void;
	onToggleAudit: (id: string) => void;
	onPickCategory: (categoryId: string) => void;
	onChanged: () => void;
}

function SelectionRow({
	visibleCount,
	selectedCount,
	onSelectAll,
	onClear,
}: {
	visibleCount: number;
	selectedCount: number;
	onSelectAll: () => void;
	onClear: () => void;
}) {
	return (
		<div className="flex items-center gap-3 text-xs">
			<Button
				type="button"
				variant="ghost"
				size="sm"
				onClick={onSelectAll}
				title={`Add all ${visibleCount} visible rules to the selection`}
			>
				select {visibleCount} visible
			</Button>
			{selectedCount > 0 && (
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={onClear}
					title={`Deselect all ${selectedCount} selected rule${selectedCount !== 1 ? "s" : ""}`}
				>
					clear selection
				</Button>
			)}
		</div>
	);
}

function RuleListSection({
	sectionRef,
	toolbarRef,
	searchRef,
	filters,
	list,
	selectedTargets,
	selectedCount,
	onClearSelection,
	onSelectAllVisible,
	onApplyBulk,
	rows,
}: {
	sectionRef: Ref<HTMLElement>;
	toolbarRef: Ref<HTMLDivElement>;
	searchRef: Ref<HTMLInputElement>;
	filters: RuleFilterBag;
	list: RulesListModel;
	selectedTargets: ComponentProps<typeof BulkActionBar>["selected"];
	selectedCount: number;
	onClearSelection: () => void;
	onSelectAllVisible: () => void;
	onApplyBulk: ComponentProps<typeof BulkActionBar>["onApply"];
	rows: RuleListContext;
}) {
	const { visibleIds, displayGroups, anyFilterActive } = list;
	const { setCategoryFilter } = filters;
	const forceOpen = anyFilterActive || filters.sortKey !== "default";
	return (
		<section
			ref={sectionRef}
			aria-label="Rule list"
			className="space-y-4"
		>
			<RuleSearchToolbar
				toolbarRef={toolbarRef}
				inputRef={searchRef}
				search={filters.search}
				onSearch={filters.setSearch}
				matchCount={list.matchCount}
				sortKey={filters.sortKey}
				onSortChange={filters.setSortKey}
				selected={selectedTargets}
				onClear={onClearSelection}
				onApply={onApplyBulk}
			/>

			<RuleFilterRow
				quickChip={filters.quickChip}
				onQuickChip={filters.setQuickChip}
				chipCounts={list.chipCounts}
				filter={filters.filter}
				onFilter={filters.setFilter}
				groupBy={filters.groupBy}
				onGroupBy={filters.setGroupBy}
				categoryFilter={filters.categoryFilter}
				onClearCategory={() => setCategoryFilter("")}
			/>

			{visibleIds.size > 0 && (
				<SelectionRow
					visibleCount={visibleIds.size}
					selectedCount={selectedCount}
					onSelectAll={onSelectAllVisible}
					onClear={onClearSelection}
				/>
			)}

			{displayGroups.length === 0 && (
				<EmptyState title="No rules match the current filter" />
			)}

			<RuleGroupList groups={displayGroups} forceOpen={forceOpen} {...rows} />
		</section>
	);
}

export function RuleHitStats({ stat }: { stat: RuleStat | undefined }) {
	if (stat && stat.hits > 0) return <RuleHitLine stat={stat} />;
	if (!stat || stat.hits === 0) {
		return (
			<span className="text-xs text-[var(--ds-text-secondary)] uppercase tracking-wider">
				· never fired
			</span>
		);
	}
	return null;
}

function RuleHitLine({ stat }: { stat: RuleStat }) {
	return (
		<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
			·{" "}
			<span className="text-[var(--ds-text-primary)]">{stat.hits}</span>{" "}
			hit{stat.hits !== 1 ? "s" : ""}
			{stat.avgDurationMs > 0 && (
				<>
					{" · "}
					<span
						className={
							stat.avgDurationMs > 50
								? "text-[var(--ds-decision-ask)]"
								: "text-[var(--ds-text-primary)]"
						}
					>
						{stat.avgDurationMs.toFixed(1)}ms
					</span>{" "}
					avg
				</>
			)}
			{" · "}
			{formatRelativeTime(stat.lastSeen)}
		</span>
	);
}
