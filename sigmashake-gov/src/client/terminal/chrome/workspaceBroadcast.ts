export interface WorkspaceChange {
  kind: "deleted" | "renamed" | "created";
  id: string;
}

const CHANNEL_NAME = "ssg-terminal-workspaces";

function isChange(value: unknown): value is WorkspaceChange {
  if (typeof value !== "object" || value === null) return false;
  const { kind, id } = value as Record<string, unknown>;
  return (kind === "deleted" || kind === "renamed" || kind === "created") && typeof id === "string" && id !== "";
}

function open(): BroadcastChannel | null {
  if (typeof BroadcastChannel === "undefined") return null;
  try {
    return new BroadcastChannel(CHANNEL_NAME);
  } catch {
    return null;
  }
}

export function announceWorkspaceChange(change: WorkspaceChange): void {
  const channel = open();
  if (channel === null) return;
  try {
    channel.postMessage({ kind: change.kind, id: change.id });
  } catch {
  } finally {
    channel.close();
  }
}

export function onWorkspaceChange(listener: (change: WorkspaceChange) => void): () => void {
  const channel = open();
  if (channel === null) return () => {};
  const onMessage = (event: MessageEvent<unknown>) => {
    if (isChange(event.data)) listener({ kind: event.data.kind, id: event.data.id });
  };
  channel.addEventListener("message", onMessage);
  return () => {
    channel.removeEventListener("message", onMessage);
    channel.close();
  };
}
