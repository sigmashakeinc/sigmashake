import { csrfHeaders } from "../../lib/csrf";
import { fetchApiResult, type ApiResult } from "../apiResult";

export interface DirListing {
  path: string;
  parent: string | null;
  dirs: string[];
  truncated: boolean;
}

export interface WorkspaceDirReply {
  id: string;
  dir?: string;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

export function isDirListing(value: unknown): value is DirListing {
  if (!isObject(value)) return false;
  const { path, parent, dirs, truncated } = value;
  return (
    typeof path === "string" &&
    (parent === null || typeof parent === "string") &&
    Array.isArray(dirs) &&
    dirs.every((d) => typeof d === "string") &&
    typeof truncated === "boolean"
  );
}

function isDirReply(value: unknown): value is WorkspaceDirReply {
  return isObject(value) && typeof value["id"] === "string";
}

export function fetchDirListing(path: string, signal?: AbortSignal): Promise<ApiResult<DirListing>> {
  const query = path === "" ? "" : `?path=${encodeURIComponent(path)}`;
  return fetchApiResult(
    `/api/terminal/dirs${query}`,
    { headers: { ...csrfHeaders() }, ...(signal ? { signal } : {}) },
    isDirListing,
  );
}

export function createWorkspaceWithDir(
  name: string,
  dir: string,
  activate: boolean,
): Promise<ApiResult<WorkspaceDirReply>> {
  return fetchApiResult(
    "/api/terminal/workspaces",
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify(activate ? { name, dir, activate: true } : { name, dir }),
    },
    isDirReply,
  );
}

export function patchWorkspaceDir(id: string, dir: string): Promise<ApiResult<WorkspaceDirReply>> {
  return fetchApiResult(
    `/api/terminal/workspaces/${encodeURIComponent(id)}`,
    {
      method: "PATCH",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ dir }),
    },
    isDirReply,
  );
}

export function dirErrorText(result: ApiResult<unknown>): string {
  if (result.kind === "http") {
    if (result.message) return result.message;
    if (result.status === 403) return "That folder is outside the allowed folders.";
    return "The server rejected that working directory.";
  }
  if (result.kind === "transport") return "Could not reach the terminal server.";
  return "The server sent an unexpected reply.";
}

export function dirBase(typed: string): string {
  if (typed === "" || typed === "~") return "~/";
  return typed.slice(0, typed.lastIndexOf("/") + 1);
}

export function applyDirChoice(typed: string, name: string): string {
  return `${dirBase(typed)}${name}/`;
}
