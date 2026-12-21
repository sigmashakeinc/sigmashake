export interface TerminalTourTip {
  id: string;
  title: string;
  body: string;
}

export const TERMINAL_TOUR_TIPS: readonly TerminalTourTip[] = [
  {
    id: "channels",
    title: "Pick a session",
    body: "Each session is a # channel in the left list, grouped by agent. A badge shows new output or a prompt that needs you.",
  },
  {
    id: "terminal",
    title: "Work in the terminal",
    body: "The main area is a real PTY. Your shell, tools, and coding agents run here while SigmaShake governs their actions.",
  },
  {
    id: "details",
    title: "Check the status",
    body: "The icon in the header opens the details pane. It shows the host, the gates, Claude usage, and the allowed, blocked, and escalated counts.",
  },
  {
    id: "keys",
    title: "Learn the keys",
    body: "Press your leader key. A hint lists the next keys and their actions. Run the keybinding setup to choose your own.",
  },
  {
    id: "settings",
    title: "Change a setting",
    body: "Open Settings from your user panel. Press Escape to close it. Advanced holds the options that you rarely need.",
  },
];
