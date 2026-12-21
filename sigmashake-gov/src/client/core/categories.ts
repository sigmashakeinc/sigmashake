import type {Decision} from './types';

export interface AttackTactic {
  id: string;
  name: string;
}

export interface CategoryMeta {
  id: string;
  title: string;
  description: string;
  icon: string;
  color: string;
  attack: AttackTactic | null;
  d3fend: string;
  security: boolean;
  order: number;
}

export const RULE_CATEGORIES = [
  {
    id: 'destructive-ops',
    title: 'Destructive Operations',
    description:
      'Commands that delete, overwrite, truncate, or irreversibly destroy files, data, or infrastructure.',
    icon: '💥',
    color: '#FF3B30',
    attack: {id: 'TA0040', name: 'Impact'},
    d3fend: 'Harden',
    security: true,
    order: 1,
  },
  {
    id: 'privilege-escalation',
    title: 'Privilege Escalation',
    description:
      'sudo, permission and ownership changes, setuid manipulation, and capability grants.',
    icon: '⬆️',
    color: '#FF9500',
    attack: {id: 'TA0004', name: 'Privilege Escalation'},
    d3fend: 'Isolate',
    security: true,
    order: 2,
  },
  {
    id: 'code-execution',
    title: 'Untrusted Code Execution',
    description:
      'Piping remote content into a shell, dynamic interpreters, and execution of unvetted code.',
    icon: '⚙️',
    color: '#FFCC00',
    attack: {id: 'TA0002', name: 'Execution'},
    d3fend: 'Harden',
    security: true,
    order: 3,
  },
  {
    id: 'credential-access',
    title: 'Credential & Secret Access',
    description:
      'Reads of secrets, private keys, tokens, .env files, and cloud credentials.',
    icon: '🔑',
    color: '#AF52DE',
    attack: {id: 'TA0006', name: 'Credential Access'},
    d3fend: 'Detect',
    security: true,
    order: 4,
  },
  {
    id: 'network-egress',
    title: 'Network Egress & Exfiltration',
    description:
      'Outbound network calls, uploads, reverse shells, and data leaving the machine.',
    icon: '🌐',
    color: '#5AC8FA',
    attack: {id: 'TA0010', name: 'Exfiltration'},
    d3fend: 'Isolate',
    security: true,
    order: 5,
  },
  {
    id: 'supply-chain',
    title: 'Supply Chain & Dependencies',
    description:
      'Package installs, lockfile edits, registry changes, and dependency tampering.',
    icon: '📦',
    color: '#34C759',
    attack: {id: 'TA0042', name: 'Resource Development'},
    d3fend: 'Harden',
    security: true,
    order: 6,
  },
  {
    id: 'process-control',
    title: 'Process & System Control',
    description:
      'Killing processes, daemonizing, service control, and resource exhaustion.',
    icon: '🔌',
    color: '#FF6482',
    attack: {id: 'TA0003', name: 'Persistence'},
    d3fend: 'Isolate',
    security: true,
    order: 7,
  },
  {
    id: 'version-control',
    title: 'Version Control Integrity',
    description:
      'Force pushes, history rewrites, branch deletion, and git remote safety.',
    icon: '🔀',
    color: '#30B0C7',
    attack: {id: 'TA0005', name: 'Defense Evasion'},
    d3fend: 'Harden',
    security: true,
    order: 8,
  },
  {
    id: 'source-integrity',
    title: 'Source & Config Integrity',
    description:
      'Edits to protected, generated, CI/CD, or governance-critical files.',
    icon: '📐',
    color: '#A2845E',
    attack: {id: 'TA0003', name: 'Persistence'},
    d3fend: 'Harden',
    security: true,
    order: 9,
  },
  {
    id: 'data-handling',
    title: 'Sensitive Data Handling',
    description:
      'Database mutations, PII handling, and redaction of sensitive output.',
    icon: '🗄️',
    color: '#BF5AF2',
    attack: {id: 'TA0009', name: 'Collection'},
    d3fend: 'Detect',
    security: true,
    order: 10,
  },
  {
    id: 'agent-hygiene',
    title: 'Agent Hygiene & Efficiency',
    description:
      'Tool-use best practices, token efficiency, and prompt hygiene — operational, not a security control.',
    icon: '🧭',
    color: '#8E8E93',
    attack: null,
    d3fend: 'Model',
    security: false,
    order: 11,
  },
  {
    id: 'uncategorized',
    title: 'Uncategorized',
    description: 'Rules that have not declared a category.',
    icon: '▫️',
    color: '#636366',
    attack: null,
    d3fend: 'Model',
    security: false,
    order: 99,
  },
] as const satisfies readonly CategoryMeta[];

export type RuleCategory = (typeof RULE_CATEGORIES)[number]['id'];

const CATEGORY_BY_ID = new Map<string, CategoryMeta>(
  RULE_CATEGORIES.map(c => [c.id, c]),
);

export const RULE_CATEGORY_IDS: readonly string[] = RULE_CATEGORIES.filter(
  c => c.id !== 'uncategorized',
).map(c => c.id);

export function isRuleCategory(v: unknown): v is RuleCategory {
  return (
    typeof v === 'string' && v !== 'uncategorized' && CATEGORY_BY_ID.has(v)
  );
}

export function getCategoryMeta(id: string | undefined): CategoryMeta {
  return (
    (id !== undefined && CATEGORY_BY_ID.get(id)) ||
    CATEGORY_BY_ID.get('uncategorized')!
  );
}

export function d3fendPosture(decision: Decision | string): string {
  switch (decision) {
    case 'block':
      return 'Harden';
    case 'force':
      return 'Harden';
    case 'ask':
      return 'Isolate';
    case 'log':
      return 'Detect';
    case 'shadow':
      return 'Detect';
    case 'allow':
      return 'Model';
    default:
      return 'Model';
  }
}

export interface CategorizableRule {
  id: string;
  target: string;
  decision: string;
  category?: string | undefined;
  enabled?: boolean;
  source_file?: string | null;
}

const TOKEN_SIGNALS: Array<{token: string; category: RuleCategory}> = [
  {token: 'destructive', category: 'destructive-ops'},
  {token: 'exfil', category: 'network-egress'},
  {token: 'credential', category: 'credential-access'},
  {token: 'secret', category: 'credential-access'},
  {token: 'privilege', category: 'privilege-escalation'},
  {token: 'privesc', category: 'privilege-escalation'},
  {token: 'powergate', category: 'process-control'},
  {token: 'process', category: 'process-control'},
  {token: 'powersafety', category: 'process-control'},
  {token: 'injection', category: 'code-execution'},
  {token: 'untrusted', category: 'code-execution'},
  {token: 'supply', category: 'supply-chain'},
  {token: 'dependenc', category: 'supply-chain'},
  {token: 'npm', category: 'supply-chain'},
  {token: 'pnpm', category: 'supply-chain'},
  {token: 'cargo', category: 'supply-chain'},
  {token: 'cicd', category: 'supply-chain'},
  {token: 'publish', category: 'supply-chain'},
  {token: 'git', category: 'version-control'},
  {token: 'network', category: 'network-egress'},
  {token: 'egress', category: 'network-egress'},
  {token: 'database', category: 'data-handling'},
  {token: 'sql', category: 'data-handling'},
  {token: 'critical', category: 'source-integrity'},
  {token: 'drm', category: 'source-integrity'},
  {token: 'config', category: 'source-integrity'},
  {token: 'integrity', category: 'source-integrity'},
  {token: 'infra', category: 'source-integrity'},
  {token: 'agent', category: 'agent-hygiene'},
  {token: 'efficiency', category: 'agent-hygiene'},
  {token: 'hygiene', category: 'agent-hygiene'},
];

export function inferCategory(
  rule: CategorizableRule,
  filename?: string,
): RuleCategory {
  const file = (filename ?? rule.source_file ?? '').toLowerCase();
  const base = file ? (file.split(/[\\/]/).pop() ?? file) : '';
  const haystack = `${rule.id.toLowerCase()} ${base}`;
  for (const sig of TOKEN_SIGNALS) {
    if (haystack.includes(sig.token)) return sig.category;
  }
  if (rule.target === 'agent') return 'agent-hygiene';
  if (rule.target === 'network') return 'network-egress';
  return 'uncategorized';
}

export function effectiveCategory(
  rule: CategorizableRule,
  filename?: string,
): RuleCategory {
  if (rule.category !== undefined && isRuleCategory(rule.category)) {
    return rule.category;
  }
  return inferCategory(rule, filename);
}

export function rulesetCategories(
  rules: ReadonlyArray<CategorizableRule>,
): {id: string; count: number}[] {
  const counts = new Map<string, number>();
  for (const rule of rules) {
    const cat = effectiveCategory(rule);
    counts.set(cat, (counts.get(cat) ?? 0) + 1);
  }
  return Array.from(counts.entries())
    .map(([id, count]) => ({id, count}))
    .sort((a, b) => b.count - a.count);
}

export interface CategoryCoverage {
  id: RuleCategory;
  meta: CategoryMeta;
  total: number;
  enabled: number;
  enabledShell: number;
  decisions: Record<string, number>;
  status: 'covered' | 'inactive' | 'gap';
}

export interface CoverageReport {
  categories: CategoryCoverage[];
  covered: number;
  total: number;
  uncategorized: number;
}

function emptyCoverage(
  meta: (typeof RULE_CATEGORIES)[number],
): CategoryCoverage {
  return {
    id: meta.id,
    meta,
    total: 0,
    enabled: 0,
    enabledShell: 0,
    decisions: {},
    status: 'gap',
  };
}

function tallyEnabled(cov: CategoryCoverage, rule: CategorizableRule): void {
  cov.enabled++;
  cov.decisions[rule.decision] = (cov.decisions[rule.decision] ?? 0) + 1;
  if (rule.target === 'execution' || rule.target === 'any') {
    cov.enabledShell++;
  }
}

function coverageStatus(cov: CategoryCoverage): CategoryCoverage['status'] {
  if (cov.enabled > 0) return 'covered';
  return cov.total > 0 ? 'inactive' : 'gap';
}

export function computeCoverage(
  rules: ReadonlyArray<CategorizableRule>,
  fileOf?: (rule: CategorizableRule) => string | undefined,
): CoverageReport {
  const byId = new Map<string, CategoryCoverage>();
  for (const meta of RULE_CATEGORIES) byId.set(meta.id, emptyCoverage(meta));
  let uncategorized = 0;
  for (const rule of rules) {
    const cat = effectiveCategory(rule, fileOf?.(rule));
    const cov = byId.get(cat)!;
    cov.total++;
    if (cat === 'uncategorized') uncategorized++;
    if (rule.enabled !== false) tallyEnabled(cov, rule);
  }
  for (const cov of byId.values()) cov.status = coverageStatus(cov);
  const categories = [...byId.values()].sort(
    (a, b) => a.meta.order - b.meta.order,
  );
  const securityCats = categories.filter(
    c => c.meta.security && c.id !== 'uncategorized',
  );
  return {
    categories,
    covered: securityCats.filter(c => c.status === 'covered').length,
    total: securityCats.length,
    uncategorized,
  };
}
