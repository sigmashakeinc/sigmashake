const SKIP = '\\\\t\\\\n\\\\r';
const SKIP_RUN = `[${SKIP}]*`;
const SLASH_CLASS = `${SKIP}/\\\\\\\\`;

const SCHEME_BARE =
  ['[Hh]', '[Tt]', '[Tt]', '[Pp]'].map(c => c + SKIP_RUN).join('') +
  `[Ss]?${SKIP_RUN}:[${SLASH_CLASS}]*`;
const SCHEME = '^[^!-~]*' + SCHEME_BARE;

const CMD_SKIP = `${SKIP}'\\"\\\\\\\\$`;
const CMD_SKIP_RUN = `[${CMD_SKIP}]*`;
const CMD_SLASH_CLASS = `${CMD_SKIP}/`;
const SCHEME_BARE_CMD =
  ['[Hh]', '[Tt]', '[Tt]', '[Pp]'].map(c => c + CMD_SKIP_RUN).join('') +
  `[Ss]?${CMD_SKIP_RUN}:[${CMD_SLASH_CLASS}]*`;

const USERINFO_REGEX = SCHEME + '[^/?#]*@';
const CMD_USERINFO_REGEX = SCHEME_BARE_CMD + '[^/?# ]*@';

const IP_HOST = '(?:\\\\[[0-9a-fA-F:.]+\\\\]|[0-9][0-9.]*)';
const IP_AUTHORITY = IP_HOST + '(?:[:/?#]|$)';

const CMD_IP_AUTHORITY = IP_HOST + '(?:[^0-9a-zA-Z.-]|$)';
const CMD_DOMAIN_IP_AUTHORITY = IP_HOST + '(?:[:/?# ]|$)';

export const DOMAIN_GATE_ID = 'gate-unlisted-domains';

export const IP_GATE_ID = 'gate-unlisted-ips';

export function domainGateBlock(): string {
  return [
    `rule ${DOMAIN_GATE_ID} {`,
    '  enabled true',
    '  priority 20',
    '  severity warning',
    '  ASK any',
    `  IF input.url REGEX "${SCHEME}[A-Za-z0-9.-]*[A-Za-z]" OR input.url REGEX "${USERINFO_REGEX}" OR input.url REGEX "${SCHEME}(?![${SLASH_CLASS}]|${IP_AUTHORITY})" OR command REGEX "${SCHEME_BARE_CMD}[A-Za-z0-9.-]*[A-Za-z]" OR command REGEX "${CMD_USERINFO_REGEX}" OR command REGEX "${SCHEME_BARE_CMD}(?![${CMD_SLASH_CLASS}]|${CMD_DOMAIN_IP_AUTHORITY})"`,
    '  MESSAGE "Network request to an un-listed domain — approve or add to allowlist."',
    '  PROMPT "Allow this network request to an un-listed domain?"',
    '}',
    '',
  ].join('\n');
}

export function ipGateBlock(): string {
  return [
    `rule ${IP_GATE_ID} {`,
    '  enabled true',
    '  priority 20',
    '  severity warning',
    '  ASK any',
    `  IF input.url REGEX "${SCHEME}${IP_AUTHORITY}" OR input.url REGEX "${USERINFO_REGEX}" OR command REGEX "${SCHEME_BARE_CMD}${CMD_IP_AUTHORITY}" OR command REGEX "${CMD_USERINFO_REGEX}"`,
    '  MESSAGE "Network request to an un-listed IP address — approve or add to allowlist."',
    '  PROMPT "Allow this network request to an un-listed IP address?"',
    '}',
    '',
  ].join('\n');
}

export type GateKind = 'domains' | 'ips';

export interface GateRuleLike {
  id?: string;
  enabled?: boolean;
}

export function gateRuleIsPresent(rules: GateRuleLike[], kind: GateKind): boolean {
  const id = kind === 'domains' ? DOMAIN_GATE_ID : IP_GATE_ID;
  return rules.some(r => String(r.id) === id && r.enabled !== false);
}

export function addGateBlock(body: string, kind: GateKind): string {
  const id = kind === 'domains' ? DOMAIN_GATE_ID : IP_GATE_ID;
  if (hasGateById(body, id)) return body;
  const block = kind === 'domains' ? domainGateBlock() : ipGateBlock();
  return body.trimEnd() + '\n\n' + block;
}

export function removeGateBlock(body: string, kind: GateKind): string {
  const id = kind === 'domains' ? DOMAIN_GATE_ID : IP_GATE_ID;
  return removeBlockById(body, id);
}

function hasGateById(body: string, id: string): boolean {
  return new RegExp(`\\brule\\s+${escapeRe(id)}\\s*\\{`).test(body);
}

function removeBlockById(body: string, id: string): string {
  const pattern = new RegExp(
    `\\n?\\s*rule\\s+${escapeRe(id)}\\s*\\{[\\s\\S]*?^\\}[\\t ]*\\n?`,
    'gm',
  );
  return body.replace(pattern, '\n').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n';
}

function escapeRe(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}
