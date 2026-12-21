export interface BootState {
  booting: boolean;
  bootError: unknown;
  muxState: unknown;
}

export function bootDone({ booting, bootError, muxState }: BootState): boolean {
  return !bootError && !booting && Boolean(muxState);
}

function nothing(): void {
}

export function bootSafeOpen(open: () => void, boot: BootState): () => void {
  return bootDone(boot) ? open : nothing;
}
