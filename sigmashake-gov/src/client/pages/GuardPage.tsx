import { toneTextStyle } from "../components/ui/tone";
import { useCallback, useState } from "react";
import type {
	GlobOverride,
	GuardController,
	GuardDiffResult,
	GuardFile,
	GuardGitCommit,
	GuardHealthSnapshot,
	GuardHistoryResult,
	GuardModeController,
	GuardPolicyController,
	GuardStatus,
	GuardToggle,
	GuardVersion,
	Policy,
	PolicyLevel,
} from "../hooks/useGuard";
import type { GuardFeedItem } from "../hooks/useGuardEvents";
import { relativeTime } from "../lib/utils";
import { after } from "../lib/timers";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import {
	Card,
	ListGroup,
	ListRow,
	ListRowButton,
} from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { Input, Label, Select } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import { Toast as ToastPrimitive } from "../components/ui/toast";
import { Toggle } from "../components/ui/toggle";
import { roleLimit, useRoleDisabled } from "../lib/whoami";

export interface GuardPageConfig {
	id: string;
	title: string;
	overline: string;
	heading: string;
	description: string;
	itemNoun: string;
	emptyRoster: string;
	footer: string;
	groupByHarness?: boolean;
	useHealth: () => GuardHealthSnapshot;
	useController: () => GuardController;
	useToggle: () => GuardToggle;
	useMode: () => GuardModeController;
	useEvents: () => { events: GuardFeedItem[]; connected: boolean };
	usePolicy: () => GuardPolicyController;
	feedEmpty: string;
}

function ConditionalElectricBorder({
	active,
	children,
}: {
	active: boolean;
	children: React.ReactNode;
}) {
	if (!active) return <>{children}</>;
	return (
		<ElectricBorder color="var(--ds-decision-block)" borderRadius={16} className="!overflow-visible">
			{children}
		</ElectricBorder>
	);
}

function fmtBytes(n: number): string {
	if (!n || n <= 0) return "0 B";
	if (n < 1024) return `${n} B`;
	if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
	return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

interface StatusLook {
	label: string;
	hue: string;
	tone: "green" | "amber" | "red" | "grey";
}

function statusLook(status: GuardStatus): StatusLook {
	switch (status) {
		case "protected":
			return { label: "Protected", hue: "var(--ds-decision-allow)", tone: "green" };
		case "attention":
			return {
				label: "Changes to review",
				hue: "var(--ds-decision-ask)",
				tone: "amber",
			};
		case "stale":
			return { label: "Re-checking…", hue: "var(--ds-decision-ask)", tone: "amber" };
		case "tamper":
			return { label: "Tamper detected", hue: "var(--ds-decision-block)", tone: "red" };
		default:
			return { label: "Protection off", hue: "var(--color-fg-3)", tone: "grey" };
	}
}

const TONE_BADGE = {
	green: "green",
	amber: "amber",
	red: "red",
	grey: "gray",
} as const;

const TONE_PILL = {
	green: "ok",
	amber: "warn",
	red: "bad",
	grey: "idle",
} as const;

function fileStateLook(file: GuardFile): {
	label: string;
	tone: StatusLook["tone"];
} {
	if (file.state === "drift") {
		return file.severity === "critical"
			? { label: "Tamper", tone: "red" }
			: { label: "Changed", tone: "amber" };
	}
	if (file.state === "absent") return { label: "Not present", tone: "grey" };
	return { label: "Baselined", tone: "green" };
}

function FileStateBadge({ file }: { file: GuardFile }) {
	const look = fileStateLook(file);
	return (
		<Badge variant={TONE_BADGE[look.tone]}>{look.label}</Badge>
	);
}

export function ProtectionToggle({
	on,
	busy,
	label,
	onToggle,
}: {
	on: boolean;
	busy: boolean;
	label: string;
	onToggle: (next: boolean) => void;
}) {
	const locked = useRoleDisabled("config_admin", busy);
	return (
		<span className="inline-flex items-center gap-2">
			<Toggle
				checked={on}
				onChange={onToggle}
				disabled={locked}
				label={`${label} protection`}
				title={roleLimit(
					"config_admin",
					on
						? `Protection is ON. Click to turn ${label} off.`
						: `Protection is OFF. Click to turn ${label} on.`,
				)}
			/>
			<span className="text-xs font-semibold">
				{busy ? "…" : on ? "Protection on" : "Protection off"}
			</span>
		</span>
	);
}

function PreventToggle({
	mode,
	busy,
	disabled,
	label,
	onSet,
}: {
	mode: "detect" | "prevent";
	busy: boolean;
	disabled: boolean;
	label: string;
	onSet: (next: "detect" | "prevent") => void;
}) {
	const on = mode === "prevent";
	const locked = useRoleDisabled("config_admin", busy || disabled);
	return (
		<Card className="mt-3 flex-row items-start gap-3 px-3 py-2.5">
			<span className="mt-0.5 shrink-0">
				<Toggle
					checked={on}
					onChange={(next) => onSet(next ? "prevent" : "detect")}
					disabled={locked}
					label={`Prevent changes (${label})`}
					title={roleLimit(
						"config_admin",
						disabled
							? "Turn protection on first to enable prevent mode."
							: on
								? "Prevent mode is ON — a rule blocks the AI agent from writing these files. Click to switch back to detect-only."
								: "Prevent mode is OFF (default) — changes are detected but not blocked. Click to add the DENY rule.",
					)}
				/>
			</span>
			<div style={{ flex: 1, minWidth: 0 }}>
				<div
					style={{
						fontSize: "12.5px",
						fontWeight: 600,
						color: "var(--color-fg-1)",
						display: "flex",
						alignItems: "center",
						gap: 8,
						flexWrap: "wrap",
					}}
				>
					Prevent changes
					<Badge variant={on ? "amber" : "gray"}>
						{busy ? "…" : on ? "On" : "Off — default"}
					</Badge>
				</div>
				<p
					style={{
						fontSize: "11.5px",
						color: "var(--color-fg-3)",
						lineHeight: 1.5,
						marginTop: 4,
						maxWidth: "62ch",
					}}
				>
					Adds a rule that blocks the AI agent from writing these files. Your own
					edits (and other agent work) are unaffected. Off by default — detection
					and version history work either way.
				</p>
				{disabled ? (
					<p className="mt-1 text-xs leading-normal text-[var(--ds-text-secondary)]">
						Turn protection on first to enable prevent mode.
					</p>
				) : null}
			</div>
		</Card>
	);
}

function versionKindLabel(v: GuardVersion): string {
	if (v.isBaseline) return "baseline";
	switch (v.kind) {
		case "created":
			return "created";
		case "permission":
			return "permissions";
		case "baseline":
			return "earlier";
		default:
			return "changed";
	}
}

export function versionDiffRef(v: GuardVersion): string | undefined {
	return v.gitShortCommit ?? v.gitCommit;
}

function DiffResultBody({ diff }: { diff: GuardDiffResult | null }) {
	if (!diff || diff.gitAvailable === false) {
		return (
			<div style={{ fontSize: "11px", color: "var(--color-fg-3)", padding: "6px 12px 10px" }}>
				Change tracking unavailable (git not found).
			</div>
		);
	}
	if (diff.empty === true || !diff.diff.trim()) {
		return (
			<div style={{ fontSize: "11px", color: "var(--color-fg-3)", padding: "6px 12px 10px" }}>
				No content changes in this commit (permission/mode change or identical bytes).
			</div>
		);
	}
	return <DiffView diff={diff.diff} />;
}

function versionTone(v: GuardVersion): StatusLook["tone"] {
	if (v.isCurrent) return "green";
	if (v.severity === "critical") return "red";
	return v.isBaseline ? "grey" : "amber";
}

function DiffNote({ children }: { children: React.ReactNode }) {
	return (
		<div style={{ fontSize: "11px", color: "var(--color-fg-3)", padding: "6px 12px 10px" }}>
			{children}
		</div>
	);
}

function useVersionDiff(
	diffRef: string | undefined,
	fetchDiff: (from?: string, to?: string) => Promise<GuardDiffResult | null>,
) {
	const [diffOpen, setDiffOpen] = useState(false);
	const [diff, setDiff] = useState<GuardDiffResult | null>(null);
	const [loadingDiff, setLoadingDiff] = useState(false);

	const toggleDiff = useCallback(async () => {
		if (diffOpen) {
			setDiffOpen(false);
			return;
		}
		setDiffOpen(true);
		if (!diffRef) return;
		setDiff(null);
		setLoadingDiff(true);
		try {
			setDiff(await fetchDiff(undefined, diffRef));
		} finally {
			setLoadingDiff(false);
		}
	}, [diffOpen, diffRef, fetchDiff]);

	return { diffOpen, diff, loadingDiff, toggleDiff };
}

function VersionRestore({ v, busy, onRestore }: { v: GuardVersion; busy: boolean; onRestore: (v: GuardVersion) => void }) {
	const locked = useRoleDisabled("config_admin", busy);
	if (v.isCurrent) return <Badge variant="green">current</Badge>;
	if (!v.canRestore) {
		return (
			<span
				style={{ fontSize: "10.5px", color: "var(--color-fg-3)" }}
				title="The byte-exact content for this version was not captured, so it can't be restored."
			>
				content not kept
			</span>
		);
	}
	return (
		<Button
			type="button"
			variant="secondary"
			size="sm"
			disabled={locked}
			onClick={() => onRestore(v)}
			title={roleLimit(
				"config_admin",
				"Roll the file back to this exact captured version (the current content is overwritten, and this becomes the new baseline).",
			)}
		>
			{busy ? "Restoring…" : "Restore to this version"}
		</Button>
	);
}

function VersionDiffBody({
	diffRef,
	loadingDiff,
	diff,
}: {
	diffRef: string | undefined;
	loadingDiff: boolean;
	diff: GuardDiffResult | null;
}) {
	if (!diffRef) return <DiffNote>No git-backed diff was recorded for this version.</DiffNote>;
	if (loadingDiff) return <DiffNote>Loading diff…</DiffNote>;
	return <DiffResultBody diff={diff} />;
}

function VersionRow({
	v,
	busy,
	onRestore,
	fetchDiff,
}: {
	v: GuardVersion;
	busy: boolean;
	onRestore: (v: GuardVersion) => void;
	fetchDiff: (from?: string, to?: string) => Promise<GuardDiffResult | null>;
}) {
	const tone = versionTone(v);
	const diffRef = versionDiffRef(v);
	const { diffOpen, diff, loadingDiff, toggleDiff } = useVersionDiff(diffRef, fetchDiff);

	return (
		<div>
			<ListRow className="flex-wrap gap-2.5 px-3 py-2">
				<Badge variant={TONE_BADGE[tone]}>{versionKindLabel(v)}</Badge>
				<span
					className="font-mono"
					style={{ fontSize: "11.5px", color: "var(--color-fg-1)" }}
					title={v.hash}
				>
					{v.shortHash || "—"}
				</span>
				<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
					{fmtBytes(v.size)}
				</span>
				{v.at > 0 && (
					<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
						· {relativeTime(Math.floor(v.at / 1000))}
					</span>
				)}
				<Button
					type="button"
					variant="secondary"
					size="sm"
					onClick={() => void toggleDiff()}
					aria-expanded={diffOpen}
					title="Show what changed in this version."
				>
					{diffOpen ? "Hide diff" : "Show diff"}
				</Button>
				<span style={{ marginLeft: "auto", display: "flex", gap: 8, alignItems: "center" }}>
					<VersionRestore v={v} busy={busy} onRestore={onRestore} />
				</span>
			</ListRow>
			{diffOpen && (
				<VersionDiffBody diffRef={diffRef} loadingDiff={loadingDiff} diff={diff} />
			)}
		</div>
	);
}

function diffLineStyle(line: string): { color: string; bg: string } {
	let color = "var(--color-fg-2)";
	let bg = "transparent";
	if (line.startsWith("+") && !line.startsWith("+++")) {
		color = "var(--ds-decision-allow)";
		bg = "color-mix(in oklab, var(--ds-decision-allow) 9%, transparent)";
	} else if (line.startsWith("-") && !line.startsWith("---")) {
		color = "var(--ds-decision-block)";
		bg = "color-mix(in oklab, var(--ds-decision-block) 9%, transparent)";
	} else if (line.startsWith("@@")) {
		color = "var(--ds-link)";
	} else if (
		line.startsWith("diff --git") ||
		line.startsWith("index ") ||
		line.startsWith("+++") ||
		line.startsWith("---")
	) {
		color = "var(--color-fg-3)";
	}
	return { color, bg };
}

function DiffView({ diff }: { diff: string }) {
	const lines = diff.split("\n");
	return (
		<pre
			className="font-mono"
			style={{
				margin: 0,
				padding: "8px 12px",
				fontSize: "11px",
				lineHeight: 1.55,
				overflowX: "auto",
				maxHeight: 340,
				background: "var(--color-surface-0)",
				borderTop: "1px solid var(--color-line-1)",
				whiteSpace: "pre",
			}}
		>
			{lines.map((line, i) => {
				const { color, bg } = diffLineStyle(line);
				return (
					<div
						// biome-ignore lint/suspicious/noArrayIndexKey: diff lines are positional + immutable
						key={i}
						style={{ ...toneTextStyle(color), background: bg, display: "block" }}
					>
						{line === "" ? " " : line}
					</div>
				);
			})}
		</pre>
	);
}

function GitCommitRow({
	c,
	isOpen,
	onOpen,
}: {
	c: GuardGitCommit;
	isOpen: boolean;
	onOpen: () => void;
}) {
	return (
		<ListRowButton
			onClick={onOpen}
			className="flex-wrap gap-2.5 px-3 py-2"
			aria-expanded={isOpen}
			title="Show what changed in this commit."
		>
			<span aria-hidden="true" style={{ fontSize: 10, color: "var(--color-fg-3)" }}>
				{isOpen ? "▾" : "▸"}
			</span>
			<span
				className="font-mono"
				style={{ fontSize: "11.5px", color: "var(--color-fg-1)" }}
				title={c.commit}
			>
				{c.shortCommit}
			</span>
			{c.at > 0 && (
				<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
					{relativeTime(c.at)}
				</span>
			)}
			<span
				style={{
					fontSize: "11.5px",
					color: "var(--color-fg-2)",
					wordBreak: "break-word",
					flex: 1,
				}}
			>
				{c.subject}
			</span>
		</ListRowButton>
	);
}

function GitTimeline({
	commits,
	fetchDiff,
}: {
	commits: GuardGitCommit[];
	fetchDiff: (from?: string, to?: string) => Promise<GuardDiffResult | null>;
}) {
	const [openRef, setOpenRef] = useState<string | null>(null);
	const [diff, setDiff] = useState<GuardDiffResult | null>(null);
	const [loadingDiff, setLoadingDiff] = useState(false);

	const openDiff = useCallback(
		async (idx: number) => {
			const to = commits[idx];
			if (openRef === to.commit) {
				setOpenRef(null);
				return;
			}
			setOpenRef(to.commit);
			setDiff(null);
			setLoadingDiff(true);
			try {
				setDiff(await fetchDiff(undefined, to.shortCommit));
			} finally {
				setLoadingDiff(false);
			}
		},
		[commits, fetchDiff, openRef],
	);

	return (
		<div
			style={{
				borderTop: "1px solid var(--color-line-1)",
				background: "var(--color-surface-0)",
			}}
		>
			<div
				style={{
					fontSize: "10.5px",
					letterSpacing: "0.06em",
					textTransform: "uppercase",
					color: "var(--color-fg-3)",
					padding: "8px 12px 2px",
				}}
			>
				Change history (git) — {commits.length} commit{commits.length === 1 ? "" : "s"} (newest first)
			</div>
			{commits.map((c, idx) => {
				const isOpen = openRef === c.commit;
				return (
					<div key={c.commit}>
						<GitCommitRow c={c} isOpen={isOpen} onOpen={() => void openDiff(idx)} />
						{isOpen &&
							(loadingDiff ? (
								<DiffNote>Loading diff…</DiffNote>
							) : (
								<DiffResultBody diff={diff} />
							))}
					</div>
				);
			})}
		</div>
	);
}

function VersionHistoryPanel({
	history,
	loading,
	busy,
	onRestore,
	fetchDiff,
}: {
	history: GuardHistoryResult | null;
	loading: boolean;
	busy: boolean;
	onRestore: (v: GuardVersion) => void;
	fetchDiff: (from?: string, to?: string) => Promise<GuardDiffResult | null>;
}) {
	if (loading) {
		return (
			<div style={{ fontSize: "11.5px", color: "var(--color-fg-3)", padding: "8px 12px" }}>
				Loading version history…
			</div>
		);
	}
	if (!history || history.versions.length === 0) {
		return (
			<div style={{ fontSize: "11.5px", color: "var(--color-fg-3)", padding: "8px 12px" }}>
				No earlier versions captured yet. The first time this file changes, the prior
				version is saved here so you can roll back.
			</div>
		);
	}
	return (
		<div
			style={{
				borderTop: "1px solid var(--color-line-1)",
				background: "var(--color-surface-0)",
			}}
		>
			{history.gitTracked && history.gitCommits.length > 0 && (
				<GitTimeline commits={history.gitCommits} fetchDiff={fetchDiff} />
			)}
			<div
				style={{
					fontSize: "10.5px",
					letterSpacing: "0.06em",
					textTransform: "uppercase",
					color: "var(--color-fg-3)",
					padding: "8px 12px 2px",
				}}
			>
				Version history — {history.count} version{history.count === 1 ? "" : "s"} (newest first)
			</div>
			{history.versions.map((v) => (
				<VersionRow
					key={v.hash || `${v.at}`}
					v={v}
					busy={busy}
					onRestore={onRestore}
					fetchDiff={fetchDiff}
				/>
			))}
		</div>
	);
}

interface ToastState {
	msg: string;
	type: "ok" | "error";
}

function Toast({ toast }: { toast: ToastState }) {
	return (
		<ToastPrimitive
			tone={toast.type === "ok" ? "success" : "error"}
			floating={false}
			aria-live={toast.type === "error" ? "assertive" : "polite"}
		>
			{toast.msg}
		</ToastPrimitive>
	);
}

function shortPath(p: string): string {
	const home = "/home/";
	if (p.startsWith(home)) {
		const rest = p.slice(home.length);
		const slash = rest.indexOf("/");
		if (slash >= 0) return `~/${rest.slice(slash + 1)}`;
	}
	return p;
}

function fileAccent(file: GuardFile): string {
	if (file.state !== "drift") return "transparent";
	return file.severity === "critical"
		? "var(--ds-decision-block)"
		: "var(--ds-decision-ask)";
}

function useFileHistory(
	path: string,
	fetchHistory: (path: string) => Promise<GuardHistoryResult | null>,
) {
	const [expanded, setExpanded] = useState(false);
	const [history, setHistory] = useState<GuardHistoryResult | null>(null);
	const [loadingHistory, setLoadingHistory] = useState(false);

	const loadHistory = useCallback(async () => {
		setLoadingHistory(true);
		try {
			setHistory(await fetchHistory(path));
		} finally {
			setLoadingHistory(false);
		}
	}, [fetchHistory, path]);

	const toggleHistory = useCallback(() => {
		const next = !expanded;
		setExpanded(next);
		if (next) void loadHistory();
	}, [expanded, loadHistory]);

	return { expanded, history, loadingHistory, toggleHistory };
}

function MetaSep() {
	return <span>·</span>;
}

function FileStatsLine({ file }: { file: GuardFile }) {
	return (
		<div
			className="flex items-center gap-2 flex-wrap"
			style={{ marginTop: 4, fontSize: "11px", color: "var(--color-fg-3)" }}
		>
			<span title="Size of the known-good content.">{fmtBytes(file.size)}</span>
			<MetaSep />
			<span title="Captured versions you can roll back to.">
				{file.versionCount} version{file.versionCount === 1 ? "" : "s"}
			</span>
			{file.tamperCount > 0 && (
				<>
					<MetaSep />
					<span title="Times this file changed off its baseline.">
						{file.tamperCount} change{file.tamperCount === 1 ? "" : "s"} seen
					</span>
				</>
			)}
			{file.lastModified > 0 && (
				<>
					<MetaSep />
					<span title="File last-modified time on disk.">
						modified {relativeTime(Math.floor(file.lastModified / 1000))}
					</span>
				</>
			)}
			{file.baselineHash && (
				<>
					<MetaSep />
					<span className="font-mono" title={`baseline sha256 ${file.baselineHash}`}>
						{file.baselineHash}
					</span>
				</>
			)}
		</div>
	);
}

function FileSummary({ file, drifted }: { file: GuardFile; drifted: boolean }) {
	return (
		<div className="flex-1 min-w-0">
			<div className="flex items-center gap-2 flex-wrap">
				<span
					className="font-mono"
					style={{
						fontSize: "12.5px",
						color: "var(--color-fg-0)",
						fontWeight: 500,
						wordBreak: "break-all",
					}}
					title={file.path}
				>
					{shortPath(file.path)}
				</span>
				<FileStateBadge file={file} />
			</div>
			<div
				className="flex items-center gap-2 flex-wrap"
				style={{ marginTop: 4 }}
			>
				<Badge variant="gray">{file.harness}</Badge>
				<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
					{file.kind}
				</span>
				{drifted && file.driftKind && (
					<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
						· {file.driftKind}
					</span>
				)}
				{file.lastCheckAt > 0 && (
					<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
						· checked {relativeTime(Math.floor(file.lastCheckAt / 1000))}
					</span>
				)}
			</div>

			{file.state !== "absent" && <FileStatsLine file={file} />}
		</div>
	);
}

interface FileActionsProps {
	file: GuardFile;
	drifted: boolean;
	busy: boolean;
	onRestore: (f: GuardFile) => void;
	onAccept: (f: GuardFile) => void;
	onQuarantine: (f: GuardFile) => void;
}

function FileActions({ file, drifted, busy, onRestore, onAccept, onQuarantine }: FileActionsProps) {
	const locked = useRoleDisabled("config_admin", busy);
	if (!drifted) {
		return (
			<span style={{ fontSize: "11px", color: "var(--color-fg-3)" }}>
				{file.state === "absent" ? "watched" : "matches baseline"}
			</span>
		);
	}
	return (
		<>
			<Button
				type="button"
				disabled={locked}
				onClick={() => onRestore(file)}
				variant="primary"
				size="sm"
				title={roleLimit("config_admin", "Revert this file to its known-good baseline content (clears the change).")}
			>
				{busy ? "Restoring…" : "Restore from baseline"}
			</Button>
			<Button
				type="button"
				disabled={locked}
				onClick={() => onAccept(file)}
				variant="secondary"
				size="sm"
				title={roleLimit(
					"config_admin",
					"Adopt the current on-disk content as the new known-good baseline (keeps the change and clears the alert). Prior versions stay restorable.",
				)}
			>
				Accept changes
			</Button>
			<Button
				type="button"
				disabled={locked}
				onClick={() => onQuarantine(file)}
				variant="secondary"
				size="sm"
				title={roleLimit(
					"config_admin",
					"Move the changed file aside to a quarantine copy (keeps the evidence), then put the baseline back.",
				)}
			>
				Quarantine
			</Button>
		</>
	);
}

function FileRow({
	file,
	busy,
	onRestore,
	onAccept,
	onQuarantine,
	onRestoreVersion,
	fetchHistory,
	fetchDiff,
}: {
	file: GuardFile;
	busy: boolean;
	onRestore: (f: GuardFile) => void;
	onAccept: (f: GuardFile) => void;
	onQuarantine: (f: GuardFile) => void;
	onRestoreVersion: (f: GuardFile, v: GuardVersion) => void;
	fetchHistory: (path: string) => Promise<GuardHistoryResult | null>;
	fetchDiff: (
		path: string,
		from?: string,
		to?: string,
	) => Promise<GuardDiffResult | null>;
}) {
	const drifted = file.state === "drift";
	const accent = fileAccent(file);
	const { expanded, history, loadingHistory, toggleHistory } = useFileHistory(
		file.path,
		fetchHistory,
	);

	const hasVersions = file.versionCount > 1;

	return (
		<ListRow variant="card" style={{ borderLeft: `3px solid ${accent}` }}>
			<div className="ss-pack-main" style={{ alignItems: "flex-start" }}>
				<FileSummary file={file} drifted={drifted} />

				<div className="ss-pack-action flex items-center gap-2 flex-wrap">
					<FileActions
						file={file}
						drifted={drifted}
						busy={busy}
						onRestore={onRestore}
						onAccept={onAccept}
						onQuarantine={onQuarantine}
					/>
				</div>
			</div>

			{(hasVersions || file.state !== "absent") && (
				<div style={{ marginTop: 6 }}>
					<Button
						type="button"
						variant="ghost"
						size="sm"
						onClick={toggleHistory}
						aria-expanded={expanded}
						title="Show this file's version history and roll back to any captured version."
					>
						{expanded ? "▾ " : "▸ "}
						Version history{hasVersions ? ` (${file.versionCount})` : ""}
					</Button>
					{expanded && (
						<VersionHistoryPanel
							history={history}
							loading={loadingHistory}
							busy={busy}
							onRestore={(v) => onRestoreVersion(file, v)}
							fetchDiff={(from, to) => fetchDiff(file.path, from, to)}
						/>
					)}
				</div>
			)}
		</ListRow>
	);
}

function feedTone(ev: GuardFeedItem): StatusLook["tone"] {
	if (ev.action === "restore" || ev.action === "accept") return "green";
	if (ev.action === "quarantine") return "amber";
	if (ev.severity === "critical") return "red";
	if (ev.autoAdvance) return "grey";
	return "amber";
}

function feedSummary(ev: GuardFeedItem): string {
	if (ev.action === "restore") return "Restored from baseline";
	if (ev.action === "accept") return "Accepted as new baseline";
	if (ev.action === "quarantine") return "Quarantined";
	const verb =
		ev.driftKind === "deleted"
			? "Deleted"
			: ev.driftKind === "created"
				? "Created"
				: ev.driftKind === "permission"
					? "Permissions changed"
					: "Changed";
	if (ev.severity === "critical") return `${verb} — tamper detected`;
	if (ev.autoAdvance) return `${verb} — versioned`;
	return verb;
}

function EventRow({ ev }: { ev: GuardFeedItem }) {
	const tone = feedTone(ev);
	const accentColor =
		tone === "green"
			? "var(--ds-decision-allow)"
			: tone === "red"
				? "var(--ds-decision-block)"
				: tone === "grey"
					? "var(--color-fg-4)"
					: "var(--ds-decision-ask)";
	return (
		<ListRow
			className="block p-0"
			style={{
				borderLeft: `3px solid color-mix(in oklab, ${accentColor} 70%, transparent)`,
				opacity: ev.autoAdvance && !ev.action ? 0.7 : 1,
			}}
		>
			<div className="flex items-center gap-2 flex-wrap" style={{ padding: "8px 12px" }}>
				<Badge variant={TONE_BADGE[tone]}>{feedSummary(ev)}</Badge>
				<span
					className="font-mono"
					style={{ fontSize: "11.5px", color: "var(--color-fg-1)", wordBreak: "break-all" }}
					title={ev.path}
				>
					{shortPath(ev.path)}
				</span>
				{ev.oldHash && ev.newHash && (
					<span
						className="font-mono"
						style={{ fontSize: "10.5px", color: "var(--color-fg-3)" }}
						title="Hash before → after"
					>
						{ev.oldHash}&rarr;{ev.newHash}
					</span>
				)}
				<span style={{ fontSize: "10.5px", color: "var(--color-fg-3)", marginLeft: "auto" }}>
					{relativeTime(Math.floor(ev.at / 1000))}
				</span>
			</div>
		</ListRow>
	);
}

function splitEvents(events: GuardFeedItem[]): {
	attention: GuardFeedItem[];
	versioned: GuardFeedItem[];
} {
	const attention: GuardFeedItem[] = [];
	const versioned: GuardFeedItem[] = [];
	for (const ev of events) {
		if (ev.autoAdvance && !ev.action) {
			versioned.push(ev);
		} else {
			attention.push(ev);
		}
	}
	return { attention, versioned };
}

function BucketTitle({ children, title }: { children: React.ReactNode; title?: string }) {
	return (
		<p
			style={{
				fontSize: "10.5px",
				letterSpacing: "0.06em",
				textTransform: "uppercase",
				color: "var(--color-fg-3)",
				marginBottom: 6,
			}}
			title={title}
		>
			{children}
		</p>
	);
}

function feedCounts(attention: GuardFeedItem[], versioned: GuardFeedItem[]) {
	return {
		versionedCount: versioned.length,
		needsReviewCount: attention.filter(
			(ev) => !ev.action && ev.severity !== "critical",
		).length,
		tamperCount: attention.filter((ev) => ev.severity === "critical").length,
	};
}

function feedSummaryParts(c: ReturnType<typeof feedCounts>): string[] {
	const parts: string[] = [];
	if (c.versionedCount > 0) {
		parts.push(
			`${c.versionedCount} versioned (benign${c.versionedCount > 5 ? " — high throughput is normal" : ""})`,
		);
	}
	if (c.needsReviewCount > 0) {
		parts.push(`${c.needsReviewCount} need${c.needsReviewCount === 1 ? "s" : ""} review`);
	}
	if (c.tamperCount > 0) {
		parts.push(`${c.tamperCount} tamper`);
	}
	return parts;
}

interface FeedHeaderProps {
	connected: boolean;
	summaryParts: string[];
	openLabel: string | null;
	last24hLabel: string | null;
}

function FeedHeader({ connected, summaryParts, openLabel, last24hLabel }: FeedHeaderProps) {
	return (
		<div className="flex items-center gap-2 mb-3" style={{ flexWrap: "wrap" }}>
			<Eyebrow>INTEGRITY FEED</Eyebrow>
			<Badge
				variant={connected ? "green" : "gray"}
				title={
					connected
						? "Live — streaming integrity events from the daemon."
						: "Not connected to the live event stream."
				}
			>
				{connected ? "Live" : "Offline"}
			</Badge>
			{summaryParts.length > 0 && (
				<span
					style={{ fontSize: "11px", color: "var(--color-fg-3)" }}
					title="Counts from the live SSE feed since this page opened."
				>
					{summaryParts.join(" · ")}
				</span>
			)}
			{openLabel && (
				<Badge variant="amber" title="Open changes from the health snapshot.">
					{openLabel}
				</Badge>
			)}
			{last24hLabel && (
				<span
					style={{ fontSize: "11px", color: "var(--color-fg-3)" }}
				>
					{last24hLabel}
				</span>
			)}
		</div>
	);
}

function AttentionBucket({ attention, showTitle }: { attention: GuardFeedItem[]; showTitle: boolean }) {
	if (attention.length === 0) return null;
	return (
		<div>
			{showTitle && <BucketTitle>NEEDS ATTENTION</BucketTitle>}
			<div className="ss-feed-scroll">
				<ListGroup>
					{attention.map((ev) => (
						<EventRow key={ev.seq} ev={ev} />
					))}
				</ListGroup>
			</div>
		</div>
	);
}

function VersionedBucket({ versioned }: { versioned: GuardFeedItem[] }) {
	if (versioned.length === 0) return null;
	return (
		<div>
			<BucketTitle title="Benign changes to this file are recorded as versions you can diff and restore — they don't raise an alarm. Only unexpected or attack-shaped changes need review.">
				AUTO-ACCEPTED (VERSIONED) — {versioned.length}
			</BucketTitle>
			<div className="ss-feed-scroll">
				<ListGroup>
					{versioned.map((ev) => (
						<EventRow key={ev.seq} ev={ev} />
					))}
				</ListGroup>
			</div>
			<p
				style={{
					fontSize: "11px",
					color: "var(--color-fg-3)",
					lineHeight: 1.5,
					marginTop: 6,
				}}
			>
				Benign changes to these files are recorded as versions you can diff and restore
				— they don&rsquo;t raise an alarm. Only unexpected or attack-shaped changes need
				review. A large number of versioned changes is normal under active agent use.
			</p>
		</div>
	);
}

function EventFeed({
	events,
	connected,
	emptyCopy,
	driftOpenCount,
	driftLast24h,
}: {
	events: GuardFeedItem[];
	connected: boolean;
	emptyCopy: string;
	driftOpenCount: number;
	driftLast24h: number;
}) {
	const { attention, versioned } = splitEvents(events);
	const counts = feedCounts(attention, versioned);
	const { versionedCount, needsReviewCount, tamperCount } = counts;

	const openLabel =
		driftOpenCount > 0 && needsReviewCount === 0 && tamperCount === 0
			? `${driftOpenCount} open (from health)`
			: null;
	const last24hLabel =
		driftLast24h > 0 && versionedCount === 0
			? `${driftLast24h} in last 24 h`
			: null;

	return (
		<section>
			<FeedHeader
				connected={connected}
				summaryParts={feedSummaryParts(counts)}
				openLabel={openLabel}
				last24hLabel={last24hLabel}
			/>

			{events.length === 0 ? (
				<EmptyState title={emptyCopy} />
			) : (
				<div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
					<AttentionBucket attention={attention} showTitle={needsReviewCount + tamperCount > 0} />

					<VersionedBucket versioned={versioned} />
				</div>
			)}
		</section>
	);
}

const LEVEL_DESCRIPTIONS: Record<PolicyLevel, string> = {
	strict:
		"Every change needs review — auto-accepted only when an agent session is active.",
	normal:
		"Benign changes are recorded as versions you can diff and restore; only unexpected or attack-shaped changes raise an alarm. Default.",
	relaxed:
		"Benign changes are recorded silently (no notification) — still versioned and restorable. Use for high-churn, low-risk paths.",
	ignore: "Not watched at all. No baseline, no version history, no events.",
};

function LevelSelect({
	value,
	onChange,
}: {
	value: PolicyLevel;
	onChange: (l: PolicyLevel) => void;
}) {
	const levels: PolicyLevel[] = ["strict", "normal", "relaxed", "ignore"];
	return (
		<Select
			controlSize="sm"
			value={value}
			onChange={(e) => onChange(e.target.value as PolicyLevel)}
		>
			{levels.map((l) => (
				<option key={l} value={l}>
					{l}
				</option>
			))}
		</Select>
	);
}

const DEFAULT_POLICY: Policy = {
	domainDefault: "normal",
	retentionDays: 90,
	debounceMS: 1500,
	sessionWindowMS: 30000,
};

type TunableKey = "retentionDays" | "debounceMS" | "sessionWindowMS";

function withDomainDefault(base: Policy, l: PolicyLevel): Policy {
	return { ...base, domainDefault: l };
}

function withGlobAdded(base: Policy): Policy {
	const newOverride: GlobOverride = { glob: "", level: "normal" };
	return { ...base, globOverrides: [...(base.globOverrides ?? []), newOverride] };
}

function withGlobPatched(base: Policy, idx: number, patch: Partial<GlobOverride>): Policy {
	const overrides = [...(base.globOverrides ?? [])];
	overrides[idx] = { ...overrides[idx], ...patch };
	return { ...base, globOverrides: overrides };
}

function withGlobRemoved(base: Policy, idx: number): Policy {
	const overrides = [...(base.globOverrides ?? [])];
	overrides.splice(idx, 1);
	return { ...base, globOverrides: overrides };
}

function withIgnoreAdded(base: Policy): Policy {
	return { ...base, ignoreGlobs: [...(base.ignoreGlobs ?? []), ""] };
}

function withIgnoreSet(base: Policy, idx: number, val: string): Policy {
	const globs = [...(base.ignoreGlobs ?? [])];
	globs[idx] = val;
	return { ...base, ignoreGlobs: globs };
}

function withIgnoreRemoved(base: Policy, idx: number): Policy {
	const globs = [...(base.ignoreGlobs ?? [])];
	globs.splice(idx, 1);
	return { ...base, ignoreGlobs: globs };
}

function usePolicyDraft(ctl: GuardPolicyController) {
	const [open, setOpen] = useState(false);
	const [draft, setDraft] = useState<Policy | null>(null);

	const effectivePolicy: Policy = draft ?? ctl.policy ?? DEFAULT_POLICY;

	function openEditor() {
		if (!open) {
			setDraft(ctl.policy ? { ...ctl.policy } : { ...DEFAULT_POLICY });
		}
		setOpen((v) => !v);
	}

	function edit(fn: (base: Policy) => Policy) {
		setDraft((prev) => fn(prev ?? effectivePolicy));
	}

	function setTunable(key: TunableKey, raw: string) {
		const v = parseInt(raw, 10);
		if (!Number.isFinite(v)) return;
		setDraft((prev) => ({ ...(prev ?? effectivePolicy), [key]: v }));
	}

	return { open, draft, effectivePolicy, openEditor, edit, setTunable };
}

function DefaultLevelSection({ policy, onChange }: { policy: Policy; onChange: (l: PolicyLevel) => void }) {
	return (
		<div>
			<Eyebrow className="mb-2 flex-1">
				Default level
			</Eyebrow>
			<div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
				<LevelSelect
					value={policy.domainDefault ?? "normal"}
					onChange={onChange}
				/>
				<span
					style={{
						fontSize: "11.5px",
						color: "var(--color-fg-2)",
						lineHeight: 1.45,
						maxWidth: "48ch",
					}}
				>
					{LEVEL_DESCRIPTIONS[policy.domainDefault ?? "normal"]}
				</span>
			</div>
			<p
				style={{
					marginTop: 6,
					fontSize: "11px",
					color: "var(--color-fg-3)",
					lineHeight: 1.5,
				}}
			>
				Benign changes to <strong>normal</strong> or <strong>relaxed</strong> paths are recorded as
				versions you can diff and restore — they don&rsquo;t raise an alarm. Only unexpected or
				attack-shaped changes (and anything at <strong>strict</strong>) need review.
				Policy can quiet benign noise but never hides a{" "}
				<strong>critical-severity</strong> (attack-signature) change — those are always left
				open regardless of level.
			</p>
		</div>
	);
}

function GlobOverrideRow({
	o,
	idx,
	onPatch,
	onRemove,
}: {
	o: GlobOverride;
	idx: number;
	onPatch: (idx: number, patch: Partial<GlobOverride>) => void;
	onRemove: (idx: number) => void;
}) {
	return (
		<div
			style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}
		>
			<Input
				controlSize="sm"
				type="text"
				value={o.glob}
				placeholder="**/.claude/hooks/**"
				onChange={(e) => onPatch(idx, { glob: e.target.value })}
				className="min-w-[120px] flex-1 font-mono text-[11.5px]"
				aria-label={`Glob pattern ${idx + 1}`}
			/>
			<LevelSelect
				value={o.level}
				onChange={(l) => onPatch(idx, { level: l })}
			/>
			<Button
				type="button"
				variant="danger"
				size="sm"
				onClick={() => onRemove(idx)}
				aria-label={`Remove glob override ${idx + 1}`}
			>
				Remove
			</Button>
		</div>
	);
}

interface GlobOverridesProps {
	overrides: GlobOverride[];
	onAdd: () => void;
	onPatch: (idx: number, patch: Partial<GlobOverride>) => void;
	onRemove: (idx: number) => void;
}

function GlobOverridesSection({ overrides, onAdd, onPatch, onRemove }: GlobOverridesProps) {
	return (
		<div>
			<div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 8 }}>
				<Eyebrow className="mb-2 flex-1">
					Glob overrides{" "}
					<span style={{ fontWeight: 400, textTransform: "none", fontSize: "10.5px" }}>
						— first match wins
					</span>
				</Eyebrow>
				<Button type="button" variant="ghost" size="sm" onClick={onAdd}>
					+ Add
				</Button>
			</div>
			{overrides.length === 0 ? (
				<p style={{ fontSize: "11.5px", color: "var(--color-fg-3)" }}>
					No overrides — all paths use the domain default above.
				</p>
			) : (
				<div
					style={{
						display: "flex",
						flexDirection: "column",
						gap: 6,
					}}
				>
					{overrides.map((o, idx) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: ordered list, user-editable positional rows
						<GlobOverrideRow key={idx} o={o} idx={idx} onPatch={onPatch} onRemove={onRemove} />
					))}
				</div>
			)}
		</div>
	);
}

function IgnoreGlobRow({
	g,
	idx,
	onSet,
	onRemove,
}: {
	g: string;
	idx: number;
	onSet: (idx: number, val: string) => void;
	onRemove: (idx: number) => void;
}) {
	return (
		<div
			style={{ display: "flex", alignItems: "center", gap: 8 }}
		>
			<Input
				controlSize="sm"
				type="text"
				value={g}
				placeholder="**/.git/**"
				onChange={(e) => onSet(idx, e.target.value)}
				className="flex-1 font-mono text-[11.5px]"
				aria-label={`Ignore glob ${idx + 1}`}
			/>
			<Button
				type="button"
				variant="danger"
				size="sm"
				onClick={() => onRemove(idx)}
				aria-label={`Remove ignore pattern ${idx + 1}`}
			>
				Remove
			</Button>
		</div>
	);
}

interface IgnoreGlobsProps {
	globs: string[];
	onAdd: () => void;
	onSet: (idx: number, val: string) => void;
	onRemove: (idx: number) => void;
}

function IgnoreGlobsSection({ globs, onAdd, onSet, onRemove }: IgnoreGlobsProps) {
	return (
		<div>
			<div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 8 }}>
				<Eyebrow className="mb-2 flex-1">
					Ignore patterns{" "}
					<span style={{ fontWeight: 400, textTransform: "none", fontSize: "10.5px" }}>
						— not watched at all
					</span>
				</Eyebrow>
				<Button type="button" variant="ghost" size="sm" onClick={onAdd}>
					+ Add
				</Button>
			</div>
			{globs.length === 0 ? (
				<p style={{ fontSize: "11.5px", color: "var(--color-fg-3)" }}>
					No ignore patterns.
				</p>
			) : (
				<div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
					{globs.map((g, idx) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: ordered list, user-editable positional rows
						<IgnoreGlobRow key={idx} g={g} idx={idx} onSet={onSet} onRemove={onRemove} />
					))}
				</div>
			)}
		</div>
	);
}

const TUNABLES = [
	{
		key: "retentionDays",
		label: "Retention days",
		placeholder: "90",
		hint: "How long resolved-warning history rows are kept.",
	},
	{
		key: "debounceMS",
		label: "Debounce (ms)",
		placeholder: "1500",
		hint: "Min gap between two events for the same path.",
	},
	{
		key: "sessionWindowMS",
		label: "Session window (ms)",
		placeholder: "30000",
		hint: "How recent a governed session must be to count as active.",
	},
] as const;

function TunablesSection({ policy, onSet }: { policy: Policy; onSet: (key: TunableKey, raw: string) => void }) {
	return (
		<div>
			<Eyebrow className="mb-2 flex-1">
				Tunables
			</Eyebrow>
			<div style={{ display: "flex", gap: 16, flexWrap: "wrap" }}>
				{TUNABLES.map(({ key, label, placeholder, hint }) => (
					<div key={key} style={{ display: "flex", flexDirection: "column", gap: 4 }}>
						<Label htmlFor={`policy-${key}`} className="mb-0 text-[11.5px]">
							{label}
						</Label>
						<Input
							controlSize="sm"
							id={`policy-${key}`}
							type="number"
							min={1}
							value={policy[key] ?? ""}
							placeholder={placeholder}
							onChange={(e) => onSet(key, e.target.value)}
							className="w-[100px] text-[12px]"
						/>
						<span
							style={{
								fontSize: "10.5px",
								color: "var(--color-fg-3)",
								maxWidth: "22ch",
								lineHeight: 1.4,
							}}
						>
							{hint}
						</span>
					</div>
				))}
			</div>
		</div>
	);
}

export function PolicySaveRow({ ctl, draft }: { ctl: GuardPolicyController; draft: Policy | null }) {
	const locked = useRoleDisabled("config_admin", ctl.saving || !draft);
	return (
		<div style={{ display: "flex", alignItems: "center", gap: 10 }}>
			<Button
				type="button"
				variant="primary"
				size="sm"
				disabled={locked}
				title={roleLimit("config_admin")}
				onClick={() => {
					if (draft) void ctl.savePolicy(draft);
				}}
			>
				{ctl.saving ? "Saving…" : "Save policy"}
			</Button>
			{ctl.saved && (
				<span style={{ fontSize: "12px", color: "var(--ds-decision-allow)" }}>
					Policy saved and hot-applied.
				</span>
			)}
		</div>
	);
}

function PolicyEditorPanel({ ctl }: { ctl: GuardPolicyController }) {
	const { open, draft, effectivePolicy, openEditor, edit, setTunable } = usePolicyDraft(ctl);

	return (
		<section>
			<Button
				type="button"
				variant="outline"
				onClick={openEditor}
				className={`w-full justify-start gap-2 text-left ${open ? "rounded-b-none" : ""}`}
				aria-expanded={open}
			>
				<span aria-hidden="true" className="text-[10px] text-[var(--color-fg-3)]">
					{open ? "▾" : "▸"}
				</span>
				Integrity policy
				{ctl.isDefault && <Badge variant="gray">defaults</Badge>}
				{ctl.saved && <Badge variant="green">Saved</Badge>}
			</Button>

			{open && (
				<Card className="flex flex-col gap-[18px] rounded-t-none border-t-0 px-4 pb-4 pt-3.5">
					{ctl.error && (
						<Alert tone="critical">{ctl.error}</Alert>
					)}

					<DefaultLevelSection
						policy={effectivePolicy}
						onChange={(l) => edit((b) => withDomainDefault(b, l))}
					/>

					<GlobOverridesSection
						overrides={effectivePolicy.globOverrides ?? []}
						onAdd={() => edit(withGlobAdded)}
						onPatch={(idx, patch) => edit((b) => withGlobPatched(b, idx, patch))}
						onRemove={(idx) => edit((b) => withGlobRemoved(b, idx))}
					/>

					<IgnoreGlobsSection
						globs={effectivePolicy.ignoreGlobs ?? []}
						onAdd={() => edit(withIgnoreAdded)}
						onSet={(idx, val) => edit((b) => withIgnoreSet(b, idx, val))}
						onRemove={(idx) => edit((b) => withIgnoreRemoved(b, idx))}
					/>

					<TunablesSection policy={effectivePolicy} onSet={setTunable} />

					<PolicySaveRow ctl={ctl} draft={draft} />
				</Card>
			)}
		</section>
	);
}

const HARNESS_LABEL: Record<string, string> = {
	claude: "Claude Code",
	codex: "Codex",
	cursor: "Cursor",
	vscode: "VS Code",
};

function harnessLabel(h: string): string {
	return HARNESS_LABEL[h] ?? h.charAt(0).toUpperCase() + h.slice(1);
}

function groupByHarness(files: GuardFile[]): [string, GuardFile[]][] {
	const groups = new Map<string, GuardFile[]>();
	for (const f of files) {
		const key = f.harness || "other";
		const list = groups.get(key) ?? [];
		list.push(f);
		groups.set(key, list);
	}
	return [...groups.entries()];
}

function toastTone(ok: boolean): "ok" | "error" {
	return ok ? "ok" : "error";
}

function toggleToastText(ok: boolean, next: boolean, title: string): string {
	if (!ok) return "Could not change protection — check the daemon.";
	return next ? `${title} protection turned on.` : `${title} protection turned off.`;
}

function modeToastText(ok: boolean, next: "detect" | "prevent"): string {
	if (!ok) return "Could not change the mode — check the daemon.";
	return next === "prevent"
		? "Prevent changes is on — the AI agent is blocked from writing these files."
		: "Prevent changes is off — changes are detected but not blocked.";
}

function scanToastText(openNow: number, watched: number, noun: string): string {
	if (openNow > 0) {
		return `Re-check done — ${openNow} ${noun}${openNow === 1 ? "" : "s"} changed off baseline. See "Needs attention" below.`;
	}
	return `No changes — all ${watched} ${noun}${watched === 1 ? "" : "s"} match baseline.`;
}

function acceptConfirmText(f: GuardFile): string {
	return f.severity === "critical"
		? `This change to "${shortPath(f.path)}" matches an attack signature — accept it as the new baseline anyway? The current on-disk content becomes the known-good baseline and the alert clears. (Prior versions stay restorable.)`
		: `Accept the current content of "${shortPath(f.path)}" as the new known-good baseline? The change is kept and the alert clears. Prior versions stay restorable.`;
}

interface GuardCtx {
	config: GuardPageConfig;
	health: GuardHealthSnapshot & { refetch: () => void };
	guard: GuardController;
	toggle: GuardToggle;
	modeCtl: GuardModeController;
	unsupported: boolean;
	showToast: (msg: string, type: "ok" | "error") => void;
}

function useGuardToast() {
	const [toast, setToast] = useState<ToastState | null>(null);
	function showToast(msg: string, type: "ok" | "error") {
		setToast({ msg, type });
		after(5000, () => setToast(null));
	}
	return { toast, showToast };
}

function pickText(ok: boolean, okText: string, failText: string): string {
	return ok ? okText : failText;
}

function useGuardSwitches(ctx: GuardCtx) {
	const { config, health, guard, toggle, modeCtl, unsupported, showToast } = ctx;
	const unsupportedMsg = `${config.title} runs in the Go runtime. Open SigmaShake Desktop, or run the Go \`ssg\` build, to enable it — this build doesn't include the guard engine.`;

	async function handleToggle(next: boolean) {
		if (unsupported) {
			showToast(unsupportedMsg, "error");
			return;
		}
		const ok = await toggle.setEnabled(next);
		health.refetch();
		guard.refetch();
		showToast(toggleToastText(ok, next, config.title), toastTone(ok));
	}

	async function handleSetMode(next: "detect" | "prevent") {
		if (unsupported) {
			showToast(unsupportedMsg, "error");
			return;
		}
		if (next === "prevent") {
			if (
				!window.confirm(
					`Turn on Prevent changes for ${config.title}? This adds a DENY rule so the AI agent can't write these files. Your own edits and other agent work are unaffected — you can turn it off any time.`,
				)
			)
				return;
		}
		const ok = await modeCtl.setMode(next);
		modeCtl.refetch();
		showToast(modeToastText(ok, next), toastTone(ok));
	}

	return { handleToggle, handleSetMode };
}

function useGuardFileActions(ctx: GuardCtx) {
	const { health, guard, showToast } = ctx;

	async function handleRestoreVersion(f: GuardFile, v: GuardVersion) {
		if (
			!window.confirm(
				`Restore "${shortPath(f.path)}" to version ${v.shortHash}? The current on-disk content is overwritten with this version, and it becomes the new known-good baseline.`,
			)
		)
			return;
		const ok = await guard.restore(f.path, v.hash);
		health.refetch();
		showToast(
			pickText(
				ok,
				`Restored ${shortPath(f.path)} to version ${v.shortHash}.`,
				`Could not restore that version of ${shortPath(f.path)}.`,
			),
			toastTone(ok),
		);
	}

	async function handleRestore(f: GuardFile) {
		if (
			!window.confirm(
				`Restore "${shortPath(f.path)}" to its known-good baseline? The current on-disk content will be overwritten with the baselined version.`,
			)
		)
			return;
		const ok = await guard.restore(f.path);
		health.refetch();
		showToast(
			pickText(
				ok,
				`Restored ${shortPath(f.path)} from baseline.`,
				`Could not restore ${shortPath(f.path)}.`,
			),
			toastTone(ok),
		);
	}

	async function handleAccept(f: GuardFile) {
		if (!window.confirm(acceptConfirmText(f))) return;
		const ok = await guard.accept(f.path);
		health.refetch();
		showToast(
			pickText(
				ok,
				`Accepted ${shortPath(f.path)} as the new baseline.`,
				`Could not accept ${shortPath(f.path)}.`,
			),
			toastTone(ok),
		);
	}

	async function handleQuarantine(f: GuardFile) {
		if (
			!window.confirm(
				`Quarantine "${shortPath(f.path)}"? The changed file is moved aside to a quarantine copy (evidence is kept) and the known-good baseline is put back in its place.`,
			)
		)
			return;
		const ok = await guard.quarantine(f.path);
		health.refetch();
		showToast(
			pickText(
				ok,
				`Quarantined ${shortPath(f.path)}; baseline restored.`,
				`Could not quarantine ${shortPath(f.path)}.`,
			),
			toastTone(ok),
		);
	}

	return { handleRestoreVersion, handleRestore, handleAccept, handleQuarantine };
}

function useGuardScan(ctx: GuardCtx) {
	const { config, health, guard, showToast } = ctx;

	async function handleScan() {
		const ok = await guard.scanNow();
		health.refetch();
		guard.refetch();
		if (!ok) {
			showToast("Re-check couldn't reach the daemon — try again.", "error");
			return;
		}
		const openNow = guard.files.filter((f) => f.state === "drift").length;
		const watched = health.protectedFileCount || guard.count;
		showToast(scanToastText(openNow, watched, config.itemNoun), "ok");
	}

	return { handleScan };
}

function useGuardActions(ctx: GuardCtx) {
	return { ...useGuardSwitches(ctx), ...useGuardFileActions(ctx), ...useGuardScan(ctx) };
}

type GuardActions = ReturnType<typeof useGuardActions>;

function AutoProtectedLine({ status, fileCount, noun }: { status: GuardStatus; fileCount: number; noun: string }) {
	const watched = (
		<>
			{" "}· auto-monitored · {fileCount} {noun}
			{fileCount === 1 ? "" : "s"} watched
		</>
	);
	return (
		<p
			style={{
				fontSize: "13px",
				color: "var(--color-fg-1)",
				lineHeight: 1.5,
				marginTop: 10,
				fontWeight: 500,
			}}
		>
			{status === "tamper" ? (
				<>
					<span style={toneTextStyle("var(--ds-decision-block)")}>Tamper detected</span>
					{watched}
				</>
			) : status === "attention" ? (
				<>
					<span style={{ color: "var(--ds-decision-ask)" }}>Changes to review</span>
					{watched}
				</>
			) : status === "stale" ? (
				<>
					<span style={{ color: "var(--ds-decision-ask)" }}>Re-checking</span>
					{watched}
				</>
			) : (
				<>
					<span style={{ color: "var(--ds-decision-allow)" }}>Protected</span>
					{watched}
				</>
			)}
		</p>
	);
}

function HealthMetrics({ health, fileCount, noun }: { health: GuardHealthSnapshot; fileCount: number; noun: string }) {
	return (
		<>
			<Badge variant="outline" className="h-auto gap-2 py-1" title={`Protected ${noun}s currently watched.`}>
				<span
					className="font-semibold tabular-nums"
					style={{
						color: health.enabled ? "var(--ds-decision-allow)" : "var(--color-fg-2)",
						fontSize: "15px",
						lineHeight: 1,
					}}
				>
					<CountUp to={fileCount} duration={0.8} />
				</span>
				<span style={{ color: "var(--color-fg-3)", fontSize: "11px" }}>files watched</span>
			</Badge>
			{health.driftOpenCount > 0 && (
				<Badge
					variant={health.driftCriticalOpen > 0 ? "red" : "amber"}
					title="Open (unresolved) changes detected on protected files — these need review."
				>
					{health.driftOpenCount} need{health.driftOpenCount === 1 ? "s" : ""} review
				</Badge>
			)}
			{health.driftLast24h > 0 && health.driftOpenCount === 0 && (
				<span
					style={{ fontSize: "11.5px", color: "var(--color-fg-3)" }}
					title="Changes seen in the last 24 hours — all versioned and resolved. A large count here is normal under active agent use."
				>
					{health.driftLast24h} versioned (24 h) — protected
				</span>
			)}
			{health.lastScanAt > 0 && (
				<span
					style={{ fontSize: "11.5px", color: "var(--color-fg-3)" }}
					title="When the auto-monitor last checked every protected file."
				>
					Last checked {relativeTime(Math.floor(health.lastScanAt / 1000))}
				</span>
			)}
		</>
	);
}

function DisabledNote({ enabled, health, title }: { enabled: boolean; health: GuardHealthSnapshot; title: string }) {
	if (!enabled) {
		return (
			<Alert tone="info" className="mt-3">
				{title} protection is turned <strong>off</strong>. Your baselines and
				version history are kept — turn it back on above to resume watching for
				tampering.
			</Alert>
		);
	}
	if (health.enabled || !health.present) return null;
	return (
		<Alert tone="info" className="mt-3">
			Protection is starting up. The protected-files watcher runs in the shipped
			SigmaShake (Go) daemon; if you're on the legacy escape-hatch runtime it
			reports off here honestly.
		</Alert>
	);
}

interface GuardHeroProps {
	config: GuardPageConfig;
	health: GuardHealthSnapshot;
	toggle: GuardToggle;
	modeCtl: GuardModeController;
	scanning: boolean;
	unsupported: boolean;
	fileCount: number;
	actions: GuardActions;
}

function GuardHero({ config, health, toggle, modeCtl, scanning, unsupported, fileCount, actions }: GuardHeroProps) {
	const look = statusLook(health.status);
	const scanLocked = useRoleDisabled("config_admin", scanning || !toggle.enabled);
	return (
		<Card
			size="lg"
			className="relative p-5"
		>
			<Eyebrow className="mb-2">{config.overline}</Eyebrow>
			<div className="flex items-center gap-3 flex-wrap" style={{ marginBottom: 8 }}>
				<h1
					className="font-semibold tracking-tight leading-tight"
					style={{ color: "var(--color-fg-0)", fontSize: "20px", letterSpacing: "-0.015em" }}
				>
					{config.heading}
				</h1>
				<StatusPill
					tone={TONE_PILL[look.tone]}
					title={`Live protection status for your watched AI-agent ${config.itemNoun}s.`}
				>
					{look.label}
				</StatusPill>
			</div>
			<p style={{ fontSize: "13.5px", color: "var(--color-fg-2)", lineHeight: 1.55, maxWidth: "60ch" }}>
				{config.description}
			</p>

			{toggle.enabled && health.enabled && (
				<AutoProtectedLine status={health.status} fileCount={fileCount} noun={config.itemNoun} />
			)}

			<div className="flex items-center gap-3 flex-wrap mt-4">
				<HealthMetrics health={health} fileCount={fileCount} noun={config.itemNoun} />
				<div style={{ marginLeft: "auto", display: "flex", gap: 8, alignItems: "center" }}>
					{!unsupported && (
						<ProtectionToggle
							on={toggle.enabled}
							busy={toggle.toggling}
							label={config.title}
							onToggle={(next) => void actions.handleToggle(next)}
						/>
					)}
					<span className="shrink-0 inline-block">
						<ClickSpark sparkColor="var(--ds-link)">
							<Button
								type="button"
								variant="ghost"
								size="sm"
								disabled={scanLocked}
								onClick={() => void actions.handleScan()}
								title={roleLimit(
									"config_admin",
									toggle.enabled
										? "Optional: force an immediate re-check now (protection already runs automatically)."
										: "Turn protection on to re-check.",
								)}
							>
								{scanning ? "Re-checking…" : "Re-check now"}
							</Button>
						</ClickSpark>
					</span>
				</div>
			</div>

			<PreventToggle
				mode={modeCtl.mode}
				busy={modeCtl.busy}
				disabled={!toggle.enabled}
				label={config.title}
				onSet={(next) => void actions.handleSetMode(next)}
			/>

			<DisabledNote enabled={toggle.enabled} health={health} title={config.title} />
		</Card>
	);
}

function UnsupportedAlert({ title }: { title: string }) {
	return (
		<Alert tone="warn" title={`${title} is not available in this runtime.`}>
			It runs in the Go <code>ssg</code> daemon — the binary shipped with SigmaShake Desktop and the
			default install. This dashboard is currently served by the legacy Bun escape-hatch shell, which
			does not include the guard engine, so protection can't be turned on here. Open SigmaShake Desktop,
			or run the Go <code>ssg serve</code> build, to enable {title}.
		</Alert>
	);
}

interface RosterProps {
	guard: GuardController;
	config: GuardPageConfig;
	watchedFiles: GuardFile[];
	renderRow: (f: GuardFile) => React.ReactNode;
}

function RosterSection({ guard, config, watchedFiles, renderRow }: RosterProps) {
	return (
		<section>
			<div className="flex items-center gap-2 mb-3">
				<Eyebrow>PROTECTED FILES</Eyebrow>
			</div>
			{guard.loading ? (
				<div
					role={guard.files.length === 0 ? "status" : undefined}
					aria-busy={guard.files.length === 0 ? "true" : undefined}
				>
					<EmptyState title="Loading protected files…" />
				</div>
			) : guard.files.length === 0 ? (
				<EmptyState title={config.emptyRoster} />
			) : config.groupByHarness ? (
				<div className="space-y-5">
					{groupByHarness(watchedFiles).map(([harness, rows]) => (
						<div key={harness}>
							<Eyebrow className="mb-2">
								{harnessLabel(harness)} — {rows.length} file{rows.length === 1 ? "" : "s"}
							</Eyebrow>
							<div>{rows.map(renderRow)}</div>
						</div>
					))}
				</div>
			) : (
				<div>{watchedFiles.map(renderRow)}</div>
			)}
		</section>
	);
}

export function GuardPage({ config }: { config: GuardPageConfig }) {
	const health = config.useHealth();
	const guard = config.useController();
	const toggle = config.useToggle();
	const modeCtl = config.useMode();
	const { events, connected } = config.useEvents();
	const policyCtl = config.usePolicy();
	const { toast, showToast } = useGuardToast();

	const driftedFiles = guard.files.filter((f) => f.state === "drift");
	const watchedFiles = guard.files.filter((f) => f.state !== "drift");

	const unsupported = health.supported === false;

	const actions = useGuardActions({
		config,
		health,
		guard,
		toggle,
		modeCtl,
		unsupported,
		showToast,
	});

	const fileCount = health.protectedFileCount || guard.count;

	function renderRow(f: GuardFile) {
		return (
			<FileRow
				key={f.path}
				file={f}
				busy={guard.busyPath === f.path}
				onRestore={(file) => void actions.handleRestore(file)}
				onAccept={(file) => void actions.handleAccept(file)}
				onQuarantine={(file) => void actions.handleQuarantine(file)}
				onRestoreVersion={(file, v) => void actions.handleRestoreVersion(file, v)}
				fetchHistory={guard.fetchHistory}
				fetchDiff={guard.diff}
			/>
		);
	}

	return (
		<div className="max-w-3xl mx-auto space-y-8">
			{unsupported && <UnsupportedAlert title={config.title} />}
			<ConditionalElectricBorder active={health.status === "tamper"}>
				<GuardHero
					config={config}
					health={health}
					toggle={toggle}
					modeCtl={modeCtl}
					scanning={guard.scanning}
					unsupported={unsupported}
					fileCount={fileCount}
					actions={actions}
				/>
			</ConditionalElectricBorder>

			{toast && <Toast toast={toast} />}

			{driftedFiles.length > 0 && (
				<section>
					<Eyebrow className="mb-3">
						NEEDS ATTENTION — {driftedFiles.length} CHANGED FILE
						{driftedFiles.length === 1 ? "" : "S"}
					</Eyebrow>
					<div>{driftedFiles.map(renderRow)}</div>
				</section>
			)}

			<RosterSection
				guard={guard}
				config={config}
				watchedFiles={watchedFiles}
				renderRow={renderRow}
			/>

			<PolicyEditorPanel ctl={policyCtl} />

			<EventFeed
				events={events}
				connected={connected}
				emptyCopy={config.feedEmpty}
				driftOpenCount={health.driftOpenCount}
				driftLast24h={health.driftLast24h}
			/>

			<div style={{ borderTop: "1px solid var(--color-line-0)", paddingTop: 16 }}>
				<p style={{ fontSize: "11px", color: "var(--color-fg-3)", lineHeight: 1.6, maxWidth: "64ch" }}>
					{config.footer}
				</p>
			</div>
		</div>
	);
}
