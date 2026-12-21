export function rangeFillPercent(min: number, max: number, value: number): number {
  if (!Number.isFinite(min) || !Number.isFinite(max) || !Number.isFinite(value)) return 0;
  if (max <= min) return 0;
  const pct = ((value - min) / (max - min)) * 100;
  return Math.min(100, Math.max(0, pct));
}

export function syncRangeFill(container: HTMLElement | null): void {
  if (container === null) return;
  for (const input of container.querySelectorAll<HTMLInputElement>("input.term-set-range")) {
    const min = input.min === "" ? 0 : Number(input.min);
    const max = input.max === "" ? 100 : Number(input.max);
    const pct = rangeFillPercent(min, max, Number(input.value));
    input.style.setProperty("--term-range-pct", `${pct}%`);
  }
}
