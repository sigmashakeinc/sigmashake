export interface LazyXtermOpen {
  request(active: boolean): boolean;
  readonly opened: boolean;
  dispose(): void;
}

export function createLazyXtermOpen(open: () => void): LazyXtermOpen {
  let opened = false;
  let disposed = false;
  return {
    request(active: boolean): boolean {
      if (!active || opened || disposed) return false;
      opened = true;
      try {
        open();
      } catch (error) {
        opened = false;
        throw error;
      }
      return true;
    },
    get opened(): boolean {
      return opened;
    },
    dispose(): void {
      disposed = true;
    },
  };
}

export interface PaneOpenOptions {
  open: () => void;
  afterOpen: () => void;
  onFailure: (error: unknown) => void;
}

export interface PaneOpen {
  request(active: boolean): boolean;
  dispose(): void;
}

export function createPaneOpen(options: PaneOpenOptions): PaneOpen {
  const gate = createLazyXtermOpen(options.open);
  let failed = false;
  return {
    request(active: boolean): boolean {
      if (failed) return false;
      let opened: boolean;
      try {
        opened = gate.request(active);
      } catch (error) {
        failed = true;
        options.onFailure(error);
        return false;
      }
      if (!opened) return false;
      options.afterOpen();
      return true;
    },
    dispose(): void {
      gate.dispose();
    },
  };
}

export const OPEN_ATTEMPT_LIMIT = 3;

const OPEN_RETRY_BACKOFF_MS = 1000;

export function openRetryDelayMs(failures: number): number {
  return failures > 1 ? OPEN_RETRY_BACKOFF_MS : 0;
}

export function isXtermOpened(term: { readonly element?: unknown }): boolean {
  return term.element !== undefined && term.element !== null;
}
