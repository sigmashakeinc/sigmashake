import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ChangeEvent,
  type KeyboardEvent,
  type ReactElement,
} from 'react';
import {after} from '../../lib/timers';
import {useNow} from '../useClaudeAccounts';
import {usePolledBackoff} from './usePolled';
import {
  WORKTREES_LIMIT_NOTE,
  WORKTREES_PANEL_MAX_POLL_MS,
  WORKTREES_PANEL_POLL_MS,
  WORKTREES_TIMER_TICK_MS,
  capInBounds,
  deleteTimerText,
  dirName,
  parseCapInput,
  realWorktreesApi,
  stateLabel,
  usedByText,
  type WorktreeCap,
  type WorktreeCapCheck,
  type WorktreeCleanup,
  type WorktreePlan,
  type WorktreeRemoval,
  type WorktreeRepo,
  type WorktreeRow,
  type WorktreesApi,
  type WorktreesView,
} from './worktrees';

export const WORKTREES_UNAVAILABLE = 'Worktree status is not available.';
export const REMOVE_ARCHIVE_TEXT =
  'Uncommitted, untracked or unlanded work is archived first, then the worktree is removed.';
export const REMOVE_CLEAN_TEXT = 'The worktree is clean and landed. It is removed.';
export const REMOVE_IGNORED_TEXT =
  'Ignored files (for example node_modules and build output) are deleted, not archived.';

export function removeLabel(n: number): string {
  return n === 1 ? 'Remove 1 worktree' : `Remove ${n} worktrees`;
}

export function removalText(a: WorktreeRemoval): string {
  const head = a.detail === '' ? (a.removed ? 'Removed.' : 'Not removed.') : a.detail;
  return a.archived && a.archive !== '' ? `${head} Archived to ${a.archive}.` : head;
}

interface RemoveAsk {
  repo: string;
  row: WorktreeRow;
  error: string | null;
}

interface RowActions {
  now: number;
  nextPassAt: number | null;
  busy: boolean;
  ask: RemoveAsk | null;
  onAsk: (repo: string, row: WorktreeRow) => void;
  onCancel: () => void;
  onRemove: () => void;
  registerDelete: (path: string, el: HTMLButtonElement | null) => void;
}

function firstButton(buttons: Map<string, HTMLButtonElement>): HTMLButtonElement | null {
  for (const b of buttons.values()) return b;
  return null;
}

function RemoveConfirm({
  ask,
  busy,
  onCancel,
  onRemove,
}: {
  ask: RemoveAsk;
  busy: boolean;
  onCancel: () => void;
  onRemove: () => void;
}): ReactElement {
  const id = useId();
  const cancelRef = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    cancelRef.current?.focus();
  }, [ask]);
  const onKey = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (e.key === 'Escape' && !busy) onCancel();
  };
  return (
    <div
      className="hs-remove-confirm"
      role="alertdialog"
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-body`}
      onKeyDown={onKey}
    >
      <p id={`${id}-title`} className="hs-group-title">
        Remove {dirName(ask.row.path)}?
      </p>
      <p id={`${id}-body`} className="hs-note">
        {ask.row.archiveFirst ? REMOVE_ARCHIVE_TEXT : REMOVE_CLEAN_TEXT} {REMOVE_IGNORED_TEXT}
      </p>
      {ask.error === null ? null : (
        <p className="hs-error" role="alert">
          {ask.error}
        </p>
      )}
      <button
        type="button"
        className="hs-action"
        ref={cancelRef}
        disabled={busy}
        onClick={onCancel}
      >
        Cancel
      </button>{' '}
      <button type="button" className="hs-action" disabled={busy} onClick={onRemove}>
        {busy ? 'Removing...' : 'Remove'}
      </button>
    </div>
  );
}

function RowNotes({row, actions}: {row: WorktreeRow; actions: RowActions}): ReactElement {
  return (
    <>
      {row.reason === '' ? null : <span className="hs-note">{row.reason}</span>}
      <span className="hs-note">{deleteTimerText(row, actions.now, actions.nextPassAt)}</span>
      {row.deleteAt === null || row.deleteRule === '' ? null : (
        <span className="hs-note">{row.deleteRule}</span>
      )}
      {row.sessions.length === 0 ? null : <span className="hs-note">{usedByText(row.sessions)}</span>}
    </>
  );
}

function blockOf(row: WorktreeRow): string | null {
  return row.deletable || row.deleteBlock === '' ? null : row.deleteBlock;
}

function DeleteControl({
  repo,
  row,
  actions,
}: {
  repo: string;
  row: WorktreeRow;
  actions: RowActions;
}): ReactElement {
  const reasonId = useId();
  const block = blockOf(row);
  const {registerDelete} = actions;
  const deleteRef = useCallback(
    (el: HTMLButtonElement | null): void => registerDelete(row.path, el),
    [registerDelete, row.path],
  );
  return (
    <>
      <button
        type="button"
        ref={deleteRef}
        className="hs-action"
        aria-label={`Delete ${row.path}`}
        aria-describedby={block === null ? undefined : reasonId}
        title={block ?? undefined}
        disabled={!row.deletable || actions.busy}
        onClick={() => actions.onAsk(repo, row)}
      >
        Delete
      </button>
      {block === null ? null : (
        <span id={reasonId} className="hs-note">
          {block}
        </span>
      )}
    </>
  );
}

function RowConfirm({row, actions}: {row: WorktreeRow; actions: RowActions}): ReactElement | null {
  const {ask} = actions;
  if (ask === null || ask.row.path !== row.path) return null;
  return (
    <RemoveConfirm
      ask={ask}
      busy={actions.busy}
      onCancel={actions.onCancel}
      onRemove={actions.onRemove}
    />
  );
}

function WorktreeRowItem({
  repo,
  row,
  actions,
}: {
  repo: string;
  row: WorktreeRow;
  actions: RowActions;
}): ReactElement {
  return (
    <li className="hs-wt-row">
      <span className="hs-path">{row.path}</span>
      {row.states.map(s => (
        <span key={s} className="hs-badge" data-state={s}>
          {stateLabel(s)}
        </span>
      ))}
      <RowNotes row={row} actions={actions} />
      <DeleteControl repo={repo} row={row} actions={actions} />
      <RowConfirm row={row} actions={actions} />
    </li>
  );
}

function RepoList({
  repos,
  cap,
  actions,
}: {
  repos: WorktreeRepo[];
  cap: WorktreeCap | null;
  actions: RowActions;
}): ReactElement {
  if (repos.length === 0) return <p className="hs-empty">No worktrees to show.</p>;
  return (
    <>
      {repos.map(r => (
        <section key={r.repo} className="hs-group" aria-label={`Worktrees of ${r.repo}`}>
          <h4 className="hs-group-title">
            <span className="hs-path">{r.repo}</span>{' '}
            <span className="hs-group-count">
              {r.linked}/{cap === null ? 'n/a' : cap.maxWorktrees}
            </span>
          </h4>
          {r.error === '' ? null : <p className="hs-note">Could not read this repo: {r.error}</p>}
          <ul className="hs-wt-list">
            {r.rows.map(w => (
              <WorktreeRowItem key={w.path} repo={r.repo} row={w} actions={actions} />
            ))}
          </ul>
        </section>
      ))}
    </>
  );
}

function CapEditor({
  cap,
  draft,
  busy,
  onDraft,
  onSave,
}: {
  cap: WorktreeCap;
  draft: string;
  busy: boolean;
  onDraft: (text: string) => void;
  onSave: (cap: WorktreeCap) => void;
}): ReactElement {
  const id = useId();
  const onKey = (e: KeyboardEvent<HTMLInputElement>): void => {
    if (e.key === 'Enter') onSave(cap);
  };
  return (
    <div className="hs-field">
      <label htmlFor={id}>Worktree cap</label>{' '}
      <input
        id={id}
        type="number"
        inputMode="numeric"
        step={1}
        min={cap.min}
        max={cap.max}
        value={draft}
        aria-describedby={`${id}-hint`}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onDraft(e.currentTarget.value)}
        onKeyDown={onKey}
      />{' '}
      <button type="button" className="hs-action" disabled={busy} onClick={() => onSave(cap)}>
        Save
      </button>
      <p id={`${id}-hint`} className="hs-note">
        From {cap.min} to {cap.max}. The default is {cap.defaultValue}.
      </p>
    </div>
  );
}

function PathReasonList({
  items,
  empty,
}: {
  items: ReadonlyArray<{path: string; reason: string}>;
  empty: string;
}): ReactElement {
  if (items.length === 0) return <p className="hs-note">{empty}</p>;
  return (
    <ul className="hs-wt-list">
      {items.map(i => (
        <li key={i.path} className="hs-wt-row">
          <span className="hs-path">{i.path}</span>
          <span className="hs-note">{i.reason}</span>
        </li>
      ))}
    </ul>
  );
}

function PlanSection({plan}: {plan: WorktreePlan}): ReactElement {
  const n = plan.items.length;
  return (
    <section className="hs-plan" aria-label="Cleanup plan">
      <h4 className="hs-group-title">
        Will remove <span className="hs-group-count">({n})</span>
      </h4>
      <PathReasonList items={plan.items} empty="Nothing to remove." />
      <h4 className="hs-group-title">
        Will keep <span className="hs-group-count">({plan.kept.length})</span>
      </h4>
      <PathReasonList items={plan.kept} empty="Nothing is kept." />
      {plan.errors.map(e => (
        <p key={e} className="hs-note">
          {e}
        </p>
      ))}
    </section>
  );
}

function PlanActions({
  plan,
  expired,
  busy,
  onConfirm,
}: {
  plan: WorktreePlan;
  expired: boolean;
  busy: boolean;
  onConfirm: () => void;
}): ReactElement {
  const n = plan.items.length;
  return (
    <div className="hs-plan-actions" role="group" aria-label="Cleanup plan actions">
      <button
        type="button"
        className="hs-action"
        disabled={n === 0 || busy || expired}
        onClick={onConfirm}
      >
        {removeLabel(n)}
      </button>
      {expired ? <p className="hs-note">This plan has ended. Plan the cleanup again.</p> : null}
    </div>
  );
}

function ResultSection({result}: {result: WorktreeCleanup}): ReactElement {
  const n = result.removed.length;
  return (
    <>
      <p>
        Removed {n} {n === 1 ? 'worktree' : 'worktrees'}. Kept {result.kept.length}.
      </p>
      {n === 0 ? null : (
        <PathReasonList items={result.removed} empty="" />
      )}
      {result.kept.length === 0 ? null : (
        <PathReasonList items={result.kept} empty="" />
      )}
      {result.errors.map(e => (
        <p key={e} className="hs-note">
          {e}
        </p>
      ))}
    </>
  );
}

const readFailed = (v: WorktreesView | null): boolean => v === null;

interface FreshView {
  base: WorktreesView | null | undefined;
  view: WorktreesView;
}

interface PanelActionContext {
  api: WorktreesApi;
  now: () => number;
  busy: boolean;
  draft: string | null;
  plan: WorktreePlan | null;
  ask: RemoveAsk | null;
  setBusy: (busy: boolean) => void;
  setError: (error: string | null) => void;
  setDraft: (draft: string | null) => void;
  setPlan: (plan: WorktreePlan | null) => void;
  setResult: (result: WorktreeCleanup | null) => void;
  setAsk: (ask: RemoveAsk | null) => void;
  setRemoved: (text: string | null) => void;
  setFocusPath: (path: string | null) => void;
  readAgain: () => Promise<void>;
}

async function runSave(ctx: PanelActionContext, n: number): Promise<void> {
  const put = await ctx.api.setCap(n);
  if (put.ok) {
    ctx.setDraft(null);
    await ctx.readAgain();
  } else {
    ctx.setError(put.message);
  }
  ctx.setBusy(false);
}

function saveCap(ctx: PanelActionContext, cap: WorktreeCap): void {
  const n = parseCapInput(ctx.draft ?? String(cap.maxWorktrees));
  if (!capInBounds(n, cap)) {
    ctx.setError(`Enter a whole number from ${cap.min} to ${cap.max}.`);
    return;
  }
  ctx.setBusy(true);
  ctx.setError(null);
  void runSave(ctx, n);
}

async function runPlan(ctx: PanelActionContext): Promise<void> {
  const made = await ctx.api.plan();
  if (made.ok) ctx.setPlan(made.value);
  else ctx.setError(made.message);
  ctx.setBusy(false);
}

function planCleanup(ctx: PanelActionContext): void {
  ctx.setBusy(true);
  ctx.setError(null);
  ctx.setResult(null);
  ctx.setPlan(null);
  void runPlan(ctx);
}

async function runConfirm(ctx: PanelActionContext, plan: WorktreePlan): Promise<void> {
  const done = await ctx.api.cleanup(plan.planId);
  if (done.ok) {
    ctx.setResult(done.value);
    ctx.setPlan(null);
    await ctx.readAgain();
  } else {
    ctx.setError(done.message);
    if (done.code === 'plan_unknown') ctx.setPlan(null);
  }
  ctx.setBusy(false);
}

function confirmCleanup(ctx: PanelActionContext): void {
  const {plan} = ctx;
  if (ctx.busy || plan === null || plan.items.length === 0 || ctx.now() >= plan.expiresAtMs) return;
  ctx.setBusy(true);
  ctx.setError(null);
  void runConfirm(ctx, plan);
}

function askRemove(ctx: PanelActionContext, repo: string, row: WorktreeRow): void {
  if (ctx.busy || !row.deletable) return;
  ctx.setRemoved(null);
  ctx.setAsk({repo, row, error: null});
}

function cancelRemove(ctx: PanelActionContext): void {
  if (ctx.busy || ctx.ask === null) return;
  ctx.setFocusPath(ctx.ask.row.path);
  ctx.setAsk(null);
}

async function runRemove(ctx: PanelActionContext, ask: RemoveAsk): Promise<void> {
  const done = await ctx.api.remove(ask.repo, ask.row.path, ask.row.head);
  if (done.ok) {
    ctx.setAsk(null);
    ctx.setRemoved(removalText(done.value));
    await ctx.readAgain();
    ctx.setBusy(false);
    ctx.setFocusPath(ask.row.path);
    return;
  }
  ctx.setAsk({...ask, error: done.message});
  ctx.setBusy(false);
  await ctx.readAgain();
}

function confirmRemove(ctx: PanelActionContext): void {
  const {ask} = ctx;
  if (ctx.busy || ask === null || !ask.row.deletable) return;
  ctx.setBusy(true);
  ctx.setAsk({...ask, error: null});
  void runRemove(ctx, ask);
}

function usePlanExpiryTick(plan: WorktreePlan | null, now: () => number): void {
  const [, setTick] = useState(0);
  useEffect(() => {
    if (plan === null) return;
    const wait = Math.max(0, plan.expiresAtMs - now());
    return after(wait + 1, () => setTick(t => t + 1));
  }, [plan, now]);
}

interface PanelState {
  view: WorktreesView | null | undefined;
  busy: boolean;
  error: string | null;
  draft: string | null;
  plan: WorktreePlan | null;
  result: WorktreeCleanup | null;
  expired: boolean;
  ask: RemoveAsk | null;
  removed: string | null;
  setDraft: (draft: string | null) => void;
  onSave: (cap: WorktreeCap) => void;
  onPlan: () => void;
  onConfirm: () => void;
  onAsk: (repo: string, row: WorktreeRow) => void;
  onCancel: () => void;
  onRemove: () => void;
  registerDelete: (path: string, el: HTMLButtonElement | null) => void;
}

function useWorktreesPanel(api: WorktreesApi, pollMs: number, now: () => number): PanelState {
  const polled = usePolledBackoff(
    api.fetch,
    pollMs,
    Math.max(pollMs, WORKTREES_PANEL_MAX_POLL_MS),
    readFailed,
  );
  const [fresh, setFresh] = useState<FreshView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [draft, setDraft] = useState<string | null>(null);
  const [plan, setPlan] = useState<WorktreePlan | null>(null);
  const [result, setResult] = useState<WorktreeCleanup | null>(null);
  const [ask, setAsk] = useState<RemoveAsk | null>(null);
  const [removed, setRemoved] = useState<string | null>(null);
  const deleteButtons = useRef(new Map<string, HTMLButtonElement>());
  const [focusPath, setFocusPath] = useState<string | null>(null);
  const registerDelete = useCallback((path: string, el: HTMLButtonElement | null): void => {
    if (el === null) deleteButtons.current.delete(path);
    else deleteButtons.current.set(path, el);
  }, []);
  useEffect(() => {
    if (focusPath === null) return;
    const target = deleteButtons.current.get(focusPath) ?? firstButton(deleteButtons.current);
    target?.focus();
    setFocusPath(null);
  }, [focusPath]);
  const view = fresh !== null && fresh.base === polled ? fresh.view : polled;
  const expired = plan !== null && now() >= plan.expiresAtMs;
  usePlanExpiryTick(plan, now);

  const readAgain = async (): Promise<void> => {
    const next = await api.fetch();
    if (next !== null) setFresh({base: polled, view: next});
  };
  const ctx: PanelActionContext = {
    api, now, busy, draft, plan, ask,
    setBusy, setError, setDraft, setPlan, setResult, setAsk, setRemoved, setFocusPath, readAgain,
  };
  return {
    view, busy, error, draft, plan, result, expired, ask, removed, setDraft,
    onSave: cap => saveCap(ctx, cap),
    onPlan: () => planCleanup(ctx),
    onConfirm: () => confirmCleanup(ctx),
    onAsk: (repo, row) => askRemove(ctx, repo, row),
    onCancel: () => cancelRemove(ctx),
    onRemove: () => confirmRemove(ctx),
    registerDelete,
  };
}

function CapCheckNotes({check}: {check: WorktreeCapCheck}): ReactElement | null {
  const message = check.message ?? '';
  if (message === '') return null;
  const fix = check.fix ?? '';
  return (
    <>
      <p className="hs-note">{message}</p>
      {fix === '' ? null : <p className="hs-note">{`Run: ${fix}`}</p>}
    </>
  );
}

function ViewNotes({view}: {view: WorktreesView}): ReactElement {
  const check = view.cap === null ? view.capCheck : undefined;
  return (
    <>
      {view.note === '' ? null : <p className="hs-note">{view.note}</p>}
      {view.capError === '' ? null : <p className="hs-note">The cap is not available: {view.capError}</p>}
      {check === undefined ? null : <CapCheckNotes check={check} />}
    </>
  );
}

function CleanupBlock({
  view,
  busy,
  plan,
  onPlan,
}: {
  view: WorktreesView;
  busy: boolean;
  plan: WorktreePlan | null;
  onPlan: () => void;
}): ReactElement {
  return (
    <div className="hs-cleanup">
      <button
        type="button"
        className="hs-action"
        disabled={busy || view.repos.length === 0}
        onClick={onPlan}
      >
        Plan cleanup
      </button>
      <p className="hs-note">{WORKTREES_LIMIT_NOTE}</p>
      {plan === null ? null : <PlanSection plan={plan} />}
    </div>
  );
}

function PanelBody({
  view,
  st,
  now,
}: {
  view: WorktreesView;
  st: PanelState;
  now: () => number;
}): ReactElement {
  const {busy, error, draft, plan, result, ask, removed} = st;
  useNow(WORKTREES_TIMER_TICK_MS);
  const actions: RowActions = {
    now: now(),
    nextPassAt: view.nextPassAt,
    busy,
    ask,
    onAsk: st.onAsk,
    onCancel: st.onCancel,
    onRemove: st.onRemove,
    registerDelete: st.registerDelete,
  };
  return (
    <section className="hs-worktrees" aria-label="Worktrees">
      <ViewNotes view={view} />
      <RepoList repos={view.repos} cap={view.cap} actions={actions} />
      {view.cap === null ? null : (
        <CapEditor
          cap={view.cap}
          draft={draft ?? String(view.cap.maxWorktrees)}
          busy={busy}
          onDraft={st.setDraft}
          onSave={st.onSave}
        />
      )}
      <CleanupBlock view={view} busy={busy} plan={plan} onPlan={st.onPlan} />
      {error === null ? null : (
        <p className="hs-error" role="alert">
          {error}
        </p>
      )}
      <div role="status" aria-live="polite">
        {removed === null ? null : <p>{removed}</p>}
        {result === null ? null : <ResultSection result={result} />}
      </div>
      {plan === null ? null : (
        <PlanActions plan={plan} expired={st.expired} busy={busy} onConfirm={st.onConfirm} />
      )}
    </section>
  );
}

export function WorktreesPanel({
  api = realWorktreesApi,
  pollMs = WORKTREES_PANEL_POLL_MS,
  now = Date.now,
}: {
  api?: WorktreesApi;
  pollMs?: number;
  now?: () => number;
}): ReactElement {
  const st = useWorktreesPanel(api, pollMs, now);
  const {view} = st;
  if (view === undefined) return <p className="hs-note">Worktrees: loading</p>;
  if (view === null) return <p className="hs-note">{WORKTREES_UNAVAILABLE}</p>;
  return <PanelBody view={view} st={st} now={now} />;
}
