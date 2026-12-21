import { type FormEvent, type KeyboardEvent, type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { FACTORY_PATH, probeFactory } from "./factory";
import { pillTone } from "./RemoteWindowNode";
import {
	ackMailMessage,
	badgeState,
	canCancel,
	cancelConfirmed,
	countsText,
	createSwarm,
	DASHBOARD_SENDER,
	fetchInbox,
	fetchMailboxes,
	fetchSwarms,
	fetchSwarmTasks,
	formatTime,
	isMailboxStatus,
	MAILBOX_POLL_MS,
	type MailboxError,
	type MailboxList,
	type MailboxInfo,
	type MailboxResult,
	type MailboxStatus,
	type MailMessage,
	readMailMessage,
	sendMailMessage,
	type SendReply,
	type SendRequest,
	sendProblem,
	startSwarm,
	type SwarmSummary,
	type SwarmTask,
	unreadCount,
} from "./mailbox";
import { MONO_TABS, type MonoTab, nextTab, tabIds } from "./tabs";
import { after } from "../lib/timers";

export function MonoTabBar({ tab, onSelect }: { tab: MonoTab; onSelect: (tab: MonoTab) => void }) {
	const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
		const next = nextTab(tab, event.key);
		if (next === null) return;
		event.preventDefault();
		onSelect(next);
		document.getElementById(tabIds(next).tab)?.focus();
	};
	return (
		<div
			role="tablist"
			aria-label="Mono sections"
			className="ss-tabs"
			onKeyDown={onKeyDown}
		>
			{MONO_TABS.map((item) => {
				const ids = tabIds(item.id);
				const selected = item.id === tab;
				return (
					<button
						key={item.id}
						type="button"
						role="tab"
						id={ids.tab}
						aria-selected={selected}
						aria-controls={ids.panel}
						tabIndex={selected ? 0 : -1}
						className="ss-tab"
						onClick={() => onSelect(item.id)}
					>
						{item.label}
					</button>
				);
			})}
		</div>
	);
}

export function TabPanel({
	tab,
	active,
	className,
	children,
}: {
	tab: MonoTab;
	active: boolean;
	className?: string;
	children?: ReactNode;
}) {
	const ids = tabIds(tab);
	return (
		<div
			role="tabpanel"
			id={ids.panel}
			aria-labelledby={ids.tab}
			hidden={!active}
			className={active ? className : undefined}
		>
			{children}
		</div>
	);
}

type Loaded<T> =
	| { kind: "loading"; key: string }
	| { kind: "ok"; key: string; data: T }
	| { kind: "error"; key: string; error: MailboxError };

export const MAILBOX_FETCH_TIMEOUT_MS = 4000;

export interface PollGate {
	inFlight: AbortController | null;
	stopped: boolean;
}

export const newPollGate = (): PollGate => ({ inFlight: null, stopped: false });

export function pollTick(
	gate: PollGate,
	run: (fetchImpl: typeof fetch, live: () => boolean) => Promise<void>,
): void {
	if (gate.stopped || gate.inFlight !== null || document.visibilityState === "hidden") return;
	const controller = new AbortController();
	gate.inFlight = controller;
	const cancelTimeout = after(MAILBOX_FETCH_TIMEOUT_MS, () => controller.abort());
	const settle = () => {
		cancelTimeout();
		if (gate.inFlight === controller) gate.inFlight = null;
	};
	const fetchImpl = ((input, init) =>
		fetch(input, { ...init, signal: controller.signal })) as typeof fetch;
	let pending: Promise<void>;
	try {
		pending = run(fetchImpl, () => !gate.stopped);
	} catch (err) {
		pending = Promise.reject(err);
	}
	void pending.then(settle, settle);
}

export function stopPoll(gate: PollGate): void {
	gate.stopped = true;
	gate.inFlight?.abort();
}

function useMailboxData<T>(
	load: (fetchImpl: typeof fetch) => Promise<MailboxResult<T>>,
	key: string,
	enabled = true,
): { state: Loaded<T>; reload: () => void } {
	const [state, setState] = useState<Loaded<T>>({ kind: "loading", key });
	const [tick, setTick] = useState(0);
	const loadRef = useRef(load);
	loadRef.current = load;
	useEffect(() => {
		if (!enabled) return;
		const gate = newPollGate();
		const run = async (fetchImpl: typeof fetch, live: () => boolean) => {
			const result = await loadRef.current(fetchImpl);
			if (!live()) return;
			setState(
				result.ok
					? { kind: "ok", key, data: result.data }
					: { kind: "error", key, error: result.error },
			);
		};
		const poll = () => pollTick(gate, run);
		poll();
		const timer = setInterval(poll, MAILBOX_POLL_MS);
		const onVisible = () => {
			if (document.visibilityState !== "hidden") poll();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			clearInterval(timer);
			document.removeEventListener("visibilitychange", onVisible);
			stopPoll(gate);
		};
	}, [key, tick, enabled]);
	const reload = useCallback(() => setTick((n) => n + 1), []);
	return { state: state.key === key ? state : { kind: "loading", key }, reload };
}

export function MailboxProblem({ error, onRetry }: { error: MailboxError; onRetry?: () => void }) {
	return (
		<div className="ss-box flex flex-col gap-2 p-3" role="alert">
			<p className="mono-error">{error.message}</p>
			{error.hint !== "" && (
				<p className="mono-help">
					Try: <code>{error.hint}</code>
				</p>
			)}
			{onRetry && (
				<button type="button" className="ss-btn ss-btn--sm self-start" onClick={onRetry}>
					Retry
				</button>
			)}
		</div>
	);
}

function Badge({ status }: { status: string }) {
	const state = badgeState(status);
	return (
		<span className="ss-pill" data-tone={pillTone(state)} data-state={state === "" ? undefined : state}>
			{status === "" ? "unknown" : status}
		</span>
	);
}

const SWARM_OS = ["", "any", "linux", "darwin", "win32"] as const;

export function workerCommand(ref: string): string {
	return `bun ~/.sigmashake/mailbox/app/src/cli.ts swarm work ${ref}`;
}

function CancelControls({
	s,
	busy,
	confirming,
	onCancel,
	onConfirmCancel,
	onKeep,
}: {
	s: SwarmSummary;
	busy: boolean;
	confirming: string;
	onCancel: (ref: string) => void;
	onConfirmCancel: (ref: string) => void;
	onKeep: () => void;
}) {
	const off = useRoleDisabled("exec", busy);
	return (
		<>
			{canCancel(s.status) && confirming !== s.ref && (
				<button
					type="button"
					className="ss-btn ss-btn--sm"
					disabled={off}
					title={roleLimit("exec")}
					aria-label={`Cancel ${s.ref}`}
					onClick={() => onCancel(s.ref)}
				>
					Cancel swarm
				</button>
			)}
			{canCancel(s.status) && confirming === s.ref && (
				<span className="flex flex-col items-end gap-1" role="group" aria-label={`Confirm cancel ${s.ref}`}>
					<span className="text-xs">Stop this swarm and cancel its open tasks?</span>
					<span className="flex gap-1">
						<button
							type="button"
							className="ss-btn ss-btn--accent ss-btn--sm"
							disabled={off}
							title={roleLimit("exec")}
							onClick={() => onConfirmCancel(s.ref)}
						>
							Yes, cancel swarm
						</button>
						<button type="button" className="ss-btn ss-btn--sm" disabled={busy} onClick={onKeep}>
							Keep it
						</button>
					</span>
				</span>
			)}
		</>
	);
}

function SwarmRow({
	s,
	selected,
	busy,
	confirming,
	onSelect,
	onStart,
	onCancel,
	onConfirmCancel,
	onKeep,
}: {
	s: SwarmSummary;
	selected: string;
	busy: boolean;
	confirming: string;
	onSelect: (ref: string) => void;
	onStart: (ref: string) => void;
	onCancel: (ref: string) => void;
	onConfirmCancel: (ref: string) => void;
	onKeep: () => void;
}) {
	const startOff = useRoleDisabled("exec", busy);
	return (
		<li className="ss-box flex items-start gap-2 p-2">
			<button
				type="button"
				className="ss-btn mono-stack min-w-0 flex-1"
				aria-pressed={s.ref === selected}
				onClick={() => onSelect(s.ref)}
			>
				<span className="line-clamp-2 text-xs font-medium">{s.goal}</span>
				<span className="flex flex-wrap items-center gap-2 text-xs">
					<Badge status={s.status} />
					<span>{s.ref}</span>
					<span>{countsText(s.counts)}</span>
					<span>
						{s.members.length} worker{s.members.length === 1 ? "" : "s"}
					</span>
				</span>
			</button>
			{s.status === "planned" && (
				<button
					type="button"
					className="ss-btn ss-btn--accent ss-btn--sm"
					disabled={startOff}
					title={roleLimit("exec")}
					aria-label={`Start ${s.ref}`}
					onClick={() => onStart(s.ref)}
				>
					Start
				</button>
			)}
			<CancelControls
				s={s}
				busy={busy}
				confirming={confirming}
				onCancel={onCancel}
				onConfirmCancel={onConfirmCancel}
				onKeep={onKeep}
			/>
		</li>
	);
}

function TaskList({ tasks }: { tasks: Loaded<SwarmTask[]> | null }) {
	if (tasks === null || tasks.kind === "loading") return <p className="mono-help">Loading tasks…</p>;
	if (tasks.kind === "error") {
		return (
			<p role="alert" className="mono-error">
				{tasks.error.message}
			</p>
		);
	}
	return (
		<ul className="text-xs" aria-label="Tasks">
			{tasks.data.map((t) => (
				<li key={t.id} className="flex flex-wrap items-center gap-2">
					<span>#{t.seq}</span>
					<span className="font-medium">{t.title}</span>
					<Badge status={t.status} />
					{t.claimedBy !== "" && <span>{t.claimedBy}</span>}
				</li>
			))}
		</ul>
	);
}

function SwarmDetail({ current, tasks }: { current: SwarmSummary; tasks: Loaded<SwarmTask[]> | null }) {
	return (
		<section className="ss-box flex flex-col gap-2 p-2" aria-label={`Swarm ${current.ref}`}>
			<h3 className="text-xs font-semibold">
				{current.ref} <Badge status={current.status} />
			</h3>
			<p className="mono-help">
				Created {formatTime(current.createdAt) || "at an unknown time"}. At most {current.maxPerHost} task
				{current.maxPerHost === 1 ? "" : "s"} at once on a host
				{current.blocked > 0 ? `. ${current.blocked} blocked by a failed task` : ""}.
			</p>
			<p className="mono-help">
				A worker claims the tasks. On each host run: <code>{workerCommand(current.ref)}</code>
			</p>
			<h4 className="text-xs font-semibold">Workers</h4>
			{current.members.length === 0 ? (
				<p className="mono-help">No worker has joined yet.</p>
			) : (
				<ul className="text-xs" aria-label="Workers">
					{current.members.map((m) => (
						<li key={m.address}>
							{m.address} <span className="ss-pill">{m.role}</span>{" "}
							{formatTime(m.lastSeen) !== "" && <span>seen {formatTime(m.lastSeen)}</span>}
						</li>
					))}
				</ul>
			)}
			<h4 className="text-xs font-semibold">Tasks</h4>
			<TaskList tasks={tasks} />
		</section>
	);
}

export function SwarmView({
	swarms,
	selected,
	tasks,
	busy,
	notice,
	error,
	confirming,
	onSelect,
	onStart,
	onCancel,
	onConfirmCancel,
	onKeep,
}: {
	swarms: readonly SwarmSummary[];
	selected: string;
	tasks: Loaded<SwarmTask[]> | null;
	busy: boolean;
	notice: string;
	error: string;
	confirming: string;
	onSelect: (ref: string) => void;
	onStart: (ref: string) => void;
	onCancel: (ref: string) => void;
	onConfirmCancel: (ref: string) => void;
	onKeep: () => void;
}) {
	const current = swarms.find((s) => s.ref === selected) ?? null;
	return (
		<div className="flex min-h-0 flex-1 flex-col gap-2 overflow-auto">
			{notice !== "" && (
				<p role="status" className="mono-help">
					{notice}
				</p>
			)}
			{error !== "" && (
				<p role="alert" className="mono-error">
					{error}
				</p>
			)}
			{swarms.length === 0 ? (
				<p className="mono-help">No swarms yet. Start one with the form.</p>
			) : (
				<ul className="flex flex-col gap-2" aria-label="Swarms">
					{swarms.map((s) => (
						<SwarmRow
							key={s.ref}
							s={s}
							selected={selected}
							busy={busy}
							confirming={confirming}
							onSelect={onSelect}
							onStart={onStart}
							onCancel={onCancel}
							onConfirmCancel={onConfirmCancel}
							onKeep={onKeep}
						/>
					))}
				</ul>
			)}
			{current && <SwarmDetail current={current} tasks={tasks} />}
		</div>
	);
}

function useSwarmActionRunner(reload: () => void) {
	const [busy, setBusy] = useState(false);
	const [notice, setNotice] = useState("");
	const [problem, setProblem] = useState<MailboxError | null>(null);
	const [actionError, setActionError] = useState("");

	const run = async <T,>(job: () => Promise<MailboxResult<T>>, done: (data: T) => string, inList = false) => {
		setBusy(true);
		setProblem(null);
		setActionError("");
		setNotice("");
		const result = await job();
		setBusy(false);
		if (!result.ok) {
			if (inList) setActionError(result.error.message);
			else setProblem(result.error);
			return;
		}
		setNotice(done(result.data));
		reload();
	};

	return { busy, notice, problem, actionError, run };
}

function SwarmForm({
	goal,
	os,
	maxPerHost,
	autoStart,
	busy,
	problem,
	onGoal,
	onOs,
	onMaxPerHost,
	onAutoStart,
	onSubmit,
}: {
	goal: string;
	os: string;
	maxPerHost: number;
	autoStart: boolean;
	busy: boolean;
	problem: MailboxError | null;
	onGoal: (value: string) => void;
	onOs: (value: string) => void;
	onMaxPerHost: (value: number) => void;
	onAutoStart: (value: boolean) => void;
	onSubmit: (event: FormEvent) => void;
}) {
	const off = useRoleDisabled("exec", busy || goal.trim() === "");
	return (
		<section className="ss-box flex w-[420px] shrink-0 flex-col gap-3 p-3" aria-label="Start a swarm">
			<h2 className="text-sm font-semibold">Start a swarm</h2>
			<form className="flex flex-col gap-2" onSubmit={onSubmit}>
				<label htmlFor="swarm-goal" className="text-xs">
					Goal
				</label>
				<textarea
					id="swarm-goal"
					className="ss-textarea"
					value={goal}
					maxLength={8000}
					placeholder="Describe the goal. A planner splits it into tasks."
					onChange={(event) => onGoal(event.target.value)}
				/>
				<label htmlFor="swarm-os" className="text-xs">
					Planner runs on
				</label>
				<select id="swarm-os" className="ss-select" value={os} onChange={(event) => onOs(event.target.value)}>
					{SWARM_OS.map((value) => (
						<option key={value} value={value}>
							{value === "" ? "this host (default)" : value}
						</option>
					))}
				</select>
				<label htmlFor="swarm-max" className="text-xs">
					Tasks at once on one host
				</label>
				<input
					id="swarm-max"
					className="ss-input"
					type="number"
					min={1}
					max={64}
					value={maxPerHost}
					onChange={(event) => onMaxPerHost(Math.min(64, Math.max(1, Number(event.target.value) || 1)))}
				/>
				<label className="flex items-center gap-2 text-xs">
					<input type="checkbox" checked={autoStart} onChange={(event) => onAutoStart(event.target.checked)} />
					<span>Run the tasks as soon as the plan is ready</span>
				</label>
				<button type="submit" className="ss-btn ss-btn--accent self-end" disabled={off} title={roleLimit("exec")}>
					{busy ? "Working…" : "Start swarm"}
				</button>
			</form>
			{problem && <MailboxProblem error={problem} />}
		</section>
	);
}

export function SwarmPanel() {
	const swarms = useMailboxData(fetchSwarms, "swarms");
	const [selected, setSelected] = useState("");
	const tasks = useMailboxData((f) => fetchSwarmTasks(selected, f),`tasks:${selected}`, selected !== "");
	const [goal, setGoal] = useState("");
	const [os, setOs] = useState("");
	const [maxPerHost, setMaxPerHost] = useState(2);
	const [autoStart, setAutoStart] = useState(true);
	const [confirming, setConfirming] = useState("");
	const { busy, notice, problem, actionError, run } = useSwarmActionRunner(() => {
		swarms.reload();
		tasks.reload();
	});

	const create = (event: FormEvent) => {
		event.preventDefault();
		if (goal.trim() === "" || busy) return;
		void run(
			() => createSwarm({ goal: goal.trim(), os, maxPerHost, autoStart }),
			({ ref }) => {
				setSelected(ref);
				setGoal("");
				return `Started swarm ${ref}. Its plan task waits for a worker.`;
			},
		);
	};

	const start = (ref: string) =>
		void run(
			() => startSwarm(ref),
			() => `Swarm ${ref} is running.`,
			true,
		);

	const confirmCancel = (ref: string) => {
		const confirmed = confirming === ref;
		setConfirming("");
		void run(
			async () => {
				const result = await cancelConfirmed(ref, confirmed);
				return result ?? { ok: true as const, data: { cancelledTasks: 0 } };
			},
			({ cancelledTasks }) =>
				confirmed
					? `Swarm ${ref} is cancelled. ${cancelledTasks} task${cancelledTasks === 1 ? "" : "s"} stopped.`
					: "",
			true,
		);
	};

	return (
		<div className="flex mono-fill gap-4">
			<SwarmForm
				goal={goal}
				os={os}
				maxPerHost={maxPerHost}
				autoStart={autoStart}
				busy={busy}
				problem={problem}
				onGoal={setGoal}
				onOs={setOs}
				onMaxPerHost={setMaxPerHost}
				onAutoStart={setAutoStart}
				onSubmit={create}
			/>
			<section className="ss-box flex min-w-0 flex-1 flex-col" aria-label="Swarm runs">
				<div className="ss-box-header justify-between">
					<h2 className="text-sm font-semibold">Swarm runs</h2>
					<button type="button" className="ss-btn ss-btn--sm" onClick={swarms.reload}>
						Refresh
					</button>
				</div>
				<div className="flex min-h-0 flex-1 flex-col gap-2 p-3">
					{swarms.state.kind === "loading" && <p className="mono-help">Loading swarms…</p>}
					{swarms.state.kind === "error" && <MailboxProblem error={swarms.state.error} onRetry={swarms.reload} />}
					{swarms.state.kind === "ok" && (
						<SwarmView
							swarms={swarms.state.data}
							selected={selected}
							tasks={selected === "" ? null : tasks.state}
							busy={busy}
							notice={notice}
							error={actionError}
							confirming={confirming}
							onSelect={setSelected}
							onStart={start}
							onCancel={setConfirming}
							onConfirmCancel={confirmCancel}
							onKeep={() => setConfirming("")}
						/>
					)}
				</div>
			</section>
		</div>
	);
}

const EMPTY_MAILBOXES: Record<MailboxStatus, string> = {
	alive: "No live mailbox on this host.",
	stale: "No stale mailbox on this host.",
	dead: "No dead mailbox on this host.",
};

export function MailboxListView({
	mailboxes,
	status,
	selected,
	onSelect,
}: {
	mailboxes: readonly MailboxInfo[];
	status: MailboxStatus;
	selected: string;
	onSelect: (id: string) => void;
}) {
	if (mailboxes.length === 0) return <p className="mono-help">{EMPTY_MAILBOXES[status]}</p>;
	return (
		<ul className="flex flex-col gap-1 overflow-auto" aria-label="Mailboxes">
			{mailboxes.map((m) => (
				<li key={m.id}>
					<button
						type="button"
						className="ss-btn mono-stack w-full"
						aria-pressed={m.id === selected}
						onClick={() => onSelect(m.id)}
					>
						<span className="w-full truncate text-xs font-medium">{m.id}</span>
						<span className="flex items-center gap-2 text-xs">
							<Badge status={m.status} />
							<span>
								{m.kind}
								{m.harness !== "" ? ` · ${m.harness}` : ""}
								{m.host !== "" ? ` · ${m.host}` : ""}
							</span>
						</span>
					</button>
				</li>
			))}
		</ul>
	);
}

function MessageRow({
	m,
	opened,
	onOpen,
}: {
	m: MailMessage;
	opened: MailMessage | null;
	onOpen: (id: string) => void;
}) {
	const off = useRoleDisabled("exec", false);
	return (
		<li>
			<button
				type="button"
				className="ss-btn mono-stack w-full"
				aria-pressed={opened?.id === m.id}
				disabled={off}
				title={roleLimit("exec")}
				onClick={() => onOpen(m.id)}
			>
				<span className={`w-full truncate text-xs ${m.readAt === null ? "font-semibold" : ""}`}>
					{m.readAt === null && <span className="sr-only">Unread: </span>}
					{m.subject === "" ? "(no subject)" : m.subject}
				</span>
				<span className="text-xs">
					from {m.fromId}
					{m.fromHost !== "" ? `@${m.fromHost}` : ""} · {formatTime(m.createdAt)}
					{m.ackedAt !== null ? " · acknowledged" : ""}
				</span>
			</button>
		</li>
	);
}

function MessageDetail({
	opened,
	busy,
	onAck,
}: {
	opened: MailMessage;
	busy: boolean;
	onAck: (id: string) => void;
}) {
	const off = useRoleDisabled("exec", busy || opened.ackedAt !== null);
	return (
		<section className="ss-box flex flex-col gap-2 p-2" aria-label="Message">
			<h3 className="text-xs font-semibold">{opened.subject === "" ? "(no subject)" : opened.subject}</h3>
			<p className="mono-help">
				From {opened.fromId}
				{opened.fromHost !== "" ? `@${opened.fromHost}` : ""} to {opened.toId}, {formatTime(opened.createdAt)}
			</p>
			<pre className="mono-pre" aria-label="Message text">
				{opened.body}
			</pre>
			<div className="flex items-center justify-end gap-2">
				{opened.ackedAt !== null && <span className="ss-pill">acknowledged</span>}
				<button
					type="button"
					className="ss-btn ss-btn--accent ss-btn--sm"
					disabled={off}
					title={roleLimit("exec")}
					onClick={() => onAck(opened.id)}
				>
					Acknowledge
				</button>
			</div>
		</section>
	);
}

export function InboxView({
	messages,
	opened,
	busy,
	onOpen,
	onAck,
}: {
	messages: readonly MailMessage[];
	opened: MailMessage | null;
	busy: boolean;
	onOpen: (id: string) => void;
	onAck: (id: string) => void;
}) {
	return (
		<div className="flex min-h-0 flex-1 flex-col gap-2 overflow-auto">
			{messages.length === 0 ? (
				<p className="mono-help">No messages.</p>
			) : (
				<ul className="flex flex-col gap-1" aria-label="Messages">
					{messages.map((m) => (
						<MessageRow key={m.id} m={m} opened={opened} onOpen={onOpen} />
					))}
				</ul>
			)}
			{opened && <MessageDetail opened={opened} busy={busy} onAck={onAck} />}
		</div>
	);
}

function MailboxStatusBar({
	status,
	onStatus,
	list,
}: {
	status: MailboxStatus;
	onStatus: (next: MailboxStatus) => void;
	list: Loaded<MailboxList>;
}) {
	return (
		<>
			<label className="flex items-center gap-2 text-xs">
				Status
				<select
					id="mailbox-status"
					className="ss-select mono-inline"
					value={status}
					onChange={(event) => {
						const next = event.target.value;
						if (isMailboxStatus(next)) onStatus(next);
					}}
				>
					<option value="alive">Alive</option>
					<option value="stale">Stale</option>
					<option value="dead">Dead</option>
				</select>
			</label>
			{list.kind === "ok" && list.data.truncated && (
				<p className="mono-help">{`Showing ${list.data.rows.length} of ${list.data.total}`}</p>
			)}
		</>
	);
}

function MailboxesColumn({
	status,
	onStatus,
	mailboxes,
	selected,
	onSelect,
}: {
	status: MailboxStatus;
	onStatus: (next: MailboxStatus) => void;
	mailboxes: { state: Loaded<MailboxList>; reload: () => void };
	selected: string;
	onSelect: (id: string) => void;
}) {
	return (
		<section className="ss-box flex w-[260px] shrink-0 flex-col" aria-label="Mailboxes">
			<div className="ss-box-header justify-between">
				<h2 className="text-sm font-semibold">Mailboxes</h2>
				<button type="button" className="ss-btn ss-btn--sm" onClick={mailboxes.reload}>
					Refresh
				</button>
			</div>
			<div className="flex min-h-0 flex-1 flex-col gap-2 p-3">
				<MailboxStatusBar status={status} onStatus={onStatus} list={mailboxes.state} />
				{mailboxes.state.kind === "loading" && <p className="mono-help">Loading mailboxes…</p>}
				{mailboxes.state.kind === "error" && (
					<MailboxProblem error={mailboxes.state.error} onRetry={mailboxes.reload} />
				)}
				{mailboxes.state.kind === "ok" && (
					<MailboxListView mailboxes={mailboxes.state.data.rows} status={status} selected={selected} onSelect={onSelect} />
				)}
			</div>
		</section>
	);
}

function InboxBody({
	selected,
	inbox,
	opened,
	busy,
	onOpen,
	onAck,
}: {
	selected: string;
	inbox: { state: Loaded<readonly MailMessage[]>; reload: () => void };
	opened: MailMessage | null;
	busy: boolean;
	onOpen: (id: string) => void;
	onAck: (id: string) => void;
}) {
	if (selected === "") return <p className="mono-help">Choose a mailbox to see its inbox.</p>;
	if (inbox.state.kind === "loading") return <p className="mono-help">Loading inbox…</p>;
	if (inbox.state.kind === "error") return <MailboxProblem error={inbox.state.error} onRetry={inbox.reload} />;
	return <InboxView messages={inbox.state.data} opened={opened} busy={busy} onOpen={onOpen} onAck={onAck} />;
}

function SendForm({
	from,
	to,
	subject,
	body,
	sendError,
	busy,
	onFrom,
	onTo,
	onSubject,
	onBody,
	onSubmit,
}: {
	from: string;
	to: string;
	subject: string;
	body: string;
	sendError: string;
	busy: boolean;
	onFrom: (value: string) => void;
	onTo: (value: string) => void;
	onSubject: (value: string) => void;
	onBody: (value: string) => void;
	onSubmit: (event: FormEvent) => void;
}) {
	const off = useRoleDisabled("exec", busy);
	return (
		<form className="flex flex-col gap-2 border-t border-[var(--border-subtle)] pt-2" onSubmit={onSubmit}>
			<h3 className="text-xs font-semibold">Send a message</h3>
			<div className="flex gap-2">
				<label htmlFor="mail-from" className="sr-only">
					From
				</label>
				<input
					id="mail-from"
					className="ss-input mono-narrow"
					value={from}
					placeholder="From"
					onChange={(event) => onFrom(event.target.value)}
				/>
				<label htmlFor="mail-to" className="sr-only">
					To (id or id@host)
				</label>
				<input
					id="mail-to"
					className="ss-input min-w-0 flex-1"
					value={to}
					placeholder="To: id or id@host"
					onChange={(event) => onTo(event.target.value)}
				/>
			</div>
			<label htmlFor="mail-subject" className="sr-only">
				Subject
			</label>
			<input
				id="mail-subject"
				className="ss-input"
				value={subject}
				placeholder="Subject"
				onChange={(event) => onSubject(event.target.value)}
			/>
			<label htmlFor="mail-body" className="sr-only">
				Message text
			</label>
			<textarea
				id="mail-body"
				className="ss-textarea"
				value={body}
				placeholder="Message text"
				onChange={(event) => onBody(event.target.value)}
			/>
			{sendError !== "" && (
				<p role="alert" className="mono-error">
					{sendError}
				</p>
			)}
			<button type="submit" className="ss-btn ss-btn--accent self-end" disabled={off} title={roleLimit("exec")}>
				Send
			</button>
		</form>
	);
}

async function settleMail<T>(
	setBusy: (busy: boolean) => void,
	setProblem: (problem: MailboxError | null) => void,
	call: () => Promise<MailboxResult<T>>,
): Promise<T | null> {
	setBusy(true);
	setProblem(null);
	const result = await call();
	setBusy(false);
	if (!result.ok) {
		setProblem(result.error);
		return null;
	}
	return result.data;
}

interface SendUi {
	busy: boolean;
	setBusy: (busy: boolean) => void;
	setProblem: (problem: MailboxError | null) => void;
	setSendError: (message: string) => void;
	onSent: (sent: SendReply) => void;
}

async function sendDashboardMail(request: SendRequest, ui: SendUi): Promise<void> {
	const issue = sendProblem(request);
	ui.setSendError(issue ?? "");
	if (issue !== null || ui.busy) return;
	ui.setBusy(true);
	ui.setProblem(null);
	const result = await sendMailMessage(request);
	ui.setBusy(false);
	if (!result.ok) {
		ui.setSendError(result.error.message);
		if (result.error.code.startsWith("mailbox_")) ui.setProblem(result.error);
		return;
	}
	ui.onSent(result.data);
}

export function MailboxPanel() {
	const [status, setStatus] = useState<MailboxStatus>("alive");
	const mailboxes = useMailboxData((f) => fetchMailboxes(status, f),`mailboxes:${status}`);
	const [selected, setSelected] = useState("");
	const [showRead, setShowRead] = useState(false);
	const inbox = useMailboxData((f) => fetchInbox(selected, showRead, f),`inbox:${selected}:${showRead}`, selected !== "");
	const [opened, setOpened] = useState<MailMessage | null>(null);
	const [busy, setBusy] = useState(false);
	const [problem, setProblem] = useState<MailboxError | null>(null);
	const [notice, setNotice] = useState("");
	const [from, setFrom] = useState(DASHBOARD_SENDER);
	const [to, setTo] = useState("");
	const [subject, setSubject] = useState("");
	const [body, setBody] = useState("");
	const [sendError, setSendError] = useState("");

	const select = (id: string) => {
		setSelected(id);
		setOpened(null);
		setProblem(null);
		setNotice("");
		setTo(id);
	};

	const open = async (id: string) => {
		const message = await settleMail(setBusy, setProblem, () => readMailMessage(id));
		if (message === null) return;
		setOpened(message);
		inbox.reload();
	};

	const acknowledge = async (id: string) => {
		const message = await settleMail(setBusy, setProblem, () => ackMailMessage(id));
		if (message === null) return;
		setOpened(message);
		setNotice("Message acknowledged.");
		inbox.reload();
	};

	const send = async (event: FormEvent) => {
		event.preventDefault();
		await sendDashboardMail(
			{ from: from.trim(), to: to.trim(), subject: subject.trim(), body },
			{
				busy,
				setBusy,
				setProblem,
				setSendError,
				onSent: (sent) => {
					setBody("");
					setSubject("");
					setNotice(`Message sent to ${sent.toId} (${sent.status}).`);
					inbox.reload();
					mailboxes.reload();
				},
			},
		);
	};

	return (
		<div className="flex mono-fill gap-4">
			<MailboxesColumn
				status={status}
				onStatus={setStatus}
				mailboxes={mailboxes}
				selected={selected}
				onSelect={select}
			/>
			<section className="ss-box flex min-w-0 flex-1 flex-col" aria-label="Inbox">
				<div className="ss-box-header justify-between">
					<h2 className="text-sm font-semibold">
						Inbox{selected !== "" ? `: ${selected}` : ""}
						{inbox.state.kind === "ok" && unreadCount(inbox.state.data) > 0
							? ` (${unreadCount(inbox.state.data)} unread)`
							: ""}
					</h2>
					<label className="flex items-center gap-1 text-xs">
						<input type="checkbox" checked={showRead} onChange={(event) => setShowRead(event.target.checked)} />
						<span>Show read messages</span>
					</label>
				</div>
				<div className="flex min-h-0 flex-1 flex-col gap-2 p-3">
					{notice !== "" && (
						<p role="status" className="mono-help">
							{notice}
						</p>
					)}
					{problem && <MailboxProblem error={problem} />}
					<InboxBody
						selected={selected}
						inbox={inbox}
						opened={opened}
						busy={busy}
						onOpen={(id) => void open(id)}
						onAck={(id) => void acknowledge(id)}
					/>
					<SendForm
						from={from}
						to={to}
						subject={subject}
						body={body}
						sendError={sendError}
						busy={busy}
						onFrom={setFrom}
						onTo={setTo}
						onSubject={setSubject}
						onBody={setBody}
						onSubmit={(event) => void send(event)}
					/>
				</div>
			</section>
		</div>
	);
}

export type FactoryState = "checking" | "ready" | "unavailable";

export function FactoryView({ state, onFrameError }: { state: FactoryState; onFrameError: () => void }) {
	return (
		<div className="flex mono-fill flex-col gap-2">
			<div className="flex items-center justify-between gap-2">
				<h2 className="text-sm font-semibold">Software Factory</h2>
				<a href={FACTORY_PATH} target="_blank" rel="noopener noreferrer" className="ss-btn ss-btn--sm">
					Open Factory
				</a>
			</div>
			{state === "checking" && <p className="mono-help">Loading the Factory…</p>}
			{state === "unavailable" && (
				<p role="alert" className="mono-error">
					The Factory could not load in this frame. Use Open Factory to open it in its own tab.
				</p>
			)}
			{state === "ready" && (
				<iframe
					title="Software Factory"
					src={FACTORY_PATH}
					className="ss-box min-h-0 w-full flex-1 border-0"
					onError={onFrameError}
				/>
			)}
		</div>
	);
}

export function FactoryPanel() {
	const [state, setState] = useState<FactoryState>("checking");
	useEffect(() => {
		let alive = true;
		void probeFactory().then((ok) => {
			if (alive) setState(ok ? "ready" : "unavailable");
		});
		return () => {
			alive = false;
		};
	}, []);
	return <FactoryView state={state} onFrameError={() => setState("unavailable")} />;
}
