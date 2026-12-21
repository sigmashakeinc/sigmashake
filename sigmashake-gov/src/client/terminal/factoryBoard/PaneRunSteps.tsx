import "./paneRunSteps.css";
import { type ReactElement, useId, useState } from "react";
import { type PhaseDef, type RunEntry, gateText } from "./boardModel";
import { RunHeader } from "../../components/run/RunHeader";
import { StatusGlyph } from "../../components/run/StatusGlyph";
import { StepRow } from "../../components/run/StepRow";
import { type JobStatus, countStatuses, jobStatusOfRun } from "../../components/run/run-status";
import { RunChipView } from "./RunChip";
import { runChip } from "./runChipModel";

export interface PaneRunStepsProps {
  readonly run: RunEntry;
  readonly compact?: boolean;
  readonly phases?: readonly PhaseDef[];
}

export interface PaneStep {
  readonly id: string;
  readonly title: string;
  readonly status: JobStatus;
  readonly current: boolean;
}

const NO_PHASES: readonly PhaseDef[] = [];

export function paneRunPhaseIds(run: RunEntry): string[] {
  const ids: string[] = [];
  for (const id of run.phasesSeen) {
    if (id !== "" && !ids.includes(id)) ids.push(id);
  }
  if (run.phase !== "" && !ids.includes(run.phase)) ids.push(run.phase);
  return ids;
}

function titleOf(id: string, run: RunEntry, phases: readonly PhaseDef[]): string {
  const fromRun = id === run.phase ? run.phaseTitle : "";
  return fromRun || phases.find((phase) => phase.id === id)?.title || id;
}

export function paneRunSteps(run: RunEntry, phases: readonly PhaseDef[] = NO_PHASES): PaneStep[] {
  const runStatus = jobStatusOfRun(run);
  return paneRunPhaseIds(run).map((id) => {
    const current = id === run.phase;
    return {
      id,
      title: titleOf(id, run, phases),
      status: current ? runStatus : "success",
      current,
    };
  });
}

export function gateStatusOf(verdict: string): JobStatus {
  switch (verdict) {
    case "pass":
      return "success";
    case "fail":
      return "failure";
    case "blocked":
      return "waiting";
    case "running":
      return "in_progress";
    default:
      return "queued";
  }
}

export function runHeaderLabelOf(state: RunEntry["state"]): string | undefined {
  if (state === "stale") return "Stale";
  if (state === "done") return "Done";
  return undefined;
}

export function followRunPhase(
  open: ReadonlySet<string>,
  from: string,
  to: string,
  touched: ReadonlySet<string>,
): ReadonlySet<string> {
  const next = new Set(open);
  if (from !== "" && !touched.has(from)) next.delete(from);
  if (to !== "") next.add(to);
  return next;
}

function PaneRunStepList({
  run,
  steps,
  open,
  onToggle,
}: {
  readonly run: RunEntry;
  readonly steps: readonly PaneStep[];
  readonly open: ReadonlySet<string>;
  readonly onToggle: (id: string) => void;
}): ReactElement {
  const hasGate = run.gate !== "" || run.verdict !== "";
  const gateLine = `gate ${gateText(run) || "none"}`;
  return (
    <div className="prs-steps" role="group" aria-label="Phases">
      {steps.map((step) => (
        <StepRow
          key={step.id}
          id={step.id}
          title={`${step.id} ${step.title}`}
          status={step.status}
          expanded={open.has(step.id)}
          onToggle={onToggle}
        >
          {step.current && hasGate ? (
            <>
              <StatusGlyph status={gateStatusOf(run.verdict)} showLabel />
              <span>{gateLine}</span>
            </>
          ) : null}
        </StepRow>
      ))}
    </div>
  );
}

function PaneRunPanel({
  run,
  steps,
  open,
  onToggle,
}: {
  readonly run: RunEntry;
  readonly steps: readonly PaneStep[];
  readonly open: ReadonlySet<string>;
  readonly onToggle: (id: string) => void;
}): ReactElement {
  const statusLabel = runHeaderLabelOf(run.state);
  return (
    <>
      <RunHeader
        title={run.goal || run.runId}
        trigger={run.runId}
        status={jobStatusOfRun(run)}
        {...(statusLabel === undefined ? {} : { statusLabel })}
        counts={countStatuses(steps.map((step) => step.status))}
        headingLevel="none"
      />
      <PaneRunStepList run={run} steps={steps} open={open} onToggle={onToggle} />
    </>
  );
}

export function PaneRunSteps({
  run,
  compact = false,
  phases = NO_PHASES,
}: PaneRunStepsProps): ReactElement {
  const [expanded, setExpanded] = useState(!compact);
  const [open, setOpen] = useState<ReadonlySet<string>>(
    () => new Set(run.phase === "" ? [] : [run.phase]),
  );
  const [touched, setTouched] = useState<ReadonlySet<string>>(() => new Set());
  const [followed, setFollowed] = useState(run.phase);
  if (followed !== run.phase) {
    setFollowed(run.phase);
    setOpen((prev) => followRunPhase(prev, followed, run.phase, touched));
  }
  const panelId = `${useId()}-run-panel`;
  const toggleStep = (id: string): void => {
    setTouched((prev) => new Set(prev).add(id));
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  const chip = runChip(run, phases);
  const steps = paneRunSteps(run, phases);
  return (
    <div className="prs" data-compact={compact ? "true" : "false"} data-expanded={expanded ? "true" : "false"}>
      <button
        type="button"
        className="prs-toggle"
        aria-expanded={expanded}
        aria-controls={panelId}
        aria-label={`Run steps for ${run.runId}`}
        title={chip.label}
        onClick={() => setExpanded((value) => !value)}
      >
        <span className="prs-caret" aria-hidden="true">
          {expanded ? "▾" : "▸"}
        </span>
        {expanded ? <span className="prs-toggle-text">Hide steps</span> : <RunChipView chip={chip} />}
      </button>
      <div id={panelId} className="prs-panel" hidden={!expanded}>
        {expanded ? <PaneRunPanel run={run} steps={steps} open={open} onToggle={toggleStep} /> : null}
      </div>
    </div>
  );
}
