import type {ReactElement} from 'react';
import {usePaneNames, usePaneTitles} from '../paneTitles';
import {formatSeconds} from './format';
import {isRecord, numOrNull} from './parseUtil';
import {NO_SESSION_NAMES, type SessionNames} from './sessionNames';

export interface GateSession {
  role: 'holder' | 'waiter';
  label: string;
  term: string;
  pid: number | null;
  seconds: number | null;
  venue: string;
}

export interface GateSessionsGroup {
  name: string;
  offline: boolean;
  stale: boolean;
  ageSec: number;
  sessions: readonly GateSession[];
}

function parseSession(v: unknown): GateSession | null {
  if (!isRecord(v)) return null;
  if (v.role !== 'holder' && v.role !== 'waiter') return null;
  return {
    role: v.role,
    label: typeof v.label === 'string' ? v.label : '',
    term: typeof v.term === 'string' ? v.term : '',
    pid: numOrNull(v.pid),
    seconds: numOrNull(v.seconds),
    venue: typeof v.venue === 'string' ? v.venue : '',
  };
}

export function parseGateSessions(v: unknown): GateSession[] {
  return Array.isArray(v)
    ? v.flatMap(x => {
        const s = parseSession(x);
        return s === null ? [] : [s];
      })
    : [];
}

const SHORT_TERM = 8;

export function shortTerm(term: string): string {
  return term.length > SHORT_TERM ? term.slice(0, SHORT_TERM) : term;
}

function counts(sessions: readonly GateSession[]): string {
  const holds = sessions.filter(s => s.role === 'holder').length;
  return `${holds} holding, ${sessions.length - holds} waiting`;
}

export function sharedTitleSeconds(
  groups: readonly GateSessionsGroup[],
  names: SessionNames,
  paneNames: SessionNames,
): ReadonlyMap<string, string> {
  const byTitle = new Map<string, Set<string>>();
  for (const g of groups) {
    for (const s of g.sessions) {
      const title = names.get(s.term);
      if (title === undefined) continue;
      const ids = byTitle.get(title) ?? new Set<string>();
      ids.add(s.term);
      byTitle.set(title, ids);
    }
  }
  const out = new Map<string, string>();
  for (const ids of byTitle.values()) {
    if (ids.size < 2) continue;
    const list = [...ids].sort();
    const position = (i: number): string => `pane ${i + 1}`;
    const paneText = (id: string, i: number): string =>
      (paneNames.get(id) ?? '').trim() || position(i);
    const distinct = new Set(list.map(paneText)).size === list.length;
    list.forEach((id, i) => out.set(id, distinct ? paneText(id, i) : position(i)));
  }
  return out;
}

function SessionLabel({
  session,
  title,
  second,
}: {
  session: GateSession;
  title: string | undefined;
  second: string | undefined;
}): ReactElement {
  const name = title ?? session.label;
  if (second === undefined) return <>{name}</>;
  return (
    <>
      <span className="hs-name">{name}</span>
      <span className="hs-sep">, </span>
      <span className="hs-pane">{second}</span>
    </>
  );
}

function TermCell({term, titled}: {term: string; titled: boolean}): ReactElement {
  if (titled) return <td />;
  return (
    <td title={term}>
      <code>{shortTerm(term)}</code>
    </td>
  );
}

function SessionRow({
  session,
  title,
  second,
}: {
  session: GateSession;
  title: string | undefined;
  second: string | undefined;
}): ReactElement {
  return (
    <tr>
      <td data-role={session.role}>{session.role === 'holder' ? 'Holds' : 'Waits'}</td>
      <td className="hs-label">
        <SessionLabel session={session} title={title} second={second} />
      </td>
      <TermCell term={session.term} titled={title !== undefined} />
      <td>{formatSeconds(session.seconds)}</td>
      <td>{session.venue}</td>
    </tr>
  );
}

function SessionsTable({
  group,
  head,
  names,
  seconds,
}: {
  group: GateSessionsGroup;
  head: string;
  names: SessionNames;
  seconds: ReadonlyMap<string, string>;
}): ReactElement {
  return (
    <table className="hs-table">
      <caption className="hs-caption">{`${head} sessions`}</caption>
      <thead>
        <tr>
          <th scope="col">Role</th>
          <th scope="col">Session</th>
          <th scope="col">Term</th>
          <th scope="col">Time</th>
          <th scope="col">Venue</th>
        </tr>
      </thead>
      <tbody>
        {group.sessions.map((s, i) => (
          <SessionRow
            key={`${s.role}#${s.term}#${s.pid ?? ''}#${i}`}
            session={s}
            title={names.get(s.term)}
            second={seconds.get(s.term)}
          />
        ))}
      </tbody>
    </table>
  );
}

function GroupBody({
  group,
  head,
  names,
  seconds,
}: {
  group: GateSessionsGroup;
  head: string;
  names: SessionNames;
  seconds: ReadonlyMap<string, string>;
}): ReactElement {
  if (group.offline) return <p className="hs-empty">Gate offline.</p>;
  if (group.sessions.length === 0) {
    return <p className="hs-empty">No session holds or waits on this gate.</p>;
  }
  return <SessionsTable group={group} head={head} names={names} seconds={seconds} />;
}

function GroupView({
  group,
  names,
  seconds,
}: {
  group: GateSessionsGroup;
  names: SessionNames;
  seconds: ReadonlyMap<string, string>;
}): ReactElement {
  const head = `${group.name} gate`;
  return (
    <section className="hs-group" data-gate={group.name.toLowerCase()}>
      <h3 className="hs-group-title">
        {head}
        {group.offline ? null : (
          <span className="hs-group-count"> {counts(group.sessions)}</span>
        )}
      </h3>
      {group.stale ? (
        <p className="hs-note">
          Stale: last good value, {formatSeconds(group.ageSec)} old.
        </p>
      ) : null}
      <GroupBody group={group} head={head} names={names} seconds={seconds} />
    </section>
  );
}

export function GateSessionsPanel({
  groups,
  names = NO_SESSION_NAMES,
  paneNames = NO_SESSION_NAMES,
}: {
  groups: readonly GateSessionsGroup[];
  names?: SessionNames;
  paneNames?: SessionNames;
}): ReactElement {
  const seconds = sharedTitleSeconds(groups, names, paneNames);
  return (
    <>
      {groups.map(g => (
        <GroupView key={g.name} group={g} names={names} seconds={seconds} />
      ))}
    </>
  );
}

export function GateSessionsNamed({
  groups,
}: {
  groups: readonly GateSessionsGroup[];
}): ReactElement {
  const names = usePaneTitles();
  const paneNames = usePaneNames();
  return <GateSessionsPanel groups={groups} names={names} paneNames={paneNames} />;
}
