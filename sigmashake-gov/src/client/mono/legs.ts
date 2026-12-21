import { type HostTarget, type HostScope, needsConfirm } from "./hostPicker";
import {
	isAbsoluteDir,
	launchOne,
	type LaunchOutcome,
	type NodeHost,
} from "./launch";
import { buildRemotePrompt, buildSubPrompt, cleanText, promptProblem } from "./prompt";
import {
	createRemoteSession,
	execLocal,
	execRemote,
	REMOTE_COMMAND_MAX_BYTES,
	REMOTE_PROMPT_MAX_BYTES,
	type RemoteResult,
	utf8Length,
	WINDOWS_PROMPT_LIMIT,
	windowsBudget,
} from "./remote";
import { MAX_SESSIONS, type MonoProject } from "./route";

export type LegKind = "agent" | "command";

export interface Leg {
	id: string;
	kind: LegKind;
	target: HostTarget;
	slug: string;
	prompt: string;
	command: string;
	cwd: string;
	refusal?: string;
}

export interface WindowsSummary {
	limit: number;
	legs: number;
	worstLabel: string;
	used: number;
	remaining: number;
	over: boolean;
}

export interface LegPlan {
	scope: HostScope;
	legs: Leg[];
	problems: string[];
	blocked: boolean;
	needsConfirm: boolean;
	windows: WindowsSummary | null;
}

export interface ProjectRequest {
	slug: string;
	prompt: string;
}

export function legLabel(leg: Pick<Leg, "slug" | "target">): string {
	return `${leg.slug} on ${leg.target.label}`;
}

export function joinRemoteDir(root: string, slug: string, platform: string): string {
	const windows = platform === "windows" || /^[A-Za-z]:|^\\\\/.test(root);
	const sep = windows ? "\\" : "/";
	return `${root.replace(/[\\/]+$/, "")}${sep}${slug}`;
}

export function dirName(dir: string): string {
	const parts = dir.split(/[\\/]+/).filter((part) => part !== "");
	return parts.length === 0 ? "" : parts[parts.length - 1]!;
}

export function noRepoRootMessage(label: string): string {
	return `${label} did not report its repo root; cannot place a project agent there`;
}

function windowsSummary(legs: readonly Leg[]): WindowsSummary | null {
	const windowsLegs = legs.filter(
		(leg) => leg.kind === "agent" && leg.target.runner !== null && leg.target.platform === "windows",
	);
	if (windowsLegs.length === 0) return null;
	let worst = windowsLegs[0]!;
	for (const leg of windowsLegs) {
		if (utf8Length(leg.prompt) > utf8Length(worst.prompt)) worst = leg;
	}
	const budget = windowsBudget(worst.prompt);
	return {
		limit: WINDOWS_PROMPT_LIMIT,
		legs: windowsLegs.length,
		worstLabel: legLabel(worst),
		used: budget.used,
		remaining: budget.remaining,
		over: windowsLegs.some((leg) => windowsBudget(leg.prompt).over),
	};
}

function finish(scope: HostScope, targets: readonly HostTarget[], legs: Leg[], problems: string[]): LegPlan {
	if (targets.length === 0) problems.unshift("Select at least one host.");
	if (legs.length > MAX_SESSIONS) {
		problems.push(
			`${legs.length} sessions are more than the ${MAX_SESSIONS} that one launch allows. Remove ${legs.length - MAX_SESSIONS}.`,
		);
	}
	const windows = windowsSummary(legs);
	if (windows?.over) {
		problems.push(
			`A prompt for a Windows host is ${-windows.remaining} bytes over the ${windows.limit} byte limit. Shorten it.`,
		);
	}
	return {
		scope,
		legs,
		problems,
		blocked: problems.length > 0 || legs.length === 0,
		needsConfirm: needsConfirm(scope, targets),
		windows,
	};
}

function rootOfTarget(target: HostTarget, remoteRoots: Readonly<Record<string, string>>): string {
	const typed = target.runner === null ? "" : (remoteRoots[target.runner] ?? "").trim();
	return typed !== "" ? typed : (target.repoRoot ?? "").trim();
}

function buildAgentLeg(
	target: HostTarget,
	request: ProjectRequest,
	project: MonoProject,
	root: string,
	goal: string,
): Leg {
	const remote = target.runner !== null;
	const unedited = request.prompt === buildSubPrompt(goal, project);
	const refused = remote && root === "";
	const cwd = remote ? (refused ? "" : joinRemoteDir(root, dirName(project.dir), target.platform)) : project.dir;
	const prompt = remote && unedited ? buildRemotePrompt(goal, project, cwd) : request.prompt;
	return {
		id: `${target.key}:${request.slug}`,
		kind: "agent",
		target,
		slug: request.slug,
		prompt,
		command: "",
		cwd,
		...(refused ? { refusal: noRepoRootMessage(target.label) } : {}),
	};
}

function legPromptProblem(leg: Leg, remote: boolean): string | null {
	const problem = promptProblem(leg.prompt);
	if (problem) return `${legLabel(leg)}: ${problem}`;
	if (remote && utf8Length(leg.prompt) > REMOTE_PROMPT_MAX_BYTES) {
		return `${legLabel(leg)}: the prompt is longer than 8 KiB for a remote host.`;
	}
	return null;
}

export function planAgentLegs(input: {
	scope: HostScope;
	targets: readonly HostTarget[];
	goal: string;
	requests: readonly ProjectRequest[];
	projects: readonly MonoProject[];
	remoteRoots: Readonly<Record<string, string>>;
}): LegPlan {
	const { scope, targets, goal, projects, remoteRoots } = input;
	const requests = [...new Map(input.requests.map((r) => [r.slug, r])).values()];
	const legs: Leg[] = [];
	const problems: string[] = [];
	for (const target of targets) {
		const root = rootOfTarget(target, remoteRoots);
		if (target.runner !== null && root !== "" && !isAbsoluteDir(root)) {
			problems.push(`The project root for ${target.label} must be an absolute path.`);
		}
		for (const request of requests) {
			const project = projects.find((candidate) => candidate.slug === request.slug);
			if (!project) {
				problems.push(`${request.slug} is not in the project list.`);
				continue;
			}
			const leg = buildAgentLeg(target, request, project, root, goal);
			const problem = legPromptProblem(leg, target.runner !== null);
			if (problem) problems.push(problem);
			legs.push(leg);
		}
	}
	return finish(scope, targets, legs, problems);
}

export function commandProblem(command: string): string | null {
	if (command.trim() === "") return "The command is empty.";
	if (/[\u0000-\u0008\u000A-\u001F\u007F-\u009F]/.test(command)) {
		return "The command must be one line with no control character.";
	}
	if (utf8Length(command) > REMOTE_COMMAND_MAX_BYTES) return "The command is longer than 2 KiB.";
	return null;
}

export function planCommandLegs(input: {
	scope: HostScope;
	targets: readonly HostTarget[];
	command: string;
}): LegPlan {
	const command = cleanText(input.command);
	const problems: string[] = [];
	const problem = commandProblem(command);
	if (problem) problems.push(problem);
	const legs: Leg[] = input.targets.map((target) => ({
		id: `${target.key}:command`,
		kind: "command",
		target,
		slug: "command",
		prompt: "",
		command,
		cwd: "",
	}));
	return finish(input.scope, input.targets, legs, problems);
}

function hostOf(leg: Leg): NodeHost {
	return {
		runner: leg.target.runner,
		label: leg.target.label,
		osLabel: leg.target.osLabel,
		mode: leg.kind,
	};
}

function outcomeOf(leg: Leg, result: RemoteResult<{ id: string } | { sessionId: string }>): LaunchOutcome {
	const host = hostOf(leg);
	if (!result.ok) {
		return { slug: leg.slug, ok: false, message: result.error.message, code: result.error.code, host };
	}
	const data = result.data;
	return { slug: leg.slug, ok: true, sessionId: "id" in data ? data.id : data.sessionId, host };
}

async function runLeg(
	leg: Leg,
	projects: readonly MonoProject[],
	fetchImpl: typeof fetch,
): Promise<LaunchOutcome> {
	const { runner } = leg.target;
	if (leg.refusal !== undefined) {
		return {
			slug: leg.slug,
			ok: false,
			message: leg.refusal,
			code: "no_repo_root",
			host: hostOf(leg),
		};
	}
	if (leg.kind === "command") {
		const request = { command: leg.command, cwd: "", title: "mono command" };
		const result =
			runner === null ? await execLocal(request, fetchImpl) : await execRemote(runner, request, fetchImpl);
		return outcomeOf(leg, result);
	}
	if (runner === null) {
		const outcome = await launchOne({ slug: leg.slug, prompt: leg.prompt }, projects, fetchImpl);
		return { ...outcome, host: hostOf(leg) };
	}
	const result = await createRemoteSession(
		runner,
		{ prompt: leg.prompt, cwd: leg.cwd, title: leg.slug },
		fetchImpl,
	);
	return outcomeOf(leg, result);
}

export async function runLegs(
	plan: Pick<LegPlan, "legs" | "needsConfirm">,
	projects: readonly MonoProject[],
	confirmed: boolean,
	fetchImpl: typeof fetch = fetch,
	onOutcome?: (outcome: LaunchOutcome, leg: Leg) => void,
): Promise<LaunchOutcome[]> {
	const { legs } = plan;
	if (plan.needsConfirm && !confirmed) {
		throw new Error("This launch uses more than one host. Confirm it before it starts.");
	}
	const offline = legs.find((leg) => leg.target.runner !== null && leg.target.online !== true);
	if (offline) {
		throw new Error(`Host ${offline.target.label} is not online. Nothing was started.`);
	}
	if (legs.length > MAX_SESSIONS) {
		throw new RangeError(`Mono starts at most ${MAX_SESSIONS} sessions for each launch.`);
	}
	const outcomes: LaunchOutcome[] = [];
	for (const leg of legs) {
		const outcome = await runLeg(leg, projects, fetchImpl);
		outcomes.push(outcome);
		onOutcome?.(outcome, leg);
	}
	return outcomes;
}
