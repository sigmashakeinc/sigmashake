import type {ReactElement} from 'react';
import type {DiskCleanupApi} from './diskCleanup';
import {DiskCleanupSection} from './DiskCleanupSection';
import {gbText, pctText} from './format';

export interface DiskVolume {
  path: string;
  usedPct: number;
  freeBytes: number;
  totalBytes: number;
}

export function DiskPanel({
  volumes,
  cleanupApi,
}: {
  volumes: readonly DiskVolume[];
  cleanupApi?: DiskCleanupApi;
}): ReactElement {
  return (
    <>
      <VolumeTable volumes={volumes} />
      <DiskCleanupSection {...(cleanupApi === undefined ? {} : {api: cleanupApi})} />
    </>
  );
}

function VolumeTable({
  volumes,
}: {
  volumes: readonly DiskVolume[];
}): ReactElement {
  if (volumes.length === 0) {
    return <p className="hs-empty">No volume data.</p>;
  }
  return (
    <table className="hs-table">
      <caption className="hs-caption">
        Volumes, fullest first ({volumes.length})
      </caption>
      <thead>
        <tr>
          <th scope="col">Path</th>
          <th scope="col">Used</th>
          <th scope="col">Free</th>
          <th scope="col">Total</th>
        </tr>
      </thead>
      <tbody>
        {volumes.map((v, i) => (
          <tr key={`${v.path}#${i}`}>
            <th scope="row" className="hs-path">
              {v.path}
            </th>
            <td>{pctText(v.usedPct)}</td>
            <td>{gbText(v.freeBytes)} GB</td>
            <td>{gbText(v.totalBytes)} GB</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
