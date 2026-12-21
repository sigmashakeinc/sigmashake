import {type ReactElement, useState} from "react";
import {RunHeader} from "../../components/run/RunHeader";
import {StepRow} from "../../components/run/StepRow";
import {type JobStatus, countStatuses, jobStatusOfStep} from "../../components/run/run-status";
import {TONE_GLYPH, type RunView} from "./boardModel";

export function runHeaderOf(run: RunView): {readonly status: JobStatus; readonly label?: string} {
  switch (run.tone) {
    case "red":
      return run.state === "stale" ? {status: "failure", label: "Stale"} : {status: "failure"};
    case "amber":
      return run.state === "stale" ? {status: "waiting", label: "Stale"} : {status: "waiting"};
    case "green":
      return {status: "in_progress"};
    case "gray":
      return run.state === "done" ? {status: "neutral", label: "Done"} : {status: "in_progress"};
  }
}

export function RunStepper({run}: {readonly run: RunView}): ReactElement {
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set());
  const toggle = (id: string): void => {
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  const header = runHeaderOf(run);
  return (
    <div className="fb-run" data-tone={run.tone} data-run-id={run.runId}>
      {run.steps.length === 0 ? (
        <span className="fb-run-line" title={run.summary}>
          <span className="fb-glyph" aria-hidden="true">
            {TONE_GLYPH[run.tone]}
          </span>{" "}
          {run.summary}
        </span>
      ) : (
        <>
          <RunHeader
            title={run.runId}
            trigger={run.summary}
            status={header.status}
            {...(header.label === undefined ? {} : {statusLabel: header.label})}
            counts={countStatuses(run.steps.map(jobStatusOfStep))}
            headingLevel="none"
          />
          <div className="fb-steps" role="group" aria-label={`Phases of run ${run.runId}`}>
            {run.steps.map((step) => (
              <div key={step.id} data-step={step.state}>
                <StepRow
                  id={step.id}
                  title={`Phase ${step.id} ${step.title}`}
                  status={jobStatusOfStep(step)}
                  expanded={open.has(step.id)}
                  onToggle={toggle}
                >
                  {step.label}
                </StepRow>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  );
}
