import { toneTextStyle } from "./ui/tone";
import { useCallback, useEffect, useRef, useState } from "react";
import type { CSSProperties, ReactNode } from "react";
import { ClickSpark, CountUp, ElectricBorder } from "./bits";
import { useBuiltinFeatures } from "../hooks/useBuiltinFeatures";
import {
	fetchStrikeVerdict,
	forgetStrikeVerdict,
	peekStrikeVerdictLife,
} from "../hooks/useStrikeFeed";
import { type HoldCommit, isRouteSwitching, useHeldCommits } from "../lib/route-nav";
import { after } from "../lib/timers";
import { Button } from "./ui/button";
import { Card, CardContent, CardFooter, CardHeader } from "./ui/card";
import { Eyebrow } from "./ui/section-header";
import { Sheet } from "./ui/sheet";
import { protectionsLine, summarizeActivity } from "../pages/strikePosture";
import { readJsonBody } from "../lib/utils";

const STRIKE_BASE = "http://127.0.0.1:7932";
const POLL_MS = 30_000;
const STRIKE_FEATURE_ID = "strike-monitoring";
const CONTAIN_RESULT_TTL_MS = 12_000;

type RiskBand = "safe" | "suspicious" | "compromised";

type CheckStatus = "clear" | "flagged" | "unavailable";

interface StrikeCheck {
	key: string;
	label: string;
	status: CheckStatus;
	detail?: string;
}

const STATIC_CATALOG: ReadonlyArray<{ key: string; label: string }> = [
	{ key: "threat_intel", label: "Threat intelligence" },
	{ key: "network", label: "Network activity" },
	{ key: "credential_access", label: "Credential access" },
	{ key: "persistence", label: "Persistence & startup" },
	{ key: "shell_execution", label: "Command execution" },
	{ key: "memory", label: "Memory integrity" },
	{ key: "supply_chain", label: "Supply chain" },
	{ key: "behavior_simulation", label: "Behavior prediction" },
];

type ContainAction =
	| "pause_agent"
	| "disable_plugin"
	| "block_domain"
	| "kill_process"
	| "revoke_credentials"
	| "remove_persistence";

const CONTAIN_ACTIONS: Array<{
	value: ContainAction;
	label: string;
	reversible: boolean;
}> = [
	{ value: "pause_agent", label: "Pause Agent", reversible: true },
	{ value: "disable_plugin", label: "Disable Plugin", reversible: true },
	{ value: "block_domain", label: "Block Domain", reversible: true },
	{ value: "kill_process", label: "End Process", reversible: true },
	{ value: "revoke_credentials", label: "Revoke Credentials", reversible: false },
	{ value: "remove_persistence", label: "Remove Persistence", reversible: false },
];

const IRREVERSIBLE: ReadonlySet<ContainAction> = new Set([
	"revoke_credentials",
	"remove_persistence",
]);

interface VerdictPayload {
	band: RiskBand;
	score: number;
	signals: string[] | null;
	at: number;
	checks?: StrikeCheck[] | null;
}

interface ContainResult {
	action: ContainAction;
	target: string;
	success: boolean;
	message: string;
	at: number;
}

type FetchStatus = "loading" | "ok" | "unavailable" | "paused";

interface ActivitySummary {
	processCount: number;
	connectionCount: number;
	netCorrelationDegraded: boolean;
}

type ForensicsStatus = "loading" | "ok" | "unavailable" | "paused";

interface CardState {
	status: FetchStatus;
	verdict: VerdictPayload | null;
}

const BAND_LABEL: Record<RiskBand, string> = {
	safe: "Safe",
	suspicious: "Suspicious",
	compromised: "Compromised",
};

const BAND_COLOR: Record<RiskBand, string> = {
	safe: "var(--ds-decision-allow)",
	suspicious: "var(--ds-decision-ask)",
	compromised: "var(--ds-decision-block)",
};

const BAND_TEXT_STYLE: Record<RiskBand, CSSProperties> = {
	safe: toneTextStyle(BAND_COLOR.safe),
	suspicious: toneTextStyle(BAND_COLOR.suspicious),
	compromised: toneTextStyle(BAND_COLOR.compromised),
};

function deriveWhyLine(band: RiskBand, checks: StrikeCheck[] | null): string {
	if (band === "safe") {
		return protectionsLine(checks);
	}
	if (checks !== null) {
		const flagged = checks.filter((c) => c.status === "flagged");
		if (flagged.length > 0) {
			const labels = flagged.map((c) => c.label.toLowerCase()).join(", ");
			return `Flagged: ${labels}.`;
		}
	}
	return band === "compromised"
		? "Unexpected behavior detected in your agent environment."
		: "Unusual activity detected. Review your recent agent sessions.";
}

function relativeTime(atMs: number): string {
	const diffMs = Date.now() - atMs;
	if (diffMs < 5_000) return "just now";
	if (diffMs < 60_000) return `${Math.floor(diffMs / 1_000)}s ago`;
	if (diffMs < 3_600_000) return `${Math.floor(diffMs / 60_000)}m ago`;
	return `${Math.floor(diffMs / 3_600_000)}h ago`;
}

function absoluteTime(atMs: number): string {
	return new Date(atMs).toLocaleString([], {
		year: "numeric",
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
	});
}

function StatusDot({ band }: { band: RiskBand }) {
	return (
		<span
			className="status-dot shrink-0"
			style={{ background: BAND_COLOR[band] }}
			aria-hidden="true"
		/>
	);
}

function CheckStatusIndicator({ status }: { status: CheckStatus }) {
	const color =
		status === "clear"
			? "var(--ds-decision-allow)"
			: status === "flagged"
				? "var(--ds-decision-block)"
				: "var(--ds-text-muted)";
	const label =
		status === "clear" ? "Clear" : status === "flagged" ? "Flagged" : "Unavailable";
	return (
		<span
			className="shrink-0 w-1.5 h-1.5 rounded-full mt-[5px]"
			style={{ background: color }}
			aria-label={label}
			role="img"
		/>
	);
}

function NeutralMonitorDot() {
	return (
		<span
			className="shrink-0 w-1.5 h-1.5 rounded-full mt-[5px]"
			style={{ background: "var(--ds-text-muted)" }}
			aria-hidden="true"
		/>
	);
}

function ActivitySummaryLine({
	forensicsStatus,
	summary,
}: {
	forensicsStatus: ForensicsStatus;
	summary: ActivitySummary | null;
}) {
	if (forensicsStatus === "loading" || forensicsStatus === "paused") {
		return null;
	}
	if (forensicsStatus === "unavailable" || summary === null) {
		return (
			<p className="text-[11px] text-[var(--ds-text-muted)] leading-snug">
				Activity unavailable — STRIKE daemon unreachable
			</p>
		);
	}
	const { processCount, connectionCount, netCorrelationDegraded } = summary;
	return (
		<div className="flex flex-col gap-0.5">
			<p className="text-[11px] text-[var(--ds-text-muted)] leading-snug">
				<a
					href="/strike"
					className="text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)] transition-colors"
					aria-label={`Activity: ${String(processCount)} processes, ${String(connectionCount)} connections — view details`}
				>
					{processCount} process{processCount !== 1 ? "es" : ""}{" "}
					·{" "}
					{connectionCount} connection{connectionCount !== 1 ? "s" : ""}
				</a>
			</p>
			{netCorrelationDegraded && (
				<p className="text-[11px] text-[var(--ds-text-muted)] leading-snug">
					Same-user connection mapping unavailable — see Activity for details.
				</p>
			)}
		</div>
	);
}

function VerdictAlertBorder({
	active,
	color,
	children,
}: {
	active: boolean;
	color: string;
	children: ReactNode;
}) {
	if (!active) return <>{children}</>;
	return (
		<ElectricBorder color={color} borderRadius={8}>
			{children}
		</ElectricBorder>
	);
}

interface ForensicsView {
	forensicsStatus: ForensicsStatus;
	activitySummary: ActivitySummary | null;
}

function refusalView(res: Response): ForensicsView | null {
	return res.ok ? null : UNAVAILABLE_VIEW;
}

const UNAVAILABLE_VIEW: ForensicsView = {
	forensicsStatus: "unavailable",
	activitySummary: null,
};

async function loadForensicsView(
	signal: AbortSignal,
	isLive: () => boolean,
): Promise<ForensicsView | null> {
	const res = await fetch(`${STRIKE_BASE}/api/forensics`, { signal });
	if (!isLive()) return null;
	const refused = refusalView(res);
	if (refused !== null) return refused;
	const payload: unknown = await res.json();
	if (!isLive()) return null;
	const summary = summarizeActivity(payload);
	if (summary === null) return UNAVAILABLE_VIEW;
	return { forensicsStatus: "ok", activitySummary: summary };
}

async function pollForensicsViewOnce(
	controller: AbortController,
	isLive: () => boolean,
	commit: (view: ForensicsView) => void,
): Promise<void> {
	try {
		const next = await loadForensicsView(controller.signal, isLive);
		if (next !== null) commit(next);
	} catch {
		if (controller.signal.aborted) return;
		if (!isLive()) return;
		commit(UNAVAILABLE_VIEW);
	}
}

function useForensicsSummary(
	strikeEnabled: boolean,
	hold: HoldCommit,
): ForensicsView {
	const [view, setView] = useState<ForensicsView>({
		forensicsStatus: "loading",
		activitySummary: null,
	});
	const enabledRef = useRef(false);
	const abortRef = useRef<AbortController | null>(null);

	const poll = useCallback(async () => {
		const controller = new AbortController();
		abortRef.current = controller;
		await pollForensicsViewOnce(
			controller,
			() => enabledRef.current,
			(next) =>
				hold("card-forensics", () => {
					if (enabledRef.current) setView(next);
				}),
		);
	}, [hold]);

	useEffect(() => {
		enabledRef.current = strikeEnabled;
		if (!strikeEnabled) {
			abortRef.current?.abort();
			abortRef.current = null;
			setView({ forensicsStatus: "paused", activitySummary: null });
			return;
		}
		void poll();
		const timer = setInterval(() => void poll(), POLL_MS);
		return () => {
			enabledRef.current = false;
			abortRef.current?.abort();
			abortRef.current = null;
			clearInterval(timer);
		};
	}, [poll, strikeEnabled]);

	return view;
}

async function loadVerdictState(
	signal: AbortSignal,
	isLive: () => boolean,
): Promise<CardState | null> {
	const res = await fetchStrikeVerdict(signal);
	if (!isLive()) return null;
	if (!res.ok) {
		return { status: "unavailable", verdict: null };
	}
	const payload = (await res.json()) as VerdictPayload;
	if (!isLive()) return null;
	return { status: "ok", verdict: payload };
}

function isVerdictBody(body: unknown): body is VerdictPayload {
	if (body === null || typeof body !== "object") return false;
	const band = (body as { band?: unknown }).band;
	return band === "safe" || band === "suspicious" || band === "compromised";
}

const LOADING_STATE: CardState = { status: "loading", verdict: null };

type CardSeed = { state: CardState; leftMs: number };

function seedCardState(strikeEnabled: boolean): CardSeed | null {
	if (!strikeEnabled) return null;
	const kept = peekStrikeVerdictLife();
	if (kept === null || !isVerdictBody(kept.body)) return null;
	return { state: { status: "ok", verdict: kept.body }, leftMs: kept.leftMs };
}

function useSeedExpiry(
	seedRef: React.MutableRefObject<CardSeed | null>,
	setState: React.Dispatch<React.SetStateAction<CardState>>,
): void {
	useEffect(() => {
		const seed = seedRef.current;
		if (seed === null) return;
		return after(seed.leftMs, () =>
			setState((cur) => (cur === seed.state ? LOADING_STATE : cur)),
		);
	}, [seedRef, setState]);
}

function abortInFlight(ref: React.MutableRefObject<AbortController | null>): void {
	if (ref.current !== null) {
		ref.current.abort();
		ref.current = null;
	}
}

async function pollVerdictCardOnce(
	controller: AbortController,
	isEnabled: () => boolean,
	commit: (next: CardState) => void,
): Promise<void> {
	try {
		const next = await loadVerdictState(
			controller.signal,
			() => isEnabled() && !controller.signal.aborted,
		);
		if (next !== null) commit(next);
	} catch {
		if (controller.signal.aborted) return;
		if (!isEnabled()) return;
		commit({ status: "unavailable", verdict: null });
	}
}

function useVerdictPoll(strikeEnabled: boolean, hold: HoldCommit) {
	const seedRef = useRef<CardSeed | null>(null);
	const [state, setState] = useState<CardState>(() => {
		seedRef.current = seedCardState(strikeEnabled);
		return seedRef.current?.state ?? LOADING_STATE;
	});
	useSeedExpiry(seedRef, setState);

	const verdictEnabledRef = useRef(false);
	const verdictAbortRef = useRef<AbortController | null>(null);

	const poll = useCallback(async () => {
		const controller = new AbortController();
		verdictAbortRef.current = controller;
		await pollVerdictCardOnce(
			controller,
			() => verdictEnabledRef.current,
			(next) =>
				hold("card-verdict", () => {
					if (verdictEnabledRef.current && !controller.signal.aborted) setState(next);
				}),
		);
	}, [hold]);

	const refresh = useCallback(() => {
		abortInFlight(verdictAbortRef);
		if (verdictEnabledRef.current) void poll();
	}, [poll]);

	useEffect(() => {
		verdictEnabledRef.current = strikeEnabled;
		if (!strikeEnabled) {
			abortInFlight(verdictAbortRef);
			setState({ status: "paused", verdict: null });
			return;
		}
		void poll();
		const timer = setInterval(() => void poll(), POLL_MS);
		return () => {
			verdictEnabledRef.current = false;
			abortInFlight(verdictAbortRef);
			clearInterval(timer);
		};
	}, [poll, strikeEnabled]);

	return { state, setState, refresh };
}

const CONTAIN_TARGET = "active-agent-session";

async function requestContain(
	action: ContainAction,
): Promise<ContainResult> {
	try {
		const res = await fetch(`${STRIKE_BASE}/api/contain`, {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ action, target: CONTAIN_TARGET }),
		});
		const result = await readJsonBody<ContainResult>(res);
		return (
			result ?? {
				action,
				target: CONTAIN_TARGET,
				success: false,
				message: `STRIKE daemon answered HTTP ${res.status} — no action taken.`,
				at: Date.now(),
			}
		);
	} catch {
		return {
			action,
			target: CONTAIN_TARGET,
			success: false,
			message: "Could not reach STRIKE daemon — no action taken.",
			at: Date.now(),
		};
	}
}

function useContainment(setState: (s: CardState) => void, refresh: () => void) {
	const [selectedAction, setSelectedAction] =
		useState<ContainAction>("pause_agent");
	const [confirmOpen, setConfirmOpen] = useState(false);
	const [containPending, setContainPending] = useState(false);
	const [containResult, setContainResult] = useState<ContainResult | null>(null);
	const clearTimerRef = useRef<(() => void) | null>(null);

	const doContain = useCallback(
		async (action: ContainAction) => {
			setContainPending(true);
			setContainResult(null);
			if (clearTimerRef.current !== null) {
				clearTimerRef.current();
				clearTimerRef.current = null;
			}
			try {
				const outcome = await requestContain(action);
				setContainResult(outcome);
			} finally {
				forgetStrikeVerdict();
				refresh();
				setContainPending(false);
				clearTimerRef.current = after(CONTAIN_RESULT_TTL_MS, () => {
					setContainResult(null);
					clearTimerRef.current = null;
				});
			}
		},
		[setState, refresh],
	);

	useEffect(() => {
		return () => {
			if (clearTimerRef.current !== null) clearTimerRef.current();
		};
	}, []);

	const handleContainClick = useCallback(() => {
		if (IRREVERSIBLE.has(selectedAction)) {
			setConfirmOpen(true);
		} else {
			void doContain(selectedAction);
		}
	}, [selectedAction, doContain]);

	const handleConfirmed = useCallback(() => {
		setConfirmOpen(false);
		void doContain(selectedAction);
	}, [selectedAction, doContain]);

	return {
		selectedAction,
		setSelectedAction,
		confirmOpen,
		setConfirmOpen,
		containPending,
		containResult,
		handleContainClick,
		handleConfirmed,
	};
}

function NoticeCard({
	children,
	contentClassName,
}: {
	children: ReactNode;
	contentClassName?: string;
}) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow as="span">STRIKE</Eyebrow>
				<span className="caption text-[var(--ds-text-muted)]">
					Agent Runtime Protection
				</span>
			</CardHeader>
			<CardContent className={contentClassName}>{children}</CardContent>
		</Card>
	);
}

function PausedCard({ onResume }: { onResume: () => void }) {
	return (
		<NoticeCard contentClassName="flex flex-col gap-3">
			<p className="text-sm text-[var(--ds-text-muted)]">
				STRIKE monitoring paused.
			</p>
			<Button
				variant="secondary"
				size="sm"
				onClick={onResume}
				className="self-start"
			>
				Resume monitoring
			</Button>
		</NoticeCard>
	);
}

function PendingCard({ loading }: { loading: boolean }) {
	return (
		<NoticeCard>
			<p className="text-sm text-[var(--ds-text-muted)]">
				{loading
					? "Connecting to STRIKE…"
					: "STRIKE daemon unavailable — monitoring in safe mode."}
			</p>
		</NoticeCard>
	);
}

function VerdictHeader({
	band,
	relTs,
	absTs,
}: {
	band: RiskBand;
	relTs: string | null;
	absTs: string | null;
}) {
	return (
		<CardHeader>
			<div className="flex items-center gap-2">
				<StatusDot band={band} />
				<Eyebrow as="span" style={BAND_TEXT_STYLE[band]}>
					{BAND_LABEL[band]}
				</Eyebrow>
			</div>
			<div className="flex items-center gap-1.5">
				<span className="caption text-[var(--ds-text-muted)]">STRIKE</span>
				{relTs !== null && absTs !== null && (
					<span
						className="caption text-[var(--ds-text-muted)]"
						title={absTs}
						aria-label={`Last checked ${relTs}`}
					>
						· Last checked: {relTs}
					</span>
				)}
			</div>
		</CardHeader>
	);
}

function ProtectionLabels({
	live,
	labels,
}: {
	live: boolean;
	labels: string[];
}) {
	return (
		<div className="flex flex-col gap-0.5">
			<Eyebrow className="mb-1">
				{live ? "Protections" : "Protections monitored"}
			</Eyebrow>
			<div className="flex flex-wrap gap-x-3 gap-y-0.5">
				{labels.map((label) => (
					<span
						key={label}
						className="text-(length:--text-xs) text-[var(--ds-text-secondary)]"
					>
						{label}
					</span>
				))}
			</div>
		</div>
	);
}

function AdvancedToggle({
	open,
	onToggle,
}: {
	open: boolean;
	onToggle: () => void;
}) {
	return (
		<button
			type="button"
			onClick={onToggle}
			className={[
				"self-start flex items-center gap-1",
				"text-(length:--text-xs) text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)]",
				"transition-colors leading-none",
			].join(" ")}
			aria-expanded={open}
			aria-controls="strike-advanced-panel"
		>
			<span
				aria-hidden="true"
				style={{
					display: "inline-block",
					transform: open ? "rotate(90deg)" : "rotate(0deg)",
					transition: "transform 120ms ease",
					fontSize: "10px",
				}}
			>
				▶
			</span>
			{open ? "Hide details" : "Show details"}
		</button>
	);
}

function CheckRows({ liveChecks }: { liveChecks: StrikeCheck[] | null }) {
	return (
		<div
			className="flex flex-col gap-1.5"
			role="list"
			aria-label="Protection checks"
		>
			{liveChecks !== null ? (
				liveChecks.map((check) => (
					<div key={check.key} role="listitem" className="flex items-start gap-2">
						<CheckStatusIndicator status={check.status} />
						<div className="flex flex-col gap-0.5 min-w-0">
							<span className="text-(length:--text-xs) text-[var(--ds-text-primary)]">
								{check.label}
							</span>
							{check.status === "flagged" && check.detail && (
								<span className="text-[11px] text-[var(--ds-decision-ask)] leading-snug">
									{check.detail}
								</span>
							)}
						</div>
					</div>
				))
			) : (
				<>
					{STATIC_CATALOG.map((entry) => (
						<div
							key={entry.key}
							role="listitem"
							className="flex items-start gap-2"
						>
							<NeutralMonitorDot />
							<span className="text-(length:--text-xs) text-[var(--ds-text-secondary)]">
								{entry.label}
							</span>
						</div>
					))}
					<p className="text-[11px] text-[var(--ds-text-muted)] leading-snug mt-0.5">
						Per-check status available with the updated STRIKE daemon.
					</p>
				</>
			)}
		</div>
	);
}

function ScoreRow({ band, score }: { band: RiskBand; score: number }) {
	return (
		<div className="flex items-center gap-2">
			<span className="text-[11px] text-[var(--ds-text-muted)]">Score</span>
			<span
				className="text-(length:--text-xs) font-mono font-medium"
				style={BAND_TEXT_STYLE[band]}
			>
				<CountUp to={score} duration={0.6} />
			</span>
			<span
				className="text-[11px] text-[var(--ds-text-muted)]"
				aria-label={`Band: ${BAND_LABEL[band]}`}
			>
				· {BAND_LABEL[band]}
			</span>
		</div>
	);
}

function SignalItems({ signals, color }: { signals: string[]; color: string }) {
	return (
		<>
			{signals.map((signal, i) => (
				<li
					key={i}
					className="text-(length:--text-xs) text-[var(--ds-text-secondary)] flex items-start gap-1.5"
				>
					<span
						className="mt-[3px] shrink-0 w-1.5 h-1.5 rounded-full"
						style={{ background: color }}
						aria-hidden="true"
					/>
					{signal}
				</li>
			))}
		</>
	);
}

function SignalList({
	signals,
	color,
	showRationale,
}: {
	signals: string[];
	color: string;
	showRationale: boolean;
}) {
	if (showRationale) {
		return (
			<div className="flex flex-col gap-2">
				<p className="text-(length:--text-xs) font-medium text-[var(--ds-text-secondary)]">
					A coding plugin attempted to:
				</p>
				<ul className="flex flex-col gap-1.5" aria-label="Risk signals">
					<SignalItems signals={signals} color={color} />
				</ul>
			</div>
		);
	}
	if (signals.length === 0) return null;
	return (
		<ul className="flex flex-col gap-1.5" aria-label="Signals">
			<SignalItems signals={signals} color={color} />
		</ul>
	);
}

interface ContainFooterProps {
	selectedAction: ContainAction;
	setSelectedAction: (a: ContainAction) => void;
	containPending: boolean;
	containResult: ContainResult | null;
	onContain: () => void;
}

function ContainFooter({
	selectedAction,
	setSelectedAction,
	containPending,
	containResult,
	onContain,
}: ContainFooterProps) {
	const selectedMeta = CONTAIN_ACTIONS.find((a) => a.value === selectedAction);
	const isIrreversibleSelected = IRREVERSIBLE.has(selectedAction);
	return (
		<CardFooter>
			<div className="flex flex-col gap-2 w-full">
				<div className="flex items-center gap-2">
					<select
						value={selectedAction}
						onChange={(e) => setSelectedAction(e.target.value as ContainAction)}
						className={[
							"flex-1 text-[12px] rounded-[var(--ss-radius-sm)] border px-2 min-h-[var(--ss-row-h)]",
							"bg-[var(--ds-bg-subtle)] text-[var(--ds-text-primary)]",
							isIrreversibleSelected
								? "border-[var(--ds-decision-ask)]"
								: "border-[var(--ds-border-subtle)]",
						].join(" ")}
						aria-label="Containment action"
					>
						{CONTAIN_ACTIONS.map((a) => (
							<option key={a.value} value={a.value}>
								{a.label}
								{a.reversible ? "" : " (permanent)"}
							</option>
						))}
					</select>
					<Button
						variant="danger"
						size="sm"
						onClick={onContain}
						disabled={containPending}
						aria-busy={containPending}
					>
						{containPending ? "…" : "Contain"}
					</Button>
				</div>

				{containResult !== null && <ContainResultLine result={containResult} />}

				{isIrreversibleSelected && containResult === null && (
					<p className="text-[11px] text-[var(--ds-decision-ask)] leading-snug">
						{selectedMeta?.label} cannot be undone without operator
						intervention. A confirmation step is required.
					</p>
				)}
			</div>
		</CardFooter>
	);
}

function containResultText(result: ContainResult): string {
	if (result.message !== "") return result.message;
	return result.success ? "Action completed." : "No action taken.";
}

function ContainResultLine({ result }: { result: ContainResult }) {
	return (
		<p
			className={[
				"text-[11px] leading-snug",
				result.success
					? "text-[var(--ds-decision-allow)]"
					: "text-[var(--ds-text-muted)]",
			].join(" ")}
			role="status"
			aria-live="polite"
		>
			{containResultText(result)}
		</p>
	);
}

function ConfirmSheet({
	open,
	label,
	onClose,
	onConfirm,
}: {
	open: boolean;
	label: string | undefined;
	onClose: () => void;
	onConfirm: () => void;
}) {
	return (
		<Sheet
			open={open}
			onClose={onClose}
			title="Confirm Containment"
			size="sm"
			footer={
				<>
					<Button variant="ghost" size="sm" onClick={onClose}>
						Cancel
					</Button>
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ds-decision-block)">
							<Button variant="danger" size="sm" onClick={onConfirm}>
								Confirm
							</Button>
						</ClickSpark>
					</span>
				</>
			}
		>
			<div className="flex flex-col gap-4">
				<p className="text-sm text-[var(--ds-text-secondary)]">
					<strong>{label}</strong> cannot be undone without
					operator intervention. The target will be quarantined and any
					active sessions will be affected. Confirm to proceed.
				</p>
				<p className="text-[11px] text-[var(--ds-text-muted)]">
					Enforcement must be enabled for this to take effect. In
					observe-only mode the action is logged but not executed.
				</p>
			</div>
		</Sheet>
	);
}

interface AdvancedPanelProps {
	liveChecks: StrikeCheck[] | null;
	verdict: VerdictPayload;
	signals: string[];
	showRationale: boolean;
}

function AdvancedPanel({
	liveChecks,
	verdict,
	signals,
	showRationale,
}: AdvancedPanelProps) {
	const { band } = verdict;
	return (
		<div id="strike-advanced-panel" className="flex flex-col gap-3">
			<CheckRows liveChecks={liveChecks} />
			<ScoreRow band={band} score={verdict.score} />
			<SignalList
				signals={signals}
				color={BAND_COLOR[band]}
				showRationale={showRationale}
			/>
		</div>
	);
}

function useRelativeTicker(strikeEnabled: boolean) {
	const [, setTick] = useState(0);
	useEffect(() => {
		if (!strikeEnabled) return;
		const t = setInterval(() => setTick((n) => n + 1), 5_000);
		return () => clearInterval(t);
	}, [strikeEnabled]);
}

function resolveLiveChecks(verdict: VerdictPayload): StrikeCheck[] | null {
	return verdict.checks && verdict.checks.length > 0 ? verdict.checks : null;
}

interface VerdictViewProps {
	verdict: VerdictPayload;
	forensicsStatus: ForensicsStatus;
	activitySummary: ActivitySummary | null;
	advancedOpen: boolean;
	setAdvancedOpen: (f: (o: boolean) => boolean) => void;
	containment: ReturnType<typeof useContainment>;
}

function VerdictView({
	verdict,
	forensicsStatus,
	activitySummary,
	advancedOpen,
	setAdvancedOpen,
	containment,
}: VerdictViewProps) {
	const { band } = verdict;
	const signals = verdict.signals ?? [];
	const showContainFooter = band === "compromised" || band === "suspicious";
	const liveChecks = resolveLiveChecks(verdict);

	const protectionLabels: string[] =
		liveChecks !== null
			? liveChecks.map((c) => c.label)
			: STATIC_CATALOG.map((c) => c.label);

	const showRationale = showContainFooter && signals.length > 0;

	const selectedMeta = CONTAIN_ACTIONS.find(
		(a) => a.value === containment.selectedAction,
	);

	return (
		<>
			<VerdictAlertBorder active={band !== "safe"} color={BAND_COLOR[band]}>
			<Card>
				<VerdictHeader
					band={band}
					relTs={verdict.at ? relativeTime(verdict.at) : null}
					absTs={verdict.at ? absoluteTime(verdict.at) : null}
				/>

				<CardContent className="flex flex-col gap-3">
					<p className="text-sm text-[var(--ds-text-primary)]">
						{deriveWhyLine(band, liveChecks)}
					</p>

					<ActivitySummaryLine
						forensicsStatus={forensicsStatus}
						summary={activitySummary}
					/>

					<ProtectionLabels live={liveChecks !== null} labels={protectionLabels} />

					<AdvancedToggle
						open={advancedOpen}
						onToggle={() => setAdvancedOpen((o) => !o)}
					/>

					{advancedOpen && (
						<AdvancedPanel
							liveChecks={liveChecks}
							verdict={verdict}
							signals={signals}
							showRationale={showRationale}
						/>
					)}
				</CardContent>

				{showContainFooter && (
					<ContainFooter
						selectedAction={containment.selectedAction}
						setSelectedAction={containment.setSelectedAction}
						containPending={containment.containPending}
						containResult={containment.containResult}
						onContain={containment.handleContainClick}
					/>
				)}
			</Card>
			</VerdictAlertBorder>

			<ConfirmSheet
				open={containment.confirmOpen}
				label={selectedMeta?.label}
				onClose={() => containment.setConfirmOpen(false)}
				onConfirm={containment.handleConfirmed}
			/>
		</>
	);
}

export function StrikeVerdictCard() {
	const { features, setFeature } = useBuiltinFeatures();
	const strikeEnabled = features[STRIKE_FEATURE_ID] ?? true;

	const hold = useHeldCommits(isRouteSwitching);

	const { forensicsStatus, activitySummary } = useForensicsSummary(strikeEnabled, hold);

	const { state, setState, refresh } = useVerdictPoll(strikeEnabled, hold);

	const [advancedOpen, setAdvancedOpen] = useState(false);

	useRelativeTicker(strikeEnabled);

	const containment = useContainment(setState, refresh);

	if (state.status === "paused") {
		return <PausedCard onResume={() => setFeature(STRIKE_FEATURE_ID, true)} />;
	}
	if (
		state.status === "loading" ||
		state.status === "unavailable" ||
		!state.verdict
	) {
		return <PendingCard loading={state.status === "loading"} />;
	}

	return (
		<VerdictView
			verdict={state.verdict}
			forensicsStatus={forensicsStatus}
			activitySummary={activitySummary}
			advancedOpen={advancedOpen}
			setAdvancedOpen={setAdvancedOpen}
			containment={containment}
		/>
	);
}
