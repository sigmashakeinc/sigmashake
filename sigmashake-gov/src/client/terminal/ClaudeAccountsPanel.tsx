import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import type { ApiResult } from "./apiResult";
import {
  claudeErrorMessage,
  createClaudeAccount,
  deleteClaudeAccount,
  loginClaudeAccount,
  patchClaudeAccount,
  putClaudeSettings,
  type ClaudeAccount,
  type ClaudeAccountSettings,
  type ClaudeLoginLaunch,
  type ClaudeSettingsPatch,
  type ClaudeUsageAccount,
} from "./claudeAccountsClient";
import { ClaudeWatchdogRepairField } from "./ClaudeWatchdogRepairField";
import { ClaudeSpreadField } from "./ClaudeSpreadField";
import { ClaudeAgentBudgetNote, ClaudeSessionCapField } from "./ClaudeSessionCapField";
import {
  NO_WEEKLY_LIMIT_TEXT,
  effectiveStatus,
  formatPercentLeft,
  formatResetTime,
  maskAccountLabel,
  maskEmail,
  mergeLiveUsage,
  percentLeft,
  planMove,
  sortAccounts,
  statusChipText,
  suggestAccountId,
  validateAccountId,
  validateAccountLabel,
  validateContinuePrompt,
  weeklyName,
  weeklyReadings,
} from "./claudeAccountsModel";
import {
  caCard,
  caChipClass,
  caDangerBtn,
  caError,
  caFieldLabel,
  caHint,
  caInput,
  caPrimaryBtn,
  caSmallBtn,
  leftFillColor,
} from "./claudeAccountsStyles";
import { useClaudeAccountList, useClaudeUsage, useNow } from "./useClaudeAccounts";

const CLOCK_TICK_MS = 30_000;

type Notice = { tone: "error" | "info"; text: string };

type Outcome<T> = { ok: true; data: T } | { ok: false; message: string };

async function perform<T>(call: () => Promise<ApiResult<T>>): Promise<Outcome<T>> {
  const result = await call();
  if (result.kind === "success") return { ok: true, data: result.data };
  return { ok: false, message: claudeErrorMessage(result) };
}

export function LeftBar({
  name,
  pctUsed,
  resetsAt,
  now,
}: {
  name: string;
  pctUsed: number | null;
  resetsAt: number | null;
  now: number;
}) {
  const left = percentLeft(pctUsed);
  return (
    <div className="term-ca-meter">
      <div className="term-ca-meter-head">
        <span>{name}</span>
        <span>{formatPercentLeft(pctUsed)}</span>
      </div>
      {left !== null && (
        <div
          role="meter"
          aria-label={`${name} usage left`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={left}
          aria-valuetext={`${left}% left`}
          className="term-ca-meter-track"
        >
          <div
            className="term-ca-meter-fill"
            style={{ width: `${left}%`, background: leftFillColor(left) }}
          />
        </div>
      )}
      {resetsAt !== null && (
        <div className={caHint}>Resets {formatResetTime(resetsAt, { now })}</div>
      )}
    </div>
  );
}

function WeeklyBars({ usage, now }: { usage: ClaudeUsageAccount; now: number }) {
  const readings = weeklyReadings(usage);
  if (readings.length === 0) return <div className={caHint}>{NO_WEEKLY_LIMIT_TEXT}</div>;
  return (
    <div className="term-ca-weekly">
      {readings.map((w, index) => (
        <LeftBar
          key={`${w.label}:${index}`}
          name={weeklyName(w.label)}
          pctUsed={w.pct}
          resetsAt={w.resetsAt}
          now={now}
        />
      ))}
    </div>
  );
}

export interface AccountCardProps {
  account: ClaudeAccount;
  usage: ClaudeUsageAccount | undefined;
  sameLoginAs?: string;
  now: number;
  isDefault: boolean;
  emailRevealed: boolean;
  canMoveUp: boolean;
  canMoveDown: boolean;
  busy: boolean;
  renaming: boolean;
  confirmingRemove: boolean;
  onToggleReveal: () => void;
  onSignIn: () => void;
  onStartRename: () => void;
  onCommitRename: (label: string) => void;
  onCancelRename: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  onToggleLastResort: (lastResort: boolean) => void;
  onMove: (direction: -1 | 1) => void;
  onAskRemove: () => void;
  onConfirmRemove: () => void;
  onCancelRemove: () => void;
}

function resolveCardAccount(
  listed: ClaudeAccount,
  usage: ClaudeUsageAccount | undefined,
): { account: ClaudeAccount; plan: string | undefined; email: string | undefined } {
  const account = (usage === undefined ? undefined : mergeLiveUsage([listed], [usage])[0]) ?? listed;
  return {
    account,
    plan: account.plan ?? (usage?.plan ? usage.plan : undefined),
    email: account.email ?? (usage?.email ? usage.email : undefined),
  };
}

interface RenameDraft {
  renameId: string;
  draft: string;
  setDraft: (value: string) => void;
  renameError: string | null;
  commitRename: () => void;
}

function useRenameDraft(
  renaming: boolean,
  label: string,
  onCommitRename: (label: string) => void,
): RenameDraft {
  const renameId = useId();
  const [draft, setDraft] = useState(label);
  const [renameError, setRenameError] = useState<string | null>(null);

  useEffect(() => {
    if (renaming) {
      setDraft(label);
      setRenameError(null);
    }
  }, [renaming, label]);

  const commitRename = () => {
    const err = validateAccountLabel(draft);
    if (err !== null) {
      setRenameError(err);
      return;
    }
    onCommitRename(draft.trim());
  };
  return { renameId, draft, setDraft, renameError, commitRename };
}

function renameFormNode(rename: RenameDraft, props: AccountCardProps): ReactElement {
  const { renameId, draft, renameError } = rename;
  return (
    <form
      className="term-ca-row term-ca-row--tight term-ca-row--fill"
      onSubmit={(e) => {
        e.preventDefault();
        rename.commitRename();
      }}
    >
      <label htmlFor={renameId} className={`${caFieldLabel} term-ca-label--inline`}>
        New label
      </label>
      <input
        id={renameId}
        autoFocus
        value={draft}
        aria-invalid={renameError !== null}
        aria-describedby={renameError !== null ? `${renameId}-err` : undefined}
        onChange={(e) => rename.setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            props.onCancelRename();
          }
        }}
        className={`${caInput} term-ca-input--short`}
      />
      <button type="submit" className={caPrimaryBtn} disabled={props.busy}>
        Save
      </button>
      <button type="button" className={caSmallBtn} onClick={props.onCancelRename}>
        Cancel
      </button>
      {renameError !== null && (
        <div id={`${renameId}-err`} role="alert" className={`${caError} term-ca-error--wide`}>
          {renameError}
        </div>
      )}
    </form>
  );
}

function emailNode(email: string | undefined, props: AccountCardProps): ReactElement {
  if (email === undefined) return <span className={caHint}>No email — not signed in</span>;
  return (
    <>
      <span>{props.emailRevealed ? email : maskEmail(email)}</span>
      <button type="button" className={caSmallBtn} onClick={props.onToggleReveal}>
        {props.emailRevealed ? "Hide email" : "Click to reveal email"}
      </button>
    </>
  );
}

function sessionsHint(usage: ClaudeUsageAccount | undefined): ReactNode {
  return (
    usage?.liveSessions !== undefined && (
      <span className={caHint}>
        Sessions: {usage.liveSessions}
        {usage.sessionCap !== undefined && usage.sessionCap > 0 ? `/${usage.sessionCap}` : ""}
      </span>
    )
  );
}

function agentsHint(usage: ClaudeUsageAccount | undefined): ReactNode {
  return (
    usage?.agentBudget !== undefined &&
    usage.agentBudget > 0 && <span className={caHint}>Agents: {usage.agentBudget}</span>
  );
}

function detailsRow(
  props: AccountCardProps,
  usage: ClaudeUsageAccount | undefined,
  email: string | undefined,
  plan: string | undefined,
): ReactElement {
  return (
    <div className="term-ca-row term-ca-ink">
      {emailNode(email, props)}
      {plan !== undefined && <span className={caHint}>Plan: {plan}</span>}
      {props.sameLoginAs !== undefined && (
        <span className={caHint}>Same login as {props.sameLoginAs}</span>
      )}
      {sessionsHint(usage)}
      {agentsHint(usage)}
    </div>
  );
}

function usageNode(
  usage: ClaudeUsageAccount | undefined,
  account: ClaudeAccount,
  now: number,
): ReactElement {
  if (usage !== undefined && usage.usageKnown) {
    return (
      <div className="term-ca-grid">
        <LeftBar
          name="Session"
          pctUsed={usage.sessionPct}
          resetsAt={usage.sessionResetsAt}
          now={now}
        />
        <WeeklyBars usage={usage} now={now} />
      </div>
    );
  }
  return (
    <div className={caHint}>
      {account.signedIn ? "Usage unknown" : "Sign in to see usage"}
    </div>
  );
}

function removeConfirmNode(props: AccountCardProps, shownLabel: string): ReactElement {
  return (
    <div
      role="group"
      aria-label={`Confirm removing ${shownLabel}`}
      className="term-ca-row"
    >
      <span className="term-ca-ink">
        Remove {shownLabel}? Its sign-in and conversations stay on disk.
      </span>
      <button
        type="button"
        className={caDangerBtn}
        disabled={props.busy}
        onClick={props.onConfirmRemove}
        aria-label={`Confirm remove — ${shownLabel}`}
      >
        Remove
      </button>
      <button type="button" className={caSmallBtn} onClick={props.onCancelRemove}>
        Cancel
      </button>
    </div>
  );
}

function accountSwitches(
  props: AccountCardProps,
  account: ClaudeAccount,
  shownLabel: string,
): ReactElement {
  const { busy } = props;
  return (
    <>
      <label className="term-ca-pick">
        <input
          type="checkbox"
          className="ss-switch"
          checked={account.enabled}
          disabled={busy}
          aria-label={`Enabled — ${shownLabel}`}
          onChange={(e) => props.onToggleEnabled(e.target.checked)}
        />
        Enabled
      </label>
      <label
        className="term-ca-pick"
        title="This host uses the account only when no other account can take the work."
      >
        <input
          type="checkbox"
          className="ss-switch"
          checked={account.lastResort === true}
          disabled={busy}
          aria-label={`Use last — ${shownLabel}`}
          onChange={(e) => props.onToggleLastResort(e.target.checked)}
        />
        Use last
      </label>
      {account.lastResort === true && (
        <span className={caHint}>This host uses this account only when no other account can.</span>
      )}
    </>
  );
}

function renameButton(props: AccountCardProps, shownLabel: string): ReactNode {
  if (props.isDefault) return false;
  return (
    <button
      type="button"
      className={caSmallBtn}
      disabled={props.busy || props.renaming}
      onClick={props.onStartRename}
      aria-label={`Rename — ${shownLabel}`}
    >
      Rename
    </button>
  );
}

function removeButton(props: AccountCardProps, shownLabel: string): ReactNode {
  if (props.isDefault) return false;
  return (
    <button
      type="button"
      className={caDangerBtn}
      disabled={props.busy}
      onClick={props.onAskRemove}
      aria-label={`Remove — ${shownLabel}`}
    >
      Remove
    </button>
  );
}

function actionsRow(
  props: AccountCardProps,
  account: ClaudeAccount,
  shownLabel: string,
): ReactElement {
  const { busy } = props;
  return (
    <div className="term-ca-row term-ca-row--tight">
      <button
        type="button"
        className={caSmallBtn}
        disabled={busy}
        onClick={props.onSignIn}
        aria-label={`Sign in — ${shownLabel}`}
      >
        Sign in
      </button>
      {renameButton(props, shownLabel)}
      {accountSwitches(props, account, shownLabel)}
      <button
        type="button"
        className={caSmallBtn}
        disabled={busy || !props.canMoveUp}
        onClick={() => props.onMove(-1)}
        aria-label={`Move up — ${shownLabel}`}
      >
        Move up
      </button>
      <button
        type="button"
        className={caSmallBtn}
        disabled={busy || !props.canMoveDown}
        onClick={() => props.onMove(1)}
        aria-label={`Move down — ${shownLabel}`}
      >
        Move down
      </button>
      {removeButton(props, shownLabel)}
    </div>
  );
}

export function AccountCard(props: AccountCardProps) {
  const { account, plan, email } = resolveCardAccount(props.account, props.usage);
  const label = account.label;
  const shownLabel = maskAccountLabel(label);
  const status = effectiveStatus(account, props.now);
  const rename = useRenameDraft(props.renaming, label, props.onCommitRename);

  return (
    <li className={caCard}>
      <div className="term-ca-row">
        {props.renaming ? (
          renameFormNode(rename, props)
        ) : (
          <strong className="term-ca-name">{shownLabel}</strong>
        )}
        <span className={caChipClass(status)}>{statusChipText(account, { now: props.now })}</span>
      </div>

      {detailsRow(props, props.usage, email, plan)}
      {usageNode(props.usage, account, props.now)}
      {props.confirmingRemove ? removeConfirmNode(props, shownLabel) : actionsRow(props, account, shownLabel)}
    </li>
  );
}

function labelFieldNode(
  uid: string,
  label: string,
  labelError: string | null,
  onChange: (value: string) => void,
): ReactElement {
  return (
    <div>
      <label htmlFor={`${uid}-label`} className={caFieldLabel}>
        Label
      </label>
      <input
        id={`${uid}-label`}
        autoFocus
        value={label}
        placeholder="e.g. Work"
        aria-invalid={labelError !== null}
        aria-describedby={labelError !== null ? `${uid}-label-err` : undefined}
        onChange={(e) => onChange(e.target.value)}
        className={caInput}
      />
      {labelError !== null && (
        <div id={`${uid}-label-err`} role="alert" className={caError}>
          {labelError}
        </div>
      )}
    </div>
  );
}

function idFieldNode(
  uid: string,
  id: string,
  idError: string | null,
  onChange: (value: string) => void,
): ReactElement {
  return (
    <div>
      <label htmlFor={`${uid}-id`} className={caFieldLabel}>
        ID
      </label>
      <input
        id={`${uid}-id`}
        value={id}
        placeholder="e.g. work"
        spellCheck={false}
        autoCapitalize="none"
        aria-invalid={idError !== null}
        aria-describedby={`${uid}-id-hint${idError !== null ? ` ${uid}-id-err` : ""}`}
        onChange={(e) => onChange(e.target.value)}
        className={caInput}
      />
      <div id={`${uid}-id-hint`} className={caHint}>
        Lowercase letters, digits and dashes (max 32). Names the account's config folder.
      </div>
      {idError !== null && (
        <div id={`${uid}-id-err`} role="alert" className={caError}>
          {idError}
        </div>
      )}
    </div>
  );
}

export function AddAccountDialog({
  busy,
  serverError,
  onSubmit,
  onCancel,
}: {
  busy: boolean;
  serverError: string | null;
  onSubmit: (id: string, label: string) => void;
  onCancel: () => void;
}) {
  const uid = useId();
  const [label, setLabel] = useState("");
  const [id, setId] = useState("");
  const [idTouched, setIdTouched] = useState(false);
  const [submitted, setSubmitted] = useState(false);

  const labelError =
    submitted || label.length > 0 ? validateAccountLabel(label) : null;
  const idError = submitted || id.length > 0 ? validateAccountId(id) : null;

  return (
    <form
      role="dialog"
      aria-modal="false"
      aria-labelledby={`${uid}-title`}
      className={`${caCard} term-ca-card--form`}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          onCancel();
        }
      }}
      onSubmit={(e) => {
        e.preventDefault();
        setSubmitted(true);
        if (validateAccountLabel(label) !== null || validateAccountId(id) !== null) return;
        onSubmit(id, label.trim());
      }}
    >
      <strong id={`${uid}-title`} className="ss-card-title">
        Add Claude account
      </strong>
      {labelFieldNode(uid, label, labelError, (value) => {
        setLabel(value);
        if (!idTouched) setId(suggestAccountId(value));
      })}
      {idFieldNode(uid, id, idError, (value) => {
        setIdTouched(true);
        setId(value);
      })}
      {serverError !== null && (
        <div role="alert" className={caError}>
          {serverError}
        </div>
      )}
      <div className="term-ca-row">
        <button type="submit" className={caPrimaryBtn} disabled={busy}>
          {busy ? "Adding…" : "Add"}
        </button>
        <button type="button" className={caSmallBtn} onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

export interface ClaudeAccountsPanelProps {
  onOpenLoginSession: (login: ClaudeLoginLaunch) => void;
}

function indexUsage(rows: readonly ClaudeUsageAccount[] | null): Map<string, ClaudeUsageAccount> {
  const map = new Map<string, ClaudeUsageAccount>();
  for (const u of rows ?? []) map.set(u.id, u);
  return map;
}

function sameLoginLabels(
  accounts: readonly ClaudeAccount[],
  usageById: ReadonlyMap<string, ClaudeUsageAccount>,
): Map<string, string> {
  const first = new Map<string, ClaudeAccount>();
  const later = new Map<string, string>();
  for (const account of accounts) {
    const mail = (account.email ?? usageById.get(account.id)?.email ?? "").trim().toLowerCase();
    if (mail.length === 0) continue;
    const earlier = first.get(mail);
    if (earlier === undefined) first.set(mail, account);
    else later.set(account.id, maskAccountLabel(earlier.label));
  }
  return later;
}

interface AccountOpsContext {
  accounts: readonly ClaudeAccount[];
  refreshList: () => void;
  fail: (message: string) => void;
  setBusyKey: (key: string | null) => void;
  setNotice: (notice: Notice | null) => void;
  setRenamingId: (id: string | null) => void;
  setRemovingId: (id: string | null) => void;
  setAddError: (message: string | null) => void;
  setAdding: (adding: boolean) => void;
  setPromptDirty: (dirty: boolean) => void;
  onOpenLoginSession: (login: ClaudeLoginLaunch) => void;
}

async function patchBusy(
  ctx: AccountOpsContext,
  account: ClaudeAccount,
  patch: Parameters<typeof patchClaudeAccount>[1],
): Promise<Outcome<ClaudeAccount>> {
  ctx.setBusyKey(account.id);
  ctx.setNotice(null);
  const out = await perform(() => patchClaudeAccount(account.id, patch));
  ctx.setBusyKey(null);
  return out;
}

async function toggleEnabledOp(
  ctx: AccountOpsContext,
  account: ClaudeAccount,
  enabled: boolean,
): Promise<void> {
  const out = await patchBusy(ctx, account, { enabled });
  if (!out.ok) ctx.fail(out.message);
  ctx.refreshList();
}

async function toggleLastResortOp(
  ctx: AccountOpsContext,
  account: ClaudeAccount,
  lastResort: boolean,
): Promise<void> {
  const out = await patchBusy(ctx, account, { lastResort });
  if (!out.ok) ctx.fail(out.message);
  ctx.refreshList();
}

async function renameOp(ctx: AccountOpsContext, account: ClaudeAccount, label: string): Promise<void> {
  const out = await patchBusy(ctx, account, { label });
  if (out.ok) ctx.setRenamingId(null);
  else ctx.fail(out.message);
  ctx.refreshList();
}

async function moveOp(
  ctx: AccountOpsContext,
  account: ClaudeAccount,
  direction: -1 | 1,
): Promise<void> {
  const plan = planMove(ctx.accounts, account.id, direction);
  if (plan === null) return;
  ctx.setBusyKey(account.id);
  ctx.setNotice(null);
  for (const step of plan) {
    const out = await perform(() => patchClaudeAccount(step.id, { order: step.order }));
    if (!out.ok) {
      ctx.fail(out.message);
      break;
    }
  }
  ctx.setBusyKey(null);
  ctx.refreshList();
}

async function removeOp(ctx: AccountOpsContext, account: ClaudeAccount): Promise<void> {
  ctx.setBusyKey(account.id);
  ctx.setNotice(null);
  const out = await perform(() => deleteClaudeAccount(account.id));
  ctx.setBusyKey(null);
  ctx.setRemovingId(null);
  if (!out.ok) ctx.fail(out.message);
  else ctx.setNotice({ tone: "info", text: `Removed ${maskAccountLabel(account.label)}.` });
  ctx.refreshList();
}

async function signInOp(ctx: AccountOpsContext, account: ClaudeAccount): Promise<void> {
  ctx.setBusyKey(account.id);
  ctx.setNotice(null);
  const out = await perform(() => loginClaudeAccount(account.id));
  ctx.setBusyKey(null);
  if (!out.ok) {
    ctx.fail(out.message);
    return;
  }
  ctx.setNotice({
    tone: "info",
    text: `Opened a terminal window to sign in to ${maskAccountLabel(account.label)}. Finish signing in there, then return here — this list refreshes automatically.`,
  });
  ctx.onOpenLoginSession(out.data);
}

async function addOp(ctx: AccountOpsContext, id: string, label: string): Promise<void> {
  ctx.setBusyKey("add");
  ctx.setAddError(null);
  const out = await perform(() => createClaudeAccount({ id, label }));
  ctx.setBusyKey(null);
  if (!out.ok) {
    ctx.setAddError(out.message);
    return;
  }
  ctx.setAdding(false);
  ctx.setNotice({ tone: "info", text: `Added ${maskAccountLabel(out.data.label)}. Use Sign in to log it in.` });
  ctx.refreshList();
}

async function commitSettingsOp(ctx: AccountOpsContext, patch: ClaudeSettingsPatch): Promise<void> {
  ctx.setBusyKey("settings");
  ctx.setNotice(null);
  const out = await perform(() => putClaudeSettings(patch));
  ctx.setBusyKey(null);
  if (out.ok) ctx.setPromptDirty(false);
  else ctx.fail(out.message);
  ctx.refreshList();
}

interface PromptContext {
  settings: ClaudeAccountSettings | null;
  prompt: string;
  setPrompt: (value: string) => void;
  setPromptDirty: (dirty: boolean) => void;
  setPromptError: (message: string | null) => void;
  commitSettings: (patch: ClaudeSettingsPatch) => Promise<void>;
}

function commitPromptOp(p: PromptContext): void {
  const { settings, prompt } = p;
  if (settings === null) return;
  const err = validateContinuePrompt(prompt);
  if (err !== null) {
    p.setPromptError(err);
    return;
  }
  p.setPromptError(null);
  const next = prompt.trim();
  if (next === settings.continuePrompt) {
    p.setPromptDirty(false);
    p.setPrompt(next);
    return;
  }
  void p.commitSettings({ continuePrompt: next });
}

interface PanelView {
  list: ReturnType<typeof useClaudeAccountList>;
  usage: ReturnType<typeof useClaudeUsage>;
  now: number;
  accounts: readonly ClaudeAccount[];
  usageById: ReadonlyMap<string, ClaudeUsageAccount>;
  sameLoginAs: ReadonlyMap<string, string>;
  sessionCapNow: number | undefined;
  settings: ClaudeAccountSettings | null;
  notice: Notice | null;
  busyKey: string | null;
  revealed: ReadonlySet<string>;
  renamingId: string | null;
  removingId: string | null;
  adding: boolean;
  addError: string | null;
  prompt: string;
  promptDirty: boolean;
  promptError: string | null;
}

interface PanelHandlers {
  ops: AccountOpsContext;
  commitSettings: (patch: ClaudeSettingsPatch) => Promise<void>;
  commitPrompt: () => void;
  setPrompt: (value: string) => void;
  setPromptDirty: (dirty: boolean) => void;
  setPromptError: (message: string | null) => void;
  setRevealed: (update: (prev: ReadonlySet<string>) => ReadonlySet<string>) => void;
}

function toggleRevealed(prev: ReadonlySet<string>, id: string): ReadonlySet<string> {
  const next = new Set(prev);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

function panelHead(
  v: PanelView,
  headingId: string,
  addButtonRef: RefObject<HTMLButtonElement | null>,
  refreshAll: () => void,
  ops: AccountOpsContext,
): ReactElement {
  return (
    <div className="term-ca-head">
      <h3 id={headingId} className="term-ca-title">
        Claude accounts
      </h3>
      <button
        type="button"
        className={caSmallBtn}
        onClick={refreshAll}
        disabled={v.list.loading}
        aria-label="Refresh Claude accounts"
      >
        Refresh
      </button>
      <button
        ref={addButtonRef}
        type="button"
        className={caSmallBtn}
        disabled={v.adding}
        onClick={() => {
          ops.setAddError(null);
          ops.setAdding(true);
        }}
      >
        Add account
      </button>
    </div>
  );
}

function noticeNode(notice: Notice | null): ReactNode {
  return (
    notice !== null && (
      <div
        role={notice.tone === "error" ? "alert" : "status"}
        className={notice.tone === "error" ? caError : `${caHint} term-ca-hint--ink`}
      >
        {notice.text}
      </div>
    )
  );
}

function listStatusNodes(v: PanelView): ReactElement {
  const { list } = v;
  return (
    <>
      {list.data === null && list.error === null && (
        <div role="status" className={caHint}>
          Loading Claude accounts…
        </div>
      )}
      {list.error !== null && (
        <div role="alert" className={caError}>
          {list.error}{" "}
          <button type="button" className={caSmallBtn} onClick={list.refresh}>
            Retry
          </button>
        </div>
      )}
    </>
  );
}

function accountCardNode(
  v: PanelView,
  h: PanelHandlers,
  account: ClaudeAccount,
  index: number,
): ReactElement {
  const { ops } = h;
  return (
    <AccountCard
      key={account.id}
      account={account}
      usage={v.usageById.get(account.id)}
      {...(v.sameLoginAs.has(account.id) ? { sameLoginAs: v.sameLoginAs.get(account.id) ?? "" } : {})}
      now={v.now}
      isDefault={account.id === "default"}
      emailRevealed={v.revealed.has(account.id)}
      canMoveUp={index > 0}
      canMoveDown={index < v.accounts.length - 1}
      busy={v.busyKey === account.id}
      renaming={v.renamingId === account.id}
      confirmingRemove={v.removingId === account.id}
      onToggleReveal={() => h.setRevealed((prev) => toggleRevealed(prev, account.id))}
      onSignIn={() => {
        void signInOp(ops, account);
      }}
      onStartRename={() => ops.setRenamingId(account.id)}
      onCommitRename={(label) => {
        void renameOp(ops, account, label);
      }}
      onCancelRename={() => ops.setRenamingId(null)}
      onToggleEnabled={(enabled) => {
        void toggleEnabledOp(ops, account, enabled);
      }}
      onToggleLastResort={(lastResort) => {
        void toggleLastResortOp(ops, account, lastResort);
      }}
      onMove={(direction) => {
        void moveOp(ops, account, direction);
      }}
      onAskRemove={() => ops.setRemovingId(account.id)}
      onConfirmRemove={() => {
        void removeOp(ops, account);
      }}
      onCancelRemove={() => ops.setRemovingId(null)}
    />
  );
}

function promptFieldNode(
  v: PanelView,
  h: PanelHandlers,
  promptId: string,
  settings: ClaudeAccountSettings,
): ReactElement {
  const { promptError } = v;
  return (
    <div>
      <label htmlFor={promptId} className={caFieldLabel}>
        Continue prompt
      </label>
      <input
        id={promptId}
        value={v.prompt}
        maxLength={500}
        aria-invalid={promptError !== null}
        aria-describedby={`${promptId}-hint${promptError !== null ? ` ${promptId}-err` : ""}`}
        onChange={(e) => {
          h.setPrompt(e.target.value);
          h.setPromptDirty(true);
        }}
        onBlur={h.commitPrompt}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            h.commitPrompt();
          } else if (e.key === "Escape" && v.promptDirty) {
            e.preventDefault();
            e.stopPropagation();
            h.setPrompt(settings.continuePrompt);
            h.setPromptDirty(false);
            h.setPromptError(null);
          }
        }}
        className={caInput}
      />
      <div id={`${promptId}-hint`} className={caHint}>
        Typed into the resumed session after an automatic switch. Saved when you press Enter or
        leave the field.
      </div>
      {promptError !== null && (
        <div id={`${promptId}-err`} role="alert" className={caError}>
          {promptError}
        </div>
      )}
    </div>
  );
}

function settingsFieldsNode(
  v: PanelView,
  h: PanelHandlers,
  promptId: string,
  settings: ClaudeAccountSettings,
): ReactElement {
  const settingsBusy = v.busyKey === "settings";
  const commit = h.commitSettings;
  return (
    <>
      <label className="term-ca-pick term-ca-pick--top">
        <input
          type="checkbox"
          className="ss-switch"
          checked={settings.autoSwitch}
          disabled={settingsBusy}
          onChange={(e) => {
            void commit({ autoSwitch: e.target.checked });
          }}
        />
        <span>Auto-switch accounts when usage runs out</span>
      </label>

      {promptFieldNode(v, h, promptId, settings)}

      <ClaudeSpreadField
        value={settings.rebalance?.spreadAbovePct}
        busy={settingsBusy}
        onCommit={(pct) => {
          void commit({ rebalance: { spreadAbovePct: pct } });
        }}
      />

      <ClaudeSessionCapField
        value={settings.rebalance?.perAccountMax}
        effectiveCap={v.sessionCapNow}
        busy={settingsBusy}
        onCommit={(max) => {
          void commit({ rebalance: { perAccountMax: max } });
        }}
      />

      <ClaudeAgentBudgetNote budget={settings.agentBudget} />

      <ClaudeWatchdogRepairField
        value={settings.watchdogRepair}
        forcedOff={settings.watchdogRepairForcedOff === true}
        busy={settingsBusy}
        onCommit={(on) => {
          void commit({ watchdogRepair: on });
        }}
      />
    </>
  );
}

function accountsBodyNode(
  v: PanelView,
  h: PanelHandlers,
  promptId: string,
): ReactNode {
  const { settings } = v;
  if (settings === null) return false;
  return (
    <>
      <ul aria-label="Claude accounts" className="term-ca-list">
        {v.accounts.map((account, index) => accountCardNode(v, h, account, index))}
      </ul>
      {settingsFieldsNode(v, h, promptId, settings)}
    </>
  );
}

export function ClaudeAccountsPanel({ onOpenLoginSession }: ClaudeAccountsPanelProps) {
  const list = useClaudeAccountList(true);
  const usage = useClaudeUsage(true);
  const now = useNow(CLOCK_TICK_MS);
  const headingId = useId();
  const promptId = useId();
  const addButtonRef = useRef<HTMLButtonElement>(null);

  const [notice, setNotice] = useState<Notice | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [revealed, setRevealed] = useState<ReadonlySet<string>>(() => new Set());
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [removingId, setRemovingId] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);

  const wasAddingRef = useRef(false);
  useEffect(() => {
    if (wasAddingRef.current && !adding) addButtonRef.current?.focus();
    wasAddingRef.current = adding;
  }, [adding]);

  const settings = list.data?.settings ?? null;
  const [prompt, setPrompt] = useState("");
  const [promptDirty, setPromptDirty] = useState(false);
  const [promptError, setPromptError] = useState<string | null>(null);
  useEffect(() => {
    if (settings !== null && !promptDirty) setPrompt(settings.continuePrompt);
  }, [settings, promptDirty]);

  const { refresh: refreshList } = list;
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === "visible") refreshList();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [refreshList]);

  const accounts = useMemo(() => sortAccounts(list.data?.accounts ?? []), [list.data]);
  const usageById = useMemo(() => indexUsage(usage.data), [usage.data]);
  const sessionCapNow = useMemo(
    () => (usage.data ?? []).find((u) => u.sessionCap !== undefined)?.sessionCap,
    [usage.data],
  );
  const sameLoginAs = useMemo(() => sameLoginLabels(accounts, usageById), [accounts, usageById]);

  const { refresh: refreshUsage } = usage;
  const refreshAll = useCallback(() => {
    refreshList();
    refreshUsage();
  }, [refreshList, refreshUsage]);

  const fail = useCallback((message: string) => setNotice({ tone: "error", text: message }), []);

  const ops: AccountOpsContext = {
    accounts,
    refreshList,
    fail,
    setBusyKey,
    setNotice,
    setRenamingId,
    setRemovingId,
    setAddError,
    setAdding,
    setPromptDirty,
    onOpenLoginSession,
  };
  const commitSettings = (patch: ClaudeSettingsPatch) => commitSettingsOp(ops, patch);
  const commitPrompt = () =>
    commitPromptOp({ settings, prompt, setPrompt, setPromptDirty, setPromptError, commitSettings });

  const view: PanelView = {
    list,
    usage,
    now,
    accounts,
    usageById,
    sameLoginAs,
    sessionCapNow,
    settings,
    notice,
    busyKey,
    revealed,
    renamingId,
    removingId,
    adding,
    addError,
    prompt,
    promptDirty,
    promptError,
  };
  const handlers: PanelHandlers = {
    ops,
    commitSettings,
    commitPrompt,
    setPrompt,
    setPromptDirty,
    setPromptError,
    setRevealed,
  };

  return (
    <section aria-labelledby={headingId} className="term-ca-section">
      {panelHead(view, headingId, addButtonRef, refreshAll, ops)}

      <div className={caHint}>
        Sign in to several Claude Code accounts and the terminal moves a conversation to the next
        account when one runs out of usage.
      </div>

      {noticeNode(notice)}
      {listStatusNodes(view)}

      {adding && (
        <AddAccountDialog
          busy={busyKey === "add"}
          serverError={addError}
          onSubmit={(id, label) => {
            void addOp(ops, id, label);
          }}
          onCancel={() => setAdding(false)}
        />
      )}

      {accountsBodyNode(view, handlers, promptId)}
    </section>
  );
}
