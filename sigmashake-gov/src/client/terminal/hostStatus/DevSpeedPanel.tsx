import type {ReactElement} from 'react';
import type {DevSpeed, DevSpeedPoint} from './devSpeed';
import {
  NA,
  formatCount,
  formatMs,
  formatPerHour,
  formatRatio,
  formatSeconds,
  formatWindow,
} from './format';

export const DEV_SPEED_NO_DATA = 'Dev speed: no data';

const TREND_W = 120;
const TREND_H = 28;
const TREND_PAD = 2;

export interface TrendStats {
  min: number;
  median: number;
  max: number;
}

export function trendStats(values: readonly number[]): TrendStats | null {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  const lo = sorted[0];
  const hi = sorted[sorted.length - 1];
  const a = sorted[mid];
  const b = sorted[mid - 1];
  if (lo === undefined || hi === undefined || a === undefined) return null;
  const median =
    sorted.length % 2 === 1 || b === undefined ? a : (a + b) / 2;
  return {min: lo, median, max: hi};
}

export function trendPoints(points: readonly DevSpeedPoint[]): string {
  const values = points.flatMap(p => (p.waitP95Ms === null ? [] : [p.waitP95Ms]));
  const stats = trendStats(values);
  if (stats === null) return '';
  const span = stats.max - stats.min;
  const step = points.length > 1 ? (TREND_W - 2 * TREND_PAD) / (points.length - 1) : 0;
  return points
    .flatMap((p, i) => {
      if (p.waitP95Ms === null) return [];
      const x = TREND_PAD + i * step;
      const y =
        span === 0
          ? TREND_H / 2
          : TREND_H - TREND_PAD - ((p.waitP95Ms - stats.min) / span) * (TREND_H - 2 * TREND_PAD);
      return [`${x.toFixed(1)},${y.toFixed(1)}`];
    })
    .join(' ');
}

function TrendLine({trend}: {trend: readonly DevSpeedPoint[]}): ReactElement {
  const values = trend.flatMap(p => (p.waitP95Ms === null ? [] : [p.waitP95Ms]));
  const stats = trendStats(values);
  if (stats === null || values.length < 2) {
    return <p className="hs-empty">Not enough trend points.</p>;
  }
  const label = `Wait p95 trend over ${values.length} points: min ${formatMs(stats.min)}, median ${formatMs(stats.median)}, max ${formatMs(stats.max)}`;
  return (
    <svg
      className="hs-trend"
      role="img"
      aria-label={label}
      viewBox={`0 0 ${TREND_W} ${TREND_H}`}
      width={TREND_W}
      height={TREND_H}
    >
      <title>{label}</title>
      <polyline
        points={trendPoints(trend)}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinejoin="round"
        strokeLinecap="round"
      />
    </svg>
  );
}

function snapshotAge(generatedAt: string, now: number): string {
  const at = Date.parse(generatedAt);
  return Number.isFinite(at) ? formatSeconds((now - at) / 1000) : NA;
}

export function DevSpeedPanel({
  data,
  now,
}: {
  data: DevSpeed | null;
  now: number;
}): ReactElement {
  if (data === null) {
    return (
      <>
        <p className="hs-empty">{DEV_SPEED_NO_DATA}</p>
        <p className="hs-note">The dev-speed request failed.</p>
      </>
    );
  }
  if (!data.available) {
    return (
      <>
        <p className="hs-empty">{DEV_SPEED_NO_DATA}</p>
        <p className="hs-note">
          Reason: {data.reason === '' ? 'no reason given' : data.reason}
        </p>
      </>
    );
  }
  return (
    <>
      <p className="hs-summary">
        {`last ${formatWindow(data.windowSec)}, ${formatCount(data.all.jobs)} jobs`}
      </p>
      <p className="hs-note">
        Data age: {snapshotAge(data.generatedAt, now)}
      </p>
      {data.stale ? (
        <p className="hs-note" data-stale="true">
          Stale: traffic did not answer. The last good value is{' '}
          {formatSeconds(data.ageSec)} old.
        </p>
      ) : null}
      <p className="hs-summary">
        {`All gates: wait p50 ${formatMs(data.all.waitP50Ms)}, p95 ${formatMs(data.all.waitP95Ms)}; run p50 ${formatMs(data.all.runP50Ms)}, p95 ${formatMs(data.all.runP95Ms)}; ${formatPerHour(data.all.perHour)}`}
      </p>
      <table className="hs-table">
        <caption className="hs-caption">Gate wait and run time</caption>
        <thead>
          <tr>
            <th scope="col">Gate</th>
            <th scope="col">Jobs</th>
            <th scope="col">Wait p50</th>
            <th scope="col">Wait p95</th>
            <th scope="col">Run p50</th>
            <th scope="col">Run p95</th>
            <th scope="col">Fail rate</th>
            <th scope="col">Jobs/h</th>
          </tr>
        </thead>
        <tbody>
          {data.gates.map(g => (
            <tr key={g.gate} data-gate={g.gate}>
              <th scope="row">{g.gate}</th>
              <td>{formatCount(g.jobs)}</td>
              <td>{formatMs(g.waitP50Ms)}</td>
              <td>{formatMs(g.waitP95Ms)}</td>
              <td>{formatMs(g.runP50Ms)}</td>
              <td>{formatMs(g.runP95Ms)}</td>
              <td>{formatRatio(g.failRate)}</td>
              <td>{formatPerHour(g.perHour)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <TrendLine trend={data.trend} />
    </>
  );
}
