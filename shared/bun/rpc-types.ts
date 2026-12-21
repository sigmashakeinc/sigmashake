export type RPCSchema<T> = T;

export type SetupStatus =
  | { status: "resolving" }
  | { status: "starting-daemon" }
  | { status: "downloading-ssg"; percent: number; bytes?: number; total?: number | null }
  | { status: "ready" }
  | {
      status: "error";
      stage:
        | "ssg-not-found"
        | "daemon-spawn-failed"
        | "daemon-failed"
        | "window-failed"
        | "welcome";
      message: string;
    };

export type WizardState = {
  profile: string | null;
  agent: string | null;
  authCompleted: boolean | null;
  setupCompleted: boolean;
};

export type AgentMetaDto = {
  id: string;
  displayName: string;
  vendor: string;
  tagline: string;
  accent: string;
  glyph: string;
  recommended?: boolean;
  detected: boolean;
  healthy: boolean;
};

export type StartupStatusReply = { hasStatus: boolean; status?: SetupStatus };

export type SetupRPC = {
  bun: RPCSchema<{
    requests: {
      retryStartup: { params: {}; response: { ok: boolean } };
      openStartupLog: { params: {}; response: { ok: boolean } };
      getStartupStatus: { params: {}; response: StartupStatusReply };
      getAppInfo: { params: {}; response: { version: string } };
    };
    messages: {};
  }>;
  webview: RPCSchema<{
    requests: {};
    messages: {
      setupStatus: SetupStatus;
    };
  }>;
};

export type WizardMcpServerToggle = {
  enabled: boolean;
  toolGroups: string[];
};

export type WireHookToggle = { id: string; enabled: boolean };

export type WireMcpToggle = { id: string; enabled: boolean; toolGroups: string[] };

export type WireMcpChange = { id: string; enabled?: boolean; toolGroups?: string[] };

export type WireResolvedToggles = { hooks: WireHookToggle[]; mcp: WireMcpToggle[] };

export type WizardDiffLineKind = "add" | "remove" | "context";
export type WizardDiffLine = {
  kind: WizardDiffLineKind;
  text: string;
  lineNumber: number;
};
export type WizardFileDiffKind = "create" | "modify" | "delete";
export type WizardFileDiff = {
  path: string;
  kind: WizardFileDiffKind;
  added: number;
  removed: number;
  unchanged: boolean;
  hunks: WizardDiffLine[];
};
export type WizardPlanFileOp = {
  path: string;
  kind: "create" | "modify";
  summary: string;
  detail: string;
  revert: string;
  contentSample?: string;
  predictedDiff?: WizardFileDiff;
};
export type WizardPlanAdapterOp = {
  name: string;
  summary: string;
  touches: string[];
  revert: string;
  touchedPaths?: Array<{
    path: string;
    kind: "create" | "modify";
    existed: boolean;
  }>;
};
export type WizardInitPlan = {
  cwd: string;
  files: WizardPlanFileOp[];
  adapters: WizardPlanAdapterOp[];
  smartDetection: { enabled: boolean; rulesets: string[]; summary: string };
  autostart: { enabled: boolean; platform: string; revert: string };
  docs: Array<{ label: string; url: string }>;
  rollbackCommand: string;
  devkit?: {
    skipped?: string;
    tools: Array<{ id: string; name: string; action: string; detail?: string }>;
  };
};

export type HubRulesetDto = {
  id: string;
  title: string;
  author: string;
  technologies: string[];
  ruleCount: number;
  downloadCount: number;
  categories?: { id: string; count: number }[];
};

export type WizardRPC = {
  bun: RPCSchema<{
    requests: {
      setProfile: {
        params: { profile: string };
        response: { ok: boolean; error?: string };
      };
      listAgents: {
        params: {};
        response: { ok: boolean; agents: AgentMetaDto[]; error?: string };
      };
      setAgent: {
        params: { agent: string };
        response: { ok: boolean; error?: string };
      };
      skipAgent: { params: {}; response: { ok: boolean } };
      finishWizard: { params: {}; response: { ok: boolean } };
      finishWizardToPath: { params: { path: string }; response: { ok: boolean } };
      markComplete: { params: {}; response: { ok: boolean } };
      getWizardState: { params: {}; response: WizardState };
      getAgentToggles: {
        params: { agentId: string };
        response: {
          ok: boolean;
          resolved?: WireResolvedToggles;
          error?: string;
          fallbackUsed?: boolean;
        };
      };
      setAgentToggles: {
        params: {
          agentId: string;
          changes: { hooks?: WireHookToggle[]; mcp?: WireMcpChange[] };
        };
        response: { ok: boolean; error?: string };
      };
      listHubRulesets: {
        params: { query?: string };
        response: {
          ok: boolean;
          rulesets?: HubRulesetDto[];
          error?: string;
        };
      };
      getInitPlan: {
        params: {
          projectDir?: string;
          client?: string;
          noSmart?: boolean;
          noRules?: boolean;
          noDevkit?: boolean;
          selfProtection?: boolean;
        };
        response: {
          ok: boolean;
          plan?: WizardInitPlan;
          equivalentCommand?: string;
          error?: string;
        };
      };
      getDefaultProjectDir: {
        params: {};
        response: { dir: string; home: string; cwd: string };
      };
      pickDirectory: {
        params: { startDir?: string; title?: string };
        response: {
          ok: boolean;
          path?: string;
          reason?: string;
        };
      };
      runInstall: {
        params: {
          projectDir: string;
          client?: string;
          noSmart?: boolean;
          noRules?: boolean;
          noDevkit?: boolean;
          selfProtection?: boolean;
          hubRulesets?: string[];
          createShortcut?: boolean;
          startAtLogin?: boolean;
        };
        response: {
          ok: boolean;
          error?: string;
          log?: string;
          equivalentCommand?: string;
          hubInstalled?: string[];
          hubFailed?: string[];
        };
      };
    };
    messages: {};
  }>;
  webview: RPCSchema<{ requests: {}; messages: {} }>;
};
