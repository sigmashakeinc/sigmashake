import { toneTextStyle } from "../components/ui/tone";
import { useCallback, useEffect, useState } from "react";
import { ClickSpark } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { Eyebrow } from "../components/ui/section-header";
import { Toggle } from "../components/ui/toggle";
import { csrfHeaders } from "../lib/csrf";
import { runInGovernedTerminal } from "../lib/terminalExec";
import { roleLimit, useCan } from "../lib/whoami";
import {
	formatUpdatedAt,
	masterSummary,
	parseSandboxGetPayload,
	providerStatusBadge,
	sandboxCommand,
	type SandboxGetPayload,
	type SandboxProvider,
} from "./sandboxModel";

function goToTerminalSession(sessionId: string) {
	history.pushState(null, "", `/terminal?session=${encodeURIComponent(sessionId)}`);
	window.dispatchEvent(new PopStateEvent("popstate"));
}

type PageStatus = "loading" | "ok" | "unavailable" | "network-error";

function Badge({ label, colorVar }: { label: string; colorVar: string }) {
	return (
		<span className="text-[11px] font-medium" style={toneTextStyle(colorVar)}>
			{label}
		</span>
	);
}

function HowTo({ steps }: { steps: string[] }) {
	const [open, setOpen] = useState(false);
	if (steps.length === 0) return null;
	return (
		<div className="mt-1">
			<button
				type="button"
				className="text-[11px] font-medium text-[var(--ds-link)] underline underline-offset-2"
				aria-expanded={open}
				onClick={() => setOpen((o) => !o)}
			>
				{open ? "Hide" : "How it's configured"}
			</button>
			{open && (
				<ol className="mt-1.5 flex flex-col gap-1 list-decimal list-inside">
					{steps.map((s) => (
						<li key={s} className="text-[11px] font-mono text-[var(--color-fg-3)]">
							{s}
						</li>
					))}
				</ol>
			)}
		</div>
	);
}

function ProviderMeta({ p }: { p: SandboxProvider }) {
	return (
		<>
			{p.detail && (
				<span className="text-[11px] text-[var(--color-fg-4)]">{p.detail}</span>
			)}
			{(p.mechanism || p.path || p.key) && (
				<span className="text-[11px] font-mono text-[var(--color-fg-4)] break-all">
					{p.mechanism}
					{p.path ? ` · ${p.path}` : ""}
					{p.key ? ` · ${p.key}` : ""}
				</span>
			)}
			{p.os_support && (
				<span className="text-[11px] text-[var(--color-fg-4)]">{p.os_support}</span>
			)}
		</>
	);
}

interface ProviderActionsProps {
	id: string;
	busy: boolean;
	canConfigure: boolean;
	canRevert: boolean;
	onConfigure: (id: string) => void;
	onRevert: (id: string) => void;
}

function ProviderActions({ id, busy, canConfigure, canRevert, onConfigure, onRevert }: ProviderActionsProps) {
	return (
		<div className="mt-1 flex items-center gap-2">
			<span title={canConfigure ? undefined : "Install this provider to configure its sandbox."}>
				<ClickSpark sparkColor="var(--ds-decision-allow)">
					<Button
						variant="secondary"
						size="sm"
						disabled={busy || !canConfigure}
						title={roleLimit("exec")}
						onClick={() => onConfigure(id)}
					>
						Configure sandbox
					</Button>
				</ClickSpark>
			</span>
			{canRevert && (
				<ClickSpark sparkColor="var(--ds-decision-ask)">
					<Button variant="ghost" size="sm" disabled={busy} title={roleLimit("exec")} onClick={() => onRevert(id)}>
						Revert
					</Button>
				</ClickSpark>
			)}
		</div>
	);
}

function ProviderCard({
	p,
	busy,
	onConfigure,
	onRevert,
}: {
	p: SandboxProvider;
	busy: boolean;
	onConfigure: (id: string) => void;
	onRevert: (id: string) => void;
}) {
	const badge = providerStatusBadge(p.status);
	const canConfigure = p.installed && p.status !== "unsupported";
	const canRevert = canConfigure && p.status === "configured";
	return (
		<div className="flex flex-col gap-1.5 py-3 border-b border-[var(--color-line-0)] last:border-0">
			<div className="flex items-center justify-between gap-3">
				<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
					{p.label}
				</span>
				<div className="flex items-center gap-2">
					<span className="text-[10px] uppercase text-[var(--color-fg-4)]">
						{p.installed ? "Installed" : "Not installed"}
					</span>
					<Badge label={badge.label} colorVar={badge.colorVar} />
				</div>
			</div>
			<ProviderMeta p={p} />
			<div className="flex items-center gap-3">
				<HowTo steps={p.how_to} />
				{p.docs_url && (
					<a
						href={p.docs_url}
						target="_blank"
						rel="noopener noreferrer"
						className="text-[11px] text-[var(--ds-link)] underline underline-offset-2"
					>
						Docs ↗
					</a>
				)}
			</div>
			<ProviderActions
				id={p.id}
				busy={busy}
				canConfigure={canConfigure}
				canRevert={canRevert}
				onConfigure={onConfigure}
				onRevert={onRevert}
			/>
		</div>
	);
}

interface SandboxLoad {
	status: PageStatus;
	httpStatus?: number;
	payload?: SandboxGetPayload;
}

async function loadSandbox(): Promise<SandboxLoad> {
	try {
		const res = await fetch("/api/json/security/sandbox");
		if (!res.ok) return { status: "unavailable", httpStatus: res.status };
		const body: unknown = await res.json().catch(() => null);
		const parsed = parseSandboxGetPayload(body);
		if (!parsed) return { status: "unavailable", httpStatus: res.status };
		return { status: "ok", payload: parsed };
	} catch {
		return { status: "network-error" };
	}
}

function useSandboxPosture() {
	const [status, setStatus] = useState<PageStatus>("loading");
	const [httpStatus, setHttpStatus] = useState<number | null>(null);
	const [payload, setPayload] = useState<SandboxGetPayload | null>(null);

	const load = useCallback(async () => {
		setStatus((prev) => (prev === "ok" ? prev : "loading"));
		const out = await loadSandbox();
		if (out.httpStatus !== undefined) setHttpStatus(out.httpStatus);
		if (out.payload) setPayload(out.payload);
		setStatus(out.status);
	}, []);

	useEffect(() => {
		void load();
	}, [load]);

	useEffect(() => {
		const onFocus = () => void load();
		window.addEventListener("focus", onFocus);
		return () => window.removeEventListener("focus", onFocus);
	}, [load]);

	return { status, httpStatus, payload, load };
}

function useGovernedSandboxActions() {
	const [execBusy, setExecBusy] = useState(false);
	const [execError, setExecError] = useState("");
	const canExec = useCan("exec");

	const runAndOpenTerminal = useCallback(async (command: string, title: string) => {
		if (!canExec) return;
		setExecBusy(true);
		setExecError("");
		const result = await runInGovernedTerminal(command, title, csrfHeaders());
		if (result.ok) {
			goToTerminalSession(result.sessionId);
			return;
		}
		setExecError(result.error);
		setExecBusy(false);
	}, [canExec]);

	const applyMaster = useCallback(
		(enabled: boolean) =>
			void runAndOpenTerminal(
				sandboxCommand(enabled),
				enabled ? "Sandbox: enable all providers" : "Sandbox: disable all providers",
			),
		[runAndOpenTerminal],
	);

	const configureProvider = useCallback(
		(id: string) =>
			void runAndOpenTerminal(sandboxCommand(true, id), `Sandbox: configure ${id}`),
		[runAndOpenTerminal],
	);

	const revertProvider = useCallback(
		(id: string) =>
			void runAndOpenTerminal(sandboxCommand(false, id), `Sandbox: revert ${id}`),
		[runAndOpenTerminal],
	);

	return { execBusy: execBusy || !canExec, execError, applyMaster, configureProvider, revertProvider };
}

function SandboxShell({
	children,
	className,
	status,
}: {
	children: React.ReactNode;
	className?: string;
	status?: PageStatus;
}) {
	return (
		<div
			role={status === "loading" ? "status" : undefined}
			aria-busy={status === "loading" ? "true" : undefined}
			className="flex flex-col gap-4 p-4 max-w-2xl"
		>
			<Card>
				<CardHeader>
					<Eyebrow>Sandbox</Eyebrow>
				</CardHeader>
				<CardContent className={className}>{children}</CardContent>
			</Card>
		</div>
	);
}

function stateNote(status: PageStatus, httpStatus: number | null): string {
	if (status === "loading") return "Loading sandbox posture…";
	if (status === "unavailable") {
		return `Sandbox posture unavailable (HTTP ${String(httpStatus ?? "?")}).`;
	}
	return "Could not reach the ssg daemon on this origin — is `ssg serve` running?";
}

type Master = SandboxGetPayload["master"];

function MasterCard({ master, execBusy, execError, onToggle }: { master: Master; execBusy: boolean; execError: string; onToggle: (enabled: boolean) => void }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>Sandbox</Eyebrow>
				<span className="caption text-[var(--color-fg-3)]">
					OS-level filesystem/network isolation for the shell commands your AI
					agents run — a sandboxed command can't touch files or hosts outside
					the workspace, even if a rule would otherwise allow it.
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-3">
				<div className="flex items-center justify-between gap-3">
					<div className="flex flex-col gap-0.5">
						<label
							htmlFor="sandbox-master-switch"
							className="text-[12px] font-medium text-[var(--color-fg-1)]"
						>
							Enable sandbox for all AI agents
						</label>
						<span className="text-[11px] text-[var(--color-fg-4)]">
							{masterSummary(master)} · {formatUpdatedAt(master.updated_at)}
						</span>
					</div>
					<Toggle
						id="sandbox-master-switch"
						checked={master.enabled}
						onChange={onToggle}
						disabled={execBusy}
						title={roleLimit("exec")}
						label="Enable sandbox for all AI agents"
					/>
				</div>
				{execError && (
					<Alert tone="critical">{execError}</Alert>
				)}
			</CardContent>
		</Card>
	);
}

interface ProvidersCardProps {
	providers: SandboxProvider[];
	busy: boolean;
	onConfigure: (id: string) => void;
	onRevert: (id: string) => void;
}

function ProvidersCard({ providers, busy, onConfigure, onRevert }: ProvidersCardProps) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>Providers</Eyebrow>
				<span className="caption text-[var(--color-fg-3)]">
					Per-client sandbox configuration
				</span>
			</CardHeader>
			<CardContent>
				{providers.length === 0 ? (
					<EmptyState title="No known providers detected." />
				) : (
					<div className="flex flex-col">
						{providers.map((p) => (
							<ProviderCard
								key={p.id}
								p={p}
								busy={busy}
								onConfigure={onConfigure}
								onRevert={onRevert}
							/>
						))}
					</div>
				)}
			</CardContent>
		</Card>
	);
}

const EMPTY_MASTER: Master = { enabled: false, updated_at: "", applied: 0, total: 0 };

interface EarlyViewInput {
	status: PageStatus;
	httpStatus: number | null;
	onRetry: () => void;
}

function sandboxEarlyView({ status, httpStatus, onRetry }: EarlyViewInput): React.ReactElement | null {
	if (status === "loading" || status === "unavailable" || status === "network-error") {
		return (
			<SandboxShell status={status} className="flex flex-col gap-3">
				<p className="text-[12px] text-[var(--color-fg-4)]">
					{stateNote(status, httpStatus)}
				</p>
				{status !== "loading" && (
					<Button variant="secondary" size="sm" onClick={onRetry}>
						Retry
					</Button>
				)}
			</SandboxShell>
		);
	}
	return null;
}

export function SandboxPage() {
	const posture = useSandboxPosture();
	const actions = useGovernedSandboxActions();
	const { status, httpStatus, payload } = posture;

	const early = sandboxEarlyView({
		status,
		httpStatus,
		onRetry: () => void posture.load(),
	});
	if (early) return early;

	const master = payload?.master ?? EMPTY_MASTER;
	const providers = payload?.providers ?? [];

	return (
		<div className="flex flex-col gap-4 p-4 max-w-2xl">
			<MasterCard
				master={master}
				execBusy={actions.execBusy}
				execError={actions.execError}
				onToggle={actions.applyMaster}
			/>
			<ProvidersCard
				providers={providers}
				busy={actions.execBusy}
				onConfigure={actions.configureProvider}
				onRevert={actions.revertProvider}
			/>
		</div>
	);
}
