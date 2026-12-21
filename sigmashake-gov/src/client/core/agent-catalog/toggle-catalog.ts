export interface HookSpec {
  id: string;
  ssgSubcommand: string;
  label: string;
  description: string;
  whyNeeded?: string;
  impact?: 'required' | 'recommended' | 'optional';
  metric?: string;
}

export interface McpToolGroup {
  id: string;
  label: string;
  description: string;
}

export interface McpSpec {
  id: string;
  label: string;
  transport: 'stdio';
  toolGroups: McpToolGroup[];
  whyNeeded?: string;
  impact?: 'required' | 'recommended' | 'optional';
  metric?: string;
}

export const HOOK_CATALOG: HookSpec[] = [
  {
    id: 'PreToolUse',
    ssgSubcommand: 'eval',
    label: 'Pre-tool gate',
    description:
      'Evaluates every tool call against governance rules before it runs.',
    whyNeeded:
      'This is how SSG actually blocks anything. Without it, rules are loaded but never consulted — a rule that says "deny rm -rf /" will not stop the call from running.',
    impact: 'required',
    metric: 'Median eval < 2ms · blocks 100% of denied calls',
  },
  {
    id: 'PostToolUse',
    ssgSubcommand: 'post-eval',
    label: 'Post-tool feed',
    description:
      'Sends tool results to the dashboard graph after each tool call.',
    whyNeeded:
      'Powers the session graph, blocked-commands view, and the dashboard timeline. Without it the dashboard stays empty and audit replay loses tool outputs.',
    impact: 'recommended',
    metric: 'Powers the session graph + audit replay',
  },
  {
    id: 'UserPromptSubmit',
    ssgSubcommand: 'health',
    label: 'Health check',
    description:
      'Verifies the ssg daemon is running at the start of each user prompt.',
    whyNeeded:
      'If the daemon crashed, every later PreToolUse silently no-ops and the agent runs ungoverned. This hook surfaces "daemon down" before you give the agent a new task.',
    impact: 'recommended',
    metric: '~1 check per prompt · fails open on daemon down',
  },
  {
    id: 'SessionStart',
    ssgSubcommand: 'session-start',
    label: 'Session start',
    description:
      'Emits a session-open audit row and self-heals settings on session startup.',
    whyNeeded:
      "Anchors every later audit row to a session. Also re-applies the rules-active banner and repairs settings.json if Claude Code overwrote SSG's hook block.",
    impact: 'recommended',
    metric: 'Self-heals settings.json · banner shown on launch',
  },
  {
    id: 'PreCompact',
    ssgSubcommand: 'pre-compact',
    label: 'Pre-compact',
    description: 'Runs before context compaction so governance state is saved.',
    whyNeeded:
      'Snapshots pending approvals + active session id before Claude Code compacts the conversation, so post-compact tool calls stay attached to the right audit thread.',
    impact: 'optional',
    metric: 'Preserves audit continuity across compactions',
  },
  {
    id: 'SessionEnd',
    ssgSubcommand: 'session-end',
    label: 'Session end',
    description: 'Emits a session-close audit row when the session ends.',
    whyNeeded:
      'Closes the audit envelope cleanly so the dashboard knows the session ended (vs. crashed). Affects session-duration metrics and the "active sessions" counter.',
    impact: 'optional',
    metric: 'Marks sessions closed in the dashboard',
  },
  {
    id: 'Stop',
    ssgSubcommand: 'stop',
    label: 'Stop marker',
    description: 'Records a completion marker when the agent finishes a task.',
    whyNeeded:
      "Used by the dashboard's session timeline to mark turn boundaries. Lets the analytics view group tool calls by turn instead of treating one long session as a single blob.",
    impact: 'optional',
    metric: 'Turn boundaries in the session timeline',
  },
  {
    id: 'SubagentStop',
    ssgSubcommand: 'subagent-stop',
    label: 'Subagent stop',
    description:
      'Records a completion marker when a spawned subagent finishes.',
    whyNeeded:
      'Same as Stop but for Task-spawned subagents. Without it, subagent activity is attributed to the parent and the dashboard\'s "agents per session" count is wrong.',
    impact: 'optional',
    metric: 'Attributes subagent work correctly',
  },
];

const MCP_TOOL_GROUPS: McpToolGroup[] = [
  {
    id: 'core',
    label: 'Core',
    description:
      'Evaluate, check, status, blocked, memory, debug snapshot/RCA/watch/replay.',
  },
  {
    id: 'fleet',
    label: 'Fleet',
    description:
      'Fleet MDM control-plane tools (device policy, enrollment, telemetry).',
  },
  {
    id: 'onboarding',
    label: 'Onboarding',
    description: 'Guided first-run and team onboarding tools.',
  },
  {
    id: 'orch',
    label: 'Orchestrator',
    description: 'Release orchestration tools for multi-platform ssg releases.',
  },
  {
    id: 'coder',
    label: 'Coder Bridge',
    description:
      'Aider-as-tool: exposes write/ask/run tools backed by aider for MCP hosts ' +
      'whose native write tools are disabled (Pi "little coder extension", chat-only modes).',
  },
];

export const MCP_CATALOG: McpSpec[] = [
  {
    id: 'ssg-governance',
    label: 'SSG Governance MCP',
    transport: 'stdio',
    toolGroups: MCP_TOOL_GROUPS,
    whyNeeded:
      'For agents without a PreToolUse hook (Cursor, Copilot, …) this MCP is the ONLY way SSG can be consulted — the agent has to call ssg_evaluate itself before running a tool. Disabling it leaves the agent ungoverned.',
    impact: 'required',
    metric: 'Exposes ssg_evaluate · the only gate for non-Claude agents',
  },
];

const CODEX_HOOK_IDS = HOOK_CATALOG.filter(h => h.id !== 'SessionEnd').map(
  h => h.id,
);

export const AGENT_HOOK_APPLICABILITY: Record<string, string[]> = {
  'claude-code': HOOK_CATALOG.map(h => h.id),
  cursor: [],
  grok: ['PreToolUse', 'PostToolUse'],
  copilot: [],
  codex: CODEX_HOOK_IDS,
  antigravity: [],
  pi: [],
  aider: [],
  opencode: [],
  replit: [],
  'grok-bot': [],
  generic: [],
};

export const AGENT_MCP_APPLICABILITY: Record<string, string[]> = {
  'claude-code': [],
  cursor: ['ssg-governance'],
  grok: ['ssg-governance'],
  copilot: ['ssg-governance'],
  codex: ['ssg-governance'],
  antigravity: ['ssg-governance'],
  pi: ['ssg-governance'],
  aider: [],
  opencode: ['ssg-governance'],
  replit: ['ssg-governance'],
  'grok-bot': ['ssg-governance'],
  generic: [],
};
