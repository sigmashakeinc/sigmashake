import type { WizardInitPlan } from "../../bun/rpc-types";

export type DevkitState = "skipped" | "installing" | "failed";
export interface DevkitOutcome {
  state: DevkitState;
  text: string;
}

export function devkitPlanLines(devkit: WizardInitPlan["devkit"]): string[] {
  if (!devkit) return [];
  if (devkit.skipped) return [`Developer services: skipped (${devkit.skipped}).`];
  return devkit.tools.map((t) => {
    const detail = t.detail ? ` (${t.detail})` : "";
    if (t.action === "install") return `${t.name}: will be installed.`;
    if (t.action === "none") return `${t.name}: adopted, it is already installed${detail}.`;
    if (t.action === "guide") return `${t.name}: unavailable here. Run ssg devkit install.`;
    return `${t.name}: ${t.action}${detail}.`;
  });
}

/** The devkit line that `ssg init` printed, as a state the user can read. Null when there is none. */
export function devkitOutcomeFromLog(log: string): DevkitOutcome | null {
  const line = log.split("\n").map((l) => l.trim()).filter((l) => l.startsWith("devkit:")).at(-1);
  if (!line) return null;
  if (line.startsWith("devkit: skipped")) return { state: "skipped", text: "skipped" };
  if (line.includes("in the background")) {
    return { state: "installing", text: "installing in the background" };
  }
  return { state: "failed", text: `failed (${line.slice("devkit:".length).trim()})` };
}

/** A skip counts only when the host's command carries --no-devkit. An old host drops the field. */
export function devkitSkipHonored(skip: boolean, equivalentCommand: string | undefined): boolean {
  return !skip || (equivalentCommand ?? "").includes("--no-devkit");
}

export function manualInitCommand(skip: boolean): string {
  return skip ? "ssg init --no-devkit" : "ssg init";
}
