import { isRecord } from "../hostStatus/parseUtil";
import type { PersonaMood } from "./botFace";

export type AttentionState = "exited" | "approval" | "input" | "working" | "idle" | "unknown";
export type ApproveKind = "ssg-ask" | "held-once";

const STATES: readonly AttentionState[] = ["exited", "approval", "input", "working", "idle", "unknown"];

export interface PersonaApprove {
  kind: ApproveKind;
  attentionKey: string;
  stateKey: string;
  dialogId: string;
  option: string;
}

export interface PersonaSession {
  id: string;
  title: string;
  state: AttentionState;
  attentionKey: string;
  ask: string;
  approve: PersonaApprove | null;
  brainOwned: boolean;
}

export interface AttentionView {
  ok: boolean;
  sessions: readonly PersonaSession[];
}

export const NO_ATTENTION: AttentionView = Object.freeze({ ok: false, sessions: [] });

const HOST_ROW_ID = "_host";
export const ASK_SHOW_CHARS = 160;
const ASK_KEEP_CHARS = 800;
const ASK_KEEP_HEAD = 160;

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function tidyLines(text: string): string {
  return text
    .split("\n")
    .map((line) => line.replace(/[^\S\n]+/g, " ").trim())
    .filter((line) => line !== "")
    .join("\n");
}

function keepEnds(text: string): string {
  if (text.length <= ASK_KEEP_CHARS) return text;
  return `${text.slice(0, ASK_KEEP_HEAD)}\n…\n${text.slice(text.length - (ASK_KEEP_CHARS - ASK_KEEP_HEAD - 3))}`;
}

export function clip(text: string, max: number): string {
  const flat = text.replace(/\s+/g, " ").trim();
  return flat.length > max ? `${flat.slice(0, max - 1)}…` : flat;
}

function askText(row: Record<string, unknown>): string {
  const ask = row["ask"];
  const base = isRecord(ask) ? str(ask["summary"]) || str(ask["tool"]) : "";
  return keepEnds(tidyLines(base || str(row["detail"]) || str(row["tool"])));
}

function parseApprove(v: unknown): PersonaApprove | null {
  if (!isRecord(v)) return null;
  const kind = v["kind"];
  if (kind !== "ssg-ask" && kind !== "held-once") return null;
  return {
    kind,
    attentionKey: str(v["attentionKey"]),
    stateKey: str(v["stateKey"]),
    dialogId: str(v["dialogId"]),
    option: str(v["option"]),
  };
}

function parseSession(v: unknown): PersonaSession | null {
  if (!isRecord(v)) return null;
  const id = str(v["id"]);
  if (id === "" || id === HOST_ROW_ID) return null;
  const state = STATES.find((s) => s === v["state"]) ?? "unknown";
  return {
    id,
    title: str(v["title"]) || id,
    state,
    attentionKey: str(v["attentionKey"]),
    ask: askText(v),
    approve: parseApprove(v["approve"]),
    brainOwned: v["brainOwned"] === true,
  };
}

export function parseAttention(raw: unknown): AttentionView | null {
  if (!isRecord(raw) || !Array.isArray(raw["sessions"])) return null;
  const sessions: PersonaSession[] = [];
  for (const row of raw["sessions"]) {
    const s = parseSession(row);
    if (s !== null) sessions.push(s);
  }
  return { ok: true, sessions };
}

export function isWaiting(s: Pick<PersonaSession, "state">): boolean {
  return s.state === "approval";
}

export function stateLabel(state: AttentionState): string {
  return state === "input" ? "waiting" : state;
}

export function countsText(sessions: readonly PersonaSession[]): string {
  const parts: string[] = [];
  for (const state of STATES) {
    const n = sessions.filter((s) => s.state === state).length;
    if (n > 0) parts.push(`${n} ${state}`);
  }
  return parts.length === 0 ? "no sessions" : parts.join(", ");
}

export type BrainStatus = "ok" | "stale" | "degraded" | "offline";

export interface BrainTop {
  id: string;
  title: string;
  score: number;
}

export interface BrainView {
  reachable: boolean;
  status: BrainStatus;
  paused: boolean | null;
  lastTickAt: string | null;
  top: readonly BrainTop[];
}

export const NO_BRAIN: BrainView = Object.freeze({
  reachable: false,
  status: "offline",
  paused: null,
  lastTickAt: null,
  top: [],
});

const BRAIN_STATUSES: readonly BrainStatus[] = ["ok", "stale", "degraded", "offline"];
const BRAIN_TOP_MAX = 5;

function parseTop(v: unknown): BrainTop | null {
  if (!isRecord(v)) return null;
  const title = str(v["title"]);
  const score = v["score"];
  if (title === "" || typeof score !== "number" || !Number.isFinite(score)) return null;
  return { id: str(v["id"]), title, score };
}

export function parseBrain(raw: unknown): BrainView | null {
  if (!isRecord(raw) || typeof raw["reachable"] !== "boolean") return null;
  const status = BRAIN_STATUSES.find((s) => s === raw["status"]) ?? "offline";
  const top = Array.isArray(raw["top"]) ? raw["top"].map(parseTop).filter((t): t is BrainTop => t !== null) : [];
  const last = raw["lastTickAt"];
  return {
    reachable: raw["reachable"],
    status,
    paused: typeof raw["paused"] === "boolean" ? raw["paused"] : null,
    lastTickAt: typeof last === "string" && last !== "" ? last : null,
    top: top.slice(0, BRAIN_TOP_MAX),
  };
}

export function brainIsOffline(b: BrainView): boolean {
  return !b.reachable || b.status === "offline";
}

function twoDigits(n: number): string {
  return String(n).padStart(2, "0");
}

function sameLocalDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

export function clockTime(iso: string | null, now: Date = new Date()): string {
  if (iso === null) return "never";
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return "unknown";
  const time = `${twoDigits(at.getHours())}:${twoDigits(at.getMinutes())}:${twoDigits(at.getSeconds())}`;
  if (sameLocalDay(at, now)) return time;
  return `${at.getFullYear()}-${twoDigits(at.getMonth() + 1)}-${twoDigits(at.getDate())} ${time}`;
}

const OFFLINE_KEY = "offline";

export function brainCheckIn(
  brain: BrainView,
  attention: AttentionView,
  last: string | null,
): { line: string | null; last: string | null } {
  if (!attention.ok) return { line: null, last };
  if (brainIsOffline(brain)) {
    return last === OFFLINE_KEY ? { line: null, last } : { line: "Brain offline.", last: OFFLINE_KEY };
  }
  const key = brain.lastTickAt ?? "no-tick";
  if (key === last) return { line: null, last };
  const top = brain.top[0];
  const topText = top === undefined ? "No work items." : `Top: ${top.title} (score ${top.score}).`;
  const line = `Brain check-in: status ${brain.status}${brain.paused === true ? ", paused" : ""}. ${topText} Sessions: ${countsText(attention.sessions)}.`;
  return { line, last: key };
}

export type MoodVoiceState = "off" | "listening" | "speaking";

export interface MoodInput {
  sessions: readonly PersonaSession[];
  voiceState?: MoodVoiceState;
  inFlight: boolean;
}

export function deriveMood(i: MoodInput): PersonaMood {
  if (i.sessions.some(isWaiting)) return "alert";
  const voice = i.voiceState ?? "off";
  if (voice === "speaking") return "speaking";
  if (voice === "listening") return "listening";
  return i.inFlight ? "thinking" : "idle";
}

const SEEN_MAX = 500;

export function newAlerts(
  sessions: readonly PersonaSession[],
  seen: ReadonlySet<string>,
): { alerts: PersonaSession[]; seen: ReadonlySet<string> } {
  const next = new Set(seen);
  const alerts: PersonaSession[] = [];
  for (const s of sessions) {
    if (!isWaiting(s) || s.attentionKey === "" || next.has(s.attentionKey)) continue;
    next.add(s.attentionKey);
    alerts.push(s);
  }
  while (next.size > SEEN_MAX) {
    const oldest = next.values().next();
    if (oldest.done === true) break;
    next.delete(oldest.value);
  }
  return { alerts, seen: alerts.length === 0 ? seen : next };
}

export function alertText(s: Pick<PersonaSession, "title" | "ask">): string {
  const ask = clip(s.ask, ASK_SHOW_CHARS);
  return `${s.title} needs your answer: ${ask === "" ? "no details" : ask}`;
}

export interface NativeChoice {
  label: string;
  send: string;
}

export const ESC_KEY = "\x1b";

const DEFAULT_CHOICES: readonly NativeChoice[] = [
  { label: "1", send: "1" },
  { label: "2", send: "2" },
  { label: "Esc", send: ESC_KEY },
];

const CHOICE_MAX = 5;
const CHOICE_LINE = /(?:^|\n)\s*(?:[>❯]\s*)?([1-9])[.)]\s+(\S[^\n]{0,40})/g;

function parsedChoices(ask: string): NativeChoice[] {
  const found: NativeChoice[] = [];
  const digits = new Set<string>();
  for (const m of ask.matchAll(CHOICE_LINE)) {
    const digit = m[1];
    const text = m[2];
    if (digit === undefined || text === undefined || digits.has(digit)) continue;
    digits.add(digit);
    found.push({ label: `${digit} ${text.trim()}`, send: digit });
    if (found.length >= CHOICE_MAX) break;
  }
  return found;
}

export function nativeChoices(ask: string): NativeChoice[] {
  const found = parsedChoices(ask);
  if (found.length === 0) return [...DEFAULT_CHOICES];
  return [...found, { label: "Esc", send: ESC_KEY }];
}

export function hasBlindChoices(ask: string): boolean {
  return parsedChoices(ask).length === 0;
}

export type TargetVerb = "focus" | "approve" | "deny";

export type Intent =
  | { kind: "help" }
  | { kind: "status" }
  | { kind: "focus"; session: PersonaSession }
  | { kind: "approve"; session: PersonaSession }
  | { kind: "deny"; session: PersonaSession }
  | { kind: "run"; command: string; session: PersonaSession }
  | { kind: "brain"; action: "pause" | "resume" | "tick" }
  | { kind: "ask"; text: string }
  | { kind: "pick"; verb: TargetVerb | "run"; query: string; matches: readonly PersonaSession[] }
  | { kind: "invalid"; message: string };

export type Source = "typed" | "voice";

export function matchSessions(query: string, sessions: readonly PersonaSession[]): PersonaSession[] {
  const q = query.trim().toLowerCase();
  if (q === "") return [];
  if (/^\d+$/.test(q)) {
    const hit = sessions[Number(q) - 1];
    return hit === undefined ? [] : [hit];
  }
  const exact = sessions.filter((s) => s.title.toLowerCase() === q);
  if (exact.length > 0) return exact;
  return sessions.filter((s) => s.title.toLowerCase().includes(q));
}

function withTarget(verb: TargetVerb, query: string, sessions: readonly PersonaSession[]): Intent {
  const matches = matchSessions(query, sessions);
  const only = matches[0];
  if (matches.length === 1 && only !== undefined) return { kind: verb, session: only };
  return { kind: "pick", verb, query: query.trim(), matches };
}

const RUN_LINE = /^run\s+!\s*(.+)\s+in\s+(\S.*)$/i;
const VERB_LINE = /^(focus|approve|allow|deny|block)\s+(\S.*)$/i;
const BRAIN_LINE = /^brain\s+(pause|resume|tick)$/i;

export const RUN_USAGE = "Use: run !<command> in <session>.";

function verbOf(word: string): TargetVerb {
  const w = word.toLowerCase();
  if (w === "focus") return "focus";
  return w === "approve" || w === "allow" ? "approve" : "deny";
}

function runIntent(command: string, query: string, sessions: readonly PersonaSession[]): Intent {
  const matches = matchSessions(query, sessions);
  const only = matches[0];
  if (matches.length === 1 && only !== undefined) return { kind: "run", command: command.trim(), session: only };
  return { kind: "pick", verb: "run", query: query.trim(), matches };
}

export function parseIntent(text: string, sessions: readonly PersonaSession[]): Intent {
  const t = text.trim();
  return plainIntent(t) ?? targetIntent(t, sessions) ?? { kind: "ask", text: t };
}

function plainIntent(t: string): Intent | null {
  const lower = t.toLowerCase();
  if (t === "" || lower === "help" || lower === "?") return { kind: "help" };
  if (lower === "status") return { kind: "status" };
  const action = BRAIN_LINE.exec(t)?.[1]?.toLowerCase();
  if (action === "pause" || action === "resume" || action === "tick") return { kind: "brain", action };
  return null;
}

function targetIntent(t: string, sessions: readonly PersonaSession[]): Intent | null {
  const run = RUN_LINE.exec(t);
  if (run?.[1] !== undefined && run[2] !== undefined) return runIntent(run[1], run[2], sessions);
  if (/^run\s+!/i.test(t) || t.startsWith("!")) return { kind: "invalid", message: RUN_USAGE };
  const verb = VERB_LINE.exec(t);
  if (verb?.[1] !== undefined && verb[2] !== undefined) return withTarget(verbOf(verb[1]), verb[2], sessions);
  return null;
}

export function needsConfirm(intent: Intent, source: Source): boolean {
  if (intent.kind === "approve" || intent.kind === "deny") return true;
  if (source !== "voice") return false;
  return (
    intent.kind === "run" ||
    intent.kind === "ask" ||
    intent.kind === "brain"
  );
}

export type AskTarget = { ok: true; session: PersonaSession } | { ok: false; message: string };

export function resolveAskTarget(sessions: readonly PersonaSession[], chosen: string): AskTarget {
  if (chosen !== "") {
    const hit = sessions.find((s) => s.id === chosen);
    return hit === undefined ? { ok: false, message: "That session is gone. Pick a session." } : { ok: true, session: hit };
  }
  const only = sessions[0];
  if (sessions.length === 1 && only !== undefined) return { ok: true, session: only };
  return { ok: false, message: sessions.length === 0 ? "There is no session to ask." : "Pick a session first, then send the text." };
}

export function shownTarget(sessions: readonly PersonaSession[], chosen: string): string {
  const r = resolveAskTarget(sessions, chosen);
  return r.ok ? r.session.id : "";
}

export function pickLine(intent: Extract<Intent, { kind: "pick" }>): string {
  if (intent.matches.length === 0) {
    return intent.query === "" ? "Which session? Say its number or its title." : `No session matches "${intent.query}". Say a number or a title.`;
  }
  const names = intent.matches.map((s) => s.title).join(", ");
  return `More than one session matches "${intent.query}": ${names}. Say a number or a longer title.`;
}

const CONFIRM_ASK_CHARS = 120;

const BRAIN_VERB: Readonly<Record<"pause" | "resume" | "tick", string>> = {
  pause: "Pause",
  resume: "Resume",
  tick: "Tick",
};

function promptTail(s: Pick<PersonaSession, "ask">): string {
  const ask = clip(s.ask, CONFIRM_ASK_CHARS);
  return ask === "" ? "" : ` (${ask})`;
}

export function confirmLabel(intent: Intent, target?: Pick<PersonaSession, "title">): string {
  switch (intent.kind) {
    case "approve":
      return `Allow the prompt of ${intent.session.title}${promptTail(intent.session)}?`;
    case "deny":
      return `Block the prompt of ${intent.session.title}${promptTail(intent.session)}?`;
    case "run":
      return `Run !${intent.command} in ${intent.session.title}?`;
    case "ask":
      return `Send "${clip(intent.text, CONFIRM_ASK_CHARS)}" to ${target === undefined ? "the target session" : target.title}?`;
    case "brain":
      return `${BRAIN_VERB[intent.action]} the brain?`;
    default:
      return "Confirm?";
  }
}

export const HELP_LINES: readonly string[] = [
  "status: count the sessions by state.",
  "focus <session>: show the session in the terminal.",
  "approve <session> or deny <session>: answer a permission prompt.",
  "run !<command> in <session>: run a command that the agent recommended.",
  "brain pause, brain resume, brain tick: control sigmashake-brain.",
  "Any other text goes to the session in the target menu.",
  "A <session> is a number (1 is the first) or a part of a title.",
];

export function statusLines(sessions: readonly PersonaSession[]): string[] {
  const rows = sessions.map((s, i) => `${i + 1}. ${s.title}: ${s.state}${s.brainOwned ? " (brain)" : ""}`);
  return [`Sessions: ${countsText(sessions)}.`, ...rows];
}

export const LOG_MAX = 200;

export function capLog<T>(log: readonly T[], added: readonly T[], max: number = LOG_MAX): T[] {
  const all = [...log, ...added];
  return all.length > max ? all.slice(all.length - max) : all;
}
