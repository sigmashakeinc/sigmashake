import { csrfHeaders } from "../../lib/csrf";
import { fetchApiResult, type ApiResult } from "../apiResult";

export type ChatBlock =
  | { kind: "text"; text: string }
  | { kind: "tool"; name: string; summary: string }
  | { kind: "tool_result"; text: string; isError: boolean }
  | { kind: "image"; mediaType: string; data: string }
  | { kind: "diff"; path: string; oldText: string; newText: string; truncated: boolean };

export interface ChatMessage {
  id: string;
  role: "user" | "assistant";
  ts: string;
  blocks: ChatBlock[];
  files?: Record<string, boolean>;
}

export interface ChatPendingOption {
  digit: string;
  label: string;
  recommended: boolean;
}

export interface ChatPending {
  id: string;
  kind: "permission" | "choice";
  excerpt: string;
  options: ChatPendingOption[];
}

export interface ChatPage {
  transcript: boolean;
  offset: number;
  cwd: string;
  tid: string | undefined;
  reset: boolean;
  messages: ChatMessage[];
  pending: ChatPending | undefined;
}

const SESSIONS = "/api/terminal/sessions";
const IMAGE_TYPE = /^image\/(png|jpeg|gif|webp|bmp|avif|svg\+xml|x-icon)$/;
const BASE64 = /^[A-Za-z0-9+/=\s]*$/;
const OPTION_DIGIT = /^[0-9]$/;

type Loose = Record<string, unknown>;

function isRecord(value: unknown): value is Loose {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

type BlockParser = (raw: Loose) => ChatBlock | null;

function asString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function parseText(raw: Loose): ChatBlock | null {
  const text = raw["text"];
  return typeof text === "string" ? { kind: "text", text } : null;
}

function parseTool(raw: Loose): ChatBlock | null {
  const name = raw["name"];
  if (typeof name !== "string") return null;
  return { kind: "tool", name, summary: asString(raw["summary"]) };
}

function parseToolResult(raw: Loose): ChatBlock | null {
  return { kind: "tool_result", text: asString(raw["text"]), isError: raw["isError"] === true };
}

function parseImage(raw: Loose): ChatBlock | null {
  const mediaType = raw["mediaType"];
  const data = raw["data"];
  if (typeof mediaType !== "string" || !IMAGE_TYPE.test(mediaType)) return null;
  if (typeof data !== "string" || !BASE64.test(data)) return null;
  return { kind: "image", mediaType, data };
}

function parseDiff(raw: Loose): ChatBlock | null {
  const path = raw["path"];
  const oldText = raw["oldText"];
  const newText = raw["newText"];
  if (typeof path !== "string" || typeof oldText !== "string" || typeof newText !== "string") return null;
  return { kind: "diff", path, oldText, newText, truncated: raw["truncated"] === true };
}

const BLOCK_PARSERS: ReadonlyMap<unknown, BlockParser> = new Map<unknown, BlockParser>([
  ["text", parseText],
  ["tool", parseTool],
  ["tool_result", parseToolResult],
  ["image", parseImage],
  ["diff", parseDiff],
]);

function toPendingOption(raw: unknown): ChatPendingOption | null {
  if (!isRecord(raw)) return null;
  const digit = raw["digit"];
  const label = raw["label"];
  if (typeof digit !== "string" || !OPTION_DIGIT.test(digit) || typeof label !== "string") return null;
  return { digit, label, recommended: raw["recommended"] === true };
}

function toPending(raw: unknown): ChatPending | undefined {
  if (!isRecord(raw)) return undefined;
  const id = raw["id"];
  const kind = raw["kind"];
  const excerpt = raw["excerpt"];
  const rawOptions = raw["options"];
  if (typeof id !== "string" || typeof excerpt !== "string") return undefined;
  if (kind !== "permission" && kind !== "choice") return undefined;
  if (!Array.isArray(rawOptions)) return undefined;
  const options: ChatPendingOption[] = [];
  for (const o of rawOptions) {
    const option = toPendingOption(o);
    if (option !== null) options.push(option);
  }
  if (options.length === 0) return undefined;
  return { id, kind, excerpt, options };
}

function toBlock(raw: unknown): ChatBlock | null {
  if (!isRecord(raw)) return null;
  return BLOCK_PARSERS.get(raw["kind"])?.(raw) ?? null;
}

function toFileFlags(raw: unknown): Record<string, boolean> | null {
  if (!isRecord(raw)) return null;
  const flags: Record<string, boolean> = {};
  let count = 0;
  for (const [path, served] of Object.entries(raw)) {
    if (typeof served !== "boolean") continue;
    flags[path] = served;
    count += 1;
  }
  return count === 0 ? null : flags;
}

function toMessage(raw: unknown): ChatMessage | null {
  if (!isRecord(raw)) return null;
  const id = raw["id"];
  const role = raw["role"];
  const ts = raw["ts"];
  const blocks = raw["blocks"];
  if (typeof id !== "string") return null;
  if (role !== "user" && role !== "assistant") return null;
  if (!Array.isArray(blocks)) return null;
  const kept: ChatBlock[] = [];
  for (const b of blocks) {
    const block = toBlock(b);
    if (block !== null) kept.push(block);
  }
  const files = toFileFlags(raw["files"]);
  const message: ChatMessage = { id, role, ts: typeof ts === "string" ? ts : "", blocks: kept };
  return files === null ? message : { ...message, files };
}

function isEnvelope(value: unknown): value is Loose {
  return (
    isRecord(value) &&
    value["ok"] === true &&
    typeof value["transcript"] === "boolean" &&
    typeof value["offset"] === "number" &&
    Number.isFinite(value["offset"]) &&
    Array.isArray(value["messages"])
  );
}

function normalizePage(env: Loose): ChatPage {
  const messages: ChatMessage[] = [];
  for (const raw of env["messages"] as unknown[]) {
    const msg = toMessage(raw);
    if (msg !== null) messages.push(msg);
  }
  const cwd = env["cwd"];
  const tid = env["tid"];
  return {
    transcript: env["transcript"] === true,
    offset: env["offset"] as number,
    cwd: typeof cwd === "string" ? cwd : "",
    tid: typeof tid === "string" && tid !== "" ? tid : undefined,
    reset: env["reset"] === true,
    messages,
    pending: toPending(env["pending"]),
  };
}

export async function fetchChat(
  sessionId: string,
  since: number,
  signal?: AbortSignal,
): Promise<ApiResult<ChatPage>> {
  const cursor = Number.isFinite(since) && since > 0 ? Math.floor(since) : 0;
  const url = `${SESSIONS}/${encodeURIComponent(sessionId)}/chat?since=${cursor}`;
  const res = await fetchApiResult(
    url,
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    isEnvelope,
  );
  if (res.kind !== "success") return res;
  return { kind: "success", status: res.status, data: normalizePage(res.data) };
}

export type ChatFileResult =
  | { kind: "success"; blob: Blob }
  | { kind: "failure"; status: number | null };

export async function fetchChatFile(
  sessionId: string,
  path: string,
  signal?: AbortSignal,
): Promise<ChatFileResult> {
  const url = `${SESSIONS}/${encodeURIComponent(sessionId)}/file?path=${encodeURIComponent(path)}`;
  let resp: Response;
  try {
    resp = await fetch(url, { headers: { ...csrfHeaders() }, signal: signal ?? null });
  } catch {
    return { kind: "failure", status: null };
  }
  if (!resp.ok) return { kind: "failure", status: resp.status };
  try {
    return { kind: "success", blob: await resp.blob() };
  } catch {
    return { kind: "failure", status: null };
  }
}

export type ChatPreviewResult =
  | { kind: "success"; url: string }
  | { kind: "failure"; status: number | null };

const PREVIEW_PREFIX = "/api/terminal/preview-cap/";

function previewUrlOf(body: unknown): string | null {
  if (!isRecord(body)) return null;
  const url = body["url"];
  if (typeof url !== "string" || !url.startsWith(PREVIEW_PREFIX) || url.length === PREVIEW_PREFIX.length) return null;
  return url;
}

export async function mintChatPreview(
  sessionId: string,
  path: string,
  signal?: AbortSignal,
): Promise<ChatPreviewResult> {
  const url = `${SESSIONS}/${encodeURIComponent(sessionId)}/preview`;
  let resp: Response;
  try {
    resp = await fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ path }),
      signal: signal ?? null,
    });
  } catch {
    return { kind: "failure", status: null };
  }
  if (!resp.ok) return { kind: "failure", status: resp.status };
  let body: unknown;
  try {
    body = await resp.json();
  } catch {
    return { kind: "failure", status: resp.status };
  }
  const preview = previewUrlOf(body);
  if (preview === null) return { kind: "failure", status: resp.status };
  return { kind: "success", url: preview };
}
