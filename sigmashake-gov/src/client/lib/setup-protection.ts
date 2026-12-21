type Status = "ok" | "warn" | "fail" | "skip";

export type SetupProtectionInput = {
  summary: { overall: Status };
  daemon: { alive: boolean };
  dashboard: { alive: boolean };
  rules: { local_count: number; global_count: number };
  active_adapter: string | null;
};

export type SetupProtection = {
  status: "protected" | "attention" | "offline";
  label: string;
  title: string;
  detail: string;
  nextAction: string;
};

export function setupProtection(input: SetupProtectionInput): SetupProtection {
  if (!input.daemon.alive || !input.dashboard.alive) {
    return {
      status: "offline",
      label: "Offline",
      title: "Protection offline",
      detail: "SSG cannot confirm local enforcement while the daemon or dashboard service is down.",
      nextAction: "Start SigmaShake Desktop again, or run `ssg daemon` and `ssg serve`, then refresh.",
    };
  }

  if (!input.active_adapter) {
    return {
      status: "attention",
      label: "Needs attention",
      title: "Connect your AI agent",
      detail: "SSG is running, but no active AI-agent adapter is selected for this project.",
      nextAction: "Run `ssg init --client=<your-agent>` or use Quick Setup.",
    };
  }

  if (input.rules.local_count + input.rules.global_count === 0) {
    return {
      status: "attention",
      label: "Needs attention",
      title: "Install a safety baseline",
      detail: "The agent is connected, but there are no local or global rules to enforce yet.",
      nextAction: "Install the Balanced Protection preset from Rules or Hub.",
    };
  }

  if (input.summary.overall === "fail") {
    return {
      status: "attention",
      label: "Needs attention",
      title: "Protection needs review",
      detail: "Core enforcement is present, but one or more setup checks failed.",
      nextAction: "Review the failed check below and follow its copy-paste fix.",
    };
  }

  return {
    status: "protected",
    label: "Protected",
    title: "SSG is enforcing",
    detail: "SSG is on and checking every AI-agent tool call for this project.",
    nextAction: "No action needed. SigmaShake will interrupt only when an action is risky.",
  };
}
