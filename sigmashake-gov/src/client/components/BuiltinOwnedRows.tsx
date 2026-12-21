import {Badge} from './ui/badge';

export interface BuiltinRow {
  domain: string;
  enabled: boolean;
}

export function decodeBuiltinRows(body: unknown): BuiltinRow[] {
  const raw = (body as {builtin?: unknown} | null)?.builtin;
  if (!Array.isArray(raw)) return [];
  const rows: BuiltinRow[] = [];
  for (const e of raw as unknown[]) {
    const r = e as {domain?: unknown; source?: unknown; enabled?: unknown} | null;
    if (typeof r?.domain !== 'string' || r.domain === '') continue;
    rows.push({domain: r.domain, enabled: r.enabled === true});
  }
  return rows;
}

export const BUILTIN_NOTE =
  'Built into ssg. Turn off with [network] builtin_owned = false in config.toml.';

export function BuiltinOwnedRows({rows}: {rows: BuiltinRow[]}) {
  if (rows.length === 0) return null;
  return (
    <ul
      aria-label="Built-in domains"
      data-testid="builtin-owned"
      className="m-0 mb-2 list-none space-y-1 p-0"
    >
      {rows.map(r => (
        <li key={r.domain} className="text-xs">
          <span className="font-mono">{r.domain}</span>
          <span className="font-mono text-[var(--ds-text-muted)]">
            {' '}
            and subdomains
          </span>{' '}
          <Badge>built-in</Badge>
          {!r.enabled && (
            <span className="ml-2 text-[var(--ds-text-muted)]">(turned off)</span>
          )}
          <div className="text-[var(--ds-text-muted)]">{BUILTIN_NOTE}</div>
        </li>
      ))}
    </ul>
  );
}
