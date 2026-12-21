import { AGENT_LOGOS, type AgentLogo } from "./agentLogos";
import { agentCatalogId } from "./model";

export interface AgentMark {
	id: string;
	label: string;
	letters: string;
	logo: AgentLogo | null;
}

type MarkBase = Omit<AgentMark, "logo">;

const BASE_MARKS: Record<string, MarkBase> = {
	"claude-code": { id: "claude-code", label: "Claude Code", letters: "CC" },
	codex: { id: "codex", label: "Codex CLI", letters: "Cx" },
	opencode: { id: "opencode", label: "OpenCode", letters: "OC" },
	grok: { id: "grok", label: "Grok Build", letters: "Gk" },
	gemini: { id: "gemini", label: "Gemini CLI", letters: "Gm" },
	aider: { id: "aider", label: "Aider", letters: "Ai" },
	pi: { id: "pi", label: "Pi", letters: "Pi" },
	cursor: { id: "cursor", label: "Cursor", letters: "Cu" },
	antigravity: { id: "antigravity", label: "Antigravity", letters: "Ag" },
	generic: { id: "generic", label: "Agent", letters: "" },
};

const MARKS: Record<string, AgentMark> = Object.fromEntries(
	Object.entries(BASE_MARKS).map(([id, base]) => [id, { ...base, logo: AGENT_LOGOS[id] ?? null }]),
);

const GENERIC = MARKS["generic"] as AgentMark;

export function agentMark(agent: string): AgentMark {
	return MARKS[agentCatalogId(agent)] ?? GENERIC;
}

export const AGENT_MARKS: readonly AgentMark[] = Object.values(MARKS);
