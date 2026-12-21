import type { ContinueOnApiOffer, ContinueOnApiTarget } from "./continueOnApi";
import { credentialRefusalReason } from "./credentialRefusal";
import { apiBackendName } from "./paneBackend";
import {
  parseClaudeSessionState,
  type ClaudeAccount,
  type ClaudeAccountStatus,
  type ClaudeFailover,
  type ClaudeNext,
  type ClaudeSessionState,
  type ClaudeUsageAccount,
  type LimitSource,
  type StatusSignals,
  type WeeklyLimit,
  forceDeadlineMs,
} from "./claudeAccountsClient";

export type { ClaudeNext };

export const CLAUDE_USAGE_POLL_MS = 60_000;

export const USAGE_STALE_MS = 4 * 60_000;

export const NO_WEEKLY_LIMIT_TEXT = "No weekly limit reported";

const FAILOVER_NOTICE_MAX_AGE_MS = 30 * 60_000;

function firstChar(text: string): string {
  return Array.from(text)[0] ?? "";
}

export function maskEmail(email: string): string {
  const trimmed = email.trim();
  if (trimmed.length === 0) return "";
  const at = trimmed.lastIndexOf("@");
  if (at < 0) return `${firstChar(trimmed)}•••`;
  const local = trimmed.slice(0, at);
  const domain = trimmed.slice(at + 1);
  if (local === "•••") return `•••@${domain}`;
  return `${firstChar(local)}•••@${domain}`;
}

export function maskAccountLabel(label: string): string {
  if (!label.includes("@")) return label;
  return label
    .split(",")
    .map((part) => (part.includes("@") ? maskEmail(part) : part.trim()))
    .join(", ");
}

export function percentLeft(pct: number | null | undefined): number | null {
  if (typeof pct !== "number" || !Number.isFinite(pct)) return null;
  const used = Math.min(100, Math.max(0, pct));
  return Math.round(100 - used);
}

export function formatPercentLeft(pct: number | null | undefined): string {
  const left = percentLeft(pct);
  return left === null ? "Usage unknown" : `${left}% left`;
}

export const USAGE_WARN_PCT = 75;
export const USAGE_CRIT_PCT = 90;

export type UsageLevel = "ok" | "warn" | "crit" | "unknown";

export function usageLevel(pct: number | null | undefined): UsageLevel {
  if (typeof pct !== "number" || !Number.isFinite(pct)) return "unknown";
  if (pct >= USAGE_CRIT_PCT) return "crit";
  if (pct >= USAGE_WARN_PCT) return "warn";
  return "ok";
}

export interface TimeFormatOptions {
  now?: number;
  locale?: string | string[];
  timeZone?: string;
}

function normalizeSpaces(text: string): string {
  return text.replace(/[  ]/g, " ");
}

function dayIndex(ms: number, timeZone: string | undefined): number {
  const parts = new Intl.DateTimeFormat("en-US", {
    year: "numeric",
    month: "numeric",
    day: "numeric",
    ...(timeZone !== undefined ? { timeZone } : {}),
  }).formatToParts(ms);
  const get = (type: string): number =>
    Number(parts.find((p) => p.type === type)?.value ?? "0");
  return Math.floor(Date.UTC(get("year"), get("month") - 1, get("day")) / 86_400_000);
}

export function formatResetTime(ms: number, opts: TimeFormatOptions = {}): string {
  if (!Number.isFinite(ms)) return "";
  const now = opts.now ?? Date.now();
  const tz = opts.timeZone;
  const zone = tz !== undefined ? { timeZone: tz } : {};
  const diffDays = dayIndex(ms, tz) - dayIndex(now, tz);
  let fmt: Intl.DateTimeFormat;
  if (diffDays === 0) {
    fmt = new Intl.DateTimeFormat(opts.locale, {
      hour: "numeric",
      minute: "2-digit",
      ...zone,
    });
  } else if (diffDays > 0 && diffDays < 7) {
    fmt = new Intl.DateTimeFormat(opts.locale, {
      weekday: "short",
      hour: "numeric",
      minute: "2-digit",
      ...zone,
    });
  } else {
    fmt = new Intl.DateTimeFormat(opts.locale, {
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
      ...zone,
    });
  }
  return normalizeSpaces(fmt.format(ms));
}

export function formatResetDayTime(ms: number, opts: TimeFormatOptions = {}): string {
  if (!Number.isFinite(ms)) return "";
  const now = opts.now ?? Date.now();
  const tz = opts.timeZone;
  const zone = tz !== undefined ? { timeZone: tz } : {};
  const diffDays = dayIndex(ms, tz) - dayIndex(now, tz);
  const withDate = diffDays < 0 || diffDays >= 7;
  const fmt = new Intl.DateTimeFormat(opts.locale, {
    weekday: "short",
    ...(withDate ? { month: "short", day: "numeric" } : {}),
    hour: "numeric",
    minute: "2-digit",
    ...zone,
  });
  return normalizeSpaces(fmt.format(ms));
}

export interface StatusLike extends StatusSignals {
  status: ClaudeAccountStatus;
  exhaustedUntil?: number | undefined;
}

export function weeklyReadings(
  source: Pick<StatusSignals, "weeklyLimits" | "weeklyPct" | "weeklyResetsAt">,
): WeeklyLimit[] {
  if (source.weeklyLimits !== undefined) return source.weeklyLimits;
  const pct = source.weeklyPct;
  if (typeof pct === "number" && Number.isFinite(pct)) {
    return [{ label: "", pct, resetsAt: source.weeklyResetsAt ?? null, active: true }];
  }
  return [];
}

function usageBelowLimit(account: StatusSignals): boolean {
  if (account.usageKnown !== true) return false;
  const session = account.sessionPct;
  if (typeof session !== "number" || !Number.isFinite(session) || session >= 100) return false;
  return !weeklyReadings(account).some(
    (w) => w.active && typeof w.pct === "number" && w.pct >= 100,
  );
}

function isMarkSource(source: LimitSource | null | undefined): boolean {
  return source === "mark" || source === "mark_unconfirmed";
}

export function effectiveStatus(
  account: StatusLike,
  now: number = Date.now(),
): ClaudeAccountStatus {
  if (account.status !== "limited") return account.status;
  if (account.exhaustedUntil !== undefined) {
    return account.exhaustedUntil <= now ? "active" : "limited";
  }
  if (isMarkSource(account.limitSource)) return "limited";
  return usageBelowLimit(account) ? "active" : "limited";
}

function limitResetAt(account: StatusLike, now: number): number | null {
  const weekly =
    account.weeklyLimits !== undefined
      ? account.weeklyLimits.filter((w) => w.active).map((w) => w.resetsAt)
      : [account.weeklyResetsAt ?? null];
  const provider = earliest(
    [account.sessionResetsAt ?? null, ...weekly].map((v) => (v !== null && v > now ? v : null)),
  );
  return provider ?? account.exhaustedUntil ?? null;
}

export function statusChipText(
  account: StatusLike,
  opts: TimeFormatOptions = {},
): string {
  const now = opts.now ?? Date.now();
  switch (effectiveStatus(account, now)) {
    case "active":
      return "Active";
    case "limited": {
      const resetAt = limitResetAt(account, now);
      return resetAt !== null
        ? `Limit reached · resets ${formatResetTime(resetAt, { ...opts, now })}`
        : "Limit reached";
    }
    case "signed_out":
      return "Not signed in";
    case "disabled":
      return "Disabled";
  }
}

export function sortAccounts<T extends { id: string; order: number }>(
  accounts: readonly T[],
): T[] {
  return [...accounts].sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
}

export function planMove(
  accounts: readonly ClaudeAccount[],
  id: string,
  direction: -1 | 1,
): Array<{ id: string; order: number }> | null {
  const sorted = sortAccounts(accounts);
  const i = sorted.findIndex((a) => a.id === id);
  const j = i + direction;
  if (i < 0 || j < 0 || j >= sorted.length) return null;
  const a = sorted[i];
  const b = sorted[j];
  if (a === undefined || b === undefined) return null;
  if (a.order !== b.order) {
    return [
      { id: a.id, order: b.order },
      { id: b.id, order: a.order },
    ];
  }
  const swapped = [...sorted];
  swapped[i] = b;
  swapped[j] = a;
  const plan: Array<{ id: string; order: number }> = [];
  swapped.forEach((acct, index) => {
    const order = index + 1;
    if (acct.order !== order) plan.push({ id: acct.id, order });
  });
  return plan;
}

export const CLAUDE_ACCOUNT_ID_PATTERN = /^[a-z0-9][a-z0-9-]{0,31}$/;
export const CLAUDE_RESERVED_ACCOUNT_IDS: readonly string[] = ["default", "auto"];
export const CLAUDE_LABEL_MAX_BYTES = 64;
export const CLAUDE_PROMPT_MAX_BYTES = 500;

function utf8Bytes(text: string): number {
  return new TextEncoder().encode(text).length;
}

function hasControlChar(text: string): boolean {
  for (const ch of text) {
    const cp = ch.codePointAt(0) ?? 0;
    if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f) || cp === 0x2028 || cp === 0x2029) {
      return true;
    }
  }
  return false;
}

export function validateAccountId(id: string): string | null {
  if (CLAUDE_RESERVED_ACCOUNT_IDS.includes(id)) {
    return `"${id}" is reserved — choose a different ID.`;
  }
  if (!CLAUDE_ACCOUNT_ID_PATTERN.test(id)) {
    return "ID must be 1-32 characters: lowercase letters, digits and dashes, starting with a letter or digit.";
  }
  return null;
}

function validateText(
  field: string,
  text: string,
  maxBytes: number,
): string | null {
  if (hasControlChar(text)) return `${field} must not contain control characters.`;
  const trimmed = text.trim();
  if (trimmed.length === 0) return `${field} can't be empty.`;
  if (utf8Bytes(trimmed) > maxBytes) return `${field} must be at most ${maxBytes} bytes.`;
  return null;
}

export function validateAccountLabel(label: string): string | null {
  return validateText("Label", label, CLAUDE_LABEL_MAX_BYTES);
}

export function validateContinuePrompt(prompt: string): string | null {
  return validateText("Continue prompt", prompt, CLAUDE_PROMPT_MAX_BYTES);
}

export const SPREAD_ABOVE_MIN_PCT = 50;
export const SPREAD_ABOVE_MAX_PCT = 95;
export const SPREAD_ABOVE_DEFAULT_PCT = 70;

export function parseSpreadAbovePct(
  text: string,
): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = text.trim();
  const value = /^\d+$/.test(trimmed) ? Number(trimmed) : Number.NaN;
  if (!Number.isInteger(value) || value < SPREAD_ABOVE_MIN_PCT || value > SPREAD_ABOVE_MAX_PCT) {
    return {
      ok: false,
      error: `Enter a whole number from ${SPREAD_ABOVE_MIN_PCT} to ${SPREAD_ABOVE_MAX_PCT}.`,
    };
  }
  return { ok: true, value };
}

export const SESSION_CAP_MAX = 64;

export function parsePerAccountMax(
  text: string,
): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = text.trim();
  const value = /^\d+$/.test(trimmed) ? Number(trimmed) : Number.NaN;
  if (!Number.isInteger(value) || value > SESSION_CAP_MAX) {
    return { ok: false, error: `Enter a whole number from 0 (auto) to ${SESSION_CAP_MAX}.` };
  }
  return { ok: true, value };
}

export function formatCompactCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0";
  const units: Array<[number, string]> = [
    [1e9, "B"],
    [1e6, "M"],
    [1e3, "k"],
  ];
  for (const [size, suffix] of units) {
    if (n >= size) {
      const v = Math.round((n / size) * 10) / 10;
      if (v >= 1000 && suffix !== "B") return formatCompactCount(size * 1000);
      return `${v.toFixed(1)}${suffix}`;
    }
  }
  return String(Math.round(n));
}

export function formatTokPerSec(n: number): string {
  return Number.isFinite(n) && n > 0 ? n.toFixed(1) : "0.0";
}

export function suggestAccountId(label: string): string {
  const slug = label
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 32)
    .replace(/-+$/g, "");
  return validateAccountId(slug) === null ? slug : "";
}

export type UsageWindowKey = "session" | "weekly";

export interface PooledSegment {
  id: string;
  label: string;
  leftPct: number | null;
}

export interface PooledRow {
  id: string;
  label: string;
  plan: string;
  signedIn: boolean;
  leftPct: number | null;
  resetsAt: number | null;
}

export interface PooledWindow {
  key: string;
  title: string;
  caption: string;
  pooledLeftPct: number | null;
  segments: PooledSegment[];
  rows: PooledRow[];
}

interface Reading {
  pct: number | null;
  resetsAt: number | null;
}

const ALL_MODELS_LABEL = "All models";

function pooledWindow(
  ordered: readonly ClaudeUsageAccount[],
  meta: { key: string; title: string; caption: string },
  read: (account: ClaudeUsageAccount) => Reading,
): PooledWindow | null {
  const lefts: number[] = [];
  const segments: PooledSegment[] = [];
  const rows: PooledRow[] = [];
  for (const account of ordered) {
    const { pct, resetsAt } = read(account);
    const leftPct = percentLeft(pct);
    if (pct !== null && Number.isFinite(pct)) {
      lefts.push(100 - Math.min(100, Math.max(0, pct)));
    }
    const label = maskAccountLabel(account.label);
    segments.push({ id: account.id, label, leftPct });
    rows.push({
      id: account.id,
      label,
      plan: account.plan,
      signedIn: account.signedIn,
      leftPct,
      resetsAt,
    });
  }
  if (lefts.length === 0) return null;
  rows.sort((a, b) => {
    if (a.resetsAt === null && b.resetsAt === null) return 0;
    if (a.resetsAt === null) return 1;
    if (b.resetsAt === null) return -1;
    return a.resetsAt - b.resetsAt;
  });
  const mean = lefts.reduce((sum, v) => sum + v, 0) / lefts.length;
  return { ...meta, pooledLeftPct: Math.round(mean), segments, rows };
}

export function weeklyName(label: string): string {
  return label === "" ? "Weekly" : `Weekly · ${label}`;
}

function weeklyLabel(w: WeeklyLimit): string {
  return w.label === "" ? ALL_MODELS_LABEL : w.label;
}

export const SESSION_WINDOW_KEY = "session";

const SESSION_META = { key: SESSION_WINDOW_KEY, title: "Session", caption: "5-hour window" };

function sessionReading(a: ClaudeUsageAccount): Reading {
  return a.usageKnown ? { pct: a.sessionPct, resetsAt: a.sessionResetsAt } : { pct: null, resetsAt: null };
}

function usableWeekly(a: ClaudeUsageAccount): WeeklyLimit[] {
  return a.usageKnown ? weeklyReadings(a) : [];
}

function collectWeeklyLabels(ordered: readonly ClaudeUsageAccount[]): {
  labels: string[];
  labelled: boolean;
} {
  const labels: string[] = [];
  let labelled = false;
  for (const account of ordered) {
    for (const w of usableWeekly(account)) {
      const label = weeklyLabel(w);
      if (!labels.includes(label)) labels.push(label);
      if (w.label !== "") labelled = true;
    }
  }
  labels.sort((a, b) => Number(b === ALL_MODELS_LABEL) - Number(a === ALL_MODELS_LABEL));
  return { labels, labelled };
}

function weeklyWindowOf(
  ordered: readonly ClaudeUsageAccount[],
  label: string,
  labelled: boolean,
): PooledWindow | null {
  const overall = label === ALL_MODELS_LABEL;
  return pooledWindow(
    ordered,
    {
      key: overall ? "weekly" : `weekly:${label}`,
      title: overall ? "Weekly" : `Weekly · ${label}`,
      caption: labelled ? `7-day window · ${label}` : "7-day window",
    },
    (a) => {
      const found = usableWeekly(a).find((w) => weeklyLabel(w) === label);
      return found === undefined ? { pct: null, resetsAt: null } : { pct: found.pct, resetsAt: found.resetsAt };
    },
  );
}

export function buildPooledWindows(
  accounts: readonly ClaudeUsageAccount[],
): PooledWindow[] {
  const ordered = sortAccounts(
    groupSlots(accounts).map((g) => ({ ...g.source, label: g.named.label })),
  );
  const windows: PooledWindow[] = [];
  const session = pooledWindow(ordered, SESSION_META, sessionReading);
  if (session !== null) windows.push(session);

  const { labels, labelled } = collectWeeklyLabels(ordered);
  for (const label of labels) {
    const weekly = weeklyWindowOf(ordered, label, labelled);
    if (weekly !== null) windows.push(weekly);
  }
  if (session !== null && windows.length === 1) {
    windows.push({ key: "weekly", title: "Weekly", caption: "7-day window", pooledLeftPct: null, segments: [], rows: [] });
  }
  return windows;
}

export const CLAUDE_DEFAULT_ACCOUNT_ID = "default";

export interface UsageBarEntry {
  key: string;
  id: string;
  slotIds: readonly string[];
  name: string;
  fullName: string;
  email: string;
  plan: string;
  isDefault: boolean;
  status: ClaudeAccountStatus;
  usageKnown: boolean;
  sessionPct: number | null;
  weeklyPct: number | null;
  sessionResetsAt: number | null;
  weeklyResetsAt: number | null;
  exhaustedUntil: number | null;
  nextResetAt: number | null;
  limitSource: LimitSource | null;
  stale: boolean;
  staleMinutes: number | null;
  usageError: string | null;
  weeklyLimits: WeeklyLimit[];
  nextPrimeAt: number;
  lastPrimeAt: number;
  nextPick?: string;
}

export const CLAUDE_WINDOW_MS = 5 * 60 * 60_000;

function windowRunning(e: UsageBarEntry, now: number): boolean {
  return e.sessionResetsAt !== null && e.sessionResetsAt > now;
}

export function isWindowIdle(e: UsageBarEntry, now: number): boolean {
  return e.status === "active" && !windowRunning(e, now);
}

export function formatClock(ms: number, opts: TimeFormatOptions = {}): string {
  if (!Number.isFinite(ms)) return "";
  return normalizeSpaces(
    new Intl.DateTimeFormat(opts.locale, {
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
      ...(opts.timeZone !== undefined ? { timeZone: opts.timeZone } : {}),
    }).format(ms),
  );
}

function slotScore(a: ClaudeUsageAccount): number {
  return (a.enabled ? 4 : 0) + (a.signedIn ? 2 : 0) + (a.usageKnown ? 1 : 0);
}

function earliest(values: ReadonlyArray<number | null>): number | null {
  let best: number | null = null;
  for (const v of values) {
    if (v !== null && Number.isFinite(v) && (best === null || v < best)) best = v;
  }
  return best;
}

interface SlotGroup {
  key: string;
  members: readonly ClaudeUsageAccount[];
  source: ClaudeUsageAccount;
  named: ClaudeUsageAccount;
}

function groupSlots(accounts: readonly ClaudeUsageAccount[]): SlotGroup[] {
  const groups = new Map<string, ClaudeUsageAccount[]>();
  for (const account of sortAccounts(accounts)) {
    const mail = account.email.trim().toLowerCase();
    const key = mail.length > 0 ? mail : `id:${account.id}`;
    const members = groups.get(key);
    if (members === undefined) groups.set(key, [account]);
    else members.push(account);
  }
  return Array.from(groups, ([key, members]) => {
    let source = members[0] as ClaudeUsageAccount;
    for (const slot of members) {
      if (slotScore(slot) > slotScore(source)) source = slot;
    }
    const named = members.find((a) => a.id !== CLAUDE_DEFAULT_ACCOUNT_ID) ?? source;
    return { key, members, source, named };
  });
}

function entryName(named: ClaudeUsageAccount, email: string): string {
  const label = named.label.trim();
  return maskAccountLabel(label.length > 0 ? label : email.length > 0 ? email : named.id);
}

function primeTimes(group: readonly ClaudeUsageAccount[]): { nextPrimeAt: number; lastPrimeAt: number } {
  const primeSlots = group.filter((a) => a.id !== CLAUDE_DEFAULT_ACCOUNT_ID);
  const primeFrom = primeSlots.length > 0 ? primeSlots.slice(0, 1) : group;
  return {
    nextPrimeAt: Math.max(0, ...primeFrom.map((a) => a.nextPrimeAt ?? 0)),
    lastPrimeAt: Math.max(0, ...primeFrom.map((a) => a.lastPrimeAt ?? 0)),
  };
}

function staleness(
  source: ClaudeUsageAccount,
  showsUsage: boolean,
  now: number,
): { stale: boolean; staleMinutes: number | null } {
  const fetchedAt = typeof source.usageFetchedAt === "number" ? source.usageFetchedAt : null;
  const ageMs = fetchedAt === null ? null : now - fetchedAt;
  const stale =
    showsUsage && (source.usageStale === true || (ageMs !== null && ageMs > USAGE_STALE_MS));
  return {
    stale,
    staleMinutes: stale && ageMs !== null ? Math.max(0, Math.floor(ageMs / 60_000)) : null,
  };
}

function entryNextReset(
  source: ClaudeUsageAccount,
  status: ClaudeAccountStatus,
  showsUsage: boolean,
  now: number,
  exhaustedUntil: number | null,
  resets: ReadonlyArray<number | null>,
): number | null {
  if (status !== "limited") return earliest(resets);
  return showsUsage ? limitResetAt(source, now) : exhaustedUntil;
}

function usageFigures(
  source: ClaudeUsageAccount,
  showsUsage: boolean,
): Pick<
  UsageBarEntry,
  "sessionPct" | "weeklyPct" | "sessionResetsAt" | "weeklyResetsAt" | "weeklyLimits"
> {
  if (!showsUsage) {
    return { sessionPct: null, weeklyPct: null, sessionResetsAt: null, weeklyResetsAt: null, weeklyLimits: [] };
  }
  return {
    sessionPct: source.sessionPct,
    weeklyPct: source.weeklyPct,
    sessionResetsAt: source.sessionResetsAt,
    weeklyResetsAt: source.weeklyResetsAt,
    weeklyLimits: weeklyReadings(source),
  };
}

function limitFields(
  source: ClaudeUsageAccount,
  status: ClaudeAccountStatus,
  showsUsage: boolean,
  now: number,
  figures: Pick<UsageBarEntry, "sessionResetsAt" | "weeklyResetsAt">,
): Pick<UsageBarEntry, "exhaustedUntil" | "nextResetAt" | "limitSource" | "usageError"> {
  const limited = status === "limited";
  const exhaustedUntil = limited ? (source.exhaustedUntil ?? null) : null;
  return {
    exhaustedUntil,
    nextResetAt: entryNextReset(source, status, showsUsage, now, exhaustedUntil, [
      figures.sessionResetsAt,
      figures.weeklyResetsAt,
    ]),
    limitSource: limited ? (source.limitSource ?? null) : null,
    usageError: limited || status === "active" ? (source.usageError ?? null) : null,
  };
}

function entryFromGroup(
  { key, members: group, source, named }: SlotGroup,
  now: number,
  defaultAccount: string,
): UsageBarEntry {
  const defaultId = defaultAccount.length > 0 ? defaultAccount : CLAUDE_DEFAULT_ACCOUNT_ID;
  const email = (group.find((a) => a.email.trim().length > 0)?.email ?? "").trim();
  const fullName = entryName(named, email);
  const status = effectiveStatus(source, now);
  const showsUsage = source.usageKnown && (status === "active" || status === "limited");
  const figures = usageFigures(source, showsUsage);
  return {
    key,
    id: source.id,
    slotIds: group.map((a) => a.id),
    name: fullName,
    fullName,
    email: maskEmail(email),
    plan: source.plan,
    isDefault: group.some((a) => a.id === defaultId),
    status,
    usageKnown: showsUsage,
    ...figures,
    ...limitFields(source, status, showsUsage, now, figures),
    ...staleness(source, showsUsage, now),
    ...primeTimes(group),
  };
}

const RUNNING_USED_MAX_PCT = 75;

function entryRank(e: UsageBarEntry, now: number): number {
  if (e.status === "active") {
    if (!windowRunning(e, now)) return 1;
    return (e.sessionPct ?? 0) <= RUNNING_USED_MAX_PCT ? 0 : 2;
  }
  if (e.status === "limited") return 3;
  return 4;
}

function compareRunning(a: UsageBarEntry, b: UsageBarEntry, now: number): number {
  if (entryRank(a, now) === 0) {
    return (a.sessionResetsAt ?? 0) - (b.sessionResetsAt ?? 0);
  }
  return (a.sessionPct ?? 0) - (b.sessionPct ?? 0);
}

function compareLimited(a: UsageBarEntry, b: UsageBarEntry): number {
  const ka = a.nextResetAt ?? Number.POSITIVE_INFINITY;
  const kb = b.nextResetAt ?? Number.POSITIVE_INFINITY;
  if (ka === kb) return 0;
  return ka < kb ? -1 : 1;
}

function compareSameRank(a: UsageBarEntry, b: UsageBarEntry, now: number): number {
  if (a.status === "active" && windowRunning(a, now) && windowRunning(b, now)) {
    return compareRunning(a, b, now);
  }
  return a.status === "limited" ? compareLimited(a, b) : 0;
}

export function buildUsageEntries(
  accounts: readonly ClaudeUsageAccount[],
  now: number = Date.now(),
  defaultAccount: string = "",
): UsageBarEntry[] {
  const entries = groupSlots(accounts).map((group) => entryFromGroup(group, now, defaultAccount));
  return entries.sort((a, b) => {
    const rank = entryRank(a, now) - entryRank(b, now);
    return rank !== 0 ? rank : compareSameRank(a, b, now);
  });
}

export function nextPickText(next: ClaudeNext, opts: TimeFormatOptions = {}): string {
  const left = percentLeft(next.weeklyPct);
  if (next.weeklyResetsAt !== null && left !== null) {
    return `Next pick: weekly resets ${formatResetDayTime(next.weeklyResetsAt, opts)}, ${left}% left`;
  }
  return `Next pick: ${next.reason}`;
}

export function markNextPick(
  entries: readonly UsageBarEntry[],
  next: ClaudeNext | null | undefined,
  opts: TimeFormatOptions = {},
): UsageBarEntry[] {
  if (next === null || next === undefined) return entries.slice();
  const id = next.id;
  const text = nextPickText(next, opts);
  return entries.map((e) => (e.slotIds.includes(id) ? { ...e, nextPick: text } : e));
}

interface LabelledAccount {
  id: string;
  label: string;
}

export function claudeAccountLabel(
  accounts: readonly LabelledAccount[] | null | undefined,
  id: string | undefined,
): string {
  if (id === undefined || id.length === 0) return "";
  const found = accounts?.find((a) => a.id === id);
  if (found !== undefined && found.label.length > 0) return maskAccountLabel(found.label);
  return id === "default" ? "Default" : id;
}

export function claudeChipLabel(
  claudeAccount: string | undefined,
  accounts: readonly LabelledAccount[] | null | undefined,
  serverLabel?: string,
): string | null {
  if (claudeAccount === undefined || claudeAccount.length === 0) {
    return serverLabel !== undefined && serverLabel.length > 0
      ? maskAccountLabel(serverLabel)
      : null;
  }
  if (claudeAccount === "auto") return "Auto";
  return claudeAccountLabel(accounts, claudeAccount);
}

export interface ClaudeLauncherEntry {
  id: string;
  label: string;
  claudeAccount: string;
  hint?: string;
  disabled: boolean;
}

function loginKey(account: { id: string; email?: string | undefined }): string {
  const mail = (account.email ?? "").trim().toLowerCase();
  return mail.length > 0 ? mail : `id:${account.id}`;
}

function onePerLogin<T extends ClaudeAccount>(sorted: readonly T[]): T[] {
  const rank = (a: T): number =>
    (a.signedIn ? 2 : 0) + (a.id !== CLAUDE_DEFAULT_ACCOUNT_ID ? 1 : 0);
  const best = new Map<string, T>();
  for (const account of sorted) {
    const key = loginKey(account);
    const current = best.get(key);
    if (current === undefined || rank(account) > rank(current)) best.set(key, account);
  }
  return Array.from(best.values());
}

export function buildClaudeLauncherEntries(
  accounts: readonly ClaudeAccount[] | null,
  now: number = Date.now(),
): ClaudeLauncherEntry[] {
  if (accounts === null || accounts.length < 2) return [];
  const entries: ClaudeLauncherEntry[] = [];
  const enabled = onePerLogin(sortAccounts(accounts).filter((a) => a.enabled));
  for (const account of enabled) {
    const entry: ClaudeLauncherEntry = {
      id: `new-claude-account-${account.id}`,
      label: `Claude Code · ${maskAccountLabel(account.label)}`,
      claudeAccount: account.id,
      disabled: !account.signedIn,
    };
    if (!account.signedIn) entry.hint = "not signed in";
    else if (effectiveStatus(account, now) === "limited") entry.hint = "limit reached";
    entries.push(entry);
  }
  if (enabled.length >= 2) {
    entries.push({
      id: "new-claude-account-auto",
      label: "Claude Code · Auto (weekly reset soonest)",
      claudeAccount: "auto",
      disabled: !enabled.some((a) => a.signedIn),
    });
  }
  return entries;
}

export function allExhaustedBannerText(
  nextResetAt: number | undefined,
  nextResetAccountLabel: string,
  opts: TimeFormatOptions = {},
): string {
  const base = "All Claude accounts are out of usage";
  if (nextResetAt === undefined) return base;
  const when = formatResetTime(nextResetAt, opts);
  const who = nextResetAccountLabel.length > 0 ? ` (${nextResetAccountLabel})` : "";
  return `${base} · next reset ${when}${who}`;
}

function canLimit(s: ClaudeAccountStatus): boolean {
  return s === "active" || s === "limited";
}

function mergeLiveAccount(account: ClaudeAccount, live: ClaudeUsageAccount): ClaudeAccount {
  const merged: ClaudeAccount = {
    ...account,
    status: canLimit(account.status) && canLimit(live.status) ? live.status : account.status,
    usageKnown: live.usageKnown,
    sessionPct: live.sessionPct,
    weeklyPct: live.weeklyPct,
    sessionResetsAt: live.sessionResetsAt,
    weeklyResetsAt: live.weeklyResetsAt,
  };
  if (live.exhaustedUntil !== undefined) merged.exhaustedUntil = live.exhaustedUntil;
  else delete merged.exhaustedUntil;
  if (live.weeklyLimits !== undefined) merged.weeklyLimits = live.weeklyLimits;
  if (live.limitSource !== undefined) merged.limitSource = live.limitSource;
  if (merged.email === undefined && live.email.length > 0) merged.email = live.email;
  if (merged.plan === undefined && live.plan.length > 0) merged.plan = live.plan;
  return merged;
}

export function mergeLiveUsage(
  accounts: readonly ClaudeAccount[],
  usage: readonly ClaudeUsageAccount[] | null,
): readonly ClaudeAccount[] {
  if (usage === null) return accounts;
  const byId = new Map(usage.map((u) => [u.id, u] as const));
  return accounts.map((account) => {
    const live = byId.get(account.id);
    return live === undefined ? account : mergeLiveAccount(account, live);
  });
}

export function pickContinueCandidate(
  accounts: readonly ClaudeAccount[] | null,
  now: number,
  excludeIds: readonly string[] = [],
  next: ClaudeNext | null = null,
): ClaudeAccount | null {
  if (accounts === null) return null;
  const blocked = new Set(accounts.filter((a) => excludeIds.includes(a.id)).map(loginKey));
  const eligible = sortAccounts(accounts).filter(
    (a) =>
      a.enabled &&
      a.signedIn &&
      !excludeIds.includes(a.id) &&
      !blocked.has(loginKey(a)) &&
      effectiveStatus(a, now) === "active",
  );
  const nextId = next?.id;
  const named = nextId === undefined ? undefined : eligible.find((a) => a.id === nextId);
  if (named !== undefined) return named;
  return eligible.find((a) => a.lastResort !== true) ?? eligible[0] ?? null;
}

export interface ExhaustedBannerModel {
  key: string;
  sessionId: string;
  text: string;
  candidate: { id: string; label: string } | null;
  apiOffer?: ContinueOnApiOffer;
}

export interface BannerContext extends TimeFormatOptions {
  accounts: readonly ClaudeAccount[] | null;
  focusedSessionId: string | undefined;
  dismissed: ReadonlySet<string>;
  next?: ClaudeNext | null;
  apiTarget?: ContinueOnApiTarget | null;
}

function preferFocused<T extends { sessionId: string }>(
  items: readonly T[],
  focusedSessionId: string | undefined,
): T | null {
  if (focusedSessionId !== undefined) {
    const focused = items.find((i) => i.sessionId === focusedSessionId);
    if (focused !== undefined) return focused;
  }
  return items[0] ?? null;
}

function episodeKeyPart(episodeStartedAt: number | undefined, legacy: number | undefined): string {
  return episodeStartedAt !== undefined ? `e${episodeStartedAt}` : String(legacy ?? 0);
}

export function exhaustedBannerKey(
  sessionId: string,
  nextResetAt: number | undefined,
  episodeStartedAt?: number,
): string {
  return `exhausted:${sessionId}:${episodeKeyPart(episodeStartedAt, nextResetAt)}`;
}

export function waitingBannerKey(
  sessionId: string,
  waitingSince: number | undefined,
  episodeStartedAt?: number,
): string {
  return `waiting:${sessionId}:${episodeKeyPart(episodeStartedAt, waitingSince)}`;
}

export function formatNextCheck(at: number, now: number): string {
  const ms = at - now;
  if (!Number.isFinite(ms) || ms <= 0) return "now";
  if (ms < 60_000) return `in ${Math.max(1, Math.round(ms / 1000))}s`;
  const mins = Math.round(ms / 60_000);
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return h > 0 ? (m > 0 ? `in ${h}h ${m}m` : `in ${h}h`) : `in ${m}m`;
}

export type AutoWait =
  | {
      kind: "countdown";
      sessionId: string;
      action: "switch" | "recheck";
      deadlineMs: number;
      target: string | null;
      held?: true;
    }
  | { kind: "cancelled"; sessionId: string };

export interface WaitingBannerModel {
  key: string;
  sessionId: string;
  text: string;
  held: boolean;
  autoWait?: AutoWait | undefined;
  heldWait?: AutoWait | undefined;
}

const AUTO_WAIT_CANCELLED_LINE = "Auto-switch cancelled. Switch by hand, or wait for the reset.";

export interface AutoWaitView {
  head: string;
  seconds: number | null;
  tail: string;
  counting: boolean;
  actions: boolean;
}

function fixedLine(line: string): AutoWaitView {
  return { head: line, seconds: null, tail: "", counting: false, actions: false };
}

export function autoWaitView(w: AutoWait, nowMs: number, ended = false): AutoWaitView {
  if (w.kind === "cancelled") return fixedLine(AUTO_WAIT_CANCELLED_LINE);
  const left = Math.max(0, Math.ceil((w.deadlineMs - nowMs) / 1000));
  if (ended || left === 0) return fixedLine(w.action === "switch" ? "Switching…" : "Checking…");
  const head =
    w.action === "switch"
      ? `Switching to ${w.target ?? "another account"} in `
      : "Checking the usage limit again in ";
  return { head, seconds: left, tail: " s", counting: true, actions: true };
}

function forceCountdownOf(
  s: ClaudeSessionState,
  f: ClaudeFailover,
  ctx: BannerContext,
): Extract<AutoWait, { kind: "countdown" }> | undefined {
  const deadlineMs = forceDeadlineMs(f);
  if (f.forceAction === undefined || deadlineMs === undefined) return undefined;
  const target =
    f.forceAction === "switch" && f.targetAccount !== undefined
      ? claudeAccountLabel(ctx.accounts, f.targetAccount)
      : null;
  return { kind: "countdown", sessionId: s.id, action: f.forceAction, deadlineMs, target };
}

function autoWaitOf(s: ClaudeSessionState, f: ClaudeFailover, ctx: BannerContext): AutoWait | undefined {
  if (f.held === true) return undefined;
  if (f.waitCancelled === true) return { kind: "cancelled", sessionId: s.id };
  return forceCountdownOf(s, f, ctx);
}

function heldWaitOf(s: ClaudeSessionState, f: ClaudeFailover, ctx: BannerContext): AutoWait | undefined {
  if (f.held !== true || f.forceAction !== "switch") return undefined;
  const w = forceCountdownOf(s, f, ctx);
  return w === undefined ? undefined : { ...w, held: true };
}

const HELD_WAIT_REASON_MAX = 120;

const OUT_OF_USAGE_LEAD = "Out of usage";

function heldWaitReason(state: string | undefined): string {
  const m = /^waiting:\s*(.*)$/s.exec(state ?? "");
  const why = (m?.[1] ?? "").trim();
  if (why === "" || why === "switch when idle" || why === "background task") return "";
  return why.length > HELD_WAIT_REASON_MAX ? `${why.slice(0, HELD_WAIT_REASON_MAX - 1)}…` : why;
}

const LIMIT_NOT_CONFIRMED_STATE = "waiting: limit not confirmed";

const AUTO_WAIT_REASON_TEXT: ReadonlyMap<string, string> = new Map([
  ["waiting: dialog", "waiting: a dialog is open in the window"],
  ["waiting: input box", "waiting: the input box holds text (send or clear your draft)"],
  ["waiting: background task", "waiting for the background task to finish"],
  ["waiting: background shell task", "waiting for a background shell task to finish"],
  ["waiting: idle state not proven on this OS", "waiting because SSG can not prove on this OS that the pane is idle"],
  [LIMIT_NOT_CONFIRMED_STATE, "waiting until SSG can confirm the usage limit"],
]);

const AUTO_WAIT_GENERIC_REASON = "waiting until Claude is idle";

function autoWaitText(state: string | undefined): string {
  return AUTO_WAIT_REASON_TEXT.get(state ?? "") ?? AUTO_WAIT_GENERIC_REASON;
}

function isCancelledAutoWait(f: ClaudeFailover): boolean {
  return f.waitCancelled === true && f.held !== true && !f.allExhausted;
}

function isWaitingFailover(f: ClaudeFailover | undefined): f is ClaudeFailover {
  return (
    f !== undefined &&
    !f.allExhausted &&
    (isCancelledAutoWait(f) || (f.state !== undefined && f.state.startsWith("waiting")))
  );
}

export function isDraftHeldLimit(f: ClaudeFailover | undefined): boolean {
  return (
    f !== undefined &&
    !f.allExhausted &&
    f.held !== true &&
    f.waitReason === "input-box" &&
    f.limitConfirmed === true
  );
}

const SWITCH_TARGET_FORMS = {
  base: { relaunch: "restart Claude", none: "switch accounts", to: "switch to" },
  ing: { relaunch: "restarting Claude", none: "switching accounts", to: "switching to" },
} as const;

function switchTargetText(
  f: ClaudeFailover,
  ctx: BannerContext,
  form: keyof typeof SWITCH_TARGET_FORMS,
): string {
  const words = SWITCH_TARGET_FORMS[form];
  if (f.relaunch === true) return words.relaunch;
  if (f.targetAccount === undefined) return words.none;
  return `${words.to} ${claudeAccountLabel(ctx.accounts, f.targetAccount)}`;
}

function draftHeldText(f: ClaudeFailover, ctx: BannerContext, check: string): string {
  const to = switchTargetText(f, ctx, "base");
  if (f.inputBoxClass === "nobox") {
    return `${OUT_OF_USAGE_LEAD} · needs input: Claude's input box is not visible. Open the pane to ${to}${check}`;
  }
  return `${OUT_OF_USAGE_LEAD} · needs input: send or clear the draft to ${to}${check}`;
}

export function draftHeldNeedsInputLine(
  f: ClaudeFailover,
  accounts: readonly ClaudeAccount[] | null,
): string {
  return draftHeldText(f, { accounts, focusedSessionId: undefined, dismissed: new Set() }, "");
}

function autoWaitBannerText(f: ClaudeFailover, ctx: BannerContext, check: string): string {
  if (f.state === LIMIT_NOT_CONFIRMED_STATE) {
    return `Usage limit not confirmed · ${autoWaitText(f.state)}${check}`;
  }
  const target = switchTargetText(f, ctx, "ing");
  return `${OUT_OF_USAGE_LEAD} · ${autoWaitText(f.state)}, then ${target}${check}`;
}

function waitingBannerText(f: ClaudeFailover, ctx: BannerContext, now: number): string {
  if (!f.state && isCancelledAutoWait(f)) return AUTO_WAIT_CANCELLED_LINE;
  const check = f.nextCheckAt === undefined ? "" : ` (next check ${formatNextCheck(f.nextCheckAt, now)})`;
  if (isDraftHeldLimit(f)) return draftHeldText(f, ctx, check);
  if (f.held !== true) return autoWaitBannerText(f, ctx, check);
  const why = heldWaitReason(f.state);
  const other = f.targetAccount === undefined ? "the other account" : claudeAccountLabel(ctx.accounts, f.targetAccount);
  return `Switching to ${other} when idle${why === "" ? "" : `: ${why}`}${check}`;
}

function waitKeyOf(sessionId: string, f: ClaudeFailover): string {
  const key = waitingBannerKey(sessionId, f.waitingSince, f.episodeStartedAt);
  return !f.state && isCancelledAutoWait(f) ? `${key}:cancelled` : key;
}

export function pickWaitingBanner(
  sessions: readonly ClaudeSessionState[],
  ctx: BannerContext,
): WaitingBannerModel | null {
  const now = ctx.now ?? Date.now();
  const models: WaitingBannerModel[] = [];
  for (const s of sessions) {
    const f = s.claudeFailover;
    if (!isWaitingFailover(f)) continue;
    const key = waitKeyOf(s.id, f);
    if (ctx.dismissed.has(key)) continue;
    models.push({
      key,
      sessionId: s.id,
      text: waitingBannerText(f, ctx, now),
      held: f.held === true,
      autoWait: autoWaitOf(s, f, ctx),
      heldWait: heldWaitOf(s, f, ctx),
    });
  }
  return preferFocused(models, ctx.focusedSessionId);
}

function isLiveExhaustedFailover(
  f: ClaudeFailover | undefined,
  now: number,
): f is ClaudeFailover {
  if (f === undefined || !f.allExhausted) return false;
  if (f.nextResetAt !== undefined && f.nextResetAt <= now) return false;
  return true;
}

function exhaustedCandidateOf(
  s: ClaudeSessionState,
  ctx: BannerContext,
  now: number,
): ExhaustedBannerModel["candidate"] {
  const found = pickContinueCandidate(
    ctx.accounts,
    now,
    s.claudeAccount !== undefined ? [s.claudeAccount] : [],
    ctx.next ?? null,
  );
  return found === null ? null : { id: found.id, label: maskAccountLabel(found.label) };
}

function exhaustedModelOf(
  s: ClaudeSessionState,
  f: ClaudeFailover,
  ctx: BannerContext,
  now: number,
): ExhaustedBannerModel {
  const apiOffer = exhaustedApiOfferOf(s, ctx);
  return {
    key: exhaustedBannerKey(s.id, f.nextResetAt, f.episodeStartedAt),
    sessionId: s.id,
    text: allExhaustedBannerText(
      f.nextResetAt,
      claudeAccountLabel(ctx.accounts, f.nextResetAccount),
      { ...ctx, now },
    ),
    candidate: exhaustedCandidateOf(s, ctx, now),
    ...(apiOffer === null ? {} : { apiOffer }),
  };
}

function exhaustedApiOfferOf(s: ClaudeSessionState, ctx: BannerContext): ContinueOnApiOffer | null {
  if (ctx.apiTarget === undefined || ctx.apiTarget === null) return null;
  if (s.inferenceBilling === "proven") return null;
  const own = claudeAccountLabel(ctx.accounts, s.claudeAccount);
  const server = s.claudeAccountLabel ?? "";
  const accountLabel = own !== "" ? own : server === "" ? "Default" : maskAccountLabel(server);
  return { ...ctx.apiTarget, accountLabel };
}

export function pickExhaustedBanner(
  sessions: readonly ClaudeSessionState[],
  ctx: BannerContext,
): ExhaustedBannerModel | null {
  const now = ctx.now ?? Date.now();
  const models: ExhaustedBannerModel[] = [];
  for (const s of sessions) {
    const f = s.claudeFailover;
    if (!isLiveExhaustedFailover(f, now)) continue;
    const model = exhaustedModelOf(s, f, ctx, now);
    if (ctx.dismissed.has(model.key)) continue;
    models.push(model);
  }
  return preferFocused(models, ctx.focusedSessionId);
}

export type WindowNoticeKind = "usage-out" | "usage-back" | "failed" | "switching" | "waiting" | "switched";

const NOTICE_RANK: Record<WindowNoticeKind, number> = {
  "usage-out": 5,
  "usage-back": 4,
  failed: 4,
  switching: 3,
  waiting: 3,
  switched: 1,
};

export interface WindowFailoverRow {
  windowId: string;
  label: string;
  displayNumber: number;
  sessionIds?: readonly string[] | undefined;
}

export interface WindowNotice {
  key: string;
  kind: WindowNoticeKind;
  windowId: string;
  windowName: string;
  sessionId: string;
  text: string;
  held: boolean;
  candidate: { id: string; label: string } | null;
  at: number | null;
  autoWait?: AutoWait | undefined;
  apiOffer?: ContinueOnApiOffer | undefined;
}

export type BannerWindowNotice = WindowNotice & { kind: Exclude<WindowNoticeKind, "switched"> };

export function windowNoticeName(row: Pick<WindowFailoverRow, "label" | "displayNumber">): string {
  return `Window ${row.displayNumber} (${row.label})`;
}

const FAILURE_REASON_MAX = 120;

type SessionNotice = Omit<WindowNotice, "windowId" | "windowName" | "sessionId" | "text"> & { text: string };

type SessionFailover = NonNullable<ClaudeSessionState["claudeFailover"]>;

function exhaustedNotice(s: ClaudeSessionState, ctx: BannerContext): SessionNotice | null {
  const exhausted = pickExhaustedBanner([s], ctx);
  if (exhausted === null) return null;
  return {
    key: exhausted.key,
    kind: "usage-out",
    text: exhausted.text,
    held: false,
    candidate: exhausted.candidate,
    at: null,
    ...(exhausted.apiOffer === undefined ? {} : { apiOffer: exhausted.apiOffer }),
  };
}

function isPendingWait(f: SessionFailover | undefined): boolean {
  return isWaitingFailover(f);
}

function switchingNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext): SessionNotice | null {
  const key = `switching:${s.id}:${episodeKeyPart(f.episodeStartedAt, f.switchedAt)}`;
  if (ctx.dismissed.has(key)) return null;
  const to = f.targetAccount === undefined ? "another account" : claudeAccountLabel(ctx.accounts, f.targetAccount);
  return { key, kind: "switching", text: `${OUT_OF_USAGE_LEAD} · switching to ${to}`, held: false, candidate: null, at: null };
}

function failureStillShown(f: SessionFailover, now: number): boolean {
  if (f.lastFailure === undefined) return false;
  if (f.failedAt === undefined) return true;
  if (now - f.failedAt > FAILOVER_NOTICE_MAX_AGE_MS) return false;
  return !(f.switchedAt !== undefined && f.switchedAt >= f.failedAt);
}

function usageBackNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext): SessionNotice | null {
  if (f.usageBack !== true || f.allExhausted) return null;
  const key = `usage-back:${s.id}:${f.usageBackAt ?? episodeKeyPart(f.episodeStartedAt, f.failedAt)}`;
  if (ctx.dismissed.has(key)) return null;
  return {
    key,
    kind: "usage-back",
    text: "the limit window has reset - type continue in this window",
    held: false,
    candidate: null,
    at: null,
  };
}

function apiFallbackText(s: ClaudeSessionState): string {
  const named = s.inferenceCredential === undefined ? "" : ` · ${s.inferenceCredential}`;
  if (s.inferenceBackend === "anthropic" && s.inferenceBilling === "pending") {
    return `${apiBackendName(s.inferenceBackend, s.inferenceBilling)}${named} · all accounts limited · waiting for Claude Code to confirm API billing`;
  }
  return `Using ${apiBackendName(s.inferenceBackend)}${named} (all accounts limited)`;
}

function credSwitchNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext, now: number): SessionNotice | null {
  if (f.credSwitchAt === undefined || f.credTo === undefined || f.credTo === "") return null;
  if (now - f.credSwitchAt > FAILOVER_NOTICE_MAX_AGE_MS) return null;
  const key = `cred-switch:${s.id}:${f.credSwitchAt}`;
  if (ctx.dismissed.has(key)) return null;
  const from = f.credFrom === undefined || f.credFrom === "" ? "the previous credential" : f.credFrom;
  const reason = credentialRefusalReason(f.credKind);
  const why = reason === null ? `${from} was refused` : `${from}: ${reason}`;
  return { key, kind: "switching", text: `Switched to ${f.credTo} (${why})`, held: false, candidate: null, at: null };
}

function credAllRefusedNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext, now: number): SessionNotice | null {
  if (f.credAllRefused !== true) return null;
  if (f.credAllRefusedAt !== undefined && now - f.credAllRefusedAt > FAILOVER_NOTICE_MAX_AGE_MS) return null;
  const key = `cred-refused:${s.id}:${f.credAllRefusedAt ?? 0}`;
  if (ctx.dismissed.has(key)) return null;
  const stays = s.inferenceCredential === undefined ? "as it is" : `on ${s.inferenceCredential}`;
  return {
    key,
    kind: "failed",
    text: `Every paid credential is refused or over budget. The window stays ${stays}. Check Terminal settings > Inference.`,
    held: false,
    candidate: null,
    at: null,
  };
}

function credSwitchWaitingNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext): SessionNotice | null {
  if (f.credWaitAt === undefined) return null;
  const key = `cred-wait:${s.id}:${f.credWaitAt}`;
  if (ctx.dismissed.has(key)) return null;
  const from = f.credWaitFrom === undefined || f.credWaitFrom === "" ? "The credential" : f.credWaitFrom;
  const reason = credentialRefusalReason(f.credWaitKind);
  const why = reason === null ? "was refused" : `was refused: ${reason}`;
  return {
    key,
    kind: "switching",
    text: `${from} ${why}. The window will switch to the next credential in a moment.`,
    held: false,
    candidate: null,
    at: null,
  };
}

function apiFallbackNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext): SessionNotice | null {
  if (f.apiFallback !== true) return null;
  const key = `api-fallback:${s.id}:${f.apiFallbackAt ?? 0}`;
  if (ctx.dismissed.has(key)) return null;
  return { key, kind: "switching", text: apiFallbackText(s), held: false, candidate: null, at: null };
}

function apiBackNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext, now: number): SessionNotice | null {
  if (f.apiFallback === true || f.apiBackAt === undefined) return null;
  if (now - f.apiBackAt > FAILOVER_NOTICE_MAX_AGE_MS) return null;
  const key = `api-back:${s.id}:${f.apiBackAt}`;
  if (ctx.dismissed.has(key)) return null;
  const to = f.apiBackAccount === undefined ? "a subscription account" : claudeAccountLabel(ctx.accounts, f.apiBackAccount);
  return { key, kind: "usage-back", text: `Back on ${to}`, held: false, candidate: null, at: null };
}

const CONTINUE_HELD_KEY = "continue-held:";

function continueHeldNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext): SessionNotice | null {
  if (f.continueHeld !== true || f.allExhausted || f.usageBack === true) return null;
  const key = `${CONTINUE_HELD_KEY}${s.id}:${f.continueHeldSince ?? 0}:${f.continueHeldReason ?? "reset"}`;
  if (ctx.dismissed.has(key)) return null;
  const why =
    f.continueHeldReason === "unconfirmed"
      ? "ssg cannot confirm the limit yet, so the continue waits for the next check"
      : f.continueHeldReason === "doubt"
        ? "ssg does not type the continue for this limit: type continue in this window after the reset"
        : "the continue waits for the limit to reset";
  return { key, kind: "waiting", text: `${OUT_OF_USAGE_LEAD} · ${why}`, held: false, candidate: null, at: null };
}

function isContinueHeldNotice(n: SessionNotice): boolean {
  return n.key.startsWith(CONTINUE_HELD_KEY);
}

function outranks(n: SessionNotice, best: SessionNotice): boolean {
  const a = NOTICE_RANK[n.kind];
  const b = NOTICE_RANK[best.kind];
  return a > b || (a === b && isContinueHeldNotice(best) && !isContinueHeldNotice(n));
}

function failedNotice(s: ClaudeSessionState, f: SessionFailover, ctx: BannerContext, now: number): SessionNotice | null {
  if (f.usageBack === true || f.lastFailure === undefined || !failureStillShown(f, now)) return null;
  const key = `failed:${s.id}:${episodeKeyPart(f.episodeStartedAt, f.failedAt)}`;
  if (ctx.dismissed.has(key)) return null;
  const why = f.lastFailure.length > FAILURE_REASON_MAX ? `${f.lastFailure.slice(0, FAILURE_REASON_MAX - 1)}…` : f.lastFailure;
  return { key, kind: "failed", text: `${OUT_OF_USAGE_LEAD} · account switch failed: ${why}`, held: false, candidate: null, at: null };
}

function activeFailoverNotice(
  s: ClaudeSessionState,
  ctx: BannerContext,
  now: number,
  pending: boolean,
): SessionNotice | null {
  const f = s.claudeFailover;
  if (f === undefined || f.allExhausted || pending) return null;
  return f.switching === true ? switchingNotice(s, f, ctx) : failedNotice(s, f, ctx, now);
}

function waitingNotice(s: ClaudeSessionState, ctx: BannerContext): SessionNotice | null {
  const waiting = pickWaitingBanner([s], ctx);
  if (waiting === null) return null;
  return {
    key: waiting.key,
    kind: "waiting",
    text: waiting.text,
    held: waiting.held,
    candidate: null,
    at: null,
    autoWait: waiting.autoWait ?? waiting.heldWait,
  };
}

function switchedNotice(s: ClaudeSessionState, ctx: BannerContext, now: number, pending: boolean): SessionNotice | null {
  const f = s.claudeFailover;
  if (f === undefined || pending || f.switching === true || f.allExhausted) return null;
  if (f.switchedAt === undefined || f.toAccount === undefined) return null;
  if (now - f.switchedAt > FAILOVER_NOTICE_MAX_AGE_MS) return null;
  const key = `switched:${s.id}:${f.switchedAt}`;
  if (ctx.dismissed.has(key)) return null;
  return { key, kind: "switched", text: "", held: false, candidate: null, at: f.switchedAt };
}

function sessionNotices(s: ClaudeSessionState, ctx: BannerContext, now: number): SessionNotice[] {
  const pending = isPendingWait(s.claudeFailover);
  const all = [
    exhaustedNotice(s, ctx),
    s.claudeFailover === undefined ? null : apiFallbackNotice(s, s.claudeFailover, ctx),
    s.claudeFailover === undefined ? null : apiBackNotice(s, s.claudeFailover, ctx, now),
    s.claudeFailover === undefined ? null : credSwitchNotice(s, s.claudeFailover, ctx, now),
    s.claudeFailover === undefined ? null : credAllRefusedNotice(s, s.claudeFailover, ctx, now),
    s.claudeFailover === undefined ? null : credSwitchWaitingNotice(s, s.claudeFailover, ctx),
    s.claudeFailover === undefined ? null : usageBackNotice(s, s.claudeFailover, ctx),
    activeFailoverNotice(s, ctx, now, pending),
    waitingNotice(s, ctx),
    s.claudeFailover === undefined ? null : continueHeldNotice(s, s.claudeFailover, ctx),
    switchedNotice(s, ctx, now, pending),
  ];
  return all.filter((n): n is SessionNotice => n !== null);
}

function bestWindowNotice(
  w: WindowFailoverRow,
  byId: ReadonlyMap<string, ClaudeSessionState>,
  ctx: BannerContext,
  now: number,
): WindowNotice | null {
  const name = windowNoticeName(w);
  let best: WindowNotice | null = null;
  for (const id of w.sessionIds ?? []) {
    const s = byId.get(id);
    if (s === undefined) continue;
    for (const n of sessionNotices(s, ctx, now)) {
      if (best === null || outranks(n, best)) {
        const text = n.text === "" ? "" : `${name}: ${n.text}`;
        best = { ...n, windowId: w.windowId, windowName: name, sessionId: id, text };
      }
    }
  }
  return best;
}

export function pickWindowNotices(
  windows: readonly WindowFailoverRow[],
  sessions: readonly ClaudeSessionState[],
  ctx: BannerContext,
): WindowNotice[] {
  const now = ctx.now ?? Date.now();
  const byId = new Map(sessions.map((s) => [s.id, s] as const));
  const out: WindowNotice[] = [];
  for (const w of windows) {
    const best = bestWindowNotice(w, byId, ctx, now);
    if (best !== null) out.push(best);
  }
  return out;
}

export const MAX_NOTICE_BANNERS = 2;

export function bannerWindowNotices(
  notices: readonly WindowNotice[],
  expired: ReadonlySet<string> = new Set(),
): BannerWindowNotice[] {
  return notices.filter(
    (n): n is BannerWindowNotice =>
      n.kind !== "switched" &&
      (n.autoWait !== undefined || ((n.kind !== "waiting" || n.held) && !expired.has(n.key))),
  );
}

export function capWindowNotices(
  notices: readonly WindowNotice[],
  focusedWindowId: string | undefined,
  max: number = MAX_NOTICE_BANNERS,
): { shown: BannerWindowNotice[]; hidden: number } {
  const rank = (n: WindowNotice): number =>
    n.windowId === focusedWindowId ? 0 : n.kind === "usage-out" ? 1 : 2;
  const sorted = notices
    .filter((n): n is BannerWindowNotice => n.kind !== "switched")
    .map((n, i) => ({ n, i }))
    .sort((a, b) => rank(a.n) - rank(b.n) || a.i - b.i)
    .map((x) => x.n);
  const limit = Math.max(0, max);
  return { shown: sorted.slice(0, limit), hidden: Math.max(0, sorted.length - limit) };
}

export const CLAUDE_BANNER_DISMISS_STORAGE_KEY =
  "sigmashake.terminal.claudeBannerDismissedKeys";
export const CLAUDE_BANNER_EXPIRE_STORAGE_KEY =
  "sigmashake.terminal.claudeBannerExpiredKeys";
const DISMISSED_KEYS_CAP = 50;

export function parseDismissedKeys(raw: string | null): string[] {
  if (raw === null) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((k): k is string => typeof k === "string");
  } catch {
    return [];
  }
}

export function appendDismissedKey(keys: readonly string[], key: string): string[] {
  const next = keys.includes(key) ? [...keys] : [...keys, key];
  return next.slice(-DISMISSED_KEYS_CAP);
}

export function claudeStateFromSessions(
  rows: readonly unknown[],
): Record<string, ClaudeSessionState> {
  const out: Record<string, ClaudeSessionState> = {};
  for (const row of rows) {
    const state = parseClaudeSessionState(row);
    if (state !== null) out[state.id] = state;
  }
  return out;
}

export function sameClaudeStateMap(
  a: Readonly<Record<string, ClaudeSessionState>>,
  b: Readonly<Record<string, ClaudeSessionState>>,
): boolean {
  const aKeys = Object.keys(a);
  if (aKeys.length !== Object.keys(b).length) return false;
  return aKeys.every((k) => {
    const other = b[k];
    return other !== undefined && JSON.stringify(a[k]) === JSON.stringify(other);
  });
}
