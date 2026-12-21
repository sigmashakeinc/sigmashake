import {
  type AllowlistEntry,
} from './allowlist-suggest';
import {
  type DomainPattern,
  buildUrlRegex,
  buildCommandUrlRegex,
  domainInputRefusal,
  parseDomainInput,
  ruleIdForDomain,
} from './domain-pattern';
import {
  buildPackageCommandRegex,
  parsePackageInput,
} from './package-pattern';

export interface Candidate {
  id: string;
  entry: AllowlistEntry;
  checked: boolean;
  override: boolean;
  owned?: boolean;
}

export function makeId(): string {
  return Math.random().toString(36).slice(2, 10);
}

export function previewForEntry(entry: AllowlistEntry): string {
  if (entry.kind === 'domain') {
    const p = parseDomainInput(entry.value);
    if (!p) return '(invalid domain)';
    const urlRe = buildUrlRegex(p);
    const cmdRe = buildCommandUrlRegex(p);
    return `URL regex: ${urlRe} | cmd: ${cmdRe}`;
  }
  const p = parsePackageInput(entry.value);
  if (!p.valid) return `(invalid package: ${p.error ?? ''})`;
  const re = buildPackageCommandRegex(p);
  return `cmd regex: ${re}`;
}

export function addDomainCandidate(
  list: Candidate[],
  raw: string,
  override = false,
): {ok: true; next: Candidate[]} | {ok: false; error: string} {
  const trimmed = raw.trim();
  if (!trimmed) {
    return {ok: false, error: 'Invalid domain — try api.example.com or *.example.com'};
  }
  const p = parseDomainInput(trimmed);
  if (!p) {
    return {ok: false, error: domainInputRefusal(trimmed) ?? 'Invalid domain — try api.example.com or *.example.com'};
  }
  const next: Candidate[] = [
    ...list,
    {
      id: makeId(),
      entry: {kind: 'domain', value: p.display, wildcard: p.wildcard},
      checked: true,
      override,
    },
  ];
  return {ok: true, next};
}

export function addPackageCandidate(
  list: Candidate[],
  raw: string,
  override = false,
): {ok: true; next: Candidate[]} | {ok: false; error: string} {
  const trimmed = raw.trim();
  if (!trimmed) {
    return {ok: false, error: 'Invalid package: check format'};
  }
  const p = parsePackageInput(trimmed);
  if (!p.valid) {
    return {ok: false, error: `Invalid package: ${p.error ?? 'check format'}`};
  }
  const next: Candidate[] = [
    ...list,
    {
      id: makeId(),
      entry: {
        kind: 'package',
        value: trimmed,
        ...(p.manager === 'any' ? {} : {manager: p.manager}),
      },
      checked: true,
      override,
    },
  ];
  return {ok: true, next};
}

export function toggleOverrideAt(list: Candidate[], id: string): Candidate[] {
  return list.map(c => (c.id === id ? {...c, override: !c.override} : c));
}

export function toggleOwnedAt(list: Candidate[], id: string): Candidate[] {
  return list.map(c =>
    c.id === id && c.entry.kind === 'domain' ? {...c, owned: !c.owned} : c,
  );
}

export function hasOwnedChecked(list: Candidate[]): boolean {
  return list.some(c => c.checked && c.owned === true);
}

export function withoutOwnedWhenResolving(
  list: Candidate[],
  resolvePendingId?: string,
): Candidate[] {
  if (!resolvePendingId) return list;
  return list.map(c => {
    const {owned: _owned, ...rest} = c;
    return rest;
  });
}

export const OWNED_WILDCARD_REFUSAL =
  'An owned domain must be a bare domain. It covers every subdomain already.';

export const OWNED_OVERRIDE_REFUSAL =
  'An owned domain cannot also be an override entry. Untick one of the two.';

export function ownedBoxShown(c: Candidate, seedPendingId?: string): boolean {
  return c.entry.kind === 'domain' && !seedPendingId;
}

export function previewForCandidate(c: Candidate): string {
  if (c.owned !== true || c.entry.kind !== 'domain') {
    return previewForEntry({...c.entry, override: c.override});
  }
  const refusal = ownedRefusal(c);
  if (refusal !== null) return refusal;
  const host = c.entry.value;
  return `owned, 3 rules: allow ${host} (70) | allow *.${host} (70) | allow a pipe to a shell from ${host} (101)`;
}

export function tierLabelForCandidate(c: Candidate): string {
  if (c.override) return '110';
  return c.owned === true && c.entry.kind === 'domain' ? '70 + 101' : '70';
}

function ownedRefusal(c: Candidate): string | null {
  if (c.owned !== true) return null;
  if (c.entry.wildcard === true) return `${c.entry.value}: ${OWNED_WILDCARD_REFUSAL}`;
  if (c.override) return `${c.entry.value}: ${OWNED_OVERRIDE_REFUSAL}`;
  return null;
}

export function toggleCheckedAt(list: Candidate[], id: string): Candidate[] {
  return list.map(c => (c.id === id ? {...c, checked: !c.checked} : c));
}

export function removeAt(list: Candidate[], id: string): Candidate[] {
  return list.filter(c => c.id !== id);
}

export function entriesFromSuggestions(suggested: AllowlistEntry[]): Candidate[] {
  return suggested.map(e => ({
    id: makeId(),
    entry: e,
    checked: true,
    override: e.override ?? false,
  }));
}

export type BuildBatchResult =
  | {ok: true; body: Record<string, unknown>}
  | {ok: false; error: string};

export function buildBatchBody(
  list: Candidate[],
  resolvePendingId?: string,
): BuildBatchResult {
  const checked = withoutOwnedWhenResolving(list, resolvePendingId).filter(
    c => c.checked,
  );
  if (checked.length === 0) {
    return {ok: false, error: 'Check at least one entry to commit.'};
  }
  for (const c of checked) {
    const refusal = ownedRefusal(c);
    if (refusal !== null) return {ok: false, error: refusal};
  }
  const body: Record<string, unknown> = {
    entries: checked.map(c => {
      const {owned: _seedOwned, ...entry} = c.entry;
      return {...entry, override: c.override, ...(c.owned === true ? {owned: true} : {})};
    }),
  };
  if (resolvePendingId) {
    body['resolve_pending_id'] = resolvePendingId;
  }
  return {ok: true, body};
}

export interface OwnedRowLike {
  ruleId: string;
  display: string;
  owned?: boolean;
  rules?: string[];
}

export function ownedRuleIds(row: OwnedRowLike): string[] {
  return row.owned === true && row.rules && row.rules.length > 0
    ? row.rules
    : [row.ruleId];
}

export function collapseOwnedRows<T extends OwnedRowLike>(rows: T[]): T[] {
  const at = new Map<string, number>();
  const out: T[] = [];
  for (const row of rows) {
    if (row.owned !== true) {
      out.push(row);
      continue;
    }
    const key = ownedRuleIds(row).join(',');
    const seen = at.get(key);
    if (seen === undefined) {
      at.set(key, out.length);
      out.push(row);
    } else if (row.ruleId === ownedRuleIds(row)[0]) {
      out[seen] = row;
    }
  }
  return out;
}

export function ownedRemoveNote(row: OwnedRowLike): string {
  const ids = ownedRuleIds(row);
  return `Owned domain: Delete removes all ${ids.length} rules (${ids.join(', ')}).`;
}

export function ownedDeleteLabel(row: OwnedRowLike): string | undefined {
  return row.owned === true
    ? `Delete owned domain ${row.display} (all ${ownedRuleIds(row).length} rules)`
    : undefined;
}

export function pruneAfterCommit(
  list: Candidate[],
  checkedIds: string[],
  errorIndices: Set<number>,
): Candidate[] {
  return list.filter(c => {
    const idx = checkedIds.indexOf(c.id);
    if (idx === -1) return true;
    return errorIndices.has(idx);
  });
}

export function pruneAfterResults(
  list: Candidate[],
  checked: Candidate[],
  results: Array<{status: string}>,
): Candidate[] {
  const errorIndices = new Set<number>();
  results.forEach((r, i) => {
    if (r.status === 'error') errorIndices.add(i);
  });
  return pruneAfterCommit(list, checked.map(c => c.id), errorIndices);
}

export interface WireEntryLike {
  kind: 'domain' | 'package';
  value: string;
  manager?: string;
  wildcard: boolean;
  override: boolean;
}

export function buildModifyBody(entry: WireEntryLike, newOverride: boolean): Record<string, unknown> {
  return {
    entries: [
      {
        kind: entry.kind,
        value: entry.value,
        manager: entry.manager,
        wildcard: entry.wildcard,
        override: newOverride,
      },
    ],
  };
}

export interface DomainRowLike {
  ruleId: string;
  domain: string;
  override: boolean;
}

export function isAlreadyAllowed(
  rows: DomainRowLike[],
  p: DomainPattern,
  override: boolean,
): boolean {
  const ruleId = ruleIdForDomain(p);
  return rows.some(
    r => (r.domain === p.display || r.ruleId === ruleId) && r.override === override,
  );
}

export interface BatchResultLike {
  status: string;
  error?: string;
  synced?: boolean;
  warning?: string;
  rules?: string[];
}

export const OWNED_RULE_COUNT = 3;

export const OWNED_PLAIN_WRITTEN_TEXT =
  'not set as owned: this server ignored the owned flag and wrote a plain allow rule for this domain, not the 3 owned rules.';

export function ownedWrongCountText(res: BatchResultLike): string {
  const n = res.rules?.length ?? 0;
  return `not set as owned: this server wrote ${n} rule${n === 1 ? '' : 's'}, not the 3 owned rules. Check the allowlist.`;
}

export function ownedNotSetText(res: BatchResultLike): string {
  return Array.isArray(res.rules) && res.rules.length > 0
    ? ownedWrongCountText(res)
    : OWNED_PLAIN_WRITTEN_TEXT;
}

export function batchHeaders(
  list: Candidate[],
  resolvePendingId?: string,
): Record<string, string> {
  return {
    'Content-Type': 'application/json',
    ...(hasOwnedChecked(withoutOwnedWhenResolving(list, resolvePendingId))
      ? {'X-SSG-Human-Confirm': '1'}
      : {}),
  };
}

export function applyOwnedCheck<R extends BatchResultLike>(results: R[], checked: Candidate[]): R[] {
  return results.map((r, i) =>
    ownedNotSet(r, checked[i]?.owned === true)
      ? ({...r, status: 'error', error: ownedNotSetText(r)} as R)
      : r,
  );
}

export function ownedNotSet(res: BatchResultLike | undefined, wasOwned: boolean): boolean {
  if (!wasOwned || !res || res.status === 'error') return false;
  return !Array.isArray(res.rules) || res.rules.length !== OWNED_RULE_COUNT;
}

export function batchResultProblem(res: BatchResultLike | undefined): string | null {
  if (!res) return 'The server returned no result.';
  if (res.status === 'error') return res.error || 'The server refused the entry.';
  if (res.synced === false) return res.warning || 'The rule is saved but not active yet.';
  return null;
}

export async function httpFailureText(res: {
  status: number;
  text?: () => Promise<string>;
}): Promise<string> {
  let detail = '';
  try {
    detail = ((await res.text?.()) ?? '').trim();
    if (detail.startsWith('{')) {
      const parsed = JSON.parse(detail) as {error?: unknown};
      if (typeof parsed.error === 'string') detail = parsed.error;
    }
  } catch {
  }
  return detail ? `HTTP ${res.status}: ${detail}` : `HTTP ${res.status}`;
}

export function listLoadNote(
  loaded: boolean,
  error: string | null,
): string | null {
  if (error) {
    return loaded
      ? `Could not refresh the list (${error}) - showing the last known entries.`
      : `Could not load the list: ${error}`;
  }
  return loaded ? null : 'Loading...';
}

export interface FetchSnapshot {
  loaded: boolean;
  error: string | null;
}

export const NO_DOMAINS_TEXT = 'No network domains are auto-allowed yet.';

export function domainListView(
  rules: FetchSnapshot,
  allowlist: FetchSnapshot,
  rowCount: number,
): {note: string | null; empty: string | null} {
  const loaded = rules.loaded && allowlist.loaded;
  const note = listLoadNote(loaded, rules.error ?? allowlist.error);
  if (rowCount > 0) return {note, empty: null};
  return {note, empty: loaded ? NO_DOMAINS_TEXT : note};
}
