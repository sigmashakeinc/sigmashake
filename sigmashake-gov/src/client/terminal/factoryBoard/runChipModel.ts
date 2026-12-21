import type {BoardStore} from "./boardStore";
import {
  type BoardSnapshot,
  type PhaseDef,
  type RunEntry,
  type RunStep,
  type Tone,
  TONE_GLYPH,
  UNKNOWN_PHASE_TEXT,
  gateText,
  newestRunBySession,
  phaseTitleOf,
  runView,
  visibleRuns,
} from "./boardModel";

export interface RunChip {
  readonly runId: string;
  readonly steps: readonly RunStep[];
  readonly phaseText: string;
  readonly verdictTone: Tone;
  readonly verdictGlyph: string;
  readonly verdictText: string;
  readonly fixNowOpen: number;
  readonly fixNowText: string;
  readonly label: string;
  readonly line: string;
}

const VERDICT_TONES: Readonly<Record<string, Tone>> = {
  pass: "green",
  fail: "red",
  blocked: "amber",
  running: "amber",
};

function phaseTextOf(run: RunEntry, phases: readonly PhaseDef[]): string {
  if (run.phase === "") return UNKNOWN_PHASE_TEXT;
  return phaseTitleOf(run, phases) || `phase ${run.phase}`;
}

function labelOf(run: RunEntry, phaseText: string, verdictText: string): string {
  const goal = run.goal === "" ? "" : `: ${run.goal}`;
  return `Run ${run.runId}${goal}. ${phaseText}. Gate ${verdictText}. FIX-NOW open ${run.fixNowOpen}.`;
}

export function runChip(run: RunEntry, phases: readonly PhaseDef[]): RunChip {
  const steps = run.phase === "" ? [] : runView(run, phases).steps;
  const phaseText = phaseTextOf(run, phases);
  const verdictTone = VERDICT_TONES[run.verdict] ?? "gray";
  const verdictGlyph = TONE_GLYPH[verdictTone];
  const verdictText = gateText(run) || "none";
  const fixNowText = `FIX-NOW ${run.fixNowOpen}`;
  return {
    runId: run.runId,
    steps,
    phaseText,
    verdictTone,
    verdictGlyph,
    verdictText,
    fixNowOpen: run.fixNowOpen,
    fixNowText,
    label: labelOf(run, phaseText, verdictText),
    line: [run.runId, phaseText, verdictGlyph, fixNowText].join(" · "),
  };
}

export function windowRunChip(
  snapshot: BoardSnapshot,
  sessionIds: readonly string[],
  nowMs: number,
): RunChip | null {
  if (snapshot.progress.kind !== "ok" || sessionIds.length === 0) return null;
  const progress = snapshot.progress.value;
  const newest = newestRunBySession(visibleRuns(progress, nowMs), new Set(sessionIds));
  const run = [...newest.values()].sort((a, b) => b.updatedAt - a.updatedAt)[0];
  return run === undefined ? null : runChip(run, progress.phases);
}

export function sameChip(a: RunChip | null, b: RunChip | null): boolean {
  if (a === b) return true;
  if (a === null || b === null) return false;
  return JSON.stringify(a) === JSON.stringify(b);
}

export function createChipSelector(
  store: Pick<BoardStore, "getSnapshot">,
  sessionIds: readonly string[],
  now: () => number = Date.now,
): () => RunChip | null {
  let seen: BoardSnapshot | null = null;
  let chip: RunChip | null = null;
  return () => {
    const snapshot = store.getSnapshot();
    if (snapshot === seen) return chip;
    seen = snapshot;
    const next = windowRunChip(snapshot, sessionIds, now());
    if (!sameChip(chip, next)) chip = next;
    return chip;
  };
}
