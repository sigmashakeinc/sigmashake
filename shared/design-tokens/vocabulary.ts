/**
 * @sigmashake/design-tokens/vocabulary — canonical product nouns.
 *
 * One name per concept, everywhere. Before this, the marketing site claimed the
 * desktop wizard offered "Strict / Balanced / Custom" profiles — names that
 * exist in NO surface. The real, shipped profiles are below; web copy, the
 * Electrobun wizard, and the CLI all derive their wording from here so the
 * promise on the website always matches what the app actually shows.
 *
 * If you add/rename/remove a profile: change it HERE, then run the drift-guard
 * tests (sigmashake-electrobun/test/wizard-vocabulary.test.ts).
 */

import {
  DECISION_MODEL,
  DECISION_OPTIONS,
  DECISION_IDS,
  decisionModelFor,
  isDecisionId,
  isEnforcingDecision,
  requiresHumanDecision,
  requiresSubstituteDecision,
  type DecisionId as ModelDecisionId,
} from './decision-model';

export interface Profile {
  /** Stable id — matches data-profile in the wizard + CLI --profile values. */
  readonly id: string;
  /** Short display name (chips, prose, CLI). */
  readonly name: string;
  /** Card heading shown in the first-run wizard. */
  readonly heading: string;
  /** One-line description. */
  readonly tagline: string;
  /** Suggested default for first-time users. */
  readonly recommended?: boolean;
}

/** The five real protection profiles, in wizard order. */
export const PROFILES: readonly Profile[] = [
  {
    id: 'newcomer',
    name: 'Newcomer',
    heading: "I'm new to AI",
    tagline:
      "Guided explanations of what each guardrail does. Starter rules install from Quick Setup. No license or sign-in is needed.",
    recommended: true,
  },
  {
    id: 'personal',
    name: 'Personal',
    heading: 'Personal',
    tagline:
      'For a single AI coding agent such as Claude Code. Choosing this card records the label and does not install extra rules.',
  },
  {
    id: 'professional',
    name: 'Professional',
    heading: 'Professional',
    tagline:
      'For knowledge workers handling customer data. Choosing this card records the label and starts the dashboard in the advanced view; it does not install extra rules.',
  },
  {
    id: 'enterprise',
    name: 'Enterprise',
    heading: 'Enterprise',
    tagline:
      'For organizations. Choosing this card records the label and starts the dashboard in the advanced view; it does not enable fleet or SIEM features. An organization admin sets those up separately.',
  },
  {
    id: 'agent-dev',
    name: 'Agent Dev',
    heading: 'Agent Dev',
    tagline:
      'For people building with AI agents. Choosing this card records the label and starts the dashboard in the advanced view; it does not install extra rules.',
  },
] as const;

/** The express ("I know what I'm doing") path — safe defaults, no questions. */
export const EXPRESS_PROFILE: Profile = {
  id: 'barebones',
  name: 'Express',
  heading: "I know what I'm doing",
  tagline: 'Skip the tour — install with safe defaults right now.',
};

/** Comma-joined profile names for prose, e.g. "Newcomer, Personal, …". */
export function profileNames(): string {
  return PROFILES.map((p) => p.name).join(', ');
}

/**
 * Governance modes — the single label set for `ssg <mode>`, the dashboard mode
 * pill, and any copy that names a mode.
 */
export const MODES = [
  { id: 'on', label: 'On', desc: 'Enforce every rule. Blocks and asks as configured.' },
  { id: 'soft', label: 'Soft', desc: 'Warn instead of block — nothing is stopped.' },
  { id: 'audit', label: 'Audit', desc: 'Log decisions only; never block or prompt.' },
  { id: 'off', label: 'Off', desc: 'Governance disabled. No evaluation.' },
] as const;

/** Decision outcomes — label + the CSS decision-color token they map to. */
export const DECISIONS = DECISION_OPTIONS;

export {
  DECISION_IDS,
  DECISION_MODEL,
  decisionModelFor,
  isDecisionId,
  isEnforcingDecision,
  requiresHumanDecision,
  requiresSubstituteDecision,
};

export type ModeId = (typeof MODES)[number]['id'];
export type DecisionId = ModelDecisionId;
