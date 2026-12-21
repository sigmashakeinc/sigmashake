import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";
import type { MuxState } from "./paneTree";
import { workspaceWindowCount, type WorkspaceSummary } from "./chrome/workspaceRailModel";

export const PORTABLE_LAYOUT_SCHEMA = "ssg.terminal-layout/v1";

export interface PortableSession {
  id: string;
  title: string;
  cwd: string;
  agent: string;
  shell: string;
}

export interface PortableLayout {
  schema: string;
  name: string;
  layout: unknown;
  sessions: PortableSession[];
  origin_os?: string;
}

function isPortableSession(value: unknown): value is PortableSession {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["title"] === "string" &&
    typeof v["cwd"] === "string" &&
    typeof v["agent"] === "string" &&
    typeof v["shell"] === "string"
  );
}

export function isPortableLayout(value: unknown): value is PortableLayout {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    v["schema"] === PORTABLE_LAYOUT_SCHEMA &&
    typeof v["name"] === "string" &&
    "layout" in v &&
    Array.isArray(v["sessions"]) &&
    v["sessions"].every(isPortableSession) &&
    (v["origin_os"] === undefined || typeof v["origin_os"] === "string")
  );
}

export interface ImportedWorkspaceSummary {
  id: string;
  name: string;
  sessionCount: number;
  updated: string;
}

export interface ImportLayoutResponse {
  workspace: ImportedWorkspaceSummary;
  sessions_created: number;
}

function isImportLayoutResponse(value: unknown): value is ImportLayoutResponse {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  const ws = v["workspace"];
  if (typeof ws !== "object" || ws === null) return false;
  const w = ws as Record<string, unknown>;
  return (
    typeof w["id"] === "string" &&
    typeof w["name"] === "string" &&
    typeof w["sessionCount"] === "number" &&
    typeof w["updated"] === "string" &&
    typeof v["sessions_created"] === "number"
  );
}

export interface ProjectLayoutStatus {
  present: boolean;
  path: string;
  hash: string;
  applied_hash: string;
  workspace_id: string;
  valid: boolean;
  error: string;
  origin_os?: string;
}

const STATUS_FIELD_TYPES: ReadonlyArray<readonly [string, "string" | "boolean"]> = [
  ["present", "boolean"],
  ["path", "string"],
  ["hash", "string"],
  ["applied_hash", "string"],
  ["workspace_id", "string"],
  ["valid", "boolean"],
  ["error", "string"],
];

function isProjectLayoutStatus(value: unknown): value is ProjectLayoutStatus {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    STATUS_FIELD_TYPES.every(([key, type]) => typeof v[key] === type) &&
    (v["origin_os"] === undefined || typeof v["origin_os"] === "string")
  );
}

export interface ApplyProjectLayoutResponse {
  applied: boolean;
  workspace_id: string;
  hash: string;
}

function isApplyProjectLayoutResponse(
  value: unknown,
): value is ApplyProjectLayoutResponse {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["applied"] === "boolean" &&
    typeof v["workspace_id"] === "string" &&
    typeof v["hash"] === "string"
  );
}

export function shouldAutoApply(status: {
  present: boolean;
  valid: boolean;
  hash: string;
  applied_hash: string;
}): boolean {
  return status.present && status.valid && status.hash !== status.applied_hash;
}

export function isDefaultMuxShape(muxState: MuxState | null): boolean {
  if (!muxState) return false;
  return (
    muxState.windows.length === 1 && muxState.windows[0]?.root.type === "leaf"
  );
}

export function shouldReattachAppliedWorkspace(
  status: {
    present: boolean;
    valid: boolean;
    workspace_id: string;
  },
  opts: {
    freshBoot: boolean;
    muxIsDefault: boolean;
    currentWorkspaceId: string | null;
  },
): boolean {
  if (!status.present || !status.valid || !status.workspace_id) return false;
  if (!opts.freshBoot || !opts.muxIsDefault) return false;
  return status.workspace_id !== opts.currentWorkspaceId;
}

export function resolveBootWorkspaceId(opts: {
  localActiveId: string | null;
  serverActiveId: string | null | undefined;
}): string | null {
  if (opts.localActiveId) return opts.localActiveId;
  if (opts.serverActiveId) return opts.serverActiveId;
  return null;
}

export function pickReusableEmptyDefault(
  workspaces: readonly WorkspaceSummary[],
): string | null {
  const hit = workspaces.find(
    (w) => w.name === "default" && workspaceWindowCount(w) === 0,
  );
  return hit?.id ?? null;
}

export function shouldHideEmptyDefaultWorkspace(ws: WorkspaceSummary): boolean {
  return ws.name === "default" && workspaceWindowCount(ws) === 0;
}

export async function fetchProjectLayoutStatus(
  signal?: AbortSignal,
): Promise<ApiResult<ProjectLayoutStatus>> {
  return fetchApiResult(
    "/api/terminal/layout/project",
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    isProjectLayoutStatus,
  );
}

export async function putProjectLayout(
  workspaceId: string,
  signal?: AbortSignal,
): Promise<ApiResult<ProjectLayoutStatus>> {
  return fetchApiResult(
    "/api/terminal/layout/project",
    {
      method: "PUT",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ workspace_id: workspaceId }),
      signal: signal ?? null,
    },
    isProjectLayoutStatus,
  );
}

export async function applyProjectLayout(
  force: boolean,
  signal?: AbortSignal,
): Promise<ApiResult<ApplyProjectLayoutResponse>> {
  return fetchApiResult(
    "/api/terminal/layout/project/apply",
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ force }),
      signal: signal ?? null,
    },
    isApplyProjectLayoutResponse,
  );
}

export async function fetchExportLayout(
  workspaceId: string,
  signal?: AbortSignal,
): Promise<ApiResult<PortableLayout>> {
  return fetchApiResult(
    `/api/terminal/workspaces/${encodeURIComponent(workspaceId)}/export`,
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    isPortableLayout,
  );
}

export async function postImportLayout(
  portable: PortableLayout,
  signal?: AbortSignal,
): Promise<ApiResult<ImportLayoutResponse>> {
  return fetchApiResult(
    "/api/terminal/workspaces/import",
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify(portable),
      signal: signal ?? null,
    },
    isImportLayoutResponse,
  );
}
