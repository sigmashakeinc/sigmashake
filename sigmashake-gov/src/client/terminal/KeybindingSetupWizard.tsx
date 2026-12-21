import React, {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import { csrfHeaders } from "../lib/csrf";
import type { TerminalConfig } from "./keymap/types";
import { chordFromEvent } from "./keymap/capture";
import { returnFocus } from "./settings/overlayKeys";
import "./settings/settings.css";
import {
  DEFAULT_AGENT_ID,
  renderConfirmClose,
  renderDone,
  renderReset,
  renderStep,
  stepPhase,
  type AgentStepState,
  type Phase,
  type WizardCtx,
} from "./KeybindingWizardViews";
import {
  buildWizardSteps,
  validateStepChord,
  chordMatchesStep,
  applyStep,
  type WizardStep,
  type AgentInfo,
  type AgentResolveResult,
} from "./wizardSteps";

interface KeybindingSetupWizardProps {
  config: TerminalConfig;
  onApply: (cfg: TerminalConfig) => void;
  onClose: () => void;
  onCompleted?: () => void;
  onDismissed?: () => void;
}

export interface WizardExitCallbacks {
  onClose: () => void;
  onCompleted?: (() => void) | undefined;
  onDismissed?: (() => void) | undefined;
}

export function createWizardExitHandlers(
  getCallbacks: () => WizardExitCallbacks,
) {
  let exited = false;
  return {
    complete() {
      if (exited) return;
      exited = true;
      const callbacks = getCallbacks();
      try {
        callbacks.onCompleted?.();
      } finally {
        callbacks.onClose();
      }
    },
    dismiss() {
      if (exited) return;
      exited = true;
      const callbacks = getCallbacks();
      try {
        callbacks.onDismissed?.();
      } finally {
        callbacks.onClose();
      }
    },
  };
}

const MODIFIER_KEYS = ["Control", "Alt", "Shift", "Meta"];

type ExitHandlers = ReturnType<typeof createWizardExitHandlers>;

function loadAgentList(
  setAgentList: (list: AgentInfo[]) => void,
  setAgentListLoading: (loading: boolean) => void,
): () => void {
  let cancelled = false;
  setAgentListLoading(true);
  fetch("/api/terminal/agents", { headers: { ...csrfHeaders() } })
    .then((r) => r.ok ? r.json() as Promise<{ agents: AgentInfo[] }> : Promise.resolve({ agents: [] }))
    .then((data) => {
      if (!cancelled) {
        setAgentList(data.agents ?? []);
        setAgentListLoading(false);
      }
    })
    .catch(() => { if (!cancelled) setAgentListLoading(false); });
  return () => { cancelled = true; };
}

function useAgentStepState(
  working: TerminalConfig,
  steps: WizardStep[],
  phase: Phase,
): AgentStepState {
  const [agentList, setAgentList] = useState<AgentInfo[]>([]);
  const [agentListLoading, setAgentListLoading] = useState(false);
  const [selectedAgentId, setSelectedAgentId] = useState<string>(
    () => working.defaultAgent && working.defaultAgent !== "none"
      ? working.defaultAgent
      : DEFAULT_AGENT_ID,
  );
  const [customPath, setCustomPath] = useState<string>(
    () => working.agentPaths?.[selectedAgentId] ?? "",
  );
  const [resolveResult, setResolveResult] = useState<AgentResolveResult | null>(null);
  const [resolveLoading, setResolveLoading] = useState(false);
  const [resolveError, setResolveError] = useState<string | null>(null);

  useEffect(() => {
    const agentStepIdx = steps.findIndex((s) => s.kind === "agent");
    const isAgentStep = phase.kind === "step" && phase.stepIdx === agentStepIdx;
    if (!isAgentStep || agentList.length > 0 || agentListLoading) return;
    return loadAgentList(setAgentList, setAgentListLoading);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [phase]);

  return {
    agentList,
    agentListLoading,
    selectedAgentId,
    setSelectedAgentId,
    customPath,
    setCustomPath,
    resolveResult,
    setResolveResult,
    resolveLoading,
    setResolveLoading,
    resolveError,
    setResolveError,
  };
}

function useWizardFocus(): RefObject<HTMLDivElement | null> {
  const backdropRef = useRef<HTMLDivElement | null>(null);
  const restoreFocusRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    restoreFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    backdropRef.current?.focus();
    return () => {
      returnFocus(
        restoreFocusRef.current,
        document.querySelector<HTMLElement>(".ghostmux-page"),
      );
    };
  }, []);
  return backdropRef;
}

function dismissOrConfirm(
  phase: Phase,
  exitHandlers: ExitHandlers,
  setConfirmClose: (confirm: boolean) => void,
): void {
  if (phase.kind === "reset") {
    exitHandlers.dismiss();
    return;
  }
  setConfirmClose(true);
}

function captureKeyDown(
  e: React.KeyboardEvent,
  step: WizardStep,
  stepIdx: number,
  working: TerminalConfig,
  setWorking: (cfg: TerminalConfig) => void,
  setPhase: (phase: Phase) => void,
): void {
  e.preventDefault();
  e.stopPropagation();

  if (MODIFIER_KEYS.includes(e.key)) return;

  const chord = chordFromEvent(e.nativeEvent, working.layout);
  const validation = validateStepChord(step, chord);

  if (!validation.ok) {
    setPhase(stepPhase(stepIdx, true, validation.error ?? "Invalid key combination.", { state: "idle" }));
    return;
  }

  setWorking(applyStep(working, step, chord));
  setPhase(stepPhase(stepIdx, false, null, { state: "waiting" }));
}

function practiceKeyDown(
  e: React.KeyboardEvent,
  step: WizardStep,
  stepIdx: number,
  working: TerminalConfig,
  setPhase: (phase: Phase) => void,
): void {
  e.preventDefault();
  e.stopPropagation();
  if (MODIFIER_KEYS.includes(e.key)) return;

  const chord = chordFromEvent(e.nativeEvent, working.layout);
  const matches = chordMatchesStep(step, working, chord);
  setPhase(stepPhase(stepIdx, false, null, matches ? { state: "ok" } : { state: "retry" }));
}

function phaseView(ctx: WizardCtx, phase: Phase, confirmClose: boolean): ReactNode {
  if (confirmClose) return renderConfirmClose(ctx);
  if (phase.kind === "reset") return renderReset(ctx);
  if (phase.kind === "step") return renderStep(ctx, phase);
  return renderDone(ctx);
}

export function KeybindingSetupWizard({
  config,
  onApply,
  onClose,
  onCompleted,
  onDismissed,
}: KeybindingSetupWizardProps) {
  const [working, setWorking] = useState<TerminalConfig>(() => ({ ...config }));
  const [phase, setPhase] = useState<Phase>({ kind: "reset" });
  const callbacksRef = useRef<WizardExitCallbacks>({
    onClose,
    onCompleted,
    onDismissed,
  });
  callbacksRef.current = {onClose, onCompleted, onDismissed};
  const exitHandlersRef = useRef<ExitHandlers | null>(null);
  if (exitHandlersRef.current === null) {
    exitHandlersRef.current = createWizardExitHandlers(
      () => callbacksRef.current,
    );
  }
  const exitHandlers = exitHandlersRef.current;
  const steps = buildWizardSteps(working);

  const agent = useAgentStepState(working, steps, phase);

  const backdropRef = useWizardFocus();

  const [confirmClose, setConfirmClose] = useState(false);

  const handleBackdropClick = useCallback(
    (e: React.MouseEvent) => {
      if (e.target !== e.currentTarget) return;
      dismissOrConfirm(phase, exitHandlers, setConfirmClose);
    },
    [phase, exitHandlers],
  );

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        dismissOrConfirm(phase, exitHandlers, setConfirmClose);
      }
    },
    [phase, exitHandlers],
  );

  const handleCaptureKeyDown = useCallback(
    (e: React.KeyboardEvent, step: WizardStep, stepIdx: number) =>
      captureKeyDown(e, step, stepIdx, working, setWorking, setPhase),
    [working],
  );

  const handlePracticeKeyDown = useCallback(
    (e: React.KeyboardEvent, step: WizardStep, stepIdx: number) =>
      practiceKeyDown(e, step, stepIdx, working, setPhase),
    [working],
  );

  const goToStep = useCallback((idx: number) => {
    setPhase(stepPhase(idx, false, null, { state: "idle" }));
  }, []);

  const goNext = useCallback(
    (currentIdx: number) => {
      if (currentIdx + 1 < steps.length) {
        goToStep(currentIdx + 1);
      } else {
        setPhase({ kind: "done" });
      }
    },
    [steps.length, goToStep],
  );

  const goBack = useCallback(
    (currentIdx: number) => {
      if (currentIdx === 0) {
        setPhase({ kind: "reset" });
      } else {
        goToStep(currentIdx - 1);
      }
    },
    [goToStep],
  );

  const handleSave = useCallback(() => {
    onApply(working);
    exitHandlers.complete();
  }, [working, onApply, exitHandlers]);

  const ctx: WizardCtx = {
    working,
    setWorking,
    steps,
    setPhase,
    goToStep,
    goNext,
    goBack,
    exitHandlers,
    handleSave,
    handleCaptureKeyDown,
    handlePracticeKeyDown,
    setConfirmClose,
    agent,
  };

  return (
    <div
      className="ss-backdrop"
      onClick={handleBackdropClick}
      onKeyDown={handleKeyDown}
      tabIndex={-1}
      ref={backdropRef}
      role="dialog"
      aria-modal="true"
      aria-label="Keybinding setup wizard"
    >
      <div className="ss-modal ss-modal--md" onClick={(e) => e.stopPropagation()}>
        {phaseView(ctx, phase, confirmClose)}
      </div>
    </div>
  );
}
