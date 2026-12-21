import { attachPriorityFor } from "../attachScheduler";

export interface PaneTerminalProps {
  windowActive: boolean;
  attachPriority: number;
}

export function paneTerminalProps(opts: {
  windowActive: boolean;
  isFocused: boolean;
  chatMode: boolean;
}): PaneTerminalProps {
  return {
    windowActive: opts.windowActive && !opts.chatMode,
    attachPriority: attachPriorityFor({ windowActive: opts.windowActive, isFocused: opts.isFocused }),
  };
}
