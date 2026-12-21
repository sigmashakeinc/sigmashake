import type { TerminalConfig } from "../keymap/types";

export type SettingsCategoryId =
  | "appearance"
  | "pushRun"
  | "keybindings"
  | "agents"
  | "governance"
  | "inference"
  | "advanced";

export interface SettingsCategory {
  id: SettingsCategoryId;
  label: string;
}

export interface SettingsGroup {
  heading: string;
  categories: readonly SettingsCategory[];
}

export const SETTINGS_GROUPS: readonly SettingsGroup[] = [
  {
    heading: "User settings",
    categories: [
      { id: "appearance", label: "Appearance" },
      { id: "pushRun", label: "Push run" },
      { id: "keybindings", label: "Keybindings" },
      { id: "agents", label: "Agents" },
    ],
  },
  {
    heading: "Terminal",
    categories: [
      { id: "governance", label: "Governance" },
      { id: "inference", label: "Inference" },
      { id: "advanced", label: "Advanced" },
    ],
  },
];

export const DEFAULT_SETTINGS_CATEGORY: SettingsCategoryId = "appearance";

export const SETTINGS_CATEGORY_IDS: readonly SettingsCategoryId[] =
  SETTINGS_GROUPS.flatMap((group) => group.categories.map((c) => c.id));

export function settingsCategoryLabel(id: SettingsCategoryId): string {
  for (const group of SETTINGS_GROUPS) {
    const found = group.categories.find((c) => c.id === id);
    if (found !== undefined) return found.label;
  }
  return id;
}

export interface SettingItem {
  id: string;
  category: SettingsCategoryId;
  configKeys: readonly (keyof TerminalConfig)[];
}

export const SETTING_ITEMS = [
  { id: "theme", category: "appearance", configKeys: ["theme"] },
  { id: "fontFamily", category: "appearance", configKeys: ["fontFamily"] },
  { id: "fontSize", category: "appearance", configKeys: ["fontSize"] },
  { id: "windowListPosition", category: "appearance", configKeys: ["windowListPosition"] },
  { id: "pushRunEnabled", category: "pushRun", configKeys: [] },
  { id: "pushRunVolume", category: "pushRun", configKeys: [] },
  { id: "pushRunTest", category: "pushRun", configKeys: [] },
  { id: "homeRowLayer", category: "keybindings", configKeys: ["homeRowLayer"] },
  { id: "showPrefixHelp", category: "keybindings", configKeys: ["showPrefixHelp"] },
  { id: "layout", category: "keybindings", configKeys: ["layout"] },
  { id: "keymaps", category: "keybindings", configKeys: ["keymaps", "keymapMigrations"] },
  { id: "modmap", category: "keybindings", configKeys: ["modmap"] },
  { id: "keybindingSetup", category: "keybindings", configKeys: [] },
  { id: "defaultAgent", category: "agents", configKeys: ["defaultAgent"] },
  { id: "shell", category: "agents", configKeys: ["shell"] },
  { id: "defaultCwd", category: "agents", configKeys: ["defaultCwd"] },
  { id: "agentList", category: "agents", configKeys: [] },
  { id: "completionSound", category: "agents", configKeys: [] },
  { id: "claudeAccounts", category: "agents", configKeys: [] },
  { id: "ssgEvalTerminal", category: "governance", configKeys: [] },
  { id: "inference", category: "inference", configKeys: [] },
  { id: "preset", category: "advanced", configKeys: ["preset"] },
  { id: "opacity", category: "advanced", configKeys: ["opacity"] },
  { id: "glass", category: "advanced", configKeys: ["glass"] },
  { id: "autoGengPreview", category: "advanced", configKeys: ["autoGengPreview"] },
  { id: "background", category: "advanced", configKeys: ["background"] },
  { id: "jsonEditor", category: "advanced", configKeys: ["rules", "agentPaths"] },
  { id: "configFile", category: "advanced", configKeys: [] },
  { id: "gettingStarted", category: "advanced", configKeys: [] },
] as const satisfies readonly SettingItem[];

export type SettingId = (typeof SETTING_ITEMS)[number]["id"];

export function settingItemsIn(
  category: SettingsCategoryId,
): readonly SettingItem[] {
  return SETTING_ITEMS.filter((item) => item.category === category);
}

export const CONFIG_KEY_ITEM: Record<keyof TerminalConfig, SettingId> = {
  theme: "theme",
  fontFamily: "fontFamily",
  fontSize: "fontSize",
  homeRowLayer: "homeRowLayer",
  showPrefixHelp: "showPrefixHelp",
  layout: "layout",
  keymaps: "keymaps",
  keymapMigrations: "keymaps",
  modmap: "modmap",
  defaultAgent: "defaultAgent",
  shell: "shell",
  defaultCwd: "defaultCwd",
  preset: "preset",
  opacity: "opacity",
  glass: "glass",
  autoGengPreview: "autoGengPreview",
  windowListPosition: "windowListPosition",
  background: "background",
  rules: "jsonEditor",
  agentPaths: "jsonEditor",
};

export function settingLabelId(id: SettingId): string {
  return `term-setting-label-${id}`;
}
