import { isMASWebview } from "../lib/mas";
import type { ConfigGuardStatus } from "./useConfigGuard";
import { useConfigGuardHealth } from "./useConfigGuard";
import { useMemoryGuardHealth } from "./useMemoryGuard";
import { useSsgUpdate } from "./useSsgUpdate";
import { useFetch } from "./useFetch";
import { useSseEvents } from "./useSseEvents";
import { useTabGuard } from "./useTabGuard";

export interface DashboardNotification {
  id: string;
  severity: "critical" | "warning" | "info";
  title: string;
  detail: string;
  link?: { label: string; href: string };
}

function guardSeverity(
  status: ConfigGuardStatus,
  _enabled: boolean,
): "critical" | "warning" | null {
  if (status === "protected") return null;
  if (status === "tamper") return "critical";
  return "warning";
}

function plural(count: number): string {
  return count === 1 ? "" : "s";
}

interface GuardStateCopy {
  severity: "critical" | "warning";
  title: string;
  detail: (driftOpenCount: number, protectedFileCount: number) => string;
  linkLabel: string;
}

interface GuardCopy {
  slug: string;
  href: string;
  off: GuardStateCopy;
  states: Partial<Record<ConfigGuardStatus, GuardStateCopy>>;
}

const CONFIG_GUARD_COPY: GuardCopy = {
  slug: "config-guard",
  href: "/config-guard",
  off: {
    severity: "warning",
    title: "Config Guard is off",
    detail: () =>
      "Your AI-agent config files are not being watched. Enable Config Guard to protect them.",
    linkLabel: "Open Config Guard",
  },
  states: {
    tamper: {
      severity: "critical",
      title: "Config tamper detected",
      detail: (drift) =>
        drift > 0
          ? `${drift} protected config file${plural(drift)} changed off baseline. Review now to confirm or restore.`
          : "A protected config file changed off baseline. Review now to confirm or restore.",
      linkLabel: "Review now",
    },
    attention: {
      severity: "warning",
      title: "Config file changed",
      detail: (drift) =>
        drift > 0
          ? `${drift} config change${plural(drift)} on protected files need review.`
          : "A protected config file changed — review it in Config Guard.",
      linkLabel: "Review",
    },
    stale: {
      severity: "warning",
      title: "Config Guard re-checking",
      detail: (_drift, count) =>
        `Re-scanning ${count} protected file${plural(count)}…`,
      linkLabel: "Open Config Guard",
    },
  },
};

const MEMORY_GUARD_COPY: GuardCopy = {
  slug: "memory-guard",
  href: "/memory-guard",
  off: {
    severity: "warning",
    title: "Memory Guard is off",
    detail: () =>
      "Your AI-agent memory files (CLAUDE.md, AGENTS.md, memory store) are not being watched.",
    linkLabel: "Open Memory Guard",
  },
  states: {
    tamper: {
      severity: "critical",
      title: "Memory tamper detected",
      detail: (drift) =>
        drift > 0
          ? `${drift} protected memory file${plural(drift)} changed off baseline. Review now to confirm or restore.`
          : "A protected memory file changed off baseline. Review now to confirm or restore.",
      linkLabel: "Review now",
    },
    attention: {
      severity: "warning",
      title: "Memory file changed",
      detail: (drift) =>
        drift > 0
          ? `${drift} memory change${plural(drift)} on protected files need review.`
          : "A protected memory file changed — review it in Memory Guard.",
      linkLabel: "Review",
    },
    stale: {
      severity: "warning",
      title: "Memory Guard re-checking",
      detail: (_drift, count) =>
        `Re-scanning ${count} protected memory file${plural(count)}…`,
      linkLabel: "Open Memory Guard",
    },
  },
};

function ownStateCopy(
  copy: GuardCopy,
  status: string,
): GuardStateCopy | undefined {
  if (!Object.hasOwn(copy.states, status)) return undefined;
  return copy.states[status as ConfigGuardStatus];
}

function guardNotification(
  copy: GuardCopy,
  status: ConfigGuardStatus,
  enabled: boolean,
  protectedFileCount: number,
  driftOpenCount: number,
  present: boolean,
): DashboardNotification | null {
  if (!present) return null;
  const sev = guardSeverity(status, enabled);
  if (sev === null) return null;

  const isOff = !enabled || status === "disabled";
  const state = isOff ? copy.off : ownStateCopy(copy, status);
  if (!state) return null;
  const stateKey = isOff ? "disabled" : status;
  return {
    id: `client:${copy.slug}:${stateKey}`,
    severity: state.severity,
    title: state.title,
    detail: state.detail(driftOpenCount, protectedFileCount),
    link: { label: state.linkLabel, href: copy.href },
  };
}

export function configGuardNotification(
  status: ConfigGuardStatus,
  enabled: boolean,
  protectedFileCount: number,
  driftOpenCount: number,
  present: boolean,
): DashboardNotification | null {
  return guardNotification(
    CONFIG_GUARD_COPY,
    status,
    enabled,
    protectedFileCount,
    driftOpenCount,
    present,
  );
}

function memoryGuardNotification(
  status: ConfigGuardStatus,
  enabled: boolean,
  protectedFileCount: number,
  driftOpenCount: number,
  present: boolean,
): DashboardNotification | null {
  return guardNotification(
    MEMORY_GUARD_COPY,
    status,
    enabled,
    protectedFileCount,
    driftOpenCount,
    present,
  );
}

interface ModeStateData {
  mode: string;
}

interface AuditDegradedData {
  degraded: boolean;
  since?: number;
}

function updateNotification(
  updateAvailable: boolean,
  latestVersion: string | null | undefined,
  runningVersion: string | null | undefined,
): DashboardNotification | null {
  if (isMASWebview() || !updateAvailable || !latestVersion) return null;
  return {
    id: `client:update:${latestVersion}`,
    severity: "info",
    title: `SSG v${latestVersion} available`,
    detail: runningVersion
      ? `You're on v${runningVersion}. Update now to get the latest fixes and features.`
      : "A newer version of SSG is available. Update now to get the latest fixes and features.",
    link: { label: "Update now", href: "/" },
  };
}

const MODE_COPY: Readonly<
  Record<"off" | "soft", { title: string; detail: string }>
> = {
  off: {
    title: "SSG is OFF — kill switch engaged",
    detail:
      "Every tool call is being allowed without evaluation. Resume enforcement to restore protection.",
  },
  soft: {
    title: "SSG is in SOFT mode",
    detail:
      "Block decisions are being downgraded to prompts. Workflow keeps moving but protection is reduced.",
  },
};

const AUDIT_MODE_COPY = {
  title: "SSG is in AUDIT mode",
  detail:
    "Rules match for the audit log only — nothing is being blocked or prompted.",
};

function modeNotification(ssgMode: string): DashboardNotification | null {
  if (ssgMode === "on") return null;
  const copy =
    ssgMode === "off" || ssgMode === "soft"
      ? MODE_COPY[ssgMode]
      : AUDIT_MODE_COPY;
  return {
    id: `client:mode:${ssgMode}`,
    severity: ssgMode === "off" ? "critical" : "warning",
    title: copy.title,
    detail: copy.detail,
    link: { label: "Go to Dashboard", href: "/" },
  };
}

function multiTabNotification(
  otherTabCount: number,
): DashboardNotification | null {
  if (otherTabCount <= 0) return null;
  return {
    id: `client:multitab:${otherTabCount}`,
    severity: "info",
    title: `${otherTabCount + 1} dashboard tabs open`,
    detail: `Multiple tabs hold live SSE connections. Close extra tabs to avoid connection limits.`,
  };
}

function auditDegradedNotification(
  auditData: AuditDegradedData | null | undefined,
): DashboardNotification | null {
  if (!auditData?.degraded) return null;
  const since = auditData.since
    ? new Date(auditData.since).toLocaleTimeString()
    : "recently";
  return {
    id: "client:audit-degraded",
    severity: "warning",
    title: "Audit pipeline degraded",
    detail: `Audit entries may be missing since ${since}. Run \`ssg daemon --status\` to inspect.`,
  };
}

export function useDashboardNotifications(): DashboardNotification[] {
  const {
    status: cgStatus,
    enabled: cgEnabled,
    protectedFileCount: cgCount,
    driftOpenCount: cgDrift,
    present: cgPresent,
    loading: cgLoading,
  } = useConfigGuardHealth();

  const {
    status: mgStatus,
    enabled: mgEnabled,
    protectedFileCount: mgCount,
    driftOpenCount: mgDrift,
    present: mgPresent,
    loading: mgLoading,
  } = useMemoryGuardHealth();

  const { updateAvailable, latestVersion, runningVersion } = useSsgUpdate();

  const modeSse = useSseEvents(["mode-changed"]);
  const { data: modeData } = useFetch<ModeStateData>("/api/json/mode", [
    modeSse["mode-changed"],
  ]);
  const ssgMode = modeData?.mode ?? "on";

  const { otherTabCount } = useTabGuard();

  const { data: auditData } = useFetch<AuditDegradedData>("/api/state/activity-degraded");

  const candidates: Array<DashboardNotification | null> = [
    cgLoading && !cgPresent
      ? null
      : configGuardNotification(cgStatus, cgEnabled, cgCount, cgDrift, cgPresent),
    mgLoading && !mgPresent
      ? null
      : memoryGuardNotification(mgStatus, mgEnabled, mgCount, mgDrift, mgPresent),
    updateNotification(updateAvailable, latestVersion, runningVersion),
    modeNotification(ssgMode),
    multiTabNotification(otherTabCount),
    auditDegradedNotification(auditData),
  ];
  return candidates.filter(
    (item): item is DashboardNotification => item !== null,
  );
}

export function useNotificationCounts(): { total: number; critical: number } {
  const items = useDashboardNotifications();
  return {
    total: items.length,
    critical: items.filter((i) => i.severity === "critical").length,
  };
}
