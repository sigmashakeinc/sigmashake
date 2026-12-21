import { useEffect, useState } from "react";
import { ClickSpark, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button, buttonClass } from "../components/ui/button";
import { Card, CardContent } from "../components/ui/card";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { csrfHeaders } from "../lib/csrf";
import { readJsonBody } from "../lib/utils";
import { roleLimit, useCan } from "../lib/whoami";

interface DeviceFlowStart {
	flow_id: string;
	user_code: string;
	verification_uri: string;
	expires_in: number;
}

interface DevicePollResult {
	status?: "pending" | "complete" | "expired" | "error";
	ok?: boolean;
	error?: string;
	message?: string;
	session?: { login: string; avatar_url: string };
	interval?: number;
}

interface DeviceStartError {
	error: "not_configured" | string;
	message?: string;
	setup_steps?: string[];
}

type ConnectStatus = "idle" | "polling" | "done" | "error" | "not_configured";
type StartData = (DeviceFlowStart & { error?: string }) | DeviceStartError;

interface StartOutcome {
	status: ConnectStatus;
	message?: string;
	setupSteps?: string[];
	flow?: DeviceFlowStart;
}

function classifyStart(res: { ok: boolean; status: number }, data: StartData): StartOutcome {
	if (!res.ok) {
		const errData = data as DeviceStartError;
		if (errData.error === "not_configured") {
			return {
				status: "not_configured",
				setupSteps: errData.setup_steps ?? [],
				message: errData.message ?? "GitHub OAuth not configured.",
			};
		}
		return {
			status: "error",
			message: errData.message ?? errData.error ?? `HTTP ${res.status}`,
		};
	}
	if (!(data as DeviceFlowStart).flow_id) {
		return {
			status: "error",
			message: `HTTP ${res.status}: the answer is not a device flow`,
		};
	}
	return { status: "polling", flow: data as DeviceFlowStart };
}

function isDefinitivePollFailure(httpStatus: number, data: DevicePollResult): boolean {
	return (
		httpStatus === 501 ||
		data.ok === false ||
		(httpStatus >= 400 && httpStatus < 500)
	);
}

interface PollOutcome {
	status: "done" | "error";
	message: string;
}

function classifyPoll(httpStatus: number, data: DevicePollResult): PollOutcome | null {
	if (isDefinitivePollFailure(httpStatus, data)) {
		return {
			status: "error",
			message: data.message ?? data.error ?? `HTTP ${httpStatus}`,
		};
	}
	if (data.status === "complete") {
		const login = data.session?.login ?? "GitHub";
		return {
			status: "done",
			message: `connected as @${login} — you can now publish rulesets`,
		};
	}
	if (data.status === "expired" || data.status === "error") {
		return { status: "error", message: data.error ?? "Authentication failed" };
	}
	return null;
}

async function pollOnce(flowId: string): Promise<PollOutcome | null> {
	try {
		const res = await fetch(`/api/hub/device-poll?flow=${flowId}`, {
			headers: { Accept: "application/json" },
		});
		const data: DevicePollResult =
			(await readJsonBody<DevicePollResult>(res)) ?? {};
		return classifyPoll(res.status, data);
	} catch {
		return null;
	}
}

function useDevicePoll(
	status: ConnectStatus,
	flow: DeviceFlowStart | null,
	setStatus: (status: ConnectStatus) => void,
	setMessage: (message: string) => void,
) {
	useEffect(() => {
		if (status !== "polling" || !flow) return;

		const interval = setInterval(async () => {
			const outcome = await pollOnce(flow.flow_id);
			if (!outcome) return;
			clearInterval(interval);
			setStatus(outcome.status);
			setMessage(outcome.message);
		}, 3000);

		return () => clearInterval(interval);
	}, [status, flow, setStatus, setMessage]);
}

function SetupStepList({ steps }: { steps: string[] }) {
	return (
		<ol className="space-y-2">
			{steps.map((step, i) => (
				<li
					key={i}
					className="flex items-start gap-2.5 text-xs text-[var(--color-fg-1)]"
				>
					<span className="shrink-0 w-5 h-5 rounded-sm bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-strong)] text-[var(--color-fg-3)] text-[10px] font-mono flex items-center justify-center tabular-nums">
						{i + 1}
					</span>
					<span className="mt-0.5 leading-relaxed">
						{step.replace(/^\d+\.\s+/, "")}
					</span>
				</li>
			))}
		</ol>
	);
}

function NotConfiguredPanel({ message, setupSteps }: { message: string; setupSteps: string[] }) {
	return (
		<ElectricBorder color="var(--color-warning)" borderRadius={12}>
		<Card>
			<CardContent className="space-y-4">
				<Alert tone="warn" title="GitHub OAuth not configured">
					{message}
				</Alert>

				<div className="border-t border-[var(--color-line-0)] pt-4">
					<Eyebrow className="mb-3">setup steps</Eyebrow>
					<SetupStepList steps={setupSteps} />
				</div>

				<div className="bg-[var(--color-surface-0)] border border-[var(--color-line-1)] rounded-sm p-3">
					<Eyebrow className="mb-1.5">quick start</Eyebrow>
					<code className="text-[11px] text-[var(--color-brand-text)] font-mono">
						export SSG_GITHUB_CLIENT_ID=&lt;your-client-id&gt;
					</code>
					<p className="text-[11px] font-mono text-[var(--color-fg-3)] mt-1">
						then restart:{" "}
						<code className="text-[var(--color-fg-1)]">ssg serve</code>
					</p>
				</div>

				<a
					href="https://github.com/settings/applications/new"
					target="_blank"
					rel="noreferrer"
					className="inline-flex items-center gap-1.5 text-[11px] font-mono uppercase tracking-wider text-[var(--color-brand-text)] hover:underline"
				>
					create github oauth app →
				</a>
			</CardContent>
		</Card>
		</ElectricBorder>
	);
}

function IdlePanel({ loading, onStart }: { loading: boolean; onStart: () => void }) {
	const canAdmin = useCan("config_admin");
	return (
		<Card>
			<CardContent>
				<p className="text-[12px] text-[var(--color-fg-2)] mb-4 leading-relaxed">
					This uses GitHub's device authorization flow — no redirect URIs
					needed. You'll be shown a code to enter at github.com.
				</p>
				<span className="inline-block">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button onClick={onStart} disabled={loading || !canAdmin} title={roleLimit("config_admin")} variant="primary">
							{loading ? "starting…" : "connect with github"}
						</Button>
					</ClickSpark>
				</span>
			</CardContent>
		</Card>
	);
}

function PollingPanel({ flow }: { flow: DeviceFlowStart }) {
	return (
		<Card>
			<CardContent className="space-y-4">
				<div className="text-center">
					<Eyebrow className="mb-2">open this url in your browser</Eyebrow>
					<a
						href={flow.verification_uri}
						target="_blank"
						rel="noreferrer"
						className="text-sm text-[var(--color-brand-text)] hover:underline font-mono"
					>
						{flow.verification_uri}
					</a>
				</div>
				<div className="border border-[var(--color-line-1)] bg-[var(--color-surface-0)] rounded-sm py-5 text-center">
					<Eyebrow className="mb-3">enter this code</Eyebrow>
					<div className="text-4xl font-mono font-bold tracking-[0.3em] text-[var(--color-fg-0)]">
						{flow.user_code}
					</div>
				</div>
				<p className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] text-center flex items-center justify-center gap-2">
					<svg
						className="animate-spin"
						width="11"
						height="11"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2.5"
					>
						<path d="M21 12a9 9 0 1 1-6.219-8.56" />
					</svg>
					waiting for github authorization…
				</p>
			</CardContent>
		</Card>
	);
}

function DonePanel({ message }: { message: string }) {
	return (
		<Alert
			tone="success"
			action={
				<a
					href="/hub/publish"
					className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-brand-text)] hover:underline"
				>
					publish a ruleset →
				</a>
			}
		>
			<span className="font-mono text-xs">{message}</span>
		</Alert>
	);
}

function ErrorPanel({ message, onDismiss }: { message: string; onDismiss: () => void }) {
	return (
		<ElectricBorder color="var(--color-decision-block)" borderRadius={8}>
		<Alert
			tone="critical"
			action={
				<Button
					variant="ghost"
					size="sm"
					onClick={onDismiss}
					title="Dismiss this error and try connecting again"
				>
					← try again
				</Button>
			}
		>
			<span className="font-mono text-sm">{message}</span>
		</Alert>
		</ElectricBorder>
	);
}

function BackToHubHeader() {
	return (
		<div>
			<a
				href="/hub"
				className={buttonClass({
					variant: "ghost",
					size: "sm",
					className: "gap-1.5 font-mono uppercase tracking-wider",
				})}
			>
				<svg
					width="10"
					height="10"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
				>
					<polyline points="15 18 9 12 15 6" />
				</svg>
				back to hub
			</a>
			<SectionHeader level={1} title="Connect GitHub" className="mt-2" />
			<p className="text-[12px] text-[var(--color-fg-3)] mt-1 font-mono">
				authenticate with github to publish rulesets to the hub
			</p>
		</div>
	);
}

interface ConnectBodyProps {
	status: ConnectStatus;
	flow: DeviceFlowStart | null;
	message: string;
	setupSteps: string[];
	loading: boolean;
	onStart: () => void;
	onDismiss: () => void;
}

function ConnectBody(props: ConnectBodyProps) {
	const { status, flow, message } = props;
	return (
		<>
			{status === "not_configured" && (
				<NotConfiguredPanel message={message} setupSteps={props.setupSteps} />
			)}

			{status === "idle" && (
				<IdlePanel loading={props.loading} onStart={props.onStart} />
			)}

			{flow && status === "polling" && <PollingPanel flow={flow} />}

			{status === "done" && <DonePanel message={message} />}

			{status === "error" && message && (
				<ErrorPanel message={message} onDismiss={props.onDismiss} />
			)}
		</>
	);
}

export function HubConnectPage() {
	const [flow, setFlow] = useState<DeviceFlowStart | null>(null);
	const [status, setStatus] = useState<ConnectStatus>("idle");
	const [message, setMessage] = useState("");
	const [setupSteps, setSetupSteps] = useState<string[]>([]);
	const [loading, setLoading] = useState(false);

	function applyStart(outcome: StartOutcome) {
		if (outcome.flow) setFlow(outcome.flow);
		if (outcome.setupSteps) setSetupSteps(outcome.setupSteps);
		if (outcome.message !== undefined) setMessage(outcome.message);
		setStatus(outcome.status);
	}

	async function startFlow() {
		setLoading(true);
		setMessage("");
		try {
			const res = await fetch("/api/hub/device-start", {
				method: "POST",
				headers: { Accept: "application/json", ...csrfHeaders() },
			});
			const data = ((await readJsonBody<StartData>(res)) ?? {}) as StartData;
			applyStart(classifyStart(res, data));
		} catch (e) {
			setMessage(e instanceof Error ? e.message : "Failed to start");
			setStatus("error");
		} finally {
			setLoading(false);
		}
	}

	useDevicePoll(status, flow, setStatus, setMessage);

	return (
		<div className="max-w-lg mx-auto space-y-5">
			<BackToHubHeader />
			<ConnectBody
				status={status}
				flow={flow}
				message={message}
				setupSteps={setupSteps}
				loading={loading}
				onStart={startFlow}
				onDismiss={() => {
					setStatus("idle");
					setMessage("");
				}}
			/>
		</div>
	);
}
