export function isDevBuild(version: string): boolean {
  const v = version.trim().replace(/^v/i, '');
  if (v === '') return false;
  return /^0\.0\.0(?:[-+.]|$)/.test(v) || /(?:^|[-+.])dev(?:$|[-+.\d])/i.test(v);
}

interface ParsedVersion {
  core: [number, number, number];
  pre: string;
}

function parseVersion(version: string): ParsedVersion | null {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+.*)?$/.exec(
    version.trim(),
  );
  if (!m) return null;
  return {core: [Number(m[1]), Number(m[2]), Number(m[3])], pre: m[4] ?? ''};
}

export function isNewerVersion(latest: string, running: string): boolean | null {
  const a = parseVersion(latest);
  const b = parseVersion(running);
  if (!a || !b) return null;
  for (let i = 0; i < 3; i++) {
    if (a.core[i]! !== b.core[i]!) return a.core[i]! > b.core[i]!;
  }
  if (a.pre === b.pre) return false;
  if (a.pre === '') return true;
  if (b.pre === '') return false;
  return a.pre > b.pre;
}

export function canOfferUpdate(
  daemonSaysAvailable: boolean,
  running: string,
  latest: string,
): boolean {
  if (!daemonSaysAvailable) return false;
  if (isDevBuild(running)) return false;
  if (running === '' || latest === '') return true;
  return isNewerVersion(latest, running) !== false;
}
