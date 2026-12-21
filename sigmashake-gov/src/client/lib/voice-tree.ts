import {NAV_ITEMS, ACTION_ITEMS, visiblePaletteItems} from './commands';
import {getAction, visibleVoiceActions} from './voice-actions';
import {resolveVoiceCommand} from './voice';

export interface VoiceTreeLeaf {
  id: string;
  say: string;
  label: string;
  hint?: string | undefined;
  destructive?: boolean | undefined;
  group: string;
}

export interface VoiceTreeBranch {
  id: string;
  label: string;
  glyph?: string | undefined;
  leaves: VoiceTreeLeaf[];
}

export interface VoiceTree {
  branches: VoiceTreeBranch[];
}

export interface DictateTemplate {
  id: string;
  name: string;
  description?: string;
  example?: string;
}

export interface LeafSlot {
  name: string;
  values?: readonly string[];
  source?: 'rules' | 'plugins' | 'adapters' | 'rulesets';
  hint?: string;
}

export type LeafDispatch =
  | {kind: 'nav'; path: string}
  | {kind: 'palette'; itemId: string}
  | {kind: 'action'; actionId: string; requiredSlots: LeafSlot[]}
  | {kind: 'control'; control: 'confirm' | 'cancel' | 'stop' | 'help'}
  | {kind: 'template'; say: string};

const SLOT_SOURCE_BY_PREFIX: ReadonlyArray<
  readonly [string, NonNullable<LeafSlot['source']>]
> = [
  ['rule.', 'rules'],
  ['plugin.', 'plugins'],
  ['adapter.', 'adapters'],
  ['hub.', 'rulesets'],
];

type ActionSlot = NonNullable<
  NonNullable<ReturnType<typeof getAction>>['slots']
>[number];

function leafSlotOf(leafId: string, s: ActionSlot): LeafSlot {
  const slot: LeafSlot = {name: s.name};
  if (s.values) {
    slot.values = s.values;
  } else if (s.name === 'id') {
    const source = SLOT_SOURCE_BY_PREFIX.find(([prefix]) =>
      leafId.startsWith(prefix),
    )?.[1];
    if (source) slot.source = source;
  }
  if (s.hint) slot.hint = s.hint;
  return slot;
}

function dispatchByPrefix(leaf: VoiceTreeLeaf): LeafDispatch | null {
  if (leaf.id.startsWith('nav:')) {
    return {kind: 'nav', path: leaf.id.slice('nav:'.length)};
  }
  if (leaf.id.startsWith('act:')) {
    return {kind: 'palette', itemId: leaf.id};
  }
  if (leaf.id.startsWith('control:')) {
    return {
      kind: 'control',
      control: leaf.id.slice('control:'.length) as
        | 'confirm'
        | 'cancel'
        | 'stop'
        | 'help',
    };
  }
  if (leaf.id.startsWith('template:')) {
    return {kind: 'template', say: leaf.say};
  }
  return null;
}

export function classifyLeaf(leaf: VoiceTreeLeaf): LeafDispatch {
  const byPrefix = dispatchByPrefix(leaf);
  if (byPrefix) return byPrefix;

  const action = getAction(leaf.id);
  const requiredSlots: LeafSlot[] = (action?.slots ?? [])
    .filter((s) => s.required)
    .map((s) => leafSlotOf(leaf.id, s));
  return {kind: 'action', actionId: leaf.id, requiredSlots};
}

function humanizePhrase(
  phrase: string,
  slots?: ReadonlyArray<{name: string; values?: readonly string[]}>,
): string {
  return phrase.replace(/\{([^}]+)\}/g, (_match, name: string) => {
    const spec = slots?.find((s) => s.name === name);
    const example = spec?.values?.[0] ?? name;
    return `«${example}»`;
  });
}

function firstPhrase(
  phrases: string[],
  slots?: ReadonlyArray<{name: string; values?: readonly string[]}>,
): string {
  const raw = phrases[0];
  if (!raw) return '';
  return humanizePhrase(raw, slots);
}

const GROUP_ORDER: string[] = [
  'Mode',
  'Guards',
  'Posture',
  'Approvals',
  'Rules',
  'Hub',
  'Plugins',
  'Adapters',
  'Audit',
  'Sandbox',
  'Account',
  'Updates',
  'App',
  'Factory',
];

const GROUP_GLYPH: Record<string, string> = {
  Mode: '⚡',
  Guards: '🛡',
  Posture: '🔒',
  Approvals: '✅',
  Rules: '📋',
  Hub: '🌐',
  Plugins: '🧩',
  Adapters: '🔌',
  Audit: '🔍',
  Sandbox: '🧪',
  Account: '👤',
  Updates: '🔄',
  App: '⚙️',
  Factory: '⚠️',
};

export function buildVoiceTree(templates?: DictateTemplate[]): VoiceTree {
  const branches: VoiceTreeBranch[] = [];

  branches.push({
    id: 'branch:navigate',
    label: 'Navigate',
    glyph: '🧭',
    leaves: visiblePaletteItems(NAV_ITEMS).map((item) => ({
      id: item.id,
      say: `go to «${item.label}»`,
      label: item.label,
      hint: item.hint,
      destructive: false,
      group: 'Pages',
    })),
  });

  branches.push({
    id: 'branch:quick-actions',
    label: 'Quick actions',
    glyph: '▶',
    leaves: visiblePaletteItems(ACTION_ITEMS).map((item) => ({
      id: item.id,
      say: item.label.replace(/→/g, '').replace(/\s{2,}/g, ' ').trim().toLowerCase(),
      label: item.label,
      hint: item.hint,
      destructive: false,
      group: item.group,
    })),
  });

  const seenGroups = new Set<string>();
  const groupedActions: Map<string, ReturnType<typeof visibleVoiceActions>> = new Map();
  for (const action of visibleVoiceActions()) {
    if (!groupedActions.has(action.group)) groupedActions.set(action.group, []);
    groupedActions.get(action.group)!.push(action);
    seenGroups.add(action.group);
  }

  const orderedGroups = [
    ...GROUP_ORDER.filter((g) => seenGroups.has(g)),
    ...[...seenGroups].filter((g) => !GROUP_ORDER.includes(g)),
  ];

  for (const group of orderedGroups) {
    const actions = groupedActions.get(group) ?? [];
    branches.push({
      id: `branch:${group.toLowerCase().replace(/\s+/g, '-')}`,
      label: group,
      glyph: GROUP_GLYPH[group],
      leaves: actions.map((action) => ({
        id: action.id,
        say: firstPhrase(action.phrases, action.slots) || action.title,
        label: action.title,
        hint: action.slots
          ?.filter((s) => s.hint)
          .map((s) => `${s.name}: ${s.hint}`)
          .join('; '),
        destructive: action.destructive,
        group,
      })),
    });
  }

  if (templates && templates.length > 0) {
    branches.push({
      id: 'branch:create-a-rule',
      label: 'Create a rule',
      glyph: '✏️',
      leaves: templates.map((t) => ({
        id: `template:${t.id}`,
        say: t.example ?? t.name,
        label: t.name,
        hint: t.description,
        destructive: false,
        group: 'Rules',
      })),
    });
  }

  branches.push({
    id: 'branch:say-anytime',
    label: 'Say anytime',
    glyph: '💬',
    leaves: [
      {
        id: 'control:confirm',
        say: 'confirm',
        label: 'Confirm',
        hint: 'Also: "yes", "save", "do it", "apply"',
        destructive: false,
        group: 'Control',
      },
      {
        id: 'control:cancel',
        say: 'cancel',
        label: 'Cancel',
        hint: 'Also: "discard", "forget it", "scratch that"',
        destructive: false,
        group: 'Control',
      },
      {
        id: 'control:stop',
        say: 'stop',
        label: 'Stop listening',
        hint: 'Also: "stop listening", "that\'s all", "never mind"',
        destructive: false,
        group: 'Control',
      },
      {
        id: 'control:help',
        say: 'help',
        label: 'Help',
        hint: 'Also: "what can you do", "commands", "options"',
        destructive: false,
        group: 'Control',
      },
    ],
  });

  return {branches};
}

let cachedBaseTree: VoiceTree | null = null;
function baseTree(): VoiceTree {
  return (cachedBaseTree ??= buildVoiceTree());
}

export function resolveLeafHighlight(
  transcript: string,
): {branchId: string; leafId: string} | null {
  if (!transcript.trim()) return null;

  const r = resolveVoiceCommand(transcript);

  let targetId: string;
  switch (r.kind) {
    case 'nav':
    case 'action':
      targetId = r.item.id;
      break;
    case 'action-catalog':
      targetId = r.actionId;
      break;
    case 'control':
      targetId = `control:${r.control}`;
      break;
    default:
      return null;
  }

  for (const branch of baseTree().branches) {
    for (const leaf of branch.leaves) {
      if (leaf.id === targetId) {
        return {branchId: branch.id, leafId: leaf.id};
      }
    }
  }
  return null;
}

export const matchTreeLeaf = resolveLeafHighlight;

export interface TreeHighlight {
  branchId: string;
  leafId?: string;
  predictive: boolean;
}

export function resolveOrPredictHighlight(
  transcript: string,
): TreeHighlight | null {
  if (!transcript.trim()) return null;

  const exact = resolveLeafHighlight(transcript);
  if (exact) {
    return {
      branchId: exact.branchId,
      leafId: exact.leafId,
      predictive: false,
    };
  }

  return predictHighlight(transcript);
}

const PREDICT_STOPWORDS = new Set([
  'to',
  'the',
  'a',
  'an',
  'please',
  'um',
  'uh',
  'and',
]);

function predictTokens(s: string): string[] {
  return s
    .toLowerCase()
    .split(/[^a-z0-9]+/)
    .filter((t) => t.length > 0);
}

function tokenScore(t: string, w: string): number {
  if (w.length < 2) return 0;
  if (t === w) return 2;
  if (w.startsWith(t) || t.startsWith(w)) return 1;
  return 0;
}

function scoreTokens(tokens: string[], words: string[]): number {
  let score = 0;
  for (const t of tokens) {
    for (const w of words) score += tokenScore(t, w);
  }
  return score;
}

function leafSignature(leaf: VoiceTreeLeaf): string[] {
  const sayWords = leaf.say.replace(/[«»]/g, ' ').replace(/\{[^}]*\}/g, ' ');
  return [
    ...predictTokens(sayWords),
    ...predictTokens(leaf.label),
    ...predictTokens(leaf.group),
  ];
}

function beatsBest(score: number, best: {score: number} | null): boolean {
  return score >= 2 && (!best || score > best.score);
}

function predictHighlight(transcript: string): TreeHighlight | null {
  const tokens = predictTokens(transcript).filter(
    (t) => t.length >= 2 && !PREDICT_STOPWORDS.has(t),
  );
  if (tokens.length === 0) return null;

  let bestLeaf: {branchId: string; leafId: string; score: number} | null = null;
  let bestBranch: {branchId: string; score: number} | null = null;

  for (const branch of baseTree().branches) {
    const branchScore = scoreTokens(tokens, predictTokens(branch.label));
    if (beatsBest(branchScore, bestBranch)) {
      bestBranch = {branchId: branch.id, score: branchScore};
    }

    for (const leaf of branch.leaves) {
      const leafScore = scoreTokens(tokens, leafSignature(leaf));
      if (beatsBest(leafScore, bestLeaf)) {
        bestLeaf = {branchId: branch.id, leafId: leaf.id, score: leafScore};
      }
    }
  }

  if (bestLeaf) {
    return {
      branchId: bestLeaf.branchId,
      leafId: bestLeaf.leafId,
      predictive: true,
    };
  }
  if (bestBranch) {
    return {branchId: bestBranch.branchId, predictive: true};
  }
  return null;
}

export async function fetchDictateTemplates(
  token?: string | null,
): Promise<DictateTemplate[]> {
  const headers: Record<string, string> = {};
  if (token) headers['X-SigmaShake-Token'] = token;
  try {
    const r = await fetch('/api/rules/dictate/templates', {
      headers,
      credentials: 'same-origin',
    });
    if (!r.ok) return [];
    const body = await r.json();
    return Array.isArray(body) ? (body as DictateTemplate[]) : [];
  } catch {
    return [];
  }
}

export function toggleInSet(
  set: ReadonlySet<string>,
  id: string,
): Set<string> {
  const next = new Set(set);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

export function addToSet(set: Set<string>, id: string): Set<string> {
  if (set.has(id)) return set;
  const next = new Set(set);
  next.add(id);
  return next;
}
