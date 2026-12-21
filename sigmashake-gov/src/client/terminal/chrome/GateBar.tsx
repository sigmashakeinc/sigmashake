import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactElement,
} from "react";
import { StepRow } from "../../components/run/StepRow";
import { jobStatusOfGate, opensByDefault } from "../../components/run/run-status";
import { gateLabel, gateRow, type GateBarLabel, type GateJob, type GateRow } from "./gateModel";
import "./gate.css";

const NO_JOBS: readonly GateJob[] = [];
const CLOCK_TICK_MS = 1_000;

function useClock(live: boolean, fixed: number | undefined): number {
  const [now, setNow] = useState(() => fixed ?? Date.now());
  useEffect(() => {
    if (!live || fixed !== undefined) return undefined;
    setNow(Date.now());
    const handle = setInterval(() => setNow(Date.now()), CLOCK_TICK_MS);
    return () => clearInterval(handle);
  }, [live, fixed]);
  return fixed ?? now;
}

function BarBody({ job, label }: { job: GateJob; label: GateBarLabel }): ReactElement {
  return (
    <span
      className="term-gate"
      role="progressbar"
      aria-label={label.aria}
      aria-valuemin={0}
      aria-valuemax={100}
      {...(label.percent === null ? {} : { "aria-valuenow": label.percent })}
      aria-valuetext={label.aria}
      title={label.aria}
      data-gate={job.gate}
      data-state={job.state}
      data-mode={label.mode}
    >
      <span className="term-gate-text" aria-hidden="true">
        {label.text}
      </span>
      <span className="term-gate-track" aria-hidden="true">
        <span
          className="term-gate-fill"
          {...(label.percent === null ? {} : { style: { width: `${label.percent}%` } })}
        />
      </span>
    </span>
  );
}

const STATE_WORDS: ReadonlySet<string> = new Set(["queued", "running", "passed", "failed"]);

function rowTitle(row: GateRow): string {
  const parts = [row.venues.map((v) => v.text).join(" + "), row.lane];
  if (!STATE_WORDS.has(row.stateText)) parts.push(row.stateText);
  if (row.queueText !== null) parts.push(row.queueText);
  return parts.filter((p) => p !== "").join(" · ");
}

function rowDuration(job: GateJob, now: number): number | undefined {
  if (job.startedMs <= 0) return undefined;
  const ended = job.state !== "queued" && job.state !== "running";
  return Math.max(0, (ended ? job.sinceMs : now) - job.startedMs);
}

function GateJobRow({
  job,
  now,
  expanded,
  onToggle,
}: {
  job: GateJob;
  now: number;
  expanded: boolean;
  onToggle: (id: string) => void;
}): ReactElement {
  const row = gateRow(job, now);
  const durationMs = rowDuration(job, now);
  return (
    <li className="term-gate-row" data-state={job.state} title={row.summary}>
      <StepRow
        id={rowKey(job)}
        title={rowTitle(row)}
        status={jobStatusOfGate(job.state)}
        {...(durationMs === undefined ? {} : { durationMs })}
        expanded={expanded}
        onToggle={onToggle}
      >
        {row.url !== null && (
          <a
            className="term-gate-link"
            href={row.url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Open the cloud session of test job ${job.job === "" ? job.term : job.job}`}
          >
            cloud session
          </a>
        )}
      </StepRow>
    </li>
  );
}

function rowKey(job: GateJob): string {
  return `${job.term}\u0000${job.job}`;
}

function GateJobList({
  id,
  jobs,
  now,
}: {
  id: string;
  jobs: readonly GateJob[];
  now: number;
}): ReactElement {
  const [flipped, setFlipped] = useState<ReadonlySet<string>>(() => new Set());
  const onToggle = (key: string): void =>
    setFlipped((prev) => {
      const next = new Set(prev);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  return (
    <ul className="term-gate-list" id={id} aria-label="Test gate jobs of this window">
      {jobs.map((j) => (
        <GateJobRow
          key={rowKey(j)}
          job={j}
          now={now}
          expanded={opensByDefault(jobStatusOfGate(j.state)) !== flipped.has(rowKey(j))}
          onToggle={onToggle}
        />
      ))}
    </ul>
  );
}

function toggleAction(label: GateBarLabel, jobCount: number, open: boolean): string {
  const count = jobCount === 1 ? "1 test job" : `${jobCount} test jobs`;
  return `${label.aria}. ${count}. ${open ? "Hide" : "Show"} the list.`;
}

function hasLiveJob(jobs: readonly GateJob[]): boolean {
  return jobs.some((j) => j.state === "queued" || j.state === "running");
}

export function GateBar({
  job,
  jobs = NO_JOBS,
  now,
}: {
  job: GateJob | undefined;
  jobs?: readonly GateJob[];
  now?: number;
}): ReactElement | null {
  const [open, setOpen] = useState(false);
  const listId = useId();
  const button = useRef<HTMLButtonElement>(null);
  const shown = job ?? jobs[0];
  const showList = open && jobs.length > 0;
  const clock = useClock(showList && hasLiveJob(jobs), now);
  if (shown === undefined) return null;
  const label = gateLabel(shown);
  if (jobs.length === 0) {
    return (
      <div className="term-gate-box">
        <BarBody job={shown} label={label} />
      </div>
    );
  }
  const action = toggleAction(label, jobs.length, open);
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (e.key !== "Escape" || !showList) return;
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    button.current?.focus();
  };
  return (
    <div className="term-gate-box" onKeyDown={onKeyDown}>
      <button
        ref={button}
        type="button"
        className="term-gate-toggle"
        aria-expanded={showList}
        {...(showList ? { "aria-controls": listId } : {})}
        aria-label={action}
        title={action}
        onClick={() => setOpen((v) => !v)}
      >
        <BarBody job={shown} label={label} />
      </button>
      {showList && <GateJobList id={listId} jobs={jobs} now={clock} />}
    </div>
  );
}
