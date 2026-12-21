import {Badge} from './ui/badge';

export interface InvalidRule {
  file: string;
  line: number;
  col: number;
  ruleId: string;
  code: string;
  message: string;
  hint: string;
}

function text(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function num(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

export function decodeInvalidRules(body: unknown): InvalidRule[] {
  const raw = (body as {invalid?: unknown} | null)?.invalid;
  if (!Array.isArray(raw)) return [];
  return raw
    .filter((e): e is Record<string, unknown> => typeof e === 'object' && e !== null)
    .map(e => ({
      file: text(e['file']),
      line: num(e['line']),
      col: num(e['col']),
      ruleId: text(e['ruleId']),
      code: text(e['code']),
      message: text(e['message']),
      hint: text(e['hint']),
    }));
}

export function invalidPlace(r: InvalidRule): string {
  return r.line > 0 ? `${r.file}:${r.line}:${r.col}` : r.file;
}

export function InvalidRulesList({rules}: {rules: InvalidRule[]}) {
  if (rules.length === 0) return null;
  return (
    <section
      aria-label="Skipped rules"
      data-testid="invalid-rules"
      className="rounded-sm border border-[var(--ds-line-faint)] bg-[var(--ds-bg-surface)]/60 p-3"
    >
      <h2 className="flex items-center gap-2 text-sm font-semibold">
        Skipped rules <Badge>{rules.length} skipped</Badge>
      </h2>
      <p className="mt-1 mb-2 text-xs text-[var(--ds-text-muted)]">
        These rules are not loaded. The other rules still work. Fix the rule and
        save the file.
      </p>
      <ul className="m-0 list-none space-y-2 p-0">
        {rules.map((r, i) => (
          <li key={`${r.file}:${r.line}:${r.ruleId}:${i}`} className="text-xs">
            <div className="font-mono">
              {invalidPlace(r)}
              {r.ruleId && <> · rule {r.ruleId}</>}
              {r.code && <> · {r.code}</>}
            </div>
            <div>{r.message}</div>
            {r.hint && (
              <div className="text-[var(--ds-text-muted)]">Hint: {r.hint}</div>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
