import type { MuxAction } from "./keymap/types";

export function windowNeedsAttention(leafAttentionFlags: boolean[]): boolean {
  return leafAttentionFlags.some((flag) => flag);
}

export interface LeaderQuickPick {
  chord: string;
  label: string;
}

export const LEADER_QUICK_PICKS: LeaderQuickPick[] = [
  { chord: "C-<Space>", label: "Ctrl+Space" },
  { chord: "C-\\",      label: "Ctrl+\\" },
  { chord: "C-a",       label: "Ctrl+a" },
  { chord: "C-b",       label: "Ctrl+b" },
];

export interface LeaderPresetAction {
  action: MuxAction;
  label: string;
}

export const LEADER_PRESET_ACTIONS: LeaderPresetAction[] = [
  { action: "new-window",   label: "New window" },
  { action: "split-h",      label: "Split right" },
  { action: "split-v",      label: "Split below" },
  { action: "next-window",  label: "Next window" },
  { action: "prev-window",  label: "Prev window" },
];
