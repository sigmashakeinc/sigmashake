import {fetchLocalSessions} from '../../mono/tracker';

export const SESSION_NAMES_POLL_MS = 15_000;

const PLACEHOLDER_TITLE = 'Terminal';

export type SessionNames = ReadonlyMap<string, string>;

export const NO_SESSION_NAMES: SessionNames = new Map();

export function namesFromTitles(
  sessions: readonly {id: string; title: string}[],
): SessionNames {
  const out = new Map<string, string>();
  for (const s of sessions) {
    const title = s.title.trim();
    if (title !== '' && title !== PLACEHOLDER_TITLE) out.set(s.id, title);
  }
  return out;
}

export async function fetchSessionNames(
  signal?: AbortSignal,
  fetchImpl: typeof fetch = fetch,
): Promise<SessionNames> {
  const result = await fetchLocalSessions(fetchImpl, signal);
  return result.ok ? namesFromTitles(result.sessions) : NO_SESSION_NAMES;
}

export function mergeSessionNames(panes: SessionNames, listed: SessionNames): SessionNames {
  const out = new Map(listed);
  for (const [id, title] of panes) out.set(id, title);
  return out;
}
