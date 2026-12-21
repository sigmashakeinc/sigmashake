import {
  type ChangeEvent,
  type FormEvent,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
  memo,
  useCallback,
  useEffect,
  useReducer,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type {DomainPattern} from "../../lib/domain-pattern";
import {after} from "../../lib/timers";
import {CollapsibleSectionHeader} from "../../components/shell/CollapsibleSectionHeader";
import {useNarrowViewport} from "../useNarrowViewport";
import {type NetworkLayoutStore, sharedNetworkLayoutStore} from "./networkLayout";
import {
  type DomainRow,
  type HostSource,
  type RecentHost,
  filterRows,
  parseNetworkInput,
  scopeOf,
  summaryText,
} from "./networkModel";
import {type NetworkSnapshot, type NetworkStore, sharedNetworkStore} from "./networkStore";
import {ALLOW_ALL_WARNING, type PaneAllowAllStore, sharedPaneAllowAllStore} from "./paneAllowAll";

export const CONFIRM_MS = 4_000;
export const FILTER_MIN_ROWS = 5;

export interface NetworkBoardHeaderProps {
  readonly collapsed: boolean;
  readonly summary: string;
  readonly bodyId: string;
  readonly onToggleCollapse: () => void;
}

export function NetworkBoardHeader({collapsed, summary, bodyId, onToggleCollapse}: NetworkBoardHeaderProps): ReactElement {
  return (
    <CollapsibleSectionHeader
      title="Network rules"
      summary={summary}
      collapsed={collapsed}
      bodyId={bodyId}
      expandLabel="Expand network rules"
      collapseLabel="Collapse network rules"
      onToggle={onToggleCollapse}
      classPrefix="nb"
    />
  );
}

export function headerSummary(snapshot: NetworkSnapshot): string {
  const kind = snapshot.problem?.kind;
  if (kind === "auth") return "Sign in";
  return summaryText(snapshot.rows);
}

export interface NetworkBoardBodyProps {
  readonly snapshot: NetworkSnapshot;
  readonly bodyId: string;
  readonly errorId: string;
  readonly onAllow: (pattern: DomainPattern, source?: HostSource) => Promise<boolean>;
  readonly onRemove: (row: DomainRow) => Promise<boolean>;
  readonly confirmMs?: number;
  readonly allowAll?: AllowAllView;
}

export interface AllowAllView {
  readonly paneName: string | null;
  readonly enabled: boolean;
  readonly pending: boolean;
  readonly error: string | null;
  readonly onToggle: (next: boolean) => void;
}

export function AllowAllRow({view}: {view: AllowAllView}): ReactElement {
  const {paneName, enabled, pending, error, onToggle} = view;
  return (
    <div className="nb-allowall">
      <div className="nb-allowall-row">
        <button
          type="button"
          role="switch"
          className="ss-btn ss-btn--sm ss-btn--secondary nb-switch"
          aria-checked={paneName !== null && enabled}
          data-on={paneName !== null && enabled ? "true" : undefined}
          disabled={paneName === null || pending}
          onClick={() => onToggle(!enabled)}
        >
          Allow all domains
        </button>
        <span className="nb-allowall-pane">{paneName === null ? "No pane has the focus." : `Pane: ${paneName}`}</span>
      </div>
      <div className="nb-allowall-live" role="status" aria-live="polite">
        {paneName !== null && enabled ? (
          <p className="nb-allowall-warning" data-testid="allowall-warning">
            {ALLOW_ALL_WARNING}
          </p>
        ) : null}
      </div>
      {error === null ? null : (
        <p className="nb-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function keepKeys(event: KeyboardEvent<HTMLInputElement>): boolean {
  if (event.key === "Escape") return false;
  event.stopPropagation();
  return true;
}

function ScopeBadge({row}: {row: DomainRow}): ReactElement {
  const scope = scopeOf(row);
  return (
    <span className="nb-scope" data-scope={scope}>
      {scope === "exact" ? "exact" : "+ subdomains"}
    </span>
  );
}

interface RecentChipsProps {
  readonly recent: readonly RecentHost[];
  readonly pending: ReadonlySet<string>;
  readonly onChip: (chip: RecentHost) => void;
}

function RecentChips({recent, pending, onChip}: RecentChipsProps): ReactElement {
  return (
    <div className="nb-recent" role="group" aria-label="Recently asked">
      {recent.map((chip) => (
        <span key={chip.host} className="nb-chip">
          <span className="nb-chip-host">{chip.host}</span>
          {chip.count > 1 ? <span className="nb-chip-count">{`×${chip.count}`}</span> : null}
          <span className="nb-chip-source" title={`Asked through ${chip.source}`}>
            {chip.source}
          </span>
          <button
            type="button"
            className="ss-btn ss-btn--sm ss-btn--secondary nb-chip-allow"
            aria-label={`Allow ${chip.host}`}
            disabled={pending.has(chip.host)}
            onClick={() => onChip(chip)}
          >
            Allow
          </button>
        </span>
      ))}
    </div>
  );
}

interface RowListProps {
  readonly rows: readonly DomainRow[];
  readonly total: number;
  readonly pending: ReadonlySet<string>;
  readonly confirmId: string | null;
  readonly onRemoveClick: (row: DomainRow) => void;
}

interface RemoveCellProps {
  readonly row: DomainRow;
  readonly pending: boolean;
  readonly confirming: boolean;
  readonly onRemoveClick: (row: DomainRow) => void;
}

function RemoveCell({row, pending, confirming, onRemoveClick}: RemoveCellProps): ReactElement {
  if (row.owned === true) {
    return <span className="nb-note">Owned domain: change it on the dashboard Network tab.</span>;
  }
  if (!row.removable || row.decision !== "allow") {
    return <span className="nb-note">Change it on the dashboard Rules page.</span>;
  }
  return (
    <button
      type="button"
      className="ss-btn ss-btn--sm ss-btn--ghost nb-remove"
      data-confirm={confirming ? "true" : undefined}
      aria-label={confirming ? `Confirm remove ${row.display}` : `Remove ${row.display}`}
      disabled={pending}
      onClick={() => onRemoveClick(row)}
    >
      {confirming ? "Confirm remove" : "Remove"}
    </button>
  );
}

function RowList({rows, total, pending, confirmId, onRemoveClick}: RowListProps): ReactElement {
  if (total === 0) return <p className="nb-empty">No domains allowed yet.</p>;
  if (rows.length === 0) return <p className="nb-empty">No match.</p>;
  return (
    <ul className="nb-list">
      {rows.map((row) => (
        <li key={row.ruleId} className="nb-row" data-enabled={row.enabled ? "true" : "false"}>
          <span className="nb-host">{row.display}</span>
          <ScopeBadge row={row} />
          {row.decision === "allow" ? null : (
            <span className="nb-decision" data-decision={row.decision}>
              {row.decision}
            </span>
          )}
          {row.enabled ? null : <span className="nb-disabled">(disabled)</span>}
          <RemoveCell row={row} pending={pending.has(row.ruleId)} confirming={confirmId === row.ruleId} onRemoveClick={onRemoveClick} />
        </li>
      ))}
    </ul>
  );
}

function statusText(snapshot: NetworkSnapshot, prompt: string | null): string {
  const failure = snapshot.notice?.tone === "error" ? snapshot.notice.text : null;
  return prompt ?? failure ?? snapshot.problem?.message ?? snapshot.notice?.text ?? "";
}

type Tone = NonNullable<NetworkSnapshot["notice"]>["tone"];

interface StatusView {
  readonly text: string;
  readonly tone: Tone;
}

function promptText(wildcard: DomainPattern | null, confirming: DomainRow | undefined): string | null {
  if (wildcard !== null) return `Allow ${wildcard.base} and all its subdomains?`;
  return confirming === undefined ? null : `Press Confirm to remove ${confirming.display}.`;
}

function statusView(snapshot: NetworkSnapshot, wildcard: DomainPattern | null, confirming: DomainRow | undefined): StatusView {
  const prompt = promptText(wildcard, confirming);
  const tone = prompt === null && snapshot.problem !== null ? "error" : (snapshot.notice?.tone ?? "ok");
  return {text: statusText(snapshot, prompt), tone};
}

function blockedMessage(snapshot: NetworkSnapshot): string | null {
  const {problem, rows} = snapshot;
  if (problem === null || rows !== null) return null;
  return problem.kind === "auth" ? problem.message : null;
}

function useConfirmRemove(confirmMs: number): readonly [string | null, (id: string | null) => void] {
  const [confirmId, setConfirmId] = useState<string | null>(null);
  useEffect(() => {
    if (confirmId === null) return;
    const cancelTimer = after(confirmMs, () => setConfirmId(null));
    const away = (event: Event): void => {
      const target = event.target;
      if (target instanceof Element && target.closest('[data-confirm="true"]') !== null) return;
      setConfirmId(null);
    };
    document.addEventListener("mousedown", away);
    return () => {
      cancelTimer();
      document.removeEventListener("mousedown", away);
    };
  }, [confirmId, confirmMs]);
  return [confirmId, setConfirmId];
}

interface FormState {
  readonly value: string;
  readonly error: string | null;
  readonly wildcard: DomainPattern | null;
}

const EMPTY_FORM: FormState = {value: "", error: null, wildcard: null};

type FormAction =
  | {readonly type: "type"; readonly value: string}
  | {readonly type: "refuse"; readonly error: string}
  | {readonly type: "confirm"; readonly pattern: DomainPattern}
  | {readonly type: "sending"}
  | {readonly type: "sent"; readonly submitted: string}
  | {readonly type: "reset"};

function formReducer(state: FormState, action: FormAction): FormState {
  switch (action.type) {
    case "type":
      return {value: action.value, error: null, wildcard: null};
    case "refuse":
      return {...state, error: action.error, wildcard: null};
    case "confirm":
      return {...state, error: null, wildcard: action.pattern};
    case "sending":
      return {...state, error: null, wildcard: null};
    case "sent":
      return state.value === action.submitted ? {...state, value: ""} : state;
    case "reset":
      return EMPTY_FORM;
  }
}

type SubmitStep =
  | {readonly type: "refuse"; readonly error: string}
  | {readonly type: "confirm"; readonly pattern: DomainPattern}
  | {readonly type: "send"; readonly pattern: DomainPattern};

function submitStep(value: string): SubmitStep {
  const parsed = parseNetworkInput(value);
  if (!parsed.ok) return {type: "refuse", error: parsed.error};
  return parsed.pattern.wildcard ? {type: "confirm", pattern: parsed.pattern} : {type: "send", pattern: parsed.pattern};
}

function hasInput(state: FormState): boolean {
  return state.value !== "" || state.error !== null || state.wildcard !== null;
}

function isBusy(value: string, pending: ReadonlySet<string>): boolean {
  const typed = parseNetworkInput(value);
  return typed.ok && pending.has(typed.pattern.display);
}

function afterAllow(dispatch: (action: FormAction) => void, submitted: string): (ok: boolean) => void {
  return (ok) => {
    if (ok) dispatch({type: "sent", submitted});
  };
}

interface AllowForm extends FormState {
  readonly busy: boolean;
  readonly inputRef: RefObject<HTMLInputElement | null>;
  readonly focusInput: () => void;
  readonly send: (pattern: DomainPattern) => void;
  readonly submit: (event: FormEvent) => void;
  readonly onInputKey: (event: KeyboardEvent<HTMLInputElement>) => void;
  readonly onInputChange: (event: ChangeEvent<HTMLInputElement>) => void;
  readonly onChip: (chip: RecentHost) => void;
}

function useAllowForm(onAllow: NetworkBoardBodyProps["onAllow"], pending: ReadonlySet<string>): AllowForm {
  const [state, dispatch] = useReducer(formReducer, EMPTY_FORM);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const focusInput = (): void => inputRef.current?.focus();

  const send = (pattern: DomainPattern): void => {
    dispatch({type: "sending"});
    void onAllow(pattern).then(afterAllow(dispatch, state.value));
    focusInput();
  };

  const submit = (event: FormEvent): void => {
    event.preventDefault();
    const step = submitStep(state.value);
    if (step.type === "send") send(step.pattern);
    else dispatch(step);
  };

  const onInputKey = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (keepKeys(event)) return;
    if (hasInput(state)) dispatch({type: "reset"});
    else inputRef.current?.blur();
  };

  const onInputChange = (event: ChangeEvent<HTMLInputElement>): void => {
    dispatch({type: "type", value: event.currentTarget.value});
  };

  const onChip = (chip: RecentHost): void => {
    const parsed = parseNetworkInput(chip.host);
    if (!parsed.ok) return;
    void onAllow(parsed.pattern, chip.source);
    focusInput();
  };

  return {
    ...state,
    busy: isBusy(state.value, pending),
    inputRef,
    focusInput,
    send,
    submit,
    onInputKey,
    onInputChange,
    onChip,
  };
}

function AddForm({form, errorId}: {form: AllowForm; errorId: string}): ReactElement {
  const {error} = form;
  return (
    <>
      <form className="nb-add" onSubmit={form.submit}>
        <input
          ref={form.inputRef}
          className="ss-input nb-input"
          aria-label="Domain to allow"
          placeholder="api.example.com or *.example.com"
          autoComplete="off"
          spellCheck={false}
          value={form.value}
          {...(error === null ? {} : {"aria-invalid": true, "aria-describedby": errorId})}
          onChange={form.onInputChange}
          onKeyDown={form.onInputKey}
        />
        <button type="submit" className="ss-btn ss-btn--sm ss-btn--secondary nb-allow" disabled={form.busy}>
          Allow
        </button>
      </form>
      <p className="nb-hint">{"Owned domains: Dashboard > Network tab."}</p>
      {error === null ? null : (
        <p className="nb-error" id={errorId} role="alert">
          {error}
        </p>
      )}
    </>
  );
}

interface StatusLineProps {
  readonly status: StatusView;
  readonly wildcard: DomainPattern | null;
  readonly onConfirm: (pattern: DomainPattern) => void;
}

function StatusLine({status, wildcard, onConfirm}: StatusLineProps): ReactElement {
  return (
    <div className="nb-statusline">
      <p className="nb-status" role="status" aria-live="polite" data-tone={status.tone}>
        {status.text}
      </p>
      {wildcard === null ? null : (
        <button
          type="button"
          className="ss-btn ss-btn--sm ss-btn--secondary nb-wild-confirm"
          aria-label={`Allow ${wildcard.base} and all its subdomains`}
          onClick={() => onConfirm(wildcard)}
        >
          Confirm
        </button>
      )}
    </div>
  );
}

function FilterInput({query, onChange}: {query: string; onChange: (query: string) => void}): ReactElement {
  return (
    <input
      className="ss-input nb-filter"
      type="search"
      aria-label="Filter allowed domains"
      value={query}
      onChange={(event) => onChange(event.currentTarget.value)}
      onKeyDown={(event) => {
        if (keepKeys(event)) return;
        onChange("");
      }}
    />
  );
}

export function NetworkBoardBody({snapshot, bodyId, errorId, onAllow, onRemove, confirmMs = CONFIRM_MS, allowAll}: NetworkBoardBodyProps): ReactElement {
  const {rows, recent, recentProblem, pending} = snapshot;
  const [query, setQuery] = useState("");
  const [confirmId, setConfirmId] = useConfirmRemove(confirmMs);
  const form = useAllowForm(onAllow, pending);
  const blocked = blockedMessage(snapshot);
  if (blocked !== null) {
    return (
      <div id={bodyId} className="nb-body">
        <p className="nb-status" role="status" aria-live="polite" data-tone="error">
          {blocked}
        </p>
      </div>
    );
  }

  const list = rows ?? [];
  const onRemoveClick = (row: DomainRow): void => {
    if (confirmId !== row.ruleId) {
      setConfirmId(row.ruleId);
      return;
    }
    setConfirmId(null);
    form.focusInput();
    void onRemove(row);
  };
  const onBodyKey = (event: KeyboardEvent<HTMLDivElement>): void => {
    if (event.key === "Escape" && confirmId !== null) setConfirmId(null);
  };
  const confirming = list.find((row) => row.ruleId === confirmId);
  const showFilter = list.length > FILTER_MIN_ROWS || query !== "";

  return (
    <div id={bodyId} className="nb-body" onKeyDown={onBodyKey}>
      {allowAll === undefined ? null : <AllowAllRow view={allowAll} />}
      <AddForm form={form} errorId={errorId} />
      <StatusLine status={statusView(snapshot, form.wildcard, confirming)} wildcard={form.wildcard} onConfirm={form.send} />
      {recent.length > 0 && recentProblem === null ? <RecentChips recent={recent} pending={pending} onChip={form.onChip} /> : null}
      {showFilter ? <FilterInput query={query} onChange={setQuery} /> : null}
      {rows === null ? null : (
        <RowList rows={filterRows(list, query)} total={list.length} pending={pending} confirmId={confirmId} onRemoveClick={onRemoveClick} />
      )}
    </div>
  );
}

export interface NetworkBoardPanelProps {
  readonly windowId: string;
  readonly collapsed: boolean;
  readonly store: NetworkStore;
  readonly layoutStore: NetworkLayoutStore;
  readonly focusedPaneId?: string | undefined;
  readonly focusedPaneName?: string | undefined;
  readonly paneStore?: PaneAllowAllStore;
}

function useAllowAllView(
  paneStore: PaneAllowAllStore,
  paneId: string | undefined,
  paneName: string | undefined,
  active: boolean,
): AllowAllView {
  const snap = useSyncExternalStore(paneStore.subscribe, paneStore.getSnapshot, paneStore.getSnapshot);
  const id = paneId ?? "";
  useEffect(() => {
    if (active && id !== "") void paneStore.load(id);
  }, [paneStore, id, active]);
  const onToggle = useCallback((next: boolean) => void paneStore.set(id, next), [paneStore, id]);
  return {
    paneName: id === "" ? null : paneName === undefined || paneName === "" ? id : paneName,
    enabled: snap.enabled.get(id) === true,
    pending: snap.pending.has(id),
    error: snap.errors.get(id) ?? null,
    onToggle,
  };
}

export function useAllowAllOn(paneId: string | undefined, store?: PaneAllowAllStore): boolean {
  const paneStore = store ?? sharedPaneAllowAllStore();
  const snap = useSyncExternalStore(paneStore.subscribe, paneStore.getSnapshot, paneStore.getSnapshot);
  const id = paneId ?? "";
  const known = snap.enabled.has(id);
  useEffect(() => {
    if (id !== "" && !known) void paneStore.load(id);
  }, [paneStore, id, known]);
  useEffect(() => () => paneStore.forget(id), [paneStore, id]);
  return snap.enabled.get(id) === true;
}

function PanelInner({windowId, collapsed, store, layoutStore, focusedPaneId, focusedPaneName, paneStore}: NetworkBoardPanelProps): ReactElement {
  const allowAll = useAllowAllView(paneStore ?? sharedPaneAllowAllStore(), focusedPaneId, focusedPaneName, !collapsed);
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  const bodyId = `nb-body-${windowId}`;

  useEffect(() => {
    void layoutStore.hydrate();
  }, [layoutStore]);

  useEffect(() => {
    if (collapsed) {
      void store.refresh();
      return;
    }
    void store.refresh({activity: document.visibilityState !== "hidden"});
    return store.watch();
  }, [store, collapsed]);

  const toggle = useCallback(() => layoutStore.toggle(), [layoutStore]);
  const allow = useCallback(
    (pattern: DomainPattern, source?: HostSource) => store.allow(pattern, source).then((result) => result.ok),
    [store],
  );
  const remove = useCallback((row: DomainRow) => store.remove(row).then((result) => result.ok), [store]);
  return (
    <section className="nb-board" aria-label="Network rules">
      <NetworkBoardHeader collapsed={collapsed} summary={headerSummary(snapshot)} bodyId={bodyId} onToggleCollapse={toggle} />
      {collapsed ? null : (
        <NetworkBoardBody snapshot={snapshot} bodyId={bodyId} errorId={`nb-err-${windowId}`} onAllow={allow} onRemove={remove} allowAll={allowAll} />
      )}
    </section>
  );
}

export const NetworkBoardPanel = memo(PanelInner);

export interface NetworkBoardSplitProps {
  readonly windowId: string;
  readonly active: boolean;
  readonly children: ReactNode;
  readonly store?: NetworkStore;
  readonly layoutStore?: NetworkLayoutStore;
  readonly focusedPaneId?: string | undefined;
  readonly focusedPaneName?: string | undefined;
  readonly paneStore?: PaneAllowAllStore;
}

export function NetworkBoardSplit({windowId, active, children, store, layoutStore, focusedPaneId, focusedPaneName, paneStore}: NetworkBoardSplitProps): ReactElement {
  const data = store ?? sharedNetworkStore();
  const layoutSource = layoutStore ?? sharedNetworkLayoutStore();
  const layout = useSyncExternalStore(layoutSource.subscribe, layoutSource.getSnapshot, layoutSource.getSnapshot);
  const narrow = useNarrowViewport();
  return (
    <div className="nb-split" data-collapsed={layout.collapsed ? "true" : undefined}>
      <div className="nb-slot">
        {active && !narrow ? (
          <NetworkBoardPanel
            windowId={windowId}
            collapsed={layout.collapsed}
            store={data}
            layoutStore={layoutSource}
            focusedPaneId={focusedPaneId}
            focusedPaneName={focusedPaneName}
            {...(paneStore === undefined ? {} : {paneStore})}
          />
        ) : null}
      </div>
      <div className="nb-panes">{children}</div>
    </div>
  );
}
