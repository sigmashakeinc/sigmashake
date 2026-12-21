import type {ReactElement} from 'react';
import {NA, formatCount, formatSeconds} from './format';
import {
  SCION_PLUGIN_HREF,
  SCION_RECENT_SHOWN,
  healthWord,
  mmss,
  resultGlyph,
  resultWord,
  secText,
  truncateErr,
  type ScionActive,
  type ScionDaemon,
  type ScionRecent,
  type ScionStatus,
  type ScionView,
  type ScionWindow,
} from './scion';

function daemonText(d: ScionDaemon): string {
  const state = d.up === null ? NA : d.up ? 'up' : 'down';
  const where = [d.version, d.addr].filter(s => s !== '').join(', ');
  return where === '' ? state : `${state} (${where})`;
}

function windowLabel(w: ScionWindow): string {
  return w.hours === null ? 'Window' : `Last ${w.hours} h`;
}

function relativeEnd(end: string, now: number): string {
  const at = Date.parse(end);
  return Number.isFinite(at) ? `${formatSeconds(Math.max(0, (now - at) / 1000))} ago` : NA;
}

function ActiveTable({active}: {active: readonly ScionActive[]}): ReactElement {
  if (active.length === 0) return <p className="hs-note">No land in progress.</p>;
  return (
    <table className="hs-table">
      <caption className="hs-caption">Lands in progress</caption>
      <thead>
        <tr>
          <th scope="col">Change</th>
          <th scope="col">Phase</th>
          <th scope="col">Elapsed</th>
        </tr>
      </thead>
      <tbody>
        {active.map((a, i) => (
          <tr key={`${a.change}-${i}`} data-change={a.change}>
            <th scope="row">{a.change}</th>
            <td>{a.phase === '' ? NA : a.phase}</td>
            <td>{mmss(a.elapsedS)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function RecentRow({row, now}: {row: ScionRecent; now: number}): ReactElement {
  return (
    <tr data-result={row.result}>
      <td>
        <span aria-hidden="true">{resultGlyph(row.result)}</span> {resultWord(row.result)}
      </td>
      <th scope="row">{row.change}</th>
      <td>{secText(row.totalMs)}</td>
      <td>{relativeEnd(row.end, now)}</td>
      <td>
        {row.err === '' ? null : (
          <span className="hs-err" title={row.err}>
            {truncateErr(row.err)}
          </span>
        )}
      </td>
    </tr>
  );
}

function RecentTable({recent, now}: {recent: readonly ScionRecent[]; now: number}): ReactElement {
  const shown = recent.slice(0, SCION_RECENT_SHOWN);
  if (shown.length === 0) return <p className="hs-note">No recent lands.</p>;
  return (
    <table className="hs-table">
      <caption className="hs-caption">Last {SCION_RECENT_SHOWN} lands</caption>
      <thead>
        <tr>
          <th scope="col">Result</th>
          <th scope="col">Change</th>
          <th scope="col">Total</th>
          <th scope="col">Ended</th>
          <th scope="col">Error</th>
        </tr>
      </thead>
      <tbody>
        {shown.map((r, i) => (
          <RecentRow key={`${r.change}-${r.end}-${i}`} row={r} now={now} />
        ))}
      </tbody>
    </table>
  );
}

function WindowTiles({w}: {w: ScionWindow}): ReactElement {
  const tiles: Array<[string, number | null]> = [
    ['Landed', w.landed],
    ['Failed', w.failed],
    ['Conflict', w.conflict],
    ['Deferred', w.deferred],
  ];
  return (
    <>
      <p className="hs-summary">{`${windowLabel(w)}. p50 ${secText(w.p50Ms)}, p95 ${secText(w.p95Ms)}.`}</p>
      <dl className="hs-tiles">
        {tiles.map(([label, value]) => (
          <div className="hs-tile" key={label} data-tile={label.toLowerCase()}>
            <dt>{label}</dt>
            <dd>{formatCount(value)}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}

function LastFailure({row, now}: {row: ScionRecent; now: number}): ReactElement {
  return (
    <section className="hs-error" aria-label="Last failure">
      <p className="hs-summary">
        <span aria-hidden="true">{resultGlyph(row.result)}</span>
        {` Last failure: ${resultWord(row.result)}, ${row.change}, ended ${relativeEnd(row.end, now)}`}
      </p>
      {row.err === '' ? null : (
        <p className="hs-note">
          <span className="hs-err" title={row.err}>
            {truncateErr(row.err)}
          </span>
        </p>
      )}
    </section>
  );
}

function StatusBody({s, now}: {s: ScionStatus; now: number}): ReactElement {
  return (
    <>
      <p className="hs-summary">{`Health: ${healthWord(s.health)}. Daemon: ${daemonText(s.daemon)}.`}</p>
      {s.reasons.length === 0 ? null : (
        <ul className="hs-reasons">
          {s.reasons.map((r, i) => (
            <li key={`${i}-${r}`}>{r}</li>
          ))}
        </ul>
      )}
      <ActiveTable active={s.active} />
      <p className="hs-summary">
        {`Queue: ${formatCount(s.queue.depth)} queued, oldest wait ${formatSeconds(s.queue.oldestWaitS)}`}
      </p>
      <WindowTiles w={s.window} />
      {s.lastFailure === null ? null : <LastFailure row={s.lastFailure} now={now} />}
      <RecentTable recent={s.recent} now={now} />
    </>
  );
}

export function ScionPanel({data, now}: {data: ScionView | null; now: number}): ReactElement {
  const link = (
    <p className="hs-note">
      <a className="hs-link" href={SCION_PLUGIN_HREF}>
        Open scion plugin
      </a>
    </p>
  );
  if (data === null) {
    return (
      <>
        <p className="hs-empty">scion: request failed</p>
        {link}
      </>
    );
  }
  if (data.available === false) {
    return (
      <>
        <p className="hs-empty">scion: unavailable</p>
        <p className="hs-note">Reason: {data.reason === '' ? 'no reason given' : data.reason}</p>
        {link}
      </>
    );
  }
  return (
    <>
      <StatusBody s={data.status} now={now} />
      {link}
    </>
  );
}
