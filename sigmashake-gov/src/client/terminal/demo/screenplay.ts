import { PRESET_TMUX } from "../keymap/presets";
import { actionShortcut, getLeaderChord, prettyChord } from "../prefixHud";

export type DemoPaneId = "main" | "right-top" | "right-bottom";

export const DEMO_PANE_IDS: readonly DemoPaneId[] = [
  "main",
  "right-top",
  "right-bottom",
];

export type DemoLayoutId = "single" | "split2" | "triple" | "zoomed-main";

export function paneIdsForLayout(layout: DemoLayoutId): readonly DemoPaneId[] {
  switch (layout) {
    case "single":
      return ["main"];
    case "split2":
      return ["main", "right-top"];
    case "triple":
      return ["main", "right-top", "right-bottom"];
    case "zoomed-main":
      return ["main"];
    default:
      return ["main"];
  }
}

export interface DemoCallout {
  text: string;
}

export interface DemoStep {
  pane: DemoPaneId;
  text: string;
  delayMs: number;
  callout?: DemoCallout;
  layout?: DemoLayoutId;
  resetPanes?: readonly DemoPaneId[];
}

const LEADER = getLeaderChord(PRESET_TMUX);
const LEADER_LABEL = LEADER !== null ? prettyChord(LEADER) : "Ctrl+b";

function chip(action: string): string {
  return actionShortcut(PRESET_TMUX, action) ?? LEADER_LABEL;
}

const SPLIT_H_CHIP = chip("split-h");
const SPLIT_V_CHIP = chip("split-v");
const ZOOM_CHIP = chip("zoom-pane");
const GRID_CHIP = chip("grid");

const GREEN = "\x1b[32m";
const CYAN = "\x1b[36m";
const RED = "\x1b[31m";
const DIM = "\x1b[2m";
const RESET = "\x1b[0m";

function prompt(cmd: string): string {
  return `${GREEN}$${RESET} ${cmd}\r\n`;
}

export const SCREENPLAY: readonly DemoStep[] = [
  {
    pane: "main",
    layout: "single",
    resetPanes: ["main"],
    text: prompt("ssg status"),
    delayMs: 2200,
  },
  {
    pane: "main",
    text: `${DIM}● ssg daemon — running (mode: ask · 118 rules active)${RESET}\r\n`,
    delayMs: 2800,
  },
  {
    pane: "main",
    text: prompt("git status"),
    delayMs: 2200,
  },
  {
    pane: "main",
    text: "On branch main\r\nnothing to commit, working tree clean\r\n",
    delayMs: 2900,
  },

  {
    pane: "main",
    text: "",
    callout: { text: LEADER_LABEL },
    delayMs: 900,
  },
  {
    pane: "main",
    text: "",
    callout: { text: SPLIT_H_CHIP },
    layout: "split2",
    delayMs: 1800,
  },
  {
    pane: "right-top",
    text: prompt(""),
    delayMs: 1800,
  },

  {
    pane: "main",
    text: "",
    callout: { text: LEADER_LABEL },
    delayMs: 900,
  },
  {
    pane: "main",
    text: "",
    callout: { text: SPLIT_V_CHIP },
    layout: "triple",
    delayMs: 1800,
  },
  {
    pane: "right-bottom",
    text: prompt(""),
    delayMs: 1800,
  },

  {
    pane: "right-bottom",
    text:
      prompt("claude") +
      `${CYAN}●${RESET} Claude Code — governed session\r\n` +
      `${DIM}  Reading CLAUDE.md… 118 rules loaded${RESET}\r\n`,
    delayMs: 3800,
  },

  {
    pane: "main",
    text: prompt("nvidia-smi -pl 400"),
    delayMs: 1600,
  },
  {
    pane: "main",
    text:
      `${RED}[ssg] ✗ DENY  power_gpu_pl_raise${RESET}\r\n` +
      `${RED}BLOCKED: the operator owns the GPU power limit; an agent cannot raise it. See docs/ops/power/README.md.${RESET}\r\n`,
    delayMs: 4200,
  },

  {
    pane: "main",
    text: "",
    callout: { text: LEADER_LABEL },
    delayMs: 900,
  },
  {
    pane: "main",
    text: "",
    callout: { text: ZOOM_CHIP },
    layout: "zoomed-main",
    delayMs: 1800,
  },
  {
    pane: "main",
    text: "",
    delayMs: 1200,
  },

  {
    pane: "main",
    text: "",
    callout: { text: LEADER_LABEL },
    delayMs: 900,
  },
  {
    pane: "main",
    text: "",
    callout: { text: GRID_CHIP },
    layout: "triple",
    delayMs: 1800,
  },
  {
    pane: "main",
    text: "",
    delayMs: 3000,
  },
];

export interface ScreenplayCursor {
  index: number;
}

export function initialCursor(): ScreenplayCursor {
  return { index: 0 };
}

export function resetCursor(): ScreenplayCursor {
  return { index: 0 };
}

export function currentStep(
  steps: readonly DemoStep[],
  cursor: ScreenplayCursor,
): DemoStep | null {
  return steps[cursor.index] ?? null;
}

export function advanceCursor(
  steps: readonly DemoStep[],
  cursor: ScreenplayCursor,
): ScreenplayCursor {
  if (steps.length === 0) return { index: 0 };
  const next = cursor.index + 1;
  return { index: next >= steps.length ? 0 : next };
}

export const MIN_STEP_DELAY_MS = 16;

export const MAX_STEP_DELAY_MS = 30_000;

export const MAX_STEP_WRITE_CHARS = 4096;

export function stepDelayMs(step: DemoStep | null): number {
  const raw = step?.delayMs;
  if (typeof raw !== "number" || !Number.isFinite(raw)) return MIN_STEP_DELAY_MS;
  return Math.min(MAX_STEP_DELAY_MS, Math.max(MIN_STEP_DELAY_MS, raw));
}

export function boundedStepText(text: string | undefined): string {
  if (typeof text !== "string" || text === "") return "";
  return text.length <= MAX_STEP_WRITE_CHARS
    ? text
    : text.slice(0, MAX_STEP_WRITE_CHARS);
}

export function activeLayout(
  steps: readonly DemoStep[],
  index: number,
): DemoLayoutId {
  const clamped = Math.min(Math.max(index, 0), steps.length - 1);
  for (let i = clamped; i >= 0; i--) {
    const layout = steps[i]?.layout;
    if (layout) return layout;
  }
  return "single";
}
