import { DEFAULT_BACKGROUND, SOLID_BACKGROUND, type TerminalBackground } from "../background";

export function demoBackground(reducedMotion: boolean): TerminalBackground {
  return reducedMotion ? SOLID_BACKGROUND : DEFAULT_BACKGROUND;
}
