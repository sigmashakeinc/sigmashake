export type OrbitKind =
  | "none"
  | "idle"
  | "hover"
  | "working"
  | "attention"
  | "needs-response"
  | "finished";

export function orbitKind(input: {
  working: boolean;
  attention: boolean;
}): OrbitKind {
  if (input.attention) return "attention";
  if (input.working) return "working";
  return "none";
}

export function orbitClassName(kind: OrbitKind): string {
  switch (kind) {
    case "working":
      return "ghostmux-orbit ghostmux-orbit--working";
    case "attention":
      return "ghostmux-orbit ghostmux-orbit--attention";
    case "needs-response":
      return "ghostmux-orbit ghostmux-orbit--attention ghostmux-orbit--needs-response";
    case "finished":
      return "ghostmux-orbit ghostmux-orbit--attention ghostmux-orbit--finished";
    case "hover":
      return "ghostmux-orbit ghostmux-orbit--hover";
    case "idle":
      return "ghostmux-orbit ghostmux-orbit--idle";
    case "none":
      return "";
  }
}

export type OrbitAttentionReason = "needs-response" | "finished" | "none";

export function orbitKindForReason(reason: OrbitAttentionReason): OrbitKind {
  if (reason === "needs-response") return "needs-response";
  if (reason === "finished") return "finished";
  return "idle";
}

export const CURSOR_TARGET_CLASS = "cursor-target";

export function withCursorTarget(className: string): string {
  const parts = className.split(/\s+/).filter(Boolean);
  if (!parts.includes(CURSOR_TARGET_CLASS)) {
    parts.push(CURSOR_TARGET_CLASS);
  }
  return parts.join(" ");
}
