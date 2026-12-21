declare global {
  interface Window {
    __SSG_TERMINAL_DEMO_MODE__?: boolean;
  }
}

export function isTerminalDemoMode(): boolean {
  if (typeof window === "undefined") return false;
  return window.__SSG_TERMINAL_DEMO_MODE__ === true;
}
