import { toneTextStyle } from "../components/ui/tone";
import { ClickSpark, ElectricBorder } from "../components/bits";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { Toggle } from "../components/ui/toggle";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import {
	type AutostartFlow,
	type AutostartHealth,
	type AutostartStatus,
	useAutostart,
} from "../hooks/useAutostart";

const HEALTH_TONE: Record<AutostartHealth, string> = {
	healthy: "var(--ds-decision-allow)",
	degraded: "var(--ds-decision-ask)",
	disabled: "var(--color-fg-3)",
	unsupported: "var(--color-fg-3)",
};

const HEALTH_LABEL: Record<AutostartHealth, string> = {
	healthy: "Healthy",
	degraded: "Needs attention",
	disabled: "Disabled",
	unsupported: "Unsupported",
};

const MECHANISM_LABEL: Record<string, string> = {
	launchd: "launchd LaunchAgent (macOS)",
	systemd: "systemd user service (Linux)",
	schtasks: "Task Scheduler (Windows)",
	"registry-run": "Startup Run key (Windows, HKCU)",
	unsupported: "unsupported platform",
};

function Dot({ color, className = "" }: { color: string; className?: string }) {
	return (
		<span
			className={`status-dot ${className}`}
			style={{ background: color }}
			aria-hidden="true"
		/>
	);
}

function BoolCell({
	v,
	trueIsGood = true,
	neutral = false,
}: {
	v: boolean;
	trueIsGood?: boolean;
	neutral?: boolean;
}) {
	const good = trueIsGood ? v : !v;
	return (
		<span
			style={{
				color: neutral
					? "var(--color-fg-2)"
					: good
						? "var(--ds-decision-allow)"
						: "var(--ds-decision-ask)",
			}}
		>
			{v ? "yes" : "no"}
		</span>
	);
}

function Row({
	k,
	v,
	mono = false,
}: {
	k: string;
	v: React.ReactNode;
	mono?: boolean;
}) {
	return (
		<div className="flex items-baseline gap-3 py-1 text-[11.5px] border-b border-[var(--color-line-0)] last:border-0">
			<span className="text-[var(--color-fg-3)] min-w-[140px]">{k}</span>
			<span
				className={`flex-1 text-[var(--color-fg-1)] ${mono ? "font-mono text-[11px] break-all" : ""}`}
			>
				{v}
			</span>
		</div>
	);
}

function ApprovalPanel({
	flow,
	saving,
	confirmNative,
	approveDashboard,
	denyDashboard,
	cancel,
}: {
	flow: AutostartFlow;
	saving: boolean;
	confirmNative: () => void;
	approveDashboard: () => void;
	denyDashboard: () => void;
	cancel: () => void;
}) {
	if (flow.kind === "idle") return null;

	if (flow.kind === "native-confirm") {
		return (
			<Card className="p-4 border-[var(--ds-decision-ask)]">
				<div className="flex items-start gap-2 mb-3">
					<Dot color="var(--ds-decision-ask)" className="mt-1" />
					<div>
						<h2 className="text-[13px] font-semibold text-[var(--color-fg-0)]">
							Confirm system change
						</h2>
						<p className="text-(length:--text-xs) text-[var(--color-fg-2)] mt-1 leading-relaxed">
							{flow.env.prompt}
						</p>
						<p className="text-[10.5px] text-[var(--color-fg-3)] mt-1">
							Ask routing: native (in-app confirm)
						</p>
					</div>
				</div>
				<div className="flex gap-2">
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ds-decision-ask)">
							<Button
								onClick={confirmNative}
								disabled={saving}
								variant="primary" size="sm"
								title="Confirm this system change and apply the autostart setting"
							>
								{saving ? "Applying…" : "Confirm"}
							</Button>
						</ClickSpark>
					</span>
					<Button
						onClick={cancel}
						disabled={saving}
						variant="secondary" size="sm"
						title="Cancel — discard this pending change and return to idle"
					>
						Cancel
					</Button>
				</div>
			</Card>
		);
	}

	return (
		<Card className="p-4 border-[var(--ds-decision-log)]">
			<div className="flex items-start gap-2 mb-3">
				<Dot color="var(--ds-decision-log)" className="mt-1" />
				<div>
					<h2 className="text-[13px] font-semibold text-[var(--color-fg-0)]">
						Queued for approval
					</h2>
					<p className="text-(length:--text-xs) text-[var(--color-fg-2)] mt-1 leading-relaxed">
						{flow.env.prompt}
					</p>
					<p className="text-[10.5px] text-[var(--color-fg-3)] mt-1">
						Ask routing: dashboard — also visible on the{" "}
						<a
							href="/approvals"
							className="text-[var(--ds-link)] hover:underline"
						>
							Approvals
						</a>{" "}
						page. Approve there or here.
					</p>
				</div>
			</div>
			<div className="flex gap-2">
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--ds-decision-log)">
						<Button
							onClick={approveDashboard}
							disabled={saving}
							variant="primary" size="sm"
							title="Approve this queued autostart change from the dashboard"
						>
							{saving ? "Applying…" : "Approve"}
						</Button>
					</ClickSpark>
				</span>
				<Button
					onClick={denyDashboard}
					disabled={saving}
					variant="secondary" size="sm"
					title="Deny this queued autostart change and remove it from the approval queue"
				>
					Deny
				</Button>
			</div>
		</Card>
	);
}

function RepairNotice({
	status,
	saving,
	onRepair,
}: {
	status: AutostartStatus;
	saving: boolean;
	onRepair: () => void;
}) {
	const locked = useRoleDisabled("config_admin", saving);
	if (!status.enabled) return null;
	const drift = status.drift;
	const stopped = !status.running && !drift;
	if (!drift && !stopped) return null;
	return (
		<ElectricBorder borderRadius={12} color="var(--ds-decision-ask)">
			<Card className="p-4 border-[var(--ds-decision-ask)]">
				<div className="flex items-start gap-2">
					<Dot color="var(--ds-decision-ask)" className="mt-1" />
					<div className="flex-1">
						<h2 className="text-[13px] font-semibold text-[var(--color-fg-0)]">
							{drift ? "Autostart unit drifted" : "Service not running"}
						</h2>
						<p className="text-(length:--text-xs) text-[var(--color-fg-2)] mt-1 leading-relaxed">
							{drift
								? `The installed unit points at an ssg binary that no longer exists (${status.referencedBinary || "unknown"}). It will fail to launch at next login.`
								: "The autostart unit is installed but the daemon is not currently running."}{" "}
							Repair reinstalls/re-kicks the service.
						</p>
					</div>
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ds-decision-ask)">
							<Button
								onClick={onRepair}
								disabled={locked}
								variant="secondary" size="sm"
								title={roleLimit("config_admin", "Repair the autostart unit — reinstalls the service and corrects the binary path")}
							>
								{saving ? "Working…" : "Repair"}
							</Button>
						</ClickSpark>
					</span>
				</div>
			</Card>
		</ElectricBorder>
	);
}

type Autostart = ReturnType<typeof useAutostart>;
type PersistInfo = NonNullable<Autostart["status"]>;

function persistenceEarlyView(
	loading: boolean,
	error: string | null,
	status: Autostart["status"],
	refetch: () => void,
): React.ReactElement | null {
	if (loading && !status) {
		return (
			<div
				role="status"
				aria-busy="true"
				className="py-12 text-center text-[var(--color-fg-3)] text-(length:--text-xs)"
			>
				Reading persistence status…
			</div>
		);
	}
	if (error || !status) {
		return (
			<Card className="p-4 text-(length:--text-xs)">
				<p className="text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 mb-2">
					Could not load /api/json/autostart: {error ?? "no response"}
				</p>
				<Button
					onClick={refetch}
					variant="secondary" size="sm"
					title="Retry loading the persistence status from the daemon"
				>
					Retry
				</Button>
			</Card>
		);
	}
	return null;
}

function PersistenceHeader({ onRefresh }: { onRefresh: () => void }) {
	return (
		<div className="flex items-end justify-between">
			<div>
				<h1 className="text-(length:--text-lg) font-semibold tracking-tight text-[var(--color-fg-0)] leading-tight">
					Persistence
				</h1>
				<p className="text-[12.5px] text-[var(--color-fg-3)] mt-1 leading-relaxed">
					Make SigmaShake launch on startup and always run on the system. One
					OS-level service —{" "}
					<span className="font-mono">launchd</span> ·{" "}
					<span className="font-mono">systemd</span> ·{" "}
					<span className="font-mono">Task&nbsp;Scheduler</span> — managed from
					here or via <code className="font-mono">ssg autostart</code>.
				</p>
			</div>
			<Button
				onClick={onRefresh}
				variant="secondary" size="sm"
				title="Refresh persistence status from the daemon"
			>
				Refresh
			</Button>
		</div>
	);
}

function UnsupportedCard({ platform }: { platform: string }) {
	return (
		<Card className="p-4 text-(length:--text-xs)">
			<div className="flex items-center gap-2">
				<Dot color="var(--color-fg-3)" />
				<span className="text-[var(--color-fg-1)]">
					Autostart is not supported on this platform (
					<span className="font-mono">{platform}</span>). Start the
					daemon manually with{" "}
					<code className="font-mono">ssg daemon</code>.
				</span>
			</div>
		</Card>
	);
}

export function HeroToggle({ status, busy, onToggle }: { status: PersistInfo; busy: boolean; onToggle: (next: boolean) => void }) {
	const locked = useRoleDisabled("config_admin", busy);
	return (
		<Card className="p-4 flex-row items-center gap-4">
			<Toggle
				checked={status.enabled}
				onChange={onToggle}
				disabled={locked}
				title={roleLimit("config_admin")}
				size="md"
				tone="brand"
				label="Launch on startup and always run"
			/>
			<div className="flex-1">
				<div className="text-(length:--text-sm) font-semibold text-[var(--color-fg-0)]">
					Launch on startup &amp; always running
				</div>
				<div className="text-[11.5px] text-[var(--color-fg-3)] mt-0.5">
					{MECHANISM_LABEL[status.mechanism] ?? status.mechanism}
					{status.enabled ? " · installed" : " · not installed"}
				</div>
			</div>
			<div className="flex items-center gap-2">
				<Dot color={HEALTH_TONE[status.health]} className="!w-3 !h-3" />
				<span
					className="text-(length:--text-xs) font-semibold"
					style={toneTextStyle(HEALTH_TONE[status.health])}
				>
					{HEALTH_LABEL[status.health]}
				</span>
			</div>
		</Card>
	);
}

function ServiceStatusCard({ status }: { status: PersistInfo }) {
	return (
		<Card className="p-4">
			<header className="flex items-center justify-between mb-3">
				<h2 className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Service status
				</h2>
				<span className="text-[10.5px] text-[var(--color-fg-3)]">
					{status.platform}
				</span>
			</header>
			<Row k="Health" v={HEALTH_LABEL[status.health]} />
			<Row k="Installed" v={<BoolCell v={status.enabled} />} />
			<Row
				k="Loaded"
				v={
					<BoolCell
						v={status.loaded}
						neutral={status.running && !status.loaded}
					/>
				}
			/>
			<Row k="Running" v={<BoolCell v={status.running} />} />
			<Row
				k="Binary drift"
				v={<BoolCell v={status.drift} trueIsGood={false} />}
			/>
			<Row
				k="Mechanism"
				v={MECHANISM_LABEL[status.mechanism] ?? status.mechanism}
			/>
			<Row
				k="Ask routing"
				v={
					status.askMode === "dashboard"
						? "dashboard (/approvals queue)"
						: "native (in-app confirm)"
				}
			/>
			<Row k="Unit" v={status.unitPath || "—"} mono />
			{status.referencedBinary && (
				<Row k="Installed binary" v={status.referencedBinary} mono />
			)}
			{status.resolvedBinary && (
				<Row k="Current binary" v={status.resolvedBinary} mono />
			)}
			<Row k="Detail" v={status.message} />
		</Card>
	);
}

export function PersistencePage() {
	const {
		status,
		loading,
		error,
		saving,
		flow,
		begin,
		confirmNative,
		approveDashboard,
		denyDashboard,
		cancel,
		refetch,
	} = useAutostart();

	const early = persistenceEarlyView(loading, error, status, refetch);
	if (early) return early;
	if (!status) return null;

	const unsupported = status.mechanism === "unsupported";
	const busy = saving || flow.kind !== "idle";

	return (
		<div className="space-y-4">
			<PersistenceHeader onRefresh={refetch} />

			{unsupported ? (
				<UnsupportedCard platform={status.platform} />
			) : (
				<>
					<HeroToggle
						status={status}
						busy={busy}
						onToggle={(next) => begin(next ? "enable" : "disable")}
					/>

					<ApprovalPanel
						flow={flow}
						saving={saving}
						confirmNative={confirmNative}
						approveDashboard={approveDashboard}
						denyDashboard={denyDashboard}
						cancel={cancel}
					/>

					<RepairNotice
						status={status}
						saving={saving}
						onRepair={() => begin("repair")}
					/>

					<ServiceStatusCard status={status} />
				</>
			)}
		</div>
	);
}
