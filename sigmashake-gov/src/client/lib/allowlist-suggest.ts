import {parseDomainInput} from './domain-pattern.js';
import {parsePackageInput, type KnownManager} from './package-pattern.js';

export interface AllowlistEntry {
  kind: 'domain' | 'package';
  value: string;
  manager?: string;
  wildcard?: boolean;
  override?: boolean;
  owned?: boolean;
}

type ToolCapability = 'network' | 'execute' | 'read' | 'write' | 'search' | 'other';

const NETWORK_TOOLS = new Set(['WebFetch', 'WebSearch', 'Fetch']);
const EXECUTE_TOOLS = new Set(['Bash', 'Shell', 'Execute', 'Run']);

const KEYWORD_CAPABILITIES: ReadonlyArray<
  readonly [ToolCapability, readonly string[]]
> = [
  ['network', ['fetch', 'curl', 'web']],
  ['execute', ['bash', 'shell', 'exec', 'run']],
  ['read', ['read', 'cat', 'head']],
  ['write', ['write', 'edit', 'patch']],
  ['search', ['glob', 'grep', 'find']],
];

function classifyTool(tool: string): ToolCapability {
  if (NETWORK_TOOLS.has(tool)) return 'network';
  if (EXECUTE_TOOLS.has(tool)) return 'execute';
  const t = tool.toLowerCase();
  for (const [capability, words] of KEYWORD_CAPABILITIES) {
    if (words.some(word => t.includes(word))) return capability;
  }
  return 'other';
}

function extractHost(url: string): string {
  if (!url) return '';
  try {
    return new URL(url).hostname.toLowerCase();
  } catch {
    const noScheme = url.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '');
    return noScheme.split(/[/\\\s?#:]/)[0]?.toLowerCase() ?? '';
  }
}

function parentDomain(host: string): string {
  const parts = host.split('.');
  if (parts.length <= 2) return '';
  return parts.slice(1).join('.');
}

function suggestFromURL(url: string): AllowlistEntry[] {
  const host = extractHost(url);
  if (!host) return [];

  const exact = parseDomainInput(host);
  if (!exact) return [];

  const entries: AllowlistEntry[] = [
    {kind: 'domain', value: exact.display, wildcard: false},
  ];

  const parent = parentDomain(host);
  if (parent) {
    const parentPat = parseDomainInput(`*.${parent}`);
    if (parentPat) {
      entries.push({kind: 'domain', value: parentPat.display, wildcard: true});
    }
  }

  return entries;
}

const INSTALL_VERB_RE =
  /^(npm|pnpm|yarn|pip3?|cargo|brew|apt(?:-get)?)\s+(install|add|i)\b/i;

function suggestFromCommand(command: string): AllowlistEntry[] {
  if (!command) return [];
  const lines = command.split('\n');
  const entries: AllowlistEntry[] = [];

  for (const line of lines) {
    const trimmed = line.trim();
    if (!INSTALL_VERB_RE.test(trimmed)) continue;

    const parsed = parsePackageInput(trimmed);
    if (parsed.valid) {
      const mgr = parsed.manager === 'any' ? undefined : (parsed.manager as KnownManager);
      entries.push({
        kind: 'package',
        value: trimmed,
        ...(mgr ? {manager: mgr} : {}),
      });
    }
  }

  return entries;
}

export interface SuggestInput {
  tool: string;
  input: Record<string, unknown>;
}

export function suggestEntries({tool, input}: SuggestInput): AllowlistEntry[] {
  const capability = classifyTool(tool);

  if (capability === 'network') {
    const url =
      (input['url'] as string | undefined) ??
      (input['query'] as string | undefined) ??
      (input['input.url'] as string | undefined) ??
      '';
    return suggestFromURL(url);
  }

  if (capability === 'execute') {
    const command =
      (input['command'] as string | undefined) ??
      (input['cmd'] as string | undefined) ??
      '';
    return suggestFromCommand(command);
  }

  return [];
}
