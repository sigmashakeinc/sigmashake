import {type DomainPattern, REFUSE_IP, domainRefusal, parseDomainShape, ruleIdForDomain} from "../../lib/domain-pattern";

export type ParseResult =
  | {readonly ok: true; readonly pattern: DomainPattern}
  | {readonly ok: false; readonly error: string};

const E_EMPTY = "Enter a domain, for example api.example.com or *.example.com.";
const E_PORT = "Enter a host name without a port or spaces.";
const E_STAR = "A bare * is not allowed. Use *.example.com.";
const E_INVALID = "Not a valid domain. Use api.example.com or *.example.com.";
const E_LOCAL = "Local hosts do not need an allow rule.";
const E_LONG = "Domain is too long.";
const DEFAULT_EXAMPLE = "api.example.com";

const URL_LIKE = /:\/\/|[/?#@]/;
const HOST_SHAPE = /^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$/;
const MAX_HOST = 253;

function hasControlChar(text: string): boolean {
  for (const char of text) {
    const code = char.codePointAt(0) ?? 0;
    if (code < 0x20 || (code >= 0x7f && code <= 0x9f)) return true;
  }
  return false;
}

function hasPortOrSpace(text: string): boolean {
  return /[\s\\[\]:]/.test(text) || hasControlChar(text);
}

function looksLikeIpv6(text: string): boolean {
  return text.startsWith("[") || (/^[0-9a-f:.]+$/i.test(text) && text.split(":").length > 2);
}

function isLocalHost(base: string): boolean {
  return base === "localhost" || [".localhost", ".local", ".internal"].some((s) => base.endsWith(s));
}

function fail(error: string): ParseResult {
  return {ok: false, error};
}

function normalizeHostText(input: string): string | ParseResult {
  let text = input.toLowerCase();
  if (text.endsWith(".")) text = text.slice(0, -1);
  if (/^\*+\.?$/.test(text) || text.startsWith("**")) return fail(E_STAR);
  const shaped = text.startsWith("*") && !text.startsWith("*.") ? `*.${text.slice(1)}` : text;
  if (shaped.length > MAX_HOST + 2) return fail(E_LONG);
  if (!HOST_SHAPE.test(shaped)) return fail(E_INVALID);
  return shaped;
}

function validateHost(input: string): ParseResult {
  const shaped = normalizeHostText(input);
  if (typeof shaped !== "string") return shaped;
  const pattern = parseDomainShape(shaped);
  if (pattern === null) return fail(E_INVALID);
  if (pattern.base.length > MAX_HOST) return fail(E_LONG);
  const refusal = domainRefusal(pattern);
  if (refusal !== null) return fail(refusal);
  if (isLocalHost(pattern.base)) return fail(E_LOCAL);
  return {ok: true, pattern};
}

function hostHint(text: string): string {
  if (/[\s\\@]/.test(text) || hasControlChar(text)) return DEFAULT_EXAMPLE;
  const parsed = parseDomainShape(text);
  if (parsed === null) return DEFAULT_EXAMPLE;
  const checked = validateHost(parsed.display);
  return checked.ok ? checked.pattern.display : DEFAULT_EXAMPLE;
}

export function parseNetworkInput(raw: string): ParseResult {
  const text = raw.trim();
  if (text === "") return fail(E_EMPTY);
  if (URL_LIKE.test(text)) return fail(`Enter only the host, for example ${hostHint(text)}.`);
  if (looksLikeIpv6(text)) return fail(REFUSE_IP);
  if (hasPortOrSpace(text)) return fail(E_PORT);
  return validateHost(text);
}

export interface DomainRow {
  readonly ruleId: string;
  readonly host: string;
  readonly display: string;
  readonly wildcard: boolean;
  readonly enabled: boolean;
  readonly decision: string;
  readonly removable: boolean;
  readonly owned?: boolean;
}

const RULE_PREFIX = "allow-domain-";

function decodeDecision(value: unknown): string {
  if (value === undefined) return "allow";
  return typeof value === "string" ? value : "unknown";
}

function decodeRemovable(value: unknown): boolean {
  return value === undefined ? true : value === true;
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function decodeRow(entry: unknown): DomainRow | null {
  if (!isRecord(entry) || entry["kind"] !== "domain") return null;
  const {ruleId, value, display} = entry;
  if (typeof ruleId !== "string" || typeof value !== "string" || typeof display !== "string") return null;
  if (!ruleId.startsWith(RULE_PREFIX)) return null;
  return {
    ruleId,
    host: value.toLowerCase(),
    display,
    wildcard: entry["wildcard"] === true || display.startsWith("*."),
    enabled: entry["enabled"] === true,
    decision: decodeDecision(entry["decision"]),
    removable: decodeRemovable(entry["removable"]),
    ...(entry["owned"] === true ? {owned: true} : {}),
  };
}

export function isAllowed(row: Pick<DomainRow, "enabled" | "decision">): boolean {
  return row.enabled && row.decision === "allow";
}

export function decodeAllowlist(body: unknown): DomainRow[] | null {
  if (!isRecord(body) || !Array.isArray(body["entries"])) return null;
  const rows: DomainRow[] = [];
  for (const entry of body["entries"] as unknown[]) {
    const row = decodeRow(entry);
    if (row !== null) rows.push(row);
  }
  return rows;
}

export function sortRows(rows: readonly DomainRow[]): DomainRow[] {
  return [...rows].sort((a, b) => a.host.localeCompare(b.host) || Number(a.wildcard) - Number(b.wildcard));
}

export function filterRows(rows: readonly DomainRow[], query: string): DomainRow[] {
  const needle = query.trim().toLowerCase();
  return needle === "" ? [...rows] : rows.filter((row) => row.display.toLowerCase().includes(needle));
}

export type Scope = "exact" | "subdomains";

export function scopeOf(row: Pick<DomainRow, "wildcard">): Scope {
  return row.wildcard ? "subdomains" : "exact";
}

export function summaryText(rows: readonly DomainRow[] | null): string {
  return rows === null ? "not loaded" : `${rows.filter(isAllowed).length} allowed`;
}

export function findExisting(rows: readonly DomainRow[], pattern: DomainPattern): DomainRow | null {
  return rows.find((row) => row.display === pattern.display) ?? null;
}

export function ruleIdConflict(rows: readonly DomainRow[], pattern: DomainPattern): DomainRow | null {
  const ruleId = ruleIdForDomain(pattern);
  return rows.find((row) => row.ruleId === ruleId && row.display !== pattern.display) ?? null;
}

export function isHostCovered(rows: readonly DomainRow[], host: string): boolean {
  return rows.some((row) => {
    if (!isAllowed(row)) return false;
    if (!row.wildcard) return row.host === host;
    return host === row.host || host.endsWith(`.${row.host}`);
  });
}

export interface ActivityItem {
  readonly tool: string;
  readonly input: string;
  readonly ruleId: string | null;
  readonly decision: string;
  readonly timestamp: number;
}

function decodeItem(row: unknown): ActivityItem | null {
  if (!isRecord(row)) return null;
  const {tool, input, decision, timestamp} = row;
  const ruleId = row["rule_id"];
  if (typeof tool !== "string" || typeof input !== "string" || typeof decision !== "string") return null;
  if (typeof timestamp !== "number" || !Number.isFinite(timestamp)) return null;
  return {tool, input, decision, timestamp, ruleId: typeof ruleId === "string" ? ruleId : null};
}

export function decodeActivity(body: unknown): ActivityItem[] | null {
  if (!Array.isArray(body)) return null;
  const items: ActivityItem[] = [];
  for (const row of body as unknown[]) {
    const item = decodeItem(row);
    if (item !== null) items.push(item);
  }
  return items;
}

export const NETWORK_ASK_RULE_IDS: ReadonlySet<string> = new Set([
  "ask-external-curl",
  "ask-external-webfetch",
  "gate-unlisted-domains",
  "gate-unlisted-ips",
  "baseline-lockdown-ask-external-egress",
]);

export function isNetworkAsk(item: ActivityItem): boolean {
  return item.decision === "ask" && item.ruleId !== null && NETWORK_ASK_RULE_IDS.has(item.ruleId);
}

export type HostSource = "webfetch" | "curl" | "url";

const AUTHORITY = /https?:\/\/([^\s'"<>/?#]+)/gi;

function isFetchTool(tool: string): boolean {
  return tool.toLowerCase().includes("fetch");
}

export function hostSource(tool: string, input: string): HostSource {
  if (isFetchTool(tool)) return "webfetch";
  return /\bcurl\b/i.test(input) ? "curl" : "url";
}

function inputRecord(input: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(input);
    if (isRecord(parsed)) return parsed;
  } catch {
  }
  return {command: input};
}

function textField(record: Record<string, unknown>, keys: readonly string[]): string {
  for (const key of keys) {
    const value = record[key];
    if (typeof value === "string") return value;
  }
  return "";
}

function plainHost(authority: string): string | null {
  if (/[@\\]/.test(authority)) return null;
  const parsed = parseNetworkInput(authority.replace(/:\d+$/, ""));
  return parsed.ok && !parsed.pattern.wildcard ? parsed.pattern.base : null;
}

export function hostsFromInput(tool: string, input: string): string[] {
  const record = inputRecord(input);
  const text = isFetchTool(tool) ? textField(record, ["url"]) : textField(record, ["command", "cmd"]);
  const hosts: string[] = [];
  for (const match of text.matchAll(AUTHORITY)) {
    const host = plainHost(match[1] ?? "");
    if (host !== null && !hosts.includes(host)) hosts.push(host);
  }
  return hosts;
}

export interface RecentHost {
  readonly host: string;
  readonly count: number;
  readonly lastSeen: number;
  readonly source: HostSource;
  readonly ruleId: string;
}

export const RECENT_LIMIT = 8;

type NetworkAsk = ActivityItem & {readonly ruleId: string};

function mergeHost(old: RecentHost | undefined, host: string, ask: NetworkAsk, source: HostSource): RecentHost {
  if (old === undefined) return {host, count: 1, lastSeen: ask.timestamp, source, ruleId: ask.ruleId};
  const newest = ask.timestamp >= old.lastSeen;
  return {
    host,
    count: old.count + 1,
    lastSeen: Math.max(ask.timestamp, old.lastSeen),
    source: newest ? source : old.source,
    ruleId: newest ? ask.ruleId : old.ruleId,
  };
}

function mergeAsk(seen: Map<string, RecentHost>, item: ActivityItem): void {
  if (!isNetworkAsk(item) || item.ruleId === null) return;
  const ask: NetworkAsk = {...item, ruleId: item.ruleId};
  const source = hostSource(item.tool, item.input);
  for (const host of hostsFromInput(item.tool, item.input)) {
    seen.set(host, mergeHost(seen.get(host), host, ask, source));
  }
}

function rankRecent(seen: ReadonlyMap<string, RecentHost>, rows: readonly DomainRow[], limit: number): RecentHost[] {
  return [...seen.values()]
    .filter((entry) => !isHostCovered(rows, entry.host))
    .sort((a, b) => b.lastSeen - a.lastSeen || a.host.localeCompare(b.host))
    .slice(0, limit);
}

export function recentHosts(items: readonly ActivityItem[], rows: readonly DomainRow[], limit = RECENT_LIMIT): RecentHost[] {
  const seen = new Map<string, RecentHost>();
  for (const item of items) mergeAsk(seen, item);
  return rankRecent(seen, rows, limit);
}
