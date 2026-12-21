/**
 * Canonical SSG decision model.
 *
 * This is product-facing metadata for the six runtime decisions. The evaluator
 * still owns enforcement; this model keeps copy, charts, docs, and SEO from
 * drifting away from the engine vocabulary.
 */

export const DECISION_IDS = [
  'allow',
  'block',
  'ask',
  'force',
  'log',
  'shadow',
] as const;

export type DecisionId = (typeof DECISION_IDS)[number];

export type DecisionOriginalAction =
  | 'proceeds'
  | 'stopped'
  | 'pending-human'
  | 'substituted'
  | 'observed';

export interface DecisionModelEntry {
  readonly id: DecisionId;
  readonly label: string;
  readonly token: `--ss-decision-${DecisionId}`;
  readonly headline: string;
  readonly description: string;
  readonly originalAction: DecisionOriginalAction;
  readonly enforcing: boolean;
  readonly requiresHuman: boolean;
  readonly requiresSubstitute: boolean;
  readonly auditVisible: boolean;
  /** Wire ordinal used by the Go/native serialization layer. */
  readonly engineOrdinal: number;
  /** Accepted/user-facing synonyms. Runtime storage still uses `id`. */
  readonly aliases: readonly string[];
}

export const DECISION_MODEL = {
  allow: {
    id: 'allow',
    label: 'Allow',
    token: '--ss-decision-allow',
    headline: 'Approved action',
    description: 'The tool call is permitted by policy or by default fallback.',
    originalAction: 'proceeds',
    enforcing: false,
    requiresHuman: false,
    requiresSubstitute: false,
    auditVisible: true,
    engineOrdinal: 0,
    aliases: ['approve', 'permit'],
  },
  block: {
    id: 'block',
    label: 'Block',
    token: '--ss-decision-block',
    headline: 'Denied action',
    description: 'The original tool call is refused and must not run.',
    originalAction: 'stopped',
    enforcing: true,
    requiresHuman: false,
    requiresSubstitute: false,
    auditVisible: true,
    engineOrdinal: 1,
    aliases: ['deny', 'denied'],
  },
  ask: {
    id: 'ask',
    label: 'Ask',
    token: '--ss-decision-ask',
    headline: 'Human approval required',
    description: 'The action waits for an operator decision before it can run.',
    originalAction: 'pending-human',
    enforcing: true,
    requiresHuman: true,
    requiresSubstitute: false,
    auditVisible: true,
    engineOrdinal: 4,
    aliases: ['approval', 'prompt'],
  },
  force: {
    id: 'force',
    label: 'Force',
    token: '--ss-decision-force',
    headline: 'Safer path enforced',
    description:
      'The risky original action is stopped and replaced with a safe substitute or required safer path.',
    originalAction: 'substituted',
    enforcing: true,
    requiresHuman: false,
    requiresSubstitute: true,
    auditVisible: true,
    engineOrdinal: 5,
    aliases: ['substitute', 'redirect'],
  },
  log: {
    id: 'log',
    label: 'Log',
    token: '--ss-decision-log',
    headline: 'Audited action',
    description: 'The action proceeds, but SSG records the match for review.',
    originalAction: 'proceeds',
    enforcing: false,
    requiresHuman: false,
    requiresSubstitute: false,
    auditVisible: true,
    engineOrdinal: 2,
    aliases: ['audit', 'detect'],
  },
  shadow: {
    id: 'shadow',
    label: 'Shadow',
    token: '--ss-decision-shadow',
    headline: 'Silent observation',
    description:
      'The action proceeds while SSG observes policy impact without interrupting the agent.',
    originalAction: 'observed',
    enforcing: false,
    requiresHuman: false,
    requiresSubstitute: false,
    auditVisible: false,
    engineOrdinal: 3,
    aliases: ['observe', 'dry-run'],
  },
} as const satisfies Record<DecisionId, DecisionModelEntry>;

export const DECISION_OPTIONS = DECISION_IDS.map(id => ({
  id,
  label: DECISION_MODEL[id].label,
  token: DECISION_MODEL[id].token,
})) as readonly Pick<DecisionModelEntry, 'id' | 'label' | 'token'>[];

const DECISION_SET: ReadonlySet<string> = new Set(DECISION_IDS);

export function isDecisionId(value: unknown): value is DecisionId {
  return typeof value === 'string' && DECISION_SET.has(value);
}

export function decisionModelFor(id: DecisionId): DecisionModelEntry {
  return DECISION_MODEL[id];
}

export function isEnforcingDecision(id: DecisionId): boolean {
  return DECISION_MODEL[id].enforcing;
}

export function requiresHumanDecision(id: DecisionId): boolean {
  return DECISION_MODEL[id].requiresHuman;
}

export function requiresSubstituteDecision(id: DecisionId): boolean {
  return DECISION_MODEL[id].requiresSubstitute;
}
