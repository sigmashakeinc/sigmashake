import type {ReactElement} from 'react';
import {formatSeconds} from './format';
import {shortTerm} from './GateSessionsPanel';
import {NO_SESSION_NAMES, type SessionNames} from './sessionNames';
import {
  laneTrafficRows,
  trafficEta,
  trafficMinutes,
  trafficStateText,
  type LaneTrafficRow,
  type SessionTrafficMap,
  type TrafficLane,
} from './sessionTraffic';

export const LANE_TITLE: Readonly<Record<TrafficLane, string>> = {
  build: 'Build',
  test: 'Test',
  push: 'Push',
};

export function lanePanelLabel(lane: TrafficLane): string {
  return `${LANE_TITLE[lane]} lane sessions`;
}

export function laneEmptyText(traffic: SessionTrafficMap): string {
  return traffic.size === 0 ? 'No session data.' : 'No session in this lane.';
}

function Row({
  row,
  names,
  paneNames,
}: {
  row: LaneTrafficRow;
  names: SessionNames;
  paneNames: SessionNames;
}): ReactElement {
  const t = row.traffic;
  const pane = paneNames.get(row.id);
  return (
    <tr data-state={t.state}>
      <th
        scope="row"
        className="hs-label"
        data-session-id={row.id}
        title={names.has(row.id) ? undefined : row.id}
      >
        <span className="hs-name">{names.get(row.id) ?? shortTerm(row.id)}</span>
        {pane === undefined ? null : (
          <>
            <span className="hs-sep">, </span>
            <span className="hs-pane">{pane}</span>
          </>
        )}
      </th>
      <td data-state={t.state}>{trafficStateText(t)}</td>
      <td>{trafficEta(t) ?? 'n/a'}</td>
      <td title={formatSeconds(t.sinceSec)}>{trafficMinutes(t.sinceSec)}</td>
    </tr>
  );
}

export function LaneTrafficPanel({
  lane,
  traffic,
  names,
  paneNames = NO_SESSION_NAMES,
}: {
  lane: TrafficLane;
  traffic: SessionTrafficMap;
  names: SessionNames;
  paneNames?: SessionNames;
}): ReactElement {
  const rows = laneTrafficRows(traffic, lane);
  const head = `${LANE_TITLE[lane]} lane`;
  return (
    <section className="hs-group" data-lane={lane}>
      <h3 className="hs-group-title">
        {head}
        {rows.length === 0 ? null : (
          <span className="hs-group-count"> {rows.length} in traffic</span>
        )}
      </h3>
      {rows.length === 0 ? (
        <p className="hs-empty">{laneEmptyText(traffic)}</p>
      ) : (
        <table className="hs-table">
          <caption className="hs-caption">{lanePanelLabel(lane)}</caption>
          <thead>
            <tr>
              <th scope="col">Session</th>
              <th scope="col">State</th>
              <th scope="col">ETA</th>
              <th scope="col">Time in state</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(r => (
              <Row key={r.id} row={r} names={names} paneNames={paneNames} />
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
