import { useFetch } from "../hooks/useFetch";
import { setupProtection } from "../lib/setup-protection";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";

type Status = "ok" | "warn" | "fail" | "skip";

interface FilePresence {
	path: string;
	exists: boolean;
	size?: number;
	modified_at?: number;
}

interface ArtifactDetail extends FilePresence {
	ssg_wired: boolean;
}

interface AdapterSetup {
	id: string;
	detected: boolean;
	healthy: boolean;
	active: boolean;
	artifacts: ArtifactDetail[];
	status: Status;
}

interface HubInstall {
	id: string;
	version: string;
	hash: string;
	path: string;
	files: string[];
	installed_at: number;
	in_sync: boolean;
	drift_reason?: string;
}

interface SetupCheck {
	name: string;
	status: Status;
	detail: string;
	fix?: string;
}

interface SetupStatusResponse {
	version: string;
	generated_at: number;
	summary: {
		ok: number;
		warn: number;
		fail: number;
		skip: number;
		overall: Status;
	};
	cwd: string;
	home: string;
	credentials: {
		hosts_file: FilePresence;
	};
	daemon: {
		pid: number | null;
		alive: boolean;
		socket_path: string;
		socket_exists: boolean;
		pid_path: string;
	};
	dashboard: {
		pid: number | null;
		alive: boolean;
		pid_path: string;
	};
	native: { available: boolean };
	db: {
		path: string;
		rules: number;
		audit_rows: number;
		status: Status;
	};
	mcp: {
		status: "active" | "configured" | "inactive";
		recent_5min: number;
		total: number;
	};
	rules: {
		local_dir: string;
		local_count: number;
		global_dir: string;
		global_count: number;
	};
	init_files: FilePresence[];
	flight_log_dir: string;
	adapters: AdapterSetup[];
	active_adapter: string | null;
	hub: {
		pins_file: FilePresence;
		installs: HubInstall[];
		in_sync: number;
		drift: number;
	};
	checks: SetupCheck[];
}

function StatusDot({
	status,
	className = "",
}: {
	status: Status;
	className?: string;
}) {
	const bg =
		status === "ok"
			? "bg-[var(--color-decision-allow)]"
			: status === "warn"
				? "bg-[var(--color-decision-ask)]"
				: status === "fail"
					? "bg-[var(--color-decision-block)]"
					: "bg-[var(--color-fg-3)]";
	return <span className={`status-dot ${bg} ${className}`} />;
}

function StatusBadge({ status }: { status: Status }) {
	const cls =
		status === "ok"
			? "text-[var(--color-decision-allow)]"
			: status === "warn"
				? "text-[var(--color-decision-ask)]"
				: status === "fail"
					? "text-[var(--ds-text-primary)] underline decoration-[var(--color-decision-block)] decoration-2 underline-offset-2"
					: "text-[var(--color-fg-3)]";
	const label =
		status === "ok"
			? "OK"
			: status === "warn"
				? "Warn"
				: status === "fail"
					? "Fail"
					: "Skipped";
	return (
		<span
			className={`text-[10.5px] font-medium uppercase tracking-wide ${cls}`}
		>
			{label}
		</span>
	);
}

function fmtBytes(n: number | undefined): string {
	if (n === undefined) return "";
	if (n < 1024) return `${n} B`;
	if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
	return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

function fmtAge(ms: number | undefined): string {
	if (!ms) return "";
	const secs = Math.floor((Date.now() - ms) / 1000);
	if (secs < 60) return `${secs}s ago`;
	if (secs < 3600) return `${Math.floor(secs / 60)}m ago`;
	if (secs < 86400) return `${Math.floor(secs / 3600)}h ago`;
	return `${Math.floor(secs / 86400)}d ago`;
}

function shrinkHome(p: string, home: string): string {
	if (home && p.startsWith(`${home}/`)) return `~/${p.slice(home.length + 1)}`;
	if (p === home) return "~";
	return p;
}

function FileRow({
	file,
	home,
	wired,
}: {
	file: FilePresence;
	home: string;
	wired?: boolean;
}) {
	const status: Status = !file.exists
		? "skip"
		: wired === undefined
			? "ok"
			: wired
				? "ok"
				: "warn";
	return (
		<div className="flex items-center gap-2 py-1 border-b border-[var(--color-line-0)] last:border-0 text-[11.5px]">
			<StatusDot status={status} />
			<code
				className="flex-1 truncate text-[var(--color-fg-1)]"
				title={file.path}
			>
				{shrinkHome(file.path, home)}
			</code>
			{file.exists ? (
				<>
					<span className="text-[10.5px] text-[var(--color-fg-3)]">
						{fmtBytes(file.size)}
					</span>
					<span className="text-[10.5px] text-[var(--color-fg-3)] min-w-[60px] text-right">
						{fmtAge(file.modified_at)}
					</span>
					{wired === false && (
						<span
							className="text-[10px] font-medium uppercase tracking-wide text-[var(--color-decision-ask)]"
							title="File exists but does not appear to contain SSG wiring"
						>
							no ssg
						</span>
					)}
					{wired === true && (
						<span
							className="text-[10px] font-medium uppercase tracking-wide text-[var(--color-decision-allow)]"
							title="File contains SSG hook / MCP entries"
						>
							wired
						</span>
					)}
				</>
			) : (
				<span className="text-[10.5px] text-[var(--color-fg-3)]">missing</span>
			)}
		</div>
	);
}

function Section({
	title,
	status,
	children,
	hint,
}: {
	title: string;
	status?: Status;
	children: React.ReactNode;
	hint?: string;
}) {
	return (
		<Card className="p-4">
			<header className="flex items-center justify-between mb-3">
				<h2 className="text-[13px] font-semibold text-[var(--color-fg-0)] flex items-center gap-2">
					{status !== undefined && <StatusDot status={status} />}
					{title}
				</h2>
				{hint && (
					<span className="text-[10.5px] text-[var(--color-fg-3)]">{hint}</span>
				)}
			</header>
			<div>{children}</div>
		</Card>
	);
}

function KV({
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
			<span className="text-[var(--color-fg-3)] min-w-[110px]">{k}</span>
			<span
				className={`flex-1 text-[var(--color-fg-1)] ${mono ? "font-mono text-[11px]" : ""}`}
			>
				{v}
			</span>
		</div>
	);
}

const ADAPTER_LABELS: Record<string, string> = {
	"claude-code": "Claude Code",
	cursor: "Cursor",
	codex: "Codex",
	pi: "Pi Agent",
	antigravity: "Antigravity",
	copilot: "GitHub Copilot",
};

function ProtectionHero({
	protection,
}: {
	protection: ReturnType<typeof setupProtection>;
}) {
	const tone =
		protection.status === "protected"
			? "border-[color-mix(in_oklab,var(--color-decision-allow)_42%,transparent)] bg-[color-mix(in_oklab,var(--color-decision-allow)_10%,var(--color-surface-0))]"
			: protection.status === "attention"
				? "border-[color-mix(in_oklab,var(--color-decision-ask)_42%,transparent)] bg-[color-mix(in_oklab,var(--color-decision-ask)_10%,var(--color-surface-0))]"
				: "border-[color-mix(in_oklab,var(--color-decision-block)_42%,transparent)] bg-[color-mix(in_oklab,var(--color-decision-block)_10%,var(--color-surface-0))]";
	const dotStatus: Status =
		protection.status === "protected"
			? "ok"
			: protection.status === "attention"
				? "warn"
				: "fail";
	const heroBody = (
		<section
			className={`rounded-lg border p-4 flex flex-col gap-2 ${tone}`}
			data-tutorial="setup-protection"
		>
			<div className="flex items-center gap-2">
				<StatusDot status={dotStatus} className="!w-3 !h-3" />
				<span className="text-[10.5px] uppercase tracking-wide text-[var(--color-fg-3)]">
					{protection.label}
				</span>
			</div>
			<div className="text-(length:--text-md) font-semibold tracking-tight text-[var(--color-fg-0)]">
				{protection.title}
			</div>
			<p className="text-[12.5px] text-[var(--color-fg-2)] leading-relaxed max-w-[760px]">
				{protection.detail}
			</p>
			<p className="text-(length:--text-xs) text-[var(--color-fg-1)] leading-relaxed">
				<span className="text-[var(--color-fg-3)]">Next: </span>
				{protection.nextAction}
			</p>
		</section>
	);
	if (protection.status === "protected") return heroBody;
	return (
		<ElectricBorder
			color={protection.status === "attention" ? "var(--color-decision-ask)" : "var(--color-decision-block)"}
			borderRadius={8}
			className="!overflow-visible"
		>
			{heroBody}
		</ElectricBorder>
	);
}

function AdapterFlag({ on, onText, offText }: { on: boolean; onText: string; offText: string }) {
	return (
		<span
			className={
				on
					? "text-[var(--color-decision-allow)]"
					: "text-[var(--color-fg-3)]"
			}
		>
			{on ? onText : offText}
		</span>
	);
}

function AdapterCard({
	adapter,
	home,
}: {
	adapter: AdapterSetup;
	home: string;
}) {
	const label = ADAPTER_LABELS[adapter.id] ?? adapter.id;
	const wiredCount = adapter.artifacts.filter(
		(a) => a.exists && a.ssg_wired,
	).length;
	const presentCount = adapter.artifacts.filter((a) => a.exists).length;
	return (
		<Card className="p-3">
			<div className="flex items-center justify-between mb-2">
				<div className="flex items-center gap-2">
					<StatusDot status={adapter.status} />
					<span className="text-[12.5px] font-semibold text-[var(--color-fg-0)]">
						{label}
					</span>
					{adapter.active && (
						<Badge
							variant="blue"
							title="This is the adapter ssg is currently using at runtime"
						>
							Active
						</Badge>
					)}
				</div>
				<span className="text-[10px] text-[var(--color-fg-3)]">
					{wiredCount}/{adapter.artifacts.length} wired
				</span>
			</div>
			<div className="flex flex-wrap gap-2 mb-2 text-[10.5px]">
				<AdapterFlag on={adapter.detected} onText="● detected" offText="○ not detected" />
				<AdapterFlag on={adapter.healthy} onText="● binary healthy" offText="○ binary missing" />
				{presentCount === 0 && (
					<span className="text-[var(--color-fg-3)]">
						○ no config files on disk
					</span>
				)}
			</div>
			{adapter.artifacts.length > 0 && (
				<div className="border-t border-[var(--color-line-0)] pt-1">
					{adapter.artifacts.map((a) => (
						<FileRow
							key={a.path}
							file={a}
							home={home}
							wired={a.exists ? a.ssg_wired : undefined}
						/>
					))}
				</div>
			)}
			{adapter.status === "warn" && presentCount === 0 && (
				<div className="mt-2 text-[10.5px] text-[var(--color-fg-3)]">
					Wire it up with:{" "}
					<code className="font-mono text-[var(--color-fg-1)]">
						ssg init --client={adapter.id}
					</code>
				</div>
			)}
		</Card>
	);
}

const OVERALL_LABEL: Record<Status, string> = {
	ok: "Healthy",
	warn: "Needs attention",
	fail: "Broken",
	skip: "Skipped",
};

function SetupHeader({ version, onRefresh }: { version: string; onRefresh: () => void }) {
	return (
		<div className="flex items-end justify-between">
			<div>
				<h1 className="text-(length:--text-lg) font-semibold tracking-tight text-[var(--color-fg-0)] leading-tight">
					Setup Status
				</h1>
				<p className="text-[12.5px] text-[var(--color-fg-3)] mt-1 leading-relaxed">
					What <code className="font-mono">ssg init</code> wrote and whether
					every piece is wired up — account, hooks, MCP, native engine,
					daemon, rules, and hub packages.
				</p>
			</div>
			<div className="flex items-center gap-3">
				<span className="text-[11px] text-[var(--color-fg-3)]">
					ssg v{version}
				</span>
				<span className="shrink-0 inline-block">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button
							variant="secondary"
							size="sm"
							onClick={onRefresh}
							title="Refresh the setup status report"
						>
							Refresh
						</Button>
					</ClickSpark>
				</span>
			</div>
		</div>
	);
}

function SummaryCard({ summary, cwd, home }: { summary: SetupStatusResponse["summary"]; cwd: string; home: string }) {
	return (
		<Card
			data-tutorial="setup-summary"
			className="p-4 flex-row items-center gap-6"
		>
			<div className="flex items-center gap-2">
				<StatusDot status={summary.overall} className="!w-3 !h-3" />
				<div>
					<div className="text-[11px] uppercase tracking-wide text-[var(--color-fg-3)]">
						Overall
					</div>
					<div className="text-(length:--text-sm) font-semibold text-[var(--color-fg-0)]">
						{OVERALL_LABEL[summary.overall] ?? "Skipped"}
					</div>
				</div>
			</div>
			<div className="flex gap-4 text-(length:--text-xs)">
				<span className="text-[var(--color-decision-allow)]">
					● <CountUp to={summary.ok} duration={0.8} /> ok
				</span>
				<span className="text-[var(--color-decision-ask)]">
					● <CountUp to={summary.warn} duration={0.8} /> warn
				</span>
				{summary.fail > 0 && (
					<span className="text-[var(--ds-text-primary)] underline decoration-[var(--color-decision-block)] decoration-2 underline-offset-2">
						● <CountUp to={summary.fail} duration={0.8} /> fail
					</span>
				)}
				<span className="text-[var(--color-fg-3)]">
					○ <CountUp to={summary.skip} duration={0.8} /> skipped
				</span>
			</div>
			<div className="ml-auto text-right">
				<div className="text-[10.5px] uppercase tracking-wide text-[var(--color-fg-3)]">
					Working dir
				</div>
				<code className="text-[11px] text-[var(--color-fg-1)]" title={cwd}>
					{shrinkHome(cwd, home)}
				</code>
			</div>
		</Card>
	);
}

function CheckRow({ c }: { c: SetupCheck }) {
	return (
		<div className="flex items-start gap-3 py-1.5 border-b border-[var(--color-line-0)] last:border-0">
			<StatusDot status={c.status} className="mt-1" />
			<div className="flex-1 min-w-0">
				<div className="flex items-baseline gap-2">
					<span className="text-(length:--text-xs) font-medium text-[var(--color-fg-0)]">
						{c.name}
					</span>
					<StatusBadge status={c.status} />
				</div>
				<div className="text-[11px] text-[var(--color-fg-2)] mt-0.5 break-words">
					{c.detail}
				</div>
				{c.fix && (
					<div className="text-[11px] text-[var(--ds-link)] font-mono mt-0.5">
						→ {c.fix}
					</div>
				)}
			</div>
		</div>
	);
}

function ChecksSection({ checks }: { checks: SetupCheck[] }) {
	return (
		<Section title="Checks" hint={`${checks.length} probes`}>
			<div>
				{checks.map((c) => (
					<CheckRow key={c.name} c={c} />
				))}
			</div>
		</Section>
	);
}

function CredentialsSection({ credentials, home }: { credentials: SetupStatusResponse["credentials"]; home: string }) {
	return (
		<Section title="Credentials" status="ok">
			<div className="text-[10.5px] uppercase tracking-wide text-[var(--color-fg-3)] mb-1">
				Credential files
			</div>
			<FileRow file={credentials.hosts_file} home={home} />
		</Section>
	);
}

function daemonText(daemon: SetupStatusResponse["daemon"]): string {
	if (daemon.alive) return `running — PID ${daemon.pid}`;
	return daemon.pid
		? `stale — PID ${daemon.pid} in pidfile but process gone`
		: "not running";
}

function RuntimeSection({ daemon, dashboard, native }: Pick<SetupStatusResponse, "daemon" | "dashboard" | "native">) {
	return (
		<Section
			title="Runtime processes"
			status={daemon.alive && dashboard.alive ? "ok" : "warn"}
		>
			<KV k="Daemon (evald)" v={daemonText(daemon)} />
			<KV
				k="Daemon socket"
				v={daemon.socket_exists ? "present" : "missing"}
				mono
			/>
			<KV
				k="Dashboard (serve)"
				v={dashboard.alive ? `running — PID ${dashboard.pid}` : "not running"}
			/>
			<KV
				k="Native engine"
				v={
					native.available
						? "loaded — sub-ms eval available"
						: "unavailable — TypeScript fallback"
				}
			/>
		</Section>
	);
}

function mcpText(mcp: SetupStatusResponse["mcp"]): string {
	if (mcp.status === "active") {
		return `active — ${mcp.recent_5min.toLocaleString()} calls in last 5 min`;
	}
	return mcp.status === "configured"
		? `configured — ${mcp.total.toLocaleString()} historical calls, none recent`
		: "no MCP traffic recorded yet";
}

function DatabaseSection({ db, mcp, home }: Pick<SetupStatusResponse, "db" | "mcp" | "home">) {
	return (
		<Section title="Database & MCP" status={db.status}>
			<KV k="Rules in DB" v={db.rules.toLocaleString()} />
			<KV k="Audit log rows" v={db.audit_rows.toLocaleString()} />
			<KV k="DB path" v={shrinkHome(db.path, home)} mono />
			<div className="mt-2 pt-2 border-t border-[var(--color-line-0)]">
				<div className="text-[10.5px] uppercase tracking-wide text-[var(--color-fg-3)] mb-1">
					MCP server
				</div>
				<KV k="Status" v={mcpText(mcp)} />
				<KV k="All-time calls" v={mcp.total.toLocaleString()} />
			</div>
		</Section>
	);
}

function rulesFilesText(count: number): string {
	return `${count} .rules file${count === 1 ? "" : "s"}`;
}

function RulesDirsSection({ rules, home }: Pick<SetupStatusResponse, "rules" | "home">) {
	return (
		<Section
			title="Rules directories"
			status={rules.local_count > 0 ? "ok" : "warn"}
		>
			<KV k="Local" v={rulesFilesText(rules.local_count)} />
			<KV k="Local path" v={shrinkHome(rules.local_dir, home)} mono />
			<KV k="Global" v={rulesFilesText(rules.global_count)} />
			<KV k="Global path" v={shrinkHome(rules.global_dir, home)} mono />
		</Section>
	);
}

function InitFilesSection({ files, home }: { files: FilePresence[]; home: string }) {
	return (
		<Section
			title="Project init files"
			hint={`${files.filter((f) => f.exists).length}/${files.length} present`}
		>
			<div>
				{files.map((f) => (
					<FileRow key={f.path} file={f} home={home} />
				))}
			</div>
		</Section>
	);
}

function AdaptersSection({ adapters, activeAdapter, home }: { adapters: AdapterSetup[]; activeAdapter: string | null; home: string }) {
	return (
		<Section
			title="Adapters, hooks & MCP files"
			hint={
				activeAdapter
					? `Active: ${ADAPTER_LABELS[activeAdapter] ?? activeAdapter}`
					: "No active adapter"
			}
		>
			<div className="grid gap-3 sm:grid-cols-1 lg:grid-cols-2">
				{adapters.map((a) => (
					<AdapterCard key={a.id} adapter={a} home={home} />
				))}
			</div>
		</Section>
	);
}

function hubStatus(hub: SetupStatusResponse["hub"]): Status {
	if (hub.installs.length === 0) return "skip";
	return hub.drift === 0 ? "ok" : "warn";
}

function hubHint(hub: SetupStatusResponse["hub"]): string {
	if (hub.installs.length === 0) return "none installed";
	return `${hub.in_sync} in sync${hub.drift > 0 ? `, ${hub.drift} drift` : ""}`;
}

function HubInstallRow({ inst, home }: { inst: HubInstall; home: string }) {
	return (
		<div className="rounded-md border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-2 text-[11.5px]">
			<div className="flex items-center gap-2 mb-1">
				<StatusDot status={inst.in_sync ? "ok" : "warn"} />
				<span className="font-semibold text-[var(--color-fg-0)]">
					{inst.id}
				</span>
				<span className="text-[10.5px] text-[var(--color-fg-3)]">
					{inst.version}
				</span>
				<span className="ml-auto text-[10.5px] text-[var(--color-fg-3)]">
					{fmtAge(inst.installed_at)}
				</span>
			</div>
			<code
				className="block truncate text-[11px] text-[var(--color-fg-2)]"
				title={inst.path}
			>
				{shrinkHome(inst.path, home)}
			</code>
			{inst.files.length > 0 && (
				<div className="mt-1 flex flex-wrap gap-1">
					{inst.files.map((f) => (
						<span
							key={f}
							className="text-[10px] font-mono text-[var(--color-fg-2)] bg-[var(--color-surface-2)] border border-[var(--color-line-0)] rounded-sm px-1.5 py-0.5"
						>
							{f}
						</span>
					))}
				</div>
			)}
			{!inst.in_sync && inst.drift_reason && (
				<div className="mt-1 text-[10.5px] text-[var(--color-decision-ask)]">
					Drift: {inst.drift_reason}
				</div>
			)}
		</div>
	);
}

function HubSection({ hub, home }: { hub: SetupStatusResponse["hub"]; home: string }) {
	return (
		<Section
			title="Hub-installed rulesets"
			status={hubStatus(hub)}
			hint={hubHint(hub)}
		>
			<FileRow file={hub.pins_file} home={home} />
			{hub.installs.length === 0 ? (
				<p className="text-[11.5px] text-[var(--color-fg-3)] mt-2">
					Install rulesets from the Hub tab. Each install is recorded per
					project path in <code className="font-mono">hub-pins.json</code>.
				</p>
			) : (
				<div className="mt-2 space-y-2">
					{hub.installs.map((inst, i) => (
						<HubInstallRow key={`${inst.id}-${inst.path}-${i}`} inst={inst} home={home} />
					))}
				</div>
			)}
		</Section>
	);
}

function setupEarlyView(
	loading: boolean,
	error: string | null,
	data: SetupStatusResponse | null,
	onRetry: () => void,
): React.ReactElement | null {
	if (loading && !data) {
		return (
			<div
				role="status"
				aria-busy="true"
				className="py-12 text-center text-[var(--color-fg-3)] text-(length:--text-xs)"
			>
				Reading setup status…
			</div>
		);
	}
	if (error || !data) {
		return (
			<Card className="p-4 text-(length:--text-xs)">
				<p className="text-[var(--ds-text-primary)] border-l-2 border-l-[var(--color-decision-block)] pl-2 mb-2">
					Could not load /api/json/setup-status: {error ?? "no response"}
				</p>
				<Button
					variant="secondary"
					size="sm"
					onClick={onRetry}
					title="Retry loading the setup status"
				>
					Retry
				</Button>
			</Card>
		);
	}
	return null;
}

export function SetupStatusPage() {
	const { data, loading, error, refetch } = useFetch<SetupStatusResponse>(
		"/api/json/setup-status",
	);

	const early = setupEarlyView(loading, error, data, refetch);
	if (early) return early;
	if (!data) return null;

	const { summary, credentials, daemon, dashboard, native, db, mcp, rules } = data;
	const { init_files, adapters, hub, checks, home, cwd } = data;
	const protection = setupProtection({
		summary,
		daemon,
		dashboard,
		rules,
		active_adapter: data.active_adapter,
	});

	return (
		<div className="space-y-4">
			<SetupHeader version={data.version} onRefresh={refetch} />

			<ProtectionHero protection={protection} />

			<SummaryCard summary={summary} cwd={cwd} home={home} />

			<ChecksSection checks={checks} />

			<CredentialsSection credentials={credentials} home={home} />

			<RuntimeSection daemon={daemon} dashboard={dashboard} native={native} />

			<DatabaseSection db={db} mcp={mcp} home={home} />

			<RulesDirsSection rules={rules} home={home} />

			<InitFilesSection files={init_files} home={home} />

			<AdaptersSection adapters={adapters} activeAdapter={data.active_adapter} home={home} />

			<HubSection hub={hub} home={home} />
		</div>
	);
}
