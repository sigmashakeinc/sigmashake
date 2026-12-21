import {
  useContext,
  useEffect,
  useId,
  useMemo,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type Dispatch,
  type DragEvent,
  type ReactNode,
  type SetStateAction,
} from "react";
import { useAcceptSnapshot, visibleReason } from "./AutoAcceptToggle";
import { getAcceptStore, nextMode, paneAcceptMeta, type AcceptStatus } from "./autoAccept";
import { Glyph, type GlyphName } from "./chrome/Glyph";
import { DecisionChip } from "./chrome/DecisionChip";
import type { DecisionEntry } from "../lib/decisionSignals";
import type { AnchorRect } from "./contextMenuPosition";
import { OverflowMenu, type OverflowMenuItem } from "./OverflowMenu";
import { useNarrowViewport } from "./useNarrowViewport";
import {
  formatBytes,
  memoryLevel,
  useSessionMemory,
  type MemoryLevel,
  type SessionMemoryRow,
} from "./sessionMemory";
import { ALLOW_ALL_WARNING } from "./networkBoard/paneAllowAll";
import { PaneRunSteps } from "./factoryBoard/PaneRunSteps";
import {
  newestRunBySession,
  visibleRuns,
  type BoardSnapshot,
  type PhaseDef,
  type RunEntry,
} from "./factoryBoard/boardModel";
import { sharedBoardStore, type BoardStore } from "./factoryBoard/boardStore";
import {
  PaneApiContext,
  PaneApiUsageError,
  paneApiNoteText,
  paneApiRowOn,
  paneApiView,
  setPaneApiUsage,
  type PaneApiUsageOpts,
} from "./paneApiUsage";
import { PaneApiBackendChooser, type PaneApiToggleOutcome } from "./PaneApiBackendChooser";
import { paneApiBackendChoices, paneApiDirectNote, paneApiEnablePlan } from "./paneApiBackend";
import { paneBackendLabel, paneBackendTitle } from "./paneBackend";
import { refreshInference } from "./useInference";
import { maskAccountLabel } from "./claudeAccountsModel";
import {
  continueOnApi,
  continueOnApiConfirmText,
  continueOnApiErrorText,
  continueOnApiLabel,
  continueOnApiTarget,
  isCredentialChanged,
  type ContinueOnApiOffer,
} from "./continueOnApi";
import { CompactStatusMark, CompactSwitchItem, compactRootStyle } from "./TerminalSwitches";
import type { ProjectChipMeta } from "./projectIndicator";
import { ProjectChip } from "./chrome/ProjectChip";
import type { PaneViewMode } from "./usePaneViewMode";
import {
  CURSOR_TARGET_CLASS,
  orbitClassName,
  orbitKindForReason,
  type OrbitAttentionReason,
} from "./chrome/orbitState";
import { useHostStatusSnapshot } from "./HostStatusBar";
import { trafficChipText, type SessionTraffic } from "./hostStatus/sessionTraffic";

export interface PaneControlsProps {
  zoomed: boolean;
  revealed: boolean;
  attentionReason: OrbitAttentionReason;
  chromeDraggable?: boolean;
  onChromeDragStart?: ((e: DragEvent<HTMLDivElement>) => void) | undefined;
  onChromeDragEnd?: (() => void) | undefined;
  onSplitRight: () => void;
  onSplitDown: () => void;
  onPreviewRight?: (() => void) | undefined;
  onZoom: () => void;
  onRefresh: () => void;
  onClose: () => void;
  governed: boolean;
  onToggleGoverned: () => void;
  claudeAccountLabel?: string | undefined;
  title?: string | undefined;
  sessionId?: string | undefined;
  sessionMissing?: boolean | undefined;
  decision?: DecisionEntry | undefined;
  allowAllDomains?: boolean | undefined;
  paneRun?: PaneRunSource | null | undefined;
  projectChip?: ProjectChipMeta | null | undefined;
  switches?: ReactNode | undefined;
  showApiSwitch?: boolean | undefined;
  viewMode?: PaneViewMode | undefined;
  onViewModeChange?: ((mode: PaneViewMode) => void) | undefined;
  previewPane?: boolean | undefined;
  remotePane?: boolean | undefined;
}

export interface PaneAcceptButtonViewProps {
  status: AcceptStatus | null;
  sessionId: string;
  className: string;
  onCycle: (next: ReturnType<typeof nextMode>) => void;
}

function acceptButtonStyle(meta: ReturnType<typeof paneAcceptMeta>): CSSProperties {
  return {
    ...paneAcceptButtonStyle,
    opacity: meta.disabled ? 0.4 : meta.forced ? 1 : 0.55,
    cursor: meta.disabled ? "not-allowed" : "pointer",
    fontWeight: meta.forced ? 700 : 500,
    textDecoration: meta.mode === "off" ? "line-through" : "none",
  };
}

export function PaneAcceptButtonView({
  status,
  sessionId,
  className,
  onCycle,
}: PaneAcceptButtonViewProps) {
  if (status === null) return null;
  const meta = paneAcceptMeta(status, sessionId);
  const reason = visibleReason(status);
  const reasonId = `pane-accept-reason-${sessionId}`;
  return (
    <button
      type="button"
      className={className}
      data-accept-mode={meta.mode}
      style={acceptButtonStyle(meta)}
      aria-label={meta.title}
      aria-pressed={meta.effective}
      disabled={meta.disabled}
      aria-disabled={meta.disabled ? true : undefined}
      aria-describedby={reason === null ? undefined : reasonId}
      title={meta.title}
      data-accept-disabled={meta.disabled ? "true" : undefined}
      onClick={(e) => {
        e.stopPropagation();
        onCycle(nextMode(meta.mode));
      }}
    >
      <span aria-hidden="true">{meta.text}</span>
      {reason !== null && (
        <span id={reasonId} className="term-accept-reason" style={paneAcceptReasonStyle}>
          {reason}
        </span>
      )}
    </button>
  );
}

function PaneAcceptButton({
  sessionId,
  className,
}: {
  sessionId: string;
  className: string;
}) {
  const { status } = useAcceptSnapshot();
  return (
    <PaneAcceptButtonView
      status={status}
      sessionId={sessionId}
      className={className}
      onCycle={(mode) => {
        void getAcceptStore().setSessionMode(sessionId, mode);
      }}
    />
  );
}

function PaneAcceptSlot({
  sessionId,
  sessionMissing,
  className,
}: {
  sessionId: string | undefined;
  sessionMissing: boolean | undefined;
  className: string;
}) {
  if (sessionMissing || sessionId === undefined || sessionId === "") return null;
  return <PaneAcceptButton sessionId={sessionId} className={className} />;
}

export function governToggleButtonMeta(governed: boolean): {
  badgeText: string | null;
  title: string;
  confirmPrompt: string;
} {
  return governed
    ? {
        badgeText: null,
        title: "Governed by SSG — restart this pane ungoverned",
        confirmPrompt: "Restart this pane ungoverned?",
      }
    : {
        badgeText: "UNGOVERNED",
        title: "UNGOVERNED — restart this pane governed",
        confirmPrompt: "Restart this pane governed?",
      };
}

export function zoomButtonMeta(zoomed: boolean): {
  icon: string;
  label: string;
  title: string;
} {
  return zoomed
    ? { icon: "⤡", label: "Unzoom pane", title: "Unzoom (restore layout)" }
    : { icon: "⤢", label: "Zoom pane", title: "Zoom (fill window)" };
}

export const paneControlsChromeStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  justifyContent: "flex-end",
  gap: 4,
  flexShrink: 0,
  minHeight: 26,
  padding: "2px 4px",
  pointerEvents: "none",
};

export const paneControlsButtonStyle: CSSProperties = {
  pointerEvents: "auto",
};

const paneAcceptReasonStyle: CSSProperties = {
  marginLeft: 4,
  fontSize: 10,
  fontWeight: 400,
  textDecoration: "none",
};

const paneAcceptButtonStyle: CSSProperties = {
  ...paneControlsButtonStyle,
  minWidth: "auto",
  padding: "0 6px",
  fontSize: 10,
  fontWeight: 600,
};

export const paneControlsDragHandleStyle: CSSProperties = {
  flex: 1,
  alignSelf: "stretch",
  minWidth: 12,
  pointerEvents: "auto",
  cursor: "grab",
};

export function claudeAccountChipMeta(label: string | undefined): {
  text: string;
  title: string;
} | null {
  const trimmed = label?.trim() ?? "";
  if (trimmed.length === 0) return null;
  return { text: `Claude · ${trimmed}`, title: `Claude account: ${trimmed}` };
}

function isInformativeTitle(live: string, tab: string, sessionId: string | undefined): boolean {
  return live !== "" && live !== "Terminal" && live !== sessionId?.trim() && live !== tab;
}

export function paneDisplayTitle(
  tabName: string | undefined,
  liveTitle: string | undefined,
  sessionId?: string,
): string {
  const tab = tabName?.trim() ?? "";
  const live = liveTitle?.trim() ?? "";
  if (!isInformativeTitle(live, tab, sessionId)) return tab;
  return tab === "" ? live : `${tab} · ${live}`;
}

export const paneControlsTitleStyle: CSSProperties = {
  flex: "0 1 auto",
  minWidth: 0,
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
  pointerEvents: "auto",
};

export interface PaneMemoryMeta {
  text: string;
  title: string;
  ariaLabel: string;
  className: string;
  style: CSSProperties;
}

const memoryBadgeBaseStyle: CSSProperties = {
  fontFamily: "var(--font-mono)",
  fontSize: 11,
  fontVariantNumeric: "tabular-nums",
  pointerEvents: "auto",
};

const memoryBadgeAmberStyle: CSSProperties = {
  ...memoryBadgeBaseStyle,
  color: "var(--color-warning)",
};

const memoryBadgeRedStyle: CSSProperties = {
  ...memoryBadgeBaseStyle,
  color: "var(--ds-text-primary)",
  background: "color-mix(in oklab, var(--color-error) 24%, transparent)",
  border: "1px solid var(--color-error)",
  borderRadius: 4,
  padding: "0 4px",
};

function memoryBadgeStyle(level: MemoryLevel | null): CSSProperties {
  if (level === "red") return memoryBadgeRedStyle;
  if (level === "amber") return memoryBadgeAmberStyle;
  return memoryBadgeBaseStyle;
}

export function paneMemoryMeta(row: SessionMemoryRow | undefined): PaneMemoryMeta {
  if (row === undefined || !row.known) {
    const unknown = "Session memory: not available";
    return {
      text: "—",
      title: unknown,
      ariaLabel: unknown,
      className: "ghostmux-pane-mem",
      style: memoryBadgeStyle(null),
    };
  }
  const level: MemoryLevel = memoryLevel(row.bytes);
  const high = level === "normal" ? "" : " (high)";
  const title =
    `Session memory: ${formatBytes(row.bytes)} ` +
    `(RSS ${formatBytes(row.rssBytes)} + swap ${formatBytes(row.swapBytes)}) ` +
    `in ${String(row.procs)} processes: agent, subagents, tools${high}`;
  const className =
    level === "normal" ? "ghostmux-pane-mem" : `ghostmux-pane-mem ghostmux-pane-mem--${level}`;
  return {
    text: formatBytes(row.bytes),
    title,
    ariaLabel: title,
    className,
    style: memoryBadgeStyle(level),
  };
}

export function PaneMemoryBadgeView({ row }: { row: SessionMemoryRow | undefined }) {
  const meta = paneMemoryMeta(row);
  return (
    <span
      className={meta.className}
      style={meta.style}
      role="img"
      title={meta.title}
      aria-label={meta.ariaLabel}
      data-testid="pane-mem-badge"
    >
      {meta.text}
    </span>
  );
}

function PaneMemoryBadge({ sessionId }: { sessionId: string }) {
  const row = useSessionMemory(sessionId);
  return <PaneMemoryBadgeView row={row} />;
}

const paneTrafficStyle: CSSProperties = {
  ...paneControlsButtonStyle,
  display: "inline-flex",
  alignItems: "center",
  gap: 4,
  flex: "0 0 auto",
  fontSize: 11,
  whiteSpace: "nowrap",
};

const paneTrafficUnknownLampStyle: CSSProperties = {
  background: "var(--ds-text-muted)",
};

export function PaneTrafficChipView({
  traffic,
}: {
  traffic: SessionTraffic | undefined;
}) {
  if (traffic === undefined) return null;
  const text = trafficChipText(traffic);
  const known = traffic.phase !== "unknown";
  const lampClass = known
    ? `host-status-road-lamp host-status-road-lamp--${traffic.phase}`
    : "host-status-road-lamp";
  return (
    <span
      className="ghostmux-pane-traffic"
      title={text}
      data-testid="pane-traffic-chip"
      data-phase={traffic.phase}
      style={paneTrafficStyle}
    >
      <span
        aria-hidden="true"
        className={lampClass}
        style={known ? undefined : paneTrafficUnknownLampStyle}
      />
      {text}
    </span>
  );
}

function PaneTrafficChip({ sessionId }: { sessionId: string }) {
  const status = useHostStatusSnapshot();
  return <PaneTrafficChipView traffic={status?.sessionTraffic?.get(sessionId)} />;
}

function AllowAllBadge({ on }: { on: boolean | undefined }) {
  if (on !== true) return null;
  return (
    <span
      className="ss-badge term-pane-allowall"
      title={ALLOW_ALL_WARNING}
      style={{ flex: "0 0 auto", pointerEvents: "auto" }}
      data-testid="pane-allow-all-badge"
    >
      ALL DOMAINS
    </span>
  );
}

export interface PaneRunSource {
  readonly run: RunEntry;
  readonly phases: readonly PhaseDef[];
}

export function paneRunOf(
  snapshot: BoardSnapshot,
  sessionId: string,
  nowMs: number,
): PaneRunSource | null {
  if (snapshot.progress.kind !== "ok" || sessionId === "") return null;
  const progress = snapshot.progress.value;
  const run = newestRunBySession(visibleRuns(progress, nowMs), new Set([sessionId])).get(sessionId);
  return run === undefined ? null : { run, phases: progress.phases };
}

function samePaneRun(a: PaneRunSource | null, b: PaneRunSource | null): boolean {
  if (a === b) return true;
  if (a === null || b === null) return false;
  return JSON.stringify(a) === JSON.stringify(b);
}

export function createPaneRunSelector(
  store: Pick<BoardStore, "getSnapshot">,
  sessionId: string,
  now: () => number = Date.now,
): () => PaneRunSource | null {
  let seen: BoardSnapshot | null = null;
  let source: PaneRunSource | null = null;
  return () => {
    const snapshot = store.getSnapshot();
    if (snapshot === seen) return source;
    seen = snapshot;
    const next = paneRunOf(snapshot, sessionId, now());
    if (!samePaneRun(source, next)) source = next;
    return source;
  };
}

export function usePaneRun(
  sessionId: string | undefined,
  store: BoardStore = sharedBoardStore(),
): PaneRunSource | null {
  const id = sessionId ?? "";
  const getSnapshot = useMemo(() => createPaneRunSelector(store, id), [store, id]);
  return useSyncExternalStore(store.subscribe, getSnapshot, getSnapshot);
}

function PaneRunSlot({ source }: { source: PaneRunSource | null | undefined }) {
  if (source === null || source === undefined) return null;
  return (
    <span
      className="term-pane-run"
      style={paneControlsButtonStyle}
      onClick={(e) => e.stopPropagation()}
    >
      <PaneRunSteps run={source.run} phases={source.phases} compact />
    </span>
  );
}

interface PaneApiToggleOptions extends PaneApiUsageOpts {
  readonly notePrefix?: string | undefined;
  readonly callerReports?: boolean | undefined;
}

function usePaneApiToggle(id: string, rowOn: boolean, onKeyDeclined?: (() => void) | undefined) {
  const [override, setOverride] = useState<boolean | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  useEffect(() => {
    setOverride(null);
  }, [rowOn]);
  const toggle = async (on: boolean, opts: PaneApiToggleOptions = {}): Promise<PaneApiToggleOutcome> => {
    setPending(true);
    setFailure(null);
    setNote(null);
    try {
      const reply = await setPaneApiUsage(id, !on, { backend: opts.backend, credentialId: opts.credentialId });
      setOverride(reply.enabled);
      const text = paneApiNoteText(reply);
      setNote(opts.notePrefix !== undefined && reply.effective ? `${opts.notePrefix} ${text}` : text);
      if (reply.reason === "key_declined" && onKeyDeclined !== undefined) onKeyDeclined();
      return { ok: true, reply };
    } catch (err) {
      const message = paneApiFailureText(err);
      if (opts.callerReports !== true) setFailure(message);
      return { ok: false, message, code: err instanceof PaneApiUsageError ? err.code : undefined };
    } finally {
      setPending(false);
    }
  };
  return { override, note, failure, pending, toggle };
}

interface ContinueOnApiFlow {
  readonly offer: ContinueOnApiOffer | null;
  readonly limited: boolean;
  readonly confirming: boolean;
  readonly pending: boolean;
  readonly message: string | null;
  readonly failure: string | null;
  readonly ask: () => void;
  readonly askDeclined: () => void;
  readonly cancel: () => void;
  readonly run: () => Promise<void>;
}

function useContinueOnApiFlow(id: string, accountLabel: string | undefined): ContinueOnApiFlow {
  const api = useContext(PaneApiContext);
  const [confirming, setConfirming] = useState(false);
  const [declined, setDeclined] = useState(false);
  const [pending, setPending] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const target = continueOnApiTarget(api?.inference ?? null);
  const limited = id !== "" && api?.limitedOf?.(id) === true;
  const named = maskAccountLabel(accountLabel ?? "");
  const offer: ContinueOnApiOffer | null =
    (limited || declined) && target !== null ? { ...target, accountLabel: named === "" ? "Default" : named } : null;
  const run = async (): Promise<void> => {
    const wasDeclined = declined;
    setConfirming(false);
    setDeclined(false);
    setPending(true);
    setFailure(null);
    setMessage(null);
    try {
      const reply = await continueOnApi(id, offer?.credentialId);
      setMessage(reply.reason);
    } catch (err) {
      setFailure(err instanceof Error ? err.message : "Could not continue on the API.");
      if (isCredentialChanged(err)) {
        setDeclined(wasDeclined);
        refreshInference();
        setConfirming(true);
      }
    } finally {
      setPending(false);
    }
  };
  const ask = (): void => {
    if (offer === null) {
      setFailure(continueOnApiErrorText("no_backend", ""));
      return;
    }
    setFailure(null);
    refreshInference();
    setConfirming(true);
  };
  const askDeclined = (): void => {
    setDeclined(true);
    setFailure(null);
    refreshInference();
    setConfirming(true);
  };
  const cancel = (): void => {
    setConfirming(false);
    setDeclined(false);
  };
  return { offer, limited, confirming, pending, message, failure, ask, askDeclined, cancel, run };
}

function ContinueOnApiRow({ flow }: { flow: ContinueOnApiFlow }) {
  const { offer, confirming, pending, message, failure } = flow;
  const note = failure ?? message;
  if (offer === null && note === null) return null;
  return (
    <div
      className="ghostmux-pane-continue-api term-pane-confirm"
      data-testid="pane-continue-api"
      onClick={(e) => e.stopPropagation()}
    >
      {offer !== null && confirming && (
        <>
          <span className="term-pane-confirm-text" data-testid="pane-continue-api-confirm">
            {continueOnApiConfirmText(offer)}
          </span>
          <button
            type="button"
            className="ss-btn ss-btn--secondary ss-btn--sm"
            style={paneControlsButtonStyle}
            data-testid="pane-continue-api-yes"
            onClick={(e) => {
              e.stopPropagation();
              void flow.run();
            }}
          >
            Continue
          </button>
          <button
            type="button"
            className="ss-btn ss-btn--ghost ss-btn--sm"
            style={paneControlsButtonStyle}
            onClick={(e) => {
              e.stopPropagation();
              flow.cancel();
            }}
          >
            Cancel
          </button>
        </>
      )}
      {offer !== null && !confirming && (
        <button
          type="button"
          className="ss-btn ss-btn--secondary ss-btn--sm"
          style={paneControlsButtonStyle}
          data-testid="pane-continue-api-button"
          disabled={pending}
          onClick={(e) => {
            e.stopPropagation();
            flow.ask();
          }}
        >
          {pending ? "Switching…" : continueOnApiLabel(offer.backend)}
        </button>
      )}
      {note !== null && (
        <span className="term-pane-confirm-text" role="status" data-testid="pane-continue-api-status">
          {note}
        </span>
      )}
    </div>
  );
}

function PaneApiSwitch({
  sessionId,
  visible,
  onEnableLimited,
  onKeyDeclined,
}: {
  sessionId: string | undefined;
  visible: boolean;
  onEnableLimited?: (() => void) | undefined;
  onKeyDeclined?: (() => void) | undefined;
}) {
  const api = useContext(PaneApiContext);
  const id = sessionId ?? "";
  const { override, note, failure, pending, toggle } = usePaneApiToggle(id, paneApiRowOn(api, id), onKeyDeclined);
  const [chooserOpen, setChooserOpen] = useState(false);
  const statusId = useId();
  const view = paneApiView({ api, id, visible, override, note, failure, pending });
  if (view === null) return null;
  const { on, status } = view;
  const limited = onEnableLimited !== undefined;
  const choices = paneApiBackendChoices(api?.inference ?? null, api?.agentOf?.(id));
  const enable = (): void => {
    const plan = paneApiEnablePlan(choices, limited);
    if (plan === "continue") {
      onEnableLimited?.();
      return;
    }
    if (plan === "direct") {
      const [anthropic] = choices;
      void toggle(on, {
        backend: "anthropic",
        credentialId: anthropic.credentialId,
        notePrefix: paneApiDirectNote(anthropic),
      });
      return;
    }
    refreshInference();
    setChooserOpen(true);
  };
  return (
    <>
      <div data-testid="pane-api-switch" style={compactRootStyle} onClick={(e) => e.stopPropagation()}>
        {CompactSwitchItem({
          dataKey: "api_usage",
          short: "API",
          name: "API usage",
          on,
          disabled: pending,
          title: view.title,
          ariaDescribedBy: status === null ? undefined : statusId,
          onChange: () => {
            if (on) {
              void toggle(on);
              return;
            }
            enable();
          },
        })}
        {status === null ? null : (
          <CompactStatusMark id={statusId} mark={status.mark} full={status.full} testId="pane-api-status" />
        )}
      </div>
      {chooserOpen && !on && (
        <PaneApiBackendChooser
          choices={choices}
          pending={pending}
          onCancel={() => setChooserOpen(false)}
          onAnthropic={(choice) => {
            setChooserOpen(false);
            if (limited) {
              onEnableLimited?.();
              return;
            }
            void toggle(on, {
              backend: "anthropic",
              credentialId: choice.credentialId,
              notePrefix: paneApiDirectNote(choice),
            });
          }}
          onVertex={async (choice) => {
            const outcome = await toggle(on, {
              backend: "vertex",
              credentialId: choice.credentialId,
              callerReports: true,
            });
            if (outcome.ok) {
              setChooserOpen(false);
              api?.refreshSessions?.();
            } else if (outcome.code === "credential_changed") {
              refreshInference();
            }
            return outcome;
          }}
        />
      )}
    </>
  );
}

function PaneBackendChip({ sessionId }: { sessionId: string | undefined }) {
  const api = useContext(PaneApiContext);
  const info = sessionId === undefined || sessionId === "" ? null : (api?.backendOf?.(sessionId) ?? null);
  if (info === null) return null;
  return (
    <span
      className="ghostmux-pane-backend-chip term-pane-chip"
      data-testid="pane-backend-chip"
      data-backend={info.backend}
      title={paneBackendTitle(info)}
    >
      {paneBackendLabel(info)}
    </span>
  );
}

function paneApiFailureText(err: unknown): string {
  return err instanceof Error ? err.message : "Could not change the API setting.";
}

export function PaneControls({
  zoomed,
  revealed,
  attentionReason,
  chromeDraggable = false,
  onChromeDragStart,
  onChromeDragEnd,
  onSplitRight,
  onSplitDown,
  onPreviewRight,
  onZoom,
  onRefresh,
  onClose,
  governed,
  onToggleGoverned,
  claudeAccountLabel,
  title,
  sessionId,
  sessionMissing,
  decision,
  allowAllDomains,
  paneRun,
  projectChip,
  switches,
  showApiSwitch = true,
  viewMode,
  onViewModeChange,
  previewPane = false,
  remotePane,
}: PaneControlsProps) {
  const zoomMeta = zoomButtonMeta(zoomed);
  const governMeta = governToggleButtonMeta(governed);
  const claudeChip = claudeAccountChipMeta(claudeAccountLabel);
  const [confirmingGovernToggle, setConfirmingGovernToggle] = useState(false);
  const narrow = useNarrowViewport();
  const continueApi = useContinueOnApiFlow(sessionId ?? "", claudeAccountLabel);
  const [menuOpen, setMenuOpen] = useState(false);
  const [menuAnchor, setMenuAnchor] = useState<AnchorRect | null>(null);
  useEffect(() => {
    if (!revealed && !narrow) setConfirmingGovernToggle(false);
  }, [revealed, narrow]);
  const menuItems: OverflowMenuItem[] = [
    ...governMenuItems(previewPane, governMeta.title, () => setConfirmingGovernToggle(true)),
    { id: "split-right", label: "Split right", onSelect: onSplitRight },
    { id: "split-down", label: "Split down", onSelect: onSplitDown },
    ...previewMenuItems(onPreviewRight),
    { id: "zoom", label: zoomMeta.title, onSelect: onZoom },
    ...refreshMenuItems(refreshHidden(previewPane, remotePane), onRefresh),
  ];
  const iconBtnClass = [
    "ss-iconbtn",
    "term-pane-btn",
    orbitClassName(orbitKindForReason(attentionReason)),
    CURSOR_TARGET_CLASS,
  ].filter(Boolean).join(" ");

  const bar: PaneBarContext = {
    iconBtnClass,
    governMeta,
    zoomMeta,
    governed,
    previewPane,
    remotePane: remotePane === true,
    zoomed,
    onSplitRight,
    onSplitDown,
    onPreviewRight,
    onZoom,
    onRefresh,
    onClose,
    onToggleGoverned,
  };

  return (
    <div
      className="ghostmux-pane-controls"
      role="toolbar"
      aria-label="Pane controls"
      style={paneControlsChromeStyle}
    >
      {titleNode(title)}
      {trafficChipNode(sessionId)}
      <PaneRunSlot source={paneRun} />
      {decision && <DecisionChip variant="pane" entry={decision} />}
      {!governed && (
        <span
          className="ss-badge term-pane-ungoverned"
          title={governMeta.title}
          data-testid="pane-ungoverned-badge"
        >
          {governMeta.badgeText}
        </span>
      )}
      {memoryBadgeNode(sessionId)}
      <AllowAllBadge on={allowAllDomains} />
      {switches}
      <PaneBackendChip sessionId={sessionId} />
      <PaneApiSwitch
        sessionId={sessionId}
        visible={apiSwitchShown(showApiSwitch, remotePane)}
        onEnableLimited={continueApi.limited ? continueApi.ask : undefined}
        onKeyDeclined={continueApi.askDeclined}
      />
      <ContinueOnApiRow flow={continueApi} />
      {dragHandleNode(chromeDraggable, onChromeDragStart, onChromeDragEnd)}
      <div
        className="ghostmux-pane-controls-group term-pane-toolbar"
        data-revealed={revealed ? "true" : "false"}
      >
        {claudeChipNode(claudeChip)}
        <ProjectChip chip={projectChip} className="term-pane-chip ghostmux-pane-project-chip" />
        <PaneAcceptSlot
          sessionId={sessionId}
          sessionMissing={sessionMissing}
          className={iconBtnClass}
        />
        {governSlot(bar, confirmingGovernToggle, narrow, setConfirmingGovernToggle)}
        {narrow
          ? narrowActions(bar, menuOpen, setMenuOpen, setMenuAnchor, menuItems, menuAnchor)
          : wideActions(bar)}
        {viewModeToggle(iconBtnClass, viewMode, onViewModeChange)}
        {closeButton(bar)}
      </div>
    </div>
  );
}

interface PaneBarContext {
  iconBtnClass: string;
  governMeta: ReturnType<typeof governToggleButtonMeta>;
  zoomMeta: ReturnType<typeof zoomButtonMeta>;
  governed: boolean;
  previewPane: boolean;
  remotePane: boolean;
  zoomed: boolean;
  onSplitRight: () => void;
  onSplitDown: () => void;
  onPreviewRight: (() => void) | undefined;
  onZoom: () => void;
  onRefresh: () => void;
  onClose: () => void;
  onToggleGoverned: () => void;
}

function refreshHidden(previewPane: boolean, remotePane: boolean | undefined): boolean {
  return previewPane && remotePane !== true;
}

function apiSwitchShown(show: boolean, remotePane: boolean | undefined): boolean {
  return show && remotePane !== true;
}

function governMenuItems(previewPane: boolean, label: string, onSelect: () => void): OverflowMenuItem[] {
  return previewPane ? [] : [{ id: "govern", label, onSelect }];
}

function refreshMenuItems(previewPane: boolean, onRefresh: () => void): OverflowMenuItem[] {
  return previewPane ? [] : [{ id: "refresh", label: "Refresh terminal", onSelect: onRefresh }];
}

function refreshToolButton(bar: PaneBarContext) {
  if (refreshHidden(bar.previewPane, bar.remotePane)) return null;
  return toolButton(
    bar,
    { label: "Refresh terminal", title: "Refresh terminal", onSelect: bar.onRefresh },
    "↻",
  );
}

function previewMenuItems(onPreviewRight: (() => void) | undefined): OverflowMenuItem[] {
  return onPreviewRight === undefined
    ? []
    : [{ id: "preview-right", label: "Preview right", onSelect: onPreviewRight }];
}

function previewToolButton(bar: PaneBarContext) {
  if (bar.onPreviewRight === undefined) return null;
  return toolButton(bar, { label: "Preview pane right", title: "Preview right", onSelect: bar.onPreviewRight }, "◧");
}

function trafficChipNode(sessionId: string | undefined) {
  if (sessionId === undefined || sessionId === "") return null;
  return <PaneTrafficChip sessionId={sessionId} />;
}

function memoryBadgeNode(sessionId: string | undefined) {
  if (sessionId === undefined || sessionId === "") return null;
  return <PaneMemoryBadge sessionId={sessionId} />;
}

function governSlot(
  bar: PaneBarContext,
  confirming: boolean,
  narrow: boolean,
  setConfirming: (on: boolean) => void,
) {
  if (bar.previewPane) return null;
  if (confirming) return governConfirmRow(bar, setConfirming);
  return narrow ? null : governShieldButton(bar, setConfirming);
}

function titleNode(title: string | undefined) {
  if (title === undefined || title === "") return null;
  return (
    <span className="ghostmux-pane-title" style={paneControlsTitleStyle} title={title}>
      {title}
    </span>
  );
}

function claudeChipNode(claudeChip: ReturnType<typeof claudeAccountChipMeta>) {
  if (claudeChip === null) return null;
  return (
    <span className="ghostmux-pane-claude-chip term-pane-chip" title={claudeChip.title}>
      {claudeChip.text}
    </span>
  );
}

function dragHandleNode(
  chromeDraggable: boolean,
  onChromeDragStart: ((e: DragEvent<HTMLDivElement>) => void) | undefined,
  onChromeDragEnd: (() => void) | undefined,
) {
  return (
    <div
      className="ghostmux-pane-drag-handle"
      draggable={chromeDraggable}
      aria-label="Drag pane to move left, right, or below, or to the session list to unsplit"
      title="Drag to move left/right/below, or to the session list to unsplit"
      style={paneControlsDragHandleStyle}
      onDragStart={(e) => {
        if (!chromeDraggable) {
          e.preventDefault();
          return;
        }
        e.stopPropagation();
        onChromeDragStart?.(e);
      }}
      onDragEnd={() => onChromeDragEnd?.()}
      onClick={(e) => e.stopPropagation()}
    />
  );
}

function governConfirmRow(bar: PaneBarContext, setConfirming: (confirming: boolean) => void) {
  return (
    <div
      className="ghostmux-pane-govern-confirm term-pane-confirm"
      onClick={(e) => e.stopPropagation()}
    >
      <span className="term-pane-confirm-text">{bar.governMeta.confirmPrompt}</span>
      <button
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        style={paneControlsButtonStyle}
        onClick={(e) => {
          e.stopPropagation();
          setConfirming(false);
          bar.onToggleGoverned();
        }}
      >
        Restart
      </button>
      <button
        type="button"
        className="ss-btn ss-btn--ghost ss-btn--sm"
        style={paneControlsButtonStyle}
        onClick={(e) => {
          e.stopPropagation();
          setConfirming(false);
        }}
      >
        Cancel
      </button>
    </div>
  );
}

function governShieldButton(bar: PaneBarContext, setConfirming: (confirming: boolean) => void) {
  const { governed, governMeta } = bar;
  return (
    <button
      type="button"
      className={bar.iconBtnClass}
      style={paneControlsButtonStyle}
      aria-label={governMeta.title}
      aria-pressed={governed}
      title={governMeta.title}
      onClick={(e) => {
        e.stopPropagation();
        setConfirming(true);
      }}
    >
      <Glyph name="shield" size={16} />
    </button>
  );
}

function narrowActions(
  bar: PaneBarContext,
  menuOpen: boolean,
  setMenuOpen: Dispatch<SetStateAction<boolean>>,
  setMenuAnchor: (anchor: AnchorRect | null) => void,
  menuItems: OverflowMenuItem[],
  menuAnchor: AnchorRect | null,
) {
  return (
    <>
      <button
        type="button"
        className={bar.iconBtnClass}
        style={paneControlsButtonStyle}
        aria-label="More pane actions"
        aria-haspopup="menu"
        aria-expanded={menuOpen}
        title="More pane actions"
        onPointerDown={(e) => {
          if (menuOpen) e.stopPropagation();
        }}
        onClick={(e) => {
          e.stopPropagation();
          setMenuAnchor(e.currentTarget.getBoundingClientRect());
          setMenuOpen((open) => !open);
        }}
      >
        <Glyph name="more" size={16} />
      </button>
      <OverflowMenu
        items={menuItems}
        open={menuOpen}
        onClose={() => setMenuOpen(false)}
        anchor="pane"
        anchorRect={menuAnchor}
        label="Pane actions"
      />
    </>
  );
}

function toolButton(
  bar: PaneBarContext,
  props: { label: string; title: string; pressed?: boolean; onSelect: () => void },
  glyph: string,
) {
  return (
    <button
      type="button"
      className={bar.iconBtnClass}
      style={paneControlsButtonStyle}
      aria-label={props.label}
      {...(props.pressed === undefined ? {} : { "aria-pressed": props.pressed })}
      title={props.title}
      onClick={(e) => {
        e.stopPropagation();
        props.onSelect();
      }}
    >
      <span aria-hidden="true">{glyph}</span>
    </button>
  );
}

function wideActions(bar: PaneBarContext) {
  return (
    <>
      {toolButton(bar, { label: "Split pane right", title: "Split right", onSelect: bar.onSplitRight }, "◨")}
      {toolButton(bar, { label: "Split pane down", title: "Split down", onSelect: bar.onSplitDown }, "⬓")}
      {previewToolButton(bar)}
      {toolButton(
        bar,
        { label: bar.zoomMeta.label, title: bar.zoomMeta.title, pressed: bar.zoomed, onSelect: bar.onZoom },
        bar.zoomMeta.icon,
      )}
      {refreshToolButton(bar)}
    </>
  );
}

const PANE_VIEW_OPTIONS: ReadonlyArray<{
  mode: PaneViewMode;
  label: string;
  title: string;
  icon: GlyphName;
}> = [
  { mode: "terminal", label: "Terminal", title: "Show the terminal", icon: "terminal" },
  { mode: "chat", label: "Chat", title: "Show the chat view", icon: "chat" },
  { mode: "browser", label: "Browser", title: "Show the browser view", icon: "globe" },
  { mode: "preview", label: "Preview", title: "Show the live preview of this project", icon: "preview" },
];

function viewModeToggle(
  iconBtnClass: string,
  viewMode: PaneViewMode = "terminal",
  onChange?: (mode: PaneViewMode) => void,
) {
  if (!onChange) return null;
  return (
    <span role="group" aria-label="Pane view" style={paneControlsButtonStyle}>
      {PANE_VIEW_OPTIONS.map((option) => (
        <button
          key={option.mode}
          type="button"
          className={iconBtnClass}
          style={paneControlsButtonStyle}
          aria-label={option.label}
          aria-pressed={viewMode === option.mode}
          title={option.title}
          onClick={(e) => {
            e.stopPropagation();
            onChange(option.mode);
          }}
        >
          <Glyph name={option.icon} size={14} />
        </button>
      ))}
    </span>
  );
}

function closeButton(bar: PaneBarContext) {
  return (
    <button
      type="button"
      className={bar.iconBtnClass}
      style={paneControlsButtonStyle}
      aria-label="Close pane"
      title="Close pane"
      onClick={(e) => {
        e.stopPropagation();
        bar.onClose();
      }}
    >
      <Glyph name="close" size={16} />
    </button>
  );
}
