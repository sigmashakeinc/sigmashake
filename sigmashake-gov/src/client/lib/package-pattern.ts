import {SHELL_CHAIN_GUARD_REGEX} from './domain-pattern';

export type KnownManager =
  | 'npm'
  | 'pnpm'
  | 'yarn'
  | 'pip'
  | 'cargo'
  | 'brew'
  | 'apt'
  | 'any';

export interface ParsedPackage {
  manager: KnownManager;
  name: string;
  display: string;
  valid: boolean;
  error?: string;
}

const PACKAGE_NAME_RE = /^[@a-zA-Z0-9][-a-zA-Z0-9._/@]{0,127}$/;

type ManagerRule = {
  manager: KnownManager;
  verbs: string[];
};

const MANAGER_RULES: ManagerRule[] = [
  {manager: 'npm', verbs: ['npm']},
  {manager: 'pnpm', verbs: ['pnpm']},
  {manager: 'yarn', verbs: ['yarn']},
  {manager: 'pip', verbs: ['pip', 'pip3']},
  {manager: 'cargo', verbs: ['cargo']},
  {manager: 'brew', verbs: ['brew']},
  {manager: 'apt', verbs: ['apt', 'apt-get']},
];

const INSTALL_SUBCOMMANDS = new Set(['install', 'add', 'i', 'remove', 'uninstall']);

function firstNonFlag(tokens: string[]): string {
  return tokens.find(t => t !== '' && !t.startsWith('-')) ?? '';
}

function stripVersion(name: string): string {
  const eqIdx = name.indexOf('==');
  if (eqIdx > 0) return name.slice(0, eqIdx);
  const colonIdx = name.indexOf(':');
  if (colonIdx > 0) return name.slice(0, colonIdx);
  const atIdx = name.indexOf('@', 1);
  if (atIdx > 0) return name.slice(0, atIdx);
  return name;
}

function detectManagerAndName(s: string): {manager: KnownManager; rawName: string} {
  const fields = s.trim().split(/\s+/).filter(Boolean);
  if (fields.length === 0) return {manager: 'any', rawName: ''};

  const verb = fields[0]!.toLowerCase();

  for (const rule of MANAGER_RULES) {
    if (rule.verbs.includes(verb)) {
      let rest = fields.slice(1);
      const first = firstNonFlag(rest);
      if (INSTALL_SUBCOMMANDS.has(first.toLowerCase())) {
        const idx = rest.findIndex(
          t => !t.startsWith('-') && INSTALL_SUBCOMMANDS.has(t.toLowerCase()),
        );
        if (idx >= 0) rest = rest.slice(idx + 1);
      }
      const rawName = firstNonFlag(rest);
      return {manager: rule.manager, rawName};
    }
  }

  return {manager: 'any', rawName: firstNonFlag(fields)};
}

export function parsePackageInput(raw: string): ParsedPackage {
  const s = raw?.trim() ?? '';
  if (!s) {
    return {manager: 'any', name: '', display: '', valid: false, error: 'empty input'};
  }

  const {manager, rawName} = detectManagerAndName(s);
  const name = stripVersion(rawName).trim();

  if (!name) {
    return {manager, name: '', display: '', valid: false, error: 'could not extract package name'};
  }
  if (!PACKAGE_NAME_RE.test(name)) {
    return {
      manager,
      name: '',
      display: '',
      valid: false,
      error: `invalid package name: ${name}`,
    };
  }

  return {manager, name, display: `${manager}:${name}`, valid: true};
}

function escapeRegexLiteral(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function escapeRulesValue(s: string): string {
  return s.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
}

export function buildPackageCommandRegex(p: ParsedPackage): string {
  const pkgEsc = escapeRegexLiteral(p.name);
  switch (p.manager) {
    case 'npm':
      return `npm [a-zA-Z _\\-@./0-9]*${pkgEsc}`;
    case 'pnpm':
      return `pnpm [a-zA-Z _\\-@./0-9]*${pkgEsc}`;
    case 'yarn':
      return `yarn [a-zA-Z _\\-@./0-9]*${pkgEsc}`;
    case 'pip':
      return `pip[0-9]? [a-zA-Z _\\-./0-9]*${pkgEsc}`;
    case 'cargo':
      return `cargo [a-zA-Z _\\-./0-9]*${pkgEsc}`;
    case 'brew':
      return `brew [a-zA-Z _\\-./0-9]*${pkgEsc}`;
    case 'apt':
      return `apt(?:-get)? [a-zA-Z _\\-./0-9]*${pkgEsc}`;
    default:
      return pkgEsc;
  }
}

function slugify(s: string): string {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

export const PACKAGE_ALLOW_PRIORITY = 70;
export const PACKAGE_ALLOW_OVERRIDE_PRIORITY = 110;

export interface PackageRuleOptions {
  override?: boolean;
}

export function ruleIdForPackage(p: ParsedPackage): string {
  const slug = slugify(p.name);
  return `allow-pkg-${p.manager}-${slug}`;
}

export function rulesBlockForPackage(p: ParsedPackage, opts: PackageRuleOptions = {}): string {
  const id = ruleIdForPackage(p);
  const cmdRegex = escapeRulesValue(buildPackageCommandRegex(p));
  const priority = opts.override ? PACKAGE_ALLOW_OVERRIDE_PRIORITY : PACKAGE_ALLOW_PRIORITY;
  const tier = opts.override ? ' (override)' : '';
  return [
    `rule ${id} {`,
    '  enabled true',
    `  priority ${priority}`,
    '  severity info',
    '  ALLOW execution',
    `  IF command REGEX "${cmdRegex}" AND command NOT REGEX "${escapeRulesValue(SHELL_CHAIN_GUARD_REGEX)}"`,
    `  MESSAGE "Allowed package ${p.display}${tier} - added from the dashboard."`,
    '}',
    '',
  ].join('\n');
}
