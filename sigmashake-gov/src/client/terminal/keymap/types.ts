import type { LayoutName } from "./layouts";
import type { TerminalBackground } from "../background";

export type KeymapMode = "normal" | "insert" | "copy" | "prefix";

export type MuxAction =
  | "new-window"
  | "close-window"
  | "next-window"
  | "prev-window"
  | "rename-window"
  | "split-h"
  | "split-v"
  | "pane-left"
  | "pane-right"
  | "pane-up"
  | "pane-down"
  | "zoom-pane"
  | "close-pane"
  | "swap-pane"
  | "copy-mode"
  | "copy-selection"
  | "select-all"
  | "cancel"
  | "session-list"
  | "choose-tree"
  | "find-window"
  | "detach"
  | "run-checks"
  | "search"
  | "clear"
  | "command-palette"
  | "resize-left"
  | "resize-right"
  | "resize-up"
  | "resize-down"
  | "last-window"
  | "redraw"
  | "show-help"
  | "grid"
  | "new-claude"
  | "select-window"
  | "next-waiting"
  | "cycle-pane-view";

export type ChordStr = string;

export interface ModmapEntry {
  from: string;
  to: string;
}

export type ConditionType = "mode" | "layout" | "variable";

export interface ModeCondition {
  type: "mode";
  value: KeymapMode;
}

export interface VariableCondition {
  type: "variable";
  name: string;
  value: boolean | string | number;
}

export type KeyCondition = ModeCondition | VariableCondition;

export interface LayerManipulator {
  from: ChordStr;
  to: ChordStr | MuxAction;
  conditions?: KeyCondition[];
  set?: Record<string, boolean | string | number>;
}

export interface LayerRule {
  description?: string;
  manipulators: LayerManipulator[];
}

export interface KeyBinding {
  sequence: ChordStr[];
  action: MuxAction | ChordStr;
  noremap?: boolean;
  count?: boolean;
  index?: number;
  description?: string;
}

export interface ModeKeymap {
  mode: KeymapMode;
  leader?: ChordStr;
  prefix?: ChordStr;
  bindings: KeyBinding[];
}

export type PresetName = "tmux" | "ghostty" | "colemak-tmux" | "custom";

export interface TerminalConfig {
  layout: LayoutName;
  theme: "ghostty" | "dark" | "light" | "high-contrast" | "system";
  fontFamily: string;
  fontSize: number;
  preset: PresetName;
  keymaps: ModeKeymap[];
  modmap: ModmapEntry[];
  rules: LayerRule[];
  defaultAgent?: string;
  defaultCwd?: string;
  keymapMigrations?: string[];
  agentPaths?: Record<string, string>;
  homeRowLayer?: boolean;
  opacity?: number;
  background?: TerminalBackground;
  shell?: string;
  showPrefixHelp?: boolean;
  glass?: boolean;
  autoGengPreview?: boolean;
  windowListPosition?: WindowListPosition;
}

export type WindowListPosition = "left" | "right" | "top" | "bottom";
