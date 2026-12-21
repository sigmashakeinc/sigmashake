import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ChangeEvent,
  type DragEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import {Glyph} from "./Glyph";
import {StatusGlyph} from "../../components/run/StatusGlyph";
import {jobStatusOfSession} from "../../components/run/run-status";
import {DecisionChip} from "./DecisionChip";
import {useWindowDoneMarks} from "./windowDoneTone";
import {EmergencyPrompts} from "./EmergencyPrompts";
import {
  NO_EMERGENCY,
  endEmergency,
  refreshEmergency,
  resumePause,
  rowPaused,
  useEmergency,
  type ActionOutcome,
  type EmergencyState,
} from "../emergency";
import "./emergency.css";
import {ProjectChip} from "./ProjectChip";
import {PeerHostsDock, PeerHostsDockFromState, peerDockHidden} from "./PeerHostsDock";
import {usePeerHosts} from "./usePeerHosts";
import type {ProjectChipMeta} from "../projectIndicator";
import {
  RowLightsView,
  SWITCHED_MARK_MS,
  answeredRecently,
  pickRowAttention,
  pickRowLights,
  rowLightsNeedClock,
  type LightsData,
  type RowLights,
} from "./TrafficLight";
import {maskAccountLabel, type WindowNotice} from "../claudeAccountsModel";
import {GateBar} from "./GateBar";
import {WindowRunLine} from "../factoryBoard/RunChip";
import type {GateJob} from "./gateModel";
import {useDecisionSignals, type DecisionEntry} from "../../lib/decisionSignals";
import type {WindowListPosition} from "../keymap/types";
import {listOrientation, revealSelectedRows, selectionKey} from "../windowBar";
import {freezeBatchTargets} from "../sessionChooser";
import {closeWindowsLabel} from "./CloseWindowConfirm";
import {useWindowSelection, type WindowSelection} from "./windowSelection";
import {
  GHOSTMUX_PANE_MIME,
  GHOSTMUX_WINDOW_MIME,
  dataTransferHasType,
  dropTarget,
  groupAgentId,
  loopChipText,
  loopHoverText,
  nextRowIndex,
  stateLabel,
  type AgentGroupId,
  type ClaudeLoop,
  type DropMark,
  type DropRow,
  type SidebarGroup,
  type SidebarPane,
  type SidebarRow,
} from "./sessionSidebarModel";

export interface SessionChannelListProps {
  groups: SidebarGroup[];
  position?: WindowListPosition;
  canCloseWindow: boolean;
  onSelectWindow: (windowId: string) => void;
  onSelectPane: (leafId: string) => void;
  onCreate: (group: AgentGroupId) => void;
  onRename: (windowId: string, currentName: string) => void;
  onCloseWindow: (windowId: string) => void;
  onCloseWindows?: (windowIds: string[]) => void;
  onClosePane: (leafId: string) => void;
  onDragStart: () => void;
  onDragEnd: () => void;
  onReorderWindows: (sourceWindowId: string, toIndex: number) => void;
  onBreakPaneToWindow: (leafId: string, insertIndex: number) => void;
  decisions?: Readonly<Record<string, DecisionEntry>>;
  projectChips?: Readonly<Record<string, ProjectChipMeta>>;
  decisionNow?: number;
  gateJobs?: Readonly<Record<string, GateJob>>;
  lights?: LightsData;
  lightsNow?: number;
  gateLists?: Readonly<Record<string, readonly GateJob[]>>;
  accept?: Readonly<Record<string, DecisionEntry>>;
  notices?: Readonly<Record<string, WindowNotice>>;
  emergency?: EmergencyState;
  onFocusSession?: (sessionId: string) => void;
  onOpenPeerSession?: (peer: string, sessionId: string, title: string) => void;
  newClaudeSettings?: ReactNode;
}

export const METRICS_SHOWN_KEY = "sigmashake.terminal.listMetricsShown";

export interface MetricsView {
  shown: boolean;
  onToggle: () => void;
}

function visibleControls(root: HTMLElement): HTMLElement[] {
  return Array.from(
    root.querySelectorAll<HTMLElement>("button.ss-channel, button.ss-section-header, button.term-fold-more-btn"),
  ).filter((el) => el.getClientRects().length > 0);
}

function selectionOf(groups: SidebarGroup[]): {windowId?: string; leafId?: string; count: number} {
  const rows = groups.flatMap((group) => group.rows);
  const active = rows.find((row) => row.active);
  const focused = active?.panes.find((pane) => pane.focused);
  return {
    count: rows.length,
    ...(active ? {windowId: active.windowId} : {}),
    ...(focused ? {leafId: focused.leafId} : {}),
  };
}

function useRevealSelected(
  listRef: RefObject<HTMLElement | null>,
  groups: SidebarGroup[],
  position: WindowListPosition,
): void {
  const {windowId, leafId, count} = selectionOf(groups);
  const key = selectionKey(windowId, leafId, position, count);
  useEffect(() => {
    const list = listRef.current;
    if (list === null) return;
    const body = list.closest<HTMLElement>(".ss-sidebar-body");
    revealSelectedRows(list, [body, list]);
  }, [listRef, key]);
}

function StateWord({row}: {row: SidebarRow}): ReactElement {
  return <span className="ss-channel-state">{stateLabel(row.state)}</span>;
}

export function AccountChip({
  label,
  className = "term-account-chip",
}: {
  label: string | null | undefined;
  className?: string;
}): ReactElement | null {
  if (label === null || label === undefined || label === "") return null;
  const shown = maskAccountLabel(label);
  return (
    <span
      className={className}
      role="img"
      title={`Claude account: ${shown}`}
      aria-label={`Claude account: ${shown}`}
    >
      {shown}
    </span>
  );
}

export function LoopChip({
  loop,
  now,
  loopPanes,
}: {
  loop: ClaudeLoop | undefined;
  now: number;
  loopPanes?: number;
}): ReactElement | null {
  if (loop === undefined) return null;
  const detail = loopHoverText(loop, now, loopPanes);
  return (
    <span
      className="ss-loop-chip"
      role="img"
      title={detail}
      aria-label={detail}
      data-loop-mode={loop.mode}
    >
      {loopChipText(loop)}
    </span>
  );
}

function PaneRow({
  pane,
  now,
  onSelect,
  onClose,
}: {
  pane: SidebarPane;
  now: number;
  onSelect: () => void;
  onClose: () => void;
}) {
  return (
    <li>
      <div className="ss-channel-row">
        <button
          type="button"
          className="ss-channel ss-channel--child"
          {...(pane.focused ? {"aria-current": "true" as const, "data-selected": ""} : {})}
          {...(pane.mention ? {"data-mention": ""} : {})}
          title={pane.title}
          onClick={onSelect}
        >
          <span className="ss-channel-name">{pane.title}</span>
          <AccountChip label={pane.account} />
          <LoopChip loop={pane.loop} now={now} />
          {pane.mention && (
            <span className="ss-badge" role="img" aria-label="Waiting for input">
              !
            </span>
          )}
        </button>
        <div className="ss-channel-actions">
          <button
            type="button"
            className="ss-iconbtn term-action"
            aria-label={`Close pane ${pane.title}`}
            title="Close pane"
            onClick={onClose}
          >
            <Glyph name="close" size={14} />
          </button>
        </div>
      </div>
    </li>
  );
}

export interface WindowSelectionView {
  mode: boolean;
  selected: ReadonlySet<string>;
  onToggleMode: () => void;
  onRowClick: (windowId: string, range: boolean) => void;
  onToggleRow: (windowId: string) => void;
  onClear: () => void;
  onCloseSelected: () => void;
}

function MetricsToggle({metrics}: {metrics: MetricsView}): ReactElement {
  return (
    <button
      type="button"
      className="term-select-btn term-metrics-toggle"
      aria-pressed={metrics.shown}
      title={metrics.shown ? "Hide build, test, push metrics" : "Show build, test, push metrics"}
      onClick={metrics.onToggle}
    >
      Metrics
    </button>
  );
}

function ListToolbar({
  selection,
  metrics,
}: {
  selection: WindowSelectionView | undefined;
  metrics: MetricsView | undefined;
}): ReactElement {
  const count = selection?.selected.size ?? 0;
  return (
    <div className="term-select-bar" role="toolbar" aria-label={selection ? "Select windows" : "List options"}>
      {selection && (
        <button
          type="button"
          className="term-select-btn term-select-toggle"
          data-window-select-toggle=""
          aria-pressed={selection.mode}
          title={selection.mode ? "Stop selecting (Esc)" : "Select windows"}
          onClick={selection.onToggleMode}
        >
          Select
        </button>
      )}
      {metrics && <MetricsToggle metrics={metrics} />}
      {selection && (
        <>
          <span className="term-select-count" role="status" aria-live="polite">
            {count > 0 ? `${count} selected` : ""}
          </span>
          {count > 0 && (
            <>
              <button
                type="button"
                className="term-select-btn term-select-close"
                title="Close the selected windows (Delete)"
                onClick={selection.onCloseSelected}
              >
                {closeWindowsLabel(count)}
              </button>
              <button type="button" className="term-select-btn term-select-cancel" onClick={selection.onClear}>
                Cancel
              </button>
            </>
          )}
        </>
      )}
    </div>
  );
}

function rowSelection(
  selection: WindowSelectionView | undefined,
  windowId: string,
): {checked: boolean; mark: "" | undefined; hasSelection: boolean} {
  const checked = selection?.selected.has(windowId) ?? false;
  return {checked, mark: checked ? "" : undefined, hasSelection: (selection?.selected.size ?? 0) > 0};
}

function changeHeldShift(e: ChangeEvent<HTMLInputElement>): boolean {
  const native: Event | undefined = e?.nativeEvent;
  return native !== undefined && "shiftKey" in native && native.shiftKey === true;
}

function RowCheckbox({row, checked, selection}: {row: SidebarRow; checked: boolean; selection: WindowSelectionView | undefined}) {
  if (!selection?.mode) return null;
  return (
    <input
      type="checkbox"
      className="term-select-box"
      aria-label={`Select window ${row.label}`}
      checked={checked}
      onChange={(e: ChangeEvent<HTMLInputElement>) => {
        if (changeHeldShift(e)) selection.onRowClick(row.windowId, true);
        else selection.onToggleRow(row.windowId);
      }}
    />
  );
}

function channelClick(
  e: MouseEvent<HTMLButtonElement>,
  windowId: string,
  selection: WindowSelectionView | undefined,
  onSelectWindow: (windowId: string) => void,
): void {
  const selecting = selection !== undefined && (selection.mode || e.ctrlKey || e.metaKey || e.shiftKey);
  if (selecting) selection.onRowClick(windowId, e.shiftKey);
  else onSelectWindow(windowId);
}

function channelKeyDown(
  e: KeyboardEvent<HTMLButtonElement>,
  row: SidebarRow,
  closable: boolean,
  hasSelection: boolean,
  actions: {onRename: SessionChannelListProps["onRename"]; onCloseWindow: SessionChannelListProps["onCloseWindow"]},
): void {
  if (e.key === "F2") {
    e.preventDefault();
    actions.onRename(row.windowId, row.name);
  } else if (e.key === "Delete" && closable && !hasSelection) {
    e.preventDefault();
    actions.onCloseWindow(row.windowId);
  }
}

function EmergencyBadge(): ReactElement {
  return (
    <span
      className="term-emergency-badge"
      role="img"
      aria-label="Emergency session"
      data-testid="emergency-badge"
    >
      EMERGENCY
    </span>
  );
}

function EmergencyControls({
  row,
  paused,
  onEndEmergency,
  onResumePause,
}: {
  row: SidebarRow;
  paused: boolean;
  onEndEmergency: ChannelListViewProps["onEndEmergency"];
  onResumePause: ChannelListViewProps["onResumePause"];
}): ReactElement | null {
  const ids = row.emergencySessionIds ?? [];
  const canEnd = row.emergencySince !== undefined && onEndEmergency !== undefined;
  const canResume = paused && onResumePause !== undefined;
  if (!canEnd && !paused) return null;
  return (
    <div className="term-emergency-controls">
      {canEnd && (
        <button
          type="button"
          className="term-emergency-btn"
          data-testid="emergency-end"
          aria-label={`End emergency for ${row.label}`}
          title="End the emergency. The normal order returns."
          onClick={() => onEndEmergency?.(ids)}
        >
          End emergency
        </button>
      )}
      {paused && (
        <span className="term-emergency-paused" data-testid="emergency-paused">
          Paused for emergency
        </span>
      )}
      {canResume && (
        <button
          type="button"
          className="term-emergency-btn"
          data-testid="emergency-resume"
          aria-label={`Resume ${row.label} from the emergency pause`}
          title="End the pause. A new pause needs a new threshold breach."
          onClick={() => onResumePause?.()}
        >
          Resume
        </button>
      )}
    </div>
  );
}

function RowStatus({
  row,
  decision,
  decisionNow,
  lights,
  lightsNow,
  projectChip,
}: {
  row: SidebarRow;
  decision: DecisionEntry | undefined;
  decisionNow: number | undefined;
  lights: RowLights | null;
  lightsNow: number;
  projectChip?: ProjectChipMeta | undefined;
}) {
  return (
    <>
      {row.emergencySince !== undefined && <EmergencyBadge />}
      <AccountChip label={row.accountLabel} />
      <ProjectChip chip={projectChip} />
      <LoopChip loop={row.loop} now={lightsNow} loopPanes={row.loopPaneCount} />
      {decision && (
        <DecisionChip
          variant="row"
          entry={decision}
          {...(decisionNow !== undefined ? {now: decisionNow} : {})}
        />
      )}
      <RowLightsView lights={lights} reserve={false} now={lightsNow} part="marks" />
      <StateWord row={row} />
      {row.unread && (
        <span
          className="term-unread-dot"
          role="img"
          aria-label="Finished while you were away"
        />
      )}
      {row.mentionCount > 0 && (
        <span
          className="ss-badge"
          role="img"
          aria-label={`${row.mentionCount} waiting for input`}
        >
          {row.mentionCount}
        </span>
      )}
    </>
  );
}

function channelMarks(row: SidebarRow) {
  return {
    ...(row.active ? {"aria-current": "page" as const} : {}),
    ...(row.unread ? {"data-unread": ""} : {}),
    ...(row.mentionCount > 0 ? {"data-mention": ""} : {}),
  };
}

export function hasActivity(row: SidebarRow): boolean {
  return Object.keys(channelMarks(row)).length > 0;
}

const windowsOf = (n: number): string => `${n} ${n === 1 ? "window" : "windows"}`;

export function sectionHeaderText(
  label: string,
  total: number,
  active: number,
  open: boolean,
): {count: string; title: string; ariaLabel: string} {
  if (open) {
    const title = `Collapse: hide all ${label} windows`;
    const count = String(total);
    return {count, title, ariaLabel: `${label} ${count}. Click to collapse.`};
  }
  const activity = active > 0 ? `, ${active} with activity` : "";
  const summary = `${label}, ${windowsOf(total)}, folded${activity}`;
  const count = String(total);
  return {count, title: `${summary}. Click to show all.`, ariaLabel: `${summary}. Click to show all windows.`};
}

function windowHint(row: SidebarRow): string {
  return `Window ${row.displayNumber}: ${row.label} [${row.state}]${row.dormant ? " (dormant)" : ""}`;
}

function rowAttention(
  row: SidebarRow,
  lights: RowLights | null,
  decision: DecisionEntry | undefined,
  accept: SessionChannelListProps["accept"],
  notice: WindowNotice | undefined,
  now: number,
) {
  return pickRowAttention({
    mentionCount: row.mentionCount,
    lights,
    decision,
    sessionIds: row.sessionIds,
    accept,
    failover: notice?.kind,
    failoverHeld: notice?.held,
    failoverAt: notice?.at,
    now,
  });
}

function hasMetricsRow(
  lights: RowLights | null,
  gate: GateJob | undefined,
  gateList: readonly GateJob[] | undefined,
): boolean {
  return lights?.gates != null || gate !== undefined || (gateList?.length ?? 0) > 0;
}

function channelActions(
  row: SidebarRow,
  canClose: boolean,
  onRename: SessionChannelListProps["onRename"],
  onCloseWindow: SessionChannelListProps["onCloseWindow"],
): ReactElement {
  return (
    <div className="ss-channel-actions">
      <button
        type="button"
        className="ss-iconbtn term-action"
        aria-label={`Rename ${row.label}`}
        title="Rename (F2)"
        onClick={() => onRename(row.windowId, row.name)}
      >
        <Glyph name="pencil" size={14} />
      </button>
      <button
        type="button"
        className="ss-iconbtn term-action"
        aria-label={`Close ${row.label}`}
        title={canClose ? "Close window (Delete)" : "The last window cannot close"}
        disabled={!canClose}
        onClick={() => onCloseWindow(row.windowId)}
      >
        <Glyph name="close" size={14} />
      </button>
    </div>
  );
}

function noticeButton(
  notice: WindowNotice | undefined,
  windowId: string,
  onSelectWindow: SessionChannelListProps["onSelectWindow"],
): ReactElement | null {
  if (!notice || notice.text === "") return null;
  return (
    <button
      type="button"
      className="term-row-notice"
      data-notice={notice.kind}
      {...(notice.held ? { "data-held": "" } : {})}
      title={`${notice.text}. Select this window.`}
      onClick={() => onSelectWindow(windowId)}
    >
      {notice.text}
    </button>
  );
}

function metricsRow(
  lights: RowLights | null,
  reserveLights: boolean,
  lightsNow: number,
  gate: GateJob | undefined,
  gateList: readonly GateJob[] | undefined,
): ReactElement {
  return (
    <div className="term-row-metrics">
      <RowLightsView lights={lights} reserve={reserveLights} now={lightsNow} part="lamps" />
      <GateBar job={gate} {...(gateList ? { jobs: gateList } : {})} />
    </div>
  );
}

function paneList(
  row: SidebarRow,
  now: number,
  onSelectPane: SessionChannelListProps["onSelectPane"],
  onClosePane: SessionChannelListProps["onClosePane"],
): ReactElement | null {
  if (row.panes.length === 0) return null;
  return (
    <ul className="term-child-list" aria-label={`Panes of ${row.label}`}>
      {row.panes.map((pane) => (
        <PaneRow
          key={pane.leafId}
          pane={pane}
          now={now}
          onSelect={() => onSelectPane(pane.leafId)}
          onClose={() => onClosePane(pane.leafId)}
        />
      ))}
    </ul>
  );
}

function rowMarks(row: SidebarRow, paused: boolean): Record<string, string> {
  const marks: Record<string, string> = {};
  if (row.dormant) marks["data-dormant"] = "";
  if (row.emergencySince !== undefined) marks["data-emergency"] = "";
  if (paused) marks["data-paused"] = "";
  return marks;
}

function rowSessionId(row: SidebarRow): string | undefined {
  return row.sessionIds?.[0];
}

function ChannelRow({
  row,
  projectChip,
  decision,
  decisionNow,
  gate,
  lights,
  lightsNow,
  reserveLights,
  gateList,
  accept,
  notice,
  metricsShown,
  canClose,
  selection,
  paused,
  onEndEmergency,
  onResumePause,
  onSelectWindow,
  onSelectPane,
  onRename,
  onCloseWindow,
  onClosePane,
  onDragStart,
  onDragEnd,
  done,
}: {
  row: SidebarRow;
  done: boolean;
  projectChip: ProjectChipMeta | undefined;
  decision: DecisionEntry | undefined;
  decisionNow: number | undefined;
  gate: GateJob | undefined;
  paused: boolean;
  onEndEmergency: ChannelListViewProps["onEndEmergency"];
  onResumePause: ChannelListViewProps["onResumePause"];
  lights: RowLights | null;
  lightsNow: number;
  reserveLights: boolean;
  gateList: readonly GateJob[] | undefined;
  accept: SessionChannelListProps["accept"];
  notice: WindowNotice | undefined;
  metricsShown: boolean;
  canClose: boolean;
  selection: WindowSelectionView | undefined;
  onSelectWindow: SessionChannelListProps["onSelectWindow"];
  onSelectPane: SessionChannelListProps["onSelectPane"];
  onRename: SessionChannelListProps["onRename"];
  onCloseWindow: SessionChannelListProps["onCloseWindow"];
  onClosePane: SessionChannelListProps["onClosePane"];
  onDragStart: SessionChannelListProps["onDragStart"];
  onDragEnd: SessionChannelListProps["onDragEnd"];
}) {
  const hint = windowHint(row);
  const {checked, mark, hasSelection} = rowSelection(selection, row.windowId);
  const attn = rowAttention(row, lights, decision, accept, notice, lightsNow);
  const showDone = done && attn === undefined;
  return (
    <li>
      <div
        className="ss-channel-row term-row"
        data-testid="session-channel-row"
        data-session-id={rowSessionId(row)}
        data-window-id={row.windowId}
        data-checked={mark}
        data-window-index={row.index}
        {...rowMarks(row, paused)}
        draggable={true}
        onDragStart={(e: DragEvent<HTMLDivElement>) => {
          e.dataTransfer.setData(GHOSTMUX_WINDOW_MIME, row.windowId);
          e.dataTransfer.effectAllowed = "move";
          e.currentTarget.classList.add("term-row--dragging");
          onDragStart();
        }}
        onDragEnd={(e: DragEvent<HTMLDivElement>) => {
          e.currentTarget.classList.remove("term-row--dragging");
          onDragEnd();
        }}
      >
        <RowCheckbox row={row} checked={checked} selection={selection} />
        <button
          type="button"
          className="ss-channel"
          {...channelMarks(row)}
          data-attn={attn}
          data-done={showDone ? "" : undefined}
          title={hint}
          onClick={(e: MouseEvent<HTMLButtonElement>) => channelClick(e, row.windowId, selection, onSelectWindow)}
          onKeyDown={(e: KeyboardEvent<HTMLButtonElement>) =>
            channelKeyDown(e, row, canClose, hasSelection, {onRename, onCloseWindow})}
        >
          <span className="ss-channel-status">
            <StatusGlyph status={jobStatusOfSession(row.state)} size={12} decorative />
          </span>
          <span className="ss-channel-glyph term-channel-number">{row.displayNumber}</span>
          <span className="ss-channel-name">{row.label}</span>
          {showDone ? (
            <span className="ss-channel-done" role="img" aria-label="Done" title="Done">
              {"✓"}
            </span>
          ) : null}
          <RowStatus
            row={row}
            decision={decision}
            decisionNow={decisionNow}
            lights={lights}
            lightsNow={lightsNow}
            projectChip={projectChip}
          />
        </button>
        {channelActions(row, canClose, onRename, onCloseWindow)}
      </div>
      <WindowRunLine sessionIds={row.sessionIds} />
      <EmergencyControls
        row={row}
        paused={paused}
        onEndEmergency={onEndEmergency}
        onResumePause={onResumePause}
      />
      {noticeButton(notice, row.windowId, onSelectWindow)}
      {metricsShown && hasMetricsRow(lights, gate, gateList)
        ? metricsRow(lights, reserveLights, lightsNow, gate, gateList)
        : null}
      {paneList(row, lightsNow, onSelectPane, onClosePane)}
    </li>
  );
}

export interface ChannelListViewProps extends SessionChannelListProps {
  folded: ReadonlySet<AgentGroupId>;
  doneWindows?: Readonly<Record<string, boolean>>;
  onToggleGroup: (id: AgentGroupId) => void;
  listRef?: RefObject<HTMLElement | null>;
  selection?: WindowSelectionView;
  metrics?: MetricsView;
  onEndEmergency?: (sessionIds: readonly string[]) => void;
  onResumePause?: () => void;
  pinned?: ReactNode;
  actionError?: string | null;
}

type DropKind = "window" | "pane";

function dragAccepts(e: DragEvent): DropKind | null {
  if (dataTransferHasType(e.dataTransfer, GHOSTMUX_PANE_MIME)) return "pane";
  if (dataTransferHasType(e.dataTransfer, GHOSTMUX_WINDOW_MIME)) return "window";
  return null;
}

function handleListKeyDown(e: KeyboardEvent<HTMLElement>, horizontal: boolean): void {
  const controls = visibleControls(e.currentTarget);
  const current = controls.findIndex((el) => el === document.activeElement);
  if (current < 0) return;
  const next = nextRowIndex(e.key, current, controls.length, horizontal);
  if (next < 0 || next === current) return;
  e.preventDefault();
  controls[next]?.focus();
}

function handleSelectionKey(e: KeyboardEvent<HTMLElement>, selection: WindowSelectionView | undefined): void {
  if (!selection) return;
  if (e.key === "Escape" && (selection.mode || selection.selected.size > 0)) {
    e.preventDefault();
    selection.onClear();
  } else if (e.key === "Delete" && selection.selected.size > 0) {
    e.preventDefault();
    selection.onCloseSelected();
  }
}

function collectDropRows(list: HTMLElement, horizontal: boolean): DropRow[] {
  const rows: DropRow[] = [];
  for (const el of Array.from(list.querySelectorAll<HTMLElement>("[data-window-index]"))) {
    const rect = el.getBoundingClientRect();
    if (rect.right - rect.left === 0 && rect.bottom - rect.top === 0) continue;
    rows.push({
      windowId: el.dataset["windowId"] ?? "",
      index: Number(el.dataset["windowIndex"]),
      top: horizontal ? rect.left : rect.top,
      bottom: horizontal ? rect.right : rect.bottom,
    });
  }
  return rows;
}

function dropAt(e: DragEvent<HTMLElement>, horizontal: boolean, sourceId?: string) {
  const rows = collectDropRows(e.currentTarget, horizontal);
  return {rows, ...dropTarget(rows, horizontal ? e.clientX : e.clientY, sourceId)};
}

function clearDropLine(list: HTMLElement): void {
  for (const el of Array.from(list.querySelectorAll<HTMLElement>("[data-drop]"))) {
    el.removeAttribute("data-drop");
  }
}

function showDropLine(list: HTMLElement, mark: DropMark | null): void {
  clearDropLine(list);
  if (!mark) return;
  for (const el of Array.from(list.querySelectorAll<HTMLElement>("[data-window-index]"))) {
    if (el.dataset["windowId"] === mark.windowId) el.setAttribute("data-drop", mark.side);
  }
}

function handleListDrop(
  e: DragEvent<HTMLElement>,
  horizontal: boolean,
  props: ChannelListViewProps,
): void {
  e.preventDefault();
  e.currentTarget.classList.remove("term-channels--drop-target");
  const kind = dragAccepts(e);
  if (!kind) {
    clearDropLine(e.currentTarget);
    return;
  }
  const sourceId = kind === "window" ? e.dataTransfer.getData(GHOSTMUX_WINDOW_MIME) : "";
  const {insertAt, toIndex} = dropAt(e, horizontal, sourceId);
  clearDropLine(e.currentTarget);
  props.onDragEnd();
  if (kind === "pane") {
    const leafId = e.dataTransfer.getData(GHOSTMUX_PANE_MIME);
    if (leafId) props.onBreakPaneToWindow(leafId, insertAt);
    return;
  }
  if (!sourceId) return;
  props.onReorderWindows(sourceId, toIndex);
}

function handleListDragOver(e: DragEvent<HTMLElement>, setEffect: boolean, horizontal: boolean): void {
  if (!dragAccepts(e)) return;
  e.preventDefault();
  if (setEffect) e.dataTransfer.dropEffect = "move";
  e.currentTarget.classList.add("term-channels--drop-target");
  showDropLine(e.currentTarget, dropAt(e, horizontal).mark);
}

function handleListDragLeave(e: DragEvent<HTMLElement>): void {
  if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
  e.currentTarget.classList.remove("term-channels--drop-target");
  clearDropLine(e.currentTarget);
}

function GroupHeader({
  group,
  listId,
  open,
  active,
  onToggleGroup,
}: {
  group: SidebarGroup;
  listId: string;
  open: boolean;
  active: number;
  onToggleGroup: ChannelListViewProps["onToggleGroup"];
}): ReactElement {
  if (group.id === "emergency") {
    return (
      <div className="ss-section-header" id={`${listId}-label`}>
        {group.label}
      </div>
    );
  }
  const agentId = group.id;
  const text = sectionHeaderText(group.label, group.rows.length, active, open);
  return (
    <button
      type="button"
      className="ss-section-header"
      aria-expanded={open}
      data-fold="all"
      aria-controls={listId}
      aria-label={text.ariaLabel}
      title={text.title}
      onClick={() => onToggleGroup(agentId)}
    >
      {group.label}
      <span className="ss-section-count">{text.count}</span>
    </button>
  );
}

function groupIsAddable(agentGroup: AgentGroupId): boolean {
  return agentGroup === "shell" || groupAgentId(agentGroup) !== null;
}

function FoldMoreItem({
  hidden,
  agentGroup,
  onToggleGroup,
}: {
  hidden: number;
  agentGroup: AgentGroupId | null;
  onToggleGroup: (id: AgentGroupId) => void;
}) {
  return (
    <li className="term-fold-more">
      <button
        type="button"
        className="ss-section-more term-fold-more-btn"
        onClick={(e: MouseEvent<HTMLButtonElement>) => {
          const header = e.currentTarget.closest(".ss-section")?.querySelector<HTMLElement>(".ss-section-header");
          if (agentGroup !== null) onToggleGroup(agentGroup);
          header?.focus();
        }}
      >
        {`${hidden} idle ${hidden === 1 ? "window" : "windows"} hidden · Show all`}
      </button>
    </li>
  );
}

function ChannelGroupSection({
  group,
  open,
  reserve,
  props,
}: {
  group: SidebarGroup;
  open: boolean;
  reserve: boolean;
  props: ChannelListViewProps;
}) {
  const listId = `term-channels-${group.id}`;
  const agentGroup = group.id === "emergency" ? null : group.id;
  const addable = agentGroup !== null && groupIsAddable(agentGroup);
  const now = props.lightsNow ?? Date.now();
  const emergency = props.emergency ?? NO_EMERGENCY;
  const total = group.rows.length;
  const active = group.rows.filter(hasActivity).length;
  const hidden = total - active;
  return (
    <div className="ss-section term-section" data-group={group.id}>
      <GroupHeader
        group={group}
        listId={listId}
        open={open}
        active={active}
        onToggleGroup={props.onToggleGroup}
      />
      <ul
        className="ss-section-list"
        id={listId}
        {...(agentGroup === null ? {"aria-labelledby": `${listId}-label`} : {})}
      >
        {group.rows.map((row) => (
          <ChannelRow
            key={row.windowId}
            row={row}
            done={props.doneWindows?.[row.windowId] === true}
            projectChip={props.projectChips?.[row.windowId]}
            decision={props.decisions?.[row.windowId]}
            decisionNow={props.decisionNow}
            paused={rowPaused(emergency, row.emergencySince)}
            onEndEmergency={props.onEndEmergency}
            onResumePause={props.onResumePause}
            gate={props.gateJobs?.[row.windowId]}
            lights={pickRowLights(row.sessionIds, props.lights, now)}
            lightsNow={now}
            reserveLights={reserve}
            gateList={props.gateLists?.[row.windowId]}
            accept={props.accept}
            notice={props.notices?.[row.windowId]}
            metricsShown={props.metrics?.shown ?? true}
            canClose={props.canCloseWindow}
            selection={props.selection}
            onSelectWindow={props.onSelectWindow}
            onSelectPane={props.onSelectPane}
            onRename={props.onRename}
            onCloseWindow={props.onCloseWindow}
            onClosePane={props.onClosePane}
            onDragStart={props.onDragStart}
            onDragEnd={props.onDragEnd}
          />
        ))}
        {!open && hidden > 0 && (
          <FoldMoreItem hidden={hidden} agentGroup={agentGroup} onToggleGroup={props.onToggleGroup} />
        )}
      </ul>
      {addable && (
        <button
          type="button"
          className="ss-iconbtn term-section-add"
          aria-label={`New ${group.label} session`}
          title={`New ${group.label} session`}
          onClick={() => agentGroup !== null && props.onCreate(agentGroup)}
        >
          <Glyph name="plus" size={14} />
        </button>
      )}
      {agentGroup === "claude" && props.newClaudeSettings}
    </div>
  );
}

export function ChannelListView(props: ChannelListViewProps) {
  const now = props.lightsNow ?? Date.now();
  const reserve = props.groups.some((group) =>
    group.rows.some((row) => pickRowLights(row.sessionIds, props.lights, now)?.gates != null),
  );
  const orientation = listOrientation(props.position ?? "left");
  const horizontal = orientation === "horizontal";
  return (
    <nav
      ref={props.listRef}
      className="term-channels"
      aria-label="Sessions"
      data-orient={orientation}
      data-terminal-tour="status"
      onKeyDown={(e) => {
        handleSelectionKey(e, props.selection);
        handleListKeyDown(e, horizontal);
      }}
      onDragEnter={(e) => handleListDragOver(e, false, horizontal)}
      onDragOver={(e) => handleListDragOver(e, true, horizontal)}
      onDragLeave={handleListDragLeave}
      onDragEnd={(e) => clearDropLine(e.currentTarget)}
      onDrop={(e) => handleListDrop(e, horizontal, props)}
    >
      {props.pinned}
      {props.actionError && (
        <p className="term-emergency-error" role="alert" data-testid="emergency-action-error">
          {props.actionError}
        </p>
      )}
      {(props.selection || props.metrics) && (
        <ListToolbar selection={props.selection} metrics={props.metrics} />
      )}
      {props.groups.map((group) => (
        <ChannelGroupSection
          key={group.id}
          group={group}
          open={group.id === "emergency" || !props.folded.has(group.id)}
          reserve={reserve}
          props={{...props, lightsNow: now}}
        />
      ))}
    </nav>
  );
}

function selectionView(
  state: WindowSelection,
  dispatch: ReturnType<typeof useWindowSelection>[1],
  groups: SidebarGroup[],
  onCloseWindows: (windowIds: string[]) => void,
): WindowSelectionView {
  const rows = groups.flatMap((group) => group.rows);
  const order = rows.map((row) => row.windowId);
  return {
    mode: state.mode,
    selected: state.selected,
    onToggleMode: () => dispatch({type: "toggle-mode"}),
    onRowClick: (id, range) =>
      dispatch(range ? {type: "range", id, order} : {type: "toggle", id}),
    onToggleRow: (id) => dispatch({type: "toggle", id}),
    onClear: () => dispatch({type: "clear"}),
    onCloseSelected: () => {
      const targets = freezeBatchTargets(state.selected, rows.map((row) => ({id: row.windowId})));
      if (targets.length > 0) onCloseWindows(targets);
    },
  };
}

function switchedMarkLive(notice: WindowNotice | undefined, now: number): boolean {
  return notice?.kind === "switched" && notice.at !== null && now - notice.at < SWITCHED_MARK_MS;
}

export function listNeedsClock(
  groups: readonly SidebarGroup[],
  folded: ReadonlySet<AgentGroupId>,
  lights: LightsData | undefined,
  now: number,
  accept?: SessionChannelListProps["accept"],
  notices?: SessionChannelListProps["notices"],
): boolean {
  return groups.some(
    (group) =>
      (group.id === "emergency" || !folded.has(group.id)) &&
      group.rows.some(
        (row) =>
          rowLightsNeedClock(pickRowLights(row.sessionIds, lights, now)) ||
          answeredRecently(row.sessionIds, accept, now) ||
          switchedMarkLive(notices?.[row.windowId], now),
      ),
  );
}

function useSecondClock(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [active]);
  return now;
}

function useMetricsToggle(): MetricsView {
  const [shown, setShown] = useState(() => {
    try {
      return localStorage.getItem(METRICS_SHOWN_KEY) !== "0";
    } catch {
      return true;
    }
  });
  const onToggle = () => {
    const next = !shown;
    setShown(next);
    try {
      localStorage.setItem(METRICS_SHOWN_KEY, next ? "1" : "0");
    } catch {
    }
  };
  return {shown, onToggle};
}

function useEmergencyActions(override: EmergencyState | undefined): {
  emergency: EmergencyState;
  actionError: string | null;
  onEndEmergency: (sessionIds: readonly string[]) => void;
  onResumePause: () => void;
} {
  const live = useEmergency();
  const [actionError, setActionError] = useState<string | null>(null);
  const finish = useCallback((outcomes: readonly ActionOutcome[]) => {
    const failed = outcomes.find((o) => !o.ok);
    setActionError(failed && !failed.ok ? failed.message : null);
    refreshEmergency();
  }, []);
  const onEndEmergency = useCallback(
    (sessionIds: readonly string[]) => {
      setActionError(null);
      void Promise.all(sessionIds.map((id) => endEmergency(id))).then(finish);
    },
    [finish],
  );
  const onResumePause = useCallback(() => {
    setActionError(null);
    void resumePause().then((outcome) => finish([outcome]));
  }, [finish]);
  return {emergency: override ?? live, actionError, onEndEmergency, onResumePause};
}

function pinnedPromptsFor(
  emergency: EmergencyState,
  lights: LightsData,
  groups: readonly SidebarGroup[],
  onFocusSession: SessionChannelListProps["onFocusSession"],
): ReactElement {
  const rows = groups.flatMap((group) => group.rows);
  const owner = (sessionId: string): SidebarRow | undefined =>
    rows.find((row) => row.sessionIds?.includes(sessionId));
  const needsYou = (id: string): boolean =>
    (lights.engine[id]?.needsYou ?? null) !== null || (owner(id)?.mentionCount ?? 0) > 0;
  return (
    <EmergencyPrompts
      emergency={emergency}
      needsYou={needsYou}
      nameOf={(id) => owner(id)?.label ?? id}
      onFocusSession={(id) => onFocusSession?.(id)}
    />
  );
}

const FOLDED_KEY = "ssterm.sidebar.folded";
const AGENT_GROUP_IDS: readonly AgentGroupId[] = ["claude", "codex", "opencode", "agents", "shell"];

let foldStore: ReadonlySet<AgentGroupId> | null = null;
const foldListeners = new Set<() => void>();

function readFolded(): ReadonlySet<AgentGroupId> {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(FOLDED_KEY) ?? "[]");
    return new Set(Array.isArray(parsed) ? AGENT_GROUP_IDS.filter((id) => parsed.includes(id)) : []);
  } catch {
    return new Set();
  }
}

function writeFolded(folded: ReadonlySet<AgentGroupId>): void {
  try {
    localStorage.setItem(FOLDED_KEY, JSON.stringify([...folded]));
  } catch {
    return;
  }
}

function foldSnapshot(): ReadonlySet<AgentGroupId> {
  foldStore ??= readFolded();
  return foldStore;
}

function onFoldStorage(e: Event): void {
  const key = (e as Partial<StorageEvent>).key;
  if (key !== undefined && key !== null && key !== FOLDED_KEY) return;
  foldStore = readFolded();
  for (const listener of foldListeners) listener();
}

function subscribeFold(listener: () => void): () => void {
  if (foldListeners.size === 0 && typeof window !== "undefined") {
    window.addEventListener("storage", onFoldStorage);
  }
  foldListeners.add(listener);
  return () => {
    foldListeners.delete(listener);
    if (foldListeners.size === 0) {
      foldStore = null;
      if (typeof window !== "undefined") window.removeEventListener("storage", onFoldStorage);
    }
  };
}

function toggleFold(id: AgentGroupId): void {
  const next = new Set(foldSnapshot());
  if (!next.delete(id)) next.add(id);
  foldStore = next;
  writeFolded(next);
  for (const listener of foldListeners) listener();
}

export function useGroupFold(): [ReadonlySet<AgentGroupId>, (id: AgentGroupId) => void] {
  const folded = useSyncExternalStore(subscribeFold, foldSnapshot, foldSnapshot);
  return [folded, toggleFold];
}

type PeerOpen = (peer: string, sessionId: string, title: string) => void;

function PeerHostsStripDock({edge, onOpenPeerSession}: {edge: "top" | "bottom"; onOpenPeerSession?: PeerOpen}) {
  const [shown, setShown] = useState(false);
  const state = usePeerHosts();
  if (peerDockHidden(state)) return null;
  return (
    <div data-testid="peer-dock-strip" className="ss-peer-strip">
      <button
        type="button"
        data-testid="peer-dock-strip-toggle"
        className="ss-peer-strip-toggle"
        aria-expanded={shown}
        onClick={() => setShown((prev) => !prev)}
      >
        Other hosts
      </button>
      <div hidden={!shown} className={`ss-peer-strip-popover ss-peer-strip-popover--${edge}`}>
        <PeerHostsDockFromState state={state} onOpenPeerSession={onOpenPeerSession} />
      </div>
    </div>
  );
}

function PeerHostsDockSlot({
  position,
  onOpenPeerSession,
}: {
  position: WindowListPosition | undefined;
  onOpenPeerSession?: PeerOpen;
}) {
  const where = position ?? "left";
  if (listOrientation(where) === "vertical") return <PeerHostsDock onOpenPeerSession={onOpenPeerSession} />;
  return <PeerHostsStripDock edge={where === "top" ? "top" : "bottom"} onOpenPeerSession={onOpenPeerSession} />;
}

export function SessionChannelList(props: SessionChannelListProps) {
  const [folded, toggle] = useGroupFold();
  const listRef = useRef<HTMLElement>(null);
  useRevealSelected(listRef, props.groups, props.position ?? "left");
  const {onCloseWindows} = props;
  const selectable = onCloseWindows !== undefined && props.canCloseWindow;
  const [selection, dispatchSelection] = useWindowSelection(
    props.groups.flatMap((group) => group.rows.map((row) => row.windowId)),
    selectable,
  );
  const view =
    selectable && onCloseWindows
      ? selectionView(selection, dispatchSelection, props.groups, onCloseWindows)
      : undefined;
  const live = useDecisionSignals();
  const lights: LightsData = props.lights ?? live;
  const accept = props.accept ?? live.accept.bySession;
  const metrics = useMetricsToggle();
  const tickNeeded =
    props.lightsNow === undefined && listNeedsClock(props.groups, folded, lights, Date.now(), accept, props.notices);
  useSecondClock(tickNeeded);
  const lightsNow = props.lightsNow ?? Date.now();
  const {emergency, actionError, onEndEmergency, onResumePause} = useEmergencyActions(props.emergency);
  const pinned = pinnedPromptsFor(emergency, lights, props.groups, props.onFocusSession);
  const doneRows = useMemo(
    () =>
      props.groups.flatMap((group) =>
        group.rows.map((row) => ({...row, isClaude: group.id === "claude"})),
      ),
    [props.groups],
  );
  const doneWindows = useWindowDoneMarks(doneRows);
  return (
    <>
      <ChannelListView
        {...props}
        doneWindows={doneWindows}
        lights={lights}
        accept={accept}
        metrics={metrics}
        lightsNow={lightsNow}
        folded={folded}
        onToggleGroup={toggle}
        listRef={listRef}
        emergency={emergency}
        onEndEmergency={onEndEmergency}
        onResumePause={onResumePause}
        pinned={pinned}
        actionError={actionError}
        {...(view ? {selection: view} : {})}
      />
      <PeerHostsDockSlot position={props.position} onOpenPeerSession={props.onOpenPeerSession} />
    </>
  );
}
