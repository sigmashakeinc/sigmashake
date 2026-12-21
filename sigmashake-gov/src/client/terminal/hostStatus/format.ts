export const NA = 'n/a';

function finite(n: number | null | undefined): n is number {
  return typeof n === 'number' && Number.isFinite(n);
}

export function formatSeconds(sec: number | null | undefined): string {
  if (!finite(sec)) return NA;
  const s = Math.max(0, Math.round(sec));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} m ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} m`;
}

export function formatMs(ms: number | null | undefined): string {
  if (!finite(ms)) return NA;
  const v = Math.max(0, ms);
  if (v < 1000) return `${Math.round(v)} ms`;
  if (v < 60_000) return `${(v / 1000).toFixed(1)} s`;
  return formatSeconds(v / 1000);
}

export function pctText(pct: number): string {
  return `${Math.round(pct)}%`;
}

export function formatRatio(ratio: number | null | undefined): string {
  return finite(ratio) ? `${(ratio * 100).toFixed(1)}%` : NA;
}

export function formatPerHour(n: number | null | undefined): string {
  return finite(n) ? `${n.toFixed(1)} /h` : NA;
}

export function formatCount(n: number | null | undefined): string {
  return finite(n) ? String(Math.round(n)) : NA;
}

export function gbText(bytes: number): string {
  const gb = bytes / 1e9;
  return gb < 10 ? gb.toFixed(1) : String(Math.round(gb));
}

export function formatWindow(sec: number | null | undefined): string {
  if (!finite(sec) || sec <= 0) return NA;
  const s = Math.round(sec);
  if (s % 3600 === 0) return `${s / 3600} h`;
  if (s % 60 === 0) return `${s / 60} min`;
  return `${s} s`;
}
