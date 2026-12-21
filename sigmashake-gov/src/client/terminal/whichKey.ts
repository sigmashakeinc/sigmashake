import type { TerminalConfig, MuxAction } from "./keymap/types";
import { MUX_ACTION_LABELS } from "./keymap/capture";
import { getLeaderChord, prettyChord } from "./prefixHud";

export interface WhichKeyItem {
  keys: string;
  label: string;
  action?: MuxAction;
  index?: number;
}

const ACTION_LABEL_MAP = new Map<string, string>(
  MUX_ACTION_LABELS.map(({ value, label }) => [value, label]),
);

function fallbackLabel(binding: { action: string; description?: string; noremap?: boolean }): string {
  if (binding.description !== undefined && binding.description !== "") return binding.description;
  if (binding.noremap === true || binding.action.startsWith("send-keys")) {
    return `Send ${prettyChord(binding.action)} to the shell`;
  }
  return `Run ${binding.action}`;
}

export function buildWhichKey(cfg: TerminalConfig): WhichKeyItem[] {
  const prefixKm = cfg.keymaps.find((km) => km.mode === "prefix");
  if (!prefixKm || prefixKm.bindings.length === 0) return [];

  const items: WhichKeyItem[] = [];

  for (const binding of prefixKm.bindings) {
    const firstChord = binding.sequence[0];
    if (firstChord === undefined) continue;
    const keys = prettyChord(firstChord);

    const actionLabel = ACTION_LABEL_MAP.get(binding.action);
    const item: WhichKeyItem =
      actionLabel !== undefined && !binding.noremap
        ? { keys, label: actionLabel, action: binding.action as MuxAction }
        : { keys, label: fallbackLabel(binding) };
    if (binding.index !== undefined) item.index = binding.index;
    items.push(item);
  }

  items.sort((a, b) => a.label.localeCompare(b.label));

  return items;
}

export function filterWhichKey(
  items: WhichKeyItem[],
  pendingSequence: string[] | undefined,
): WhichKeyItem[] {
  if (!pendingSequence || pendingSequence.length === 0) return items;

  const typed = pendingSequence.map((c) => prettyChord(c)).join("+");

  return items.filter((item) => item.keys.startsWith(typed));
}

export function filterWhichKeyByName(
  items: WhichKeyItem[],
  query: string,
): WhichKeyItem[] {
  const q = query.trim().toLowerCase();
  if (q === "") return items;
  return items.filter((item) => item.label.toLowerCase().includes(q));
}

export function leaderLabel(cfg: TerminalConfig): string {
  const chord = getLeaderChord(cfg);
  if (chord === null) return "?";
  return prettyChord(chord);
}
