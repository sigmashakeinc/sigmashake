import {csrfHeaders} from '../../lib/csrf';
import {fetchApiResult, type ApiResult} from '../apiResult';
import {describeFailure} from '../autoAccept';
import {NA} from './format';
import {isRecord, numOrNull} from './parseUtil';

export const WORKTREES_URL = '/api/terminal/worktrees';
export const WORKTREES_FRESH_URL = `${WORKTREES_URL}?fresh=1`;
export const WORKTREES_PLAN_URL = `${WORKTREES_URL}/plan`;
export const WORKTREES_CLEANUP_URL = `${WORKTREES_URL}/cleanup`;
export const WORKTREES_CAP_URL = `${WORKTREES_URL}/cap`;
export const WORKTREES_REMOVE_URL = `${WORKTREES_URL}/remove`;
export const WORKTREES_POLL_MS = 60_000;
export const WORKTREES_PANEL_POLL_MS = 15_000;
export const WORKTREES_PANEL_MAX_POLL_MS = 120_000;
export const WORKTREES_TIMER_TICK_MS = 30_000;
export const WORKTREES_LIMIT_NOTE = 'Up to 60 removals in one run. Run again for more.';
export const OLD_DAEMON_DELETE_BLOCK = 'Update ssg to delete a single worktree.';
const READ_TIMEOUT_MS = 10_000;
const PLAN_TIMEOUT_MS = 100_000;
const CLEANUP_TIMEOUT_MS = 610_000;
const REMOVE_TIMEOUT_MS = 310_000;
const MINUTE_MS = 60_000;
const HOUR_MIN = 60;
const DAY_MIN = 1440;

export interface WorktreeSession {
  id: string;
  title: string;
  dormant: boolean;
}

export interface WorktreeRow {
  path: string;
  branch: string;
  head: string;
  idleSeconds: number | null;
  states: string[];
  removable: boolean;
  reason: string;
  deleteAt: number | null;
  deleteRule: string;
  keptReason: string;
  archiveFirst: boolean;
  sessions: WorktreeSession[];
  deletable: boolean;
  deleteBlock: string;
}

export interface WorktreeRepo {
  repo: string;
  linked: number;
  error: string;
  rows: WorktreeRow[];
}

export interface WorktreeCap {
  maxWorktrees: number;
  defaultValue: number;
  min: number;
  max: number;
  source: string;
  fileError: string;
}

export interface WorktreeCapCheckTried {
  path: string;
  source?: string;
  code?: string;
}

export interface WorktreeCapCheck {
  path?: string;
  source?: string;
  code: string;
  message?: string;
  fix?: string;
  tried?: WorktreeCapCheckTried[];
}

export interface WorktreesView {
  repos: WorktreeRepo[];
  cap: WorktreeCap | null;
  capError: string;
  note: string;
  nextPassAt: number | null;
  capCheck?: WorktreeCapCheck;
}

export interface WorktreeRemoval {
  removed: boolean;
  archived: boolean;
  archive: string;
  detail: string;
}

export interface WorktreePlanItem {
  repo: string;
  path: string;
  head: string;
  reason: string;
}

export interface WorktreePlanKept {
  repo: string;
  path: string;
  states: string[];
  reason: string;
}

export interface WorktreePlan {
  planId: string;
  items: WorktreePlanItem[];
  kept: WorktreePlanKept[];
  limit: number;
  errors: string[];
  expiresAtMs: number;
}

export interface WorktreeCleanup {
  planId: string;
  removed: WorktreePlanItem[];
  kept: Array<{path: string; reason: string}>;
  errors: string[];
}

export type WorktreesOutcome<T> =
  | {ok: true; value: T}
  | {ok: false; message: string; code: string};

export interface WorktreesApi {
  fetch: (signal?: AbortSignal, fresh?: boolean) => Promise<WorktreesView | null>;
  plan: () => Promise<WorktreesOutcome<WorktreePlan>>;
  cleanup: (planId: string) => Promise<WorktreesOutcome<WorktreeCleanup>>;
  setCap: (maxWorktrees: number) => Promise<WorktreesOutcome<WorktreeCap>>;
  remove: (repo: string, path: string, head: string) => Promise<WorktreesOutcome<WorktreeRemoval>>;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function strList(v: unknown): string[] | null {
  if (!Array.isArray(v)) return null;
  const out: string[] = [];
  for (const x of v) {
    if (typeof x !== 'string') return null;
    out.push(x);
  }
  return out;
}

function list<T>(v: unknown, one: (x: unknown) => T | null): T[] | null {
  if (!Array.isArray(v)) return null;
  const out: T[] = [];
  for (const x of v) {
    const parsed = one(x);
    if (parsed === null) return null;
    out.push(parsed);
  }
  return out;
}

function parseSession(v: unknown): WorktreeSession | null {
  if (!isRecord(v) || typeof v.id !== 'string') return null;
  return {id: v.id, title: str(v.title), dormant: v.dormant === true};
}

function timeOrNull(v: unknown): number | null {
  const n = numOrNull(v);
  return n !== null && n > 0 ? n : null;
}

function parseRow(v: unknown): WorktreeRow | null {
  if (!isRecord(v) || typeof v.path !== 'string' || v.path === '') return null;
  const states = strList(v.states);
  const sessions = list(v.sessions ?? [], parseSession);
  if (states === null || sessions === null) return null;
  const deletable = v.deletable === true;
  const deleteBlock = str(v.delete_block);
  return {
    path: v.path,
    branch: str(v.branch),
    head: str(v.head),
    idleSeconds: numOrNull(v.idle_seconds),
    states,
    removable: v.removable === true,
    reason: str(v.reason),
    deleteAt: timeOrNull(v.delete_at),
    deleteRule: str(v.delete_rule),
    keptReason: str(v.kept_reason),
    archiveFirst: v.archive_first === true,
    sessions,
    deletable,
    deleteBlock: !deletable && deleteBlock === '' ? OLD_DAEMON_DELETE_BLOCK : deleteBlock,
  };
}

function parseRepo(v: unknown): WorktreeRepo | null {
  if (!isRecord(v) || typeof v.repo !== 'string') return null;
  const linked = numOrNull(v.linked);
  const rows = list(v.rows ?? [], parseRow);
  if (linked === null || rows === null) return null;
  return {repo: v.repo, linked, error: str(v.error), rows};
}

export function parseWorktreeCap(v: unknown): WorktreeCap | null {
  if (!isRecord(v)) return null;
  const value = numOrNull(v.max_worktrees);
  const min = numOrNull(v.min);
  const max = numOrNull(v.max);
  if (value === null || min === null || max === null || min > max) return null;
  return {
    maxWorktrees: value,
    defaultValue: numOrNull(v.default) ?? value,
    min,
    max,
    source: str(v.source),
    fileError: str(v.file_error),
  };
}

function parseCapTried(v: unknown): WorktreeCapCheckTried[] | undefined {
  if (!Array.isArray(v)) return undefined;
  const out: WorktreeCapCheckTried[] = [];
  for (const x of v) {
    if (!isRecord(x) || typeof x.path !== 'string') return undefined;
    const item: WorktreeCapCheckTried = {path: x.path};
    if (typeof x.source === 'string') item.source = x.source;
    if (typeof x.code === 'string') item.code = x.code;
    out.push(item);
  }
  return out;
}

function parseCapCheck(v: unknown): WorktreeCapCheck | undefined {
  if (!isRecord(v) || typeof v.code !== 'string') return undefined;
  const check: WorktreeCapCheck = {code: v.code};
  if (typeof v.path === 'string') check.path = v.path;
  if (typeof v.source === 'string') check.source = v.source;
  if (typeof v.message === 'string') check.message = v.message;
  if (typeof v.fix === 'string') check.fix = v.fix;
  const tried = parseCapTried(v.tried);
  if (tried !== undefined) check.tried = tried;
  return check;
}

export function parseWorktreesView(v: unknown): WorktreesView | null {
  if (!isRecord(v)) return null;
  const repos = list(v.repos ?? [], parseRepo);
  if (repos === null) return null;
  const rawCap = v.cap ?? null;
  const cap = rawCap === null ? null : parseWorktreeCap(rawCap);
  if (rawCap !== null && cap === null) return null;
  const capCheck = parseCapCheck(v.cap_check);
  return {
    repos,
    cap,
    capError: str(v.cap_error),
    note: str(v.note),
    nextPassAt: timeOrNull(v.next_pass_at),
    ...(capCheck === undefined ? {} : {capCheck}),
  };
}

export function parseWorktreeRemoval(v: unknown): WorktreeRemoval | null {
  if (!isRecord(v) || typeof v.removed !== 'boolean') return null;
  return {
    removed: v.removed,
    archived: v.archived === true,
    archive: str(v.archive),
    detail: str(v.detail),
  };
}

function parseItem(v: unknown): WorktreePlanItem | null {
  if (!isRecord(v) || typeof v.path !== 'string' || v.path === '') return null;
  return {repo: str(v.repo), path: v.path, head: str(v.head), reason: str(v.reason)};
}

function parsePlanKept(v: unknown): WorktreePlanKept | null {
  if (!isRecord(v) || typeof v.path !== 'string' || v.path === '') return null;
  const states = strList(v.states ?? []);
  if (states === null) return null;
  return {repo: str(v.repo), path: v.path, states, reason: str(v.reason)};
}

function planExpiry(v: Record<string, unknown>, now: number): number | null {
  const ttl = numOrNull(v.ttl_seconds);
  if (ttl !== null && ttl >= 0) return now + ttl * 1000;
  const at = typeof v.expires_at === 'string' ? Date.parse(v.expires_at) : Number.NaN;
  return Number.isFinite(at) ? at : null;
}

function parsePlanLists(
  v: Record<string, unknown>,
): Pick<WorktreePlan, 'items' | 'kept' | 'errors'> | null {
  const items = list(v.items ?? [], parseItem);
  const kept = list(v.kept ?? [], parsePlanKept);
  const errors = strList(v.errors ?? []);
  if (items === null || kept === null || errors === null) return null;
  return {items, kept, errors};
}

export function parseWorktreePlan(v: unknown, now: number): WorktreePlan | null {
  if (!isRecord(v) || typeof v.plan_id !== 'string' || v.plan_id === '') return null;
  const lists = parsePlanLists(v);
  const expiresAtMs = planExpiry(v, now);
  if (lists === null || expiresAtMs === null) return null;
  return {
    planId: v.plan_id,
    items: lists.items,
    kept: lists.kept,
    limit: numOrNull(v.limit) ?? 0,
    errors: lists.errors,
    expiresAtMs,
  };
}

function parseApplyKept(v: unknown): {path: string; reason: string} | null {
  if (!isRecord(v) || typeof v.path !== 'string' || v.path === '') return null;
  return {path: v.path, reason: str(v.reason)};
}

export function parseWorktreeCleanup(v: unknown): WorktreeCleanup | null {
  if (!isRecord(v) || typeof v.plan_id !== 'string') return null;
  const removed = list(v.removed ?? [], parseItem);
  const kept = list(v.kept ?? [], parseApplyKept);
  const errors = strList(v.errors ?? []);
  if (removed === null || kept === null || errors === null) return null;
  return {planId: v.plan_id, removed, kept, errors};
}

const isAny = (_v: unknown): _v is unknown => true;

export function failureText(result: ApiResult<unknown>): string {
  if (result.kind === 'success') return 'unexpected response from the daemon';
  if (result.kind === 'http') {
    if (result.message !== undefined) return result.message;
  }
  return describeFailure(result) || 'request failed';
}

function failureCode(result: ApiResult<unknown>): string {
  return result.kind === 'http' && result.code !== undefined ? result.code : '';
}

function outcome<T>(
  result: ApiResult<unknown>,
  parse: (data: unknown) => T | null,
): WorktreesOutcome<T> {
  if (result.kind === 'success') {
    const value = parse(result.data);
    if (value !== null) return {ok: true, value};
  }
  return {ok: false, message: failureText(result), code: failureCode(result)};
}

function writeInit(method: string, body: unknown, timeoutMs: number): RequestInit {
  return {
    method,
    headers: {'Content-Type': 'application/json', ...csrfHeaders()},
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(timeoutMs),
  };
}

export async function fetchWorktrees(signal?: AbortSignal, fresh = false): Promise<WorktreesView | null> {
  const result = await fetchApiResult<unknown>(
    fresh ? WORKTREES_FRESH_URL : WORKTREES_URL,
    {headers: {...csrfHeaders()}, signal: signal ?? AbortSignal.timeout(READ_TIMEOUT_MS)},
    isAny,
  );
  return result.kind === 'success' ? parseWorktreesView(result.data) : null;
}

export async function planWorktrees(): Promise<WorktreesOutcome<WorktreePlan>> {
  const result = await fetchApiResult<unknown>(
    WORKTREES_PLAN_URL,
    writeInit('POST', {}, PLAN_TIMEOUT_MS),
    isAny,
  );
  const at = Date.now();
  return outcome(result, data => parseWorktreePlan(data, at));
}

export async function cleanupWorktrees(
  planId: string,
): Promise<WorktreesOutcome<WorktreeCleanup>> {
  const result = await fetchApiResult<unknown>(
    WORKTREES_CLEANUP_URL,
    writeInit('POST', {plan_id: planId, confirm: true}, CLEANUP_TIMEOUT_MS),
    isAny,
  );
  return outcome(result, parseWorktreeCleanup);
}

export async function setWorktreesCap(
  maxWorktrees: number,
): Promise<WorktreesOutcome<WorktreeCap>> {
  const result = await fetchApiResult<unknown>(
    WORKTREES_CAP_URL,
    writeInit('PUT', {max_worktrees: maxWorktrees}, READ_TIMEOUT_MS),
    isAny,
  );
  return outcome(result, parseWorktreeCap);
}

export async function removeWorktree(
  repo: string,
  path: string,
  head: string,
): Promise<WorktreesOutcome<WorktreeRemoval>> {
  const result = await fetchApiResult<unknown>(
    WORKTREES_REMOVE_URL,
    writeInit('POST', {repo, path, head, confirm: true}, REMOVE_TIMEOUT_MS),
    isAny,
  );
  return outcome(result, parseWorktreeRemoval);
}

export const realWorktreesApi: WorktreesApi = {
  fetch: fetchWorktrees,
  plan: planWorktrees,
  cleanup: cleanupWorktrees,
  setCap: setWorktreesCap,
  remove: removeWorktree,
};

export function fullestLinked(view: WorktreesView): number | null {
  if (view.repos.length === 0) return null;
  return Math.max(...view.repos.map(r => r.linked));
}

export function fullestRepo(view: WorktreesView): WorktreeRepo | null {
  let best: WorktreeRepo | null = null;
  for (const r of view.repos) {
    if (best === null || r.linked > best.linked) best = r;
  }
  return best;
}

export function dirName(path: string): string {
  const parts = path.split(/[\\/]/).filter(p => p !== '');
  return parts[parts.length - 1] ?? '';
}

export function clockText(ms: number): string {
  const d = new Date(ms);
  const pad = (n: number): string => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function remainingText(ms: number): string {
  const minutes = Math.max(1, Math.ceil(ms / MINUTE_MS));
  if (minutes < HOUR_MIN) return `${minutes} min`;
  if (minutes < DAY_MIN) return `${Math.floor(minutes / HOUR_MIN)} h ${minutes % HOUR_MIN} min`;
  return `${Math.floor(minutes / DAY_MIN)} d ${Math.floor((minutes % DAY_MIN) / HOUR_MIN)} h`;
}

export function deleteTimerText(row: WorktreeRow, now: number, nextPassAt: number | null): string {
  if (row.deleteAt === null) return row.keptReason === '' ? 'Kept' : `Kept: ${row.keptReason}`;
  if (row.deleteAt > now) return `Deletes in ${remainingText(row.deleteAt - now)}`;
  if (nextPassAt === null || nextPassAt <= now) return 'Due at the next pass';
  return `Due at the next pass (${clockText(nextPassAt)})`;
}

export function usedByText(sessions: readonly WorktreeSession[]): string {
  if (sessions.length === 0) return '';
  const names = sessions.map(s => {
    const name = s.title.trim() === '' ? s.id.slice(0, 8) : s.title;
    return s.dormant ? `${name} (dormant)` : name;
  });
  return `Used by: ${names.join(', ')}`;
}

export type WorktreesLevel = 'ok' | 'warn' | 'crit';

export function worktreesLevel(linked: number, cap: number): WorktreesLevel {
  if (linked >= cap) return 'crit';
  return linked * 100 >= cap * 85 ? 'warn' : 'ok';
}

export function worktreesValue(view: WorktreesView): string {
  const n = fullestLinked(view);
  if (n === null || view.cap === null) return NA;
  return `${n}/${view.cap.maxWorktrees}`;
}

export function stateLabel(state: string): string {
  return state.replace(/_/g, ' ');
}

export function capInBounds(n: number, cap: Pick<WorktreeCap, 'min' | 'max'>): boolean {
  return Number.isInteger(n) && n >= cap.min && n <= cap.max;
}

export function parseCapInput(text: string): number {
  return text.trim() === '' ? Number.NaN : Number(text);
}
