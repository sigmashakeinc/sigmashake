import { createContext, useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactElement, type ReactNode } from "react";
import { Toggle } from "../components/ui/toggle";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { fetchApiResult } from "./apiResult";
import { describeFailure } from "./autoAccept";

export const SWITCHES_URL = "/api/terminal/switches";
export const SWITCHES_POLL_MS = 15_000;
export const SWITCHES_POLL_MAX_MS = 120_000;
const SWITCHES_TIMEOUT_MS = 5000;

export type SwitchKey = "cloud_tests" | "openrig_sessions";

export type SwitchSessions = Record<string, Partial<Record<SwitchKey, boolean>>>;

export interface SwitchState {
  cloud_tests: boolean;
  openrig_sessions: boolean;
  updated_at: string | null;
  sessions: SwitchSessions;
}

export type WindowSwitchValue = "on" | "off" | "mixed";

export function windowSwitchValue(
  state: SwitchState,
  key: SwitchKey,
  sessionIds: readonly string[],
): WindowSwitchValue {
  const values = new Set<boolean>();
  if (sessionIds.length === 0) values.add(state[key]);
  for (const id of sessionIds) values.add(state.sessions[id]?.[key] ?? state[key]);
  if (values.size > 1) return "mixed";
  return values.has(true) ? "on" : "off";
}

export function withSessionValues(
  state: SwitchState,
  patch: Partial<Record<SwitchKey, boolean>>,
  sessionIds: readonly string[],
): SwitchState {
  const sessions: SwitchSessions = { ...state.sessions };
  for (const id of sessionIds) sessions[id] = { ...sessions[id], ...patch };
  return { ...state, sessions };
}

export function newPaneSwitchPatch(
  state: SwitchState,
  previousIds: readonly string[],
  addedIds: readonly string[],
): Partial<Record<SwitchKey, boolean>> {
  const patch: Partial<Record<SwitchKey, boolean>> = {};
  if (previousIds.length === 0) return patch;
  for (const row of SWITCH_ROWS) {
    const value = windowSwitchValue(state, row.key, previousIds);
    if (value === "mixed") continue;
    const want = value === "on";
    if (addedIds.some((id) => (state.sessions[id]?.[row.key] ?? state[row.key]) !== want)) {
      patch[row.key] = want;
    }
  }
  return patch;
}

export function activationSwitchPatch(
  state: SwitchState,
  sessionIds: readonly string[],
): { patch: Partial<Record<SwitchKey, boolean>>; targetIds: string[] } {
  const patch: Partial<Record<SwitchKey, boolean>> = {};
  const targets = new Set<string>();
  if (sessionIds.length < 2) return { patch, targetIds: [] };
  for (const row of SWITCH_ROWS) {
    const held = sessionIds.flatMap((id) => {
      const value = state.sessions[id]?.[row.key];
      return value === undefined ? [] : [value];
    });
    if (held.length === 0 || held.length === sessionIds.length) continue;
    if (new Set(held).size !== 1) continue;
    patch[row.key] = held[0] === true;
    for (const id of sessionIds) {
      if (state.sessions[id]?.[row.key] === undefined) targets.add(id);
    }
  }
  return { patch, targetIds: sessionIds.filter((id) => targets.has(id)) };
}

export interface SwitchRow {
  key: SwitchKey;
  label: string;
  short: string;
  help: string;
}

export const SWITCH_ROWS: readonly SwitchRow[] = [
  {
    key: "cloud_tests",
    label: "Cloud tests",
    short: "Cloud",
    help: "Off: tests started in this window run on this machine, not in the cloud. On: the gate default.",
  },
  {
    key: "openrig_sessions",
    label: "OpenRig sessions",
    short: "Rig",
    help: "Off: this window starts no new rig seats. Running seats keep running.",
  },
];

const rowStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  gap: 8,
  flexWrap: "wrap",
  paddingBlock: 4,
  cursor: "default",
};

const rowHelpStyle: CSSProperties = {
  fontSize: 11,
  fontWeight: 400,
  letterSpacing: 0,
  flexBasis: "100%",
  whiteSpace: "normal",
  paddingLeft: 28,
};

const helpStyle: CSSProperties = {
  fontSize: 11,
  fontWeight: 400,
  letterSpacing: 0,
};

export const compactRootStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  justifyContent: "flex-end",
  gap: 6,
  flex: "0 1 auto",
  flexWrap: "nowrap",
  minWidth: 70,
  padding: 4,
  fontSize: 11,
  fontWeight: 400,
  letterSpacing: 0,
  pointerEvents: "auto",
};

const compactItemStyle: CSSProperties = {
  display: "inline-flex",
  alignItems: "center",
  gap: 4,
  flex: "0 1 auto",
  minWidth: 28,
  whiteSpace: "nowrap",
};

const compactTextStyle: CSSProperties = {
  minWidth: 0,
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
};

const compactValueStyle: CSSProperties = { ...helpStyle, ...compactTextStyle };

const compactStatusStyle: CSSProperties = {
  ...compactTextStyle,
  flexShrink: 1,
  fontSize: 11,
  fontWeight: 600,
  letterSpacing: 0,
};

const visuallyHiddenStyle: CSSProperties = {
  position: "absolute",
  width: 1,
  height: 1,
  padding: 0,
  margin: -1,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
  border: 0,
};

export const SKIPPED_TEXT = "the daemon knows no session of this window";

interface RawSwitchState {
  cloud_tests: boolean;
  openrig_sessions: boolean;
  updated_at: string | null;
  sessions?: SwitchSessions;
  skipped_session_ids?: unknown;
}

function isRawSwitchState(value: unknown): value is RawSwitchState {
  if (typeof value !== "object" || value === null) return false;
  const rec = value as Record<string, unknown>;
  const sessions = rec["sessions"];
  return (
    typeof rec["cloud_tests"] === "boolean" &&
    typeof rec["openrig_sessions"] === "boolean" &&
    (rec["updated_at"] === null || typeof rec["updated_at"] === "string") &&
    (sessions === undefined || (typeof sessions === "object" && sessions !== null && !Array.isArray(sessions)))
  );
}

function normalizeSwitchState(raw: RawSwitchState): SwitchState {
  return {
    cloud_tests: raw.cloud_tests,
    openrig_sessions: raw.openrig_sessions,
    updated_at: raw.updated_at,
    sessions: raw.sessions ?? {},
  };
}

function skippedIds(raw: RawSwitchState): string[] {
  const list = raw.skipped_session_ids;
  return Array.isArray(list) ? list.filter((id): id is string => typeof id === "string") : [];
}

const mixedTrackStyle: CSSProperties = {
  display: "inline-flex",
  alignItems: "center",
  justifyContent: "center",
  flexShrink: 0,
  width: 28,
  height: 16,
  padding: 2,
  borderRadius: 9999,
  border: "1px solid var(--ds-border-strong)",
  background: "var(--ds-bg-subtle)",
};

const mixedThumbStyle: CSSProperties = {
  display: "block",
  width: 10,
  height: 10,
  borderRadius: 9999,
  background: "var(--ds-text-secondary)",
};

interface MixedSwitchProps {
  id?: string | undefined;
  label: string;
  title: string;
  disabled: boolean;
  ariaDescribedBy?: string | undefined;
  onChange: (next: boolean) => void;
}

function MixedSwitch({ id, label, title, disabled, ariaDescribedBy, onChange }: MixedSwitchProps): ReactElement {
  return (
    <>
      <button
        type="button"
        id={id}
        role="switch"
        aria-checked="mixed"
        aria-label={label}
        aria-describedby={ariaDescribedBy}
        title={title}
        disabled={disabled}
        onClick={() => onChange(true)}
        style={{ ...mixedTrackStyle, opacity: disabled ? 0.45 : 1, cursor: disabled ? "not-allowed" : "pointer" }}
      >
        <span aria-hidden="true" style={mixedThumbStyle} />
      </button>
      <span className="term-switch-mixed" style={helpStyle}>mixed</span>
    </>
  );
}

function requestInit(method: "GET" | "PUT", body?: unknown): RequestInit {
  const headers: Record<string, string> = { ...csrfHeaders() };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  return {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(SWITCHES_TIMEOUT_MS),
  };
}

export async function fetchSwitches(): Promise<{ ok: true; state: SwitchState } | { ok: false; error: string }> {
  const result = await fetchApiResult(SWITCHES_URL, requestInit("GET"), isRawSwitchState);
  return result.kind === "success"
    ? { ok: true, state: normalizeSwitchState(result.data) }
    : { ok: false, error: describeFailure(result) };
}

export type FlipResult = { ok: true; state: SwitchState } | { ok: false; state: SwitchState; error: string };

export async function putSwitchPatch(
  before: SwitchState,
  patch: Partial<Record<SwitchKey, boolean>>,
  sessionIds: readonly string[],
): Promise<FlipResult> {
  const body = sessionIds.length > 0 ? { ...patch, session_ids: sessionIds } : patch;
  const result = await fetchApiResult(SWITCHES_URL, requestInit("PUT", body), isRawSwitchState);
  if (result.kind !== "success") return { ok: false, state: before, error: describeFailure(result) };
  const skipped = skippedIds(result.data);
  if (sessionIds.length > 0 && sessionIds.every((id) => skipped.includes(id))) {
    return { ok: false, state: before, error: SKIPPED_TEXT };
  }
  return { ok: true, state: normalizeSwitchState(result.data) };
}

export function putSwitch(
  before: SwitchState,
  key: SwitchKey,
  next: boolean,
  sessionIds: readonly string[] = [],
): Promise<FlipResult> {
  return putSwitchPatch(before, { [key]: next }, sessionIds);
}

export interface TerminalSwitchesViewProps {
  state: SwitchState | null;
  error: string | null;
  busy: SwitchKey | null;
  blockedReason: string | null;
  onFlip: (key: SwitchKey, next: boolean) => unknown;
  sessionIds?: readonly string[];
  windowTitle?: string;
  compact?: boolean;
  idPrefix?: string;
}

export function switchToggleName(label: string, windowTitle: string): string {
  return windowTitle === "" ? label : `${label}, window ${windowTitle}`;
}

interface SwitchRowModel {
  row: SwitchRow;
  value: WindowSwitchValue;
  checked: boolean;
  disabled: boolean;
  name: string;
  flip: (next: boolean) => unknown;
}

function switchRowModels(props: TerminalSwitchesViewProps): SwitchRowModel[] {
  const { state, busy, blockedReason, onFlip, sessionIds = [], windowTitle = "" } = props;
  return SWITCH_ROWS.map((row) => {
    const value = state === null ? "off" : windowSwitchValue(state, row.key, sessionIds);
    return {
      row,
      value,
      checked: value === "on",
      disabled: state === null || sessionIds.length === 0 || blockedReason !== null || busy !== null,
      name: switchToggleName(row.label, windowTitle),
      flip: (next: boolean) => onFlip(row.key, next),
    };
  });
}

export function TerminalSwitchesView(props: TerminalSwitchesViewProps): ReactElement {
  if (props.compact === true) return compactSwitches(props);
  const { error, blockedReason } = props;
  return (
    <div data-testid="terminal-switches">
      {switchRowModels(props).map(({ row, value, checked, disabled, name, flip }) => (
        <div key={row.key} className="ss-channel term-switch" style={rowStyle} data-switch={row.key}>
          <span className="ss-channel-name"><span>{row.label}</span></span>
          {value === "mixed" ? (
            <MixedSwitch
              id={`term-switch-${row.key}`}
              label={name}
              disabled={disabled}
              title={`${name} — ${value}`}
              ariaDescribedBy={`term-switch-${row.key}-help`}
              onChange={flip}
            />
          ) : (
            <Toggle
              id={`term-switch-${row.key}`}
              size="sm"
              label={name}
              checked={checked}
              disabled={disabled}
              title={`${name} — ${value}`}
              ariaDescribedBy={`term-switch-${row.key}-help`}
              onChange={flip}
            />
          )}
          <span id={`term-switch-${row.key}-help`} className="term-switch-help" style={rowHelpStyle}>
            {row.help}
          </span>
        </div>
      ))}
      {blockedReason === null ? null : (
        <div className="term-switch-reason" style={helpStyle}>{blockedReason}</div>
      )}
      {error === null ? null : (
        <div role="alert" className="term-switch-error" style={helpStyle}>{error}</div>
      )}
    </div>
  );
}

export function CompactSwitchItem({
  dataKey,
  short,
  name,
  on,
  mixed = false,
  disabled,
  title,
  ariaDescribedBy,
  onChange,
}: {
  dataKey: string;
  short: string;
  name: string;
  on: boolean;
  mixed?: boolean;
  disabled: boolean;
  title: string;
  ariaDescribedBy?: string | undefined;
  onChange: (next: boolean) => unknown;
}): ReactElement {
  const value = mixed ? "mixed" : on ? "on" : "off";
  return (
    <div key={dataKey} className="term-switch" style={compactItemStyle} data-switch={dataKey}>
      <span aria-hidden="true" style={compactTextStyle}>{short}</span>
      {mixed ? (
        <MixedSwitch label={name} disabled={disabled} title={title} ariaDescribedBy={ariaDescribedBy} onChange={onChange} />
      ) : (
        <>
          <span aria-hidden="true" style={compactValueStyle}>{value}</span>
          <Toggle
            size="sm"
            label={name}
            checked={on}
            disabled={disabled}
            title={title}
            ariaDescribedBy={ariaDescribedBy}
            onChange={onChange}
          />
        </>
      )}
    </div>
  );
}

export function CompactStatusMark({
  id,
  mark,
  full,
  testId,
}: {
  id: string;
  mark: string;
  full: string;
  testId?: string | undefined;
}): ReactElement {
  return (
    <>
      <span id={id} style={visuallyHiddenStyle}>{full}</span>
      <span aria-hidden="true" title={full} style={compactStatusStyle} data-testid={testId}>{mark}</span>
    </>
  );
}

function switchStatus(
  busy: SwitchKey | null,
  blockedReason: string | null,
  error: string | null,
): { mark: string; full: string } | null {
  const full = [blockedReason, error, busy === null ? null : "Saving."]
    .filter((part): part is string => part !== null)
    .join(" ");
  if (full === "") return null;
  const mark = blockedReason !== null ? "Blocked" : error !== null ? "Error" : "Saving";
  return { mark, full };
}

function compactSwitches(props: TerminalSwitchesViewProps): ReactElement {
  const { busy, blockedReason, error, idPrefix = "term-switch" } = props;
  const status = switchStatus(busy, blockedReason, error);
  const statusId = `${idPrefix}-status`;
  const describedBy = status === null ? undefined : statusId;
  return (
    <div data-testid="pane-switches" style={compactRootStyle} onClick={(e) => e.stopPropagation()}>
      {switchRowModels(props).map(({ row, value, checked, disabled, name, flip }) =>
        CompactSwitchItem({
          dataKey: row.key,
          short: row.short,
          name,
          on: checked,
          mixed: value === "mixed",
          disabled,
          title: `${name} — ${value}. ${row.help}`,
          ariaDescribedBy: describedBy,
          onChange: flip,
        }),
      )}
      {status === null ? null : (
        <CompactStatusMark id={statusId} mark={status.mark} full={status.full} />
      )}
    </div>
  );
}

interface SwitchRefs {
  busy: { current: SwitchKey | null };
  generation: { current: number };
  alive: { current: boolean };
}

interface SwitchSetters {
  setState: (state: SwitchState | null) => void;
  setError: (error: string | null) => void;
  setBusy: (key: SwitchKey | null) => void;
}

export function nextSwitchesDelay(previousMs: number, ok: boolean): number {
  return ok ? SWITCHES_POLL_MS : Math.min(previousMs * 2, SWITCHES_POLL_MAX_MS);
}

async function pollSwitches(refs: SwitchRefs, set: SwitchSetters): Promise<boolean> {
  if (refs.busy.current !== null) return true;
  const generation = refs.generation.current;
  const got = await fetchSwitches();
  const stale = !refs.alive.current || refs.busy.current !== null || refs.generation.current !== generation;
  if (stale) return true;
  if (!got.ok) {
    set.setError(got.error);
    return false;
  }
  set.setState(got.state);
  set.setError(null);
  return true;
}

async function flipSwitch(
  refs: SwitchRefs,
  set: SwitchSetters,
  before: SwitchState | null,
  key: SwitchKey,
  next: boolean,
  sessionIds: readonly string[],
): Promise<void> {
  if (before === null || sessionIds.length === 0 || refs.busy.current !== null) return;
  refs.generation.current += 1;
  refs.busy.current = key;
  set.setBusy(key);
  set.setError(null);
  set.setState(withSessionValues(before, { [key]: next }, sessionIds));
  const result = await putSwitch(before, key, next, sessionIds);
  refs.busy.current = null;
  if (!refs.alive.current) return;
  set.setBusy(null);
  set.setState(result.state);
  if (!result.ok) set.setError(result.error);
}

async function applyToNewPanes(
  refs: SwitchRefs,
  set: SwitchSetters,
  state: SwitchState,
  previousIds: readonly string[],
  addedIds: readonly string[],
): Promise<void> {
  const patch = newPaneSwitchPatch(state, previousIds, addedIds);
  if (Object.keys(patch).length === 0) return;
  refs.generation.current += 1;
  const result = await putSwitchPatch(state, patch, addedIds);
  if (!refs.alive.current || refs.busy.current !== null) return;
  if (result.ok) set.setState(result.state);
  else set.setError(result.error);
}

function useSwitchesPoll(refs: SwitchRefs, set: SwitchSetters): void {
  useEffect(() => {
    refs.alive.current = true;
    let cancelTimer: (() => void) | undefined;
    const tick = async (waitMs: number): Promise<void> => {
      const ok = await pollSwitches(refs, set);
      if (!refs.alive.current) return;
      const next = nextSwitchesDelay(waitMs, ok);
      cancelTimer = after(next, () => void tick(next));
    };
    void tick(SWITCHES_POLL_MS);
    return () => {
      refs.alive.current = false;
      if (cancelTimer !== undefined) cancelTimer();
    };
  }, []);
}

async function reconcileActiveWindow(
  refs: SwitchRefs,
  set: SwitchSetters,
  state: SwitchState,
  sessionIds: readonly string[],
): Promise<void> {
  const { patch, targetIds } = activationSwitchPatch(state, sessionIds);
  if (Object.keys(patch).length === 0 || targetIds.length === 0 || refs.busy.current !== null) return;
  refs.generation.current += 1;
  const result = await putSwitchPatch(state, patch, targetIds);
  if (!refs.alive.current || refs.busy.current !== null) return;
  if (result.ok) set.setState(result.state);
  else set.setError(result.error);
}

export interface TerminalSwitchesProps {
  windowId: string | null;
  windowTitle: string;
  sessionIds: readonly string[];
}

export function useTerminalSwitches({ windowId, windowTitle, sessionIds }: TerminalSwitchesProps): TerminalSwitchesViewProps {
  const [state, setState] = useState<SwitchState | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<SwitchKey | null>(null);
  const refs: SwitchRefs = {
    busy: useRef<SwitchKey | null>(null),
    generation: useRef(0),
    alive: useRef(false),
  };
  const set: SwitchSetters = { setState, setError, setBusy };
  useSwitchesPoll(refs, set);

  const stateRef = useRef<SwitchState | null>(null);
  stateRef.current = state;
  const previous = useRef<{ windowId: string | null; ids: readonly string[] }>({ windowId: null, ids: [] });
  const reconciled = useRef<string | null>(null);
  const idsKey = sessionIds.join("\n");
  const stateLoaded = state !== null;
  useEffect(() => {
    const before = previous.current;
    previous.current = { windowId, ids: sessionIds };
    const current = stateRef.current;
    if (windowId === null) {
      reconciled.current = null;
      return;
    }
    if (current === null) return;
    if (reconciled.current !== windowId) {
      reconciled.current = windowId;
      void reconcileActiveWindow(refs, set, current, sessionIds);
      return;
    }
    if (before.windowId !== windowId) return;
    const added = sessionIds.filter((id) => !before.ids.includes(id));
    if (added.length === 0) return;
    void applyToNewPanes(refs, set, current, before.ids, added);
  }, [windowId, idsKey, stateLoaded]);

  const onFlip = useCallback(
    (key: SwitchKey, next: boolean) => void flipSwitch(refs, set, state, key, next, sessionIds),
    [state, idsKey],
  );
  return {
    state,
    error,
    busy,
    blockedReason: null,
    sessionIds,
    windowTitle,
    onFlip,
  };
}

export const PaneSwitchesContext = createContext<((paneId: string) => ReactNode) | null>(null);

export function TerminalSwitchesProvider({
  children,
  ...input
}: TerminalSwitchesProps & { children: ReactNode }): ReactElement {
  const view = useTerminalSwitches(input);
  const idsKey = view.sessionIds?.join("\n") ?? "";
  const renderFor = useMemo(
    () => (paneId: string): ReactElement => (
      <TerminalSwitchesView {...view} compact idPrefix={`term-switch-${paneId.replace(/[^A-Za-z0-9_-]/g, "_")}`} />
    ),
    [view.state, view.error, view.busy, view.blockedReason, view.windowTitle, view.onFlip, idsKey],
  );
  return <PaneSwitchesContext.Provider value={renderFor}>{children}</PaneSwitchesContext.Provider>;
}
