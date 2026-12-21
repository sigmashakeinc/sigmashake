import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  loadPrefs,
  putPrefs,
  type TerminalPrefs,
  type TerminalPrefsDocument,
} from "./prefsClient";

export type OnboardingSurface = "loading" | "getting-started" | "none";

export type OnboardingMilestone =
  | "wizard-completed"
  | "wizard-dismissed"
  | "getting-started-dismissed"
  | "task-create"
  | "task-type"
  | "task-help"
  | "task-metrics";

export const CHECKLIST_PREF_KEYS = [
  "task_create_done",
  "task_type_done",
  "task_help_done",
  "task_metrics_done",
] as const;

export type ChecklistPrefKey = typeof CHECKLIST_PREF_KEYS[number];

function isTrue(prefs: TerminalPrefs, key: string): boolean {
  return prefs[key] === true;
}

export function onboardingMilestonePatch(
  milestone: OnboardingMilestone,
): Record<string, unknown> {
  switch (milestone) {
    case "wizard-completed": return {wizard_done: true};
    case "wizard-dismissed": return {wizard_dismissed: true};
    case "getting-started-dismissed": return {checklist_dismissed: true};
    case "task-create": return {task_create_done: true};
    case "task-type": return {task_type_done: true};
    case "task-help": return {task_help_done: true};
    case "task-metrics": return {task_metrics_done: true};
  }
}

export function selectOnboardingSurface(
  loaded: boolean,
  prefs: TerminalPrefs,
  metricsAvailable = true,
  reopened = false,
): OnboardingSurface {
  if (!loaded) return "loading";
  const requiredTasks = metricsAvailable
    ? CHECKLIST_PREF_KEYS
    : CHECKLIST_PREF_KEYS.filter((key) => key !== "task_metrics_done");
  const allTasksDone = requiredTasks.every((key) => isTrue(prefs, key));
  if (
    reopened ||
    (!isTrue(prefs, "checklist_dismissed") && !allTasksDone)
  ) {
    return "getting-started";
  }
  return "none";
}

export function isChecklistTypingKey(
  event: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey">,
): boolean {
  return event.key.length === 1 && !event.ctrlKey && !event.metaKey;
}

export function canRecordChecklistSignal(
  checklistBaselineAt: number | null,
): boolean {
  return checklistBaselineAt !== null;
}

export function checklistBaselineForVisibility(
  visible: boolean,
  current: number | null,
  now = Date.now(),
): number | null {
  if (!visible) return null;
  return current ?? now;
}

type ChecklistMilestone = Extract<
  OnboardingMilestone,
  "task-create" | "task-type" | "task-help" | "task-metrics"
>;

export function createChecklistSignalRecorder(
  getBaseline: () => number | null,
  writeMilestone: (milestone: ChecklistMilestone) => void,
): (milestone: ChecklistMilestone) => void {
  return (milestone) => {
    if (!canRecordChecklistSignal(getBaseline())) return;
    writeMilestone(milestone);
  };
}

export function mergePrefsIfChanged(
  current: TerminalPrefs,
  partial: Record<string, unknown>,
): TerminalPrefs {
  for (const [key, value] of Object.entries(partial)) {
    if (!Object.is(current[key], value)) return {...current, ...partial};
  }
  return current;
}

export interface MilestoneWriter {
  write(partial: Record<string, unknown>): void;
  pending(): Record<string, unknown>;
}

export function createMilestoneWriter(
  applyLocal: (partial: Record<string, unknown>) => void,
  persist: (
    partial: Record<string, unknown>,
  ) => Promise<TerminalPrefsDocument | null> = putPrefs,
): MilestoneWriter {
  const pending: Record<string, unknown> = {};
  return {
    write(partial) {
      applyLocal(partial);
      Object.assign(pending, partial);
      const attempted = {...pending};
      void persist(attempted).then((result) => {
        if (result === null) return;
        for (const [key, value] of Object.entries(attempted)) {
          if (pending[key] === value) delete pending[key];
        }
      });
    },
    pending() {
      return {...pending};
    },
  };
}

export interface UseOnboardingResult {
  loaded: boolean;
  surface: OnboardingSurface;
  prefs: TerminalPrefs;
  checklistBaselineAt: number | null;
  gettingStartedReopened: boolean;
  wizardCompleted(): void;
  wizardDismissed(): void;
  gettingStartedDismissed(): void;
  reopenGettingStarted(): void;
  gettingStartedVisibilityChanged(visible: boolean): void;
  userCreatedSession(): void;
  userTypedPrintableKey(): void;
  helpActivated(): void;
  metricsInteracted(): void;
}

export function useOnboarding(metricsAvailable = true): UseOnboardingResult {
  const [loaded, setLoaded] = useState(false);
  const [prefs, setPrefs] = useState<TerminalPrefs>({});
  const [reopened, setReopened] = useState(false);
  const [checklistBaselineAt, setChecklistBaselineAt] =
    useState<number | null>(null);
  const checklistBaselineRef = useRef<number | null>(null);
  const sessionMilestonesRef = useRef<Record<string, unknown>>({});

  const writer = useMemo(
    () => createMilestoneWriter((partial) => {
      Object.assign(sessionMilestonesRef.current, partial);
      setPrefs((current) => mergePrefsIfChanged(current, partial));
    }),
    [],
  );

  useEffect(() => {
    let cancelled = false;
    void loadPrefs().then((document) => {
      if (cancelled) return;
      const loadedPrefs: TerminalPrefs = {
        ...(document?.prefs ?? {}),
        ...sessionMilestonesRef.current,
      };
      if (loadedPrefs["task_type_done"] === true) {
        sessionMilestonesRef.current["task_type_done"] = true;
      }
      setPrefs(loadedPrefs);
      setLoaded(true);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const surface = selectOnboardingSurface(
    loaded,
    prefs,
    metricsAvailable,
    reopened,
  );

  const gettingStartedVisibilityChanged = useCallback((visible: boolean) => {
    const baseline = checklistBaselineForVisibility(
      visible,
      checklistBaselineRef.current,
    );
    checklistBaselineRef.current = baseline;
    setChecklistBaselineAt(baseline);
  }, []);

  const writeMilestone = useCallback((milestone: OnboardingMilestone) => {
    writer.write(onboardingMilestonePatch(milestone));
  }, [writer]);

  const afterChecklistBaseline = useMemo(
    () => createChecklistSignalRecorder(
      () => checklistBaselineRef.current,
      writeMilestone,
    ),
    [writeMilestone],
  );

  const wizardCompleted = useCallback(() => {
    writeMilestone("wizard-completed");
  }, [writeMilestone]);
  const wizardDismissed = useCallback(() => {
    writeMilestone("wizard-dismissed");
  }, [writeMilestone]);
  const gettingStartedDismissed = useCallback(() => {
    setReopened(false);
    writeMilestone("getting-started-dismissed");
  }, [writeMilestone]);
  const reopenGettingStarted = useCallback(() => {
    setReopened(true);
  }, []);
  const userCreatedSession = useCallback(() => {
    afterChecklistBaseline("task-create");
  }, [afterChecklistBaseline]);
  const userTypedPrintableKey = useCallback(() => {
    if (
      sessionMilestonesRef.current["task_type_done"] === true &&
      writer.pending()["task_type_done"] === undefined
    ) {
      return;
    }
    afterChecklistBaseline("task-type");
  }, [afterChecklistBaseline, writer]);
  const helpActivated = useCallback(() => {
    afterChecklistBaseline("task-help");
  }, [afterChecklistBaseline]);
  const metricsInteracted = useCallback(() => {
    afterChecklistBaseline("task-metrics");
  }, [afterChecklistBaseline]);

  return {
    loaded,
    surface,
    prefs,
    checklistBaselineAt,
    gettingStartedReopened: reopened,
    wizardCompleted,
    wizardDismissed,
    gettingStartedDismissed,
    reopenGettingStarted,
    gettingStartedVisibilityChanged,
    userCreatedSession,
    userTypedPrintableKey,
    helpActivated,
    metricsInteracted,
  };
}
