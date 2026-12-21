import { type CSSProperties, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AgentToggles } from "../components/AgentToggles";
import {
	ClickSpark,
	CountUp,
	ElectricBorder,
} from "../components/bits";
import { FolderBrowser } from "../components/FolderBrowser";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import {
	Card,
	ListGroup,
	ListRow,
	ListRowButton,
} from "../components/ui/card";
import { Checkbox } from "../components/ui/check";
import { CodeBlock } from "../components/ui/code-block";
import { EmptyState } from "../components/ui/empty-state";
import { FieldError, Input } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import { Sheet } from "../components/ui/sheet";
import { Tabs } from "../components/ui/tabs";
import type {
	AdaptersResponse,
	AgentDto,
	InstallAdapterResult,
	InstallStep,
	RecentProjectsResponse,
	SetActiveAdapterResult,
} from "../data/agentMeta";
import { useFetch } from "../hooks/useFetch";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJson, readJsonAny } from "../lib/utils";
import { roleLimit, useRoleDisabled } from "../lib/whoami";

const SVG_NS = "http://www.w3.org/2000/svg";
type Filter = "all" | "detected" | "available";

function AgentGlyph({ markup, size = 22 }: { markup: string; size?: number }) {
	const ref = useRef<SVGSVGElement | null>(null);
	useEffect(() => {
		const svg = ref.current;
		if (!svg) return;
		while (svg.firstChild) svg.removeChild(svg.firstChild);
		const wrapper = `<svg xmlns="${SVG_NS}">${markup}</svg>`;
		const parsed = new DOMParser().parseFromString(wrapper, "image/svg+xml");
		const root = parsed.documentElement;
		for (const child of Array.from(root.childNodes)) {
			svg.appendChild(svg.ownerDocument.importNode(child, true));
		}
	}, [markup]);
	return (
		<svg
			ref={ref}
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.7"
			strokeLinecap="round"
			strokeLinejoin="round"
			width={size}
			height={size}
			aria-hidden="true"
		/>
	);
}

function AgentIcon({ a, size = 40 }: { a: AgentDto; size?: number }) {
	return (
		<div
			className="agent-card-icon shrink-0"
			style={{
				width: size,
				height: size,
				color: a.accent,
				background: `color-mix(in oklab, ${a.accent} 16%, var(--color-surface-2))`,
				borderColor: `color-mix(in oklab, ${a.accent} 38%, var(--color-line-1))`,
			}}
		>
			<AgentGlyph markup={a.glyph} size={Math.round(size * 0.55)} />
		</div>
	);
}

function AccentBadge({
	a,
	fill,
	edge,
	title,
	children,
}: {
	a: AgentDto;
	fill: number;
	edge: number;
	title?: string;
	children: ReactNode;
}) {
	return (
		<Badge
			{...(title === undefined ? {} : { title })}
			style={{
				background: `color-mix(in oklab, ${a.accent} ${fill}%, var(--ds-bg-surface))`,
				borderColor: `color-mix(in oklab, ${a.accent} ${edge}%, transparent)`,
			}}
		>
			{children}
		</Badge>
	);
}

function StatusPill({ a }: { a: AgentDto }) {
	if (a.active) {
		return (
			<AccentBadge a={a} fill={16} edge={38}>
				Active
			</AccentBadge>
		);
	}
	if (a.detected) {
		return <Badge variant="success">Detected</Badge>;
	}
	if (a.recommended) {
		return (
			<AccentBadge a={a} fill={12} edge={30}>
				Recommended
			</AccentBadge>
		);
	}
	return null;
}

function ChevronRight() {
	return (
		<svg
			className="ml-auto shrink-0 text-[var(--ds-text-muted)]"
			viewBox="0 0 16 16"
			width="14"
			height="14"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<path d="M5 3l5 5-5 5" />
		</svg>
	);
}

function CopyButton({ text }: { text: string }) {
	const [copied, setCopied] = useState(false);
	return (
		<Button
			variant="secondary"
			size="sm"
			onClick={() => {
				void navigator.clipboard.writeText(text);
				setCopied(true);
				after(1500, () => setCopied(false));
			}}
			aria-label={copied ? "Copied" : "Copy"}
			title={copied ? "Copied to clipboard!" : "Copy command to clipboard"}
		>
			{copied ? "Copied ✓" : "Copy"}
		</Button>
	);
}

function shortenPath(p: string, home: string | null): string {
	if (home && p.startsWith(home)) return `~${p.slice(home.length)}`;
	return p;
}

function ToggleDisclosure({
	agentId,
	projectDir,
}: {
	agentId: string;
	projectDir: string;
}) {
	const [open, setOpen] = useState(false);

	return (
		<Card className="mb-4">
			<Button
				variant="ghost"
				onClick={() => setOpen((v) => !v)}
				className="w-full justify-between rounded-none text-left"
				aria-expanded={open}
				title={open ? "Collapse hooks & MCP configuration" : "Expand hooks & MCP configuration"}
			>
				<span className="text-[12.5px] font-medium">
					Configure hooks &amp; MCP
				</span>
				<svg
					viewBox="0 0 16 16"
					width="13"
					height="13"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					strokeLinecap="round"
					strokeLinejoin="round"
					style={{
						color: "var(--ds-text-secondary)",
						transform: open ? "rotate(90deg)" : "rotate(0deg)",
						transition: "transform 0.15s",
						flexShrink: 0,
					}}
					aria-hidden="true"
				>
					<path d="M5 3l5 5-5 5" />
				</svg>
			</Button>
			<div
				className="agent-toggles-body"
				data-open={open ? "true" : "false"}
				style={{
					borderTop: open ? "1px solid var(--ds-border-subtle)" : "none",
				}}
			>
				<div style={{ padding: "14px 14px 16px" }}>
					<AgentToggles agentId={agentId} projectDir={projectDir} />
				</div>
			</div>
		</Card>
	);
}

interface AgentDetailSheetProps {
	agent: AgentDto;
	ctx: AdaptersResponse["context"];
	onClose: () => void;
	onInstalled: () => void;
}

type PickDirAnswer =
	| { ok: true; path: string }
	| { ok: false; reason: string; error: string };

function usePickDir(setProjectDir: (dir: string) => void) {
	const [picking, setPicking] = useState(false);
	const [pickError, setPickError] = useState<string | null>(null);
	const [browserOpen, setBrowserOpen] = useState(false);

	async function runPickDir() {
		setPicking(true);
		setPickError(null);
		try {
			const res = await fetch("/api/json/pick-dir", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
			});
			const data = await readJsonAny<PickDirAnswer>(res);
			if (data.ok) {
				setProjectDir(data.path);
			} else if (data.reason === "user_cancelled") {
			} else {
				setBrowserOpen(true);
			}
		} catch (e) {
			setPickError(errorText(e));
		} finally {
			setPicking(false);
		}
	}

	return { picking, pickError, browserOpen, setBrowserOpen, runPickDir };
}

function errorText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

type Recents = RecentProjectsResponse["recents"];

function useRecentProjects(
	projectDir: string,
	setProjectDir: (dir: string) => void,
) {
	const [recents, setRecents] = useState<Recents>([]);

	useEffect(() => {
		let cancelled = false;
		void fetch("/api/json/adapters/recent")
			.then((r) => readJson<RecentProjectsResponse>(r))
			.then((data) => {
				if (cancelled) return;
				setRecents(data.recents ?? []);
				if (!projectDir && data.recents && data.recents.length > 0) {
					setProjectDir(data.recents[0]?.path);
				}
			})
			.catch(() => {
			});
		return () => {
			cancelled = true;
		};
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [projectDir]);

	return { recents, setRecents };
}

function useAdapterInstall(
	agent: AgentDto,
	projectDir: string,
	onInstalled: () => void,
	setRecents: (recents: Recents) => void,
) {
	const [installing, setInstalling] = useState(false);
	const [result, setResult] = useState<InstallAdapterResult | null>(null);
	const [showRawLog, setShowRawLog] = useState(false);

	async function runInstall() {
		if (!projectDir.trim()) return;
		setInstalling(true);
		setResult(null);
		setShowRawLog(false);
		try {
			const res = await fetch("/api/json/adapters/install", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ adapter: agent.id, projectDir }),
			});
			const data = await readJsonAny<InstallAdapterResult>(res);
			setResult(data);
			if (data.ok) {
				onInstalled();
				void fetch("/api/json/adapters/recent")
					.then((r) => readJson<RecentProjectsResponse>(r))
					.then((d) => setRecents(d.recents ?? []))
					.catch(() => {});
			}
		} catch (e) {
			setResult({
				ok: false,
				exitCode: -1,
				adapter: agent.id,
				projectDir,
				stdout: "",
				stderr: "",
				error: errorText(e),
			});
		} finally {
			setInstalling(false);
		}
	}

	return { installing, result, showRawLog, setShowRawLog, runInstall };
}

function useAdapterPin(onInstalled: () => void) {
	const [pinning, setPinning] = useState(false);
	const [pinError, setPinError] = useState<string | null>(null);

	async function pinAgent(target: string | null) {
		setPinning(true);
		setPinError(null);
		try {
			const res = await fetch("/api/json/adapters/active", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ adapter: target }),
			});
			const data = await readJsonAny<SetActiveAdapterResult>(res);
			if (!data.ok) {
				setPinError(data.error ?? "Failed to pin adapter.");
			} else {
				onInstalled();
			}
		} catch (e) {
			setPinError(errorText(e));
		} finally {
			setPinning(false);
		}
	}

	return { pinning, pinError, pinAgent };
}

function installButtonLabel(installing: boolean, projectDir: string): string {
	if (installing) return "Connecting…";
	return projectDir.trim() ? "Connect this project" : "Pick a project directory";
}

function pinButtonLabel(pinning: boolean, pinned: boolean): string {
	if (pinning) return "Saving…";
	return pinned ? "Pinned ✓" : "Set as my agent";
}

interface SheetFooterProps {
	agent: AgentDto;
	installing: boolean;
	pinning: boolean;
	projectDir: string;
	onInstall: () => void;
	onPin: () => void;
}

function SheetFooter({ agent, installing, pinning, projectDir, onInstall, onPin }: SheetFooterProps) {
	const installDisabled = installing || !projectDir.trim();
	const pinDisabled = pinning || agent.pinned;
	const installLocked = useRoleDisabled("config_admin", installDisabled);
	const pinLocked = useRoleDisabled("config_admin", pinDisabled);
	return (
		<>
			<Button
				variant="secondary"
				disabled={installLocked}
				onClick={onInstall}
				title={roleLimit("config_admin", "Run `ssg init --client` in the chosen project directory.")}
			>
				{installButtonLabel(installing, projectDir)}
			</Button>
			<span className="inline-block">
				<ClickSpark sparkColor={agent.accent}>
					<Button
						variant="primary"
						disabled={pinLocked}
						onClick={onPin}
						style={{
							["--tone" as string]: agent.accent,
						}}
						title={roleLimit(
							"config_admin",
							agent.pinned
								? "Already pinned as your default agent."
								: `Pin ${agent.displayName} as the default — overrides auto-detection across SSG.`,
						)}
					>
						{pinButtonLabel(pinning, agent.pinned)}
					</Button>
				</ClickSpark>
			</span>
		</>
	);
}

interface SheetHeaderProps {
	agent: AgentDto;
	pinning: boolean;
	pinError: string | null;
	onUnpin: () => void;
}

function AgentSheetHeader({ agent, pinning, pinError, onUnpin }: SheetHeaderProps) {
	const unpinLocked = useRoleDisabled("config_admin", pinning);
	return (
		<div className="flex items-start gap-4 mb-4">
			<AgentIcon a={agent} size={56} />
			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 flex-wrap mb-1.5">
					<StatusPill a={agent} />
					{agent.pinned && (
						<AccentBadge
							a={agent}
							fill={14}
							edge={36}
							title="You pinned this agent as your default."
						>
							Pinned
						</AccentBadge>
					)}
					{agent.healthy && !agent.active && (
						<Badge variant="green">healthy</Badge>
					)}
				</div>
				<p className="text-[13px] text-[var(--color-fg-1)] leading-relaxed">
					{agent.tagline}
				</p>
				{agent.pinned && (
					<Button
						variant="ghost"
						size="sm"
						disabled={unpinLocked}
						onClick={onUnpin}
						className="mt-2 font-mono text-[11px]"
						title={roleLimit("config_admin", "Remove the manual pin — SSG will auto-detect the active agent again.")}
					>
						{pinning ? "unpinning…" : "unpin & return to auto-detect"}
					</Button>
				)}
				{pinError && (
					<FieldError className="mt-2 font-mono">{pinError}</FieldError>
				)}
			</div>
		</div>
	);
}

function RecentProjectButtons({ recents, projectDir, home, onPick }: { recents: Recents; projectDir: string; home: string | null; onPick: (path: string) => void }) {
	if (recents.length === 0) return null;
	return (
		<div className="mt-3">
			<Eyebrow className="mb-2">Recent</Eyebrow>
			<div className="flex flex-wrap gap-1.5">
				{recents.map((r) => (
					<Button
						key={r.path}
						variant={projectDir === r.path ? "primary" : "outline"}
						size="sm"
						onClick={() => onPick(r.path)}
						className="font-mono text-[11px]"
						title={r.path}
					>
						{shortenPath(r.path, home)}
					</Button>
				))}
			</div>
		</div>
	);
}

interface ProjectDirSectionProps {
	projectDir: string;
	setProjectDir: (dir: string) => void;
	home: string | null;
	recents: Recents;
	pick: ReturnType<typeof usePickDir>;
}

function ProjectDirSection({ projectDir, setProjectDir, home, recents, pick }: ProjectDirSectionProps) {
	const pickLocked = useRoleDisabled("config_admin", pick.picking);
	return (
		<>
			<Eyebrow className="mb-2 px-1.5">Install target</Eyebrow>
			<ListGroup className="mb-4">
				<ListRow onClick={(e) => e.preventDefault()}>
					<div className="flex-1 min-w-0">
						<p className="text-[12.5px] font-medium text-[var(--color-fg-1)]">
							Project directory
						</p>
						<p className="text-[11px] font-mono text-[var(--color-fg-3)] mt-0.5 truncate">
							{projectDir.trim()
								? shortenPath(projectDir, home)
								: "Type a path or pick from below."}
						</p>
					</div>
				</ListRow>
				<div className="border-t border-[var(--ds-line-faint)] px-3.5 py-2.5">
					<div className="flex items-center gap-2">
						<Input
							value={projectDir}
							onChange={(e) => setProjectDir(e.target.value)}
							spellCheck={false}
							placeholder="Click Browse… or paste a path"
							aria-label="Project directory path"
							className="flex-1 font-mono text-xs"
						/>
						<Button
							variant="secondary"
							onClick={() => void pick.runPickDir()}
							disabled={pickLocked}
							title={roleLimit("config_admin", "Open the system folder picker.")}
						>
							{pick.picking ? "Opening…" : "Browse…"}
						</Button>
					</div>
					{pick.pickError && (
						<FieldError className="mt-2 font-mono">{pick.pickError}</FieldError>
					)}
					<FolderBrowser
						open={pick.browserOpen}
						title="Choose a project folder"
						initialPath={projectDir}
						onSelect={(path) => {
							setProjectDir(path);
							pick.setBrowserOpen(false);
						}}
						onClose={() => pick.setBrowserOpen(false)}
					/>
					<RecentProjectButtons
						recents={recents}
						projectDir={projectDir}
						home={home}
						onPick={setProjectDir}
					/>
				</div>
			</ListGroup>
		</>
	);
}

function rawLogText(result: InstallAdapterResult): string {
	if (result.error) {
		return `${result.error}${result.detail ? `\n${result.detail}` : ""}`;
	}
	return (
		[result.stdout, result.stderr].filter(Boolean).join("\n") ||
		`Exit code: ${result.exitCode}`
	);
}

function InstallLogToggle({ result, showRawLog, onToggle }: { result: InstallAdapterResult; showRawLog: boolean; onToggle: () => void }) {
	if (!(result.stdout || result.stderr || result.error)) return null;
	return (
		<div className="mt-3">
			<Button
				variant="ghost"
				size="sm"
				className="font-mono text-[11px]"
				onClick={onToggle}
				title={showRawLog ? "Collapse the full install log" : "Expand the full install log (stdout, stderr, exit code)"}
			>
				{showRawLog ? "▾ Hide full log" : "▸ Show full log"}
			</Button>
			{showRawLog && (
				<CodeBlock className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all text-[11px]">
					{rawLogText(result)}
				</CodeBlock>
			)}
		</div>
	);
}

function InstallResultSection({ result, showRawLog, onToggle }: { result: InstallAdapterResult | null; showRawLog: boolean; onToggle: () => void }) {
	if (!result) return null;
	return (
		<>
			<Eyebrow className="mb-2 px-1.5">
				{result.ok ? "Setup complete" : "Setup failed"}
			</Eyebrow>
			<InstallChecklist result={result} />
			<InstallLogToggle result={result} showRawLog={showRawLog} onToggle={onToggle} />
		</>
	);
}

function AgentDetailSheet({
	agent,
	ctx,
	onClose,
	onInstalled,
}: AgentDetailSheetProps) {
	const [projectDir, setProjectDir] = useState("");
	const pick = usePickDir(setProjectDir);
	const { recents, setRecents } = useRecentProjects(projectDir, setProjectDir);
	const install = useAdapterInstall(agent, projectDir, onInstalled, setRecents);
	const { pinning, pinError, pinAgent } = useAdapterPin(onInstalled);
	const installCommand = `ssg init --client=${agent.id}`;

	return (
		<Sheet
			open
			onClose={onClose}
			title={agent.displayName}
			subtitle={agent.vendor}
			size="md"
			footer={
				<SheetFooter
					agent={agent}
					installing={install.installing}
					pinning={pinning}
					projectDir={projectDir}
					onInstall={() => void install.runInstall()}
					onPin={() => void pinAgent(agent.id)}
				/>
			}
		>
			<AgentSheetHeader
				agent={agent}
				pinning={pinning}
				pinError={pinError}
				onUnpin={() => void pinAgent(null)}
			/>

			<ProjectDirSection
				projectDir={projectDir}
				setProjectDir={setProjectDir}
				home={ctx.home}
				recents={recents}
				pick={pick}
			/>

			<Eyebrow className="mb-2 px-1.5">Or run from terminal</Eyebrow>
			<ListGroup className="mb-4 flex items-center gap-2 px-3.5 py-3">
				<code className="flex-1 text-(length:--text-xs) font-mono text-[var(--ds-text-primary)] overflow-x-auto whitespace-nowrap">
					$ {installCommand}
				</code>
				<CopyButton text={installCommand} />
			</ListGroup>

			<ToggleDisclosure agentId={agent.id} projectDir={projectDir} />

			<InstallResultSection
				result={install.result}
				showRawLog={install.showRawLog}
				onToggle={() => install.setShowRawLog((v) => !v)}
			/>
		</Sheet>
	);
}

function InstallChecklist({ result }: { result: InstallAdapterResult }) {
	const steps: InstallStep[] =
		result.steps && result.steps.length > 0
			? result.steps
			: [
					{
						label: result.ok ? "Setup complete" : "Setup failed",
						status: result.ok ? "ok" : "error",
						detail: result.error ?? undefined,
					},
				];
	return (
		<ul className="ss-install-checklist">
			{steps.map((s, i) => (
				<li key={i} className={`ss-install-step ss-install-step--${s.status}`}>
					<span className="ss-install-step__icon" aria-hidden="true">
						{s.status === "ok" ? "✓" : s.status === "error" ? "✗" : "–"}
					</span>
					<div className="ss-install-step__body">
						<span className="ss-install-step__label">{s.label}</span>
						{s.detail && (
							<span className="ss-install-step__detail">{s.detail}</span>
						)}
					</div>
				</li>
			))}
		</ul>
	);
}

interface AgentRowProps {
	a: AgentDto;
	onOpen: () => void;
}

function AgentRow({ a, onOpen }: AgentRowProps) {
	return (
		<ListRowButton
			onClick={onOpen}
			aria-label={`Open ${a.displayName} details`}
			title={`Open ${a.displayName} details`}
		>
			<AgentIcon a={a} size={34} />
			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 flex-wrap">
					<span className="text-[13.5px] font-semibold text-[var(--color-fg-0)] truncate">
						{a.displayName}
					</span>
					<StatusPill a={a} />
					{a.pinned && !a.active && (
						<AccentBadge a={a} fill={12} edge={30}>
							Pinned
						</AccentBadge>
					)}
				</div>
				<p className="text-[10.5px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] mt-0.5">
					{a.vendor}
				</p>
			</div>
			<ChevronRight />
		</ListRowButton>
	);
}

function activeAgentNote(active: AgentDto): string {
	if (active.pinned) {
		return `Pinned as your default agent — SSG will treat every tool call as ${active.displayName} regardless of auto-detection.`;
	}
	if (active.id === "generic") {
		return 'No specific AI client detected — falling back to the generic adapter. Pick the agent you actually use and hit "Set as my agent" to override.';
	}
	if (active.healthy) {
		return `Auto-detected from process environment. If this isn't the agent you actually use, tap any other row and hit "Set as my agent" to pin it.`;
	}
	return "Forced via SSG_CLIENT — adapter is in use but its config dir is missing or incomplete.";
}

function PinOrAutoBadge({ active }: { active: AgentDto }) {
	if (active.pinned) {
		return (
			<AccentBadge
				a={active}
				fill={14}
				edge={36}
				title="You pinned this agent as your default — auto-detection is overridden."
			>
				Pinned
			</AccentBadge>
		);
	}
	return (
		<Badge
			variant="gray"
			title="SSG auto-detected this agent from process env and filesystem markers."
		>
			Auto-detected
		</Badge>
	);
}

function resetPinnedAgent(refetch: () => void): void {
	void fetch("/api/json/adapters/active", {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify({ adapter: null }),
	}).then(() => refetch());
}

function ConnectedAgentBody({ active, refetch }: { active: AgentDto; refetch: () => void }) {
	const resetLocked = useRoleDisabled("config_admin", false);
	return (
		<div className="flex items-center gap-4">
			<AgentIcon a={active} size={56} />
			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 flex-wrap">
					<h2 className="text-(length:--text-md) font-semibold text-[var(--color-fg-0)] tracking-tight">
						{active.displayName}
					</h2>
					<StatusPill a={active} />
					<PinOrAutoBadge active={active} />
				</div>
				<p className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] mt-0.5">
					{active.vendor}
				</p>
				<p className="text-[12.5px] text-[var(--color-fg-2)] mt-2 leading-relaxed">
					{activeAgentNote(active)}
				</p>
				{active.pinned && (
					<Button
						variant="ghost"
						size="sm"
						onClick={() => resetPinnedAgent(refetch)}
						disabled={resetLocked}
						className="mt-3 font-mono text-[11px]"
						title={roleLimit("config_admin", "Clear the pinned agent — SSG will auto-detect the active agent from your environment.")}
					>
						↺ reset to auto-detect
					</Button>
				)}
			</div>
		</div>
	);
}

function heroStyle(active: AgentDto | undefined): CSSProperties {
	if (!active) return {};
	return {
		borderColor: `color-mix(in oklab, ${active.accent} 40%, var(--ds-border-subtle))`,
	};
}

function ConnectedAgentCard({ active, refetch }: { active: AgentDto | undefined; refetch: () => void }) {
	return (
		<Card
			data-tutorial="agents-active"
			size="lg"
			className="p-5 relative"
			style={heroStyle(active)}
		>
			<Eyebrow className="mb-3">Connected agent</Eyebrow>
			{active ? (
				<ConnectedAgentBody active={active} refetch={refetch} />
			) : (
				<p className="text-sm text-[var(--color-fg-2)]">
					No active adapter resolved.
				</p>
			)}
		</Card>
	);
}

function filterAdapters(adapters: AgentDto[], filter: Filter): AgentDto[] {
	if (filter === "detected") return adapters.filter((a) => a.detected);
	if (filter === "available") return adapters.filter((a) => !a.detected);
	return adapters;
}

function AgentFilterBar({ total, detectedCount, filter, setFilter }: { total: number; detectedCount: number; filter: Filter; setFilter: (f: Filter) => void }) {
	return (
		<div className="flex items-center justify-between">
			<Eyebrow>
				All supported agents ·{" "}
				<CountUp to={total} duration={0.6} />
			</Eyebrow>
			<div data-tutorial="agents-filter">
				<Tabs<Filter>
					aria-label="Filter"
					items={[
						{ value: "all", label: "All", title: "Show all supported agents" },
						{
							value: "detected",
							label: `Detected${detectedCount > 0 ? ` · ${detectedCount}` : ""}`,
							title: "Show only agents detected on this machine",
						},
						{
							value: "available",
							label: "Available",
							title: "Show agents not yet detected",
						},
					]}
					value={filter}
					onChange={setFilter}
				/>
			</div>
		</div>
	);
}

function AgentList({ agents, onOpen }: { agents: AgentDto[]; onOpen: (id: string) => void }) {
	if (agents.length === 0) return <EmptyState title="no agents match this filter" />;
	return (
		<ListGroup data-tutorial="agents-list">
			{agents.map((a) => (
				<AgentRow key={a.id} a={a} onOpen={() => onOpen(a.id)} />
			))}
		</ListGroup>
	);
}

function AgentsSideColumn({ data }: { data: AdaptersResponse }) {
	return (
		<div className="space-y-6">
			<Card variant="flush" className="border-dashed p-4">
				<p className="text-(length:--text-xs) text-[var(--color-fg-2)] leading-relaxed">
					SSG picks the active adapter at runtime — either from{" "}
					<code className="text-[var(--color-brand-text)]">SSG_CLIENT</code> or
					by auto-detecting your tool. Tap any agent to wire it into a
					project from the dashboard, or copy the{" "}
					<code className="text-[var(--color-brand-text)]">ssg init</code>{" "}
					command and run it yourself.
				</p>
			</Card>

			<ConnectionsOverview ctx={data.context} adapters={data.adapters} />

			<UninstallEverywhere />
		</div>
	);
}

interface AgentsLoadedProps {
	data: AdaptersResponse;
	refetch: () => void;
	filter: Filter;
	setFilter: (filter: Filter) => void;
	openId: string | null;
	setOpenId: (id: string | null) => void;
}

function AgentsLoaded({
	data,
	refetch,
	filter,
	setFilter,
	openId,
	setOpenId,
}: AgentsLoadedProps) {
	const filtered = useMemo(() => filterAdapters(data.adapters, filter), [data, filter]);

	const active = data.adapters.find((a) => a.active);
	const detectedCount = data.adapters.filter((a) => a.detected).length;
	const openAgent = openId ? data.adapters.find((a) => a.id === openId) : null;
	const heroMisconfigured = !!active && !active.healthy;

	const heroSection = <ConnectedAgentCard active={active} refetch={refetch} />;

	return (
		<div className="max-w-6xl mx-auto">
			<div className="grid gap-6 lg:grid-cols-3 lg:items-start">
				<div className="lg:col-span-2 space-y-6">
					{heroMisconfigured ? (
						<ElectricBorder color="var(--ds-decision-block)" borderRadius={16}>
							{heroSection}
						</ElectricBorder>
					) : (
						heroSection
					)}

					<AgentFilterBar
						total={data.adapters.length}
						detectedCount={detectedCount}
						filter={filter}
						setFilter={setFilter}
					/>

					<AgentList agents={filtered} onOpen={setOpenId} />
				</div>
				<AgentsSideColumn data={data} />
			</div>

			{openAgent && (
				<AgentDetailSheet
					agent={openAgent}
					ctx={data.context}
					onClose={() => setOpenId(null)}
					onInstalled={() => refetch()}
				/>
			)}
		</div>
	);
}

export function AgentsPage() {
	const { data, error, refetch } = useFetch<AdaptersResponse>(
		"/api/json/adapters",
	);
	const [filter, setFilter] = useState<Filter>("all");
	const [openId, setOpenId] = useState<string | null>(null);

	if (!data) {
		return (
			<p
				role="status"
				aria-busy={error ? undefined : "true"}
				className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)]"
			>
				loading adapters…
			</p>
		);
	}

	return (
		<AgentsLoaded
			data={data}
			refetch={refetch}
			filter={filter}
			setFilter={setFilter}
			openId={openId}
			setOpenId={setOpenId}
		/>
	);
}

function ConnectionsOverview({
	ctx,
	adapters,
}: {
	ctx: AdaptersResponse["context"];
	adapters: AgentDto[];
}) {
	const { data } = useFetch<RecentProjectsResponse>(
		"/api/json/adapters/recent",
	);
	const activeAdapter = adapters.find((a) => a.active) ?? null;
	const detected = adapters.filter((a) => a.detected);

	return (
		<Card data-tutorial="agents-connections" size="lg" className="p-5">
			<div className="flex items-baseline justify-between mb-3">
				<h2 className="text-[15px] font-semibold tracking-tight text-[var(--color-fg-0)]">
					How SigmaShake is connected
				</h2>
				<span className="text-[11px] text-[var(--color-fg-3)]">Overview</span>
			</div>

			<p className="text-[12.5px] text-[var(--color-fg-2)] leading-relaxed mb-4">
				Each AI agent on your machine has its own config file. SigmaShake adds a
				small hook to those files so it sees every tool call before it runs.
			</p>

			<ul className="space-y-2">
				<ConnRow
					label="Daemon"
					status="on"
					detail="Running — watching tool calls in real time."
				/>
				<ConnRow
					label="Active AI agent"
					status={activeAdapter ? "on" : "off"}
					detail={
						activeAdapter
							? `${activeAdapter.displayName} (${activeAdapter.vendor})`
							: "Nothing detected yet — install an adapter below."
					}
				/>
				<ConnRow
					label="Wired-in agents"
					status={detected.length > 0 ? "on" : "off"}
					detail={
						detected.length > 0
							? detected.map((a) => a.displayName).join(", ")
							: "No agents wired in yet."
					}
				/>
			</ul>

			{data?.recents && data.recents.length > 0 && (
				<div className="mt-5">
					<p className="text-[11px] uppercase tracking-wider text-[var(--color-fg-3)] mb-2">
						Projects connected ({data.recents.length})
					</p>
					<ul className="space-y-1.5">
						{data.recents.map((r) => (
							<li
								key={r.path}
								className="flex items-center gap-3 rounded-[var(--ss-radius-sm)] px-3 py-2 text-(length:--text-xs)"
								style={{
									background: "var(--color-surface-2)",
									border: "1px solid var(--ds-border-subtle)",
								}}
							>
								<span
									className="w-1.5 h-1.5 rounded-full shrink-0"
									style={{ background: "var(--ds-decision-allow)" }}
								/>
								<span className="font-mono text-[var(--color-fg-1)] truncate flex-1 min-w-0">
									{shortenPath(r.path, ctx.home)}
								</span>
								<span className="text-[10.5px] text-[var(--color-fg-3)] shrink-0">
									{new Date(r.lastUsed).toLocaleDateString(undefined, {
										month: "short",
										day: "numeric",
									})}
								</span>
							</li>
						))}
					</ul>
				</div>
			)}
		</Card>
	);
}

function ConnRow({
	label,
	status,
	detail,
}: {
	label: string;
	status: "on" | "off";
	detail: string;
}) {
	return (
		<li
			className="flex items-center gap-3 rounded-[var(--ss-radius-sm)] px-3 py-2"
			style={{
				background: "var(--color-surface-2)",
				border: "1px solid var(--ds-border-subtle)",
			}}
		>
			<span
				className="w-2 h-2 rounded-full shrink-0"
				style={{
					background:
						status === "on" ? "var(--ds-decision-allow)" : "var(--color-fg-4)",
				}}
			/>
			<span className="text-(length:--text-xs) font-medium text-[var(--color-fg-0)] w-32 shrink-0">
				{label}
			</span>
			<span className="text-(length:--text-xs) text-[var(--color-fg-2)] flex-1 min-w-0 truncate">
				{detail}
			</span>
		</li>
	);
}

interface UninstallResult {
	ok: boolean;
	exitCode?: number;
	stdout?: string;
	stderr?: string;
	error?: string;
	detail?: string;
	packageManagerHint?: string;
	hooksRemoved?: number;
	settingsFiles?: number;
	mcpRemoved?: number;
}

async function requestUninstall(keepData: boolean): Promise<UninstallResult> {
	try {
		const res = await fetch("/api/json/uninstall-everything", {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify({ keepData }),
		});
		return await readJsonAny<UninstallResult>(res);
	} catch (e) {
		return {
			ok: false,
			error: "Could not reach SigmaShake",
			detail: errorText(e),
		};
	}
}

function UninstallSuccessText({ result }: { result: UninstallResult }) {
	return (
		<>
			Hooks were stripped from every AI-agent config file. The
			daemon has stopped.
			{result.packageManagerHint && (
				<>
					{" "}
					To also remove the{" "}
					<code className="text-[var(--color-brand-text)]">ssg</code>{" "}
					binary, run:
					<code className="block mt-2 px-2 py-1.5 rounded bg-[var(--ds-bg-subtle)] text-[var(--color-brand-text)] text-[11.5px] font-mono">
						{result.packageManagerHint}
					</code>
				</>
			)}
		</>
	);
}

function UninstallFailureText({ result }: { result: UninstallResult }) {
	return (
		<>
			{result.error ?? "Unknown error."}{" "}
			{result.detail && (
				<span className="text-[var(--color-fg-3)]">{result.detail}</span>
			)}
		</>
	);
}

function UninstallLog({ result }: { result: UninstallResult }) {
	if (!(result.stdout || result.stderr)) return null;
	return (
		<details>
			<summary
				className="text-[11px] text-[var(--ds-text-secondary)] cursor-pointer hover:text-[var(--ds-text-primary)]"
				title="Expand to see the full uninstall command output (stdout and stderr)."
			>
				Show full log
			</summary>
			<CodeBlock className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all text-[11px]">
				{[result.stdout, result.stderr].filter(Boolean).join("\n")}
			</CodeBlock>
		</details>
	);
}

function UninstallResultView({ result, onClose }: { result: UninstallResult; onClose: () => void }) {
	return (
		<div className="mt-4 space-y-3">
			<Alert
				tone={result.ok ? "success" : "critical"}
				title={
					result.ok
						? "SigmaShake has been removed from this machine"
						: "Uninstall failed"
				}
			>
				<p className="text-(length:--text-xs) text-[var(--color-fg-2)] mt-1 leading-relaxed">
					{result.ok ? (
						<UninstallSuccessText result={result} />
					) : (
						<UninstallFailureText result={result} />
					)}
				</p>
			</Alert>

			<UninstallLog result={result} />

			<Button
				variant="ghost"
				size="sm"
				onClick={onClose}
				title="Dismiss this result and return to the uninstall section."
			>
				↺ Close
			</Button>
		</div>
	);
}

interface UninstallConfirmProps {
	keepData: boolean;
	setKeepData: (v: boolean) => void;
	running: boolean;
	onRun: () => void;
	onCancel: () => void;
}

function UninstallConfirm({ keepData, setKeepData, running, onRun, onCancel }: UninstallConfirmProps) {
	const runLocked = useRoleDisabled("exec", running);
	return (
		<div className="mt-4 space-y-3">
			<Checkbox
				checked={keepData}
				onChange={(e) => setKeepData(e.target.checked)}
				labelClassName="items-start text-xs"
				label={
					<span>
						Keep my activity history{" "}
						<span className="text-[var(--ds-text-secondary)]">
							(~/.sigmashake/). Uncheck to wipe everything.
						</span>
					</span>
				}
			/>
			<div className="flex flex-wrap gap-2">
				<Button
					variant="danger"
					onClick={onRun}
					disabled={runLocked}
					title={roleLimit("exec", "Confirm and remove SigmaShake hooks from every AI-agent config file on this machine.")}
				>
					{running ? "Uninstalling…" : "Yes — uninstall everywhere"}
				</Button>
				<Button
					variant="secondary"
					onClick={onCancel}
					disabled={running}
					title="Cancel — dismiss the uninstall confirmation without making any changes."
				>
					Cancel
				</Button>
			</div>
		</div>
	);
}

export function UninstallStart({ onStart }: { onStart: () => void }) {
	const locked = useRoleDisabled("exec", false);
	return (
		<Button
			variant="outline"
			onClick={onStart}
			disabled={locked}
			className="mt-4 text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
			title={roleLimit("exec", "Show the confirmation step to remove SigmaShake hooks from all AI-agent configs on this machine.")}
		>
			Uninstall SigmaShake everywhere…
		</Button>
	);
}

function UninstallHeading() {
	return (
		<div className="flex items-baseline justify-between gap-3 flex-wrap">
			<div>
				<h2 className="text-[15px] font-semibold tracking-tight text-[var(--color-fg-0)]">
					Uninstall SigmaShake
				</h2>
				<p className="text-[12.5px] text-[var(--color-fg-2)] leading-relaxed mt-1">
					Removes the SigmaShake hook from every AI-agent config file on this
					machine and stops the daemon.{" "}
					<span className="text-[var(--color-fg-3)]">
						The <code className="text-[var(--color-brand-text)]">ssg</code> binary
						itself stays installed — remove it with your package manager.
					</span>
				</p>
			</div>
		</div>
	);
}

function UninstallEverywhere() {
	const [showConfirm, setShowConfirm] = useState(false);
	const [keepData, setKeepData] = useState(true);
	const [running, setRunning] = useState(false);
	const [result, setResult] = useState<UninstallResult | null>(null);

	async function runUninstall() {
		setRunning(true);
		setResult(null);
		try {
			setResult(await requestUninstall(keepData));
		} finally {
			setRunning(false);
		}
	}

	return (
		<Card
			size="lg"
			className="p-5"
			style={{
				borderColor:
					"color-mix(in oklab, var(--ds-decision-block) 28%, var(--ds-border-subtle))",
			}}
		>
			<UninstallHeading />

			{!showConfirm && !result && (
				<UninstallStart onStart={() => setShowConfirm(true)} />
			)}

			{showConfirm && !result && (
				<UninstallConfirm
					keepData={keepData}
					setKeepData={setKeepData}
					running={running}
					onRun={() => void runUninstall()}
					onCancel={() => setShowConfirm(false)}
				/>
			)}

			{result && (
				<UninstallResultView
					result={result}
					onClose={() => {
						setResult(null);
						setShowConfirm(false);
					}}
				/>
			)}
		</Card>
	);
}
