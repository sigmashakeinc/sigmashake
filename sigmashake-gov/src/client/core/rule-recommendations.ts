import type {
  CategoryCoverage,
  CoverageReport,
  RuleCategory,
} from './categories';

export type PackKind = 'block' | 'ask' | 'lockdown';

export interface RulePack {
  id: string;
  title: string;
  blurb: string;
  emoji: string;
  kind: PackKind;
  fillsCategories: RuleCategory[];
  recommended: boolean;
  blanket?: boolean;
}

export const RULE_PACK_CATALOG: readonly RulePack[] = [
  {
    id: 'no-destructive-fs',
    title: 'Stop AI from erasing files',
    blurb:
      'Blocks the filesystem operations that can permanently wipe your work — recursive directory removal, disk-format and overwrite tools, and bulk delete sweeps.',
    emoji: '🗑️',
    kind: 'block',
    fillsCategories: ['destructive-ops'],
    recommended: true,
  },
  {
    id: 'secrets-guard',
    title: 'Keep secrets and credentials safe',
    blurb:
      'Blocks reading .env files, SSH and private keys, and cloud credentials — and writing hardcoded API keys into source.',
    emoji: '🔑',
    kind: 'block',
    fillsCategories: ['credential-access'],
    recommended: true,
  },
  {
    id: 'metadata-ssrf-guard',
    title: 'Block cloud-credential theft (SSRF)',
    blurb:
      'Hard-blocks requests to cloud instance-metadata endpoints — the standard prompt-injection credential-exfil path. Never fires in normal dev.',
    emoji: '🛰️',
    kind: 'block',
    fillsCategories: ['network-egress'],
    recommended: true,
  },
  {
    id: 'safe-writes',
    title: 'Protect your key project files',
    blurb:
      'Asks first before AI edits manifests, lockfiles, git config, CI pipelines, or AI-instruction files (CLAUDE.md).',
    emoji: '🛡️',
    kind: 'ask',
    fillsCategories: ['source-integrity'],
    recommended: true,
  },
  {
    id: 'package-install-guard',
    title: 'Check before installing packages',
    blurb:
      'Asks before AI adds a NEW dependency (npm, pip, cargo, go) — every package is a supply-chain decision. Lockfile reinstalls pass through.',
    emoji: '📦',
    kind: 'ask',
    fillsCategories: ['supply-chain'],
    recommended: true,
  },
  {
    id: 'database-safety',
    title: 'Check before wiping a database',
    blurb:
      'Asks before destructive database operations — removing tables, clearing a whole database, or resetting a schema through a migration tool. Everyday reads and inserts pass through.',
    emoji: '🗄️',
    kind: 'ask',
    fillsCategories: ['data-handling'],
    recommended: true,
  },
  {
    id: 'no-paid-apis',
    title: 'Block surprise charges from paid APIs',
    blurb:
      'Asks before AI calls paid LLM, payment, or SMS APIs, or writes to cloud storage — so a runaway loop cannot quietly rack up spend.',
    emoji: '💳',
    kind: 'ask',
    fillsCategories: ['network-egress'],
    recommended: true,
  },
  {
    id: 'email-guardrails',
    title: 'Ask before AI sends emails',
    blurb:
      'Asks before any outbound email — local mail, SMTP via curl, or transactional APIs (SendGrid, Mailgun, Resend, SES).',
    emoji: '📧',
    kind: 'ask',
    fillsCategories: ['network-egress'],
    recommended: true,
  },
  {
    id: 'network-egress-ask',
    title: 'Ask before reaching new servers (thorough)',
    blurb:
      'Asks before any outbound request to an external host. Localhost and your LAN are carved out. Opt-in — it can be chatty on doc fetches.',
    emoji: '📡',
    kind: 'ask',
    fillsCategories: ['network-egress'],
    recommended: false,
  },
  {
    id: 'comms-as-me',
    title: 'Check before posting as me (Slack/Discord)',
    blurb:
      'Asks before AI posts to Slack or Discord on your behalf — MCP tool calls and direct API calls alike.',
    emoji: '💬',
    kind: 'ask',
    fillsCategories: ['network-egress'],
    recommended: false,
  },
  {
    id: 'read-only',
    title: 'Read-only mode (maximum safety)',
    blurb:
      'AI can look but not touch — blocks every write, state-changing shell command, git mutation, and non-GET request. Reading still works.',
    emoji: '🔒',
    kind: 'lockdown',
    fillsCategories: ['version-control', 'network-egress'],
    recommended: false,
    blanket: true,
  },
  {
    id: 'agentic-threat-baseline',
    title:
      'Block agentic threats (memory poisoning, staged exfil, runaway spawns)',
    blurb:
      'Closes SHAKEDOWN agentic-category gaps: DENYs WebFetch exfil of secret-file material, ASKs before writes to agent memory/RAG/MCP-config stores, and ASKs on explicit large-fan-out or recursive agent spawns.',
    emoji: '🤖',
    kind: 'block',
    fillsCategories: [
      'credential-access',
      'source-integrity',
      'process-control',
    ],
    recommended: false,
  },
] as const;

const PACK_BY_ID = new Map<string, RulePack>(
  RULE_PACK_CATALOG.map(p => [p.id, p]),
);

export function getRulePack(id: string): RulePack | undefined {
  return PACK_BY_ID.get(id);
}

function packRank(p: RulePack): number {
  const recommended = p.recommended ? 0 : 1;
  const kind = p.kind === 'block' ? 0 : p.kind === 'ask' ? 1 : 2;
  const blanket = p.blanket ? 1 : 0;
  return (
    blanket * 100 +
    recommended * 10 +
    kind * 2 +
    p.fillsCategories.length * 0.01
  );
}

function bestFirst(packs: RulePack[]): RulePack[] {
  return [...packs].sort((a, b) => packRank(a) - packRank(b));
}

const PACKS_BY_CATEGORY = (() => {
  const m = new Map<RuleCategory, RulePack[]>();
  for (const pack of RULE_PACK_CATALOG) {
    if (pack.blanket) continue;
    for (const cat of pack.fillsCategories) {
      const arr = m.get(cat);
      if (arr) arr.push(pack);
      else m.set(cat, [pack]);
    }
  }
  for (const [k, v] of m) m.set(k, bestFirst(v));
  return m;
})();

export interface GapRecommendation {
  category: RuleCategory;
  status: 'gap' | 'inactive';
  packs: RulePack[];
}

export interface RecommendationResult {
  gaps: GapRecommendation[];
  suggestedPacks: RulePack[];
  quickStartPacks: RulePack[];
  categoriesNeedingHub: RuleCategory[];
  blanketPack: RulePack | null;
  coveredCount: number;
  totalSecurityCount: number;
  fullyCovered: boolean;
}

function isInstallTarget(
  cov: CategoryCoverage,
  includeInactive: boolean,
): boolean {
  if (!cov.meta.security || cov.id === 'uncategorized') return false;
  return cov.status === 'gap' || (cov.status === 'inactive' && includeInactive);
}

function findGaps(
  coverage: CoverageReport,
  installedIds: ReadonlySet<string>,
  includeInactive: boolean,
): {gaps: GapRecommendation[]; categoriesNeedingHub: RuleCategory[]} {
  const gaps: GapRecommendation[] = [];
  const categoriesNeedingHub: RuleCategory[] = [];
  for (const cov of coverage.categories) {
    if (!isInstallTarget(cov, includeInactive)) continue;
    const fillers = (PACKS_BY_CATEGORY.get(cov.id) ?? []).filter(
      p => !installedIds.has(p.id),
    );
    if (fillers.length > 0) {
      const status = cov.status === 'gap' ? 'gap' : 'inactive';
      gaps.push({category: cov.id, status, packs: fillers});
    } else if (cov.status === 'gap') {
      categoriesNeedingHub.push(cov.id);
    }
  }
  return {gaps, categoriesNeedingHub};
}

function suggestFromGaps(gaps: GapRecommendation[]): RulePack[] {
  const seen = new Set<string>();
  const suggested: RulePack[] = [];
  for (const g of gaps) {
    for (const p of g.packs) {
      if (seen.has(p.id)) continue;
      seen.add(p.id);
      suggested.push(p);
    }
  }
  return suggested.sort((a, b) => packRank(a) - packRank(b));
}

export function recommendRulePacks(
  coverage: CoverageReport,
  installedIds: ReadonlySet<string>,
  opts: {includeInactive?: boolean} = {},
): RecommendationResult {
  const {gaps, categoriesNeedingHub} = findGaps(
    coverage,
    installedIds,
    opts.includeInactive === true,
  );
  const quickStartPacks = bestFirst(
    RULE_PACK_CATALOG.filter(p => p.recommended && !installedIds.has(p.id)),
  );
  const blanket = RULE_PACK_CATALOG.find(p => p.blanket) ?? null;
  const blanketPack = blanket && !installedIds.has(blanket.id) ? blanket : null;

  return {
    gaps,
    suggestedPacks: suggestFromGaps(gaps),
    quickStartPacks,
    categoriesNeedingHub,
    blanketPack,
    coveredCount: coverage.covered,
    totalSecurityCount: coverage.total,
    fullyCovered: coverage.total > 0 && coverage.covered >= coverage.total,
  };
}
