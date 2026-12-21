import {escapeRulesValue} from './domain-pattern';

export {escapeRulesValue};

export interface IpPattern {
  kind: 'ipv4' | 'ipv6';
  address: string;
  display: string;
}

function isValidIPv4(s: string): boolean {
  const parts = s.split('.');
  if (parts.length !== 4) return false;
  for (const p of parts) {
    if (!/^\d+$/.test(p)) return false;
    const n = Number(p);
    if (n < 0 || n > 255) return false;
    if (p.length > 1 && p[0] === '0') return false;
  }
  return true;
}

const HEX_GROUP_RE = /^[0-9a-fA-F]{1,4}$/;

function isCompressedIPv6(parts: string[]): boolean {
  const left = parts[0] === '' ? [] : parts[0]!.split(':');
  const right = parts[1] === '' ? [] : parts[1]!.split(':');
  if (![...left, ...right].every(seg => HEX_GROUP_RE.test(seg))) return false;
  return left.length + right.length < 8;
}

function isValidIPv6(s: string): boolean {
  if (!s) return false;
  if (!/^[0-9a-fA-F:]+$/.test(s)) return false;
  const dcs = s.split('::');
  if (dcs.length > 2) return false;
  if (dcs.length === 2) return isCompressedIPv6(dcs);
  const segs = s.split(':');
  return segs.length === 8 && segs.every(seg => HEX_GROUP_RE.test(seg));
}

function cleanIpInput(raw: string): string {
  let v = String(raw ?? '')
    .trim()
    .replace(/^[a-z][a-z0-9+.-]*:\/\//i, '')
    .split(/[/\\\s?#]/)[0]!
    .toLowerCase();
  const bracketMatch = /^\[([0-9a-f:]+)\](?::\d+)?$/.exec(v);
  if (bracketMatch) {
    return bracketMatch[1]!;
  }
  const colonCount = (v.match(/:/g) ?? []).length;
  if (colonCount === 1) {
    v = v.replace(/:\d+$/, '');
  }
  return v;
}

export function parseIpInput(raw: string): IpPattern | null {
  const trimmed = String(raw ?? '').trim();
  if (trimmed.includes('*')) return null;
  const noScheme = trimmed.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '');
  if (/^[^\s/?#]+\/\d+$/.test(noScheme)) return null;

  const v = cleanIpInput(trimmed);
  if (!v) return null;

  if (isValidIPv4(v)) {
    return {kind: 'ipv4', address: v, display: v};
  }
  if (isValidIPv6(v)) {
    return {kind: 'ipv6', address: v, display: v};
  }
  return null;
}

const RE_PREFIX = '^https?://';
const RE_SUFFIX = '(?::[0-9]+)?(?:[/?#]|$)';
const RE_SUFFIX_LEGACY = '(?:[:/?#]|$)';

function escapeRegexLiteral(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export function buildIpUrlRegex(p: IpPattern): string {
  if (p.kind === 'ipv4') {
    return `${RE_PREFIX}${escapeRegexLiteral(p.address)}${RE_SUFFIX}`;
  }
  return `${RE_PREFIX}\\[${escapeRegexLiteral(p.address)}\\]${RE_SUFFIX}`;
}

export function ruleIdForIp(p: IpPattern): string {
  const slug = p.address
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return `allow-ip-${slug}`;
}

export function rulesBlockForIp(p: IpPattern): string {
  const id = ruleIdForIp(p);
  const regex = escapeRulesValue(buildIpUrlRegex(p));
  return [
    `rule ${id} {`,
    '  enabled true',
    '  priority 70',
    '  severity info',
    '  ALLOW network',
    `  IF input.url REGEX "${regex}"`,
    `  MESSAGE "Allowed IP ${p.display} - added from the dashboard."`,
    '}',
    '',
  ].join('\n');
}

type IpRuleCondition = {
  field: string;
  operator: string;
  value: string;
  negate?: boolean;
};

function ipFromRegexValue(v: string): string {
  const suffix = [RE_SUFFIX, RE_SUFFIX_LEGACY].find(x => v.endsWith(x));
  if (!v.startsWith(RE_PREFIX) || suffix === undefined) return '';
  const body = v.slice(RE_PREFIX.length, v.length - suffix.length);
  const ipv6Match = /^\\\[([0-9a-fA-F:]+)\\\]$/.exec(body);
  if (ipv6Match) return ipv6Match[1]!.toLowerCase();
  const unescaped = body.replace(/\\(.)/g, '$1');
  return isValidIPv4(unescaped) ? unescaped : '';
}

function ipFromCondition(c: IpRuleCondition): string {
  if (c.negate) return '';
  if (c.field !== 'input.url') return '';
  if (c.operator !== 'REGEX') return '';
  return ipFromRegexValue(c.value);
}

export function displayFromIpRule(rule: {
  groups?: {conditions?: IpRuleCondition[]}[];
}): string {
  for (const g of rule.groups ?? []) {
    for (const c of g.conditions ?? []) {
      const ip = ipFromCondition(c);
      if (ip) return ip;
    }
  }
  return '';
}
