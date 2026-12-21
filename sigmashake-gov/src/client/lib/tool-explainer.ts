export interface ToolExplanation {
	headline: string;
	detail: string;
}

const VERB_BY_TOOL: Record<string, string> = {
	__daemon: "SigmaShake itself",
	bash: "Run a terminal command",
	shell: "Run a terminal command",
	run_command: "Run a terminal command",
	exec: "Run a terminal command",
	run_shell_command: "Run a terminal command",
	read: "Read a file",
	read_file: "Read a file",
	view_file: "Read a file",
	cat: "Read a file",
	view: "Read a file",
	write: "Save changes to a file",
	write_to_file: "Save changes to a file",
	create_file: "Create a new file",
	edit: "Edit an existing file",
	multiedit: "Edit several spots in a file",
	patch: "Edit an existing file",
	apply_patch: "Edit an existing file",
	replace: "Edit an existing file",
	grep: "Search the codebase",
	ripgrep: "Search the codebase",
	search: "Search the codebase",
	search_codebase: "Search the codebase",
	glob: "Find files by name",
	find: "Find files by name",
	list_files: "List files in a folder",
	ls: "List files in a folder",
	webfetch: "Read a webpage",
	fetch: "Read a webpage",
	websearch: "Search the web",
	search_web: "Search the web",
	browser_action: "Use a web browser",
	agent: "Ask a helper AI to investigate",
	spawn: "Ask a helper AI to investigate",
	task: "Update its to-do list",
	todowrite: "Update its to-do list",
	todo_write: "Update its to-do list",
	notebookedit: "Edit a Jupyter notebook",
	notebook_edit: "Edit a Jupyter notebook",
};

export function friendlyToolVerb(tool: string | null | undefined): string {
	if (!tool) return "Take an action";
	const key = tool.toLowerCase();
	const verb = VERB_BY_TOOL[key];
	if (verb) return verb;
	const display = tool.replace(/^_+/, "");
	return `Use the ${display} tool`;
}

export function friendlyClient(client: string | null | undefined): string {
	if (!client) return "AI agent";
	const map: Record<string, string> = {
		"claude-code": "Claude Code",
		claudecode: "Claude Code",
		cursor: "Cursor",
		copilot: "GitHub Copilot",
		codex: "ChatGPT (Codex)",
		"codex-desktop": "ChatGPT (Codex)",
		antigravity: "Antigravity",
		pi: "Pi",
		opencode: "OpenCode",
		grok: "Grok Build",
		"grok-bot": "Grok Bot",
		generic: "AI agent",
		daemon: "SigmaShake",
	};
	const key = client.toLowerCase();
	return map[key] ?? client;
}

export function isInternalTool(tool: string | null | undefined): boolean {
	if (!tool) return false;
	return tool.startsWith("__");
}

function pickPath(input: Record<string, unknown>): string | null {
	const fields = [
		"file_path",
		"path",
		"TargetFile",
		"AbsolutePath",
		"filename",
		"file",
	];
	for (const f of fields) {
		const v = input[f];
		if (typeof v === "string" && v.length > 0) return v;
	}
	return null;
}

function pickCommand(input: Record<string, unknown>): string | null {
	const fields = ["command", "CommandLine", "cmd", "Input"];
	for (const f of fields) {
		const v = input[f];
		if (typeof v === "string" && v.length > 0) return v;
	}
	return null;
}

function pickQuery(input: Record<string, unknown>): string | null {
	const fields = ["query", "pattern", "Query", "q", "search"];
	for (const f of fields) {
		const v = input[f];
		if (typeof v === "string" && v.length > 0) return v;
	}
	return null;
}

function pickUrl(input: Record<string, unknown>): string | null {
	const fields = ["url", "URL", "Url"];
	for (const f of fields) {
		const v = input[f];
		if (typeof v === "string" && v.length > 0) return v;
	}
	return null;
}

function basename(p: string): string {
	const trimmed = p.replace(/[\\/]+$/, "");
	const slash = trimmed.lastIndexOf("/");
	const back = trimmed.lastIndexOf("\\");
	const cut = Math.max(slash, back);
	return cut >= 0 ? trimmed.slice(cut + 1) : trimmed;
}

const make = (headline: string, detail: string): ToolExplanation => ({
	headline,
	detail,
});

interface ShellRule {
	heads: readonly string[];
	headline: string;
	detail: (trimmed: string) => string;
}

const SHELL_RULES: readonly ShellRule[] = [
	{
		heads: ["rm"],
		headline: "Delete files",
		detail: (t) => `Deleting files from disk: \`${t}\``,
	},
	{
		heads: ["mkdir"],
		headline: "Create a folder",
		detail: (t) => `Creating a new folder: \`${t}\``,
	},
	{
		heads: ["mv"],
		headline: "Move or rename a file",
		detail: (t) => `Moving or renaming: \`${t}\``,
	},
	{
		heads: ["cp"],
		headline: "Copy a file",
		detail: (t) => `Copying files: \`${t}\``,
	},
	{
		heads: ["cat", "head", "tail", "less"],
		headline: "Show file contents",
		detail: (t) => `Printing file contents: \`${t}\``,
	},
	{
		heads: ["ls", "tree", "find"],
		headline: "List files",
		detail: (t) => `Listing files: \`${t}\``,
	},
	{
		heads: ["cd", "pwd"],
		headline: "Check the working folder",
		detail: (t) => `Checking or changing the current folder: \`${t}\``,
	},
	{
		heads: ["echo", "printf"],
		headline: "Print a message",
		detail: (t) => `Printing a message: \`${t}\``,
	},
	{
		heads: ["curl", "wget"],
		headline: "Download from the internet",
		detail: (t) => `Downloading something from the internet: \`${t}\``,
	},
	{
		heads: ["kill", "pkill"],
		headline: "Stop a running program",
		detail: (t) => `Stopping a running program: \`${t}\``,
	},
	{
		heads: ["pip", "pip3", "uv"],
		headline: "Install Python packages",
		detail: (t) => `Installing Python packages: \`${t}\``,
	},
	{
		heads: ["pytest", "jest", "vitest", "mocha"],
		headline: "Run automated tests",
		detail: (t) => `Running automated tests: \`${t}\``,
	},
	{
		heads: ["docker", "podman"],
		headline: "Use Docker",
		detail: (t) => `Running a container command: \`${t}\``,
	},
	{
		heads: ["ssh", "scp", "rsync"],
		headline: "Talk to another machine",
		detail: (t) =>
			`Connecting to another computer over the network: \`${t}\``,
	},
];

interface GitRule {
	subs: readonly string[];
	headline: string;
	detail: (sub: string) => string;
}

const GIT_RULES: readonly GitRule[] = [
	{
		subs: ["status", "log", "diff", "show", "branch", "remote", "blame", "config"],
		headline: "Check git history",
		detail: (sub) =>
			`Reading git information (\`git ${sub}\`) — no changes are made.`,
	},
	{
		subs: ["add", "restore", "reset"],
		headline: "Stage or unstage changes",
		detail: (sub) => `Preparing changes for commit (\`git ${sub}\`).`,
	},
	{
		subs: ["commit"],
		headline: "Save a checkpoint",
		detail: () => "Saving a snapshot of your changes to git history.",
	},
	{
		subs: ["push"],
		headline: "Send code to the remote",
		detail: () =>
			"Uploading your commits to the remote git repository (e.g. GitHub).",
	},
	{
		subs: ["pull", "fetch"],
		headline: "Get latest from the remote",
		detail: () =>
			"Downloading the newest commits from the remote repository.",
	},
	{
		subs: ["checkout", "switch"],
		headline: "Switch git branch",
		detail: (sub) =>
			`Switching which version of the code is loaded (\`git ${sub}\`).`,
	},
	{
		subs: ["merge", "rebase"],
		headline: "Combine git branches",
		detail: (sub) => `Combining changes from another branch (\`git ${sub}\`).`,
	},
];

function explainGit(sub: string, trimmed: string): ToolExplanation {
	const rule = GIT_RULES.find((r) => r.subs.includes(sub));
	if (rule) return make(rule.headline, rule.detail(sub));
	return make("Use git", `Running a git command: \`${trimmed}\``);
}

interface PackageManagerRule {
	subs: readonly string[];
	headline: string;
	detail: (head: string, sub: string, trimmed: string) => string;
}

const PACKAGE_MANAGERS: ReadonlySet<string> = new Set([
	"npm",
	"bun",
	"pnpm",
	"yarn",
]);

const PACKAGE_MANAGER_RULES: readonly PackageManagerRule[] = [
	{
		subs: ["install", "i", "add"],
		headline: "Install packages",
		detail: (head, sub) =>
			`Downloading project dependencies from the internet (\`${head} ${sub}\`).`,
	},
	{
		subs: ["run"],
		headline: "Run a project script",
		detail: (_head, _sub, trimmed) => `Running a project script: \`${trimmed}\``,
	},
	{
		subs: ["test"],
		headline: "Run automated tests",
		detail: () => "Running the project's automated tests.",
	},
	{
		subs: ["build"],
		headline: "Build the project",
		detail: () => "Compiling the project for release.",
	},
];

function explainPackageManager(
	head: string,
	sub: string,
	trimmed: string,
): ToolExplanation | null {
	const rule = PACKAGE_MANAGER_RULES.find((r) => r.subs.includes(sub));
	return rule ? make(rule.headline, rule.detail(head, sub, trimmed)) : null;
}

function shellHeadAndSub(trimmed: string): { head: string; sub: string } {
	const first = trimmed.split(/[|;&]/)[0]?.trim() ?? trimmed;
	const tokens = first.split(/\s+/);
	return {
		head: tokens[0]?.toLowerCase() ?? "",
		sub: tokens[1]?.toLowerCase() ?? "",
	};
}

function explainShellCommand(cmd: string): ToolExplanation {
	const trimmed = cmd.trim();
	const { head, sub } = shellHeadAndSub(trimmed);

	if (head === "git") return explainGit(sub, trimmed);
	if (PACKAGE_MANAGERS.has(head)) {
		const explained = explainPackageManager(head, sub, trimmed);
		if (explained) return explained;
	}
	const rule = SHELL_RULES.find((r) => r.heads.includes(head));
	if (rule) return make(rule.headline, rule.detail(trimmed));
	return make(
		"Run a terminal command",
		`Running in the terminal: \`${trimmed}\``,
	);
}

type Fields = Record<string, unknown>;

type Explainer = (headline: string, parsed: Fields) => ToolExplanation;

function withTarget(
	pick: (parsed: Fields) => string | null,
	found: (headline: string, target: string) => ToolExplanation,
	missing: string,
): Explainer {
	return (headline, parsed) => {
		const target = pick(parsed);
		return target ? found(headline, target) : { headline, detail: missing };
	};
}

const explainShellTool = withTarget(
	pickCommand,
	(_headline, cmd) => explainShellCommand(cmd),
	"Running a terminal command.",
);

const explainReadTool = withTarget(
	pickPath,
	(headline, p) => ({
		headline,
		detail: `Reading the file \`${basename(p)}\` so it can understand the current code. No changes are made.`,
	}),
	"Reading a file. No changes are made.",
);

const explainWriteTool = withTarget(
	pickPath,
	(_headline, p) => ({
		headline: "Save changes to a file",
		detail: `Creating or overwriting the file \`${basename(p)}\`. This will replace anything that was there before.`,
	}),
	"Creating or overwriting a file.",
);

const explainEditTool = withTarget(
	pickPath,
	(headline, p) => ({
		headline,
		detail: `Editing the file \`${basename(p)}\` — changing specific parts of it without rewriting the whole thing.`,
	}),
	"Editing a file in place.",
);

const explainContentSearchTool = withTarget(
	pickQuery,
	(headline, q) => ({
		headline,
		detail: `Searching the project for the text "${q}".`,
	}),
	"Searching the project for matching text.",
);

const explainFileSearchTool = withTarget(
	(parsed) => pickQuery(parsed) ?? pickPath(parsed),
	(headline, q) => ({
		headline,
		detail: `Looking for files matching "${q}".`,
	}),
	"Looking for files in the project.",
);

const explainFetchTool = withTarget(
	pickUrl,
	(headline, u) => ({
		headline,
		detail: `Reading a webpage from the internet: ${u}`,
	}),
	"Reading a webpage from the internet.",
);

const explainWebSearchTool = withTarget(
	pickQuery,
	(headline, q) => ({
		headline,
		detail: `Searching the web for "${q}".`,
	}),
	"Searching the web.",
);

const explainAgentTool: Explainer = (headline) => ({
	headline,
	detail:
		"Asking a separate helper AI to investigate something on its own, then report back. Helps keep this conversation focused.",
});

const explainTodoTool: Explainer = (headline) => ({
	headline,
	detail:
		"Updating its internal to-do list so it can keep track of progress on a multi-step task.",
});

const EXPLAINERS: ReadonlyMap<string, Explainer> = new Map(
	(
		[
			[["bash", "shell", "run_command", "exec", "run_shell_command"], explainShellTool],
			[["read", "read_file", "view_file", "cat", "view"], explainReadTool],
			[["write", "write_to_file", "create_file"], explainWriteTool],
			[["edit", "multiedit", "patch", "apply_patch", "replace"], explainEditTool],
			[["grep", "ripgrep", "search", "search_codebase"], explainContentSearchTool],
			[["glob", "find", "list_files", "ls"], explainFileSearchTool],
			[["webfetch", "fetch", "browser_action"], explainFetchTool],
			[["websearch", "search_web"], explainWebSearchTool],
			[["agent", "spawn"], explainAgentTool],
			[["task", "todowrite", "todo_write"], explainTodoTool],
		] as ReadonlyArray<readonly [readonly string[], Explainer]>
	).flatMap(([names, explainer]) =>
		names.map((name): [string, Explainer] => [name, explainer]),
	),
);

function parseToolInput(inputJson: string): Fields | null {
	try {
		const raw = JSON.parse(inputJson) as unknown;
		if (raw && typeof raw === "object" && !Array.isArray(raw)) {
			return raw as Fields;
		}
	} catch {
	}
	return null;
}

function explainDaemonEvent(parsed: Fields | null): ToolExplanation {
	const event = parsed?.event;
	const detail = parsed?.detail;
	if (typeof event === "string" && event.length > 0) {
		const verb =
			event === "start" ? "started" : event === "stop" ? "stopped" : event;
		return {
			headline: "SigmaShake itself",
			detail: `SigmaShake ${verb}${typeof detail === "string" && detail.length > 0 ? ` — ${detail}` : ""}.`,
		};
	}
	return {
		headline: "SigmaShake itself",
		detail: "A SigmaShake lifecycle event.",
	};
}

export function explainToolCall(
	tool: string | null | undefined,
	inputJson: string,
): ToolExplanation {
	const toolName = tool ?? "";
	const key = toolName.toLowerCase();
	const headline = friendlyToolVerb(toolName);
	const parsed = parseToolInput(inputJson);

	if (key === "__daemon") return explainDaemonEvent(parsed);

	if (!parsed) return { headline, detail: `${headline}.` };

	const explainer = EXPLAINERS.get(key);
	return explainer
		? explainer(headline, parsed)
		: { headline, detail: `${headline}.` };
}
