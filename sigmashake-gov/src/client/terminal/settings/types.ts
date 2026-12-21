import type { TerminalConfig } from "../keymap/types";

export type SimpleChange = <K extends keyof TerminalConfig>(
  key: K,
  value: TerminalConfig[K],
) => void;
