import "./factoryBoardView.css";
import {type ReactElement, useMemo, useSyncExternalStore} from "react";
import {type RunChip, createChipSelector} from "./runChipModel";
import {type BoardStore, sharedBoardStore} from "./boardStore";

export function useRunChip(
  sessionIds: readonly string[],
  store: BoardStore = sharedBoardStore(),
): RunChip | null {
  const key = sessionIds.join("\n");
  const getSnapshot = useMemo(
    () => createChipSelector(store, key === "" ? [] : key.split("\n")),
    [store, key],
  );
  return useSyncExternalStore(store.subscribe, getSnapshot, getSnapshot);
}

export function usePaneRunChip(sessionId: string | undefined, store?: BoardStore): RunChip | null {
  return useRunChip(sessionId === undefined || sessionId === "" ? [] : [sessionId], store);
}

export function RunChipView({chip}: {readonly chip: RunChip}): ReactElement {
  return (
    <span
      className="fb-chip"
      role="img"
      aria-label={chip.label}
      title={chip.label}
      data-testid="pane-run-chip"
      data-tone={chip.verdictTone}
    >
      {chip.steps.length === 0 ? (
        <span className="fb-chip-phase">{chip.phaseText}</span>
      ) : (
        <span className="fb-stepper fb-chip-stepper" aria-hidden="true">
          {chip.steps.map((step) => (
            <span key={step.id} className="fb-step" data-step={step.state}>
              {step.id}
            </span>
          ))}
        </span>
      )}
      <span className="fb-chip-gate" aria-hidden="true">
        {chip.verdictGlyph}
      </span>
      <span className="fb-chip-fix" aria-hidden="true">
        {chip.fixNowText}
      </span>
    </span>
  );
}

export function RunChipSlot({chip}: {readonly chip: RunChip | null | undefined}): ReactElement | null {
  return chip ? <RunChipView chip={chip} /> : null;
}

const NO_SESSIONS: readonly string[] = [];

export function WindowRunLine({
  sessionIds = NO_SESSIONS,
  store,
}: {
  readonly sessionIds?: readonly string[] | undefined;
  readonly store?: BoardStore;
}): ReactElement | null {
  const chip = useRunChip(sessionIds, store);
  if (chip === null) return null;
  return (
    <div className="fb-tabline" title={chip.label} data-testid="window-run-line" data-tone={chip.verdictTone}>
      {chip.line}
    </div>
  );
}
