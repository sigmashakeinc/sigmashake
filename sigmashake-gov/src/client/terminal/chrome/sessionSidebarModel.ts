import {allLeaves, type MuxState} from "../paneTree";
import {maskAccountLabel} from "../claudeAccountsModel";
import {compareEmergencyFirst, emergencySinceOf, oldestEmergencySince} from "../emergencyModel";
import type {AttentionReason, SessionState} from "../sessionState";

export const GHOSTMUX_WINDOW_MIME = "application/x-ghostmux-window";
export const GHOSTMUX_PANE_MIME = "application/x-ghostmux-pane";

export function dataTransferHasType(dt: DataTransfer, mime: string): boolean {
  return Array.from(dt.types).some(
    (t) => t === mime || t.toLowerCase() === mime.toLowerCase(),
  );
}

export type AgentGroupId = "claude" | "codex" | "opencode" | "agents" | "shell";

export const GROUP_ORDER: readonly AgentGroupId[] = [
  "claude",
  "codex",
  "opencode",
  "agents",
  "shell",
];

export const GROUP_LABEL: Record<AgentGroupId, string> = {
  claude: "Claude",
  codex: "Codex",
  opencode: "OpenCode",
  agents: "Other agents",
  shell: "Shells",
};

export type SidebarGroupId = AgentGroupId | "emergency";

export const EMERGENCY_GROUP_LABEL = "Emergency";

export function agentGroupOf(agentId: string | undefined): AgentGroupId {
  const id = (agentId ?? "").trim().toLowerCase();
  if (id === "") return "shell";
  if (id.includes("claude")) return "claude";
  if (id.includes("codex")) return "codex";
  if (id.includes("opencode")) return "opencode";
  return "agents";
}

export interface SessionAgentSignals {
  readonly agent?: string;
  readonly liveAgent?: string;
  readonly claudeAccount?: string;
}

export function sessionAgentOf(row: SessionAgentSignals): string | undefined {
  const named = row.agent || row.liveAgent;
  if (named) return named;
  return row.claudeAccount ? "claude" : undefined;
}

export function groupAgentId(group: AgentGroupId): string | null {
  if (group === "claude" || group === "codex" || group === "opencode") return group;
  return null;
}

export interface ClaudeLoop {
  mode: "fixed" | "dynamic";
  intervalSec: number;
  schedule?: string;
  iterations: number;
  nextAt?: number;
  startedAt: number;
  lastFireAt?: number;
  slash: boolean;
}

const SCHEDULE_MAX_CHARS = 64;

function loopOf(
  loops: Readonly<Record<string, ClaudeLoop>> | undefined,
  sessionId: string,
): ClaudeLoop | undefined {
  if (loops === undefined || !Object.hasOwn(loops, sessionId)) return undefined;
  return loops[sessionId];
}

function modeOf(value: unknown): "fixed" | "dynamic" | null {
  if (value === "fixed" || value === "dynamic") return value;
  return null;
}

function finiteOf(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function requiredLoopFields(
  r: Record<string, unknown>,
): Pick<ClaudeLoop, "mode" | "intervalSec" | "iterations" | "startedAt"> | null {
  const mode = modeOf(r["mode"]);
  const intervalSec = finiteOf(r["intervalSec"]);
  const rawIterations = finiteOf(r["iterations"]);
  const startedAt = finiteOf(r["startedAt"]);
  if (mode === null || intervalSec === undefined || intervalSec < 0) return null;
  if (rawIterations === undefined || startedAt === undefined) return null;
  const iterations = Math.floor(rawIterations);
  if (iterations < 1) return null;
  return {mode, intervalSec, iterations, startedAt};
}

function applyOptionalLoopFields(loop: ClaudeLoop, r: Record<string, unknown>): ClaudeLoop {
  const schedule = typeof r["schedule"] === "string" ? r["schedule"].trim() : "";
  if (schedule !== "") loop.schedule = Array.from(schedule).slice(0, SCHEDULE_MAX_CHARS).join("");
  const nextAt = finiteOf(r["nextAt"]);
  if (nextAt !== undefined) loop.nextAt = nextAt;
  const lastFireAt = finiteOf(r["lastFireAt"]);
  if (lastFireAt !== undefined) loop.lastFireAt = lastFireAt;
  return loop;
}

function loopFromWire(raw: unknown): ClaudeLoop | null {
  if (typeof raw !== "object" || raw === null) return null;
  const r = raw as Record<string, unknown>;
  const required = requiredLoopFields(r);
  if (required === null) return null;
  const loop: ClaudeLoop = {...required, slash: r["slash"] === true};
  return applyOptionalLoopFields(loop, r);
}

export function parseClaudeLoops(raw: unknown): Record<string, ClaudeLoop> {
  const out: Record<string, ClaudeLoop> = Object.create(null) as Record<string, ClaudeLoop>;
  for (const element of panesOfWire(raw)) {
    const entry = paneLoopOf(element);
    if (entry !== null) out[entry.pane] = entry.loop;
  }
  return out;
}

function panesOfWire(raw: unknown): readonly unknown[] {
  if (typeof raw !== "object" || raw === null) return [];
  const top = raw as { enabled?: unknown; panes?: unknown };
  if (top.enabled !== true || !Array.isArray(top.panes)) return [];
  return top.panes;
}

function paneLoopOf(element: unknown): {pane: string; loop: ClaudeLoop} | null {
  if (typeof element !== "object" || element === null) return null;
  const { pane, loop } = element as { pane?: unknown; loop?: unknown };
  if (typeof pane !== "string" || pane === "") return null;
  const parsed = loopFromWire(loop);
  return parsed === null ? null : {pane, loop: parsed};
}

export function compactSpan(sec: number): string {
  const s = Math.max(0, Math.round(sec));
  if (s >= 86400 && s % 86400 === 0) return `${s / 86400}d`;
  if (s >= 3600 && s % 3600 === 0) return `${s / 3600}h`;
  if (s >= 60 && s % 60 === 0) return `${s / 60}m`;
  if (s < 60) return `${s}s`;
  return `${Math.round(s / 60)}m`;
}

export function loopIntervalText(loop: ClaudeLoop): string {
  if (loop.mode === "fixed") return loop.intervalSec > 0 ? compactSpan(loop.intervalSec) : "cron";
  return `~${compactSpan(loop.intervalSec)}`;
}

export function loopChipText(loop: ClaudeLoop): string {
  return `⟳ ${loopIntervalText(loop)} · ${loop.iterations}`;
}

function nextInText(loop: ClaudeLoop, nowMs: number): string {
  if (loop.nextAt === undefined || loop.nextAt <= nowMs) return "";
  return `next in ${compactSpan(Math.ceil((loop.nextAt - nowMs) / 1000))}`;
}

function loopLeadText(loop: ClaudeLoop): string {
  if (loop.mode === "fixed") {
    const cadence = loop.intervalSec > 0 ? `every ${loopIntervalText(loop)}` : "cron";
    const schedule = loop.schedule !== undefined ? ` (${loop.schedule})` : "";
    const source = loop.slash ? "In a /loop" : "Recurring cron loop";
    return `${source}: ${cadence}${schedule}`;
  }
  if (!loop.slash) return `Self-paced agent loop: last wait ${loopIntervalText(loop)}`;
  return `Self-paced loop (ScheduleWakeup): last wait ${loopIntervalText(loop)}`;
}

export function loopHoverText(loop: ClaudeLoop, nowMs: number, loopPanes?: number): string {
  const runs = `${loop.iterations} ${loop.iterations === 1 ? "iteration" : "iterations"} done`;
  const parts = [loopLeadText(loop), runs];
  const next = nextInText(loop, nowMs);
  if (next !== "") parts.push(next);
  if (loopPanes !== undefined && loopPanes > 1) parts.push(`${loopPanes} panes in loops`);
  return parts.join(" · ");
}

export interface SidebarPane {
  leafId: string;
  title: string;
  focused: boolean;
  mention: boolean;
  account?: string;
  loop?: ClaudeLoop;
}

export interface SidebarRow {
  windowId: string;
  name: string;
  label: string;
  index: number;
  displayNumber: number;
  active: boolean;
  state: SessionState;
  mentionCount: number;
  unread: boolean;
  dormant: boolean;
  panes: SidebarPane[];
  accountLabel?: string;
  sessionIds?: string[];
  emergencySince?: number;
  emergencySessionIds?: string[];
  loop?: ClaudeLoop;
  loopPaneCount?: number;
}

export interface SidebarGroup {
  id: SidebarGroupId;
  label: string;
  rows: SidebarRow[];
}

export interface SidebarModelInput {
  mux: MuxState;
  agentBySession: ReadonlyMap<string, string | undefined>;
  dormantSessions: ReadonlySet<string>;
  windowStates: Readonly<Record<string, SessionState>>;
  windowAttention: Readonly<Record<string, AttentionReason>>;
  sessionAttention: (sessionId: string) => AttentionReason;
  accountBySession?: (sessionId: string) => string | null;
  emergencySinceBySession?: Readonly<Record<string, number>>;
  loopBySession?: Readonly<Record<string, ClaudeLoop>>;
}

function informativeLiveTitle(title: string, sessionId: string): string | null {
  const live = title.trim();
  if (live === "" || live === "Terminal" || live === sessionId.trim()) return null;
  return live;
}

export function paneRowTitle(
  title: string,
  sessionId: string,
  position: number,
): string {
  return informativeLiveTitle(title, sessionId) ?? `Pane ${position + 1}`;
}

function windowRowLabel(
  name: string,
  activeTitle: string | null,
  group: AgentGroupId,
  displayNumber: number,
): string {
  const trimmed = name.trim();
  if (trimmed !== "") return trimmed;
  if (activeTitle !== null) return activeTitle;
  if (group !== "shell") return `${GROUP_LABEL[group]} ${displayNumber}`;
  return `Window ${displayNumber}`;
}

export function windowGroup(
  mux: MuxState,
  windowId: string,
  agentBySession: ReadonlyMap<string, string | undefined>,
): AgentGroupId {
  const win = mux.windows.find((w) => w.id === windowId);
  if (!win) return "shell";
  const leaves = allLeaves(win.root);
  const focused = leaves.find((l) => l.id === win.focusedLeafId);
  const ordered = focused ? [focused, ...leaves.filter((l) => l !== focused)] : leaves;
  const groups: AgentGroupId[] = [];
  for (const leaf of ordered) {
    const agent = agentBySession.get(leaf.sessionId);
    if (agent) groups.push(agentGroupOf(agent));
  }
  if (groups.includes("claude")) return "claude";
  return groups[0] ?? "shell";
}

export function distinctAccountLabels(
  labels: Iterable<string | null | undefined>,
): string[] {
  const out = new Set<string>();
  for (const label of labels) {
    const text = maskAccountLabel(label?.trim() ?? "");
    if (text !== "") out.add(text);
  }
  return [...out];
}

function paneAccountFields(
  input: SidebarModelInput,
  sessionId: string,
): {account?: string} {
  const [account] = distinctAccountLabels([input.accountBySession?.(sessionId)]);
  return account === undefined ? {} : {account};
}

function windowAccountFields(
  input: SidebarModelInput,
  leaves: ReadonlyArray<{sessionId: string}>,
  showPanes: boolean,
): {accountLabel?: string} {
  if (showPanes) return {};
  const labels = distinctAccountLabels(leaves.map((l) => input.accountBySession?.(l.sessionId)));
  return labels.length === 0 ? {} : {accountLabel: labels.join(", ")};
}

interface ChooserAccountNode {
  kind: string;
  expanded: boolean;
  sessionId: string;
  windowId?: string | undefined;
}

export function chooserRowAccountLabel(
  node: ChooserAccountNode,
  windows: ReadonlyArray<{id: string; panes: ReadonlyArray<{sessionId: string}>}>,
  chipFor: (sessionId: string) => string | null,
): string {
  if (node.kind !== "window") return maskAccountLabel(chipFor(node.sessionId) ?? "");
  if (node.expanded) return "";
  const panes = windows.find((w) => w.id === node.windowId)?.panes ?? [];
  return distinctAccountLabels(panes.map((p) => chipFor(p.sessionId))).join(", ");
}

export function focusedFirstSessionIds(
  leaves: ReadonlyArray<{id: string; sessionId: string}>,
  focusedLeafId: string | undefined,
): string[] {
  const focused = leaves.filter((l) => l.id === focusedLeafId);
  const others = leaves.filter((l) => l.id !== focusedLeafId);
  return [...focused, ...others].map((l) => l.sessionId);
}

type SidebarRowDraft = Omit<SidebarRow, "displayNumber" | "label">;

function emergencyFields(
  input: SidebarModelInput,
  leaves: ReadonlyArray<{sessionId: string}>,
): {emergencySince?: number; emergencySessionIds?: string[]} {
  const ids = [...new Set(leaves.map((l) => l.sessionId))];
  const since = oldestEmergencySince(input.emergencySinceBySession, ids);
  if (since === undefined) return {};
  const emergencyIds = ids
    .filter((id) => emergencySinceOf(input.emergencySinceBySession, id) !== undefined)
    .sort((a, b) =>
      compareEmergencyFirst(
        emergencySinceOf(input.emergencySinceBySession, a),
        emergencySinceOf(input.emergencySinceBySession, b),
      ),
    );
  return {emergencySince: since, emergencySessionIds: emergencyIds};
}

function paneLoopFields(input: SidebarModelInput, sessionId: string): {loop?: ClaudeLoop} {
  const loop = loopOf(input.loopBySession, sessionId);
  return loop === undefined ? {} : {loop};
}

function windowLoopFields(
  input: SidebarModelInput,
  leaves: ReadonlyArray<{sessionId: string}>,
): {loop?: ClaudeLoop; loopPaneCount?: number} {
  const loops = leaves
    .map((l) => loopOf(input.loopBySession, l.sessionId))
    .filter((loop): loop is ClaudeLoop => loop !== undefined);
  if (loops.length === 0) return {};
  const most = loops.reduce((best, next) => (next.iterations > best.iterations ? next : best));
  return {loop: most, loopPaneCount: loops.length};
}

export function buildSidebarModel(input: SidebarModelInput): SidebarGroup[] {
  const {mux, agentBySession, dormantSessions} = input;
  const byGroup = new Map<AgentGroupId, SidebarRowDraft[]>();
  const activeTitles = new Map<string, string | null>();
  const groupOfWindow = new Map<string, AgentGroupId>();
  const emergencyRows: SidebarRowDraft[] = [];
  mux.windows.forEach((win, index) => {
    const leaves = allLeaves(win.root);
    const focusedLeaf = leaves.find((l) => l.id === win.focusedLeafId) ?? leaves[0];
    activeTitles.set(
      win.id,
      focusedLeaf ? informativeLiveTitle(focusedLeaf.title, focusedLeaf.sessionId) : null,
    );
    const active = win.id === mux.activeWindowId;
    const mentionCount = leaves.filter(
      (l) => input.sessionAttention(l.sessionId) === "needs-response",
    ).length;
    const showPanes = active && leaves.length > 1;
    const row: SidebarRowDraft = {
      windowId: win.id,
      name: win.name,
      index,
      active,
      state: input.windowStates[win.id] ?? "idle",
      mentionCount,
      unread: (input.windowAttention[win.id] ?? "none") === "finished",
      dormant: leaves.length > 0 && leaves.every((l) => dormantSessions.has(l.sessionId)),
      panes: showPanes
        ? leaves.map((l, i) => ({
            leafId: l.id,
            title: paneRowTitle(l.title, l.sessionId, i),
            focused: l.id === win.focusedLeafId,
            mention: input.sessionAttention(l.sessionId) === "needs-response",
            ...paneAccountFields(input, l.sessionId),
            ...paneLoopFields(input, l.sessionId),
          }))
        : [],
      ...windowAccountFields(input, leaves, showPanes),
      sessionIds: focusedFirstSessionIds(leaves, win.focusedLeafId),
      ...emergencyFields(input, leaves),
      ...windowLoopFields(input, leaves),
    };
    const group = windowGroup(mux, win.id, agentBySession);
    groupOfWindow.set(win.id, group);
    if (row.emergencySince !== undefined) {
      emergencyRows.push(row);
      return;
    }
    const rows = byGroup.get(group) ?? [];
    rows.push(row);
    byGroup.set(group, rows);
  });
  return numberGroups(orderGroups(emergencyRows, byGroup), activeTitles, groupOfWindow);
}

interface SidebarGroupDraft {
  id: SidebarGroupId;
  label: string;
  rows: SidebarRowDraft[];
}

function orderGroups(
  emergencyRows: SidebarRowDraft[],
  byGroup: ReadonlyMap<AgentGroupId, SidebarRowDraft[]>,
): SidebarGroupDraft[] {
  emergencyRows.sort((a, b) => compareEmergencyFirst(a.emergencySince, b.emergencySince));
  const ordered: SidebarGroupDraft[] = [];
  if (emergencyRows.length > 0) {
    ordered.push({id: "emergency", label: EMERGENCY_GROUP_LABEL, rows: emergencyRows});
  }
  for (const id of GROUP_ORDER) {
    if (id === "shell" || byGroup.has(id)) {
      ordered.push({id, label: GROUP_LABEL[id], rows: byGroup.get(id) ?? []});
    }
  }
  return ordered;
}

function numberGroups(
  ordered: ReadonlyArray<SidebarGroupDraft>,
  activeTitles: ReadonlyMap<string, string | null>,
  groupOfWindow: ReadonlyMap<string, AgentGroupId>,
): SidebarGroup[] {
  let displayNumber = 0;
  return ordered.map((group) => ({
    id: group.id,
    label: group.label,
    rows: group.rows.map((draft) => {
      displayNumber += 1;
      const label = windowRowLabel(
        draft.name,
        activeTitles.get(draft.windowId) ?? null,
        groupOfWindow.get(draft.windowId) ?? "shell",
        displayNumber,
      );
      return {...draft, displayNumber, label};
    }),
  }));
}

export function windowDisplayNumber(
  groups: ReadonlyArray<SidebarGroup>,
  windowId: string,
): number | null {
  const found = groups.flatMap((group) => group.rows).find((row) => row.windowId === windowId);
  return found?.displayNumber ?? null;
}

export function stateLabel(state: SessionState): string {
  switch (state) {
    case "working":
      return "Working";
    case "awaiting":
      return "Waiting";
    case "dead":
      return "Ended";
    case "idle":
      return "Idle";
  }
}

export function presenceClassFor(state: SessionState): string | null {
  switch (state) {
    case "working":
      return "ss-presence--online";
    case "awaiting":
      return "ss-presence--idle";
    case "dead":
      return "ss-presence--dnd";
    case "idle":
      return null;
  }
}

function dropSlot<T extends {index: number; top: number; bottom: number}>(
  rows: readonly T[],
  position: number,
): {row: T; side: "before" | "after"} | null {
  for (const row of rows) {
    if (position < row.top + (row.bottom - row.top) / 2) return {row, side: "before"};
  }
  const last = rows[rows.length - 1];
  return last ? {row: last, side: "after"} : null;
}

export function dropInsertIndex(
  rows: ReadonlyArray<{index: number; top: number; bottom: number}>,
  clientY: number,
): number {
  const slot = dropSlot(rows, clientY);
  if (!slot) return 0;
  return slot.side === "before" ? slot.row.index : slot.row.index + 1;
}

export interface DropRow {
  windowId: string;
  index: number;
  top: number;
  bottom: number;
}

export interface DropMark {
  windowId: string;
  side: "before" | "after";
}

export function dropTarget(
  rows: readonly DropRow[],
  position: number,
  sourceId?: string,
): {insertAt: number; toIndex: number; mark: DropMark | null} {
  const slot = dropSlot(rows, position);
  const insertAt = slot ? (slot.side === "before" ? slot.row.index : slot.row.index + 1) : 0;
  const from = rows.find((r) => r.windowId === sourceId)?.index ?? insertAt;
  const toIndex = insertAt > from ? insertAt - 1 : insertAt;
  const mark: DropMark | null = slot ? {windowId: slot.row.windowId, side: slot.side} : null;
  return {insertAt, toIndex, mark};
}

function arrowStep(key: string, horizontal: boolean): number {
  if (key === "ArrowDown" || (horizontal && key === "ArrowRight")) return 1;
  if (key === "ArrowUp" || (horizontal && key === "ArrowLeft")) return -1;
  return 0;
}

export function nextRowIndex(
  key: string,
  current: number,
  count: number,
  horizontal = false,
): number {
  if (count === 0) return -1;
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  const step = arrowStep(key, horizontal);
  if (step === 0) return -1;
  return step > 0 ? Math.min(count - 1, current + 1) : Math.max(0, current - 1);
}

export const DETAIL_PANE_STORAGE_KEY = "ghostmux_detail_pane_open";

export function browserStorage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function readDetailOpen(
  storage: Pick<Storage, "getItem"> | null | undefined,
): boolean {
  try {
    return storage?.getItem(DETAIL_PANE_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

export function writeDetailOpen(
  storage: Pick<Storage, "setItem"> | null | undefined,
  open: boolean,
): void {
  try {
    storage?.setItem(DETAIL_PANE_STORAGE_KEY, open ? "1" : "0");
  } catch {
  }
}
