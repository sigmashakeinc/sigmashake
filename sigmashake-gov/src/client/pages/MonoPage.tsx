import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ClickSpark } from "../components/bits";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { after } from "../lib/timers";
import {
	addGoal,
	type Board,
	type BoardGoal,
	type BoardNode,
	isRemoteNode,
	loadBoard,
	layoutGroup,
	nodeKey,
	pruneGone,
	saveBoard,
	sessionIds,
} from "../mono/board";
import { migrateThemeId } from "../hooks/useTheme";
import { HostPicker } from "../mono/HostPickerView";
import {
	buildPickerModel,
	DEFAULT_SELECTION,
	describeHostsFailure,
	type HostPickerModel,
	type HostScope,
	loadRemoteRoots,
	localOnlyModel,
	type PickerSelection,
	reconcileSelection,
	type ResolvedTargets,
	resolveTargets,
	saveRemoteRoots,
	setScope,
	toggleHost,
} from "../mono/hostPicker";
import {
	badgeFor,
	isUnreachable,
	type LaunchOutcome,
	loadProjects,
	mentionsSessionsLink,
	nextUnknownCounts,
	POLL_MS,
	probeSessions,
	type ProjectsResult,
	type SessionStatus,
	SESSIONS_PATH,
} from "../mono/launch";
import { LaunchConfirm } from "../mono/LaunchConfirm";
import {
	type Leg,
	type LegPlan,
	legLabel,
	planAgentLegs,
	planCommandLegs,
	runLegs,
} from "../mono/legs";
import { FactoryPanel, MailboxPanel, MonoTabBar, SwarmPanel, TabPanel } from "../mono/MonoTabs";
import { ParityPanel } from "../mono/ParityEvidence";
import {
	buildSubPrompt,
	cleanText,
	MAX_GOAL_CHARS,
	promptProblem,
} from "../mono/prompt";
import { pillTone, RemoteWindowNode } from "../mono/RemoteWindowNode";
import { SessionTracker } from "../mono/SessionTracker";
import { openTracked, type TrackerRow } from "../mono/tracker";
import {
	MAX_SESSIONS,
	type MonoProject,
	type ProjectMatch,
	routeGoal,
} from "../mono/route";
import { DEFAULT_TAB, type MonoTab, parseTab, tabSearch } from "../mono/tabs";
import { fetchHosts } from "../terminal/hosts";
import { Terminal } from "../terminal/Terminal";
import { themeForPreset } from "../terminal/theme";
import type { ITheme } from "@xterm/xterm";
import "../mono/mono-design.css";

type InputMode = "agent" | "command";

interface ChatMessage {
	role: "you" | "mono";
	text: string;
}

interface PlanDraft {
	kind: "agent";
	goal: string;
	chips: ProjectMatch[];
	selected: string[];
	prompts: Record<string, string>;
}

interface CommandDraft {
	kind: "command";
	command: string;
}

type Draft = PlanDraft | CommandDraft;

const WELCOME: ChatMessage = {
	role: "mono",
	text: `Pick the hosts, then describe a goal or type a command. I start up to ${MAX_SESSIONS} governed sessions in all, one after the other.`,
};

function presetTerminalTheme(): ITheme {
	if (typeof document === "undefined") return themeForPreset(null);
	return themeForPreset(migrateThemeId(document.documentElement.getAttribute("data-theme")));
}

function usePresetTerminalTheme(): ITheme {
	const [theme, setTheme] = useState<ITheme>(presetTerminalTheme);
	useEffect(() => {
		const update = () => setTheme(presetTerminalTheme());
		update();
		const observer = new MutationObserver(update);
		observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
		return () => observer.disconnect();
	}, []);
	return theme;
}

const PENDING_MODEL: HostPickerModel = localOnlyModel("");

function newGoalId(): string {
	return `g${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
}

function makeDraft(goal: string, projects: readonly MonoProject[], matches: ProjectMatch[], selected: string[]): PlanDraft {
	const prompts: Record<string, string> = {};
	for (const match of matches) {
		const project = projects.find((p) => p.slug === match.slug);
		if (project) prompts[match.slug] = buildSubPrompt(goal, project);
	}
	return { kind: "agent", goal, chips: matches, selected, prompts };
}

export function MonoPage() {
	const [tab, setTab] = useState<MonoTab>(() =>
		typeof window === "undefined" ? DEFAULT_TAB : parseTab(window.location.search),
	);
	const selectTab = useCallback((next: MonoTab) => {
		setTab(next);
		const { pathname, search, hash } = window.location;
		window.history.replaceState(window.history.state, "", `${pathname}${tabSearch(search, next)}${hash}`);
	}, []);
	useEffect(() => {
		const sync = () => setTab(parseTab(window.location.search));
		window.addEventListener("popstate", sync);
		return () => window.removeEventListener("popstate", sync);
	}, []);
	return (
		<div className="mono-page flex flex-col gap-3" data-enterprise="">
			<MonoTabBar tab={tab} onSelect={selectTab} />
			<TabPanel tab="launch" active={tab === "launch"}>
				<LaunchTab />
			</TabPanel>
			<TabPanel tab="swarm" active={tab === "swarm"}>
				{tab === "swarm" && <SwarmPanel />}
			</TabPanel>
			<TabPanel tab="mailbox" active={tab === "mailbox"}>
				{tab === "mailbox" && <MailboxPanel />}
			</TabPanel>
			<TabPanel tab="factory" active={tab === "factory"}>
				{tab === "factory" && <FactoryPanel />}
			</TabPanel>
			<TabPanel tab="parity" active={tab === "parity"}>
				{tab === "parity" && <ParityPanel />}
			</TabPanel>
		</div>
	);
}

type SessionProbes = Awaited<ReturnType<typeof probeSessions>>;

function readProbes(
	pending: readonly string[],
	probes: SessionProbes,
	dead: Set<string>,
): { gone: Set<string>; next: Record<string, SessionStatus> } {
	const gone = new Set<string>();
	const next: Record<string, SessionStatus> = {};
	for (const id of pending) {
		const probe = probes[id];
		if (probe?.kind === "gone") {
			gone.add(id);
			dead.add(id);
		} else if (probe?.kind === "ok") {
			next[id] = probe.status;
			if (!probe.status.alive) dead.add(id);
		}
	}
	return { gone, next };
}

interface SessionPollDeps {
	deadRef: { current: Set<string> };
	unknownRef: { current: Record<string, number> };
	setStatuses: React.Dispatch<React.SetStateAction<Record<string, SessionStatus>>>;
	setUnreachable: React.Dispatch<React.SetStateAction<ReadonlySet<string>>>;
	setBoard: React.Dispatch<React.SetStateAction<Board>>;
}

function startSessionPolling(ids: readonly string[], deps: SessionPollDeps): () => void {
	let active = true;
	let cancelTimer: (() => void) | null = null;
	const polled = (id: string) =>
		!deps.deadRef.current.has(id) && !isUnreachable(deps.unknownRef.current, id);
	const tick = async () => {
		const pending = ids.filter(polled);
		if (pending.length === 0) return;
		const probes = await probeSessions(pending);
		if (!active) return;
		deps.unknownRef.current = nextUnknownCounts(deps.unknownRef.current, probes);
		const { gone, next } = readProbes(pending, probes, deps.deadRef.current);
		deps.setStatuses((prev) => ({ ...prev, ...next }));
		if (gone.size > 0) deps.setBoard((prev) => pruneGone(prev, gone));
		deps.setUnreachable(new Set(ids.filter((id) => isUnreachable(deps.unknownRef.current, id))));
		if (ids.some(polled)) {
			cancelTimer = after(POLL_MS, () => void tick());
		}
	};
	void tick();
	return () => {
		active = false;
		cancelTimer?.();
	};
}

function useSessionPolling(board: Board, setBoard: React.Dispatch<React.SetStateAction<Board>>) {
	const [statuses, setStatuses] = useState<Record<string, SessionStatus>>({});
	const [unreachable, setUnreachable] = useState<ReadonlySet<string>>(new Set());
	const [pollRun, setPollRun] = useState(0);
	const deadRef = useRef<Set<string>>(new Set());
	const unknownRef = useRef<Record<string, number>>({});

	const idsKey = sessionIds(board).join(",");
	useEffect(() => {
		const ids = idsKey === "" ? [] : idsKey.split(",");
		return startSessionPolling(ids, { deadRef, unknownRef, setStatuses, setUnreachable, setBoard });
	}, [idsKey, pollRun, setBoard]);

	const retry = (id: string) => {
		const { [id]: _reset, ...rest } = unknownRef.current;
		unknownRef.current = rest;
		setUnreachable((prev) => new Set([...prev].filter((other) => other !== id)));
		setPollRun((n) => n + 1);
	};

	const resetPolling = () => {
		deadRef.current = new Set();
		unknownRef.current = {};
		setUnreachable(new Set());
		setStatuses({});
	};

	return { statuses, unreachable, retry, resetPolling };
}

function useProjects(): { projectsResult: ProjectsResult | null; projects: MonoProject[] } {
	const [projectsResult, setProjectsResult] = useState<ProjectsResult | null>(null);
	useEffect(() => {
		let active = true;
		void loadProjects().then((result) => {
			if (active) setProjectsResult(result);
		});
		return () => {
			active = false;
		};
	}, []);
	const projects = useMemo<MonoProject[]>(
		() => (projectsResult?.kind === "ok" ? projectsResult.projects : []),
		[projectsResult],
	);
	return { projectsResult, projects };
}

function useHostPicker(say: (role: ChatMessage["role"], text: string) => void) {
	const [hostModel, setHostModel] = useState<HostPickerModel | null>(null);
	const [hostsLoading, setHostsLoading] = useState(false);
	const [hostsAt, setHostsAt] = useState(() => Date.now());
	const [selection, setSelection] = useState<PickerSelection>(DEFAULT_SELECTION);
	const selectionRef = useRef<PickerSelection>(DEFAULT_SELECTION);

	const changeSelection = useCallback((next: PickerSelection) => {
		selectionRef.current = next;
		setSelection(next);
	}, []);

	const refreshHosts = useCallback(async () => {
		setHostsLoading(true);
		const result = await fetchHosts();
		const next =
			result.kind === "success"
				? buildPickerModel(result.data)
				: localOnlyModel(describeHostsFailure(result));
		setHostModel(next);
		setHostsAt(Date.now());
		setHostsLoading(false);
		const fitted = reconcileSelection(selectionRef.current, next);
		changeSelection(fitted.selection);
		if (fitted.dropped.length > 0) {
			say("mono", `Removed from the selection, because they are offline: ${fitted.dropped.join(", ")}.`);
		}
	}, [changeSelection, say]);

	useEffect(() => {
		void refreshHosts();
	}, [refreshHosts]);

	return { hostModel, hostsLoading, hostsAt, selection, changeSelection, refreshHosts };
}

function outcomeText(outcome: LaunchOutcome, leg: Leg): string {
	if (outcome.ok) return `Started ${legLabel(leg)}.`;
	return `Could not start ${legLabel(leg)} (${outcome.code ?? "error"}): ${outcome.message}`;
}

function errorText(err: unknown): string {
	return err instanceof Error ? err.message : String(err);
}

function useLaunch(
	projects: readonly MonoProject[],
	say: (role: ChatMessage["role"], text: string) => void,
	setBoard: React.Dispatch<React.SetStateAction<Board>>,
	setDraft: React.Dispatch<React.SetStateAction<Draft | null>>,
) {
	const [launching, setLaunching] = useState(false);
	const [pendingPlan, setPendingPlan] = useState<LegPlan | null>(null);

	const run = async (toRun: LegPlan, goal: string, confirmed: boolean) => {
		if (launching) return;
		setPendingPlan(null);
		setLaunching(true);
		try {
			const outcomes = await runLegs(toRun, projects, confirmed, fetch, (outcome, leg) =>
				say("mono", outcomeText(outcome, leg)),
			);
			setBoard((prev) => addGoal(prev, newGoalId(), goal, outcomes));
			setDraft(null);
		} catch (err) {
			say("mono", errorText(err));
		} finally {
			setLaunching(false);
		}
	};

	const launch = (plan: LegPlan | null, goalText: string) => {
		if (!plan || plan.blocked || launching) return;
		if (plan.needsConfirm) setPendingPlan(plan);
		else void run(plan, goalText, false);
	};

	return { launching, pendingPlan, setPendingPlan, run, launch };
}

function buildPlan(
	draft: Draft | null,
	scope: HostScope,
	targets: ResolvedTargets["targets"],
	projects: readonly MonoProject[],
	remoteRoots: Record<string, string>,
): LegPlan | null {
	if (!draft) return null;
	if (draft.kind === "command") {
		return planCommandLegs({ scope, targets, command: draft.command });
	}
	return planAgentLegs({
		scope,
		targets,
		goal: draft.goal,
		requests: draft.selected.map((slug) => ({ slug, prompt: draft.prompts[slug] ?? "" })),
		projects,
		remoteRoots,
	});
}

function goalTextOf(draft: Draft | null): string {
	if (draft?.kind === "command") return `$ ${draft.command}`;
	return draft?.goal ?? "";
}

function isReady(mode: InputMode, projectsResult: ProjectsResult | null): boolean {
	return mode === "command" || projectsResult?.kind === "ok";
}

function matchedMessage(count: number): string {
	if (count === 0) return "No project matched - add one.";
	return `${count} project${count === 1 ? "" : "s"} matched. Review the plan, then launch.`;
}

function draftFromInput(
	text: string,
	mode: InputMode,
	projects: readonly MonoProject[],
): { draft: Draft; reply: string } {
	if (mode === "command") {
		return {
			draft: { kind: "command", command: text },
			reply: "Command ready. Check the hosts, then launch.",
		};
	}
	const routed = routeGoal(text, projects);
	return {
		draft: makeDraft(text, projects, routed.matches, routed.selected),
		reply: matchedMessage(routed.matches.length),
	};
}

function toggleSlug(d: Draft | null, slug: string): Draft | null {
	if (!d || d.kind !== "agent") return d;
	return {
		...d,
		selected: d.selected.includes(slug) ? d.selected.filter((s) => s !== slug) : [...d.selected, slug],
	};
}

function withProject(d: Draft | null, slug: string, project: MonoProject): Draft | null {
	if (!d || d.kind !== "agent") return d;
	return {
		...d,
		chips: [...d.chips, { slug, score: 0, reason: "added by you" }],
		selected: [...d.selected, slug],
		prompts: { ...d.prompts, [slug]: buildSubPrompt(d.goal, project) },
	};
}

function addProjectTo(
	projects: readonly MonoProject[],
	setDraft: React.Dispatch<React.SetStateAction<Draft | null>>,
	slug: string,
): void {
	const project = projects.find((p) => p.slug === slug);
	if (!project) return;
	setDraft((d) => withProject(d, slug, project));
}

function openOnCanvas(
	board: Board,
	row: TrackerRow,
	setMaximized: (key: string | null) => void,
	setBoard: React.Dispatch<React.SetStateAction<Board>>,
): void {
	const opened = openTracked(board, row, newGoalId());
	if (opened.maximize !== null) setMaximized(opened.maximize);
	else setBoard(opened.board);
}

function toggledKey(current: string | null, key: string): string | null {
	return current === key ? null : key;
}

function withPrompt(d: Draft | null, slug: string, text: string): Draft | null {
	if (!d || d.kind !== "agent") return d;
	return { ...d, prompts: { ...d.prompts, [slug]: text } };
}

function useEscapeToRestore(maximized: string | null, setMaximized: (key: string | null) => void): void {
	useEffect(() => {
		if (maximized === null) return;
		const onKey = (event: KeyboardEvent) => {
			if (event.key === "Escape") setMaximized(null);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [maximized, setMaximized]);
}

function ChatLog({
	messages,
	projectsResult,
	projects,
}: {
	messages: readonly ChatMessage[];
	projectsResult: ProjectsResult | null;
	projects: readonly MonoProject[];
}) {
	return (
		<div role="log" aria-live="polite" className="flex flex-col gap-2">
			{messages.map((m, i) => (
				<p
					key={`${m.role}-${i}`}
					className={`mono-chat-line text-xs ${
						m.role === "you"
							? "self-end bg-[var(--bg-subtle)]"
							: "self-start text-[var(--text-secondary)]"
					}`}
				>
					<span className="sr-only">{m.role === "you" ? "You: " : "Mono: "}</span>
					{m.text}
				</p>
			))}
			{projectsResult === null && <p className="mono-help">Loading projects…</p>}
			{projectsResult?.kind === "error" && (
				<p role="alert" className="mono-error">
					{projectsResult.message}
				</p>
			)}
			{projectsResult?.kind === "ok" && projects.length === 0 && (
				<p className="mono-help">
					No projects found under {projectsResult.root || "the daemon directory"}.
				</p>
			)}
		</div>
	);
}

function DraftCards({
	draft,
	projects,
	plan,
	resolved,
	launching,
	pendingPlan,
	onToggle,
	onAdd,
	onEdit,
	onLaunch,
	onConfirm,
	onCancel,
}: {
	draft: Draft | null;
	projects: readonly MonoProject[];
	plan: LegPlan | null;
	resolved: ResolvedTargets;
	launching: boolean;
	pendingPlan: LegPlan | null;
	onToggle: (slug: string) => void;
	onAdd: (slug: string) => void;
	onEdit: (slug: string, text: string) => void;
	onLaunch: () => void;
	onConfirm: (plan: LegPlan) => void;
	onCancel: () => void;
}) {
	return (
		<>
			{draft?.kind === "agent" && (
				<PlanCard
					draft={draft}
					projects={projects}
					plan={plan}
					skippedHosts={resolved.skipped.map((host) => host.key)}
					hasRemote={resolved.targets.some((target) => target.runner !== null)}
					launching={launching}
					onToggle={onToggle}
					onAdd={onAdd}
					onEdit={onEdit}
					onLaunch={onLaunch}
				/>
			)}
			{draft?.kind === "command" && (
				<CommandCard
					draft={draft}
					plan={plan}
					skippedHosts={resolved.skipped.map((host) => host.key)}
					launching={launching}
					onLaunch={onLaunch}
				/>
			)}
			{pendingPlan && (
				<LaunchConfirm plan={pendingPlan} onConfirm={() => onConfirm(pendingPlan)} onCancel={onCancel} />
			)}
		</>
	);
}

function ChatForm({
	mode,
	setMode,
	input,
	setInput,
	ready,
	launching,
	onSend,
}: {
	mode: InputMode;
	setMode: (mode: InputMode) => void;
	input: string;
	setInput: (input: string) => void;
	ready: boolean;
	launching: boolean;
	onSend: () => void;
}) {
	return (
		<form
			className="flex flex-col gap-2"
			onSubmit={(event) => {
				event.preventDefault();
				onSend();
			}}
		>
			<div role="radiogroup" aria-label="Input mode" className="flex items-center gap-4">
				<label className="flex items-center gap-1">
					<input
						type="radio"
						name="mono-mode"
						value="agent"
						checked={mode === "agent"}
						onChange={() => setMode("agent")}
					/>
					<span>Agent goal</span>
				</label>
				<label className="flex items-center gap-1">
					<input
						type="radio"
						name="mono-mode"
						value="command"
						checked={mode === "command"}
						onChange={() => setMode("command")}
					/>
					<span>Raw command</span>
				</label>
			</div>
			<label htmlFor="mono-goal" className="sr-only">
				{mode === "agent" ? "Goal for the monorepo" : "Command to run on the hosts"}
			</label>
			<textarea
				id="mono-goal"
				className="ss-textarea"
				placeholder={
					mode === "agent"
						? "Describe a goal. Enter sends. Shift+Enter adds a line."
						: "Type one command. Enter sends. It runs in the governed desktop-exec session of each host."
				}
				value={input}
				maxLength={MAX_GOAL_CHARS}
				disabled={!ready || launching}
				onChange={(event) => setInput(event.target.value)}
				onKeyDown={(event) => {
					if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
						event.preventDefault();
						onSend();
					}
				}}
			/>
			<span className="inline-block self-end">
				<ClickSpark sparkColor="var(--ss-brand)">
					<button
						type="submit"
						className="ss-btn ss-btn--accent"
						disabled={cleanText(input) === "" || !ready || launching}
					>
						Send
					</button>
				</ClickSpark>
			</span>
		</form>
	);
}

function CanvasPane({
	board,
	statuses,
	unreachable,
	maximized,
	localLabel,
	localOs,
	onOpenTracked,
	onMaximize,
	onRetry,
	onClear,
}: {
	board: Board;
	statuses: Record<string, SessionStatus>;
	unreachable: ReadonlySet<string>;
	maximized: string | null;
	localLabel: string;
	localOs: HostPickerModel["localPlatform"];
	onOpenTracked: (row: TrackerRow) => void;
	onMaximize: (key: string) => void;
	onRetry: (id: string) => void;
	onClear: () => void;
}) {
	return (
		<div className="flex min-w-0 flex-1 flex-col gap-3">
			<div className="max-h-[40%] shrink-0 overflow-auto">
				<SessionTracker localLabel={localLabel} localOs={localOs} onOpen={onOpenTracked} />
			</div>
			<section className="ss-box mono-scroll min-h-0 min-w-0 flex-1 p-3" aria-label="Mono canvas">
				{board.goals.length === 0 ? (
					<p className="mono-help p-6">
						No sessions yet. Confirm a plan and the sessions appear here.
					</p>
				) : (
					<>
						<div className="mb-2 flex justify-end">
							<button type="button" className="ss-btn ss-btn--sm" onClick={onClear}>
								Clear board
							</button>
						</div>
						{board.goals.map((goal) => (
							<GoalGroup
								key={goal.id}
								goal={goal}
								statuses={statuses}
								unreachable={unreachable}
								maximized={maximized}
								onMaximize={onMaximize}
								onRetry={onRetry}
							/>
						))}
					</>
				)}
			</section>
		</div>
	);
}

function LaunchTab() {
	const { projectsResult, projects } = useProjects();
	const [messages, setMessages] = useState<ChatMessage[]>([WELCOME]);
	const [input, setInput] = useState("");
	const [mode, setMode] = useState<InputMode>("agent");
	const [draft, setDraft] = useState<Draft | null>(null);
	const [remoteRoots, setRemoteRoots] = useState<Record<string, string>>(() => loadRemoteRoots());
	const [board, setBoard] = useState<Board>(() => loadBoard());
	const [maximized, setMaximized] = useState<string | null>(null);

	const say = useCallback((role: ChatMessage["role"], text: string) => {
		setMessages((prev) => [...prev, { role, text }]);
	}, []);

	const { hostModel, hostsLoading, hostsAt, selection, changeSelection, refreshHosts } = useHostPicker(say);
	const model = hostModel ?? PENDING_MODEL;
	const resolved = useMemo(() => resolveTargets(model, selection), [model, selection]);
	const { launching, pendingPlan, setPendingPlan, run, launch } = useLaunch(projects, say, setBoard, setDraft);

	useEffect(() => {
		saveBoard(board);
	}, [board]);

	useEffect(() => {
		setPendingPlan(null);
	}, [selection, draft, remoteRoots, setPendingPlan]);

	const { statuses, unreachable, retry, resetPolling } = useSessionPolling(board, setBoard);

	useEscapeToRestore(maximized, setMaximized);

	const plan = useMemo<LegPlan | null>(
		() => buildPlan(draft, selection.scope, resolved.targets, projects, remoteRoots),
		[draft, selection.scope, resolved.targets, projects, remoteRoots],
	);

	const ready = isReady(mode, projectsResult);

	const send = useCallback(() => {
		const text = cleanText(input);
		if (text === "" || launching || !ready) return;
		setInput("");
		say("you", mode === "command" ? `$ ${text}` : text);
		const next = draftFromInput(text, mode, projects);
		setDraft(next.draft);
		say("mono", next.reply);
	}, [input, launching, ready, mode, projects, say]);

	const editRoot = (key: string, root: string) =>
		setRemoteRoots((prev) => {
			const next = { ...prev, [key]: root };
			saveRemoteRoots(next);
			return next;
		});

	const goalText = goalTextOf(draft);

	const includedKeys = new Set(resolved.targets.map((target) => target.key));

	return (
		<div className="flex mono-fill gap-4">
			<section
				className="ss-box flex w-[420px] shrink-0 flex-col gap-3 p-3"
				aria-label="Mono chat"
			>
				<h2 className="text-sm font-semibold">
					Mono <span className="ss-pill ml-1">concept</span>
				</h2>
				<div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto">
					<HostPicker
						model={hostModel}
						selection={selection}
						includedKeys={includedKeys}
						showRoots={mode === "agent"}
						remoteRoots={remoteRoots}
						loading={hostsLoading}
						now={hostsAt}
						onScope={(scope: HostScope) => changeSelection(setScope(selection, scope, model))}
						onToggle={(key) => changeSelection(toggleHost(selection, key, model))}
						onRoot={editRoot}
						onRefresh={() => void refreshHosts()}
					/>
					<ChatLog messages={messages} projectsResult={projectsResult} projects={projects} />
					<DraftCards
						draft={draft}
						projects={projects}
						plan={plan}
						resolved={resolved}
						launching={launching}
						pendingPlan={pendingPlan}
						onToggle={(slug) => setDraft((d) => toggleSlug(d, slug))}
						onAdd={(slug) => addProjectTo(projects, setDraft, slug)}
						onEdit={(slug, text) => setDraft((d) => withPrompt(d, slug, text))}
						onLaunch={() => launch(plan, goalText)}
						onConfirm={(confirmed) => void run(confirmed, goalText, true)}
						onCancel={() => setPendingPlan(null)}
					/>
				</div>
				<ChatForm
					mode={mode}
					setMode={setMode}
					input={input}
					setInput={setInput}
					ready={ready}
					launching={launching}
					onSend={send}
				/>
			</section>
			<CanvasPane
				board={board}
				statuses={statuses}
				unreachable={unreachable}
				maximized={maximized}
				localLabel={model.localName}
				localOs={model.localPlatform}
				onOpenTracked={(row) => openOnCanvas(board, row, setMaximized, setBoard)}
				onMaximize={(key) => setMaximized((cur) => toggledKey(cur, key))}
				onRetry={retry}
				onClear={() => {
					resetPolling();
					setMaximized(null);
					setBoard({ goals: [] });
				}}
			/>
		</div>
	);
}

export function PlanSummary({
	plan,
	skippedHosts,
}: {
	plan: LegPlan | null;
	skippedHosts: readonly string[];
}) {
	if (plan === null) return null;
	const { windows } = plan;
	return (
		<div className="flex flex-col gap-1">
			<span className={`text-xs ${plan.legs.length > MAX_SESSIONS ? "font-semibold" : ""}`}>
				{plan.legs.length} of {MAX_SESSIONS} sessions
				{plan.needsConfirm ? ", confirm needed before launch" : ""}
			</span>
			{windows !== null && (
				<p role="status" className={windows.over ? "mono-error" : "mono-help"}>
					Windows prompt budget: {windows.used} of {windows.limit} bytes used by the longest prompt (
					{windows.worstLabel}), {windows.remaining < 0 ? `${-windows.remaining} over` : `${windows.remaining} left`}.
				</p>
			)}
			{skippedHosts.length > 0 && (
				<p role="status" className="mono-error">
					Left out, because they are offline: {skippedHosts.join(", ")}.
				</p>
			)}
			{plan.problems.map((problem) => (
				<p key={problem} role="alert" className="mono-error">
					{problem}
				</p>
			))}
		</div>
	);
}

export function PlanCard({
	draft,
	projects,
	plan,
	skippedHosts,
	hasRemote,
	launching,
	onToggle,
	onAdd,
	onEdit,
	onLaunch,
}: {
	draft: PlanDraft;
	projects: readonly MonoProject[];
	plan: LegPlan | null;
	skippedHosts: readonly string[];
	hasRemote: boolean;
	launching: boolean;
	onToggle: (slug: string) => void;
	onAdd: (slug: string) => void;
	onEdit: (slug: string, text: string) => void;
	onLaunch: () => void;
}) {
	const problems = draft.selected.map((slug) => promptProblem(draft.prompts[slug] ?? ""));
	const blocked = plan === null || plan.blocked;
	const locked = useRoleDisabled("exec", blocked || launching);
	const addable = projects.filter((p) => !draft.chips.some((c) => c.slug === p.slug));
	return (
		<div className="ss-box flex flex-col gap-2 p-2" aria-label="Launch plan" role="group">
			<ul className="flex flex-wrap gap-2">
				{draft.chips.map((chip) => {
					const on = draft.selected.includes(chip.slug);
					return (
						<li key={chip.slug}>
							<button
								type="button"
								aria-pressed={on}
								onClick={() => onToggle(chip.slug)}
								className={`mono-stack ss-btn ss-btn--sm ${on ? "ss-btn--accent" : ""}`}
							>
								<span>{chip.slug}</span>
								<span className="text-xs">
									{chip.score > 0 ? `score ${chip.score} - ` : ""}
									{chip.reason}
								</span>
							</button>
						</li>
					);
				})}
			</ul>
			<label className="flex items-center gap-2 text-xs">
				Add a project
				<select
					className="ss-select mono-inline"
					value=""
					onChange={(event) => event.target.value && onAdd(event.target.value)}
				>
					<option value="">Choose…</option>
					{addable.map((p) => (
						<option key={p.slug} value={p.slug}>
							{p.slug}
						</option>
					))}
				</select>
			</label>
			{draft.selected.map((slug, i) => (
				<div key={slug} className="flex flex-col gap-1">
					<label htmlFor={`mono-prompt-${slug}`} className="text-xs">
						Prompt for {slug}
					</label>
					<textarea
						id={`mono-prompt-${slug}`}
						className="ss-textarea mono-code"
						value={draft.prompts[slug] ?? ""}
						onChange={(event) => onEdit(slug, event.target.value)}
						aria-invalid={problems[i] !== null}
					/>
					{problems[i] && (
						<p role="alert" className="mono-error">
							{problems[i]}
						</p>
					)}
				</div>
			))}
			{hasRemote && (
				<p className="mono-help">
					A prompt that you did not edit is built again for the directory of each remote host.
				</p>
			)}
			<div className="flex items-center justify-between gap-2">
				<PlanSummary plan={plan} skippedHosts={skippedHosts} />
				<ClickSpark sparkColor="var(--ss-brand)">
					<button type="button" className="ss-btn ss-btn--accent" disabled={locked} title={roleLimit("exec")} onClick={onLaunch}>
						{launching ? "Launching…" : "Launch"}
					</button>
				</ClickSpark>
			</div>
		</div>
	);
}

export function CommandCard({
	draft,
	plan,
	skippedHosts,
	launching,
	onLaunch,
}: {
	draft: CommandDraft;
	plan: LegPlan | null;
	skippedHosts: readonly string[];
	launching: boolean;
	onLaunch: () => void;
}) {
	const blocked = plan === null || plan.blocked;
	const locked = useRoleDisabled("exec", blocked || launching);
	return (
		<div className="ss-box flex flex-col gap-2 p-2" aria-label="Command plan" role="group">
			<p className="mono-help">
				Runs in the governed desktop-exec session of each host. Each host applies its own rules.
			</p>
			<pre className="mono-pre" aria-label="Command">
				{draft.command}
			</pre>
			<div className="flex items-center justify-between gap-2">
				<PlanSummary plan={plan} skippedHosts={skippedHosts} />
				<ClickSpark sparkColor="var(--ss-brand)">
					<button type="button" className="ss-btn ss-btn--accent" disabled={locked} title={roleLimit("exec")} onClick={onLaunch}>
						{launching ? "Launching…" : "Run"}
					</button>
				</ClickSpark>
			</div>
		</div>
	);
}

function GoalGroup({
	goal,
	statuses,
	unreachable,
	maximized,
	onMaximize,
	onRetry,
}: {
	goal: BoardGoal;
	statuses: Record<string, SessionStatus>;
	unreachable: ReadonlySet<string>;
	maximized: string | null;
	onMaximize: (key: string) => void;
	onRetry: (id: string) => void;
}) {
	const layout = layoutGroup(goal.nodes.length);
	return (
		<div
			className="relative mb-4"
			style={{ width: layout.width, height: layout.height }}
			role="group"
			aria-label={`Goal: ${goal.goal}`}
		>
			<svg
				className="pointer-events-none absolute inset-0"
				width={layout.width}
				height={layout.height}
				aria-hidden="true"
			>
				{layout.edges.map((e, i) => (
					<line
						key={i}
						x1={e.x1}
						y1={e.y1}
						x2={e.x2}
						y2={e.y2}
						stroke="var(--border-subtle)"
						strokeWidth={1.5}
					/>
				))}
			</svg>
			<div
				className="ss-box absolute flex flex-col justify-center gap-1 p-2"
				style={{ left: layout.hub.x, top: layout.hub.y, width: layout.hub.w, height: layout.hub.h }}
			>
				<span className="ss-pill self-start">Goal</span>
				<span className="line-clamp-3 text-xs">{goal.goal}</span>
			</div>
			{goal.nodes.map((node, i) => {
				const box = layout.windows[i];
				if (!box) return null;
				const key = nodeKey(node);
				if (isRemoteNode(node)) {
					return (
						<RemoteWindowNode
							key={`${key}-${i}`}
							node={node}
							box={box}
							isMaximized={maximized === key}
							onMaximize={() => onMaximize(key)}
						/>
					);
				}
				return (
					<WindowNode
						key={`${key}-${i}`}
						node={node}
						box={box}
						status={node.sessionId ? statuses[node.sessionId] : undefined}
						unreachable={node.sessionId !== null && unreachable.has(node.sessionId)}
						isMaximized={maximized === key}
						onMaximize={() => onMaximize(key)}
						onRetry={onRetry}
					/>
				);
			})}
		</div>
	);
}

function nodeBadge(
	node: BoardNode,
	unreachable: boolean,
	status: SessionStatus | undefined,
): string {
	if (node.sessionId === null) return "exited";
	if (unreachable) return "unreachable";
	if (status === undefined) return "checking";
	return badgeFor(status);
}

type WindowBox = { x: number; y: number; w: number; h: number };

function windowStyle(isMaximized: boolean, box: WindowBox) {
	if (isMaximized) return { position: "fixed" as const, inset: 16, zIndex: 50 };
	return { position: "absolute" as const, left: box.x, top: box.y, width: box.w, height: box.h };
}

function WindowHeader({
	node,
	name,
	badge,
	isMaximized,
	onMaximize,
	onRetry,
}: {
	node: BoardNode;
	name: string;
	badge: string;
	isMaximized: boolean;
	onMaximize: (id: string) => void;
	onRetry: (id: string) => void;
}) {
	const maximizeLabel = isMaximized ? "Restore" : "Maximize";
	return (
		<div className="ss-box-header">
			<span className="flex-1 truncate text-xs font-medium">{name}</span>
			{node.host && <span className="ss-pill">{node.host.osLabel}</span>}
			<span className="ss-pill" data-tone={pillTone(badge)} data-state={badge}>
				{badge}
			</span>
			{node.sessionId !== null && badge === "unreachable" && (
				<button
					type="button"
					className="ss-btn ss-btn--sm"
					aria-label={`Retry ${name}`}
					onClick={() => onRetry(node.sessionId ?? "")}
				>
					Retry
				</button>
			)}
			{node.sessionId !== null && badge !== "exited" && (
				<button
					type="button"
					className="ss-btn ss-btn--sm"
					aria-pressed={isMaximized}
					aria-label={`${maximizeLabel} ${name}`}
					onClick={() => onMaximize(node.sessionId ?? "")}
				>
					{maximizeLabel}
				</button>
			)}
		</div>
	);
}

function WindowBody({ node, badge }: { node: BoardNode; badge: string }) {
	const theme = usePresetTerminalTheme();
	return (
		<div className="relative min-h-0 flex-1 bg-[var(--ds-bg-canvas)]">
			{node.sessionId !== null && badge !== "exited" ? (
				<Terminal sessionId={node.sessionId} theme={theme} opacity={1} />
			) : (
				<p role={node.error ? "alert" : undefined} className={`${node.error ? "mono-error" : "mono-note"} p-3`}>
					{node.error ?? "The session exited."}
					{mentionsSessionsLink(node.error) && (
						<>
							{" "}
							<a href={SESSIONS_PATH} className="underline">
								Open Sessions
							</a>
						</>
					)}
				</p>
			)}
		</div>
	);
}

export function WindowNode({
	node,
	box,
	status,
	unreachable,
	isMaximized,
	onMaximize,
	onRetry,
}: {
	node: BoardNode;
	box: { x: number; y: number; w: number; h: number };
	status: SessionStatus | undefined;
	unreachable: boolean;
	isMaximized: boolean;
	onMaximize: (id: string) => void;
	onRetry: (id: string) => void;
}) {
	const badge = nodeBadge(node, unreachable, status);
	const name = node.host ? `${node.slug} on ${node.host.label}` : node.slug;
	return (
		<div className="ss-box mono-clip flex flex-col" style={windowStyle(isMaximized, box)}>
			<WindowHeader
				node={node}
				name={name}
				badge={badge}
				isMaximized={isMaximized}
				onMaximize={onMaximize}
				onRetry={onRetry}
			/>
			<WindowBody node={node} badge={badge} />
		</div>
	);
}
