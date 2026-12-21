import { type MonoProject, stripPrefix } from "./route";

export const MAX_PROMPT_BYTES = 32 * 1024;

export const MAX_GOAL_CHARS = 4000;

const CONTROL_SOURCE = "[\\u0000-\\u0008\\u000B-\\u001F\\u007F-\\u009F]";
const BIDI_SOURCE = "[\\u061C\\u200E\\u200F\\u202A-\\u202E\\u2066-\\u2069]";
const CONTROL_RE = new RegExp(CONTROL_SOURCE);
const BIDI_RE = new RegExp(BIDI_SOURCE);
const LONE_SURROGATE_RE =
	/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;
const ONE_WORD_RE = /^[A-Za-z0-9_-]+$/;

export function owningAgent(slug: string): string {
	return `${stripPrefix(slug)}-principal-engineer`;
}

export function cleanText(text: string): string {
	return text
		.replace(/\r\n?/g, "\n")
		.replace(new RegExp(CONTROL_SOURCE, "g"), "")
		.replace(new RegExp(BIDI_SOURCE, "g"), "")
		.trim();
}

export function buildSubPrompt(goal: string, project: MonoProject): string {
	const clean = [...cleanText(goal)].slice(0, MAX_GOAL_CHARS).join("");
	const dir = cleanText(project.dir).replace(/[\\/]+$/, "");
	return (
		`Goal: ${clean}\n` +
		`Scope: work only inside ${dir}/. The owning agent is ${owningAgent(project.slug)}.`
	);
}

export function buildRemotePrompt(
	goal: string,
	project: MonoProject,
	remoteDir: string,
): string {
	const dir = cleanText(remoteDir).replace(/[\\/]+$/, "");
	if (dir !== "") return buildSubPrompt(goal, { ...project, dir });
	const clean = [...cleanText(goal)].slice(0, MAX_GOAL_CHARS).join("");
	return (
		`Goal: ${clean}\n` +
		`Scope: work only inside the ${project.slug} project on this host. The owning agent is ${owningAgent(project.slug)}.`
	);
}

export function promptProblem(prompt: string): string | null {
	if (prompt.trim() === "") return "The prompt is empty.";
	if (new TextEncoder().encode(prompt).length > MAX_PROMPT_BYTES) {
		return "The prompt is longer than 32 KiB.";
	}
	if (LONE_SURROGATE_RE.test(prompt)) return "The prompt is not valid UTF-8.";
	if (CONTROL_RE.test(prompt)) return "The prompt has a control character.";
	if (BIDI_RE.test(prompt)) {
		return "The prompt has a bidirectional formatting character.";
	}
	if (prompt.startsWith("-")) return "The prompt must not start with a dash.";
	if (ONE_WORD_RE.test(prompt)) {
		return "A one-word prompt is not allowed. Add more words.";
	}
	return null;
}
