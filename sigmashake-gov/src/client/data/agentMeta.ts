export interface AgentDto {
	id: string;
	displayName: string;
	vendor: string;
	tagline: string;
	accent: string;
	glyph: string;
	recommended: boolean;
	detected: boolean;
	healthy: boolean;
	active: boolean;
	pinned: boolean;
}

export interface AdaptersContext {
	cwd: string;
	looksLikeProject: boolean;
	home: string | null;
}

export interface AdaptersResponse {
	adapters: AgentDto[];
	active: string | null;
	pinned: string | null;
	context: AdaptersContext;
}

export interface SetActiveAdapterResult {
	ok: boolean;
	pinned: string | null;
	active: string | null;
	error?: string;
	detail?: string;
}

export interface InstallStep {
	label: string;
	status: "ok" | "skip" | "error";
	detail?: string;
}

export interface InstallAdapterResult {
	ok: boolean;
	exitCode: number;
	adapter: string;
	projectDir: string;
	stdout: string;
	stderr: string;
	steps?: InstallStep[];
	error?: string;
	detail?: string;
}

export interface RecentProject {
	path: string;
	lastUsed: string;
}

export interface RecentProjectsResponse {
	recents: RecentProject[];
}

export interface HookSpec {
	id: string;
	ssgSubcommand: string;
	label: string;
	description: string;
}

export interface McpToolGroup {
	id: string;
	label: string;
	description: string;
}

export interface McpSpec {
	id: string;
	label: string;
	transport: "stdio";
	toolGroups: McpToolGroup[];
}

export interface AgentTogglesCatalog {
	hooks: HookSpec[];
	mcp: McpSpec[];
	hookApplicability: Record<string, string[]>;
	mcpApplicability: Record<string, string[]>;
}

export interface McpServerToggle {
	enabled: boolean;
	toolGroups: string[];
}

export interface ResolvedAgentToggles {
	hooks: Record<string, boolean>;
	mcp: Record<string, McpServerToggle>;
}

export interface AgentTogglesResponse {
	catalog: AgentTogglesCatalog;
	resolved: Record<string, ResolvedAgentToggles>;
}

export interface SaveTogglesResult {
	ok: boolean;
	agent: string;
	resolved: ResolvedAgentToggles;
	error?: string;
	detail?: string;
}
