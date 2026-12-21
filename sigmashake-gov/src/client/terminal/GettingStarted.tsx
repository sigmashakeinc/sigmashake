import { useEffect, useRef, type KeyboardEvent, type RefObject } from "react";
import { TERMINAL_TOUR_TIPS } from "./terminalTour";
import "./settings/settings.css";

export interface GettingStartedTasks {
  create: boolean;
  type: boolean;
  help: boolean;
  metrics: boolean;
}

export type GettingStartedPlacement = "sidebar" | "inline";

export interface GettingStartedProps {
  tasks: GettingStartedTasks;
  showMetricsTask: boolean;
  keybindingsDone: boolean;
  placement?: GettingStartedPlacement;
  focusOnMount?: boolean;
  onOpenKeybindings: () => void;
  onDismiss: () => void;
  onVisibilityChange: (visible: boolean) => void;
}

const BASE_TASKS: Array<{
  key: keyof GettingStartedTasks;
  label: string;
}> = [
  {key: "create", label: "Create a session"},
  {key: "type", label: "Type in the terminal"},
  {key: "help", label: "Open Help"},
];
const METRICS_TASK = {key: "metrics", label: "Check your metrics"} as const;

export function containerHadFocus<T>(
  container: {contains(node: T): boolean} | null,
  active: T,
): boolean {
  return container !== null && container.contains(active);
}

export function dismissOnEscape(
  event: {key: string; preventDefault(): void; stopPropagation(): void},
  onDismiss: () => void,
): void {
  if (event.key !== "Escape") return;
  event.preventDefault();
  event.stopPropagation();
  onDismiss();
}

function useCardFocus(focusOnMount: boolean): RefObject<HTMLElement | null> {
  const containerRef = useRef<HTMLElement | null>(null);
  const focusOnMountRef = useRef(focusOnMount);
  useEffect(() => {
    if (focusOnMountRef.current) containerRef.current?.focus();
    return () => {
      if (containerHadFocus(containerRef.current, document.activeElement)) {
        document.querySelector<HTMLElement>(".ghostmux-page")?.focus();
      }
    };
  }, []);
  return containerRef;
}

function taskItemNode(task: { key: string; label: string }, done: boolean | undefined) {
  return (
    <li key={task.key} className="term-gs-item" data-done={done ? "" : undefined}>
      <span role="img" aria-label={done ? "complete" : "not complete"}>
        {done ? "✓" : "○"}
      </span>
      <span className="term-gs-label">{task.label}</span>
    </li>
  );
}

function keybindingsItemNode(keybindingsDone: boolean, onOpenKeybindings: () => void) {
  return (
    <li className="term-gs-item" data-done={keybindingsDone ? "" : undefined}>
      <span role="img" aria-label={keybindingsDone ? "complete" : "optional"}>
        {keybindingsDone ? "✓" : "○"}
      </span>
      <span className="term-gs-label">Set up your keybindings</span>
      <button
        type="button"
        className="ss-btn ss-btn--sm ss-btn--secondary"
        onClick={onOpenKeybindings}
      >
        {keybindingsDone ? "Review" : "Start"}
      </button>
    </li>
  );
}

export function GettingStarted({
  tasks,
  showMetricsTask,
  keybindingsDone,
  placement = "sidebar",
  focusOnMount = false,
  onOpenKeybindings,
  onDismiss,
  onVisibilityChange,
}: GettingStartedProps) {
  useEffect(() => {
    onVisibilityChange(true);
    return () => onVisibilityChange(false);
  }, [onVisibilityChange]);

  const containerRef = useCardFocus(focusOnMount);

  const visibleTasks = showMetricsTask
    ? [...BASE_TASKS, METRICS_TASK]
    : BASE_TASKS;
  const completed = visibleTasks.filter((task) => tasks[task.key]).length;
  const handleKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    dismissOnEscape(event, onDismiss);
  };

  return (
    <section
      ref={containerRef}
      aria-label="Getting started"
      className="term-gs"
      data-placement={placement}
      onKeyDown={handleKeyDown}
      tabIndex={-1}
    >
      <div className="term-gs-head">
        <h2 className="term-gs-title">Getting started</h2>
        <button
          type="button"
          className="ss-iconbtn"
          onClick={onDismiss}
          aria-label="Dismiss Getting started"
          title="Dismiss"
        >
          <svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
      </div>

      <div className="term-gs-body">
        <p className="term-gs-progress" role="status">
          {completed}/{visibleTasks.length} complete
        </p>

        <ul className="term-gs-list">
          {visibleTasks.map((task) => taskItemNode(task, tasks[task.key]))}
          {keybindingsItemNode(keybindingsDone, onOpenKeybindings)}
        </ul>

        <details className="term-gs-tips">
          <summary>Quick tour</summary>
          {TERMINAL_TOUR_TIPS.map((tip) => (
            <p key={tip.id} className="term-gs-tip">
              <strong>{tip.title}</strong>
              {tip.body}
            </p>
          ))}
        </details>

        <div className="term-gs-foot">
          <p className="term-set-hint">Open it again from Settings, Advanced.</p>
          <button type="button" className="ss-btn ss-btn--sm ss-btn--ghost" onClick={onDismiss}>
            Dismiss
          </button>
        </div>
      </div>
    </section>
  );
}
