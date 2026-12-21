import { csrfHeaders } from "../lib/csrf";
import type { ApiResult } from "../terminal/apiResult";
import type { ClaudeAccount, ClaudeAccountsList } from "../terminal/claudeAccountsClient";
import { maskAccountLabel } from "../terminal/claudeAccountsModel";
import { type HostEntry, type HostSessionInfo, type HostsResponse, platformLabel } from "../terminal/hosts";
import { addGoal, type Board, type BoardNode, nodeKey } from "./board";
import { getJsonConditional } from "./conditionalGet";
import { type Badge, badgeFor, isRecord, type NodeHost } from "./launch";
import { describeHostsFailure, LOCAL_KEY } from "./hostPicker";

export const TRACKER_POLL_MS = 5000;

export const DEFAULT_ACCOUNT_LABEL = "Default login";

export type TrackerBadge = Badge | "live" | "dormant";

export interface LocalSession {
	id: string;
	title: string;
	cwd: string;
	agent: string;
	dormant: boolean;
	governed: boolean;
	claudeAccount: string;
	recovering: boolean;
	updatedMs: number;
}

export type LocalSessionsResult =
	| { ok: true; sessions: LocalSession[] }
	| { ok: false; error: string };

function text(value: unknown): string {
	return typeof value === "string" ? value : "";
}

export function parseLocalSessions(body: unknown): LocalSession[] | null {
	if (!Array.isArray(body)) return null;
	const out: LocalSession[] = [];
	for (const item of body as unknown[]) {
		if (!isRecord(item) || typeof item["id"] !== "string" || item["id"] === "") return null;
		const updated = Date.parse(text(item["updated"]));
		out.push({
			id: item["id"],
			title: text(item["title"]),
			cwd: text(item["cwd"]),
			agent: text(item["agent"]),
			dormant: item["dormant"] === true,
			governed: item["governed"] === true,
			claudeAccount: text(item["claudeAccount"]),
			recovering: item["recovering"] === true,
			updatedMs: Number.isNaN(updated) ? 0 : updated,
		});
	}
	return out;
}

export async function fetchLocalSessions(
	fetchImpl: typeof fetch = fetch,
	signal?: AbortSignal,
): Promise<LocalSessionsResult> {
	try {
		const res = await getJsonConditional(fetchImpl, "/api/terminal/sessions", {
			headers: csrfHeaders(),
			signal: signal ?? null,
		});
		if (!res.ok) return { ok: false, error: `The session list failed (HTTP ${res.status}).` };
		const sessions = parseLocalSessions(res.body);
		return sessions === null
			? { ok: false, error: "The session list has an unknown shape." }
			: { ok: true, sessions };
	} catch {
		return { ok: false, error: "The daemon did not answer the session list request." };
	}
}

export interface PeerSnapshot {
	entry: HostEntry;
	ok: boolean;
	error: string;
	okAt: number;
}

export type PeerSnapshots = ReadonlyMap<string, PeerSnapshot>;

export function mergePeers(
	prev: PeerSnapshots,
	response: HostsResponse | null,
	failure: string,
	now: number,
): Map<string, PeerSnapshot> {
	const next = new Map<string, PeerSnapshot>();
	if (response === null) {
		for (const [name, snap] of prev) {
			next.set(name, { ...snap, ok: false, error: failure });
		}
		return next;
	}
	for (const entry of response.hosts) {
		if (entry.self) continue;
		const before = prev.get(entry.name);
		if (entry.probe.ok) {
			next.set(entry.name, { entry, ok: true, error: "", okAt: now });
			continue;
		}
		const error = entry.probe.error === "" ? "The host did not answer its probe." : entry.probe.error;
		next.set(
			entry.name,
			before
				? { ...before, ok: false, error }
				: { entry, ok: false, error, okAt: 0 },
		);
	}
	return next;
}

export interface TrackerRow {
	key: string;
	hostKey: string;
	hostLabel: string;
	runner: string | null;
	osLabel: string;
	sessionId: string;
	accountId: string;
	accountLabel: string;
	agent: string;
	title: string;
	cwd: string;
	governed: boolean;
	dormant: boolean;
	badge: TrackerBadge;
	updatedMs: number;
}

export interface TrackerAccountGroup {
	id: string;
	label: string;
	rows: TrackerRow[];
}

export interface TrackerHostGroup {
	key: string;
	label: string;
	osLabel: string;
	runner: string | null;
	fresh: boolean;
	error: string;
	accounts: TrackerAccountGroup[];
	shown: number;
	hiddenDormant: number;
	ungoverned: number;
}

export interface TrackerInput {
	local: {
		label: string;
		osLabel: string;
		sessions: readonly LocalSession[] | null;
		error: string;
	};
	peers: PeerSnapshots;
	accountLabels: Readonly<Record<string, string>>;
	showDormant: boolean;
}

export interface TrackerModel {
	hosts: TrackerHostGroup[];
	shown: number;
	hiddenDormant: number;
	ungoverned: number;
}

export function accountLabelFor(id: string, labels: Readonly<Record<string, string>>): string {
	if (id === "") return DEFAULT_ACCOUNT_LABEL;
	return labels[id] ?? id;
}

export function accountLabelMap(accounts: readonly ClaudeAccount[]): Record<string, string> {
	const out: Record<string, string> = {};
	for (const account of accounts) {
		if (account.label !== "") out[account.id] = maskAccountLabel(account.label);
	}
	return out;
}

function localBadge(session: LocalSession): TrackerBadge {
	if (session.dormant) return badgeFor({ alive: false, state: "dormant" });
	if (session.recovering) return badgeFor({ alive: true, state: "starting" });
	return "live";
}

function peerTimeMs(session: HostSessionInfo): number {
	for (const stamp of [session.updated, session.created]) {
		const ms = Date.parse(stamp ?? "");
		if (!Number.isNaN(ms) && ms > 0) return ms;
	}
	return 0;
}

function titleOf(title: string, cwd: string, id: string): string {
	return title !== "" ? title : cwd !== "" ? cwd : id;
}

function groupRows(rows: TrackerRow[], showDormant: boolean) {
	const hiddenDormant = showDormant ? 0 : rows.filter((row) => row.dormant).length;
	const visible = showDormant ? rows : rows.filter((row) => !row.dormant);
	const byAccount = new Map<string, TrackerRow[]>();
	for (const row of visible) {
		const list = byAccount.get(row.accountId);
		if (list) list.push(row);
		else byAccount.set(row.accountId, [row]);
	}
	const accounts = [...byAccount.entries()]
		.map(([id, list]): TrackerAccountGroup => {
			list.sort(
				(a, b) =>
					Number(a.dormant) - Number(b.dormant) ||
					b.updatedMs - a.updatedMs ||
					a.title.localeCompare(b.title),
			);
			return { id, label: list[0]!.accountLabel, rows: list };
		})
		.sort((a, b) => Number(b.id === "") - Number(a.id === "") || a.label.localeCompare(b.label));
	return { accounts, hiddenDormant, shown: visible.length };
}

export function buildTracker(input: TrackerInput): TrackerModel {
	const { local, peers, accountLabels, showDormant } = input;
	const hosts: TrackerHostGroup[] = [];

	const localRows: TrackerRow[] = (local.sessions ?? []).map((session) => ({
		key: `${LOCAL_KEY}/${session.id}`,
		hostKey: LOCAL_KEY,
		hostLabel: local.label,
		runner: null,
		osLabel: local.osLabel,
		sessionId: session.id,
		accountId: session.claudeAccount,
		accountLabel: accountLabelFor(session.claudeAccount, accountLabels),
		agent: session.agent,
		title: titleOf(session.title, session.cwd, session.id),
		cwd: session.cwd,
		governed: session.governed,
		dormant: session.dormant,
		badge: localBadge(session),
		updatedMs: session.updatedMs,
	}));
	hosts.push(hostGroup(LOCAL_KEY, local.label, local.osLabel, null, local.error === "", local.error, localRows, showDormant));

	const names = [...peers.keys()].sort((a, b) => a.localeCompare(b));
	for (const name of names) {
		const snap = peers.get(name)!;
		const osLabel = platformLabel(snap.entry.platform);
		const rows: TrackerRow[] = snap.entry.probe.sessions.map((session) => {
			const accountId = session.claudeAccount ?? "";
			return {
				key: `${name}/${session.id}`,
				hostKey: name,
				hostLabel: name,
				runner: name,
				osLabel,
				sessionId: session.id,
				accountId,
				accountLabel: accountLabelFor(accountId, accountLabels),
				agent: session.agent,
				title: titleOf(session.title, session.cwd, session.id),
				cwd: session.cwd,
				governed: session.governed === true,
				dormant: session.dormant,
				badge: session.dormant ? "dormant" : "live",
				updatedMs: peerTimeMs(session),
			};
		});
		hosts.push(hostGroup(name, name, osLabel, name, snap.ok, snap.error, rows, showDormant));
	}

	return {
		hosts,
		shown: hosts.reduce((n, host) => n + host.shown, 0),
		hiddenDormant: hosts.reduce((n, host) => n + host.hiddenDormant, 0),
		ungoverned: hosts.reduce((n, host) => n + host.ungoverned, 0),
	};
}

function hostGroup(
	key: string,
	label: string,
	osLabel: string,
	runner: string | null,
	fresh: boolean,
	error: string,
	rows: TrackerRow[],
	showDormant: boolean,
): TrackerHostGroup {
	const { accounts, hiddenDormant, shown } = groupRows(rows, showDormant);
	return {
		key,
		label,
		osLabel,
		runner,
		fresh,
		error: fresh ? "" : error,
		accounts,
		shown,
		hiddenDormant,
		ungoverned: rows.filter((row) => !row.governed).length,
	};
}

export function rowAge(updatedMs: number, now: number): string {
	if (updatedMs <= 0) return "age not reported";
	const seconds = Math.max(0, Math.round((now - updatedMs) / 1000));
	if (seconds < 90) return `active ${seconds} s ago`;
	const minutes = Math.round(seconds / 60);
	if (minutes < 90) return `active ${minutes} min ago`;
	const hours = Math.round(minutes / 60);
	return hours < 48 ? `active ${hours} h ago` : `active ${Math.round(hours / 24)} d ago`;
}

export interface TrackerData {
	local: { sessions: readonly LocalSession[] | null; error: string };
	peers: PeerSnapshots;
	hostsError: string;
	labels: Record<string, string>;
	at: number;
}

export const EMPTY_TRACKER_DATA: TrackerData = {
	local: { sessions: null, error: "" },
	peers: new Map(),
	hostsError: "",
	labels: {},
	at: 0,
};

export interface TrackerSources {
	sessions: () => Promise<LocalSessionsResult>;
	hosts: () => Promise<ApiResult<HostsResponse>>;
	accounts: () => Promise<ApiResult<ClaudeAccountsList>>;
}

export async function pollTracker(
	prev: TrackerData,
	sources: TrackerSources,
	now: number,
): Promise<TrackerData> {
	const [sessions, hosts, accounts] = await Promise.all([
		sources.sessions(),
		sources.hosts(),
		sources.accounts(),
	]);
	const failure = describeHostsFailure(hosts);
	return {
		local: sessions.ok
			? { sessions: sessions.sessions, error: "" }
			: { sessions: prev.local.sessions, error: sessions.error },
		peers: mergePeers(prev.peers, hosts.kind === "success" ? hosts.data : null, failure, now),
		hostsError: failure,
		labels: accounts.kind === "success" ? accountLabelMap(accounts.data.accounts) : prev.labels,
		at: now,
	};
}

export function openTracked(
	board: Board,
	row: TrackerRow,
	goalId: string,
): { board: Board; maximize: string | null } {
	const host: NodeHost = {
		runner: row.runner,
		label: row.hostLabel,
		osLabel: row.osLabel,
		mode: row.runner === null ? "agent" : "command",
	};
	const node: BoardNode = { slug: row.title, sessionId: row.sessionId, error: null, host };
	const key = nodeKey(node);
	const onBoard = board.goals.some((goal) => goal.nodes.some((other) => nodeKey(other) === key));
	if (onBoard) return { board, maximize: key };
	return {
		board: addGoal(board, goalId, `Tracked: ${row.title}`, [
			{ slug: row.title, ok: true, sessionId: row.sessionId, host },
		]),
		maximize: null,
	};
}
