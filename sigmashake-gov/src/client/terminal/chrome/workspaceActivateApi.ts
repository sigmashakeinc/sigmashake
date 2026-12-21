import { csrfHeaders } from "../../lib/csrf";
import { notifyWorkspaceGone, WORKSPACE_GONE_STATUS } from "./workspaceGone";

export async function activateWorkspace(id: string): Promise<boolean> {
  try {
    const res = await fetch(`/api/terminal/workspaces/${encodeURIComponent(id)}/activate`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: "{}",
    });
    if (res.status === WORKSPACE_GONE_STATUS) notifyWorkspaceGone(id);
    return res.ok;
  } catch {
    return false;
  }
}
