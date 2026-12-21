import type { TerminalConfig, PresetName, MuxAction, WindowListPosition, KeymapMode, KeyBinding } from "./keymap/types";
import { PRESETS, PRESET_TMUX } from "./keymap/presets";
import {
  DEFAULT_BACKGROUND,
  canonicalizeYouTubePlaylistUrl,
  validateBackground,
} from "./background";
import { getLeaderChord } from "./prefixHud";
import { loadPrefs, putPrefs } from "./prefsClient";
import { sanitizeDefaultCwd } from "./spawnCwd";

const STORAGE_KEY = "ssg-terminal-config";

export interface ConfigError {
  path: string;
  message: string;
}

function isString(v: unknown): v is string {
  return typeof v === "string";
}

function isNumber(v: unknown): v is number {
  return typeof v === "number" && isFinite(v);
}

const VALID_LAYOUTS = new Set(["qwerty", "colemak", "dvorak", "azerty", "workman"]);
const VALID_THEMES = new Set(["ghostty", "dark", "light", "high-contrast", "system"]);
const VALID_PRESETS = new Set(["tmux", "ghostty", "colemak-tmux", "custom"]);
const VALID_MODES = new Set(["normal", "insert", "copy", "prefix"]);

function checkEnumField(
  cfg: Record<string, unknown>,
  key: string,
  valid: ReadonlySet<string>,
  errors: ConfigError[],
): void {
  const value = cfg[key];
  if (!isString(value) || !valid.has(value)) {
    errors.push({
      path: key,
      message: `Must be one of: ${[...valid].join(", ")}`,
    });
  }
}

function checkFontFields(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!isString(cfg["fontFamily"]) || cfg["fontFamily"].trim() === "") {
    errors.push({ path: "fontFamily", message: "Must be a non-empty string" });
  }

  if (!isNumber(cfg["fontSize"]) || (cfg["fontSize"] as number) < 6 || (cfg["fontSize"] as number) > 72) {
    errors.push({ path: "fontSize", message: "Must be a number between 6 and 72" });
  }
}

function checkBinding(b: unknown, i: number, j: number, errors: ConfigError[]): void {
  if (typeof b !== "object" || b === null) {
    errors.push({ path: `keymaps[${i}].bindings[${j}]`, message: "Must be an object" });
    return;
  }
  const bnd = b as Record<string, unknown>;
  if (!Array.isArray(bnd["sequence"]) || bnd["sequence"].length === 0) {
    errors.push({
      path: `keymaps[${i}].bindings[${j}].sequence`,
      message: "Must be a non-empty array of chord strings",
    });
  }
  if (!isString(bnd["action"])) {
    errors.push({
      path: `keymaps[${i}].bindings[${j}].action`,
      message: "Must be a string",
    });
  }
}

function checkKeymap(km: unknown, i: number, errors: ConfigError[]): void {
  if (typeof km !== "object" || km === null) {
    errors.push({ path: `keymaps[${i}]`, message: "Must be an object" });
    return;
  }
  const k = km as Record<string, unknown>;
  if (!isString(k["mode"]) || !VALID_MODES.has(k["mode"])) {
    errors.push({
      path: `keymaps[${i}].mode`,
      message: `Must be one of: ${[...VALID_MODES].join(", ")}`,
    });
  }
  if (!Array.isArray(k["bindings"])) {
    errors.push({ path: `keymaps[${i}].bindings`, message: "Must be an array" });
    return;
  }
  (k["bindings"] as unknown[]).forEach((b, j) => checkBinding(b, i, j, errors));
}

function checkKeymaps(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!Array.isArray(cfg["keymaps"])) {
    errors.push({ path: "keymaps", message: "Must be an array" });
    return;
  }
  (cfg["keymaps"] as unknown[]).forEach((km, i) => checkKeymap(km, i, errors));
}

function checkModmap(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!Array.isArray(cfg["modmap"])) {
    errors.push({ path: "modmap", message: "Must be an array" });
    return;
  }
  (cfg["modmap"] as unknown[]).forEach((m, i) => {
    if (typeof m !== "object" || m === null) {
      errors.push({ path: `modmap[${i}]`, message: "Must be an object" });
      return;
    }
    const mm = m as Record<string, unknown>;
    if (!isString(mm["from"])) errors.push({ path: `modmap[${i}].from`, message: "Must be a string" });
    if (!isString(mm["to"]))   errors.push({ path: `modmap[${i}].to`,   message: "Must be a string" });
  });
}

function checkDefaultAgent(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (
    "defaultAgent" in cfg &&
    cfg["defaultAgent"] !== undefined &&
    typeof cfg["defaultAgent"] !== "string"
  ) {
    errors.push({ path: "defaultAgent", message: "Must be a string if present" });
  }
}

function checkAgentPaths(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!("agentPaths" in cfg) || cfg["agentPaths"] === undefined) return;
  const ap = cfg["agentPaths"];
  if (typeof ap !== "object" || ap === null || Array.isArray(ap)) {
    errors.push({ path: "agentPaths", message: "Must be an object (Record<string,string>) if present" });
    return;
  }
  for (const [k, v] of Object.entries(ap as Record<string, unknown>)) {
    if (typeof v !== "string") {
      errors.push({ path: `agentPaths.${k}`, message: "Each path value must be a string" });
    }
  }
}

function checkOpacity(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!("opacity" in cfg) || cfg["opacity"] === undefined) return;
  const op = cfg["opacity"];
  if (typeof op !== "number" || !isFinite(op) || op < 0 || op > 1) {
    errors.push({ path: "opacity", message: "Must be a finite number between 0 and 1 if present" });
  }
}

function checkBackground(cfg: Record<string, unknown>, errors: ConfigError[]): void {
  if (!("background" in cfg) || cfg["background"] === undefined) return;
  for (const msg of validateBackground(cfg["background"])) {
    errors.push({ path: "background", message: msg });
  }
}

function checkOptionalBoolean(cfg: Record<string, unknown>, key: string, errors: ConfigError[]): void {
  if (key in cfg && cfg[key] !== undefined && typeof cfg[key] !== "boolean") {
    errors.push({ path: key, message: "Must be a boolean if present" });
  }
}

export function validateConfig(raw: unknown): ConfigError[] {
  const errors: ConfigError[] = [];

  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    return [{ path: "root", message: "Config must be a JSON object" }];
  }

  const cfg = raw as Record<string, unknown>;

  checkEnumField(cfg, "layout", VALID_LAYOUTS, errors);
  checkEnumField(cfg, "theme", VALID_THEMES, errors);
  checkFontFields(cfg, errors);
  checkEnumField(cfg, "preset", VALID_PRESETS, errors);
  checkKeymaps(cfg, errors);
  checkModmap(cfg, errors);

  if (!Array.isArray(cfg["rules"])) {
    errors.push({ path: "rules", message: "Must be an array" });
  }

  checkDefaultAgent(cfg, errors);
  checkAgentPaths(cfg, errors);
  checkOpacity(cfg, errors);
  checkBackground(cfg, errors);
  checkOptionalBoolean(cfg, "homeRowLayer", errors);
  checkOptionalBoolean(cfg, "showPrefixHelp", errors);
  checkOptionalBoolean(cfg, "glass", errors);
  checkOptionalBoolean(cfg, "autoGengPreview", errors);

  return errors;
}

export function setLeaderChord(cfg: TerminalConfig, newChord: string): TerminalConfig {
  const oldChord = getLeaderChord(cfg) ?? cfg.keymaps.find((km) => km.prefix !== undefined)?.prefix ?? null;

  const newKeymaps = cfg.keymaps.map((km) => {
    const needsPrefixRewrite = km.prefix !== undefined;

    const newBindings = km.bindings.map((b) => {
      if (
        oldChord !== null &&
        b.noremap === true &&
        b.action === oldChord &&
        b.sequence.length === 1 &&
        b.sequence[0] === oldChord
      ) {
        return { ...b, sequence: [newChord], action: newChord };
      }
      return b;
    });

    if (needsPrefixRewrite) {
      return { ...km, prefix: newChord, bindings: newBindings };
    }
    const bindingsChanged = newBindings.some((b, i) => b !== km.bindings[i]);
    return bindingsChanged ? { ...km, bindings: newBindings } : km;
  });

  return { ...cfg, keymaps: newKeymaps, preset: "custom" };
}

export function setActionChord(cfg: TerminalConfig, action: MuxAction, chord: string): TerminalConfig {
  const prefixIdx = cfg.keymaps.findIndex((km) => km.mode === "prefix");
  if (prefixIdx === -1) {
    return { ...cfg, preset: "custom" };
  }

  const prefixKm = cfg.keymaps[prefixIdx];
  if (prefixKm === undefined) {
    return { ...cfg, preset: "custom" };
  }
  const existingIdx = prefixKm.bindings.findIndex((b) => b.action === action);

  let newBindings;
  if (existingIdx !== -1) {
    newBindings = prefixKm.bindings.map((b, i) =>
      i === existingIdx ? { ...b, sequence: [chord] } : b,
    );
  } else {
    newBindings = [...prefixKm.bindings, { sequence: [chord], action }];
  }

  const newKeymaps = cfg.keymaps.map((km, i) =>
    i === prefixIdx ? { ...km, bindings: newBindings } : km,
  );

  return { ...cfg, keymaps: newKeymaps, preset: "custom" };
}

export function healBrowserUnpreventableLeader(cfg: TerminalConfig): TerminalConfig {
  const UNSAFE = new Set(["C-w", "D-w"]);

  const needsHeal = cfg.keymaps.some(
    (km) =>
      (km.prefix !== undefined && UNSAFE.has(km.prefix)) ||
      km.bindings.some(
        (b) =>
          b.sequence.length === 1 &&
          b.sequence[0] !== undefined &&
          UNSAFE.has(b.sequence[0]) &&
          UNSAFE.has(b.action as string),
      ),
  );
  if (!needsHeal) return cfg;

  const newKeymaps = cfg.keymaps.map((km) => {
    const prefixUnsafe = km.prefix !== undefined && UNSAFE.has(km.prefix);
    const newBindings = km.bindings.map((b) => {
      if (
        b.sequence.length === 1 &&
        b.sequence[0] !== undefined &&
        UNSAFE.has(b.sequence[0]) &&
        UNSAFE.has(b.action as string)
      ) {
        return { ...b, sequence: ["C-<Space>"] as string[], action: "C-<Space>" };
      }
      return b;
    });
    const bindingsChanged = newBindings.some((b, i) => b !== km.bindings[i]);
    if (!prefixUnsafe && !bindingsChanged) return km;
    return {
      ...km,
      ...(prefixUnsafe ? { prefix: "C-<Space>" } : {}),
      bindings: newBindings,
    };
  });

  return { ...cfg, keymaps: newKeymaps };
}

export function migrateColemakLeader(cfg: TerminalConfig): TerminalConfig {
  return healBrowserUnpreventableLeader(cfg);
}

export function stripRemovedPasteBindings(cfg: TerminalConfig): TerminalConfig {
  const needsStrip = cfg.keymaps.some((km) =>
    km.bindings.some((b) => (b.action as string) === "paste"),
  );
  if (!needsStrip) return cfg;

  const newKeymaps = cfg.keymaps.map((km) => {
    const newBindings = km.bindings.filter((b) => (b.action as string) !== "paste");
    if (newBindings.length === km.bindings.length) return km;
    return { ...km, bindings: newBindings };
  });

  return { ...cfg, keymaps: newKeymaps };
}

export const CHOOSE_TREE_MIGRATION_ID = "choose-tree";
export const NEXT_WAITING_MIGRATION_ID = "next-waiting";

function doneMigrations(cfg: TerminalConfig): string[] {
  return Array.isArray(cfg.keymapMigrations) ? cfg.keymapMigrations : [];
}

function withMigrationMark(cfg: TerminalConfig, id: string): TerminalConfig {
  return { ...cfg, keymapMigrations: [...doneMigrations(cfg), id] };
}

export function healMissingChooseTreeBinding(cfg: TerminalConfig): TerminalConfig {
  if (doneMigrations(cfg).includes(CHOOSE_TREE_MIGRATION_ID)) return cfg;
  const prefixIdx = cfg.keymaps.findIndex((km) => km.mode === "prefix");
  if (prefixIdx === -1) return cfg;
  const prefixKm = cfg.keymaps[prefixIdx];
  if (prefixKm === undefined) return cfg;
  const marked = withMigrationMark(cfg, CHOOSE_TREE_MIGRATION_ID);
  if (prefixKm.bindings.some((b) => b.action === "choose-tree")) return marked;
  const wTaken = prefixKm.bindings.some(
    (b) => b.sequence.length === 1 && b.sequence[0] === "w",
  );
  if (wTaken) return marked;

  const newBindings = [
    ...prefixKm.bindings,
    {
      sequence: ["w"],
      action: "choose-tree" as const,
      description: "Choose tree",
    },
  ];
  const newKeymaps = cfg.keymaps.map((km, i) =>
    i === prefixIdx ? { ...km, bindings: newBindings } : km,
  );
  return { ...marked, keymaps: newKeymaps };
}

export const FIND_WINDOW_MIGRATION_ID = "find-window";

export function migrateFindWindowBinding(cfg: TerminalConfig): TerminalConfig {
  if (doneMigrations(cfg).includes(FIND_WINDOW_MIGRATION_ID)) return cfg;
  const prefixIdx = cfg.keymaps.findIndex((km) => km.mode === "prefix");
  if (prefixIdx === -1) return cfg;
  const prefixKm = cfg.keymaps[prefixIdx];
  if (prefixKm === undefined) return cfg;
  const marked = withMigrationMark(cfg, FIND_WINDOW_MIGRATION_ID);
  if (prefixKm.bindings.some((b) => b.action === "find-window")) return marked;
  const isKey = (b: { sequence: string[] }, key: string): boolean =>
    b.sequence.length === 1 && b.sequence[0] === key;
  const fIdx = prefixKm.bindings.findIndex(
    (b) => isKey(b, "f") && b.action === "search",
  );
  if (fIdx === -1) return marked;
  const slashTaken = prefixKm.bindings.some((b) => isKey(b, "/"));

  const newBindings = prefixKm.bindings.map((b, i) =>
    i === fIdx
      ? { sequence: ["f"], action: "find-window" as const, description: "Find window" }
      : b,
  );
  if (!slashTaken) {
    newBindings.push({
      sequence: ["/"],
      action: "search" as const,
      description: "Search scrollback",
    });
  }
  const newKeymaps = cfg.keymaps.map((km, i) =>
    i === prefixIdx ? { ...km, bindings: newBindings } : km,
  );
  return { ...marked, keymaps: newKeymaps };
}

export function healMissingNextWaitingBinding(cfg: TerminalConfig): TerminalConfig {
  if (doneMigrations(cfg).includes(NEXT_WAITING_MIGRATION_ID)) return cfg;
  const prefixIdx = cfg.keymaps.findIndex((km) => km.mode === "prefix");
  if (prefixIdx === -1) return cfg;
  const prefixKm = cfg.keymaps[prefixIdx];
  if (prefixKm === undefined) return cfg;
  const marked = withMigrationMark(cfg, NEXT_WAITING_MIGRATION_ID);
  if (prefixKm.bindings.some((b) => b.action === "next-waiting")) return marked;
  const taken = (key: string): boolean =>
    prefixKm.bindings.some((b) => b.sequence.length === 1 && b.sequence[0] === key);
  const key = !taken("a") ? "a" : !taken("C-a") ? "C-a" : null;
  if (key === null) return marked;

  const newBindings = [
    ...prefixKm.bindings,
    {
      sequence: [key],
      action: "next-waiting" as const,
      description: "Jump to the next session that needs input",
    },
  ];
  const newKeymaps = cfg.keymaps.map((km, i) =>
    i === prefixIdx ? { ...km, bindings: newBindings } : km,
  );
  return { ...marked, keymaps: newKeymaps };
}

export const CYCLE_PANE_VIEW_MIGRATION_ID = "cycle-pane-view";

function presetCyclePaneView(preset: string): { mode: KeymapMode; binding: KeyBinding } | undefined {
  const source = PRESETS[preset];
  if (source === undefined) return undefined;
  for (const km of source.keymaps) {
    const binding = km.bindings.find((x) => x.action === "cycle-pane-view");
    if (binding !== undefined) return { mode: km.mode, binding };
  }
  return undefined;
}

export function healMissingCyclePaneViewBinding(cfg: TerminalConfig): TerminalConfig {
  if (doneMigrations(cfg).includes(CYCLE_PANE_VIEW_MIGRATION_ID)) return cfg;
  const target = presetCyclePaneView(cfg.preset);
  if (target === undefined) return cfg;
  const kmIdx = cfg.keymaps.findIndex((km) => km.mode === target.mode);
  if (kmIdx === -1) return cfg;
  const km = cfg.keymaps[kmIdx];
  if (km === undefined) return cfg;
  const marked = withMigrationMark(cfg, CYCLE_PANE_VIEW_MIGRATION_ID);
  if (km.bindings.some((b) => b.action === "cycle-pane-view")) return marked;
  const chord = target.binding.sequence.join(" ");
  if (km.bindings.some((b) => b.sequence.join(" ") === chord)) return marked;

  const newBindings = [...km.bindings, { ...target.binding }];
  const newKeymaps = cfg.keymaps.map((k, i) =>
    i === kmIdx ? { ...k, bindings: newBindings } : k,
  );
  return { ...marked, keymaps: newKeymaps };
}

export function setAgentPath(cfg: TerminalConfig, id: string, path: string): TerminalConfig {
  const existing = cfg.agentPaths ?? {};
  if (path === "") {
    const next = { ...existing };
    delete next[id];
    return { ...cfg, agentPaths: next };
  }
  return { ...cfg, agentPaths: { ...existing, [id]: path } };
}

export function setShowPrefixHelp(cfg: TerminalConfig, on: boolean): TerminalConfig {
  return { ...cfg, showPrefixHelp: on };
}

export function autoGengPreviewOf(cfg: TerminalConfig): boolean {
  return cfg.autoGengPreview ?? true;
}

export const DEFAULT_CONFIG: TerminalConfig = {
  ...PRESET_TMUX,
  theme: "system",
  opacity: 0.48,
  background: { ...DEFAULT_BACKGROUND },
  defaultAgent: "none",
  homeRowLayer: false,
  agentPaths: {},
  showPrefixHelp: true,
  glass: true,
  autoGengPreview: true,
  windowListPosition: "left",
};

export const WINDOW_LIST_POSITIONS: readonly WindowListPosition[] = ["left", "right", "top", "bottom"];

export function normalizeWindowListPosition(value: unknown): WindowListPosition {
  return WINDOW_LIST_POSITIONS.find((p) => p === value) ?? "left";
}

export function hasStoredConfig(): boolean {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return false;
    return validateConfig(JSON.parse(raw) as unknown).length === 0;
  } catch {
    return false;
  }
}

export function cacheConfigLocally(cfg: TerminalConfig): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(cfg, null, 2));
  } catch {
  }
}

function healSnapshot(cfg: TerminalConfig): TerminalConfig {
  return healMissingCyclePaneViewBinding(
    migrateFindWindowBinding(
      healMissingNextWaitingBinding(
        healMissingChooseTreeBinding(
          stripRemovedPasteBindings(healBrowserUnpreventableLeader(cfg)),
        ),
      ),
    ),
  );
}

function normalizeDefaultAgent(cfg: TerminalConfig): void {
  if (!cfg.defaultAgent || typeof cfg.defaultAgent !== "string" || cfg.defaultAgent.trim() === "") {
    cfg.defaultAgent = "none";
  }
}

export function normalizeDefaultCwd(cfg: { defaultCwd?: unknown }): void {
  if (cfg.defaultCwd !== undefined) cfg.defaultCwd = sanitizeDefaultCwd(cfg.defaultCwd);
}

function normalizeOpacity(cfg: TerminalConfig): void {
  if (
    cfg.opacity === undefined ||
    cfg.opacity === null ||
    typeof cfg.opacity !== "number" ||
    !isFinite(cfg.opacity) ||
    cfg.opacity < 0 ||
    cfg.opacity > 1
  ) {
    cfg.opacity = 0.48;
  }
}

function normalizeBackground(cfg: TerminalConfig): boolean {
  if (cfg.background === undefined || cfg.background === null || validateBackground(cfg.background).length > 0) {
    cfg.background = { ...DEFAULT_BACKGROUND };
    return false;
  }
  if (
    cfg.background.kind !== "iframe" ||
    typeof cfg.background.url !== "string" ||
    cfg.background.url.trim() === ""
  ) {
    return false;
  }
  const muted = cfg.background.muted !== false;
  const canonical = canonicalizeYouTubePlaylistUrl(cfg.background.url, { muted });
  if (canonical === null || canonical === cfg.background.url) return false;
  cfg.background = { ...cfg.background, url: canonical, muted };
  return true;
}

function notBoolean(value: unknown): boolean {
  return typeof value !== "boolean";
}

function normalizeAgentPaths(cfg: TerminalConfig): void {
  if (
    cfg.agentPaths === undefined ||
    cfg.agentPaths === null ||
    typeof cfg.agentPaths !== "object" ||
    Array.isArray(cfg.agentPaths)
  ) {
    cfg.agentPaths = {};
  }
}

function normalizeFlags(cfg: TerminalConfig): void {
  if (notBoolean(cfg.homeRowLayer)) cfg.homeRowLayer = false;
  normalizeAgentPaths(cfg);
  if (notBoolean(cfg.showPrefixHelp)) cfg.showPrefixHelp = true;
  if (notBoolean(cfg.glass)) cfg.glass = true;
  if (notBoolean(cfg.autoGengPreview)) cfg.autoGengPreview = true;
  cfg.windowListPosition = normalizeWindowListPosition(cfg.windowListPosition);
}

function normalizeLoaded(cfg: TerminalConfig): { healed: TerminalConfig; backgroundCanonicalized: boolean } {
  normalizeDefaultAgent(cfg);
  normalizeDefaultCwd(cfg);
  normalizeOpacity(cfg);
  const backgroundCanonicalized = normalizeBackground(cfg);
  normalizeFlags(cfg);
  return { healed: healSnapshot(cfg), backgroundCanonicalized };
}

export function loadConfig(): TerminalConfig {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_CONFIG;
    const parsed = JSON.parse(raw) as unknown;
    const errors = validateConfig(parsed);
    if (errors.length > 0) {
      console.warn("[ghostmux] Config parse errors, using default:", errors);
      return DEFAULT_CONFIG;
    }
    const cfg = parsed as TerminalConfig;
    const { healed, backgroundCanonicalized } = normalizeLoaded(cfg);
    if (healed !== cfg || backgroundCanonicalized) {
      cacheConfigLocally(healed);
    }
    return healed;
  } catch {
    return DEFAULT_CONFIG;
  }
}

export function saveConfig(cfg: TerminalConfig): ConfigError[] {
  const errors = validateConfig(cfg as unknown);
  if (errors.length > 0) return errors;
  cacheConfigLocally(cfg);
  void putPrefs({ terminal_config: cfg });
  return [];
}

export function resetToPreset(preset: PresetName): TerminalConfig {
  const base = PRESETS[preset] ?? PRESET_TMUX;
  saveConfig(base);
  return base;
}

export async function fetchFromDaemon(): Promise<TerminalConfig | null> {
  const doc = await loadPrefs();
  if (!doc) return null;
  const raw = doc.prefs["terminal_config"];
  if (raw === undefined) return null;
  const errors = validateConfig(raw);
  if (errors.length > 0) return null;
  return normalizeLoaded({ ...(raw as TerminalConfig) }).healed;
}

export function exportConfigJSON(cfg: TerminalConfig): string {
  return JSON.stringify(cfg, null, 2);
}

export function importConfigJSON(json: string): { config?: TerminalConfig; errors: ConfigError[] } {
  try {
    const parsed = JSON.parse(json) as unknown;
    const errors = validateConfig(parsed);
    if (errors.length > 0) return { errors };
    return {
      config: healMissingCyclePaneViewBinding(
        migrateFindWindowBinding(
          healMissingNextWaitingBinding(
            healMissingChooseTreeBinding(
              stripRemovedPasteBindings(parsed as TerminalConfig),
            ),
          ),
        ),
      ),
      errors: [],
    };
  } catch (err) {
    return { errors: [{ path: "json", message: `Invalid JSON: ${String(err)}` }] };
  }
}
