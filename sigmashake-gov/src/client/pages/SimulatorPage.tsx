import { useEffect, useMemo, useState } from "react";
import type {
	OsKind,
	ScenarioCategory,
	SimulatorScenario,
} from "../data/simulatorScenarios";
import {
	SCENARIO_CATEGORIES,
	SIMULATOR_SCENARIOS,
} from "../data/simulatorScenarios";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonBody } from "../lib/utils";
import { ElectricBorder, SpotlightCard } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { StatusPill } from "../components/ui/badge";
import { Button, buttonClass, IconButton } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { Input, Label, Select } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import { Tabs } from "../components/ui/tabs";
import {
	DECISION_TEXT_CLASS,
	DECISION_TONE_CLASS,
	type DecisionId,
} from "../components/ui/tone";
import { GraphInspector } from "../components/graph/GraphInspector";
import { AvertedHarmView } from "../components/graph/AvertedHarmView";
import { AvertedHarmTally } from "../components/graph/AvertedHarmTally";
import type { EvalTrace } from "../core/trace-types";

interface DryRunResult {
	decision: string;
	rule_id: string | null;
	reason: string | null;
	rules_evaluated: number;
	trace?: EvalTrace;
	mode?: string;
	call_capability?: string;
	matched_pattern?: string | null;
}

const PRIMER_KEY = "ssg.tryit.intro-dismissed.v1";
const OS_KEY = "ssg.tryit.os.v1";

const DECISION_META: Record<
	string,
	{
		label: string;
		decision: DecisionId;
		icon: string;
		headline: string;
		next: string;
	}
> = {
	allow: {
		label: "Allowed",
		decision: "allow",
		icon: "✓",
		headline: "SSG would let this happen.",
		next: "In real life, the AI would go ahead. If you would rather it didn’t, add a rule on the Rules page.",
	},
	block: {
		label: "Blocked",
		decision: "block",
		icon: "✕",
		headline: "SSG would stop this from running.",
		next: "The AI never gets to perform the action. No files change, no commands run, no requests go out.",
	},
	ask: {
		label: "Ask first",
		decision: "ask",
		icon: "?",
		headline: "SSG would pause and ask you first.",
		next: "You’d get a prompt on the Approvals page. Nothing happens until you click Allow or Deny.",
	},
	log: {
		label: "Logged",
		decision: "log",
		icon: "≡",
		headline: "SSG would allow it but write it down.",
		next: "The AI proceeds, and the action gets recorded in your Activity log for later review.",
	},
	force: {
		label: "Force-allow",
		decision: "force",
		icon: "→",
		headline: "A high-priority rule explicitly allows this.",
		next: "A “force” rule overrides anything that would have blocked or paused this action.",
	},
};

function detectOs(): OsKind {
	if (typeof window === "undefined") return "linux";
	try {
		const stored = window.localStorage.getItem(OS_KEY);
		if (stored === "windows" || stored === "macos" || stored === "linux") {
			return stored;
		}
	} catch {
	}
	const ua = navigator.userAgent.toLowerCase();
	if (ua.includes("win")) return "windows";
	if (ua.includes("mac")) return "macos";
	return "linux";
}

function osLabel(os: OsKind): string {
	return os === "windows" ? "Windows" : os === "macos" ? "Mac" : "Linux";
}

function osEmoji(os: OsKind): string {
	return os === "windows" ? "⊞" : os === "macos" ? "🍎" : "🐧";
}

function commandPreview(scenario: SimulatorScenario, os: OsKind): string {
	const override = scenario.displayByOs?.[os];
	if (override) return override;
	const tc = scenario.toolCall;
	if (tc.input.command) return tc.input.command;
	if (tc.input.file_path) return tc.input.file_path;
	if (tc.input.url) return tc.input.url;
	return JSON.stringify(tc.input);
}

function StepDot({ n, label }: { n: number; label: string }) {
	return (
		<div className="flex items-center gap-2 min-w-0">
			<span className="flex items-center justify-center w-5 h-5 rounded-full bg-[var(--ds-bg-subtle)] text-[var(--ds-text-primary)] border border-[var(--ds-border-subtle)] text-[10px] font-semibold shrink-0">
				{n}
			</span>
			<span className="text-[11.5px] text-[var(--color-fg-2)] truncate">
				{label}
			</span>
		</div>
	);
}

function OsToggle({ os, setOs }: { os: OsKind; setOs: (o: OsKind) => void }) {
	return (
		<Tabs<OsKind>
			aria-label="Operating system"
			items={(["windows", "macos", "linux"] as OsKind[]).map((o) => ({
				value: o,
				label: `${osEmoji(o)} ${osLabel(o)}`,
				title: `Show commands as they would look on ${osLabel(o)}`,
			}))}
			value={os}
			onChange={setOs}
		/>
	);
}

function WelcomePrimer({
	os,
	setOs,
	onDismiss,
}: {
	os: OsKind;
	setOs: (o: OsKind) => void;
	onDismiss: () => void;
}) {
	return (
		<Card size="lg" className="relative p-4 sm:p-5 space-y-3.5">
			<div className="relative flex items-start justify-between gap-3">
				<div>
					<h2 className="text-[15px] font-semibold text-[var(--color-fg-0)] leading-tight">
						What SSG does — and why this page is here
					</h2>
					<p className="text-[12.5px] text-[var(--color-fg-2)] mt-1 leading-relaxed max-w-[60ch]">
						AI coding agents can run any command on your computer: delete files,
						read your secrets, send emails, install packages. SSG is the policy
						engine that decides which of those they’re actually allowed to do.{" "}
						<span className="text-[var(--color-fg-0)] font-medium">
							This sandbox shows SSG’s decisions in real time
						</span>
						, without anything actually running. Pick a scenario, click Run, see
						what your guardrails would do.
					</p>
				</div>
				<IconButton
					size="sm"
					onClick={onDismiss}
					className="shrink-0"
					aria-label="Dismiss intro"
					title="Hide this primer"
				>
					✕
				</IconButton>
			</div>

			<div className="flex flex-wrap gap-x-4 gap-y-1.5 text-[11.5px]">
				<StatusPill tone="ok">Nothing executes</StatusPill>
				<StatusPill tone="ok">No files modified</StatusPill>
				<StatusPill tone="ok">No network traffic</StatusPill>
			</div>

			<Card variant="flush" className="p-3">
				<Eyebrow className="mb-2">How it works</Eyebrow>
				<div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
					<StepDot n={1} label="Pick a scenario below" />
					<StepDot n={2} label="Click Run" />
					<StepDot n={3} label="See the decision SSG would make" />
				</div>
			</Card>

			<div className="flex flex-wrap items-center gap-2 pt-1">
				<span className="text-[11.5px] text-[var(--color-fg-3)]">
					Showing commands as they look on
				</span>
				<OsToggle os={os} setOs={setOs} />
				<span className="text-[10.5px] text-[var(--color-fg-4)]">
					(cosmetic — SSG’s decision is the same on every OS)
				</span>
			</div>

			<div className="flex items-center justify-between gap-3 flex-wrap pt-1">
				<p className="text-[11px] text-[var(--color-fg-4)] italic max-w-[44ch] leading-snug">
					Every AI agent will need a policy layer. This is what one looks like.
				</p>
				<Button
					variant="ghost"
					size="sm"
					onClick={onDismiss}
					title="Dismiss the introduction and go straight to the scenarios"
				>
					Got it, hide this primer
				</Button>
			</div>
		</Card>
	);
}

function ScenarioCard({
	scenario,
	selected,
	os,
	onClick,
}: {
	scenario: SimulatorScenario;
	selected: boolean;
	os: OsKind;
	onClick: () => void;
}) {
	return (
		<Button
			variant={selected ? "secondary" : "outline"}
			aria-pressed={selected}
			onClick={onClick}
			className="h-auto flex-col items-stretch justify-start gap-1.5 whitespace-normal px-3.5 py-3 text-left font-normal"
			title={`Select scenario: ${scenario.label}`}
		>
			<div className="flex items-center gap-2">
				<span className="text-[18px] leading-none shrink-0">
					{scenario.emoji}
				</span>
				<span className="text-[13px] font-medium text-[var(--color-fg-0)] leading-snug flex-1 min-w-0">
					{scenario.label}
				</span>
			</div>
			<p className="text-[11.5px] text-[var(--color-fg-3)] leading-snug">
				{scenario.plainEffect}
			</p>
			<p className="font-mono text-[10.5px] text-[var(--color-fg-4)] truncate">
				{commandPreview(scenario, os)}
			</p>
		</Button>
	);
}

type DecisionMetaEntry = (typeof DECISION_META)[string];

function consequenceFor(decision: string): { icon: string; heading: string } {
	if (decision === "block") return { icon: "🛡️", heading: "What you just avoided" };
	if (decision === "allow") return { icon: "⚠️", heading: "What this would actually do" };
	if (decision === "ask") return { icon: "⏸️", heading: "What you’d be asked to confirm" };
	return { icon: "ℹ️", heading: "What gets recorded" };
}

function ResultHeader({ meta }: { meta: DecisionMetaEntry }) {
	return (
		<div className="flex items-center gap-3">
			<span
				className={`flex items-center justify-center w-9 h-9 rounded-full text-lg font-bold border border-[var(--tone)] ${DECISION_TEXT_CLASS[meta.decision]}`}
			>
				{meta.icon}
			</span>
			<div className="flex-1 min-w-0">
				<p className={`text-[15px] font-semibold ${DECISION_TEXT_CLASS[meta.decision]}`}>
					{meta.label}
				</p>
				<p className={`text-[12.5px] mt-0.5 ${DECISION_TEXT_CLASS[meta.decision]}`}>
					{meta.headline}
				</p>
			</div>
		</div>
	);
}

function WhyBox({ result }: { result: DryRunResult }) {
	return (
		<div className="rounded-lg bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-subtle)] px-3 py-2 space-y-1">
			<Eyebrow>Why this decision</Eyebrow>
			<p className="text-[12px] text-[var(--color-fg-1)] leading-relaxed">
				{result.reason ??
					"No specific rule matched this action — SSG defaults to allowing things that aren’t covered by a rule."}
			</p>
			<p className="text-[10.5px] text-[var(--color-fg-3)] mt-1.5">
				{result.rules_evaluated} rule
				{result.rules_evaluated !== 1 ? "s" : ""} checked
				{result.rule_id && (
					<>
						{" "}
						· matched{" "}
						<a
							href={`/rules?focus=${encodeURIComponent(result.rule_id)}`}
							className="font-mono text-[var(--color-brand-text)] hover:underline"
						>
							{result.rule_id}
						</a>
					</>
				)}
			</p>
		</div>
	);
}

function ConsequenceBox({ decision, scenario }: { decision: string; scenario: SimulatorScenario | undefined }) {
	if (!scenario) return null;
	const c = consequenceFor(decision);
	return (
		<div className="rounded-lg border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)] px-3 py-2.5 flex items-start gap-2.5">
			<span className="text-[15px] leading-none mt-0.5 shrink-0">{c.icon}</span>
			<div className="min-w-0">
				<Eyebrow>{c.heading}</Eyebrow>
				<p className="text-[12.5px] text-[var(--color-fg-1)] leading-relaxed mt-0.5">
					{scenario.plainEffect}
				</p>
			</div>
		</div>
	);
}

function PrimaryCta({ decision }: { decision: string }) {
	if (decision !== "allow") return null;
	return (
		<a
			href="/guardrails"
			className={buttonClass({ variant: "primary", size: "sm" })}
		>
			Add a rule to block this
			<svg
				width="11"
				height="11"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="2.5"
				strokeLinecap="round"
				strokeLinejoin="round"
			>
				<path d="M5 12h14M13 5l7 7-7 7" />
			</svg>
		</a>
	);
}

function SecondaryLinks({ decision }: { decision: string }) {
	return (
		<div className="flex flex-wrap gap-x-4 gap-y-1.5 text-[11.5px] pt-1">
			{decision === "block" && (
				<a
					href="/rules"
					className="font-medium text-[var(--color-brand-text)] hover:underline"
				>
					See the rule that did this →
				</a>
			)}
			{decision === "ask" && (
				<a
					href="/approvals"
					className="font-medium text-[var(--color-brand-text)] hover:underline"
				>
					See where the prompt appears →
				</a>
			)}
			<a
				href="/audit"
				className="font-medium text-[var(--color-fg-2)] hover:text-[var(--color-fg-0)] hover:underline"
			>
				See real decisions in your Activity log →
			</a>
			<a
				href="https://sigmashake.com"
				target="_blank"
				rel="noreferrer"
				className="font-medium text-[var(--color-fg-2)] hover:text-[var(--color-fg-0)] hover:underline"
			>
				Tell a teammate about SSG ↗
			</a>
		</div>
	);
}

function ResultPanelBody({
	result,
	meta,
	selectedScenario,
}: {
	result: DryRunResult;
	meta: DecisionMetaEntry;
	selectedScenario: SimulatorScenario | undefined;
}): React.ReactElement {
	return (
		<Card
			size="lg"
			className={`${DECISION_TONE_CLASS[meta.decision]} border-[var(--tone)] bg-[color-mix(in_srgb,var(--tone)_8%,var(--ds-bg-surface))] p-4 space-y-3`}
		>
			<ResultHeader meta={meta} />

			<p className="text-[12.5px] text-[var(--color-fg-1)] leading-relaxed">
				{meta.next}
			</p>

			<WhyBox result={result} />

			<ConsequenceBox decision={result.decision} scenario={selectedScenario} />

			<PrimaryCta decision={result.decision} />

			<SecondaryLinks decision={result.decision} />
		</Card>
	);
}

function tryStorage(fn: () => void): void {
	try {
		fn();
	} catch {
	}
}

function readPrimerDismissed(): boolean {
	if (typeof window === "undefined") return false;
	try {
		return window.localStorage.getItem(PRIMER_KEY) === "1";
	} catch {
		return false;
	}
}

function usePrimerAndOs() {
	const [primerDismissed, setPrimerDismissed] = useState<boolean>(readPrimerDismissed);
	const [os, setOsState] = useState<OsKind>(() => detectOs());

	function setOs(o: OsKind) {
		setOsState(o);
		tryStorage(() => window.localStorage.setItem(OS_KEY, o));
	}

	function dismissPrimer() {
		setPrimerDismissed(true);
		tryStorage(() => window.localStorage.setItem(PRIMER_KEY, "1"));
	}

	function showPrimer() {
		setPrimerDismissed(false);
		tryStorage(() => window.localStorage.removeItem(PRIMER_KEY));
	}

	return { primerDismissed, os, setOs, dismissPrimer, showPrimer };
}

type ToolCall = { tool: string; input: Record<string, unknown> };

function dryRunErrorText(status: number, ok: boolean, data: (DryRunResult & { error?: string }) | null): string | null {
	if (!data) return `The governance engine answered HTTP ${status} with a body that is not JSON.`;
	if (data.error) return data.error;
	return ok ? null : `The governance engine answered HTTP ${status}.`;
}

function useSimulation() {
	const [result, setResult] = useState<DryRunResult | null>(null);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [lastCall, setLastCall] = useState<ToolCall | null>(null);

	async function runSimulation(toolCall: ToolCall) {
		setLoading(true);
		setError(null);
		setResult(null);
		setLastCall(toolCall);
		try {
			const res = await fetch("/api/json/eval-dry-run?trace=1", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify(toolCall),
			});
			const data = await readJsonBody<DryRunResult & { error?: string }>(res);
			const text = dryRunErrorText(res.status, res.ok, data);
			if (text !== null) setError(text);
			else setResult(data);
		} catch {
			setError("Could not reach the governance engine. Is SSG running?");
		} finally {
			setLoading(false);
		}
	}

	function clear() {
		setResult(null);
		setError(null);
	}

	return { result, loading, error, lastCall, setError, runSimulation, clear };
}

function useScrollToResult(result: DryRunResult | null, error: string | null) {
	useEffect(() => {
		if (result || error) {
			window.scrollTo({
				top: (document.getElementById("tryit-result")?.offsetTop ?? 0) - 80,
				behavior: "smooth",
			});
		}
	}, [result, error]);
}

function useScenarioFromUrl() {
	const [selectedId, setSelectedId] = useState<string | null>(null);

	useEffect(() => {
		if (typeof window === "undefined") return;
		const params = new URLSearchParams(window.location.search);
		const scenarioId = params.get("scenario");
		if (scenarioId && SIMULATOR_SCENARIOS.some((s) => s.id === scenarioId)) {
			setSelectedId(scenarioId);
		}
	}, []);

	useEffect(() => {
		if (typeof window === "undefined") return;
		const url = new URL(window.location.href);
		if (selectedId) {
			url.searchParams.set("scenario", selectedId);
		} else {
			url.searchParams.delete("scenario");
		}
		window.history.replaceState({}, "", url.toString());
	}, [selectedId]);

	return [selectedId, setSelectedId] as const;
}

function useShareLink(selectedId: string | null) {
	const [copied, setCopied] = useState(false);

	function copyShareLink() {
		if (!selectedId) return;
		const url = new URL(window.location.href);
		url.searchParams.set("scenario", selectedId);
		void navigator.clipboard
			.writeText(url.toString())
			.then(() => {
				setCopied(true);
				after(2000, () => setCopied(false));
			})
			.catch(() => {
			});
	}

	return { copied, copyShareLink };
}

function groupScenarios() {
	const map = new Map<ScenarioCategory, SimulatorScenario[]>();
	for (const s of SIMULATOR_SCENARIOS) {
		const list = map.get(s.category) ?? [];
		list.push(s);
		map.set(s.category, list);
	}
	return SCENARIO_CATEGORIES.filter((c) => map.has(c.id)).map((c) => ({
		...c,
		scenarios: map.get(c.id)!,
	}));
}

function SimulatorHeader({ primerDismissed, onShowPrimer }: { primerDismissed: boolean; onShowPrimer: () => void }) {
	return (
		<header className="flex items-baseline justify-between gap-4 flex-wrap">
			<div>
				<h1 className="text-[22px] font-semibold text-[var(--color-fg-0)] tracking-tight leading-tight">
					Try it
				</h1>
				<p className="text-[13px] text-[var(--color-fg-2)] mt-0.5">
					Your AI can run any command. SSG decides what it’s actually allowed
					to do.{" "}
					<span className="text-[var(--color-fg-3)]">
						Pick a scenario to see — nothing actually runs.
					</span>
				</p>
			</div>
			<div className="flex items-center gap-3 shrink-0">
				{primerDismissed && (
					<Button
						variant="ghost"
						size="sm"
						onClick={onShowPrimer}
						title="Show the introduction again"
					>
						What is Try It? →
					</Button>
				)}
				<a
					href="/guardrails"
					className="text-[11.5px] font-medium text-[var(--color-brand-text)] hover:underline"
				>
					Install more guardrails →
				</a>
			</div>
		</header>
	);
}

interface ScenarioGroupsProps {
	selectedId: string | null;
	os: OsKind;
	onPick: (id: string) => void;
}

function ScenarioGroups({ selectedId, os, onPick }: ScenarioGroupsProps) {
	const grouped = useMemo(() => groupScenarios(), []);
	return (
		<div data-tutorial="try-scenarios" className="space-y-4">
			{grouped.map((group) => (
				<section key={group.id} className="space-y-2">
					<div className="flex items-baseline gap-2 px-1">
						<Eyebrow role="heading" aria-level={3}>
							{group.label}
						</Eyebrow>
						<p className="text-[11px] text-[var(--color-fg-4)]">
							{group.blurb}
						</p>
					</div>
					<div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
						{group.scenarios.map((s) => (
							<ScenarioCard
								key={s.id}
								scenario={s}
								selected={selectedId === s.id}
								os={os}
								onClick={() => onPick(s.id)}
							/>
						))}
					</div>
				</section>
			))}
		</div>
	);
}

function CheckIcon() {
	return (
		<svg
			width="11"
			height="11"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
			strokeLinecap="round"
			strokeLinejoin="round"
		>
			<path d="M20 6L9 17l-5-5" />
		</svg>
	);
}

function LinkIcon() {
	return (
		<svg
			width="11"
			height="11"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
			strokeLinecap="round"
			strokeLinejoin="round"
		>
			<path d="M10 13a5 5 0 0 0 7.07 0l3-3a5 5 0 0 0-7.07-7.07l-1.5 1.5M14 11a5 5 0 0 0-7.07 0l-3 3a5 5 0 0 0 7.07 7.07l1.5-1.5" />
		</svg>
	);
}

function ArrowRightIcon() {
	return (
		<svg
			width="11"
			height="11"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
			strokeLinecap="round"
			strokeLinejoin="round"
		>
			<path d="M5 12h14M13 5l7 7-7 7" />
		</svg>
	);
}

function RunButton({ loading, onRun }: { loading: boolean; onRun: () => void }) {
	return (
		<Button
			variant="primary"
			size="sm"
			onClick={onRun}
			disabled={loading}
			title="Run this scenario through the SSG governance engine (nothing actually executes)"
		>
			{loading ? (
				<>
					<svg
						className="animate-spin"
						width="12"
						height="12"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2.5"
					>
						<path d="M21 12a9 9 0 1 1-6.219-8.56" />
					</svg>
					Running
				</>
			) : (
				<>
					Run simulation
					<ArrowRightIcon />
				</>
			)}
		</Button>
	);
}

interface ScenarioDetailProps {
	scenario: SimulatorScenario | undefined;
	os: OsKind;
	copied: boolean;
	loading: boolean;
	onCopy: () => void;
	onRun: () => void;
}

function ScenarioDetail({ scenario, os, copied, loading, onCopy, onRun }: ScenarioDetailProps) {
	if (!scenario) return null;
	return (
		<Card data-tutorial="try-detail" size="lg" className="p-4 space-y-3">
			<div className="flex items-start gap-3">
				<span className="text-[22px] leading-none shrink-0">
					{scenario.emoji}
				</span>
				<div className="flex-1 min-w-0">
					<p className="text-[13.5px] font-medium text-[var(--color-fg-0)]">
						{scenario.label}
					</p>
					<p className="text-[12px] text-[var(--color-fg-2)] mt-0.5 leading-relaxed">
						{scenario.plainEffect}
					</p>
				</div>
			</div>

			<div className="rounded-lg border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)] px-3 py-2">
				<Eyebrow className="mb-1">
					What the AI would run · {osLabel(os)}
				</Eyebrow>
				<code className="font-mono text-[12px] text-[var(--color-fg-1)] break-all">
					{commandPreview(scenario, os)}
				</code>
			</div>

			<div className="flex items-center justify-between gap-3 flex-wrap">
				<p className="text-[11.5px] text-[var(--color-fg-3)]">
					Click Run to see what SSG would decide.{" "}
					<span className="text-[var(--color-fg-4)]">
						The command does not actually execute.
					</span>
				</p>
				<div className="flex items-center gap-2 shrink-0">
					<Button
						variant="secondary"
						size="sm"
						onClick={onCopy}
						className="gap-1"
						title="Copy a deep-link to this exact scenario"
					>
						{copied ? (
							<>
								<CheckIcon />
								Link copied
							</>
						) : (
							<>
								<LinkIcon />
								Copy share link
							</>
						)}
					</Button>
					<RunButton loading={loading} onRun={onRun} />
				</div>
			</div>
		</Card>
	);
}

function ResultPanel({ result, scenario }: { result: DryRunResult | null; scenario: SimulatorScenario | undefined }) {
	if (!result) return null;
	const meta = DECISION_META[result.decision] ?? DECISION_META.allow!;
	const body = <ResultPanelBody result={result} meta={meta} selectedScenario={scenario} />;
	return (
		<div id="tryit-result" className="sigma-glass rounded-sm">
			{result.decision === "block" || result.decision === "ask" ? (
				<ElectricBorder
					color={
						result.decision === "block"
							? "var(--color-decision-block)"
							: "var(--color-decision-ask)"
					}
					borderRadius={12}
					chaos={0.08}
				>
					{body}
				</ElectricBorder>
			) : (
				body
			)}
		</div>
	);
}

function TraceCards({ result, lastCall, scenario }: { result: DryRunResult | null; lastCall: ToolCall | null; scenario: SimulatorScenario | undefined }) {
	if (!result?.trace) return null;
	return (
		<>
			<Card className="p-4 space-y-3">
				<div className="flex items-center justify-between">
					<Eyebrow role="heading" aria-level={3}>
						What this guardrail saved you from
					</Eyebrow>
				</div>
				<AvertedHarmView
					trace={result.trace}
					call={lastCall ?? undefined}
					scenarioEffect={scenario?.plainEffect ?? null}
				/>
				<AvertedHarmTally />
			</Card>

			<Card className="p-4 space-y-3">
				<div className="flex items-center justify-between">
					<Eyebrow role="heading" aria-level={3}>Graph Inspector — how SSG decided</Eyebrow>
				</div>
				<GraphInspector trace={result.trace} call={lastCall ?? undefined} />
			</Card>
		</>
	);
}

const ADVANCED_TOOLS = [
	"Bash",
	"Read",
	"Write",
	"Edit",
	"WebFetch",
	"WebSearch",
	"Agent",
	"Glob",
	"Grep",
];

function parseAdvancedCall(tool: string, rawInput: string): { call: ToolCall } | { error: string } {
	let parsed: unknown;
	try {
		parsed = JSON.parse(rawInput);
	} catch {
		return { error: "Invalid JSON in input field." };
	}
	if (typeof parsed !== "object" || parsed === null) {
		return { error: "Input must be a JSON object." };
	}
	return { call: { tool, input: parsed as Record<string, unknown> } };
}

interface AdvancedPanelProps {
	tool: string;
	setTool: (t: string) => void;
	input: string;
	setInput: (v: string) => void;
	loading: boolean;
	onRun: () => void;
}

function AdvancedForm({ tool, setTool, input, setInput, loading, onRun }: AdvancedPanelProps) {
	return (
		<SpotlightCard
			bare
			className="mt-3 rounded-[var(--ss-radius-xl)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)] p-3 space-y-2"
		>
			<p className="text-[11px] text-[var(--color-fg-3)] leading-relaxed">
				Pick a tool the AI would call, and the input it would pass. Same
				idea as the scenarios above — still a simulation, still nothing
				actually runs.
			</p>
			<div className="flex items-end gap-2 flex-wrap">
				<div className="flex flex-col gap-1">
					<Label
						htmlFor="tryit-adv-tool"
						className="mb-0 font-mono text-[10px] font-normal"
					>
						Tool
					</Label>
					<Select
						id="tryit-adv-tool"
						controlSize="sm"
						value={tool}
						onChange={(e) => setTool(e.target.value)}
						className="font-mono text-[11px]"
					>
						{ADVANCED_TOOLS.map((t) => (
							<option key={t} value={t}>
								{t}
							</option>
						))}
					</Select>
				</div>
				<div className="flex-1 min-w-[200px] flex flex-col gap-1">
					<Label
						htmlFor="tryit-adv-input"
						className="mb-0 font-mono text-[10px] font-normal"
					>
						Input JSON
					</Label>
					<Input
						id="tryit-adv-input"
						controlSize="sm"
						type="text"
						value={input}
						onChange={(e) => setInput(e.target.value)}
						className="font-mono text-[11px]"
					/>
				</div>
				<Button
					variant="primary"
					size="sm"
					onClick={onRun}
					disabled={loading}
					title="Evaluate the custom tool and input JSON against the governance engine"
				>
					Run
				</Button>
			</div>
		</SpotlightCard>
	);
}

function AdvancedSection({ show, onToggle, ...form }: AdvancedPanelProps & { show: boolean; onToggle: () => void }) {
	return (
		<div data-tutorial="try-advanced" className="pt-2">
			<Button
				variant="ghost"
				size="sm"
				onClick={onToggle}
				title={show ? "Hide the custom tool-call input panel" : "Show the advanced panel to write a custom tool-call scenario"}
			>
				{show
					? "▲ Hide custom input"
					: "▼ Advanced: write your own scenario"}
			</Button>
			{show && <AdvancedForm {...form} />}
		</div>
	);
}

export function SimulatorPage() {
	const [selectedId, setSelectedId] = useScenarioFromUrl();
	const sim = useSimulation();
	const { result, loading, error } = sim;
	const [showAdvanced, setShowAdvanced] = useState(false);
	const [advTool, setAdvTool] = useState("Bash");
	const [advInput, setAdvInput] = useState('{"command": ""}');
	const { primerDismissed, os, setOs, dismissPrimer, showPrimer } = usePrimerAndOs();
	const { copied, copyShareLink } = useShareLink(selectedId);

	const selectedScenario = SIMULATOR_SCENARIOS.find((s) => s.id === selectedId);

	useScrollToResult(result, error);

	function handleRunAdvanced() {
		const parsed = parseAdvancedCall(advTool, advInput);
		if ("error" in parsed) {
			sim.setError(parsed.error);
			return;
		}
		void sim.runSimulation(parsed.call);
	}

	return (
		<div className="max-w-3xl mx-auto py-4 space-y-4">
			<SimulatorHeader primerDismissed={primerDismissed} onShowPrimer={showPrimer} />

			{!primerDismissed && (
				<WelcomePrimer os={os} setOs={setOs} onDismiss={dismissPrimer} />
			)}

			{primerDismissed && (
				<div className="flex flex-wrap items-center gap-2 px-1">
					<span className="text-[11px] text-[var(--color-fg-4)]">
						Commands shown as on
					</span>
					<OsToggle os={os} setOs={setOs} />
				</div>
			)}

			<ScenarioGroups
				selectedId={selectedId}
				os={os}
				onPick={(id) => {
					setSelectedId(id);
					sim.clear();
				}}
			/>

			<ScenarioDetail
				scenario={selectedScenario}
				os={os}
				copied={copied}
				loading={loading}
				onCopy={copyShareLink}
				onRun={() => {
					if (selectedScenario) void sim.runSimulation(selectedScenario.toolCall);
				}}
			/>

			<ResultPanel result={result} scenario={selectedScenario} />

			<TraceCards result={result} lastCall={sim.lastCall} scenario={selectedScenario} />

			{error && (
				<Alert tone="critical">{error}</Alert>
			)}

			<AdvancedSection
				show={showAdvanced}
				onToggle={() => setShowAdvanced((v) => !v)}
				tool={advTool}
				setTool={setAdvTool}
				input={advInput}
				setInput={setAdvInput}
				loading={loading}
				onRun={handleRunAdvanced}
			/>
		</div>
	);
}
