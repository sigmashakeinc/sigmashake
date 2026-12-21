import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";
import { parsePaneBackend, parsePaneBilling, type PaneBackend, type PaneBilling } from "./paneBackend";

const ACCOUNTS_URL = "/api/terminal/claude-accounts";

export type ClaudeAccountStatus = "active" | "limited" | "signed_out" | "disabled";

export interface WeeklyLimit {
  label: string;
  pct: number | null;
  resetsAt: number | null;
  active: boolean;
}

export type LimitSource = "usage" | "mark" | "mark_unconfirmed";

export interface StatusSignals {
  usageKnown?: boolean;
  sessionPct?: number | null;
  weeklyPct?: number | null;
  sessionResetsAt?: number | null;
  weeklyResetsAt?: number | null;
  weeklyLimits?: WeeklyLimit[];
  limitSource?: LimitSource | null;
}

export interface ClaudeAccount extends StatusSignals {
  id: string;
  label: string;
  enabled: boolean;
  order: number;
  signedIn: boolean;
  email?: string;
  plan?: string;
  status: ClaudeAccountStatus;
  exhaustedUntil?: number;
  lastLimitAt?: number;
  lastResort?: boolean;
}

export interface ClaudeStaggerSettings {
  enabled: boolean;
  gapMinutes: number;
  effectiveGapMinutes: number;
  eligibleAccounts: number;
}

export interface ClaudeRebalanceSettings {
  enabled: boolean;
  windowMinutes: number;
  minLeftPct: number;
  spreadAbovePct: number;
  perAccountMax?: number;
}

export interface ClaudeAgentBudgetSettings {
  enabled: boolean;
  high: number;
  mid: number;
  low: number;
  highPct: number;
  lowPct: number;
}

export interface ClaudeAccountSettings {
  autoSwitch: boolean;
  continuePrompt: string;
  stagger?: ClaudeStaggerSettings;
  watchdogRepair?: boolean;
  watchdogRepairForcedOff?: boolean;
  defaultAccount?: string;
  rebalance?: ClaudeRebalanceSettings;
  agentBudget?: ClaudeAgentBudgetSettings;
}

export interface ClaudeAccountsList {
  accounts: ClaudeAccount[];
  settings: ClaudeAccountSettings;
}

export interface ClaudeUsageAccount extends StatusSignals {
  id: string;
  label: string;
  enabled: boolean;
  order: number;
  signedIn: boolean;
  email: string;
  plan: string;
  usageKnown: boolean;
  sessionPct: number | null;
  weeklyPct: number | null;
  sessionResetsAt: number | null;
  weeklyResetsAt: number | null;
  exhaustedUntil?: number;
  nextPrimeAt?: number;
  lastPrimeAt?: number;
  status: ClaudeAccountStatus;
  usageFetchedAt?: number | null;
  usageStale?: boolean;
  usageError?: string | null;
  liveSessions?: number;
  sessionCap?: number;
  agentBudget?: number;
}

export interface ClaudeLoginLaunch {
  sessionId: string;
  launch: string;
  title: string;
}

export interface ClaudeSwitchResult {
  ok: boolean;
  sessionId: string;
  fromAccount: string;
  toAccount: string;
  resumed: boolean;
  held?: boolean;
}

export type InputBoxClass = "draft" | "queued" | "prefill" | "menu" | "nobox";

export interface ClaudeFailover {
  credSwitchAt?: number;
  credFrom?: string;
  credTo?: string;
  credKind?: string;
  credAllRefused?: boolean;
  credAllRefusedAt?: number;
  credWaitAt?: number;
  credWaitFrom?: string;
  credWaitKind?: string;
  apiFallback?: boolean;
  apiFallbackAt?: number;
  apiBackAt?: number;
  apiBackAccount?: string;
  fromAccount?: string;
  toAccount?: string;
  switchedAt?: number;
  allExhausted: boolean;
  nextResetAt?: number;
  nextResetAccount?: string;
  state?: string;
  waitingSince?: number;
  nextCheckAt?: number;
  targetAccount?: string;
  waitReason?: string;
  limitConfirmed?: boolean;
  inputBoxClass?: InputBoxClass;
  relaunch?: boolean;
  held?: boolean;
  switching?: boolean;
  lastFailure?: string;
  usageBack?: boolean;
  continueHeld?: boolean;
  continueHeldSince?: number;
  continueHeldReason?: "reset" | "unconfirmed" | "doubt";
  usageBackAt?: number;
  failedAt?: number;
  episodeStartedAt?: number;
  forceAt?: number;
  forceInMs?: number;
  forceAction?: "switch" | "recheck";
  waitCancelled?: boolean;
  forceReceivedAt?: number;
}

export interface ClaudeSessionState {
  id: string;
  claudeAccount?: string;
  claudeAccountLabel?: string;
  claudeFailover?: ClaudeFailover;
  inferenceBackend?: PaneBackend;
  inferenceBilling?: PaneBilling;
  inferenceCredential?: string;
}

export type ClaudeAccountPatch = {
  label?: string;
  enabled?: boolean;
  order?: number;
  lastResort?: boolean;
};

export type ClaudeSettingsPatch = {
  autoSwitch?: boolean;
  continuePrompt?: string;
  defaultAccount?: string;
  stagger?: { enabled?: boolean; gapMinutes?: number };
  rebalance?: { spreadAbovePct?: number; perAccountMax?: number };
  watchdogRepair?: boolean;
};

export interface ClaudeAccountActivity {
  slot: string;
  liveSessions: number;
  liveAgents: number;
  tokPerSec: number;
  total5h: number;
  totalToday: number;
  cacheRead: number;
}

export type ClaudeAllActivity = Omit<ClaudeAccountActivity, "slot">;

export type ClaudeActivitySource = "tokens" | "unavailable";

export interface ClaudeActivitySnapshot {
  at: number;
  accounts: ClaudeAccountActivity[];
  source?: ClaudeActivitySource;
  pending?: boolean;
  all?: ClaudeAllActivity | null;
}

export type ClaudeApiFailure = Exclude<ApiResult<never>, { kind: "success" }>;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isFiniteNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

function optString(value: unknown): string | undefined {
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

function optMs(value: unknown): number | undefined {
  return isFiniteNumber(value) && value > 0 ? value : undefined;
}

function optRfc3339Ms(value: unknown): number | undefined {
  if (typeof value !== "string") return optMs(value);
  const ms = Date.parse(value);
  return Number.isFinite(ms) && ms > 0 ? ms : undefined;
}

function nullableMs(value: unknown): number | null {
  return isFiniteNumber(value) && value > 0 ? value : null;
}

function nullablePct(value: unknown): number | null {
  return isFiniteNumber(value) ? value : null;
}

export function isClaudeAccountStatus(value: unknown): value is ClaudeAccountStatus {
  return (
    value === "active" ||
    value === "limited" ||
    value === "signed_out" ||
    value === "disabled"
  );
}

function assignDefined<T extends object, K extends keyof T>(
  target: T,
  key: K,
  value: T[K] | undefined,
): void {
  if (value !== undefined) target[key] = value as T[K];
}

function optBool(value: unknown): boolean | undefined {
  return typeof value === "boolean" ? value : undefined;
}

function optAnyString(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

function nullOr<T>(value: unknown, guard: (v: unknown) => v is T): T | null | undefined {
  if (value === null) return null;
  return guard(value) ? value : undefined;
}

interface AccountBase {
  id: string;
  label: string;
  enabled: boolean;
  order: number;
  signedIn: boolean;
  status: ClaudeAccountStatus;
}

function readAccountBase(raw: Record<string, unknown>): AccountBase | null {
  const { id, label, enabled, order, signedIn, status } = raw;
  if (typeof id !== "string" || id.length === 0) return null;
  if (typeof label !== "string") return null;
  if (typeof enabled !== "boolean") return null;
  if (!isFiniteNumber(order)) return null;
  if (typeof signedIn !== "boolean") return null;
  if (!isClaudeAccountStatus(status)) return null;
  return { id, label, enabled, order, signedIn, status };
}

export function parseClaudeAccount(raw: unknown): ClaudeAccount | null {
  if (!isRecord(raw)) return null;
  const base = readAccountBase(raw);
  if (base === null) return null;
  const account: ClaudeAccount = { ...base };
  assignDefined(account, "email", optString(raw["email"]));
  assignDefined(account, "plan", optString(raw["plan"]));
  assignDefined(account, "exhaustedUntil", optMs(raw["exhaustedUntil"]));
  assignDefined(account, "lastLimitAt", optMs(raw["lastLimitAt"]));
  assignDefined(account, "lastResort", optBool(raw["lastResort"]));
  return account;
}

function msOrZero(value: unknown): number {
  return isFiniteNumber(value) && value > 0 ? value : 0;
}

function parseStagger(raw: unknown): ClaudeStaggerSettings {
  const safe: ClaudeStaggerSettings = {
    enabled: false,
    gapMinutes: 0,
    effectiveGapMinutes: 0,
    eligibleAccounts: 0,
  };
  if (!isRecord(raw)) return safe;
  return {
    enabled: typeof raw["enabled"] === "boolean" ? raw["enabled"] : false,
    gapMinutes: isFiniteNumber(raw["gapMinutes"]) && raw["gapMinutes"] > 0 ? raw["gapMinutes"] : 0,
    effectiveGapMinutes:
      isFiniteNumber(raw["effectiveGapMinutes"]) && raw["effectiveGapMinutes"] > 0
        ? raw["effectiveGapMinutes"]
        : 0,
    eligibleAccounts:
      isFiniteNumber(raw["eligibleAccounts"]) && raw["eligibleAccounts"] > 0
        ? Math.floor(raw["eligibleAccounts"])
        : 0,
  };
}

function parseRebalance(rb: unknown): ClaudeAccountSettings["rebalance"] | undefined {
  if (!isRecord(rb) || typeof rb["enabled"] !== "boolean") return undefined;
  const rebalance: NonNullable<ClaudeAccountSettings["rebalance"]> = {
    enabled: rb["enabled"],
    windowMinutes: isFiniteNumber(rb["windowMinutes"]) ? rb["windowMinutes"] : 0,
    minLeftPct: isFiniteNumber(rb["minLeftPct"]) ? rb["minLeftPct"] : 0,
    spreadAbovePct: isFiniteNumber(rb["spreadAbovePct"]) ? rb["spreadAbovePct"] : 0,
  };
  if (isFiniteNumber(rb["perAccountMax"])) rebalance.perAccountMax = rb["perAccountMax"];
  return rebalance;
}

export function parseClaudeSettings(raw: unknown): ClaudeAccountSettings | null {
  if (!isRecord(raw)) return null;
  if (typeof raw["autoSwitch"] !== "boolean") return null;
  if (typeof raw["continuePrompt"] !== "string") return null;
  const settings: ClaudeAccountSettings = {
    autoSwitch: raw["autoSwitch"],
    continuePrompt: raw["continuePrompt"],
    stagger: parseStagger(raw["stagger"]),
  };
  assignDefined(settings, "defaultAccount", optAnyString(raw["defaultAccount"]));
  assignDefined(settings, "watchdogRepair", optBool(raw["watchdogRepair"]));
  assignDefined(settings, "watchdogRepairForcedOff", optBool(raw["watchdogRepairForcedOff"]));
  assignDefined(settings, "rebalance", parseRebalance(raw["rebalance"]));
  assignDefined(settings, "agentBudget", parseAgentBudget(raw["agentBudget"]));
  return settings;
}

function parseAgentBudget(raw: unknown): ClaudeAgentBudgetSettings | undefined {
  if (!isRecord(raw) || typeof raw["enabled"] !== "boolean") return undefined;
  const { high, mid, low, highPct, lowPct } = raw;
  if (!isFiniteNumber(high) || !isFiniteNumber(mid) || !isFiniteNumber(low)) return undefined;
  if (!isFiniteNumber(highPct) || !isFiniteNumber(lowPct)) return undefined;
  return { enabled: raw["enabled"], high, mid, low, highPct, lowPct };
}

function nonNegative(value: unknown): number {
  return isFiniteNumber(value) && value > 0 ? value : 0;
}

function parseActivityFigures(item: Record<string, unknown>): ClaudeAllActivity {
  return {
    liveSessions: nonNegative(item["liveSessions"]),
    liveAgents: nonNegative(item["liveAgents"]),
    tokPerSec: nonNegative(item["tokPerSec"]),
    total5h: nonNegative(item["total5h"]),
    totalToday: nonNegative(item["totalToday"]),
    cacheRead: nonNegative(item["cacheRead"]),
  };
}

function parseActivityAccounts(items: unknown[]): ClaudeAccountActivity[] | null {
  const accounts: ClaudeAccountActivity[] = [];
  for (const item of items) {
    if (!isRecord(item) || typeof item["slot"] !== "string") return null;
    accounts.push({ slot: item["slot"], ...parseActivityFigures(item) });
  }
  return accounts;
}

function applyOptionalActivityFields(snapshot: ClaudeActivitySnapshot, raw: Record<string, unknown>): void {
  const source = raw["source"];
  if (source === "tokens" || source === "unavailable") snapshot.source = source;
  if (typeof raw["pending"] === "boolean") snapshot.pending = raw["pending"];
  const all = raw["all"];
  if (isRecord(all)) snapshot.all = parseActivityFigures(all);
  else if (all === null) snapshot.all = null;
}

export function parseClaudeActivity(raw: unknown): ClaudeActivitySnapshot | null {
  if (!isRecord(raw) || raw["ok"] !== true || !Array.isArray(raw["accounts"])) return null;
  const accounts = parseActivityAccounts(raw["accounts"]);
  if (accounts === null) return null;
  const snapshot: ClaudeActivitySnapshot = { at: msOrZero(raw["at"]), accounts };
  applyOptionalActivityFields(snapshot, raw);
  return snapshot;
}

export function parseClaudeAccountsList(raw: unknown): ClaudeAccountsList | null {
  if (!isRecord(raw) || !Array.isArray(raw["accounts"])) return null;
  const accounts: ClaudeAccount[] = [];
  for (const item of raw["accounts"]) {
    const account = parseClaudeAccount(item);
    if (account === null) return null;
    accounts.push(account);
  }
  const settings = parseClaudeSettings(raw["settings"]);
  if (settings === null) return null;
  return { accounts, settings };
}

function applyUsageExtras(account: ClaudeUsageAccount, raw: Record<string, unknown>): void {
  assignDefined(account, "exhaustedUntil", optMs(raw["exhaustedUntil"]));
  assignDefined(account, "usageFetchedAt", nullOr(raw["usageFetchedAt"], isFiniteNumber));
  assignDefined(account, "usageStale", optBool(raw["usageStale"]));
  assignDefined(account, "usageError", nullOr(raw["usageError"], isString));
  assignDefined(account, "limitSource", nullOr(raw["limitSource"], isLimitSource));
  assignDefined(account, "weeklyLimits", parseWeeklyLimits(raw["weeklyLimits"]));
  for (const key of ["liveSessions", "sessionCap", "agentBudget"] as const) {
    const value = raw[key];
    if (isFiniteNumber(value) && value >= 0) account[key] = value;
  }
}

function isString(value: unknown): value is string {
  return typeof value === "string";
}

export function parseClaudeUsageAccount(raw: unknown): ClaudeUsageAccount | null {
  if (!isRecord(raw)) return null;
  const base = readAccountBase(raw);
  if (base === null) return null;
  const usageKnown = raw["usageKnown"];
  if (typeof usageKnown !== "boolean") return null;
  const account: ClaudeUsageAccount = {
    id: base.id,
    label: base.label,
    enabled: base.enabled,
    order: base.order,
    signedIn: base.signedIn,
    email: typeof raw["email"] === "string" ? raw["email"] : "",
    plan: typeof raw["plan"] === "string" ? raw["plan"] : "",
    usageKnown,
    sessionPct: nullablePct(raw["sessionPct"]),
    weeklyPct: nullablePct(raw["weeklyPct"]),
    sessionResetsAt: nullableMs(raw["sessionResetsAt"]),
    weeklyResetsAt: nullableMs(raw["weeklyResetsAt"]),
    nextPrimeAt: msOrZero(raw["nextPrimeAt"]),
    lastPrimeAt: msOrZero(raw["lastPrimeAt"]),
    status: base.status,
  };
  applyUsageExtras(account, raw);
  return account;
}

function isLimitSource(value: unknown): value is LimitSource {
  return value === "usage" || value === "mark" || value === "mark_unconfirmed";
}

function parseWeeklyLimits(raw: unknown): WeeklyLimit[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const limits: WeeklyLimit[] = [];
  for (const item of raw) {
    if (!isRecord(item) || typeof item["label"] !== "string") continue;
    limits.push({
      label: item["label"],
      pct: nullablePct(item["pct"]),
      resetsAt: nullableMs(item["resetsAt"]),
      active: item["active"] === true,
    });
  }
  return limits;
}

export function parseClaudeUsage(raw: unknown): ClaudeUsageAccount[] | null {
  if (!isRecord(raw) || !Array.isArray(raw["accounts"])) return null;
  const accounts: ClaudeUsageAccount[] = [];
  for (const item of raw["accounts"]) {
    const account = parseClaudeUsageAccount(item);
    if (account === null) return null;
    accounts.push(account);
  }
  return accounts;
}

export interface ClaudeNext {
  id: string;
  weeklyResetsAt: number | null;
  weeklyPct: number | null;
  sessionResetsAt: number | null;
  sessionPct: number | null;
  reason: string;
}

function nullableFinite(value: unknown): number | null | undefined {
  if (value === null) return null;
  return isFiniteNumber(value) ? value : undefined;
}

export function parseClaudeNext(raw: unknown): ClaudeNext | null {
  if (!isRecord(raw)) return null;
  const id = raw["id"];
  const reason = raw["reason"];
  if (typeof id !== "string" || id.length === 0) return null;
  if (typeof reason !== "string" || reason.length === 0) return null;
  const weeklyResetsAt = nullableFinite(raw["weeklyResetsAt"]);
  const weeklyPct = nullableFinite(raw["weeklyPct"]);
  const sessionResetsAt = nullableFinite(raw["sessionResetsAt"]);
  const sessionPct = nullableFinite(raw["sessionPct"]);
  if (weeklyResetsAt === undefined || weeklyPct === undefined) return null;
  if (sessionResetsAt === undefined || sessionPct === undefined) return null;
  return { id, weeklyResetsAt, weeklyPct, sessionResetsAt, sessionPct, reason };
}

export interface ClaudeUsageBody {
  accounts: ClaudeUsageAccount[];
  next: ClaudeNext | null;
}

export function parseClaudeUsageBody(raw: unknown): ClaudeUsageBody | null {
  const accounts = parseClaudeUsage(raw);
  if (accounts === null || !isRecord(raw)) return null;
  return { accounts, next: parseClaudeNext(raw["next"]) };
}

export function parseClaudeLoginLaunch(raw: unknown): ClaudeLoginLaunch | null {
  if (!isRecord(raw)) return null;
  const { sessionId, launch, title } = raw;
  if (typeof sessionId !== "string" || sessionId.length === 0) return null;
  if (typeof launch !== "string" || launch.trim().length === 0) return null;
  return { sessionId, launch, title: typeof title === "string" ? title : "" };
}

export function parseClaudeSwitchResult(raw: unknown): ClaudeSwitchResult | null {
  if (!isRecord(raw) || raw["ok"] !== true) return null;
  const { sessionId, fromAccount, toAccount, resumed, held } = raw;
  if (typeof sessionId !== "string" || sessionId.length === 0) return null;
  if (typeof toAccount !== "string" || toAccount.length === 0) return null;
  return {
    ok: true,
    sessionId,
    fromAccount: typeof fromAccount === "string" ? fromAccount : "",
    toAccount,
    resumed: resumed === true,
    ...(held === true ? { held: true } : {}),
  };
}

function parseOkBody(raw: unknown): { ok: true } | null {
  return isRecord(raw) && raw["ok"] === true ? { ok: true } : null;
}

const FAILOVER_STRING_KEYS = ["fromAccount", "toAccount", "nextResetAccount", "state", "targetAccount", "waitReason"] as const;
const FAILOVER_MS_KEYS = ["switchedAt", "nextResetAt", "waitingSince", "nextCheckAt"] as const;

export function parseClaudeFailover(raw: unknown): ClaudeFailover | undefined {
  if (!isRecord(raw)) return undefined;
  if (typeof raw["allExhausted"] !== "boolean") return undefined;
  const failover: ClaudeFailover = { allExhausted: raw["allExhausted"] };
  for (const key of FAILOVER_STRING_KEYS) assignDefined(failover, key, optString(raw[key]));
  for (const key of FAILOVER_MS_KEYS) assignDefined(failover, key, optMs(raw[key]));
  if (raw["held"] === true) failover.held = true;
  if (raw["relaunch"] === true) failover.relaunch = true;
  if (raw["limitConfirmed"] === true) failover.limitConfirmed = true;
  const inputBoxClass = raw["inputBoxClass"];
  if (isInputBoxClass(inputBoxClass)) failover.inputBoxClass = inputBoxClass;
  applyForceFields(failover, raw);
  Object.assign(failover, parseFailoverReport(raw));
  applyApiFallbackFields(failover, raw);
  applyCredentialFields(failover, raw);
  return failover;
}

function applyCredentialFields(failover: ClaudeFailover, raw: Record<string, unknown>): void {
  assignDefined(failover, "credSwitchAt", optMs(raw["credSwitchAt"]));
  assignDefined(failover, "credFrom", optString(raw["credFrom"]));
  assignDefined(failover, "credTo", optString(raw["credTo"]));
  assignDefined(failover, "credKind", optString(raw["credKind"]));
  if (raw["credAllRefused"] === true) failover.credAllRefused = true;
  assignDefined(failover, "credAllRefusedAt", optMs(raw["credAllRefusedAt"]));
  assignDefined(failover, "credWaitAt", optMs(raw["credWaitAt"]));
  assignDefined(failover, "credWaitFrom", optString(raw["credWaitFrom"]));
  assignDefined(failover, "credWaitKind", optString(raw["credWaitKind"]));
}

function applyApiFallbackFields(failover: ClaudeFailover, raw: Record<string, unknown>): void {
  if (raw["apiFallback"] === true) failover.apiFallback = true;
  assignDefined(failover, "apiFallbackAt", optMs(raw["apiFallbackAt"]));
  assignDefined(failover, "apiBackAt", optMs(raw["apiBackAt"]));
  assignDefined(failover, "apiBackAccount", optString(raw["apiBackAccount"]));
}

function applyForceFields(failover: ClaudeFailover, raw: Record<string, unknown>): void {
  assignDefined(failover, "forceAt", optMs(raw["forceAt"]));
  const forceInMs = raw["forceInMs"];
  if (isFiniteNumber(forceInMs)) failover.forceInMs = Math.max(0, forceInMs);
  const forceAction = raw["forceAction"];
  if (forceAction === "switch" || forceAction === "recheck") failover.forceAction = forceAction;
  if (raw["waitCancelled"] === true) failover.waitCancelled = true;
  if (failover.forceAt !== undefined || failover.forceInMs !== undefined) {
    failover.forceReceivedAt = Date.now();
  }
}

export function forceDeadlineMs(f: ClaudeFailover): number | undefined {
  if (f.forceInMs !== undefined && f.forceReceivedAt !== undefined) {
    return f.forceReceivedAt + f.forceInMs;
  }
  return f.forceAt;
}

function isInputBoxClass(value: unknown): value is InputBoxClass {
  return (
    value === "draft" ||
    value === "queued" ||
    value === "prefill" ||
    value === "menu" ||
    value === "nobox"
  );
}

export function parseFailoverReport(raw: Record<string, unknown>): Partial<ClaudeFailover> {
  const report: Partial<ClaudeFailover> = {};
  if (raw["switching"] === true) report.switching = true;
  Object.assign(report, parseFailoverReportUsageBack(raw));
  Object.assign(report, parseFailoverReportContinueHeld(raw));
  const lastFailure = optString(raw["lastFailure"]);
  if (lastFailure !== undefined) report.lastFailure = lastFailure;
  const failedAt = optRfc3339Ms(raw["failedAt"]);
  if (failedAt !== undefined) report.failedAt = failedAt;
  const episodeStartedAt = optMs(raw["episodeStartedAt"]);
  if (episodeStartedAt !== undefined) report.episodeStartedAt = episodeStartedAt;
  return report;
}

function parseFailoverReportUsageBack(raw: Record<string, unknown>): Partial<ClaudeFailover> {
  const report: Partial<ClaudeFailover> = {};
  if (raw["usageBack"] === true) report.usageBack = true;
  const usageBackAt = optMs(raw["usageBackAt"]);
  if (usageBackAt !== undefined) report.usageBackAt = usageBackAt;
  return report;
}

function parseFailoverReportContinueHeld(raw: Record<string, unknown>): Partial<ClaudeFailover> {
  const report: Partial<ClaudeFailover> = {};
  if (raw["continueHeld"] === true) report.continueHeld = true;
  const continueHeldSince = optMs(raw["continueHeldSince"]);
  if (continueHeldSince !== undefined) report.continueHeldSince = continueHeldSince;
  const heldReason = raw["continueHeldReason"];
  if (heldReason === "reset" || heldReason === "unconfirmed" || heldReason === "doubt") report.continueHeldReason = heldReason;
  return report;
}

function withInferenceBackend(
  state: ClaudeSessionState,
  raw: unknown,
  billing: unknown,
  credential: unknown,
): ClaudeSessionState {
  const inferenceBackend = parsePaneBackend(raw);
  if (inferenceBackend !== undefined) state.inferenceBackend = inferenceBackend;
  const inferenceBilling = parsePaneBilling(billing);
  if (inferenceBilling !== undefined) state.inferenceBilling = inferenceBilling;
  if (typeof credential === "string" && credential !== "") state.inferenceCredential = credential;
  return state;
}

export function parseClaudeSessionState(raw: unknown): ClaudeSessionState | null {
  if (!isRecord(raw)) return null;
  const id = raw["id"];
  if (typeof id !== "string" || id.length === 0) return null;
  const claudeAccount = optString(raw["claudeAccount"]);
  const claudeAccountLabel = optString(raw["claudeAccountLabel"]);
  const claudeFailover = parseClaudeFailover(raw["claudeFailover"]);
  if (claudeAccount === undefined && claudeAccountLabel === undefined && claudeFailover === undefined) return null;
  const state: ClaudeSessionState = { id };
  if (claudeAccount !== undefined) state.claudeAccount = claudeAccount;
  if (claudeAccountLabel !== undefined) state.claudeAccountLabel = claudeAccountLabel;
  if (claudeFailover !== undefined) state.claudeFailover = claudeFailover;
  return withInferenceBackend(state, raw["inferenceBackend"], raw["inferenceBilling"], raw["inferenceCredential"]);
}

function isAnyJson(_value: unknown): _value is unknown {
  return true;
}

async function request<T>(
  url: string,
  init: RequestInit,
  parse: (raw: unknown) => T | null,
): Promise<ApiResult<T>> {
  const result = await fetchApiResult<unknown>(url, init, isAnyJson);
  if (result.kind !== "success") return result;
  const parsed = parse(result.data);
  if (parsed === null) {
    return { kind: "protocol", data: null, status: result.status };
  }
  return { kind: "success", data: parsed, status: result.status };
}

function getInit(signal?: AbortSignal): RequestInit {
  return { headers: { ...csrfHeaders() }, signal: signal ?? null };
}

function jsonInit(method: string, body: unknown, signal?: AbortSignal): RequestInit {
  return {
    method,
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    body: JSON.stringify(body),
    signal: signal ?? null,
  };
}

function accountUrl(id: string): string {
  return `${ACCOUNTS_URL}/${encodeURIComponent(id)}`;
}

export function fetchClaudeAccounts(
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeAccountsList>> {
  return request(ACCOUNTS_URL, getInit(signal), parseClaudeAccountsList);
}

export function createClaudeAccount(
  body: { id: string; label: string },
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeAccount>> {
  return request(
    ACCOUNTS_URL,
    jsonInit("POST", { id: body.id, label: body.label }, signal),
    parseClaudeAccount,
  );
}

export function patchClaudeAccount(
  id: string,
  patch: ClaudeAccountPatch,
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeAccount>> {
  const body: ClaudeAccountPatch = {};
  if (patch.label !== undefined) body.label = patch.label;
  if (patch.enabled !== undefined) body.enabled = patch.enabled;
  if (patch.order !== undefined) body.order = patch.order;
  if (patch.lastResort !== undefined) body.lastResort = patch.lastResort;
  return request(accountUrl(id), jsonInit("PATCH", body, signal), parseClaudeAccount);
}

export function deleteClaudeAccount(
  id: string,
  signal?: AbortSignal,
): Promise<ApiResult<{ ok: true }>> {
  return request(
    accountUrl(id),
    { method: "DELETE", headers: { ...csrfHeaders() }, signal: signal ?? null },
    parseOkBody,
  );
}

export function loginClaudeAccount(
  id: string,
  opts: { shell?: string; cols?: number; rows?: number } = {},
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeLoginLaunch>> {
  const body: { shell?: string; cols?: number; rows?: number } = {};
  if (opts.shell !== undefined) body.shell = opts.shell;
  if (opts.cols !== undefined) body.cols = opts.cols;
  if (opts.rows !== undefined) body.rows = opts.rows;
  return request(
    `${accountUrl(id)}/login`,
    jsonInit("POST", body, signal),
    parseClaudeLoginLaunch,
  );
}

export function fetchClaudeSettings(
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeAccountSettings>> {
  return request(`${ACCOUNTS_URL}/settings`, getInit(signal), parseClaudeSettings);
}

function rebalanceBody(
  patch: NonNullable<ClaudeSettingsPatch["rebalance"]>,
): { spreadAbovePct?: number; perAccountMax?: number } | undefined {
  const rebalance: { spreadAbovePct?: number; perAccountMax?: number } = {};
  if (patch.spreadAbovePct !== undefined) rebalance.spreadAbovePct = patch.spreadAbovePct;
  if (patch.perAccountMax !== undefined) rebalance.perAccountMax = patch.perAccountMax;
  return Object.keys(rebalance).length > 0 ? rebalance : undefined;
}

function staggerBody(
  patch: NonNullable<ClaudeSettingsPatch["stagger"]>,
): { enabled?: boolean; gapMinutes?: number } {
  const stagger: { enabled?: boolean; gapMinutes?: number } = {};
  if (patch.enabled !== undefined) stagger.enabled = patch.enabled;
  if (patch.gapMinutes !== undefined) stagger.gapMinutes = patch.gapMinutes;
  return stagger;
}

export function putClaudeSettings(
  patch: ClaudeSettingsPatch,
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeAccountSettings>> {
  const body: ClaudeSettingsPatch = {};
  if (patch.autoSwitch !== undefined) body.autoSwitch = patch.autoSwitch;
  if (patch.continuePrompt !== undefined) body.continuePrompt = patch.continuePrompt;
  if (patch.defaultAccount !== undefined) body.defaultAccount = patch.defaultAccount;
  if (patch.watchdogRepair !== undefined) body.watchdogRepair = patch.watchdogRepair;
  const rebalance = patch.rebalance === undefined ? undefined : rebalanceBody(patch.rebalance);
  if (rebalance !== undefined) body.rebalance = rebalance;
  if (patch.stagger !== undefined) body.stagger = staggerBody(patch.stagger);
  return request(
    `${ACCOUNTS_URL}/settings`,
    jsonInit("PUT", body, signal),
    parseClaudeSettings,
  );
}

export function fetchClaudeUsage(
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeUsageBody>> {
  return request(`${ACCOUNTS_URL}/usage`, getInit(signal), parseClaudeUsageBody);
}

export function fetchClaudeActivity(
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeActivitySnapshot>> {
  return request(`${ACCOUNTS_URL}/activity`, getInit(signal), parseClaudeActivity);
}

export function switchSessionClaudeAccount(
  sessionId: string,
  account: string,
  signal?: AbortSignal,
): Promise<ApiResult<ClaudeSwitchResult>> {
  return request(
    `/api/terminal/sessions/${encodeURIComponent(sessionId)}/claude-account`,
    jsonInit("POST", { account }, signal),
    parseClaudeSwitchResult,
  );
}

export function cancelSessionClaudeSwitchHold(
  sessionId: string,
  signal?: AbortSignal,
): Promise<ApiResult<{ ok: true }>> {
  return request(
    `/api/terminal/sessions/${encodeURIComponent(sessionId)}/claude-account/hold`,
    { method: "DELETE", headers: { ...csrfHeaders() }, signal: signal ?? null },
    parseOkBody,
  );
}

export function forceSessionClaudeFailoverNow(
  sessionId: string,
  signal?: AbortSignal,
): Promise<ApiResult<{ ok: true }>> {
  return request(
    `/api/terminal/sessions/${encodeURIComponent(sessionId)}/claude-account/failover/now`,
    jsonInit("POST", {}, signal),
    parseOkBody,
  );
}

export function cancelSessionClaudeFailover(
  sessionId: string,
  signal?: AbortSignal,
): Promise<ApiResult<{ ok: true }>> {
  return request(
    `/api/terminal/sessions/${encodeURIComponent(sessionId)}/claude-account/failover`,
    { method: "DELETE", headers: { ...csrfHeaders() }, signal: signal ?? null },
    parseOkBody,
  );
}

export function isWaitEnded(result: ApiResult<unknown>): boolean {
  return result.kind === "http" && result.status === 409;
}

const ERROR_MESSAGES: Readonly<Record<string, string>> = {
  claude_invalid_body: "The daemon rejected the request as malformed.",
  claude_account_invalid:
    "That account ID or label isn't valid. IDs use lowercase letters, digits and dashes.",
  claude_account_agent_mismatch:
    "Claude accounts can only be used with the Claude Code agent.",
  claude_session_not_claude: "This session isn't running Claude Code.",
  claude_account_not_found: "That Claude account no longer exists.",
  claude_account_exists: "A Claude account with that ID already exists.",
  claude_account_default: "The default account can't be renamed or removed.",
  claude_account_ungoverned:
    "This account's settings aren't linked to your governed Claude settings — remove and re-add it",
  claude_account_disabled: "That account is disabled — enable it first.",
  claude_account_signed_out: "That account isn't signed in — sign in first.",
  claude_account_current: "This session is already using that account.",
  claude_account_none_available:
    "No other Claude account has usage available right now.",
  claude_session_not_resumable:
    "This session can't be resumed on another account yet.",
  claude_switch_not_held: "No account switch is waiting in this session.",
  claude_switch_in_progress:
    "An account switch is already in progress for this session.",
  claude_body_too_large: "The request was too large for the daemon to accept.",
  claude_switch_failed: "Switching accounts failed — try again.",
  claude_account_failed: "The daemon couldn't complete the Claude account request — try again.",
  claude_inference_restart: "Restart this pane to apply the new inference setting.",
  claude_inference_refused:
    "The inference setting does not allow this agent. Change Terminal settings > Inference.",
  inference_refused:
    "The inference setting does not allow this agent. Change Terminal settings > Inference.",
  claude_inference_hosted:
    "Claude Code cannot use SigmaShake credits. Pick your Claude plan or an API key in Terminal settings > Inference.",
  inference_claude_hosted:
    "Claude Code cannot use SigmaShake credits. Pick your Claude plan or an API key in Terminal settings > Inference.",
};

export function claudeErrorMessage(failure: ClaudeApiFailure): string {
  switch (failure.kind) {
    case "transport":
      return "Could not reach the daemon — check your connection and try again.";
    case "protocol":
      return "The daemon returned an unexpected response — try again.";
    case "http": {
      const known = failure.code !== undefined ? ERROR_MESSAGES[failure.code] : undefined;
      if (known !== undefined) return known;
      return `The daemon rejected the request (HTTP ${failure.status}).`;
    }
  }
}
