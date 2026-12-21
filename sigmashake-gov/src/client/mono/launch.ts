import { csrfHeaders } from "../lib/csrf";
import { getJsonConditional } from "./conditionalGet";
import { promptProblem } from "./prompt";
import { MAX_SESSIONS, type MonoProject } from "./route";

export const POLL_MS = 4000;

export const MAX_UNKNOWN_PROBES = 3;

export const NO_SESSION_ID_CODE = "no_session_id";

export const SESSIONS_PATH = "/sessions";

const CONTROL_RE = new RegExp("[\\u0000-\\u001F\\u007F-\\u009F]");
const ABSOLUTE_DIR_RE = /^(?:\/|[A-Za-z]:[\\/]|\\\\)/;

export function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null;
}

export function isAbsoluteDir(dir: string): boolean {
	return ABSOLUTE_DIR_RE.test(dir) && !CONTROL_RE.test(dir);
}

export type ProjectsResult =
	| { kind: "ok"; root: string; projects: MonoProject[] }
	| { kind: "error"; message: string };

export function parseProjects(body: unknown): MonoProject[] | null {
	if (!isRecord(body) || !Array.isArray(body["projects"])) return null;
	const out: MonoProject[] = [];
	for (const item of body["projects"] as unknown[]) {
		if (!isRecord(item)) continue;
		const slug = item["slug"];
		const dir = item["dir"];
		const description = item["description"];
		if (typeof slug !== "string" || slug === "") continue;
		if (typeof dir !== "string" || !isAbsoluteDir(dir)) continue;
		out.push({
			slug,
			dir,
			description: typeof description === "string" ? description : "",
		});
	}
	return out;
}

export async function loadProjects(
	fetchImpl: typeof fetch = fetch,
): Promise<ProjectsResult> {
	try {
		const res = await fetchImpl("/api/json/workspace/projects", {
			headers: csrfHeaders(),
		});
		const body: unknown = await res.json().catch(() => null);
		if (!res.ok) {
			return { kind: "error", message: `Project list failed (HTTP ${res.status}).` };
		}
		const projects = parseProjects(body);
		if (projects === null) {
			return { kind: "error", message: "The project list has an unknown shape." };
		}
		const root = isRecord(body) && typeof body["root"] === "string" ? body["root"] : "";
		return { kind: "ok", root, projects };
	} catch (err) {
		return {
			kind: "error",
			message: `Could not reach the daemon: ${err instanceof Error ? err.message : String(err)}`,
		};
	}
}

export interface LaunchRequest {
	slug: string;
	prompt: string;
}

export interface NodeHost {
	runner: string | null;
	label: string;
	osLabel: string;
	mode: "agent" | "command";
}

export type LaunchOutcome =
	| { slug: string; ok: true; sessionId: string; host?: NodeHost }
	| { slug: string; ok: false; message: string; code?: string; host?: NodeHost };

function failed(slug: string, message: string, code?: string): LaunchOutcome {
	return code === undefined
		? { slug, ok: false, message }
		: { slug, ok: false, message, code };
}

function textField(body: unknown, key: string): string | undefined {
	if (!isRecord(body)) return undefined;
	const value = body[key];
	return typeof value === "string" ? value : undefined;
}

function failureOfReply(slug: string, res: Response, body: unknown): LaunchOutcome | null {
	if (res.ok) return null;
	return failed(
		slug,
		textField(body, "error") ?? `Launch failed (HTTP ${res.status}).`,
		textField(body, "code") ?? `HTTP ${res.status}`,
	);
}

export async function launchOne(
	request: LaunchRequest,
	projects: readonly MonoProject[],
	fetchImpl: typeof fetch,
): Promise<LaunchOutcome> {
	const { slug, prompt } = request;
	const project = projects.find((candidate) => candidate.slug === slug);
	if (!project) return failed(slug, "This project is not in the project list.");
	const problem = promptProblem(prompt);
	if (problem) return failed(slug, problem);
	try {
		const res = await fetchImpl("/api/terminal/sessions", {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify({
				agent: "claude",
				prompt,
				cwd: project.dir,
				title: project.slug,
			}),
		});
		const body: unknown = await res.json().catch(() => null);
		const failure = failureOfReply(slug, res, body);
		if (failure) return failure;
		const id = isRecord(body) ? body["id"] : undefined;
		if (typeof id !== "string" || id === "") {
			return failed(
				slug,
				"The daemon answered OK but sent no session id. A session can exist. Check the Sessions page before you launch again.",
				NO_SESSION_ID_CODE,
			);
		}
		return { slug, ok: true, sessionId: id };
	} catch (err) {
		return failed(slug, `Could not reach the daemon: ${err instanceof Error ? err.message : String(err)}`);
	}
}

export async function launchSessions(
	requests: readonly LaunchRequest[],
	projects: readonly MonoProject[],
	fetchImpl: typeof fetch = fetch,
	onOutcome?: (outcome: LaunchOutcome) => void,
): Promise<LaunchOutcome[]> {
	const unique = [...new Map(requests.map((r) => [r.slug, r])).values()];
	if (unique.length > MAX_SESSIONS) {
		throw new RangeError(`Mono starts at most ${MAX_SESSIONS} sessions for each goal.`);
	}
	const outcomes: LaunchOutcome[] = [];
	for (const request of unique) {
		const outcome = await launchOne(request, projects, fetchImpl);
		outcomes.push(outcome);
		onOutcome?.(outcome);
	}
	return outcomes;
}

export interface SessionStatus {
	alive: boolean;
	state: string;
}

export type SessionProbe =
	| { kind: "ok"; status: SessionStatus }
	| { kind: "gone" }
	| { kind: "unknown" };

export type Badge = "starting" | "working" | "idle" | "exited" | "unreachable";

export async function probeSession(
	sessionId: string,
	fetchImpl: typeof fetch = fetch,
): Promise<SessionProbe> {
	try {
		const res = await getJsonConditional(
			fetchImpl,
			`/api/terminal/sessions/${encodeURIComponent(sessionId)}`,
			{ headers: csrfHeaders() },
		);
		if (res.status === 404) return { kind: "gone" };
		if (!res.ok) return { kind: "unknown" };
		const body = res.body;
		if (!isRecord(body) || typeof body["alive"] !== "boolean") {
			return { kind: "unknown" };
		}
		const state = body["state"];
		return {
			kind: "ok",
			status: {
				alive: body["alive"],
				state: typeof state === "string" ? state : "",
			},
		};
	} catch {
		return { kind: "unknown" };
	}
}

export async function probeSessions(
	sessionIds: readonly string[],
	fetchImpl: typeof fetch = fetch,
): Promise<Record<string, SessionProbe>> {
	const probes = await Promise.all(
		sessionIds.map((id) => probeSession(id, fetchImpl)),
	);
	return Object.fromEntries(sessionIds.map((id, i) => [id, probes[i]!]));
}

export function badgeFor(status: SessionStatus): Badge {
	if (!status.alive || status.state === "dormant") return "exited";
	if (status.state === "idle") return "idle";
	return status.state === "starting" ? "starting" : "working";
}

export function mentionsSessionsLink(error: string | null): boolean {
	return error !== null && error.startsWith(`${NO_SESSION_ID_CODE}:`);
}

export function nextUnknownCounts(
	prev: Readonly<Record<string, number>>,
	probes: Readonly<Record<string, SessionProbe>>,
): Record<string, number> {
	const next: Record<string, number> = { ...prev };
	for (const [id, probe] of Object.entries(probes)) {
		if (probe.kind === "unknown") next[id] = (next[id] ?? 0) + 1;
		else delete next[id];
	}
	return next;
}

export function isUnreachable(
	counts: Readonly<Record<string, number>>,
	sessionId: string,
): boolean {
	return (counts[sessionId] ?? 0) >= MAX_UNKNOWN_PROBES;
}
