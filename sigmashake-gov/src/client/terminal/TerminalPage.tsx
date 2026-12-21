import React, {
  Fragment,
  Suspense,
  memo,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { csrfHeaders } from "../lib/csrf";
import { sharedGetResponse } from "../lib/shared-get";
import { fetchApiResult, type ApiResult, type TransportReason } from "./apiResult";
import {
  agentLaunchNotice,
  announceLaunch,
  flashNotice,
  resolveAgentLaunch,
  type AgentRegistryEntry,
} from "./agentLaunch";
import {
  fetchExportLayout,
  pickReusableEmptyDefault,
  putProjectLayout,
  resolveBootWorkspaceId,
  shouldHideEmptyDefaultWorkspace,
} from "./layoutPortable";
import {
  fetchHosts,
  fetchLocalHost,
  failoverSession,
  normalizeHostsResponse,
  pickAgentLaunch,
  type LocalHostInfo,
  type NormalizedHosts,
} from "./hosts";
import { Terminal, csiSyncOutputHandler } from "./Terminal";
import type { TerminalHandle } from "./Terminal";
import { saveAnchorsOnPageHide } from "./scrollAnchorStore";
import { readSessionItem, writeSessionItem } from "./sessionStore";
import type { PersonaPaneApi } from "./persona/PersonaPane";
import {
  createPreviewRepaintGate,
  type PreviewRepaintGate,
  type ScreenSnapshot,
} from "./previewScreen";
import { HostStatusStrip, isTopLevelDocument } from "./HostStatusBar";
import {
  projectChipMeta,
  projectCollisions,
  type ProjectChipMeta,
} from "./projectIndicator";
import { TerminalSettings, type SettingsCategoryId } from "./TerminalSettings";
import { TerminalErrorBoundary } from "./TerminalErrorBoundary";
import { isTerminalDemoMode } from "./demo/gate";
import { TerminalDemo } from "./demo/TerminalDemo";
import { roleLimitText, useRoleGate, useWhoami } from "../lib/whoami";
import { WhoamiRetryButton } from "../components/RoleChip";
import { CommandPalette } from "./CommandPalette";
import { keysStandDownFor, shouldOpenQuickSwitcher } from "./quickSwitchKey";
import { AutoAcceptToggle } from "./AutoAcceptToggle";
import { PaneSwitchesContext, TerminalSwitchesProvider } from "./TerminalSwitches";
import { PaneControls, paneDisplayTitle, usePaneRun } from "./PaneControls";
import { PreviewPane } from "./PreviewPane";
import {
  currentPaneViewModes,
  nextPaneViewMode,
  paneViewModeOf,
  setPaneViewMode,
  usePaneViewMode,
  type PaneViewMode,
} from "./usePaneViewMode";
import { usePaneBrowserUrl } from "./usePaneBrowserUrl";
import { checkPreviewUrl } from "./previewUrl";
import { PreviewHostContext, usePreviewHost } from "./previewHost";
import { reduceOpenProjectPreview, useGengAutoPreview } from "./useGengAutoPreview";
import { isPreviewOfRow, isUnownedSessionLeaf, notePreviewOfRows, touchPreviewRows, withoutPreviewOf } from "./previewSessions";
import { PaneSessionPreview, PreviewView } from "./PreviewView";
import { ChatView } from "./chat/ChatView";
import { submitChatText } from "./chat/submitChatText";
import { paneTerminalProps } from "./chat/panePriority";
import { BrainChip } from "./BrainChip";
import { PublishSessionTitles, windowSessionTitles } from "./paneTitles";
import { isRedundantTitleUpdate, useDedupedState } from "./commitGuards";
import { PaneApiContext, usePaneApiModelWith } from "./paneApiUsage";
import { continueOnApi, continueOnApiTarget, isCredentialChanged } from "./continueOnApi";
import { useInference } from "./useInference";
import { LimitsView } from "./LimitsView";
import {
  ClaudeAccountChipContext,
  ClaudeExhaustedBanner,
  ClaudeSwitchedBanner,
  ClaudeMoreNoticesBanner,
} from "./ClaudeFailoverBanners";
import { JudgeDownBanner } from "./JudgeDownBanner";
import {
  claudeErrorMessage,
  switchSessionClaudeAccount,
  cancelSessionClaudeSwitchHold,
  type ClaudeFailover,
  type ClaudeLoginLaunch,
  type ClaudeSessionState,
} from "./claudeAccountsClient";
import {
  appendDismissedKey,
  buildClaudeLauncherEntries,
  CLAUDE_BANNER_DISMISS_STORAGE_KEY,
  CLAUDE_BANNER_EXPIRE_STORAGE_KEY,
  claudeChipLabel,
  claudeStateFromSessions,
  draftHeldNeedsInputLine,
  isDraftHeldLimit,
  mergeLiveUsage,
  parseDismissedKeys,
  pickExhaustedBanner,
  pickWindowNotices,
  bannerWindowNotices,
  capWindowNotices,
  type WindowNotice,
  sameClaudeStateMap,
} from "./claudeAccountsModel";
import { useClaudeAccountList, useClaudeUsage, useNow } from "./useClaudeAccounts";
import { copyTextViaCopyEvent } from "./autoCopy";
import {
  ContextMenu,
  buildContextMenuCommands,
  pasteHintText,
  type ContextMenuCommandId,
} from "./ContextMenu";
import {
  hasInteractiveMetrics,
  TerminalHeader,
} from "./TerminalHeader";
import {
  OverflowMenu,
  useOverflowItemsRelay,
  type OverflowMenuItem,
} from "./OverflowMenu";
import { parseAnchorRect, type AnchorRect } from "./contextMenuPosition";
import { useNarrowViewport } from "./useNarrowViewport";
import {
  settleFactoryMetricInputs,
  useFactoryMetrics,
  type FactoryMetricInputs,
} from "./useFactoryMetrics";
import {
  makeInitialMuxState,
  newWindow,
  newWindowInBackground,
  detachSessions,
  closeWindow,
  isPreviewLeaf,
  splitPreview,
  setPreviewUrl,
  nextWindow,
  prevWindow,
  renameWindow,
  setWindowGatePrio,
  type GateName,
  splitPane,
  canSplitInWindow,
  closePane,
  focusPane,
  focusSession,
  zoomPane,
  navigatePane,
  swapPane,
  rebindLeafSession,
  findLeaf,
  updatePaneTitle,
  setLeafStatus,
  updatePaneRatio,
  resizePane,
  lastWindow,
  balanceGrid,
  selectWindowByIndex,
  selectWindowById,
  getActiveWindow,
  allLeaves,
  serializeMux,
  hydrateMux,
  hydrateWorkspaceMux,
  pruneDeadSessions,
  reorderWindows,
  moveWindowIntoSplit,
  moveLeafInSplit,
  promotableSourceWindowId,
  promoteLeafToWindow,
  isPreviewSessionId,
  isPeerSessionId,
  makePeerSessionId,
  type MuxState,
  type MuxWindow,
  type PaneTree,
  type PaneLeaf,
  type PaneNode,
} from "./paneTree";
import { LayoutSkeleton, skeletonTreeOf } from "./PaneLoading";
import { chordToBytes } from "./keymap/synth";
import {
  loadConfig,
  saveConfig,
  fetchFromDaemon,
  hasStoredConfig,
  cacheConfigLocally,
  setLeaderChord,
  setActionChord,
  normalizeWindowListPosition,
  autoGengPreviewOf,
} from "./config";
import type { WindowListPosition } from "./keymap/types";
import {
  resolve,
  makeInitialResolverState,
  setMode,
  type ResolverState,
} from "./keymap/resolver";
import { resolveTheme, resolveEffectiveTheme, themeForPreset } from "./theme";
import { Terminal as XTerm, type ITheme } from "@xterm/xterm";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import "@xterm/xterm/css/xterm.css";
import "./chrome/dock.css";
import type { TerminalConfig } from "./keymap/types";
import type { MuxAction as KeymapAction } from "./keymap/types";
import { LeaderControl } from "./LeaderControl";
import { windowNeedsAttention } from "./leaderControlHelpers";
import { actionShortcut } from "./prefixHud";
import { useTerminalSocket, type SocketStatus } from "./useTerminalSocket";
import { OUT_OF_LAYOUT_STYLE } from "./windowHostStyle";
import {
  defaultCwdFallbackNotice,
  notifyDefaultCwdFallback,
  onDefaultCwdFallback,
  resolveSpawnCwd,
  shouldRetryWithoutDefaultCwd,
} from "./spawnCwd";
import { afterFirstPaneUsable } from "../lib/bootGate";
import { termTimings } from "./termTimings";
import { needsAttention, worstSessionState, type SessionState } from "./sessionState";
import { attentionReason, type AttentionReason } from "./sessionState";
import { collectWaiting } from "./needsInputToasts";
import { needsInputMessage } from "./needsInputBridge";
import { startTerminalIdleReporter } from "./terminalIdleSignal";
import { useNeedsInputAlerts } from "./useNeedsInputAlerts";
import { NeedsInputPill, NeedsInputToastStack } from "./NeedsInputToastStack";
import { AttentionCountdown, useAttnClass } from "./AttentionCountdown";
import {
  GHOSTMUX_PANE_MIME,
  GHOSTMUX_WINDOW_MIME,
  GROUP_LABEL,
  agentGroupOf,
  browserStorage,
  buildSidebarModel,
  windowDisplayNumber,
  dataTransferHasType,
  chooserRowAccountLabel,
  groupAgentId,
  sessionAgentOf,
  paneRowTitle,
  parseClaudeLoops,
  readDetailOpen,
  writeDetailOpen,
  type AgentGroupId,
  type ClaudeLoop,
  type SidebarGroup,
} from "./chrome/sessionSidebarModel";
import { AccountChip, SessionChannelList } from "./chrome/SessionChannelList";
import { SessionRunHeader } from "./chrome/SessionRunHeader";
import { SidebarResizeHandle, useSidebarWidth } from "./chrome/SidebarResizeHandle";
import { PersonaPaneFrame, SidePaneHeader, useSidePanes, type SidePanes } from "./chrome/SidePaneFrame";
import { sidebarWidthStyle } from "./chrome/sidebarWidth";
import { parseUiPrefsMessage } from "./uiPrefsBridge";
import { postUiPrefChange, requestUiPrefs } from "./uiPrefsBridgeClient";
import { DecisionBySessionContext, pickWindowDecisions } from "./chrome/DecisionChip";
import { pickWindowGateJobs, pickWindowGateLists } from "./chrome/gateModel";
import { useGateState } from "./chrome/useGateState";
import { useDecisionSignals } from "../lib/decisionSignals";
import {
  browserDeps,
  createPollingStore,
  emergencySinceBySession,
  structurallyEqual,
  useEmergency,
} from "./emergency";
import { ChannelHeader } from "./chrome/ChannelHeader";
import { WindowSessionEnvControl } from "./chrome/WindowSessionEnvControl";
import { NewClaudeSettings } from "./chrome/NewClaudeSettings";
import {
  adoptWindowLineage,
  createEnvForWindow,
  loadNewSessionDefaults,
  loadWindowSessionEnv,
  resolveCreateEnv,
  type WindowLineage,
  type WindowSessionEnv,
} from "./windowSessionEnv";
import { nanoid } from "./nanoid";
import { WorkingDirChip } from "./chrome/WorkingDirChip";
import { CloseWindowConfirmHost } from "./chrome/CloseWindowConfirm";
import { useCloseWindowConfirm, type EndSessionResult } from "./chrome/useCloseWindowConfirm";
import { batchCloseNotice, type BatchCloseResult } from "./chrome/CloseWindowConfirm";
import { DetailPane } from "./chrome/DetailPane";
import { FactoryBoardSplit } from "./factoryBoard/FactoryBoard";
import { NetworkBoardSplit, useAllowAllOn } from "./networkBoard/NetworkBoard";
import { buildSessionRows } from "./factoryBoard/boardModel";
import { SidebarUserPanel } from "./chrome/SidebarUserPanel";
import { WorkspaceHeader, WorkspaceRail } from "./chrome/WorkspaceRail";
import { WorkspaceDrawer } from "./chrome/WorkspaceDrawer";
import { countSessions } from "./chrome/sessionCounts";
import { activateWorkspace as activateOnServer } from "./chrome/workspaceActivateApi";
import { isActiveWorkspaceDeleted, makeOwnDeleteMarks, makeOwnDeleteNotices, markOwnDelete, workspaceSaveBody } from "./chrome/workspaceManage";
import { makeStartFresh } from "./chrome/workspaceSwitch";
import { deleteWorkspaceRequest, fetchRenameSource, putWorkspaceNamed } from "./chrome/workspaceManageApi";
import { bootSafeOpen } from "./chrome/bootSafeOpen";
import { makeDrawerHandlers } from "./chrome/drawerHandlers";
import { NoticeChip, NoticeSlot } from "./chrome/NoticeChip";
import { NoticeLiveRegions, useNoticeAnnouncement } from "./chrome/NoticeAnnouncer";
import { useTimedNotice } from "./chrome/useTimedNotice";
import { endFreshWithRetry } from "./chrome/endFreshSession";
import { useWorkspaceDrawer } from "./chrome/useWorkspaceDrawer";
import { useWorkspaceLayoutImport } from "./chrome/useWorkspaceLayoutImport";
import { useWorkspaceList } from "./chrome/useWorkspaceList";
import { withLiveWindowCount } from "./chrome/workspaceRailModel";
import { useWorkspaceProjectLayout } from "./chrome/useWorkspaceProjectLayout";
import { useWorkspaceSwitching } from "./chrome/useWorkspaceSwitching";
import { reclaimActiveWorkspace } from "./chrome/reclaimWorkspace";
import { layoutSessionIds, makeClearLayout } from "./chrome/workspaceLayoutClear";
import { cancelPendingSave, useWorkspaceSync } from "./chrome/useWorkspaceSync";
import { openSaveGate, saveDebounced, type SaveGate } from "./chrome/saveGate";
import { after, delay as sleepFor } from "../lib/timers";
import { notifyWorkspaceGone, WORKSPACE_GONE_STATUS } from "./chrome/workspaceGone";
import {
  adoptRemoteLayout,
  knownWorkspaceRev,
  LAYOUT_CONFLICT_STATUS,
  noteRevFromSaveAnswer,
  noteUserClosedSessions,
  noteWorkspaceRev,
  notifyLayoutConflict,
  useLayoutRevSync,
  type LayoutDetail,
} from "./chrome/useLayoutRev";
import { adoptRemoteState, applyAdoptedLayout, restoreCommandMap, saveAndForgetClosed } from "./chrome/layoutAdopt";
import { attachPointerGlow, setChromeMotionHost, startSweep } from "./chrome/borderGlow";
import { parseLivingQualityMessage, setLivingQualityTier } from "./chrome/glowPause";
import { PointerGlow } from "./chrome/PointerGlow";
import { TargetReticle } from "./chrome/TargetReticle";
import { startWindowFlash, stopWindowFlash } from "./chrome/windowFlash";
import {
  DEFAULT_BACKGROUND,
  glassSurfaceTransparent,
  isSolidBackground,
  parseYouTubePlaylistId,
  YOUTUBE_PLAYLIST_OPACITY,
  type TerminalBackground,
} from "./background";
import { BackgroundLayer } from "./BackgroundLayer";
import { BangCommandsHost, BangStrip } from "./BangCommandsPanel";
import { handleForSession } from "./bangCommands";
import {
  detectDesktopHost,
  syncDesktopHostMarker,
  syncGlassMarker,
  syncEngineMarker,
  isDesktopHostTranslucent,
  isGlassActive,
  prefersReducedTransparency,
  type DesktopHostKind,
} from "./desktopHost";
import {
  IDLE_HUD,
  getLeaderChord,
  nextHudState,
  prettyChord,
  type HudState,
} from "./prefixHud";
import { PrefixIndicator } from "./PrefixIndicator";
import {GettingStarted} from "./GettingStarted";
import {useOnboarding} from "./useOnboarding";
import { WhichKeyPopup } from "./WhichKeyPopup";
import { focusedSessionMessage, focusSessionMessage, isAttachablePath } from "./shellCapture";
import { buildWhichKey, filterWhichKey, filterWhichKeyByName, leaderLabel } from "./whichKey";
import type { CaretRect } from "./popupAnchor";
import {
  moveSelection,
  selectionAfterKill,
  killConfirmReducer,
  KILL_CONFIRM_IDLE,
  freezeBatchTargets,
  selectAllIds,
  clearSelection,
  toggleSelected,
  partitionBatchResults,
  nextSelectedIdAfterBatch,
  pruneSelection,
  emptyStateMessage,
  resolveSessionDeepLink,
  resolveSessionAttach,
  resolveAttachWindow,
  shouldClearSessionListLoading,
  sortSessionsByLastActivity,
  sessionActivityTimestamp,
  flattenChooseTree,
  flattenFindWindows,
  chooseTreeHorizontal,
  parseChooseTreeRowId,
  chooseTreeKillTarget,
  canCloseTreeWindow,
  chooserKeyGate,
  chooseTreePreviewSessionId,
  buildChooseTreeModel,
  resolveChooseTreeActivation,
  chooseTreeInitialState,
  chooserFocusShouldReturn,
  previewPlacement,
  paneStatus,
  statusLabel,
  highlightSegments,
  noMatchMessage,
  searchKeyResult,
  escapeAction,
  compactQuery,
  DETACHED_GROUP_LABEL,
  type ChoosePaneStatus,
  type ChooseTreeModel,
  type TextRange,
  previewUsesLiveAttach,
  createRetargetDebouncer,
  PREVIEW_RETARGET_DEBOUNCE_MS,
  type RetargetDebouncer,
  type KillConfirmState,
  type BatchKillOutcome,
  type ChooseTreeNode,
  withBridgeAuto,
  UNKNOWN_BRIDGE_SCOPE,
  type BridgeScope,
  NO_PROJECT_ACTIVITY,
  parseProjectActivity,
  reduceProjectActivity,
  sessionsProjectionHash,
  shouldApplyPolledSessions,
  type ProjectActivity,
  type ProjectActivityState,
  parseSessionsBody,
} from "./sessionChooser";
import { useCompletionSound } from "./useCompletionSound";
import { useBridgeWindows } from "./useBridgeWindows";
import { previewTerminalOptions } from "./xtermOptions";
import { DEFAULT_XTERM_FONT_FAMILY, resolveXtermFontFamily } from "./xtermFontFamily";
import {
  interruptedAgentSessions,
  restoreDismissKey,
  summarizeRestore,
  restoreAllErrorMessage,
  restoreNoticeCopy,
  restoreNoticeMode,
  RESTORE_SWEEP_POLL_MS,
  sweepFlagForKey,
} from "./restoreBanner";
import { InterruptedSessionsBanner } from "./RestoreBannerView";
import {
  quotaFailoverSessions,
  pickDefaultPeer,
  quotaDismissKey,
  saveQuotaDismiss,
  quotaBannerCopy,
  quotaFailoverErrorMessage,
  summarizeFailover,
} from "./quotaFailoverBanner";

export { GHOSTMUX_PANE_MIME, GHOSTMUX_WINDOW_MIME };

type PaneChromeDndApi = {
  onDragStart: (leafId: string, e: React.DragEvent) => void;
  onDragEnd: () => void;
};

const PaneChromeDndContext = React.createContext<PaneChromeDndApi | null>(null);

const PaneTabNameContext = React.createContext<string>("");

const PreviewUrlChangeContext = React.createContext<(leafId: string, url: string) => void>(() => undefined);

function aggregateWindowState(states: SessionState[]): SessionState {
  return worstSessionState(states);
}

function focusedLeafOf(win: MuxWindow | undefined): PaneLeaf | undefined {
  if (!win) return undefined;
  const leaves = allLeaves(win.root);
  return leaves.find((l) => l.zoomed) ?? leaves.find((l) => l.id === win.focusedLeafId);
}

export function focusedSessionIdOf(win: MuxWindow | undefined): string | undefined {
  const focused = focusedLeafOf(win);
  return focused && !isPeerSessionId(focused.sessionId) ? focused.sessionId : undefined;
}

export function attachPathTargetLeafId(win: MuxWindow | undefined): string | undefined {
  if (!win || focusedPaneIsRemote(win)) return undefined;
  return win.focusedLeafId;
}

export function focusedPaneIsRemote(win: MuxWindow | undefined): boolean {
  const focused = focusedLeafOf(win);
  return focused !== undefined && isPeerSessionId(focused.sessionId);
}

export interface FocusedSessionWire {
  source: "ssg-terminal";
  type: "focused-session";
  id: string | null;
}

export function focusedSessionWire(id: string | undefined, remote: boolean): FocusedSessionWire | null {
  if (remote) return { source: "ssg-terminal", type: "focused-session", id: null };
  return focusedSessionMessage(id);
}

function NetworkSwitchSplit({ w, active, children }: { w: MuxWindow; active: boolean; children: React.ReactNode }) {
  const switchSessionId = focusedSessionIdOf(w);
  const switchLeaf = allLeaves(w.root).find((l) => l.sessionId === switchSessionId);
  return (
    <NetworkBoardSplit
      windowId={w.id}
      active={active}
      focusedPaneId={switchLeaf?.sessionMissing || (switchLeaf && isPreviewLeaf(switchLeaf)) ? undefined : switchLeaf?.sessionId}
      focusedPaneName={switchLeaf ? paneDisplayTitle(switchLeaf.tabName ?? w.name, switchLeaf.title, switchLeaf.sessionId) : undefined}
    >
      {children}
    </NetworkBoardSplit>
  );
}

function useLeafAllowAllOn(leaf: PaneLeaf): boolean {
  return useAllowAllOn(leaf.sessionMissing || isPreviewLeaf(leaf) ? undefined : leaf.sessionId);
}

function withoutPeerSession(leaf: PaneLeaf): PaneLeaf {
  return isPeerSessionId(leaf.sessionId) ? { ...leaf, sessionMissing: true } : leaf;
}

function sameRecord<T>(a: Record<string, T>, b: Record<string, T>): boolean {
  if (a === b) return true;
  const aKeys = Object.keys(a);
  const bKeys = Object.keys(b);
  if (aKeys.length !== bKeys.length) return false;
  for (const k of aKeys) {
    if (a[k] !== b[k]) return false;
  }
  return true;
}

function meshStatusStyle(reachable: boolean): React.CSSProperties {
  if (reachable) return { fontSize: 12, color: "var(--color-fg-2)" };
  return {
    fontSize: 12,
    color: "var(--color-fg-0)",
    borderLeft: "2px solid var(--color-hig-red)",
    paddingLeft: 6,
  };
}

function readCssVar(name: string): string {
  if (typeof document === "undefined" || typeof getComputedStyle !== "function") return "";
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

export function parseColorChannels(raw: string): [number, number, number] | null {
  if (!raw) return null;
  if (raw.startsWith("#")) return parseHexChannels(raw.slice(1));
  const srgbMatch = raw.match(
    /^color\(\s*srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/i,
  );
  if (srgbMatch) return srgbChannels(srgbMatch);
  const rgbMatch = raw.match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)/i);
  if (!rgbMatch) return null;
  const r = Number(rgbMatch[1]);
  const g = Number(rgbMatch[2]);
  const b = Number(rgbMatch[3]);
  if (!isFinite(r) || !isFinite(g) || !isFinite(b)) return null;
  return [r, g, b];
}

function hexDigitPairs(hex: string): [string, string, string] | null {
  if (hex.length === 3 || hex.length === 4) {
    const rc = hex[0] ?? "";
    const gc = hex[1] ?? "";
    const bc = hex[2] ?? "";
    return [rc + rc, gc + gc, bc + bc];
  }
  if (hex.length === 6 || hex.length === 8) {
    return [hex.slice(0, 2), hex.slice(2, 4), hex.slice(4, 6)];
  }
  return null;
}

function parseHexChannels(hex: string): [number, number, number] | null {
  const pairs = hexDigitPairs(hex);
  if (!pairs) return null;
  const r = parseInt(pairs[0], 16);
  const g = parseInt(pairs[1], 16);
  const b = parseInt(pairs[2], 16);
  if (isNaN(r) || isNaN(g) || isNaN(b)) return null;
  return [r, g, b];
}

function srgbChannels(match: RegExpMatchArray): [number, number, number] | null {
  const [r, g, b] = [match[1], match[2], match[3]].map(
    (v) => Number(v) * 255,
  );
  if (r === undefined || g === undefined || b === undefined) return null;
  if (!isFinite(r) || !isFinite(g) || !isFinite(b)) return null;
  return [r, g, b];
}

function relativeLuminance(r: number, g: number, b: number): number {
  const linearize = (c: number): number => {
    const cs = c / 255;
    return cs <= 0.03928 ? cs / 12.92 : Math.pow((cs + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * linearize(r) + 0.7152 * linearize(g) + 0.0722 * linearize(b);
}

function readBodyBackground(): string {
  if (typeof document === "undefined" || !document.body) return "";
  if (typeof getComputedStyle !== "function") return "";
  const bg = getComputedStyle(document.body).backgroundColor.trim();
  if (bg === "transparent" || /^rgba\(\s*[\d.]+\s*,\s*[\d.]+\s*,\s*[\d.]+\s*,\s*0\s*\)$/i.test(bg)) {
    return "";
  }
  return bg;
}

export function resolveSpaPrefersDark(): boolean | null {
  const bodyRgb = parseColorChannels(readBodyBackground());
  if (bodyRgb) return relativeLuminance(...bodyRgb) < 0.5;

  const surfaceRgb = parseColorChannels(readCssVar("--color-surface-0"));
  if (surfaceRgb) return relativeLuminance(...surfaceRgb) < 0.5;

  const bgRgb = parseColorChannels(readCssVar("--color-bg"));
  if (bgRgb) return relativeLuminance(...bgRgb) < 0.5;

  const fgRgb = parseColorChannels(readCssVar("--color-fg-0"));
  if (fgRgb) return relativeLuminance(...fgRgb) >= 0.5;

  return null;
}

function matchMediaOrNull(query: string): MediaQueryList | null {
  return typeof window.matchMedia === "function" ? window.matchMedia(query) : null;
}

function listenMediaQuery(mql: MediaQueryList | null, onChange: () => void): () => void {
  if (!mql) return () => {};
  if (typeof mql.addEventListener === "function") {
    mql.addEventListener("change", onChange);
  } else {
    mql.addListener(onChange);
  }
  return () => {
    if (typeof mql.removeEventListener === "function") {
      mql.removeEventListener("change", onChange);
    } else {
      mql.removeListener(onChange);
    }
  };
}

function observeDataTheme(recompute: () => void): MutationObserver | null {
  if (typeof MutationObserver === "undefined") return null;
  const observer = new MutationObserver(recompute);
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"],
  });
  return observer;
}

function usePrefersDark(): boolean {
  const [prefersDark, setPrefersDark] = useState<boolean>(false);

  useEffect(() => {
    if (typeof window === "undefined") return;

    const recompute = () => {
      const resolved = resolveSpaPrefersDark();
      if (resolved !== null) setPrefersDark(resolved);
    };

    recompute();

    const removeMqlListener = listenMediaQuery(
      matchMediaOrNull("(prefers-color-scheme: dark)"),
      recompute,
    );

    const observer = observeDataTheme(recompute);

    return () => {
      removeMqlListener();
      observer?.disconnect();
    };
  }, []);

  return prefersDark;
}

function readHtmlPreset(): string | null {
  if (typeof document === "undefined") return null;
  return document.documentElement.getAttribute("data-theme");
}

function useHtmlPreset(): string | null {
  const [preset, setPreset] = useState<string | null>(readHtmlPreset);

  useEffect(() => {
    const recompute = () => setPreset(readHtmlPreset());
    recompute();
    const observer = observeDataTheme(recompute);
    return () => observer?.disconnect();
  }, []);

  return preset;
}

function useReducedTransparency(): boolean {
  const [reduced, setReduced] = useState<boolean>(() => prefersReducedTransparency());

  useEffect(() => {
    if (typeof window === "undefined") return;

    const recompute = () => setReduced(prefersReducedTransparency());
    recompute();

    return listenMediaQuery(
      matchMediaOrNull("(prefers-reduced-transparency: reduce)"),
      recompute,
    );
  }, []);

  return reduced;
}

const DOCK_MENU_ITEMS: ReadonlyArray<{
  id: ContextMenuCommandId;
  position: WindowListPosition;
  label: string;
}> = [
  { id: "dock-left", position: "left", label: "Left" },
  { id: "dock-right", position: "right", label: "Right" },
  { id: "dock-top", position: "top", label: "Top" },
  { id: "dock-bottom", position: "bottom", label: "Bottom" },
];

type DockMenuPoint = { x: number; y: number };

function anyMenuOpen(...menus: readonly unknown[]): boolean {
  return menus.some((menu) => menu !== null);
}

function useWindowListDock(configured: unknown) {
  const position: WindowListPosition = normalizeWindowListPosition(configured);
  const [dockMenuPoint, setDockMenuPoint] = useState<DockMenuPoint | null>(null);
  const closeDockMenu = useCallback(() => setDockMenuPoint(null), []);
  return { position, dockMenuPoint, setDockMenuPoint, closeDockMenu };
}

function usePaneSnapshot(
  muxState: MuxState | null,
  getTermHandle: (leafId: string) => TerminalHandle | null,
): (sessionId: string) => ScreenSnapshot | null {
  return useCallback(
    (sessionId: string) => snapshotOfSession(muxState, sessionId, getTermHandle),
    [muxState, getTermHandle],
  );
}

function snapshotOfSession(
  muxState: MuxState | null,
  sessionId: string,
  getTermHandle: (leafId: string) => TerminalHandle | null,
): ScreenSnapshot | null {
  const leaves = muxState ? muxState.windows.flatMap((w) => allLeaves(w.root)) : [];
  for (const leaf of leaves) {
    if (leaf.sessionId !== sessionId) continue;
    const snap = getTermHandle(leaf.id)?.snapshotScreen?.() ?? null;
    if (snap !== null) return snap;
  }
  return null;
}

type ChooserMode = "sessions" | "tree" | "find";

function toggleChooser(
  target: ChooserMode,
  visibleRef: React.MutableRefObject<boolean>,
  modeRef: React.MutableRefObject<ChooserMode>,
  setMode: (mode: ChooserMode) => void,
  setVisible: (visible: boolean) => void,
): void {
  if (visibleRef.current && modeRef.current === target) {
    setVisible(false);
    return;
  }
  setMode(target);
  setVisible(true);
}

function useDockContextMenu(
  onOpen: (point: DockMenuPoint) => void,
): (e: React.MouseEvent) => void {
  return (e) => {
    e.preventDefault();
    onOpen({ x: e.clientX, y: e.clientY });
  };
}

function personaMenuCommand(personaOn: boolean, onTogglePersona: () => void) {
  return {
    id: "dock-persona" as const,
    label: personaOn ? "Hide Persona pane" : "Show Persona pane",
    onSelect: onTogglePersona,
  };
}

function WindowListDockMenu({
  point,
  position,
  personaOn,
  onTogglePersona,
  configRef,
  onClose,
  onChange,
}: {
  point: DockMenuPoint | null;
  position: WindowListPosition;
  personaOn: boolean;
  onTogglePersona: () => void;
  configRef: React.MutableRefObject<TerminalConfig>;
  onClose: () => void;
  onChange: (next: TerminalConfig) => void;
}) {
  if (point === null) return null;
  return (
    <ContextMenu
      point={point}
      onClose={onClose}
      label="Window list position"
      commands={[
        ...DOCK_MENU_ITEMS.map(({ id, position: target, label }) => ({
          id,
          label: target === position ? `${label} (current)` : label,
          onSelect: () => onChange({ ...configRef.current, windowListPosition: target }),
        })),
        personaMenuCommand(personaOn, onTogglePersona),
      ]}
    />
  );
}

const TERMINAL_FETCH_TIMEOUT_MS = 8_000;

function withTimeoutSignal(external?: AbortSignal): {
  signal: AbortSignal;
  cancel: () => void;
  didTimeout: () => boolean;
} {
  const controller = new AbortController();
  let timedOut = false;
  const onAbort = () => controller.abort();
  if (external) {
    if (external.aborted) controller.abort();
    else external.addEventListener("abort", onAbort);
  }
  const cancelTimer = after(TERMINAL_FETCH_TIMEOUT_MS, () => {
    timedOut = true;
    controller.abort();
  });
  return {
    signal: controller.signal,
    cancel: () => {
      cancelTimer();
      external?.removeEventListener("abort", onAbort);
    },
    didTimeout: () => timedOut,
  };
}

interface StartAgentOptions {
  claudeAccount?: string;
  label?: string;
  envOverride?: WindowSessionEnv;
}

interface SessionInfo {
  id: string;
  title: string;
  cwd: string;
  created: string;
  updated?: string;
  workspaceId?: string;
  ownerWorkspaceId?: string;
  attached?: boolean;
  dormant?: boolean;
  recovering?: boolean;
  restoreCommand?: string;
  restorable?: boolean;
  restorableReason?: string;
  claudeExited?: { at?: number; conversationId?: string; reason?: string };
  project?: string;
  projectDir?: string;
  previewOf?: string;
  projectSource?: "activity" | "cwd";
  agent?: string;
  liveAgent?: string;
  quotaKind?: string;
  quotaAttempted?: string[];
  quotaPeers?: Array<{ id: string; label: string; available: boolean }>;
  governed?: boolean;
  apiUsage?: boolean;
  claude_turn_done_seq?: number;
  inferenceBackend?: string;
  inferenceModel?: string;
  inferenceBilling?: string;
  inferenceCredential?: string;
  claudeAccount?: string;
  claudeFailover?: ClaudeFailover;
  bridge?: { state?: string };
}

function isSessionInfo(value: unknown): value is SessionInfo {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["title"] === "string" &&
    typeof v["cwd"] === "string" &&
    typeof v["created"] === "string"
  );
}

function isIdResponse(value: unknown): value is { id: string } {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as Record<string, unknown>)["id"] === "string"
  );
}

type SessionsBody =
  | SessionInfo[]
  | { sessions: SessionInfo[]; sessionsRev?: number; epoch?: string };

function isSessionsBody(value: unknown): value is SessionsBody {
  return parseSessionsBody(value, isSessionInfo) !== null;
}

async function fetchSessionsWithRev(
  signal?: AbortSignal,
): Promise<
  ApiResult<{
    rows: SessionInfo[];
    rev: number | null;
    epoch: string | null;
    projectActivity: ProjectActivity;
  }>
> {
  const t = withTimeoutSignal(signal);
  try {
    const result = await fetchApiResult(
      "/api/terminal/sessions?envelope=1",
      { headers: { ...csrfHeaders() }, signal: t.signal },
      isSessionsBody,
      t.didTimeout,
      true,
    );
    if (result.kind !== "success") return result;
    const parsed = parseSessionsBody(result.data, isSessionInfo);
    if (parsed === null) return { kind: "protocol", data: null, status: result.status };
    notePreviewOfRows(parsed.rows);
    const body: unknown = result.data;
    const projectActivity = parseProjectActivity(
      typeof body === "object" && body !== null && !Array.isArray(body)
        ? (body as Record<string, unknown>)["projectActivity"]
        : undefined,
    );
    return { kind: "success", data: { ...parsed, projectActivity }, status: result.status };
  } finally {
    t.cancel();
  }
}

let sessionFetchCounter = 0;

function nextSessionFetchSeq(): number {
  sessionFetchCounter += 1;
  return sessionFetchCounter;
}

async function fetchSessionsEx(signal?: AbortSignal): Promise<ApiResult<SessionInfo[]>> {
  const result = await fetchSessionsWithRev(signal);
  if (result.kind !== "success") return result;
  return { kind: "success", data: result.data.rows, status: result.status };
}

function isGovernedIdResponse(
  value: unknown,
): value is { id: string; governed?: boolean } {
  if (!isIdResponse(value)) return false;
  const governed = (value as Record<string, unknown>)["governed"];
  return governed === undefined || typeof governed === "boolean";
}

type SessionCreateResult = ApiResult<{ id: string; governed?: boolean }>;

interface CreateRequestFields {
  agent?: string;
  govern?: boolean;
  workspaceId?: string;
  windowId?: string;
  requestId?: string;
  signal: AbortSignal;
  didTimeout: () => boolean;
}

function sendCreate(sendCwd: string | undefined, fields: CreateRequestFields): Promise<SessionCreateResult> {
  const bodyObj: Record<string, unknown> = {};
  if (sendCwd !== undefined) bodyObj.cwd = sendCwd;
  if (fields.agent) bodyObj.agent = fields.agent;
  if (fields.govern !== undefined) bodyObj.govern = fields.govern;
  if (fields.workspaceId) bodyObj.workspaceId = fields.workspaceId;
  if (fields.requestId) bodyObj.requestId = fields.requestId;
  const env = createEnvForWindow(fields.windowId);
  if (env !== undefined) bodyObj.env = env;
  return fetchApiResult(
    "/api/terminal/sessions",
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify(bodyObj),
      signal: fields.signal,
    },
    isGovernedIdResponse,
    fields.didTimeout,
  );
}

async function createWithDefaultCwdFallback(
  spawnCwd: string | undefined,
  cwdFromDefault: boolean,
  fields: CreateRequestFields,
): Promise<SessionCreateResult> {
  let result = await sendCreate(spawnCwd, fields);
  if (result.kind === "http" && shouldRetryWithoutDefaultCwd(result.status, result.code, cwdFromDefault)) {
    result = await sendCreate(undefined, fields);
    if (result.kind === "success" && spawnCwd !== undefined) notifyDefaultCwdFallback(spawnCwd);
  }
  return result;
}

export async function createSessionEx(
  cwd?: string,
  signal?: AbortSignal,
  agent?: string,
  govern?: boolean,
  workspaceId?: string,
  requestId?: string,
  windowId?: string,
): Promise<ApiResult<{ id: string; governed: boolean }>> {
  const t = withTimeoutSignal(signal);
  try {
    const spawnCwd = resolveSpawnCwd(cwd, loadConfig().defaultCwd, govern !== false);
    const cwdFromDefault = cwd === undefined && spawnCwd !== undefined;
    const result = await createWithDefaultCwdFallback(spawnCwd, cwdFromDefault, {
      agent,
      govern,
      workspaceId,
      windowId,
      requestId,
      signal: t.signal,
      didTimeout: t.didTimeout,
    });
    if (workspaceId && result.kind === "http" && result.status === WORKSPACE_GONE_STATUS) {
      notifyWorkspaceGone(workspaceId);
    }
    return result.kind === "success"
      ? {
          kind: "success",
          data: { id: result.data.id, governed: result.data.governed ?? true },
          status: result.status,
        }
      : result;
  } finally {
    t.cancel();
  }
}

function isCancelCreateResponse(value: unknown): value is { ok: boolean } {
  return typeof value === "object" && value !== null && typeof (value as Record<string, unknown>)["ok"] === "boolean";
}

export async function cancelCreateSession(requestId: string): Promise<ApiResult<unknown>> {
  const t = withTimeoutSignal();
  try {
    return await fetchApiResult(
      "/api/terminal/sessions/cancel-create",
      {
        method: "POST",
        headers: { "Content-Type": "application/json", ...csrfHeaders() },
        body: JSON.stringify({ requestId }),
        signal: t.signal,
      },
      isCancelCreateResponse,
      t.didTimeout,
    );
  } catch {
    return { kind: "transport", data: null, status: null, reason: "unknown" };
  } finally {
    t.cancel();
  }
}

function isAgentSessionCreateResponse(
  value: unknown,
): value is { id: string; launch?: string } {
  if (!isIdResponse(value)) return false;
  const launch = (value as Record<string, unknown>)["launch"];
  return launch === undefined || typeof launch === "string";
}

export async function createAgentSessionEx(
  agentId: string,
  signal?: AbortSignal,
  claudeAccount?: string,
  workspaceId?: string,
  sourceWindowId?: string,
  envOverride?: WindowSessionEnv,
): Promise<ApiResult<{ id: string; launch?: string }>> {
  const t = withTimeoutSignal(signal);
  try {
    const body: Record<string, unknown> =
      claudeAccount !== undefined ? { agent: agentId, claudeAccount } : { agent: agentId };
    if (workspaceId) body.workspaceId = workspaceId;
    const env = resolveCreateEnv({
      override: envOverride,
      windowEnv: sourceWindowId === undefined ? undefined : loadWindowSessionEnv(sourceWindowId),
      defaults: loadNewSessionDefaults(),
    });
    if (env !== undefined) body.env = env;
    return await fetchApiResult(
      "/api/terminal/sessions",
      {
        method: "POST",
        headers: { "Content-Type": "application/json", ...csrfHeaders() },
        body: JSON.stringify(body),
        signal: t.signal,
      },
      isAgentSessionCreateResponse,
      t.didTimeout,
    );
  } finally {
    t.cancel();
  }
}

export type KillSessionResult =
  | { ok: true; kept?: boolean }
  | { ok: false; error: string; status: number | null };

export interface KillSessionOptions {
  ws?: string | undefined;
  keepShown?: boolean | undefined;
}

async function answerKept(response: Response): Promise<boolean> {
  try {
    const body: unknown = await response.json();
    return typeof body === "object" && body !== null && (body as { kept?: unknown }).kept === true;
  } catch {
    return false;
  }
}

function killUrl(id: string, options: KillSessionOptions | undefined): string {
  const query = new URLSearchParams();
  if (options?.ws) query.set("ws", options.ws);
  if (options?.keepShown) query.set("keepShown", "1");
  const suffix = query.size > 0 ? `?${query.toString()}` : "";
  return `/api/terminal/sessions/${encodeURIComponent(id)}${suffix}`;
}

async function killResult(response: Response, keepShown: boolean): Promise<KillSessionResult> {
  if (!response.ok) {
    return { ok: false, error: `Delete failed (${response.status})`, status: response.status };
  }
  return keepShown ? { ok: true, kept: await answerKept(response) } : { ok: true };
}

export { isPreviewSessionId };

export function serverSessionIds(state: MuxState): string[] {
  return layoutSessionIds(state).filter((id) => !isPeerSessionId(id));
}

function sessionLeavesOf(root: PaneTree): PaneLeaf[] {
  return allLeaves(root).filter((l) => !isUnownedSessionLeaf(l));
}

function localSessionLeavesOf(root: PaneTree): PaneLeaf[] {
  return sessionLeavesOf(root).filter((l) => !isPeerSessionId(l.sessionId));
}

function ownsLocalSession(leaf: PaneLeaf): boolean {
  return !isPreviewLeaf(leaf) && !isPeerSessionId(leaf.sessionId);
}

export function peerOpenAction(state: MuxState | null, peer: string, remoteId: string, title: string): MuxAction2 {
  const sessionId = makePeerSessionId(peer, remoteId);
  const shown = state?.windows.some((w) => allLeaves(w.root).some((l) => l.sessionId === sessionId)) ?? false;
  return shown ? { type: "focus-session", sessionId } : { type: "new-window", sessionId, title: `${title} @ ${peer}` };
}

export function leafHasPeerSession(mux: MuxState | null, leafId: string): boolean {
  const leaf = mux?.windows.map((w) => findLeaf(w.root, leafId)).find((l) => l != null);
  return leaf != null && isPeerSessionId(leaf.sessionId);
}

function usePeerAwareClosePane(
  c: { requestClosePane: (leafId: string) => void; closePaneNow: (leafId: string) => void },
  muxRef: { readonly current: MuxState | null },
): (leafId: string) => void {
  const { requestClosePane, closePaneNow } = c;
  return useCallback(
    (leafId: string) => (leafHasPeerSession(muxRef.current, leafId) ? closePaneNow : requestClosePane)(leafId),
    [requestClosePane, closePaneNow, muxRef],
  );
}

export async function killSession(id: string, options?: KillSessionOptions): Promise<KillSessionResult> {
  if (isPreviewSessionId(id) || isPeerSessionId(id)) return { ok: true };
  try {
    const response = await fetch(killUrl(id, options), {
      method: "DELETE",
      headers: { ...csrfHeaders() },
    });
    return await killResult(response, options?.keepShown === true);
  } catch (error) {
    return {
      ok: false,
      error: error instanceof Error ? error.message : "Delete request failed",
      status: null,
    };
  }
}

function workspaceIdOf(ref: { readonly current: string | null }): string | undefined {
  return ref.current ?? undefined;
}

function workspaceNameById(list: ReadonlyArray<{ id: string; name: string }>, id: string): string | undefined {
  return list.find((ws) => ws.id === id)?.name;
}

function bootLimitCopy(result: ApiResult<unknown>): ErrorCopy | null {
  const capped = result.kind === "http" && result.code === "SSG-TERM-0001";
  return capped ? capLimitCopy(result) ?? null : null;
}

export async function endSessionInWorkspace(id: string, workspaceId: string | null): Promise<EndSessionResult> {
  const result = await killSession(id, workspaceId ? { ws: workspaceId, keepShown: true } : undefined);
  if (result.ok) return { ok: true, kept: result.kept === true };
  if (result.status === 404) return { ok: true, kept: false };
  return { ok: false, error: result.error };
}

function focusWindowList(): void {
  after(20, () => {
    document.querySelector<HTMLElement>("[data-window-select-toggle]")?.focus();
  });
}

interface BatchCloseUiDeps {
  activeWorkspaceIdRef: { readonly current: string | null };
  refreshFactoryInputs: () => void;
  refreshSessions: () => void;
}

function useBatchCloseUi({ activeWorkspaceIdRef, refreshFactoryInputs, refreshSessions }: BatchCloseUiDeps) {
  const notice = useTimedNotice();
  const showNotice = notice.show;
  useEffect(
    () => onDefaultCwdFallback((path) => notice.show(defaultCwdFallbackNotice(path), "info")),
    [notice.show],
  );
  const showResult = useCallback((result: BatchCloseResult) => {
    void refreshFactoryInputs();
    refreshSessions();
    const text = batchCloseNotice(result);
    if (text !== null) showNotice(text, result.failed.length > 0 ? "error" : "info");
  }, [refreshFactoryInputs, refreshSessions, showNotice]);
  const getWorkspaceId = useCallback(() => activeWorkspaceIdRef.current, [activeWorkspaceIdRef]);
  return {
    noticeText: notice.text,
    noticeTone: notice.tone,
    noticeCount: notice.count,
    dismissNotice: notice.dismiss,
    options: {
      restoreListFocus: focusWindowList,
      onBatchResult: showResult,
      endSession: endSessionInWorkspace,
      getWorkspaceId,
      onNotice: showNotice,
    },
  };
}

async function renameSession(id: string, title: string): Promise<void> {
  if (isPeerSessionId(id)) return;
  try {
    await fetch(`/api/terminal/sessions/${encodeURIComponent(id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ title }),
    });
  } catch { }
}

interface SessionPreview {
  id: string;
  preview: string;
  truncated: boolean;
  cols: number;
  rows: number;
}

function isPositiveDim(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

function isSessionPreview(value: unknown): value is SessionPreview {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  if (
    typeof v["id"] !== "string" ||
    typeof v["preview"] !== "string" ||
    typeof v["truncated"] !== "boolean"
  ) {
    return false;
  }
  return fillPreviewDims(v);
}

function fillPreviewDims(v: Record<string, unknown>): boolean {
  if (v["cols"] !== undefined && !isPositiveDim(v["cols"])) return false;
  if (v["rows"] !== undefined && !isPositiveDim(v["rows"])) return false;
  if (!isPositiveDim(v["cols"])) v["cols"] = 80;
  if (!isPositiveDim(v["rows"])) v["rows"] = 24;
  return true;
}

async function fetchSessionPreviewEx(
  id: string,
  signal?: AbortSignal,
  view: number | "full" = 40,
): Promise<ApiResult<SessionPreview>> {
  const t = withTimeoutSignal(signal);
  const query = view === "full" ? "full=1" : `lines=${view}`;
  try {
    return await fetchApiResult(
      `/api/terminal/sessions/${encodeURIComponent(id)}/preview?${query}`,
      { headers: { ...csrfHeaders() }, signal: t.signal },
      isSessionPreview,
    );
  } finally {
    t.cancel();
  }
}

interface RestorePolicy {
  autoRestore: boolean;
  sweeping?: boolean;
}

function isRestorePolicy(value: unknown): value is RestorePolicy {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as Record<string, unknown>)["autoRestore"] === "boolean" &&
    (!("sweeping" in value) || typeof (value as Record<string, unknown>)["sweeping"] === "boolean")
  );
}

async function fetchRestorePolicyEx(signal?: AbortSignal): Promise<ApiResult<RestorePolicy>> {
  const t = withTimeoutSignal(signal);
  try {
    return await fetchApiResult(
      "/api/terminal/restore-policy",
      { headers: { ...csrfHeaders() }, signal: t.signal },
      isRestorePolicy,
      t.didTimeout,
    );
  } finally {
    t.cancel();
  }
}

async function putRestorePolicyEx(
  autoRestore: boolean,
  signal?: AbortSignal,
): Promise<ApiResult<RestorePolicy>> {
  const t = withTimeoutSignal(signal);
  try {
    return await fetchApiResult(
      "/api/terminal/restore-policy",
      {
        method: "PUT",
        headers: { "Content-Type": "application/json", ...csrfHeaders() },
        body: JSON.stringify({ autoRestore }),
        signal: t.signal,
      },
      isRestorePolicy,
      t.didTimeout,
    );
  } finally {
    t.cancel();
  }
}

interface RestoreAllResponse {
  restored: string[];
  failed: { id: string; error: string }[];
}

function isRestoreAllResponse(value: unknown): value is RestoreAllResponse {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  if (!Array.isArray(v["restored"]) || !v["restored"].every((x) => typeof x === "string")) {
    return false;
  }
  if (!Array.isArray(v["failed"])) return false;
  return v["failed"].every(
    (f) =>
      typeof f === "object" &&
      f !== null &&
      typeof (f as Record<string, unknown>)["id"] === "string" &&
      typeof (f as Record<string, unknown>)["error"] === "string",
  );
}

async function postRestoreAllEx(signal?: AbortSignal): Promise<ApiResult<RestoreAllResponse>> {
  const t = withTimeoutSignal(signal);
  try {
    return await fetchApiResult(
      "/api/terminal/sessions/restore",
      { method: "POST", headers: { ...csrfHeaders() }, signal: t.signal },
      isRestoreAllResponse,
      t.didTimeout,
    );
  } finally {
    t.cancel();
  }
}

interface WorkspaceMeta {
  id: string;
  name: string;
  sessionCount: number;
  windowCount?: number;
  dir?: string;
  updated: string;
}

export interface WorkspaceListResponse {
  activeWorkspaceId?: string;
  workspaces: WorkspaceMeta[];
}

interface WorkspaceDetail {
  id: string;
  name: string;
  layout: unknown;
  rev?: number;
  sessions: SessionInfo[];
}

function isWorkspaceDetail(value: unknown): value is WorkspaceDetail {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["name"] === "string" &&
    "layout" in v &&
    Array.isArray(v["sessions"]) &&
    v["sessions"].every(isSessionInfo)
  );
}

function parseWorkspaceListPayload(value: unknown): WorkspaceListResponse {
  if (Array.isArray(value)) {
    return { workspaces: value as WorkspaceMeta[] };
  }
  if (typeof value === "object" && value !== null) {
    const v = value as Record<string, unknown>;
    const workspaces = Array.isArray(v["workspaces"])
      ? (v["workspaces"] as WorkspaceMeta[])
      : [];
    const active =
      typeof v["activeWorkspaceId"] === "string" ? v["activeWorkspaceId"] : undefined;
    return active !== undefined
      ? { activeWorkspaceId: active, workspaces }
      : { workspaces };
  }
  return { workspaces: [] };
}

async function fetchWorkspacesEx(): Promise<WorkspaceListResponse> {
  try {
    const resp = await sharedGetResponse("/api/terminal/workspaces", "join", {
      headers: { ...csrfHeaders() },
    });
    if (!resp.ok) return { workspaces: [] };
    return parseWorkspaceListPayload(await resp.json());
  } catch {
    return { workspaces: [] };
  }
}

async function fetchWorkspaces(): Promise<WorkspaceMeta[]> {
  return (await fetchWorkspacesEx()).workspaces;
}

async function fetchRegisteredAgentCount(): Promise<number | null> {
  try {
    const resp = await fetch("/api/terminal/agents", {
      headers: { ...csrfHeaders() },
    });
    if (!resp.ok) return null;
    const value = await resp.json() as unknown;
    if (typeof value !== "object" || value === null) return null;
    const agents = (value as Record<string, unknown>)["agents"];
    return Array.isArray(agents) ? agents.length : null;
  } catch {
    return null;
  }
}

export type { AgentRegistryEntry };

export function buildAgentOverflowItems(
  agents: AgentRegistryEntry[] | null,
  opts: { activeWindow: boolean; onStart: (agentId: string) => void },
): OverflowMenuItem[] {
  if (agents === null) return [];
  const available = agents.filter((a) => a.available);
  if (available.length === 0) {
    return [{
      id: "no-agents-detected",
      label: "No coding agent CLI found on PATH — install Claude Code, Codex, or OpenCode, then reopen this menu",
      disabled: true,
      onSelect: () => {},
    }];
  }
  return available.map((a) => ({
    id: `new-agent-${a.id}`,
    label: `New ${a.label} window`,
    disabled: !opts.activeWindow,
    onSelect: () => opts.onStart(a.id),
  }));
}

async function fetchWorkspaceCount(): Promise<number | null> {
  try {
    const resp = await sharedGetResponse("/api/terminal/workspaces", "join", {
      headers: { ...csrfHeaders() },
    });
    if (!resp.ok) return null;
    const parsed = parseWorkspaceListPayload(await resp.json());
    return parsed.workspaces.length;
  } catch {
    return null;
  }
}

async function fetchWorkspaceEx(
  id: string,
  signal?: AbortSignal,
): Promise<ApiResult<WorkspaceDetail>> {
  const t = withTimeoutSignal(signal);
  try {
    return await fetchApiResult(
      `/api/terminal/workspaces/${encodeURIComponent(id)}`,
      { headers: { ...csrfHeaders() }, signal: t.signal },
      isWorkspaceDetail,
      t.didTimeout,
    );
  } finally {
    t.cancel();
  }
}

async function fetchWorkspace(id: string): Promise<WorkspaceDetail | null> {
  return (await fetchWorkspaceEx(id)).data;
}

const WORKSPACE_SWITCH_READS = {
  fetchSessions: fetchSessionsEx,
  fetchLayout: fetchWorkspaceEx,
  hydrate: hydrateWorkspaceMux,
};

export function freshRefusalText(result: Exclude<ApiResult<unknown>, { kind: "success" }>): string | null {
  return result.kind === "http" && result.code === "SSG-TERM-0001" ? newWindowFailureMessage(result) : null;
}

export function sessionsCreatedSince(
  rows: readonly SessionInfo[],
  knownIds: ReadonlySet<string>,
  sinceMs: number,
): SessionInfo[] {
  return rows.filter((row) => {
    if (knownIds.has(row.id)) return false;
    if (isPreviewOfRow(row)) return false;
    const createdMs = Date.parse(row.created);
    return Number.isFinite(createdMs) && createdMs >= sinceMs;
  });
}

export async function putWorkspace(
  id: string,
  layout: object,
  sessionIds: string[],
  name?: string,
): Promise<boolean> {
  try {
    const baseRev = knownWorkspaceRev(id);
    const resp = await fetch(`/api/terminal/workspaces/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({
        ...workspaceSaveBody(layout, sessionIds, name),
        ...(baseRev === undefined ? {} : { baseRev }),
      }),
    });
    if (resp.status === WORKSPACE_GONE_STATUS) notifyWorkspaceGone(id);
    if (resp.status === LAYOUT_CONFLICT_STATUS) await announceLayoutConflict(id, resp);
    if (resp.ok) await noteRevFromSaveAnswer(id, resp);
    return resp.ok;
  } catch {
    return false;
  }
}

async function announceLayoutConflict(id: string, resp: Response): Promise<void> {
  try {
    const body: unknown = await resp.json();
    if (isWorkspaceDetail(body)) notifyLayoutConflict(id, body);
  } catch {
  }
}

export interface WorkspaceWriteOptions {
  activate?: boolean;
}

export async function postWorkspaceEx(
  name: string,
  signal?: AbortSignal,
  opts: WorkspaceWriteOptions = {},
): Promise<ApiResult<string>> {
  const t = withTimeoutSignal(signal);
  try {
    const result = await fetchApiResult(
      "/api/terminal/workspaces",
      {
        method: "POST",
        headers: { "Content-Type": "application/json", ...csrfHeaders() },
        body: JSON.stringify(opts.activate ? { name, activate: true } : { name }),
        signal: t.signal,
      },
      isIdResponse,
      t.didTimeout,
    );
    return result.kind === "success"
      ? { kind: "success", data: result.data.id, status: result.status }
      : result;
  } finally {
    t.cancel();
  }
}

export async function postWorkspace(name: string, opts: WorkspaceWriteOptions = {}): Promise<string | null> {
  return (await postWorkspaceEx(name, undefined, opts)).data;
}

export interface FirstBootWorkspaceDeps {
  fetchList: () => Promise<WorkspaceListResponse>;
  createDefault: () => Promise<ApiResult<string>>;
  current: () => boolean;
}

export type FirstBootWorkspace =
  | { kind: "ready"; wsId: string }
  | { kind: "failed"; result: ApiResult<string> }
  | { kind: "stale" };

export async function resolveFirstBootWorkspace(deps: FirstBootWorkspaceDeps): Promise<FirstBootWorkspace> {
  const list = await deps.fetchList();
  if (!deps.current()) return { kind: "stale" };
  const active = list.workspaces.filter((w) => w.id === list.activeWorkspaceId);
  const reusable = pickReusableEmptyDefault(active) ?? pickReusableEmptyDefault(list.workspaces);
  if (reusable) return { kind: "ready", wsId: reusable };
  const created = await deps.createDefault();
  if (!deps.current()) return { kind: "stale" };
  return created.data ? { kind: "ready", wsId: created.data } : { kind: "failed", result: created };
}

function postActiveWorkspace(name: string): Promise<string | null> {
  return postWorkspace(name, { activate: true });
}

export type BootErrorKind =
  | "auth"
  | "stale-binary"
  | "protocol"
  | "backend"
  | "timeout"
  | "aborted"
  | "offline"
  | "network"
  | "unknown";

function classifyBootStatus(status: number | null): BootErrorKind {
  if (status === null) return "network";
  if (status === 401 || status === 403) return "auth";
  if (status === 404 || status === 405) return "stale-binary";
  if (status >= 500) return "backend";
  return "unknown";
}

function transportReasonToBootErrorKind(reason: TransportReason): BootErrorKind {
  switch (reason) {
    case "timeout": return "timeout";
    case "abort": return "aborted";
    case "offline": return "offline";
    case "unknown": return "network";
  }
}

function classifyApiResult(result: ApiResult<unknown>): BootErrorKind {
  if (result.kind === "success") return "unknown";
  if (result.kind === "protocol") return "protocol";
  if (result.kind === "transport") return transportReasonToBootErrorKind(result.reason);
  return classifyBootStatus(result.status);
}

type ErrorCopy = { title: string; detail: string };

const BOOT_ERROR_COPY: Record<BootErrorKind, ErrorCopy> = {
  auth: {
    title: "Sign-in required",
    detail: "Your session token was rejected. Sign in again, then retry.",
  },
  "stale-binary": {
    title: "Terminal endpoint not found",
    detail:
      "This daemon build doesn't expose the terminal API yet — ask the operator to rebuild and restart `ssg serve`.",
  },
  protocol: {
    title: "Terminal backend unavailable",
    detail:
      "The running ssg daemon didn't return a valid terminal response — the terminal backend may not be present on this build. Run `ssg --version` to check the daemon build, then restart the SigmaShake service and retry.",
  },
  backend: {
    title: "Terminal backend error",
    detail: "The daemon hit an internal error starting the terminal.",
  },
  timeout: {
    title: "Connection timed out",
    detail:
      `Could not reach the daemon within ${TERMINAL_FETCH_TIMEOUT_MS / 1000} seconds. Check that \`ssg serve\` is running, then retry.`,
  },
  aborted: {
    title: "Request cancelled",
    detail: "The request was cancelled before it finished. Retry to try again.",
  },
  offline: {
    title: "You appear to be offline",
    detail: "Your browser reports no network connection. Reconnect, then retry.",
  },
  network: {
    title: "Couldn't complete the request",
    detail:
      "The browser closed the connection without a readable response, and doesn't say why — it could be a refused connection, a DNS/TLS failure, a blocked request, or the terminal plugin's credential lacking access to this endpoint. Check that `ssg serve` is running and reload the page, then retry.",
  },
  unknown: {
    title: "Could not start the terminal",
    detail: "An unexpected error occurred.",
  },
};

const ACTIVE_WS_KEY = "ghostmux_active_workspace_id";

function loadActiveWorkspaceId(): string | null {
  try { return localStorage.getItem(ACTIVE_WS_KEY); } catch { return null; }
}
function saveActiveWorkspaceId(id: string): void {
  try { localStorage.setItem(ACTIVE_WS_KEY, id); } catch { }
}

const SESSION_CAP = 128;

export function capNoticeText(serverText?: string): string {
  return serverText ?? `Session limit reached (${SESSION_CAP} sessions in this workspace). Close a pane first.`;
}

const LOW_MEMORY_SESSION_FLOOR = 64;

const LIVE_AGENT_POLL_INTERVAL_MS = 4_000;

const TERM_ERROR_COPY: Record<string, ErrorCopy> = {
  "SSG-TERM-0001": {
    title: "Live session limit reached",
    detail: "The server has too many live windows. Close a window you do not use, then try again.",
  },
  "SSG-TERM-0002": {
    title: "Terminal couldn't start",
    detail: "SigmaShake couldn't open a terminal. Try again.",
  },
  "SSG-TERM-0003": {
    title: "Terminal request invalid",
    detail: "SigmaShake couldn't process that terminal request. Reload and try again.",
  },
  "SSG-TERM-0004": {
    title: "Terminal session not found",
    detail: "That terminal session is no longer available. Refresh and open a new one.",
  },
  "SSG-TERM-0005": {
    title: "Terminal session id missing",
    detail: "SigmaShake couldn't tell which terminal you meant. Reload and try again.",
  },
  "SSG-PLUGIN-0001": {
    title: "Plugin capability denied",
    detail:
      "The workspace plugin is running without signed privileges — reload after repairing plugin trust.",
  },
};

function capLimitCopy(result: ApiResult<unknown>): ErrorCopy | undefined {
  if (result.kind !== "http" || result.limit === undefined) return undefined;
  const { live, max } = result;
  if (live === undefined || max === undefined) return undefined;
  switch (result.limit) {
    case "workspace":
      return {
        title: "Workspace window limit reached",
        detail:
          `This workspace has ${live} of ${max} live windows. ` +
          "Close a window in this workspace, then try again.",
      };
    case "hub":
      return {
        title: "Server window limit reached",
        detail:
          `All workspaces together have ${live} of ${max} live windows ` +
          "(env SSG_TERMINAL_MAX_SESSIONS). Close windows in any workspace, then try again.",
      };
    case "memory": {
      const freeGiB = result.freeGiB;
      if (freeGiB === undefined) return undefined;
      return {
        title: "Not enough free memory",
        detail:
          `${live} live windows and only ${freeGiB} GiB free. ` +
          `Above ${LOW_MEMORY_SESSION_FLOOR} live windows the server needs 4 GiB free. ` +
          "Close windows in any workspace, then try again.",
      };
    }
  }
}

function resolveBootErrorCopy(
  kind: BootErrorKind,
  code: string | null,
  limitCopy: ErrorCopy | null = null,
): ErrorCopy {
  if (limitCopy !== null) return limitCopy;
  if (code !== null) {
    const known = TERM_ERROR_COPY[code];
    if (known) return known;
  }
  return BOOT_ERROR_COPY[kind];
}

const BOOT_RETRY_BASE_MS = 2_000;
const BOOT_RETRY_CAP_MS = 30_000;

export function isRecoverableBootError(kind: BootErrorKind): boolean {
  return RECOVERABLE_BOOT_ERRORS.has(kind);
}

const RECOVERABLE_BOOT_ERRORS: ReadonlySet<BootErrorKind> = new Set<BootErrorKind>([
  "timeout",
  "network",
  "backend",
  "aborted",
  "offline",
  "unknown",
]);

export function bootRetryDelayMs(failures: number): number {
  const exponent = Math.max(0, failures);
  return Math.min(BOOT_RETRY_CAP_MS, BOOT_RETRY_BASE_MS * 2 ** exponent);
}

export function bootRetrySecondsLeft(retryAt: number, now: number): number {
  return Math.max(0, Math.ceil((retryAt - now) / 1_000));
}

export function useBootAutoRetry({
  bootError,
  booting,
  failureSeq,
  manualRetrySeq,
  retry,
}: {
  bootError: BootErrorKind | null;
  booting: boolean;
  failureSeq: number;
  manualRetrySeq: number;
  retry: () => void;
}): number | null {
  const [retryAt, setRetryAt] = useState<number | null>(null);
  const streakRef = useRef(0);
  const seenSeqRef = useRef(0);
  const seenManualRef = useRef(manualRetrySeq);

  useEffect(() => {
    if (manualRetrySeq !== seenManualRef.current) {
      seenManualRef.current = manualRetrySeq;
      streakRef.current = 0;
    }
  }, [manualRetrySeq]);

  useEffect(() => {
    if (bootError === null) {
      if (!booting) streakRef.current = 0;
      setRetryAt(null);
      return undefined;
    }
    if (failureSeq !== seenSeqRef.current) {
      seenSeqRef.current = failureSeq;
      streakRef.current += 1;
    }
    if (!isRecoverableBootError(bootError)) {
      setRetryAt(null);
      return undefined;
    }
    const delay = bootRetryDelayMs(streakRef.current - 1);
    setRetryAt(Date.now() + delay);
    const cancelRetry = after(delay, () => retry());
    const onOnline = () => retry();
    const onVisible = () => {
      if (document.visibilityState === "visible") retry();
    };
    window.addEventListener("online", onOnline);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelRetry();
      window.removeEventListener("online", onOnline);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [bootError, booting, failureSeq, retry]);

  return retryAt;
}

export function BootRetryNote({ retryAt }: { retryAt: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(id);
  }, []);
  return <>{`Retrying in ${bootRetrySecondsLeft(retryAt, now)} s...`}</>;
}

export interface VoiceControlMessage {
  source: "voice";
  v: 1;
  action:
    | "new-window"
    | "new-claude"
    | "close-pane"
    | "close-window"
    | "grid"
    | "split-h"
    | "split-v";
}

export function voiceIntentToMuxAction(
  msg: unknown,
): VoiceControlMessage["action"] | null {
  if (
    typeof msg !== "object" ||
    msg === null ||
    (msg as Record<string, unknown>)["source"] !== "voice" ||
    (msg as Record<string, unknown>)["v"] !== 1
  ) {
    return null;
  }
  const action = (msg as Record<string, unknown>)["action"];
  const VALID_ACTIONS: Set<string> = new Set([
    "new-window",
    "new-claude",
    "close-pane",
    "close-window",
    "grid",
    "split-h",
    "split-v",
  ]);
  if (typeof action !== "string" || !VALID_ACTIONS.has(action)) return null;
  return action as VoiceControlMessage["action"];
}

export type ShellUiAction =
  | "help"
  | "command-palette"
  | "overflow"
  | "leader"
  | "sessions"
  | "workspaces"
  | "redraw";

const SHELL_UI_ACTIONS: ReadonlySet<string> = new Set<ShellUiAction>([
  "help",
  "command-palette",
  "overflow",
  "leader",
  "sessions",
  "workspaces",
  "redraw",
]);

export function parseShellUiMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): ShellUiAction | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;

  const message = data as Record<string, unknown>;
  if (message["source"] !== "ssg-shell") return null;
  if (message["type"] !== "ui") return null;

  const action = message["action"];
  if (typeof action !== "string" || !SHELL_UI_ACTIONS.has(action)) return null;
  return action as ShellUiAction;
}

export function parseShellUiAnchorRect(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): AnchorRect | null {
  if (parseShellUiMessage(event, parentWindow) !== "overflow") return null;
  const message = event.data as Record<string, unknown>;
  return parseAnchorRect(message["anchorRect"]);
}

export function parseFocusSessionMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): string | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;
  const message = data as Record<string, unknown>;
  if (message["source"] !== "ssg-shell") return null;
  if (message["type"] !== "focus-session") return null;
  const id = message["id"];
  if (typeof id !== "string") return null;
  return focusSessionMessage(id)?.id ?? null;
}

export function parseFocusHoldMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): boolean | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;
  const message = data as Record<string, unknown>;
  if (message["source"] !== "ssg-shell") return null;
  if (message["type"] !== "focus-hold") return null;
  const held = message["held"];
  return typeof held === "boolean" ? held : null;
}

export function parseAttachPathMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): string | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;

  const message = data as Record<string, unknown>;
  if (message["source"] !== "ssg-shell") return null;
  if (message["type"] !== "attach-path") return null;

  const path = message["path"];
  if (typeof path !== "string" || !isAttachablePath(path)) return null;
  return path;
}

export interface DesktopHostMessage {
  host: DesktopHostKind | null;
  translucent?: boolean;
  colorScheme?: "light" | "dark";
}

export function parseDesktopHostMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): DesktopHostMessage | undefined {
  const message = desktopHostEnvelope(event, parentWindow);
  if (message === undefined) return undefined;

  const hostRaw = message["host"];
  const host: DesktopHostKind | null =
    hostRaw === "linux" || hostRaw === "mac" || hostRaw === "windows" ? hostRaw : null;

  const translucent = optionalMessageBoolean(message, "translucent");
  if (translucent === INVALID_FIELD) return undefined;

  const colorScheme = optionalMessageColorScheme(message);
  if (colorScheme === INVALID_FIELD) return undefined;

  return {
    host,
    ...(translucent !== undefined ? { translucent } : {}),
    ...(colorScheme !== undefined ? { colorScheme } : {}),
  };
}

const INVALID_FIELD = Symbol("invalid-field");

function desktopHostEnvelope(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): Record<string, unknown> | undefined {
  if (event.source !== parentWindow) return undefined;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return undefined;

  const message = data as Record<string, unknown>;
  if (message["source"] !== "ssg-shell") return undefined;
  if (message["type"] !== "desktop-host") return undefined;
  return message;
}

function optionalMessageBoolean(
  message: Record<string, unknown>,
  key: string,
): boolean | undefined | typeof INVALID_FIELD {
  if (!(key in message) || message[key] === undefined) return undefined;
  const raw = message[key];
  return typeof raw === "boolean" ? raw : INVALID_FIELD;
}

function optionalMessageColorScheme(
  message: Record<string, unknown>,
): "light" | "dark" | undefined | typeof INVALID_FIELD {
  if (!("colorScheme" in message) || message["colorScheme"] === undefined) return undefined;
  const raw = message["colorScheme"];
  return raw === "light" || raw === "dark" ? raw : INVALID_FIELD;
}

export type PaneControlAction =
  | "split-h"
  | "split-v"
  | "preview-h"
  | "zoom-pane"
  | "close-pane"
  | "toggle-governed"
  | "refresh-pane";

export type MuxAction2 =
  | { type: "init"; sessionId: string }
  | { type: "hydrate"; state: MuxState }
  | { type: "new-window"; sessionId: string; background?: boolean; title?: string; windowId?: string }
  | { type: "detach-sessions"; sessionIds: readonly string[] }
  | { type: "close-window"; windowId: string }
  | { type: "next-window" }
  | { type: "prev-window" }
  | { type: "last-window" }
  | { type: "rename-window"; windowId: string; name: string }
  | { type: "set-gate-prio"; windowId: string; gate: GateName; on: boolean }
  | { type: "split-h"; leafId: string; sessionId: string; windowId?: string }
  | { type: "split-v"; leafId: string; sessionId: string; windowId?: string }
  | { type: "close-pane"; leafId: string }
  | { type: "focus-pane"; leafId: string }
  | { type: "focus-session"; sessionId: string }
  | { type: "zoom-pane"; leafId: string }
  | { type: "navigate"; dir: "left" | "right" | "up" | "down" }
  | { type: "swap-pane"; leafId: string }
  | { type: "update-title"; leafId: string; title: string }
  | { type: "update-ratio"; nodeId: string; ratio: number }
  | { type: "resize"; leafId: string; dir: "left" | "right" | "up" | "down" }
  | { type: "grid" }
  | { type: "select-window"; index: number }
  | { type: "select-window-by-id"; windowId: string }
  | { type: "prune-dead-sessions"; sessionIds: readonly string[] }
  | { type: "reorder-windows"; sourceWindowId: string; toIndex: number }
  | {
      type: "join-window-as-split";
      sourceWindowId: string;
      targetWindowId: string;
      targetLeafId: string | null;
      direction?: "h" | "v";
      side?: "first" | "second";
    }
  | { type: "break-pane-to-window"; leafId: string; insertIndex?: number; windowId?: string }
  | {
      type: "move-leaf-in-split";
      leafId: string;
      dest: "left" | "right" | "bottom";
    }
  | { type: "rebind-leaf-session"; leafId: string; sessionId: string; windowId?: string }
  | { type: "split-preview"; leafId: string; direction: "h" | "v" }
  | { type: "set-preview-url"; leafId: string; url: string }
  | { type: "open-project-preview"; leafId: string; project: string; direction: "h" };

function reduceNewWindow(
  state: MuxState,
  action: { sessionId: string; background?: boolean; title?: string; windowId?: string },
): MuxState {
  return action.background
    ? newWindowInBackground(state, action.sessionId, action.title, action.windowId)
    : newWindow(state, action.sessionId, action.title, action.windowId);
}

function reduceDetachSessions(state: MuxState, action: MuxAction2): MuxState {
  return action.type === "detach-sessions"
    ? detachSessions(state, new Set(action.sessionIds))
    : state;
}

export function focusMayMoveToTerminal(
  active: { tagName?: string; closest?: (selector: string) => unknown } | null | undefined,
): boolean {
  if (!active) return true;
  if (active.tagName === "BODY") return true;
  return Boolean(active.closest?.('[data-testid="workspace-drawer"]'));
}

type FocusTimerRef = { current: (() => void) | null };

export function cancelScheduledFocus(timerRef: FocusTimerRef): void {
  if (timerRef.current !== null) timerRef.current();
  timerRef.current = null;
}

export function scheduleRestoreFocus(
  timerRef: FocusTimerRef,
  deps: {
    focusBlocked: () => boolean;
    getActive: () => { tagName?: string; closest?: (selector: string) => unknown } | null;
    focusLeaf: () => void;
    delay: number;
  },
): void {
  cancelScheduledFocus(timerRef);
  timerRef.current = after(deps.delay, () => {
    timerRef.current = null;
    if (deps.focusBlocked()) return;
    if (!focusMayMoveToTerminal(deps.getActive())) return;
    deps.focusLeaf();
  });
}

export function refocusLeafIfCurrent(
  state: MuxState | null,
  leafId: string,
  getHandle: (id: string) => { focus(): void } | null | undefined,
  blocked: () => boolean = () => false,
): boolean {
  if (blocked()) return false;
  if (!state || getActiveWindow(state)?.focusedLeafId !== leafId) return false;
  const handle = getHandle(leafId);
  if (!handle) return false;
  handle.focus();
  return true;
}

const NOT_OWNED = Symbol("not-owned");

type OwnedState = MuxState | typeof NOT_OWNED;

function reduceWindowAction(state: MuxState, action: MuxAction2): OwnedState {
  switch (action.type) {
    case "init":         return makeInitialMuxState(action.sessionId);
    case "hydrate":      return action.state;
    case "new-window":   return reduceNewWindow(state, action);
    case "close-window": return closeWindow(state, action.windowId);
    case "next-window":  return nextWindow(state);
    case "prev-window":  return prevWindow(state);
    case "last-window":  return lastWindow(state);
    case "rename-window":return renameWindow(state, action.windowId, action.name);
    case "select-window":  return selectWindowByIndex(state, action.index);
    default: return NOT_OWNED;
  }
}

function reduceWindowOrderAction(state: MuxState, action: MuxAction2): OwnedState {
  switch (action.type) {
    case "select-window-by-id": return selectWindowById(state, action.windowId);
    case "prune-dead-sessions":
      return pruneDeadSessions(state, new Set(action.sessionIds)).state;
    case "reorder-windows":
      return reorderWindows(state, action.sourceWindowId, action.toIndex);
    case "join-window-as-split":
      return moveWindowIntoSplit(
        state,
        action.sourceWindowId,
        action.targetWindowId,
        action.targetLeafId,
        action.direction,
        action.side,
      );
    case "break-pane-to-window":
      return promoteLeafToWindow(state, action.leafId, action.insertIndex, action.windowId);
    case "move-leaf-in-split":
      return moveLeafInSplit(state, action.leafId, action.dest);
    default: return NOT_OWNED;
  }
}

function reducePaneAction(state: MuxState, action: MuxAction2): OwnedState {
  switch (action.type) {
    case "split-h":      return splitPane(state, action.leafId, "h", action.sessionId, action.windowId);
    case "split-v":      return splitPane(state, action.leafId, "v", action.sessionId, action.windowId);
    case "close-pane":   return closePane(state, action.leafId);
    case "focus-pane":   return focusPane(state, action.leafId);
    case "focus-session": return focusSession(state, action.sessionId);
    case "zoom-pane":    return zoomPane(state, action.leafId);
    case "navigate":     return navigatePane(state, action.dir);
    case "swap-pane":    return swapPane(state, action.leafId);
    case "update-title": return updatePaneTitle(state, action.leafId, action.title);
    default: return NOT_OWNED;
  }
}

function reducePaneLayoutAction(state: MuxState, action: MuxAction2): OwnedState {
  switch (action.type) {
    case "update-ratio": return updatePaneRatio(state, action.nodeId, action.ratio);
    case "resize":         return resizePane(state, action.leafId, action.dir);
    case "grid":           return balanceGrid(state);
    case "rebind-leaf-session":
      return rebindLeafSession(state, action.leafId, action.sessionId, action.windowId);
    default: return NOT_OWNED;
  }
}

function changePreviewUrl(state: MuxState, leafId: string, url: string): MuxState {
  const leaf = state.windows.map((w) => findLeaf(w.root, leafId)).find((l) => l != null);
  return leaf && isPreviewLeaf(leaf) && leaf.preview.url !== url ? setPreviewUrl(state, leafId, url) : state;
}

function reducePreviewAction(state: MuxState, action: MuxAction2): OwnedState {
  switch (action.type) {
    case "split-preview": return splitPreview(state, action.leafId, action.direction, "");
    case "set-preview-url": return changePreviewUrl(state, action.leafId, action.url);
    case "open-project-preview": return reduceOpenProjectPreview(state, action);
    default: return NOT_OWNED;
  }
}

function reduceGatePrioAction(state: MuxState, action: MuxAction2): OwnedState {
  return action.type === "set-gate-prio"
    ? setWindowGatePrio(state, action.windowId, action.gate, action.on)
    : NOT_OWNED;
}

const GROUP_REDUCERS: ReadonlyArray<(state: MuxState, action: MuxAction2) => OwnedState> = [
  reduceWindowAction,
  reduceWindowOrderAction,
  reducePaneAction,
  reducePaneLayoutAction,
  reducePreviewAction,
  reduceGatePrioAction,
];

export function muxReducer(state: MuxState, action: MuxAction2): MuxState {
  for (const reduce of GROUP_REDUCERS) {
    const next = reduce(state, action);
    if (next !== NOT_OWNED) return next;
  }
  return reduceDetachSessions(state, action);
}

export interface CreateUserWindowOptions {
  ready: boolean;
  countAllSessions: () => number;
  createSession: () => Promise<string | null | ApiResult<{ id: string }>>;
  dispatch: (action: {type: "new-window"; sessionId: string; windowId?: string}) => void;
  userCreatedSession: () => void;
  refreshFactoryInputs: () => void;
  showSessionCapNotice: (serverText?: string) => void;
  restoreFocus?: () => void;
  onCreateFailed?: (message: string) => void;
  windowLineage?: WindowLineage;
}

function newWindowLineage(ms: MuxState | null): WindowLineage {
  return { sourceId: ms?.activeWindowId, newId: nanoid() };
}

const NO_RESPONSE_MESSAGE =
  "Couldn't create a new window — the terminal backend didn't respond. Try again.";

export function newWindowFailureMessage(result: ApiResult<unknown> | null): string {
  if (result === null || result.kind === "transport") return NO_RESPONSE_MESSAGE;
  if (result.kind === "http") {
    const limited = result.code === "SSG-TERM-0001" ? capLimitCopy(result) : undefined;
    const known = limited ?? (result.code !== undefined ? TERM_ERROR_COPY[result.code] : undefined);
    if (known) {
      const server = result.message ? ` Server: ${result.message}` : "";
      return `${result.code}: ${known.title}. ${known.detail}${server}`;
    }
    if (result.message) return result.message;
    return `Couldn't create a new window — the server answered with error ${result.status}. Try again.`;
  }
  return "Couldn't create a new window — the server sent an unexpected answer. Try again.";
}

type FailedApiResult = Exclude<ApiResult<unknown>, { kind: "success" }>;

function isTermHttpFailure(result: FailedApiResult): boolean {
  return result.kind === "http" && (result.code?.startsWith("SSG-TERM-") ?? false);
}

export function claudeLaunchFailureMessage(result: FailedApiResult, label: string): string {
  if (isTermHttpFailure(result)) {
    return `Couldn't start ${label}: ${newWindowFailureMessage(result)}`;
  }
  return `Couldn't start ${label} — ${claudeErrorMessage(result)}`;
}

export function restoreAllFailureMessage(result: FailedApiResult): string {
  if (result.kind === "http" && (isTermHttpFailure(result) || result.message)) {
    return newWindowFailureMessage(result);
  }
  return restoreAllErrorMessage(result.kind);
}

function resolveCreatedWindow(
  created: string | null | ApiResult<{ id: string }>,
): { id: string | null; result: ApiResult<{ id: string }> | null } {
  const result = created !== null && typeof created === "object" ? created : null;
  const id = typeof created === "string" ? created : result?.data?.id ?? null;
  return { id, result };
}

async function createSplitSession(
  action: "split-h" | "split-v",
  showNotice: (serverText?: string) => void,
  workspaceId: string | undefined,
  windowId: string,
): Promise<string | null> {
  const created = await createSessionEx(undefined, undefined, undefined, undefined, workspaceId, undefined, windowId);
  if (created.kind === "success") return created.data.id;
  showNotice(newWindowFailureMessage(created));
  console.warn(`[ghostmux] ${action}: session create failed`);
  return null;
}

export async function createUserWindowHandler({
  ready,
  countAllSessions,
  createSession,
  dispatch,
  userCreatedSession,
  refreshFactoryInputs,
  showSessionCapNotice,
  restoreFocus,
  onCreateFailed,
  windowLineage,
}: CreateUserWindowOptions): Promise<void> {
  if (!ready) return;
  if (countAllSessions() >= SESSION_CAP) {
    showSessionCapNotice();
    console.warn(`[ghostmux] new-window: session cap (${SESSION_CAP}) reached`);
    return;
  }
  const { id, result } = resolveCreatedWindow(await createSession());
  if (!id && result?.kind === "http" && result.status === WORKSPACE_GONE_STATUS) return;
  if (!id) {
    onCreateFailed?.(newWindowFailureMessage(result));
    console.warn("[ghostmux] new-window: session create failed");
    return;
  }
  dispatch({type: "new-window", sessionId: id, windowId: adoptWindowLineage(windowLineage)});
  userCreatedSession();
  refreshFactoryInputs();
  restoreFocus?.();
}

function omitKey<T>(record: Readonly<Record<string, T>>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

function indexNoticesByWindow(notices: readonly WindowNotice[]): Record<string, WindowNotice> {
  const byWindow: Record<string, WindowNotice> = {};
  for (const notice of notices) byWindow[notice.windowId] = notice;
  return byWindow;
}
interface PaneContextMenuState {
    leafId: string;
    point: { x: number; y: number };
  }

function useConfigState() {

  const [config, setConfig] = useState<TerminalConfig>(loadConfig);
  const configRef = useRef(config);
  useEffect(() => { configRef.current = config; }, [config]);

  const { position: dockPos, dockMenuPoint, setDockMenuPoint, closeDockMenu } =
    useWindowListDock(config.windowListPosition);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const fromPrefs = await fetchFromDaemon();
      if (cancelled) return;
      if (hasStoredConfig()) {
        saveConfig(configRef.current);
        return;
      }
      if (fromPrefs) {
        setConfig(fromPrefs);
        cacheConfigLocally(fromPrefs);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);
  return { closeDockMenu, config, configRef, dockMenuPoint, dockPos, setConfig, setDockMenuPoint };
}

type ConfigStateModel = ReturnType<typeof useConfigState>;

function useConfigHandlers(m: ConfigStateModel) {
  const { config, configRef, setConfig } = m;

  const handleConfigChange = useCallback((cfg: TerminalConfig) => {
    const errors = saveConfig(cfg);
    if (errors.length === 0) setConfig(cfg);
  }, []);

  const handleSetLeader = useCallback((chord: string) => {
    const next = setLeaderChord(configRef.current, chord);
    setConfig(next);
    saveConfig(next);
  }, []);

  const handleSetAction = useCallback((action: KeymapAction, key: string) => {
    const next = setActionChord(configRef.current, action, key);
    setConfig(next);
    saveConfig(next);
  }, []);

  const bg = config.background ?? DEFAULT_BACKGROUND;

  const [desktopHost, setDesktopHost] = useState(() => detectDesktopHost());
  const [desktopHostTranslucent, setDesktopHostTranslucent] = useState(false);
  return { ...m, bg, desktopHost, desktopHostTranslucent, handleConfigChange, handleSetAction, handleSetLeader, setDesktopHost, setDesktopHostTranslucent };
}

type ConfigHandlersModel = ReturnType<typeof useConfigHandlers>;

function useDesktopHostSync(m: ConfigHandlersModel) {
  const { setDesktopHost, setDesktopHostTranslucent } = m;

  useEffect(() => {
    if (typeof window === "undefined" || window.parent === window) return;
    function handleParentMessage(event: MessageEvent) {
      const message = parseDesktopHostMessage(event, window.parent);
      if (message === undefined) return;
      setDesktopHost(message.host);
      setDesktopHostTranslucent(message.translucent === true);
      syncEngineMarker(message.host);
      if (message.colorScheme !== undefined) {
        document.documentElement.style.colorScheme = message.colorScheme;
      }
    }
    window.addEventListener("message", handleParentMessage);
    try {
      window.parent.postMessage({ source: "ssg-terminal", type: "desktop-host-request" }, "*");
    } catch {
    }
    return () => window.removeEventListener("message", handleParentMessage);
  }, []);
  return { ...m };
}

type DesktopHostSyncModel = ReturnType<typeof useDesktopHostSync>;

function useParentGlowRelay(m: DesktopHostSyncModel) {

  useEffect(() => {
    if (typeof window === "undefined" || window.parent === window) return;
    const onTier = (event: MessageEvent) => {
      const tier = parseLivingQualityMessage(event, window.parent);
      if (tier !== undefined) setLivingQualityTier(tier);
    };
    window.addEventListener("message", onTier);
    try {
      window.parent.postMessage({ source: "ssg-terminal", type: "living-quality-request" }, "*");
    } catch {
    }
    return () => {
      window.removeEventListener("message", onTier);
      setLivingQualityTier(null);
    };
  }, []);
  return { ...m };
}

type ParentGlowRelayModel = ReturnType<typeof useParentGlowRelay>;

function useGlassBackground(m: ParentGlowRelayModel) {
  const { bg, config, desktopHost, desktopHostTranslucent, setDesktopHostTranslucent } = m;

  useEffect(() => {
    if (typeof window === "undefined" || window.parent !== window) return;
    let cancelled = false;
    void isDesktopHostTranslucent().then((translucent) => {
      if (!cancelled) setDesktopHostTranslucent(translucent);
    });
    return () => {
      cancelled = true;
    };
  }, []);
  useLayoutEffect(() => {
    setChromeMotionHost(desktopHost);
  }, [desktopHost]);
  useLayoutEffect(() => {
    syncDesktopHostMarker(desktopHost);
  }, [desktopHost]);
  const reducedTransparency = useReducedTransparency();
  const glassActive = isGlassActive({
    host: desktopHost,
    translucent: desktopHostTranslucent,
    reduced: reducedTransparency,
    glassPref: config.glass ?? true,
  });
  const effectiveBg: TerminalBackground =
    glassActive && isSolidBackground(bg) ? { kind: "desktop" } : bg;
  return { ...m, effectiveBg, glassActive };
}

type GlassBackgroundModel = ReturnType<typeof useGlassBackground>;

function useGlassTheme(m: GlassBackgroundModel) {
  const { bg, config, glassActive } = m;

  useLayoutEffect(() => {
    syncGlassMarker(glassActive);
    return () => syncGlassMarker(false);
  }, [glassActive]);

  useEffect(() => {
    const framed = typeof window !== "undefined" && window.parent !== window;
    if (!framed) return;
    const postGlass = (active: boolean) => {
      try {
        window.parent.postMessage({ source: "ssg-terminal", type: "glass", active }, "*");
      } catch {
      }
    };
    postGlass(glassActive);
    return () => postGlass(false);
  }, [glassActive]);

  const prefersDark = usePrefersDark();
  const effectiveThemeName = useMemo(
    () => resolveEffectiveTheme(config.theme, prefersDark),
    [config.theme, prefersDark],
  );
  const htmlPreset = useHtmlPreset();
  const followsPreset = config.theme === "system";
  const effectiveTheme = useMemo(
    () => (followsPreset ? themeForPreset(htmlPreset) : resolveTheme(effectiveThemeName)),
    [followsPreset, htmlPreset, effectiveThemeName],
  );
  const isYouTubePlaylistBg =
    bg.url != null && parseYouTubePlaylistId(bg.url) != null;
  return { ...m, effectiveTheme, effectiveThemeName, isYouTubePlaylistBg };
}

type GlassThemeModel = ReturnType<typeof useGlassTheme>;

function useBootState(m: GlassThemeModel) {
  const { config, configRef, effectiveThemeName, glassActive, isYouTubePlaylistBg, setConfig } = m;

  const termOpacity = isYouTubePlaylistBg
    ? (config.opacity ?? YOUTUBE_PLAYLIST_OPACITY)
    : glassActive
      ? (config.opacity ?? 0.65)
      : effectiveThemeName === "ghostty"
        ? (config.opacity ?? 0.48)
        : 1;

  const handleBackgroundPatch = useCallback((patch: { muted: boolean }) => {
    const current = configRef.current;
    const next = {
      ...current,
      background: {
        ...(current.background ?? DEFAULT_BACKGROUND),
        ...patch,
      },
    };
    setConfig(next);
    saveConfig(next);
  }, []);

  const whichKeyItems = useMemo(() => buildWhichKey(config), [config]);

  const resolverStateRef = useRef<ResolverState>(makeInitialResolverState());

  const [muxState, dispatch] = useReducer(muxReducer, null as unknown as MuxState);
  const pageGlowRef = useRef<HTMLDivElement>(null);
  const paneChromeDndApi = useMemo<PaneChromeDndApi>(
    () => ({
      onDragStart: (leafId, e) => {
        e.dataTransfer.setData(GHOSTMUX_PANE_MIME, leafId);
        e.dataTransfer.effectAllowed = "move";
        pageGlowRef.current?.classList.add("ghostmux-dnd-window");
      },
      onDragEnd: () => {
        pageGlowRef.current?.classList.remove("ghostmux-dnd-window");
      },
    }),
    [],
  );
  const [booting, setBooting] = useState(true);
  const [bootSkeletonTree, setBootSkeletonTree] = useState<PaneTree | null>(null);
  const [bootError, setBootError] = useState<BootErrorKind | null>(null);
  const [bootFailureSeq, setBootFailureSeq] = useState(0);
  const [bootErrorCode, setBootErrorCode] = useState<string | null>(null);
  const [bootErrorLimitCopy, setBootErrorLimitCopy] = useState<ErrorCopy | null>(null);
  const [bootErrorEndpoint, setBootErrorEndpoint] = useState<string | null>(null);
  const [bootErrorStatus, setBootErrorStatus] = useState<number | null>(null);
  const [bootErrorHint, setBootErrorHint] = useState<string | null>(null);
  const bootGenerationRef = useRef(0);
  const bootAbortRef = useRef<AbortController | null>(null);

  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string | null>(
    loadActiveWorkspaceId,
  );

  const [factoryMetricInputs, setFactoryMetricInputs] =
    useState<FactoryMetricInputs>({
      liveSessions: null,
      dormantSessions: null,
      agents: null,
      workspaces: null,
    });
  return { ...m, activeWorkspaceId, bootAbortRef, bootError, bootErrorCode, bootErrorEndpoint, bootErrorHint, bootErrorLimitCopy, bootErrorStatus, bootFailureSeq, bootGenerationRef, bootSkeletonTree, booting, dispatch, factoryMetricInputs, handleBackgroundPatch, muxState, pageGlowRef, paneChromeDndApi, resolverStateRef, setActiveWorkspaceId, setBootError, setBootErrorCode, setBootErrorEndpoint, setBootErrorHint, setBootErrorLimitCopy, setBootErrorStatus, setBootFailureSeq, setBootSkeletonTree, setBooting, setFactoryMetricInputs, termOpacity, whichKeyItems };
}

type BootStateModel = ReturnType<typeof useBootState>;

function useWorkspaceSaveState(m: BootStateModel) {
  const { activeWorkspaceId, booting, dispatch, factoryMetricInputs, muxState, setFactoryMetricInputs } = m;

  const refreshFactoryInputs = useCallback(() => {
    settleFactoryMetricInputs({
      sessions: fetchSessionsEx().then((sessionResult) => {
        if (sessionResult.data === null) return null;
        return {
          liveSessions: sessionResult.data.filter(
            (session) => session.dormant !== true,
          ).length,
          dormantSessions: sessionResult.data.filter(
            (session) => session.dormant === true,
          ).length,
        };
      }),
      agents: fetchRegisteredAgentCount(),
      workspaces: fetchWorkspaceCount(),
    }, (patch) => {
      setFactoryMetricInputs((previous) => ({...previous, ...patch}));
    });
  }, []);

  useEffect(() => {
    void refreshFactoryInputs();
  }, [refreshFactoryInputs]);

  const factoryMetrics = useFactoryMetrics(factoryMetricInputs);
  const metricsAvailable = hasInteractiveMetrics(factoryMetrics);
  const onboarding = useOnboarding(metricsAvailable);

  const muxStateRef = useRef<MuxState | null>(null);
  const activeWorkspaceIdRef = useRef<string | null>(activeWorkspaceId);
  useEffect(() => { muxStateRef.current = muxState; }, [muxState]);
  useEffect(() => { activeWorkspaceIdRef.current = activeWorkspaceId; }, [activeWorkspaceId]);

  const [governedById, setGovernedById] = useState<Record<string, boolean>>({});

  const [restoreCommands, setRestoreCommands] = useState<Map<string, string>>(new Map());

  const sessionsRequestIdRef = useRef(0);
  const lastSessionsProjectionRef = useRef<string | null>(null);

  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  useCompletionSound(sessions);
  const [projectActivity, setProjectActivityState] = useState<ProjectActivity>(NO_PROJECT_ACTIVITY);
  const projectActivityRef = useRef<ProjectActivityState>({ activity: NO_PROJECT_ACTIVITY, goodAt: null, seq: 0 });
  const setProjectActivity = useCallback((next: ProjectActivity | null, fetchSeq: number) => {
    const now = Date.now();
    const state = reduceProjectActivity(
      projectActivityRef.current,
      next === null ? { kind: "failed", now, seq: fetchSeq } : { kind: "good", activity: next, now, seq: fetchSeq },
    );
    projectActivityRef.current = state;
    setProjectActivityState(state.activity);
  }, []);
  const sessionsEpochRef = useRef<string | null>(null);
  const [activeWorkspaceScope, setActiveWorkspaceScope] = useState<BridgeScope>(UNKNOWN_BRIDGE_SCOPE);
  const onUserClose = useCallback(
    (ids: readonly string[]) => noteUserClosedSessions(activeWorkspaceIdRef.current, ids),
    [],
  );
  const {
    adoptBridgeDetail,
    adoptListedBridgeMaps,
    noteManualBridgeAttach,
    noteUserClose,
    forgetUserClose,
    openManualBridgeWindow,
    resolveBridgeMapForSave,
    markSessionsLoaded,
    bridgeMapForUnload,
  } = useBridgeWindows({
    sessions,
    booting,
    muxState,
    muxStateRef,
    dispatch,
    fetchLayout: fetchWorkspace,
    sessionsEpochRef,
    onUserClose,
    activeWorkspaceId,
    activeWorkspaceScope,
  });
  const applyBootSessionRows = useCallback(
    function applyBootSessionRows(
      list: { rows: SessionInfo[]; epoch: string | null; projectActivity?: ProjectActivity },
      requestIdAtStart: number,
    ): void {
      if (sessionsRequestIdRef.current !== requestIdAtStart) return;
      sessionsRequestIdRef.current += 1;
      markSessionsLoaded();
      const activity = list.projectActivity ?? NO_PROJECT_ACTIVITY;
      lastSessionsProjectionRef.current = sessionsProjectionHash(list.rows, activity);
      sessionsEpochRef.current = list.epoch;
      setSessions(list.rows);
      touchPreviewRows();
    },
    [markSessionsLoaded],
  );

  const bootCreatedFreshWorkspaceRef = useRef(false);

  const projectLayoutPresentRef = useRef(false);

  const structuralKey = muxState
    ? JSON.stringify(serializeMux(muxState))
    : null;
  const prevStructuralKeyRef = useRef<string | null>(null);

  const saveTimerRef = useRef<(() => void) | null>(null);
  const savePendingRef = useRef(false);
  const deletedWorkspaceIdRef = useRef<string | null>(null);
  const saveGateRef = useRef<SaveGate>(openSaveGate);
  return { ...m, activeWorkspaceIdRef, setActiveWorkspaceScope, adoptBridgeDetail, adoptListedBridgeMaps, applyBootSessionRows, bootCreatedFreshWorkspaceRef, bridgeMapForUnload, deletedWorkspaceIdRef, factoryMetrics, governedById, lastSessionsProjectionRef, markSessionsLoaded, metricsAvailable, forgetUserClose, muxStateRef, noteManualBridgeAttach, noteUserClose, onboarding, openManualBridgeWindow, prevStructuralKeyRef, projectActivity, projectLayoutPresentRef, refreshFactoryInputs, resolveBridgeMapForSave, restoreCommands, saveGateRef, savePendingRef, saveTimerRef, sessions, sessionsEpochRef, sessionsRequestIdRef, setGovernedById, setProjectActivity, setRestoreCommands, setSessions, structuralKey };
}

type WorkspaceSaveStateModel = ReturnType<typeof useWorkspaceSaveState>;

function useLayoutSave(m: WorkspaceSaveStateModel) {
  const {
    activeWorkspaceIdRef,
    deletedWorkspaceIdRef,
    muxStateRef,
    projectLayoutPresentRef,
    refreshFactoryInputs,
    resolveBridgeMapForSave,
  } = m;

  const saveLayoutNow = useCallback(
    async function saveLayoutNow(wsId: string, ms: MuxState, name?: string): Promise<boolean> {
      if (deletedWorkspaceIdRef.current === wsId) return false;
      const bridgeMap = await resolveBridgeMapForSave(wsId);
      if (deletedWorkspaceIdRef.current === wsId) return false;
      const target = activeWorkspaceIdRef.current === wsId ? (muxStateRef.current ?? ms) : ms;
      const put = () => putWorkspace(wsId, withBridgeAuto(serializeMux(target), bridgeMap), serverSessionIds(target), name);
      const saved = await saveAndForgetClosed(wsId, target, put);
      void refreshFactoryInputs();
      if (projectLayoutPresentRef.current) {
        void putProjectLayout(wsId);
      }
      return saved;
    },
    [resolveBridgeMapForSave, refreshFactoryInputs],
  );
  return { ...m, saveLayoutNow };
}

type LayoutSaveModel = ReturnType<typeof useLayoutSave>;

function useLayoutFlush(m: LayoutSaveModel) {
  const { activeWorkspaceIdRef, muxStateRef, saveLayoutNow, savePendingRef, saveTimerRef } = m;

  const flushPendingLayoutSave = useCallback(async function flushPendingLayoutSave(): Promise<void> {
    if (!savePendingRef.current) return;
    savePendingRef.current = false;
    if (saveTimerRef.current !== null) {
      saveTimerRef.current();
      saveTimerRef.current = null;
    }
    const wsId = activeWorkspaceIdRef.current;
    const ms = muxStateRef.current;
    if (!wsId || !ms) return;
    await saveLayoutNow(wsId, ms);
  }, [saveLayoutNow]);
  return { ...m, flushPendingLayoutSave };
}

type LayoutFlushModel = ReturnType<typeof useLayoutFlush>;

function useStructuralSave(m: LayoutFlushModel) {
  const {
    activeWorkspaceIdRef,
    muxState,
    muxStateRef,
    prevStructuralKeyRef,
    saveGateRef,
    saveLayoutNow,
    savePendingRef,
    saveTimerRef,
    structuralKey,
  } = m;

  useEffect(() => {
    if (!muxState || !structuralKey) return;
    if (structuralKey === prevStructuralKeyRef.current) return;
    prevStructuralKeyRef.current = structuralKey;

    if (saveTimerRef.current !== null) saveTimerRef.current();
    savePendingRef.current = true;
    saveTimerRef.current = after(750, () => {
      saveTimerRef.current = null;
      const wsId = activeWorkspaceIdRef.current;
      const ms = muxStateRef.current;
      if (!wsId || !ms) {
        savePendingRef.current = false;
        return;
      }
      void saveDebounced({ pendingRef: savePendingRef, timerRef: saveTimerRef, gateRef: saveGateRef }, wsId, () => saveLayoutNow(wsId, ms));
    });

    return () => {
      if (saveTimerRef.current !== null) saveTimerRef.current();
    };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [structuralKey, saveLayoutNow]);
  return { ...m };
}

type StructuralSaveModel = ReturnType<typeof useStructuralSave>;

function unloadWorkspacePut(
  wsId: string,
  ms: MuxState,
  bridgeMapForUnload: () => Parameters<typeof withBridgeAuto>[1],
): () => Promise<boolean> {
  const sessionIds = serverSessionIds(ms);
  const baseRev = knownWorkspaceRev(wsId);
  return () =>
    fetch(`/api/terminal/workspaces/${encodeURIComponent(wsId)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({
        layout: withBridgeAuto(serializeMux(ms), bridgeMapForUnload()),
        sessionIds,
        ...(baseRev === undefined ? {} : { baseRev }),
      }),
      keepalive: true,
    }).then(async (resp) => {
      if (!resp.ok) return false;
      await noteRevFromSaveAnswer(wsId, resp);
      return true;
    });
}

function unloadProjectLayoutPut(wsId: string): void {
  void fetch("/api/terminal/layout/project", {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    body: JSON.stringify({ workspace_id: wsId }),
    keepalive: true,
  }).catch(() => { });
}

function useUnloadFlush(m: StructuralSaveModel) {
  const {
    activeWorkspaceIdRef,
    bridgeMapForUnload,
    deletedWorkspaceIdRef,
    muxStateRef,
    projectLayoutPresentRef,
  } = m;

  useEffect(() => {
    const flushWorkspaceOnUnload = () => {
      const wsId = activeWorkspaceIdRef.current;
      const ms = muxStateRef.current;
      if (!wsId || !ms || wsId === deletedWorkspaceIdRef.current) return;
      const put = unloadWorkspacePut(wsId, ms, bridgeMapForUnload);
      try {
        void saveAndForgetClosed(wsId, ms, put);
        if (projectLayoutPresentRef.current) unloadProjectLayoutPut(wsId);
      } catch { }
    };

    const onPageHide = () => flushWorkspaceOnUnload();
    const onVisibilityChange = () => {
      if (document.visibilityState === "hidden") flushWorkspaceOnUnload();
    };

    window.addEventListener("pagehide", onPageHide);
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => {
      window.removeEventListener("pagehide", onPageHide);
      document.removeEventListener("visibilitychange", onVisibilityChange);
    };
  }, []);
  return { ...m };
}

type UnloadFlushModel = ReturnType<typeof useUnloadFlush>;

function useBootRunRef(m: UnloadFlushModel) {

  const bootRunRef = useRef<(() => void) | null>(null);
  return { ...m, bootRunRef };
}

type BootRunRefModel = ReturnType<typeof useBootRunRef>;

type BootDeps = Pick<
  BootRunRefModel,
  | "activeWorkspaceIdRef"
  | "adoptBridgeDetail"
  | "adoptListedBridgeMaps"
  | "applyBootSessionRows"
  | "bootCreatedFreshWorkspaceRef"
  | "dispatch"
  | "openManualBridgeWindow"
  | "refreshFactoryInputs"
  | "sessionsRequestIdRef"
  | "setActiveWorkspaceId"
  | "setBootError"
  | "setBootErrorCode"
  | "setBootErrorEndpoint"
  | "setBootErrorHint"
  | "setBootErrorLimitCopy"
  | "setBootErrorStatus"
  | "setBootFailureSeq"
  | "setBootSkeletonTree"
  | "setBooting"
  | "setFactoryMetricInputs"
  | "setGovernedById"
  | "setProjectActivity"
  | "setRestoreCommands"
>;

interface BootRun {
  d: BootDeps;
  signal: AbortSignal;
  current: () => boolean;
  applyBootError: (result: ApiResult<unknown>, endpoint: string) => void;
}

interface BootStart {
  storedWsId: string | null;
  workspaceListPromise: Promise<WorkspaceListResponse>;
  layoutPromise: ReturnType<typeof fetchWorkspaceEx> | null;
  liveSessions: SessionInfo[];
  liveIds: Set<string>;
  deepLink: ReturnType<typeof resolveSessionDeepLink>;
}

function setBootErrorFields(d: BootDeps, result: ApiResult<unknown>, endpoint: string): void {
  d.setBootError(classifyApiResult(result));
  d.setBootFailureSeq((n) => n + 1);
  d.setBootErrorCode(result.kind === "http" ? result.code ?? null : null);
  d.setBootErrorLimitCopy(bootLimitCopy(result));
  d.setBootErrorEndpoint(endpoint);
  d.setBootErrorStatus(result.status);
  d.setBootErrorHint(result.kind === "http" ? result.hint ?? null : null);
}

async function bootSequence(b: BootRun) {
  const { d, current } = b;
  const { setBooting, setBootError, setBootFailureSeq } = d;
  try {
    await bootFetchSessions(b);
  } catch (err) {
    if (!current()) return;
    console.error("[SigmaShake Terminal] boot() failed unexpectedly", err);
    setBooting(false);
    setBootError("unknown");
    setBootFailureSeq((n) => n + 1);
  }
}

async function bootFetchSessions(b: BootRun) {
  const { d, signal, current, applyBootError } = b;
  const {
    adoptListedBridgeMaps,
    applyBootSessionRows,
    sessionsRequestIdRef,
    setBooting,
    setBootSkeletonTree,
    setFactoryMetricInputs,
    setProjectActivity,
  } = d;
  const storedWsId = loadActiveWorkspaceId();
  const fetchSeq = nextSessionFetchSeq();
  const sessionsPromise = fetchSessionsWithRev(signal);
  const workspaceListPromise = fetchWorkspacesEx();
  const layoutPromise = storedWsId ? fetchWorkspaceEx(storedWsId, signal) : null;
  void layoutPromise?.then(
    (r) => { if (current()) setBootSkeletonTree(skeletonTreeOf(r.data?.layout)); },
    () => undefined,
  );
  adoptListedBridgeMaps(workspaceListPromise);
  const requestIdAtBootFetch = sessionsRequestIdRef.current;
  const sessionsResult = await sessionsPromise;
  if (!current()) return;
  if (sessionsResult.data === null) {
    setBooting(false);
    setProjectActivity(null, fetchSeq);
    applyBootError(sessionsResult, "GET /api/terminal/sessions");
    return;
  }
  setProjectActivity(sessionsResult.data.projectActivity, fetchSeq);
  const liveSessions = sessionsResult.data.rows;
  applyBootSessionRows(sessionsResult.data, requestIdAtBootFetch);
  setFactoryMetricInputs((previous) => ({
    ...previous,
    ...countSessions(withoutPreviewOf(liveSessions)),
  }));
  const liveIds = new Set(liveSessions.map((s) => s.id));

  const deepLink = resolveSessionDeepLink(
    new URLSearchParams(window.location.search).get("session"),
    liveIds,
  );
  await bootRestoreWorkspace(b, {
    storedWsId,
    workspaceListPromise,
    layoutPromise,
    liveSessions,
    liveIds,
    deepLink,
  });
}

async function bootRestoreWorkspace(b: BootRun, start: BootStart) {
  const { current } = b;
  const { storedWsId, workspaceListPromise } = start;
  let wsId = storedWsId;
  let serverWorkspaceList: WorkspaceListResponse | null = null;
  if (!wsId) {
    serverWorkspaceList = await workspaceListPromise;
    if (!current()) return;
    wsId = resolveBootWorkspaceId({
      localActiveId: null,
      serverActiveId: serverWorkspaceList.activeWorkspaceId ?? null,
    });
  }

  if (wsId) {
    await bootReadSavedWorkspace(b, start, wsId);
    return;
  }
  await bootCreateSession(b, start, wsId);
}

function savedWorkspaceRequest(start: BootStart, wsId: string, signal: AbortSignal) {
  return start.layoutPromise ?? fetchWorkspaceEx(wsId, signal);
}

function forgetStoredWorkspace(wsId: string): void {
  console.warn(
    `[SigmaShake Terminal] Stored workspace id "${wsId}" returned 404 from server; ` +
    `creating a fresh workspace.`,
  );
  try { localStorage.removeItem(ACTIVE_WS_KEY); } catch { }
}

function hydrateSavedLayout(ws: { layout?: unknown }, wsId: string, liveIds: Set<string>): MuxState | null {
  let hydrated: MuxState | null = null;
  try {
    hydrated = hydrateWorkspaceMux(ws.layout, liveIds);
  } catch (err) {
    console.warn(
      `[SigmaShake Terminal] Workspace "${wsId}" layout failed to hydrate ` +
      `(malformed persisted layout); starting a fresh session in the same workspace.`,
      err,
    );
  }
  return hydrated;
}

function bootOpenHydrated(b: BootRun, start: BootStart, wsId: string, hydrated: MuxState): void {
  const { d } = b;
  const {
    activeWorkspaceIdRef,
    bootCreatedFreshWorkspaceRef,
    dispatch,
    openManualBridgeWindow,
    setActiveWorkspaceId,
    setBooting,
    setRestoreCommands,
  } = d;
  const { liveSessions, deepLink } = start;
  setRestoreCommands(restoreCommandMap(liveSessions));
  setActiveWorkspaceId(wsId);
  saveActiveWorkspaceId(wsId);
  activeWorkspaceIdRef.current = wsId;
  bootCreatedFreshWorkspaceRef.current = false;
  dispatch({ type: "hydrate", state: hydrated });
  void activateOnServer(wsId);
  if (deepLink.attach && deepLink.sessionId) {
    openManualBridgeWindow(deepLink.sessionId, liveSessions);
  }
  setBooting(false);
}

async function bootReadSavedWorkspace(b: BootRun, start: BootStart, wsIdIn: string) {
  const { d, signal, current, applyBootError } = b;
  const { adoptBridgeDetail, setBooting } = d;
  const { liveIds } = start;
  let wsId: string | null = wsIdIn;
  const wsResult = await savedWorkspaceRequest(start, wsIdIn, signal);
  if (!current()) return;
  adoptBridgeDetail(wsResult.data);
  noteWorkspaceRev(wsIdIn, wsResult.data?.rev);
  if (wsResult.status === 404) {
    forgetStoredWorkspace(wsIdIn);
    wsId = null;
  } else if (wsResult.data?.layout) {
    const hydrated = hydrateSavedLayout(wsResult.data, wsIdIn, liveIds);
    if (hydrated) {
      bootOpenHydrated(b, start, wsIdIn, hydrated);
      return;
    }
    console.warn(
      `[SigmaShake Terminal] Workspace "${wsIdIn}" layout could not be hydrated ` +
      `(no live session ids matched); starting a fresh session in the same workspace.`,
    );
  } else if (wsResult.data === null) {
    setBooting(false);
    applyBootError(wsResult, `GET /api/terminal/workspaces/${wsId}`);
    return;
  }
  await bootCreateSession(b, start, wsId);
}

async function bootCreateSession(b: BootRun, start: BootStart, wsIdIn: string | null) {
  const { signal, current } = b;
  const createRequestStartedAt = Date.now();
  const createResult = await createSessionEx(undefined, signal);
  if (!current()) return;
  const created = await bootResolveCreated(b, start, createRequestStartedAt, createResult);
  if (created === null) return;
  await bootAttachSession(b, start, wsIdIn, created.id, created.governed);
}

function createdFields(
  row: { id?: string; governed?: boolean } | null | undefined,
): { id: string | null; governed: boolean } {
  return { id: row?.id ?? null, governed: row?.governed ?? true };
}

async function bootResolveCreated(
  b: BootRun,
  start: BootStart,
  createRequestStartedAt: number,
  createResult: Awaited<ReturnType<typeof createSessionEx>>,
): Promise<{ id: string; governed: boolean } | null> {
  const { d, applyBootError } = b;
  const { setBooting } = d;
  let { id, governed: resolvedGoverned } = createdFields(createResult.data);
  if (id === null && createResult.status === null) {
    const recovered = await bootRecoverTimedOutCreate(b, start, createRequestStartedAt);
    if (recovered === null) return null;
    id = recovered.id;
    resolvedGoverned = recovered.governed;
  }
  if (id === null) {
    setBooting(false);
    applyBootError(createResult, "POST /api/terminal/sessions");
    return null;
  }
  return { id, governed: resolvedGoverned };
}

async function bootRecoverTimedOutCreate(
  b: BootRun,
  start: BootStart,
  createRequestStartedAt: number,
): Promise<{ id: string | null; governed: boolean } | null> {
  const { d, signal, current, applyBootError } = b;
  const { setBooting } = d;
  const { liveIds } = start;
  const CLOCK_SKEW_ALLOWANCE_MS = 2000;
  const retryList = await fetchSessionsEx(signal);
  if (!current()) return null;
  const candidates = sessionsCreatedSince(
    retryList.data ?? [],
    liveIds,
    createRequestStartedAt - CLOCK_SKEW_ALLOWANCE_MS,
  );
  if (candidates.length === 1) {
    return createdFields(candidates[0]);
  }
  const retryCreate = await createSessionEx(undefined, signal);
  if (!current()) return null;
  const { id, governed } = createdFields(retryCreate.data);
  if (id === null) {
    setBooting(false);
    applyBootError(retryCreate, "POST /api/terminal/sessions (retry)");
    return null;
  }
  return { id, governed };
}

async function bootAttachSession(
  b: BootRun,
  start: BootStart,
  wsIdIn: string | null,
  id: string,
  resolvedGoverned: boolean,
) {
  const { d, signal, current, applyBootError } = b;
  const {
    activeWorkspaceIdRef,
    bootCreatedFreshWorkspaceRef,
    dispatch,
    openManualBridgeWindow,
    refreshFactoryInputs,
    setActiveWorkspaceId,
    setBooting,
    setGovernedById,
  } = d;
  const { liveSessions, deepLink } = start;
  let wsId = wsIdIn;
  setGovernedById((m) => ({ ...m, [id as string]: resolvedGoverned }));
  if (!wsId) {
    const first = await resolveFirstBootWorkspace({
      fetchList: fetchWorkspacesEx,
      createDefault: () => postWorkspaceEx("default", signal, { activate: true }),
      current,
    });
    if (first.kind === "stale") return;
    if (first.kind === "failed") {
      setBooting(false);
      applyBootError(first.result, "POST /api/terminal/workspaces");
      return;
    }
    wsId = first.wsId;
  }
  setActiveWorkspaceId(wsId);
  saveActiveWorkspaceId(wsId);
  activeWorkspaceIdRef.current = wsId;
  bootCreatedFreshWorkspaceRef.current = true;
  dispatch({ type: "init", sessionId: id });
  if (deepLink.attach && deepLink.sessionId && deepLink.sessionId !== id) {
    openManualBridgeWindow(deepLink.sessionId, liveSessions);
  }
  setBooting(false);
  void refreshFactoryInputs();
}

function useBootEffect(m: BootRunRefModel) {
  const {
    activeWorkspaceIdRef,
    adoptBridgeDetail,
    adoptListedBridgeMaps,
    applyBootSessionRows,
    bootAbortRef,
    bootCreatedFreshWorkspaceRef,
    bootGenerationRef,
    bootRunRef,
    dispatch,
    openManualBridgeWindow,
    refreshFactoryInputs,
    sessionsRequestIdRef,
    setActiveWorkspaceId,
    setBootError,
    setBootErrorCode,
    setBootErrorEndpoint,
    setBootErrorHint,
    setBootErrorLimitCopy,
    setBootErrorStatus,
    setBootFailureSeq,
    setBootSkeletonTree,
    setBooting,
    setFactoryMetricInputs,
    setGovernedById,
    setProjectActivity,
    setRestoreCommands,
  } = m;

  useEffect(() => {
    function runBoot() {
      const myGeneration = ++bootGenerationRef.current;
      bootAbortRef.current?.abort();
      const controller = new AbortController();
      bootAbortRef.current = controller;
      const { signal } = controller;
      const current = () => myGeneration === bootGenerationRef.current;

      termTimings.boot();
      setBooting(true);
      setBootError(null);
      setBootErrorCode(null);
      setBootErrorLimitCopy(null);
      setBootErrorEndpoint(null);
      setBootErrorStatus(null);
      setBootErrorHint(null);

      const deps: BootDeps = {
        activeWorkspaceIdRef,
        adoptBridgeDetail,
        adoptListedBridgeMaps,
        applyBootSessionRows,
        bootCreatedFreshWorkspaceRef,
        dispatch,
        openManualBridgeWindow,
        refreshFactoryInputs,
        sessionsRequestIdRef,
        setActiveWorkspaceId,
        setBootError,
        setBootErrorCode,
        setBootErrorEndpoint,
        setBootErrorHint,
        setBootErrorLimitCopy,
        setBootErrorStatus,
        setBootFailureSeq,
        setBootSkeletonTree,
        setBooting,
        setFactoryMetricInputs,
        setGovernedById,
        setProjectActivity,
        setRestoreCommands,
      };
      const applyBootError = (result: ApiResult<unknown>, endpoint: string) =>
        setBootErrorFields(deps, result, endpoint);
      void bootSequence({ d: deps, signal, current, applyBootError });
    }

    bootRunRef.current = runBoot;
    runBoot();
    return () => {
      bootGenerationRef.current++;
      bootAbortRef.current?.abort();
    };
  }, [
    refreshFactoryInputs,
    adoptBridgeDetail,
    adoptListedBridgeMaps,
    openManualBridgeWindow,
    applyBootSessionRows,
  ]);
  return { ...m };
}

type BootEffectModel = ReturnType<typeof useBootEffect>;

function useBootRetryAndChooser(m: BootEffectModel) {
  const {
    activeWorkspaceId,
    activeWorkspaceIdRef,
    adoptBridgeDetail,
    bootError,
    bootFailureSeq,
    bootRunRef,
    booting,
    deletedWorkspaceIdRef,
    dispatch,
    muxState,
    muxStateRef,
    setActiveWorkspaceId,
    setRestoreCommands,
  } = m;

  const runBootAttempt = useCallback(() => {
    bootRunRef.current?.();
  }, []);
  const [manualRetrySeq, setManualRetrySeq] = useState(0);
  const retryBoot = useCallback(() => {
    setManualRetrySeq((seq) => seq + 1);
    bootRunRef.current?.();
  }, []);
  const bootRetryAt = useBootAutoRetry({
    bootError,
    booting,
    failureSeq: bootFailureSeq,
    manualRetrySeq,
    retry: runBootAttempt,
  });

  const [showSessionList, setShowSessionList] = useState(false);
  const [chooserMode, setChooserMode] = useState<"sessions" | "tree" | "find">("sessions");
  const showSessionListRef = useRef(false);
  const chooserModeRef = useRef<"sessions" | "tree" | "find">("sessions");
  useEffect(() => { showSessionListRef.current = showSessionList; }, [showSessionList]);
  useEffect(() => { chooserModeRef.current = chooserMode; }, [chooserMode]);
  const [sessionListLoading, setSessionListLoading] = useState(false);
  const [liveAgentById, setLiveAgentById] = useState<Record<string, string>>({});


  const [claudeStateById, setClaudeStateById] = useState<Record<string, ClaudeSessionState>>({});


  const [showWorkspaceLoader, setShowWorkspaceLoader] = useState(false);

  const [showHosts, setShowHosts] = useState(false);
  const showHostsRef = useRef(false);
  useEffect(() => { showHostsRef.current = showHosts; }, [showHosts]);

  const [showLimits, setShowLimits] = useState(false);
  const showLimitsRef = useRef(false);
  useEffect(() => { showLimitsRef.current = showLimits; }, [showLimits]);
  const [settingsInitialTab, setSettingsInitialTab] = useState<SettingsCategoryId | undefined>(undefined);

  const [localHost, setLocalHost] = useState<LocalHostInfo | null>(null);
  useEffect(() => {
    let cancelled = false;
    void fetchLocalHost().then((result) => {
      if (!cancelled && result.kind === "success") setLocalHost(result.data);
    });
    return () => { cancelled = true; };
  }, []);

  const layoutNoticeState = useTimedNotice();
  const showLayoutNotice = layoutNoticeState.show;
  const importLayoutInputRef = useRef<HTMLInputElement | null>(null);

  const ownDeleteMarks = useMemo(
    () => makeOwnDeleteMarks(deletedWorkspaceIdRef, (id) => id === activeWorkspaceIdRef.current),
    [],
  );
  const ownDeleteNotices = useMemo(() => makeOwnDeleteNotices(), []);
  const fetchWorkspacesSettled = useCallback(async () => {
    const list = await fetchWorkspaces();
    ownDeleteMarks.settle(list);
    return list;
  }, [ownDeleteMarks]);

  const serverWorkspaceList = useWorkspaceList(fetchWorkspacesSettled, activeWorkspaceId);
  const refreshWorkspaces = serverWorkspaceList.refresh;
  const { setActiveWorkspaceScope } = m;
  useEffect(() => {
    const row = serverWorkspaceList.workspaces.find((w) => w.id === activeWorkspaceId);
    setActiveWorkspaceScope({ id: activeWorkspaceId, dir: row?.dir ?? "", known: row !== undefined });
  }, [serverWorkspaceList.workspaces, activeWorkspaceId, setActiveWorkspaceScope]);
  const activeWindowCount = muxState ? muxState.windows.length : null;
  const shownWorkspaces = useMemo(
    () => withLiveWindowCount(serverWorkspaceList.workspaces, activeWorkspaceId, activeWindowCount),
    [serverWorkspaceList.workspaces, activeWorkspaceId, activeWindowCount],
  );
  const workspaceList = { ...serverWorkspaceList, workspaces: shownWorkspaces };

  const activateWorkspace = useCallback((id: string) => {
    activeWorkspaceIdRef.current = id;
    setActiveWorkspaceId(id);
    saveActiveWorkspaceId(id);
  }, []);
  const adoptSwitchedWorkspace = useCallback(
    (id: string, hydrated: MuxState, liveSessions: readonly SessionInfo[], workspace: WorkspaceDetail) => {
      activateWorkspace(id);
      applyAdoptedLayout({ adoptBridgeDetail, setRestoreCommands, muxStateRef, dispatch }, id, hydrated, liveSessions, workspace);
      void activateOnServer(id);
    },
    [adoptBridgeDetail, activateWorkspace],
  );
  return { ...m, activateWorkspace, adoptSwitchedWorkspace, bootRetryAt, chooserMode, chooserModeRef, claudeStateById, fetchWorkspacesSettled, importLayoutInputRef, layoutNoticeState, liveAgentById, localHost, ownDeleteMarks, ownDeleteNotices, refreshWorkspaces, retryBoot, sessionListLoading, setChooserMode, setClaudeStateById, setLiveAgentById, setSessionListLoading, setSettingsInitialTab, setShowHosts, setShowLimits, setShowSessionList, setShowWorkspaceLoader, settingsInitialTab, showHosts, showHostsRef, showLayoutNotice, showLimits, showLimitsRef, showSessionList, showSessionListRef, showWorkspaceLoader, workspaceList };
}

type BootRetryAndChooserModel = ReturnType<typeof useBootRetryAndChooser>;

function useWorkspaceSwitchFlow(m: BootRetryAndChooserModel) {
  const {
    activateWorkspace,
    activeWorkspaceIdRef,
    adoptBridgeDetail,
    adoptSwitchedWorkspace,
    deletedWorkspaceIdRef,
    dispatch,
    fetchWorkspacesSettled,
    flushPendingLayoutSave,
    muxStateRef,
    ownDeleteNotices,
    prevStructuralKeyRef,
    refreshFactoryInputs,
    refreshWorkspaces,
    saveGateRef,
    saveLayoutNow,
    savePendingRef,
    saveTimerRef,
    setGovernedById,
    setRestoreCommands,
    showLayoutNotice,
    workspaceList,
  } = m;

  const clearWorkspaceLayout = useMemo(() => makeClearLayout(dispatch, muxStateRef), []);

  const startFreshWindow = useMemo(
    () =>
      makeStartFresh<MuxState>({
        create: (wsId, requestId) => createSessionEx(undefined, undefined, undefined, undefined, wsId, requestId),
        cancel: cancelCreateSession,
        noteGoverned: (id, governed) => setGovernedById((m) => ({ ...m, [id]: governed })),
        stateOf: makeInitialMuxState,
        refusalText: freshRefusalText,
      }),
    [],
  );
  const switchReads = useMemo(() => ({ ...WORKSPACE_SWITCH_READS, startFresh: startFreshWindow }), [startFreshWindow]);
  const endFreshSession = useCallback((id: string) => {
    void endFreshWithRetry(id, {
      kill: killSession,
      wait: (ms) => sleepFor(ms),
      warn: (message) => console.warn(message),
    });
  }, []);
  const showFreshWorkspace = useCallback((id: string, state: MuxState) => {
    activateWorkspace(id);
    muxStateRef.current = state;
    dispatch({ type: "hydrate", state });
  }, [activateWorkspace]);
  const activeWorkspaceDeleted = useCallback(
    () => isActiveWorkspaceDeleted(deletedWorkspaceIdRef, activeWorkspaceIdRef),
    [],
  );

  const { switchFromChromeHosted, switchFromChromeStatus, switchFromChromeDetailed, switchFromChrome, switchesInFlightRef, switchFailedRef, createWorkspace } = useWorkspaceSwitching({
    reads: switchReads,
    adopt: adoptSwitchedWorkspace,
    activate: activateWorkspace,
    clearLayout: clearWorkspaceLayout,
    activeDeleted: activeWorkspaceDeleted,
    showFresh: showFreshWorkspace,
    endFresh: endFreshSession,
    createRequest: postActiveWorkspace,
    muxStateRef,
    flushPendingLayoutSave,
    refreshWorkspaces,
    refreshFactoryInputs,
    showNotice: showLayoutNotice,
  });

  const workspacesRef = useRef(workspaceList.workspaces);
  workspacesRef.current = workspaceList.workspaces;
  const reclaimActiveWorkspaceLayout = useCallback(
    (wsId: string): Promise<boolean> =>
      reclaimActiveWorkspace({
        isActive: () => activeWorkspaceIdRef.current === wsId,
        getMux: () => muxStateRef.current,
        fetchLiveSessionIds: async () => {
          const result = await fetchSessionsEx();
          if (result.kind !== "success") return null;
          return new Set(result.data.filter((s) => s.dormant !== true).map((s) => s.id));
        },
        save: async () => {
          const ms = muxStateRef.current;
          return ms ? saveLayoutNow(wsId, ms, workspaceNameById(workspacesRef.current, wsId) ?? "default") : false;
        },
      }),
    [saveLayoutNow],
  );

  useWorkspaceSync({
    reclaimActive: reclaimActiveWorkspaceLayout,
    activeWorkspaceIdRef,
    deletedWorkspaceIdRef,
    saveTimerRef,
    savePendingRef,
    fetchList: fetchWorkspacesSettled,
    refreshWorkspaces,
    switchFromChrome,
    switchesInFlightRef,
    switchFailedRef,
    saveGateRef,
    workspaceNameOf: (id) => workspaceNameById(workspaceList.workspaces, id),
    ownDeleteNotices,
    showNotice: showLayoutNotice,
  });

  const adoptRemoteLayoutNow = useCallback(
    (id: string, detail: LayoutDetail): Promise<boolean> =>
      adoptRemoteLayout<MuxState, SessionInfo>(
        {
          fetchSessions: fetchSessionsEx,
          hydrate: hydrateMux,
          adopt: (wsId, state, adopted, live) =>
            adoptRemoteState(
              { adoptBridgeDetail, setRestoreCommands, muxStateRef, dispatch, saveTimerRef, savePendingRef, prevStructuralKeyRef },
              wsId,
              state,
              live,
              adopted,
            ),
        },
        id,
        detail,
      ),
    [adoptBridgeDetail, setRestoreCommands, dispatch],
  );
  const fetchActiveDetail = useCallback(async (id: string): Promise<LayoutDetail | null> => (await fetchWorkspaceEx(id)).data, []);
  useLayoutRevSync({
    activeWorkspaceIdRef,
    saveTimerRef,
    savePendingRef,
    fetchDetail: fetchActiveDetail,
    adopt: adoptRemoteLayoutNow,
  });
  return { ...m, createWorkspace, switchFromChrome, switchFromChromeDetailed, switchFromChromeHosted, switchFromChromeStatus };
}

type WorkspaceSwitchFlowModel = ReturnType<typeof useWorkspaceSwitchFlow>;

function useWorkspaceManageDeps(m: WorkspaceSwitchFlowModel) {
  const { activeWorkspaceIdRef, muxStateRef, ownDeleteMarks, ownDeleteNotices, saveLayoutNow } = m;

  const workspaceManageDeps = useMemo(
    () => ({
      fetchSource: fetchRenameSource,
      putNamed: putWorkspaceNamed,
      remove: markOwnDelete({ remove: deleteWorkspaceRequest }, ownDeleteMarks, ownDeleteNotices).remove,
      saveActive: async (wsId: string, name: string): Promise<boolean> => {
        const ms = muxStateRef.current;
        return ms ? saveLayoutNow(wsId, ms, name) : false;
      },
      restoreActive: async (): Promise<void> => {
        const wsId = activeWorkspaceIdRef.current;
        const ms = muxStateRef.current;
        if (wsId && ms) await saveLayoutNow(wsId, ms);
      },
    }),
    [saveLayoutNow, ownDeleteMarks, ownDeleteNotices],
  );
  return { ...m, workspaceManageDeps };
}

type WorkspaceManageDepsModel = ReturnType<typeof useWorkspaceManageDeps>;

function useLayoutImportExport(m: WorkspaceManageDepsModel) {
  const {
    activeWorkspaceIdRef,
    bootCreatedFreshWorkspaceRef,
    bootError,
    bootGenerationRef,
    booting,
    localHost,
    muxStateRef,
    projectLayoutPresentRef,
    refreshFactoryInputs,
    refreshWorkspaces,
    showLayoutNotice,
    switchFromChrome,
  } = m;

  const handleExportToProjectFile = useCallback(async () => {
    const wsId = activeWorkspaceIdRef.current;
    if (!wsId) return;
    const result = await putProjectLayout(wsId);
    if (result.kind !== "success") {
      showLayoutNotice("Couldn't export layout to the project file — try again.");
      return;
    }
    projectLayoutPresentRef.current = true;
    showLayoutNotice("Exported layout to .sigmashake/terminal-layout.json", "info");
  }, [showLayoutNotice]);

  const handleDownloadLayoutJson = useCallback(async () => {
    const wsId = activeWorkspaceIdRef.current;
    if (!wsId) return;
    const result = await fetchExportLayout(wsId);
    if (result.kind !== "success") {
      showLayoutNotice("Couldn't download the layout — try again.");
      return;
    }
    const blob = new Blob([JSON.stringify(result.data, null, 2)], {
      type: "application/json",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${result.data.name || "terminal-layout"}.json`;
    a.click();
    URL.revokeObjectURL(url);
  }, [showLayoutNotice]);

  const handleImportLayoutFile = useWorkspaceLayoutImport({
    switchFromChrome,
    refreshFactoryInputs,
    refreshWorkspaces,
    showNotice: showLayoutNotice,
    localHost,
  });

  const handleApplyProjectLayout = useWorkspaceProjectLayout({
    booting,
    bootError,
    bootGenerationRef,
    bootCreatedFreshWorkspaceRef,
    muxStateRef,
    activeWorkspaceIdRef,
    projectLayoutPresentRef,
    switchFromChrome,
    showNotice: showLayoutNotice,
    localHost,
  });
  return { ...m, handleApplyProjectLayout, handleDownloadLayoutJson, handleExportToProjectFile, handleImportLayoutFile };
}

type LayoutImportExportModel = ReturnType<typeof useLayoutImportExport>;

function useSessionRows(m: LayoutImportExportModel) {
  const {
    lastSessionsProjectionRef,
    markSessionsLoaded,
    sessionsEpochRef,
    setClaudeStateById,
    setSessions,
  } = m;

  const applySessionRows = useCallback(function applySessionRows(
    rows: SessionInfo[],
    epoch: string | null,
    activity: ProjectActivity = NO_PROJECT_ACTIVITY,
  ): void {
    markSessionsLoaded();
    lastSessionsProjectionRef.current = sessionsProjectionHash(rows, activity);
    sessionsEpochRef.current = epoch;
    setSessions(rows);
    touchPreviewRows();
    const nextClaude = claudeStateFromSessions(rows);
    setClaudeStateById((prev) => (sameClaudeStateMap(prev, nextClaude) ? prev : nextClaude));
  }, [markSessionsLoaded]);
  const latestRefreshIdRef = useRef(0);
  return { ...m, applySessionRows, latestRefreshIdRef };
}

type SessionRowsModel = ReturnType<typeof useSessionRows>;

const CLAUDE_STATE_URL = "/api/terminal/claude-state";
const CLAUDE_LOOP_POLL_MS = 15_000;
const CLAUDE_LOOP_GRACE_MS = 45_000;
const NO_CLAUDE_LOOPS: Readonly<Record<string, ClaudeLoop>> = Object.freeze({});

export async function fetchClaudeStateRaw(): Promise<unknown> {
  const res = await fetch(CLAUDE_STATE_URL, { headers: { ...csrfHeaders() } });
  if (res.status === 404) return { enabled: false };
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

const claudeLoopStore = createPollingStore<Readonly<Record<string, ClaudeLoop>>>({
  ...browserDeps,
  gate: afterFirstPaneUsable,
  fetchRaw: fetchClaudeStateRaw,
  parse: parseClaudeLoops,
  unavailable: NO_CLAUDE_LOOPS,
  intervalMs: CLAUDE_LOOP_POLL_MS,
  graceMs: CLAUDE_LOOP_GRACE_MS,
  equals: structurallyEqual,
});

function useClaudeLoops(): Readonly<Record<string, ClaudeLoop>> {
  return useSyncExternalStore(
    claudeLoopStore.subscribe,
    claudeLoopStore.getSnapshot,
    () => NO_CLAUDE_LOOPS,
  );
}

function useSessionRefresh(m: SessionRowsModel) {
  const { applySessionRows, latestRefreshIdRef, sessionsRequestIdRef, setProjectActivity, setSessionListLoading } = m;

  const refreshSessions = useCallback(() => {
    const requestId = ++sessionsRequestIdRef.current;
    latestRefreshIdRef.current = requestId;
    claudeLoopStore.refresh();
    setSessionListLoading(true);
    const fetchSeq = nextSessionFetchSeq();
    void (async () => {
      try {
        const result = await fetchSessionsWithRev();
        setProjectActivity(result.kind === "success" ? result.data.projectActivity : null, fetchSeq);
        if (requestId !== sessionsRequestIdRef.current) return;
        if (result.kind === "success") {
          applySessionRows(result.data.rows, result.data.epoch, result.data.projectActivity);
        }
      } finally {
        if (
          shouldClearSessionListLoading({
            requestId,
            requestIdNow: sessionsRequestIdRef.current,
            latestRefreshId: latestRefreshIdRef.current,
          })
        ) {
          setSessionListLoading(false);
        }
      }
    })();
  }, [applySessionRows, setProjectActivity]);
  const lastSessionsRevRef = useRef<number | null>(null);
  const lastSessionsEpochRef = useRef<string | null>(null);
  return { ...m, lastSessionsEpochRef, lastSessionsRevRef, refreshSessions };
}

type SessionRefreshModel = ReturnType<typeof useSessionRefresh>;

function usePolledSessions(m: SessionRefreshModel) {
  const {
    applySessionRows,
    lastSessionsEpochRef,
    lastSessionsProjectionRef,
    lastSessionsRevRef,
    refreshSessions,
    sessionsRequestIdRef,
    setSessionListLoading,
    showSessionList,
  } = m;

  const applyPolledSessions = useCallback(
    function applyPolledSessions(
      polled: {
        rows: SessionInfo[];
        rev: number | null;
        epoch: string | null;
        projectActivity?: ProjectActivity;
      },
      requestIdAtStart: number,
    ): void {
      const activity = polled.projectActivity ?? NO_PROJECT_ACTIVITY;
      const projection = sessionsProjectionHash(polled.rows, activity);
      const apply = shouldApplyPolledSessions({
        rev: polled.rev,
        appliedRev: lastSessionsRevRef.current,
        epoch: polled.epoch,
        appliedEpoch: lastSessionsEpochRef.current,
        projection,
        appliedProjection: lastSessionsProjectionRef.current,
        requestIdAtStart,
        requestIdNow: sessionsRequestIdRef.current,
      });
      if (!apply) return;
      sessionsRequestIdRef.current += 1;
      setSessionListLoading(false);
      applySessionRows(polled.rows, polled.epoch, activity);
      lastSessionsEpochRef.current = polled.epoch;
      lastSessionsRevRef.current = polled.rev;
      lastSessionsProjectionRef.current = projection;
    },
    [applySessionRows],
  );

  useEffect(() => {
    if (showSessionList) refreshSessions();
  }, [showSessionList, refreshSessions]);
  return { ...m, applyPolledSessions };
}

type PolledSessionsModel = ReturnType<typeof usePolledSessions>;

function useLiveAgentPoll(m: PolledSessionsModel) {
  const {
    applyPolledSessions,
    sessionsRequestIdRef,
    setClaudeStateById,
    setGovernedById,
    setLiveAgentById,
    setProjectActivity,
  } = m;

  useEffect(() => {
    let cancelled = false;
    let controller: AbortController | null = null;

    const poll = () => {
      controller?.abort();
      controller = new AbortController();
      const signal = controller.signal;
      const requestIdAtStart = sessionsRequestIdRef.current;
      const fetchSeq = nextSessionFetchSeq();
      fetchSessionsWithRev(signal).then((result) => {
        if (cancelled || signal.aborted) return;
        applyLiveAgentPoll(result, requestIdAtStart, {
          applyPolledSessions,
          setLiveAgentById,
          setGovernedById,
          setClaudeStateById,
          setProjectActivity: (next) => setProjectActivity(next, fetchSeq),
        });
      });
    };

    const { start, stop } = makePollToggle(poll);

    if (document.visibilityState === "visible") start();
    const onVisibilityChange = () => {
      if (document.visibilityState === "visible") {
        stop();
        start();
      } else stop();
    };
    document.addEventListener("visibilitychange", onVisibilityChange);

    return () => {
      cancelled = true;
      controller?.abort();
      stop();
      document.removeEventListener("visibilitychange", onVisibilityChange);
    };
  }, [applyPolledSessions, setProjectActivity]);
  return { ...m };
}

type LiveAgentPollModel = ReturnType<typeof useLiveAgentPoll>;

type LiveAgentPollDeps = Pick<
  PolledSessionsModel,
  "applyPolledSessions" | "setClaudeStateById" | "setGovernedById" | "setLiveAgentById"
> & {
  setProjectActivity: (next: ProjectActivity | null) => void;
};

function applyLiveAgentPoll(
  result: Awaited<ReturnType<typeof fetchSessionsWithRev>>,
  requestIdAtStart: number,
  d: LiveAgentPollDeps,
): void {
  const { applyPolledSessions, setLiveAgentById, setGovernedById, setClaudeStateById, setProjectActivity } = d;
  setProjectActivity(result.kind === "success" ? result.data.projectActivity : null);
  if (result.kind !== "success") return;
  const rows = result.data.rows;
  applyPolledSessions(result.data, requestIdAtStart);
  const next: Record<string, string> = {};
  const nextGoverned: Record<string, boolean> = {};
  for (const s of rows) {
    const agentId = sessionAgentOf(s);
    if (agentId) next[s.id] = agentId;
    nextGoverned[s.id] = s.governed ?? true;
  }
  setLiveAgentById((prev) => (sameRecord(prev, next) ? prev : next));
  setGovernedById((prev) => (sameRecord(prev, nextGoverned) ? prev : nextGoverned));
  const nextClaude = claudeStateFromSessions(rows);
  setClaudeStateById((prev) => (sameClaudeStateMap(prev, nextClaude) ? prev : nextClaude));
}

function makePollToggle(poll: () => void): { start: () => void; stop: () => void } {
  let intervalId: ReturnType<typeof setInterval> | null = null;
  const start = () => {
    if (intervalId !== null) return;
    poll();
    intervalId = setInterval(poll, LIVE_AGENT_POLL_INTERVAL_MS);
  };
  const stop = () => {
    if (intervalId !== null) {
      clearInterval(intervalId);
      intervalId = null;
    }
  };
  return { start, stop };
}

function useRestoreBannerState(m: LiveAgentPollModel) {
  const { sessions } = m;

  const RESTORE_BANNER_DISMISS_STORAGE_KEY = "sigmashake.terminal.restoreBannerDismissedKey";
  const interruptedSessions = useMemo(
    () => interruptedAgentSessions(sessions),
    [sessions],
  );
  const restoreKey = useMemo(() => restoreDismissKey(sessions), [sessions]);
  const [restoreBannerDismissedKey, setRestoreBannerDismissedKey] = useState<string | null>(
    () => restoreBannerStateReadDismissedKey(RESTORE_BANNER_DISMISS_STORAGE_KEY),
  );
  const [restoreAllBusy, setRestoreAllBusy] = useState(false);
  const [restoreFailedIds, setRestoreFailedIds] = useState<string[] | null>(null);
  const [restoreAllError, setRestoreAllError] = useState<string | null>(null);
  const [autoRestoreError, setAutoRestoreError] = useState<string | null>(null);

  const { autoRestore, restoreSweeping, restoreSweepKey, setAutoRestore, setRestoreSweeping } =
    useRestoreBannerStatePolicy(restoreKey, interruptedSessions);

  const restoreNotice = useTimedNotice();
  const restoreMode = restoreNoticeMode({
    autoRestore,
    sweeping: sweepFlagForKey(restoreSweeping, restoreSweepKey, restoreKey),
    dormantCount: interruptedSessions.length,
    failedCount: (restoreFailedIds?.length ?? 0) + (restoreAllError !== null ? 1 : 0),
  });
  useRestoreBannerStateNotice(restoreMode, restoreSweeping, interruptedSessions, restoreNotice.show);

  useRestoreBannerStateSweepRefresh(restoreSweeping, m.refreshSessions);

  const showRestoreBanner =
    restoreMode === "banner" && restoreKey !== restoreBannerDismissedKey;
  return { ...m, RESTORE_BANNER_DISMISS_STORAGE_KEY, autoRestore, autoRestoreError, interruptedSessions, restoreAllBusy, restoreAllError, restoreFailedIds, restoreKey, restoreNotice, setAutoRestore, setAutoRestoreError, setRestoreAllBusy, setRestoreAllError, setRestoreBannerDismissedKey, setRestoreFailedIds, setRestoreSweeping, showRestoreBanner };
}

function restoreBannerStateReadDismissedKey(storageKey: string): string | null {
  try {
    return readSessionItem(storageKey);
  } catch {
    return null;
  }
}

function useRestoreBannerStatePolicy(restoreKey: string, interruptedSessions: readonly unknown[]) {
  const [autoRestore, setAutoRestore] = useState<boolean | null>(null);

  const [restoreSweeping, setRestoreSweeping] = useState<boolean | null>(null);
  const [restoreSweepKey, setRestoreSweepKey] = useState<string | null>(null);
  const restoreKeyRef = useRef(restoreKey);
  restoreKeyRef.current = restoreKey;
  const restorePolicyAliveRef = useRef(true);
  const restorePolicyTimerRef = useRef<(() => void) | null>(null);
  const readRestorePolicy = useCallback((setPolicy: boolean) => {
    void fetchRestorePolicyEx().then((result) => {
      if (!restorePolicyAliveRef.current) return;
      setRestoreSweepKey(restoreKeyRef.current);
      if (restorePolicyTimerRef.current !== null) restorePolicyTimerRef.current();
      restorePolicyTimerRef.current = null;
      if (result.kind !== "success") {
        setRestoreSweeping(false);
        return;
      }
      if (setPolicy) setAutoRestore(result.data.autoRestore);
      const sweeping = result.data.sweeping === true;
      setRestoreSweeping(sweeping);
      if (sweeping) {
        restorePolicyTimerRef.current = after(RESTORE_SWEEP_POLL_MS, () => readRestorePolicy(false));
      }
    });
  }, []);
  useRestoreBannerStatePolicyMount(readRestorePolicy, restorePolicyAliveRef, restorePolicyTimerRef);
  useRestoreBannerStatePolicyRekey(restoreKey, interruptedSessions, readRestorePolicy);
  return { autoRestore, restoreSweeping, restoreSweepKey, setAutoRestore, setRestoreSweeping };
}

function useRestoreBannerStatePolicyMount(
  readRestorePolicy: (setPolicy: boolean) => void,
  restorePolicyAliveRef: { current: boolean },
  restorePolicyTimerRef: { current: (() => void) | null },
) {
  useEffect(() => {
    restorePolicyAliveRef.current = true;
    const cancelGate = afterFirstPaneUsable(() => readRestorePolicy(true));
    return () => {
      cancelGate();
      restorePolicyAliveRef.current = false;
      if (restorePolicyTimerRef.current !== null) restorePolicyTimerRef.current();
      restorePolicyTimerRef.current = null;
    };
  }, [readRestorePolicy]);
}

function useRestoreBannerStatePolicyRekey(
  restoreKey: string,
  interruptedSessions: readonly unknown[],
  readRestorePolicy: (setPolicy: boolean) => void,
) {
  const restorePolicyKeyRef = useRef(restoreKey);
  useEffect(() => {
    if (restorePolicyKeyRef.current === restoreKey) return;
    restorePolicyKeyRef.current = restoreKey;
    if (interruptedSessions.length > 0) readRestorePolicy(true);
  }, [restoreKey, interruptedSessions.length, readRestorePolicy]);
}

function useRestoreBannerStateNotice(
  restoreMode: ReturnType<typeof restoreNoticeMode>,
  restoreSweeping: boolean | null,
  interruptedSessions: readonly unknown[],
  restoreNoticeShow: ReturnType<typeof useTimedNotice>["show"],
) {
  const restoreNoticeShownRef = useRef(false);
  useEffect(() => {
    if (restoreSweeping === false) {
      restoreNoticeShownRef.current = false;
      return;
    }
    if (restoreMode !== "notice" || restoreNoticeShownRef.current) return;
    restoreNoticeShownRef.current = true;
    restoreNoticeShow(restoreNoticeCopy(interruptedSessions.length), "info");
  }, [restoreMode, restoreSweeping, interruptedSessions.length, restoreNoticeShow]);
}

function useRestoreBannerStateSweepRefresh(
  restoreSweeping: boolean | null,
  refreshSessions: LiveAgentPollModel["refreshSessions"],
) {
  const prevSweepingRef = useRef<boolean | null>(null);
  useEffect(() => {
    const prev = prevSweepingRef.current;
    prevSweepingRef.current = restoreSweeping;
    if (prev === true && restoreSweeping === false) refreshSessions();
  }, [restoreSweeping, refreshSessions]);
}

type RestoreBannerStateModel = ReturnType<typeof useRestoreBannerState>;

function useRestoreBannerActions(m: RestoreBannerStateModel) {
  const {
    RESTORE_BANNER_DISMISS_STORAGE_KEY,
    refreshSessions,
    restoreKey,
    setRestoreAllBusy,
    setRestoreAllError,
    setRestoreBannerDismissedKey,
    setRestoreFailedIds,
  } = m;

  const handleRestoreAllSessions = useCallback(() => {
    setRestoreAllBusy(true);
    setRestoreFailedIds(null);
    setRestoreAllError(null);
    void postRestoreAllEx().then((result) => {
      if (result.kind === "success") {
        const summary = summarizeRestore(result.data);
        setRestoreFailedIds(summary.failed.length > 0 ? summary.failed.map((f) => f.id) : null);
      } else {
        setRestoreAllError(restoreAllFailureMessage(result));
      }
      setRestoreAllBusy(false);
      refreshSessions();
    });
  }, [refreshSessions]);

  const handleDismissRestoreBanner = useCallback(() => {
    try {
      writeSessionItem(RESTORE_BANNER_DISMISS_STORAGE_KEY, restoreKey);
    } catch { }
    setRestoreBannerDismissedKey(restoreKey);
  }, [restoreKey]);
  return { ...m, handleDismissRestoreBanner, handleRestoreAllSessions };
}

type RestoreBannerActionsModel = ReturnType<typeof useRestoreBannerActions>;

function useDetailPaneState(m: RestoreBannerActionsModel) {
  const { autoRestore, dockMenuPoint, onboarding, setAutoRestore, setAutoRestoreError, setRestoreSweeping } = m;

  const handleToggleAutoRestore = useCallback((next: boolean) => {
    const previous = autoRestore;
    setAutoRestore(next);
    if (!next) setRestoreSweeping(false);
    setAutoRestoreError(null);
    void putRestorePolicyEx(next).then((result) => {
      if (result.kind !== "success") {
        setAutoRestore(previous);
        setAutoRestoreError("Could not update auto-restore setting");
      }
    });
  }, [autoRestore]);

  const [showSettings, setShowSettings] = useState(false);

  const [showHelp, setShowHelp] = useState(false);

  const [showCommandPalette, setShowCommandPalette] = useState(false);
  const showCommandPaletteRef = useRef(false);
  useEffect(() => {
    showCommandPaletteRef.current = showCommandPalette;
  }, [showCommandPalette]);

  const [overflowMenuOpen, setOverflowMenuOpen] = useState(false);
  const [overflowAnchorRect, setOverflowAnchorRect] = useState<AnchorRect | null>(
    null,
  );
  const [leaderPopoverOpen, setLeaderPopoverOpen] = useState(false);
  const [paneContextMenu, setPaneContextMenu] = useState<PaneContextMenuState | null>(null);
  const paneContextMenuOpenRef = useRef(false);
  useEffect(() => {
    paneContextMenuOpenRef.current = anyMenuOpen(paneContextMenu, dockMenuPoint);
  }, [paneContextMenu, dockMenuPoint]);

  const handleHelpActivation = useCallback(() => {
    onboarding.helpActivated();
    setShowHelp(true);
  }, [
    onboarding.helpActivated,
  ]);

  const terminalRefs = useRef<Map<string, TerminalHandle | null>>(new Map());
  const getTermHandle = useCallback(
    (leafId: string): TerminalHandle | null => terminalRefs.current.get(leafId) ?? null,
    [],
  );

  const [detailOpen, setDetailOpen] = useState<boolean>(() => readDetailOpen(browserStorage()));
  const sidebarWidth = useSidebarWidth(detailOpen);
  const narrowViewport = useNarrowViewport();
  const sidePanes = useSidePanes(m.dockPos, sidebarWidth);
  const dockPos = sidePanes.active ? sidePanes.sessionsSide : m.dockPos;
  useEffect(() => {
    writeDetailOpen(browserStorage(), detailOpen);
  }, [detailOpen]);
  const detailSyncedRef = useRef<boolean>(detailOpen);
  useEffect(() => {
    if (detailSyncedRef.current === detailOpen) return;
    detailSyncedRef.current = detailOpen;
    postUiPrefChange({ pref: "detailOpen", value: detailOpen });
  }, [detailOpen]);
  const applySidebarFromParent = sidebarWidth.applyFromParent;
  const applySidePanesFromParent = sidePanes.applyFromParent;
  return { ...m, dockPos, applySidePanesFromParent, sidePanes, applySidebarFromParent, detailOpen, detailSyncedRef, getTermHandle, handleHelpActivation, handleToggleAutoRestore, leaderPopoverOpen, narrowViewport, overflowAnchorRect, overflowMenuOpen, paneContextMenu, paneContextMenuOpenRef, setDetailOpen, setLeaderPopoverOpen, setOverflowAnchorRect, setOverflowMenuOpen, setPaneContextMenu, setShowCommandPalette, setShowHelp, setShowSettings, showCommandPalette, showCommandPaletteRef, showHelp, showSettings, sidebarWidth, terminalRefs };
}

type DetailPaneStateModel = ReturnType<typeof useDetailPaneState>;

function useDrawerAndMenuState(m: DetailPaneStateModel) {
  const { applySidebarFromParent, applySidePanesFromParent, detailSyncedRef, getTermHandle, muxState, setDetailOpen } = m;

  useEffect(() => {
    if (typeof window === "undefined" || window.parent === window) return;
    function handleUiPrefsMessage(event: MessageEvent) {
      const prefs = parseUiPrefsMessage(event, window.parent);
      if (prefs === null) return;
      applySidebarFromParent(prefs.sidebarWidthPx);
      applySidePanesFromParent(prefs.sidePanes);
      if (prefs.detailOpen !== null) {
        detailSyncedRef.current = prefs.detailOpen;
        setDetailOpen(prefs.detailOpen);
      }
    }
    window.addEventListener("message", handleUiPrefsMessage);
    requestUiPrefs();
    return () => window.removeEventListener("message", handleUiPrefsMessage);
  }, [applySidebarFromParent, applySidePanesFromParent]);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [channelMenuOpen, setChannelMenuOpen] = useState(false);
  const [channelMenuAnchor, setChannelMenuAnchor] = useState<AnchorRect | null>(
    null,
  );

  const paneSnapshot = usePaneSnapshot(muxState, getTermHandle);
  return { ...m, channelMenuAnchor, channelMenuOpen, drawerOpen, paneSnapshot, setChannelMenuAnchor, setChannelMenuOpen, setDrawerOpen };
}

type DrawerAndMenuStateModel = ReturnType<typeof useDrawerAndMenuState>;

function useShellUiChannel(m: DrawerAndMenuStateModel) {
  const {
    getTermHandle,
    handleHelpActivation,
    muxStateRef,
    setLeaderPopoverOpen,
    setOverflowAnchorRect,
    setOverflowMenuOpen,
    setShowCommandPalette,
    terminalRefs,
  } = m;

  useEffect(() => {
    function handleShellUiMessage(event: MessageEvent) {
      const attachPath = parseAttachPathMessage(event, window.parent);
      if (attachPath !== null) {
        const targetLeafId = attachPathTargetLeafId(getActiveWindow(muxStateRef.current));
        if (targetLeafId === undefined) return;
        getTermHandle(targetLeafId)?.sendInput(`${attachPath} `);
        return;
      }
      const action = parseShellUiMessage(event, window.parent);
      if (!action) return;
      runShellUiAction(action, event, {
        handleHelpActivation,
        setLeaderPopoverOpen,
        setOverflowAnchorRect,
        setOverflowMenuOpen,
        setShowCommandPalette,
        terminalRefs,
      });
    }
    window.addEventListener("message", handleShellUiMessage);
    return () => window.removeEventListener("message", handleShellUiMessage);
  }, [handleHelpActivation, getTermHandle]);
  return { ...m };
}

type ShellUiChannelModel = ReturnType<typeof useShellUiChannel>;

type ShellUiDeps = Pick<
  DrawerAndMenuStateModel,
  | "handleHelpActivation"
  | "setLeaderPopoverOpen"
  | "setOverflowAnchorRect"
  | "setOverflowMenuOpen"
  | "setShowCommandPalette"
  | "terminalRefs"
>;

function runShellUiAction(
  action: NonNullable<ReturnType<typeof parseShellUiMessage>>,
  event: MessageEvent,
  d: ShellUiDeps,
): void {
  const {
    handleHelpActivation,
    setLeaderPopoverOpen,
    setOverflowAnchorRect,
    setOverflowMenuOpen,
    setShowCommandPalette,
    terminalRefs,
  } = d;
  switch (action) {
    case "help":
      handleHelpActivation();
      break;
    case "command-palette":
      setShowCommandPalette(true);
      break;
    case "overflow":
      setOverflowAnchorRect(parseShellUiAnchorRect(event, window.parent));
      setOverflowMenuOpen(true);
      break;
    case "leader":
      setLeaderPopoverOpen(true);
      break;
    case "redraw": {
      for (const handle of terminalRefs.current.values()) {
        handle?.redraw();
      }
      break;
    }
  }
}

function useWindowSwitchRedraw(m: ShellUiChannelModel) {
  const { muxState, terminalRefs } = m;

  useEffect(() => {
    const windowId = muxState?.activeWindowId;
    if (!windowId) return;
    let outerRaf = 0;
    let innerRaf = 0;
    outerRaf = requestAnimationFrame(() => {
      innerRaf = requestAnimationFrame(() => {
        for (const handle of terminalRefs.current.values()) {
          handle?.redraw();
        }
      });
    });
    return () => {
      cancelAnimationFrame(outerRaf);
      cancelAnimationFrame(innerRaf);
    };
  }, [muxState?.activeWindowId]);
  return { ...m };
}

type WindowSwitchRedrawModel = ReturnType<typeof useWindowSwitchRedraw>;

function saveScrollAnchorsOnHide(
  event: PageTransitionEvent,
  state: MuxState | null,
  handles: Map<string, TerminalHandle | null>,
): void {
  const leaves = (state?.windows ?? [])
    .flatMap((w) => allLeaves(w.root))
    .map((leaf) => ({
      id: leaf.id,
      sessionId: leaf.sessionId,
      readOnly: leaf.preview !== undefined || leaf.sessionMissing === true,
    }));
  saveAnchorsOnPageHide(event, leaves, (id) => handles.get(id) ?? null, Date.now());
}

function useOverlayOwnership(m: WindowSwitchRedrawModel) {
  const { muxStateRef, onboarding, showHelp, terminalRefs } = m;

  useEffect(() => {
    const redrawMounted = () => {
      for (const handle of terminalRefs.current.values()) {
        handle?.redraw();
      }
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === "visible") redrawMounted();
    };
    const onPageShow = () => {
      redrawMounted();
    };
    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("pageshow", onPageShow);
    return () => {
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("pageshow", onPageShow);
    };
  }, []);

  useEffect(() => {
    const saveAnchorsOnHide = (event: PageTransitionEvent) =>
      saveScrollAnchorsOnHide(event, muxStateRef.current, terminalRefs.current);
    window.addEventListener("pagehide", saveAnchorsOnHide);
    return () => window.removeEventListener("pagehide", saveAnchorsOnHide);
  }, []);

  const renameWindowIdRef = useRef<string | null>(null);

  const gettingStartedOpen = !showHelp && onboarding.surface === "getting-started";
  const focusOwnedByOverlayRef = useRef(false);
  const keysOwnedByOverlayRef = useRef(false);
  const gettingStartedOpenRef = useRef(false);
  gettingStartedOpenRef.current = gettingStartedOpen;

  const shellHoldsFocusRef = useRef(false);
  return { ...m, focusOwnedByOverlayRef, gettingStartedOpen, gettingStartedOpenRef, keysOwnedByOverlayRef, renameWindowIdRef, shellHoldsFocusRef };
}

type OverlayOwnershipModel = ReturnType<typeof useOverlayOwnership>;

function useRestoreFocus(m: OverlayOwnershipModel) {
  const {
    focusOwnedByOverlayRef,
    paneContextMenuOpenRef,
    renameWindowIdRef,
    shellHoldsFocusRef,
    showCommandPaletteRef,
    showHostsRef,
    showLimitsRef,
    showSessionListRef,
  } = m;

  useEffect(() => {
    if (typeof window === "undefined" || window.parent === window) return;
    const onHold = (event: MessageEvent) => {
      const held = parseFocusHoldMessage(event, window.parent);
      if (held !== null) shellHoldsFocusRef.current = held;
    };
    window.addEventListener("message", onHold);
    try {
      window.parent.postMessage({ source: "ssg-terminal", type: "focus-hold-request" }, "*");
    } catch {
    }
    return () => {
      window.removeEventListener("message", onHold);
      shellHoldsFocusRef.current = false;
    };
  }, []);
  const focusBlocked = useCallback(
    () =>
      shellHoldsFocusRef.current ||
      showCommandPaletteRef.current ||
      showSessionListRef.current ||
      showHostsRef.current ||
      showLimitsRef.current ||
      paneContextMenuOpenRef.current ||
      renameWindowIdRef.current !== null ||
      focusOwnedByOverlayRef.current,
    [],
  );
  const restoreFocusTimerRef = useRef<(() => void) | null>(null);
  const cancelRestoreFocus = useCallback(() => cancelScheduledFocus(restoreFocusTimerRef), []);
  return { ...m, cancelRestoreFocus, focusBlocked, restoreFocusTimerRef };
}

type RestoreFocusModel = ReturnType<typeof useRestoreFocus>;

function useWorkspaceDrawerHandlers(m: RestoreFocusModel) {
  const {
    activeWorkspaceId,
    cancelRestoreFocus,
    createWorkspace,
    focusBlocked,
    getTermHandle,
    muxStateRef,
    narrowViewport,
    restoreFocusTimerRef,
    setDetailOpen,
    setDrawerOpen,
    setShowWorkspaceLoader,
    switchFromChromeDetailed,
    workspaceList,
  } = m;

  useEffect(() => {
    if (typeof document === "undefined") return;
    document.addEventListener("focusin", cancelRestoreFocus, true);
    document.addEventListener("pointerdown", cancelRestoreFocus, true);
    return () => {
      document.removeEventListener("focusin", cancelRestoreFocus, true);
      document.removeEventListener("pointerdown", cancelRestoreFocus, true);
      cancelRestoreFocus();
    };
  }, [cancelRestoreFocus]);
  const restoreTerminalFocus = useCallback(() => {
    scheduleRestoreFocus(restoreFocusTimerRef, {
      focusBlocked,
      getActive: () => (typeof document === "undefined" ? null : document.activeElement),
      focusLeaf: () => {
        const win = getActiveWindow(muxStateRef.current);
        if (!win) return;
        getTermHandle(win.focusedLeafId)?.focus();
      },
      delay: 20,
    });
  }, [getTermHandle, focusBlocked, cancelRestoreFocus]);

  const {
    createDefaultProps: workspaceCreateDefaultProps,
    narrowHeaderProps: workspaceNarrowHeaderProps,
    openDrawer: openWorkspaceDrawer,
    openCreate: openWorkspaceCreate,
    closeDrawer: closeWorkspaceLoader,
  } = useWorkspaceDrawer({
    workspaces: workspaceList.workspaces,
    activeWorkspaceId,
    narrowViewport,
    setLoaderOpen: setShowWorkspaceLoader,
    setAppDrawerOpen: setDrawerOpen,
    restoreFocus: restoreTerminalFocus,
  });
  const drawerHandlers = makeDrawerHandlers({ switchFromChromeDetailed, createWorkspace, closeDrawer: closeWorkspaceLoader });

  const focusGettingStarted = useCallback(() => {
    after(20, () => {
      document.querySelector<HTMLElement>(".term-gs")?.focus();
    });
  }, []);

  const closeDetail = useCallback(() => {
    setDetailOpen(false);
  }, []);
  return { ...m, closeDetail, closeWorkspaceLoader, drawerHandlers, focusGettingStarted, openWorkspaceCreate, openWorkspaceDrawer, restoreTerminalFocus, workspaceCreateDefaultProps, workspaceNarrowHeaderProps };
}

type WorkspaceDrawerHandlersModel = ReturnType<typeof useWorkspaceDrawerHandlers>;

function useSessionStateMaps(m: WorkspaceDrawerHandlersModel) {
  const { detailOpen, restoreTerminalFocus, setDetailOpen } = m;

  const toggleDetail = useCallback(() => {
    if (!detailOpen) {
      setDetailOpen(true);
      return;
    }
    const active = document.activeElement;
    const focusInside = active instanceof Element && active.closest(".ss-detail") !== null;
    setDetailOpen(false);
    if (focusInside) restoreTerminalFocus();
  }, [detailOpen, restoreTerminalFocus]);

  const [leafStatuses, setLeafStatuses] = useState<Map<string, SocketStatus>>(new Map());
  const handleStatusChange = useCallback((leafId: string, status: SocketStatus) => {
    setLeafStatuses((prev) => setLeafStatus(prev, leafId, status));
  }, []);

  const [sessionStates, setSessionStates] = useState<Record<string, SessionState>>({});

  const handleSessionState = useCallback((sessionId: string, state: SessionState) => {
    setSessionStates((prev) => {
      if (prev[sessionId] === state) return prev;
      return { ...prev, [sessionId]: state };
    });
  }, []);

  const [bellPendingBySessionId, setBellPendingBySessionId] = useState<
    Record<string, boolean>
  >({});
  return { ...m, bellPendingBySessionId, handleSessionState, handleStatusChange, leafStatuses, sessionStates, setBellPendingBySessionId, setSessionStates, toggleDetail };
}

type SessionStateMapsModel = ReturnType<typeof useSessionStateMaps>;

function useBellAndCompletedState(m: SessionStateMapsModel) {
  const { muxStateRef, setBellPendingBySessionId } = m;

  const handleBellPending = useCallback((sessionId: string, pending: boolean) => {
    setBellPendingBySessionId((prev) => {
      const cur = prev[sessionId] ?? false;
      if (cur === pending) return prev;
      if (pending) return { ...prev, [sessionId]: true };
      const next = { ...prev };
      delete next[sessionId];
      return next;
    });
  }, []);

  const [completedWhileUnfocusedBySessionId, setCompletedWhileUnfocusedBySessionId] =
    useDedupedState<Record<string, boolean>>({});

  const resolveFocusedSessionId = useCallback(
    (): string | undefined => focusedSessionIdOf(getActiveWindow(muxStateRef.current)),
    [],
  );
  return { ...m, completedWhileUnfocusedBySessionId, handleBellPending, resolveFocusedSessionId, setCompletedWhileUnfocusedBySessionId };
}

type BellAndCompletedStateModel = ReturnType<typeof useBellAndCompletedState>;

function useCommandCompleted(m: BellAndCompletedStateModel) {
  const { muxState, resolveFocusedSessionId, setCompletedWhileUnfocusedBySessionId } = m;

  const handleCommandCompleted = useCallback((sessionId: string) => {
    if (resolveFocusedSessionId() === sessionId) return;
    setCompletedWhileUnfocusedBySessionId((prev) => {
      if (prev[sessionId] === true) return prev;
      return { ...prev, [sessionId]: true };
    });
  }, [resolveFocusedSessionId]);

  const focusedSessionId = focusedSessionIdOf(muxState ? getActiveWindow(muxState) : undefined);
  const focusedRemote = focusedPaneIsRemote(muxState ? getActiveWindow(muxState) : undefined);
  return { ...m, focusedSessionId, focusedRemote, handleCommandCompleted };
}

type CommandCompletedModel = ReturnType<typeof useCommandCompleted>;

function useQuotaBannerCandidates(m: CommandCompletedModel) {
  const { focusedSessionId, focusedRemote, sessions, setCompletedWhileUnfocusedBySessionId } = m;

  useEffect(() => {
    const message = focusedSessionWire(focusedSessionId, focusedRemote);
    if (message === null || window.parent === window) return;
    try {
      window.parent.postMessage(message, "*");
    } catch {
    }
  }, [focusedSessionId, focusedRemote]);

  useEffect(() => {
    if (focusedSessionId === undefined) return;
    setCompletedWhileUnfocusedBySessionId((prev) => {
      if (prev[focusedSessionId] !== true) return prev;
      const next = { ...prev };
      delete next[focusedSessionId];
      return next;
    });
  }, [focusedSessionId]);

  const QUOTA_BANNER_DISMISS_STORAGE_KEY = "sigmashake.terminal.quotaFailoverDismissedKey";
  const quotaCandidates = useMemo(() => quotaFailoverSessions(sessions), [sessions]);
  return { ...m, QUOTA_BANNER_DISMISS_STORAGE_KEY, quotaCandidates };
}

type QuotaBannerCandidatesModel = ReturnType<typeof useQuotaBannerCandidates>;

function useQuotaBannerTargets(m: QuotaBannerCandidatesModel) {
  const { focusedSessionId, quotaCandidates } = m;

  const quotaBannerSession = useMemo(() => {
    if (quotaCandidates.length === 0) return null;
    if (focusedSessionId) {
      const focused = quotaCandidates.find((s) => s.id === focusedSessionId);
      if (focused) return focused;
    }
    return quotaCandidates[0] ?? null;
  }, [quotaCandidates, focusedSessionId]);
  const quotaPeer = useMemo(
    () => (quotaBannerSession ? pickDefaultPeer(quotaBannerSession) : null),
    [quotaBannerSession],
  );
  const quotaBannerIds = useMemo(
    () => quotaCandidates.map((s) => s.id),
    [quotaCandidates],
  );
  return { ...m, quotaBannerIds, quotaBannerSession, quotaPeer };
}

type QuotaBannerTargetsModel = ReturnType<typeof useQuotaBannerTargets>;

function useQuotaFailoverState(m: QuotaBannerTargetsModel) {
  const { QUOTA_BANNER_DISMISS_STORAGE_KEY, quotaBannerIds, quotaBannerSession, quotaPeer } = m;

  const [quotaBannerDismissedKey, setQuotaBannerDismissedKey] = useState<string | null>(() => {
    try {
      return readSessionItem(QUOTA_BANNER_DISMISS_STORAGE_KEY);
    } catch {
      return null;
    }
  });
  const [quotaFailoverBusy, setQuotaFailoverBusy] = useState(false);
  const [quotaFailoverError, setQuotaFailoverError] = useState<string | null>(null);
  const showQuotaFailoverBanner =
    quotaBannerSession !== null &&
    quotaPeer !== null &&
    quotaDismissKey(quotaBannerIds) !== quotaBannerDismissedKey;
  return { ...m, quotaFailoverBusy, quotaFailoverError, setQuotaBannerDismissedKey, setQuotaFailoverBusy, setQuotaFailoverError, showQuotaFailoverBanner };
}

type QuotaFailoverStateModel = ReturnType<typeof useQuotaFailoverState>;

function useQuotaFailoverConfirm(m: QuotaFailoverStateModel) {
  const { quotaBannerSession, quotaPeer, refreshSessions, setQuotaFailoverBusy, setQuotaFailoverError } = m;

  const handleConfirmQuotaFailover = useCallback(() => {
    if (!quotaBannerSession || !quotaPeer) return;
    setQuotaFailoverBusy(true);
    setQuotaFailoverError(null);
    void failoverSession(quotaBannerSession.id, quotaPeer.id).then((result) => {
      if (result.kind === "success") {
        if (!summarizeFailover(result.data)) {
          setQuotaFailoverError(quotaFailoverErrorMessage("protocol"));
        }
      } else {
        setQuotaFailoverError(quotaFailoverErrorMessage(result.kind));
      }
      setQuotaFailoverBusy(false);
      refreshSessions();
    });
  }, [quotaBannerSession, quotaPeer, refreshSessions]);
  return { ...m, handleConfirmQuotaFailover };
}

type QuotaFailoverConfirmModel = ReturnType<typeof useQuotaFailoverConfirm>;

function useClaudeAccountState(m: QuotaFailoverConfirmModel) {
  const {
    QUOTA_BANNER_DISMISS_STORAGE_KEY,
    claudeStateById,
    overflowMenuOpen,
    quotaBannerIds,
    setQuotaBannerDismissedKey,
  } = m;

  const handleDismissQuotaFailoverBanner = useCallback(() => {
    setQuotaBannerDismissedKey(saveQuotaDismiss(QUOTA_BANNER_DISMISS_STORAGE_KEY, quotaBannerIds));
  }, [quotaBannerIds]);

  const claudeList = useClaudeAccountList(true);
  const { refresh: refreshClaudeList } = claudeList;
  const claudeUsage = useClaudeUsage(true);
  const claudeListed = claudeList.data?.accounts ?? null;
  const claudeAccounts = useMemo(
    () => (claudeListed === null ? null : mergeLiveUsage(claudeListed, claudeUsage.data)),
    [claudeListed, claudeUsage.data],
  );
  useEffect(() => {
    if (overflowMenuOpen) refreshClaudeList();
  }, [overflowMenuOpen, refreshClaudeList]);

  const claudeChipFor = useCallback(
    (sessionId: string) => {
      const st = claudeStateById[sessionId];
      return claudeChipLabel(st?.claudeAccount, claudeAccounts, st?.claudeAccountLabel);
    },
    [claudeStateById, claudeAccounts],
  );

  const [claudeDismissedKeys, setClaudeDismissedKeys] = useState<string[]>(() => {
    try {
      return parseDismissedKeys(readSessionItem(CLAUDE_BANNER_DISMISS_STORAGE_KEY));
    } catch {
      return [];
    }
  });
  const [claudeExpiredKeys, setClaudeExpiredKeys] = useState<string[]>(() => {
    try {
      return parseDismissedKeys(readSessionItem(CLAUDE_BANNER_EXPIRE_STORAGE_KEY));
    } catch {
      return [];
    }
  });
  return { ...m, claudeAccounts, claudeChipFor, claudeDismissedKeys, claudeExpiredKeys, claudeUsage, handleDismissQuotaFailoverBanner, refreshClaudeList, setClaudeDismissedKeys, setClaudeExpiredKeys };
}

type ClaudeAccountStateModel = ReturnType<typeof useClaudeAccountState>;

function useClaudeNoticeActions(m: ClaudeAccountStateModel) {
  const {
    claudeAccounts,
    claudeDismissedKeys,
    claudeExpiredKeys,
    claudeStateById,
    claudeUsage,
    focusedSessionId,
    refreshClaudeList,
    refreshSessions,
    setClaudeDismissedKeys,
    setClaudeExpiredKeys,
  } = m;

  useEffect(() => {
    try {
      writeSessionItem(CLAUDE_BANNER_DISMISS_STORAGE_KEY, JSON.stringify(claudeDismissedKeys));
    } catch { }
  }, [claudeDismissedKeys]);
  useEffect(() => {
    try {
      writeSessionItem(CLAUDE_BANNER_EXPIRE_STORAGE_KEY, JSON.stringify(claudeExpiredKeys));
    } catch { }
  }, [claudeExpiredKeys]);
  const dismissClaudeBanner = useCallback((key: string) => {
    setClaudeDismissedKeys((prev) => appendDismissedKey(prev, key));
  }, []);
  const expireClaudeBanner = useCallback((key: string) => {
    setClaudeExpiredKeys((prev) => appendDismissedKey(prev, key));
  }, [setClaudeExpiredKeys]);

  const claudeNow = useNow(30_000);
  const claudeNext = claudeUsage.next;
  const { data: inference } = useInference();
  const claudeApiTarget = useMemo(() => continueOnApiTarget(inference), [inference]);
  const claudeBannerCtx = useMemo(
    () => ({
      accounts: claudeAccounts,
      focusedSessionId,
      dismissed: new Set(claudeDismissedKeys),
      now: claudeNow,
      next: claudeNext,
      apiTarget: claudeApiTarget,
    }),
    [claudeAccounts, focusedSessionId, claudeDismissedKeys, claudeNow, claudeNext, claudeApiTarget],
  );
  const claudeExhaustedBanner = useMemo(
    () => pickExhaustedBanner(Object.values(claudeStateById), claudeBannerCtx),
    [claudeStateById, claudeBannerCtx],
  );
  const claudeExhaustedKey = claudeExhaustedBanner?.key ?? null;
  const { refresh: refreshClaudeUsage } = claudeUsage;
  useEffect(() => {
    if (claudeExhaustedKey !== null) {
      refreshClaudeList();
      refreshClaudeUsage();
    }
  }, [claudeExhaustedKey, refreshClaudeList, refreshClaudeUsage]);

  const handleCancelClaudeHold = useCallback((notice: WindowNotice) => {
    if (!notice.held) return;
    void cancelSessionClaudeSwitchHold(notice.sessionId).then(() => {
      refreshSessions();
    });
  }, [refreshSessions]);

  const [claudeContinueBusy, setClaudeContinueBusy] = useState<Record<string, boolean>>({});
  const [claudeContinueError, setClaudeContinueError] = useState<Record<string, string>>({});
  return { ...m, claudeBannerCtx, claudeContinueBusy, claudeContinueError, dismissClaudeBanner, expireClaudeBanner, handleCancelClaudeHold, inference, setClaudeContinueBusy, setClaudeContinueError };
}

type ClaudeNoticeActionsModel = ReturnType<typeof useClaudeNoticeActions>;

function useClaudeContinue(m: ClaudeNoticeActionsModel) {
  const { dismissClaudeBanner, refreshSessions, setClaudeContinueBusy, setClaudeContinueError } = m;

  const handleClaudeContinue = useCallback((notice: WindowNotice) => {
    if (!notice.candidate) return;
    const sessionId = notice.sessionId;
    setClaudeContinueBusy((prev) => ({ ...prev, [sessionId]: true }));
    setClaudeContinueError((prev) => omitKey(prev, sessionId));
    void switchSessionClaudeAccount(sessionId, notice.candidate.id).then((result) => {
      if (result.kind === "success") {
        dismissClaudeBanner(notice.key);
      } else {
        const message = claudeErrorMessage(result);
        setClaudeContinueError((prev) => ({ ...prev, [sessionId]: message }));
      }
      setClaudeContinueBusy((prev) => omitKey(prev, sessionId));
      refreshSessions();
    });
  }, [dismissClaudeBanner, refreshSessions]);

  const handleContinueOnApi = useCallback((notice: WindowNotice): Promise<boolean> => {
    const sessionId = notice.sessionId;
    setClaudeContinueBusy((prev) => ({ ...prev, [sessionId]: true }));
    setClaudeContinueError((prev) => omitKey(prev, sessionId));
    return continueOnApi(sessionId, notice.apiOffer?.credentialId)
      .then(
        () => {
          dismissClaudeBanner(notice.key);
          return false;
        },
        (err: unknown) => {
          const message = err instanceof Error ? err.message : "Could not continue on the API.";
          setClaudeContinueError((prev) => ({ ...prev, [sessionId]: message }));
          return isCredentialChanged(err);
        },
      )
      .finally(() => {
        setClaudeContinueBusy((prev) => omitKey(prev, sessionId));
        refreshSessions();
      });
  }, [dismissClaudeBanner, refreshSessions]);
  return { ...m, handleClaudeContinue, handleContinueOnApi };
}

type ClaudeContinueModel = ReturnType<typeof useClaudeContinue>;

function usePrintableKeyAttention(m: ClaudeContinueModel) {
  const { onboarding, resolveFocusedSessionId, setCompletedWhileUnfocusedBySessionId } = m;

  const handlePrintableKeyForAttention = useCallback(() => {
    onboarding.userTypedPrintableKey();
    const sessionId = resolveFocusedSessionId();
    if (sessionId === undefined) return;
    setCompletedWhileUnfocusedBySessionId((prev) => {
      if (prev[sessionId] !== true) return prev;
      const next = { ...prev };
      delete next[sessionId];
      return next;
    });
  }, [resolveFocusedSessionId]);
  return { ...m, handlePrintableKeyForAttention };
}

type PrintableKeyAttentionModel = ReturnType<typeof usePrintableKeyAttention>;

function usePruneClosedSessions(m: PrintableKeyAttentionModel) {
  const { muxState, setBellPendingBySessionId, setCompletedWhileUnfocusedBySessionId, setSessionStates } = m;

  useEffect(() => {
    if (!muxState) return;
    const liveSessionIds = liveSessionIdsOf(muxState);
    setSessionStates((prev) => pruneToLive(prev, liveSessionIds, (state) => state));
    setBellPendingBySessionId((prev) => pruneToLive(prev, liveSessionIds, () => true));
    setCompletedWhileUnfocusedBySessionId((prev) => pruneToLive(prev, liveSessionIds, () => true));
  }, [muxState]);
  return { ...m };
}

type PruneClosedSessionsModel = ReturnType<typeof usePruneClosedSessions>;

function liveSessionIdsOf(muxState: MuxState): Set<string> {
  const liveSessionIds = new Set<string>();
  for (const w of muxState.windows) {
    for (const leaf of allLeaves(w.root)) {
      liveSessionIds.add(leaf.sessionId);
    }
  }
  return liveSessionIds;
}

function pruneToLive<T>(
  prev: Record<string, T>,
  live: ReadonlySet<string>,
  valueOf: (value: T | undefined) => T | undefined,
): Record<string, T> {
  const keys = Object.keys(prev);
  if (keys.every((k) => live.has(k))) return prev;
  const next: Record<string, T> = {};
  for (const k of keys) {
    if (!live.has(k)) continue;
    const value = valueOf(prev[k]);
    if (value !== undefined) next[k] = value;
  }
  return next;
}

function useWindowStates(m: PruneClosedSessionsModel) {
  const { governedById, liveAgentById, muxState, sessionStates, sessions } = m;

  const windowStates: Record<string, SessionState> = {};
  if (muxState) {
    for (const w of muxState.windows) {
      const leaves = allLeaves(w.root);
      const states = leaves
        .map((l) => sessionStates[l.sessionId])
        .filter((s): s is SessionState => s !== undefined);
      windowStates[w.id] = aggregateWindowState(states);
    }
  }

  const sessionAgentById = new Map(sessions.map((s) => [s.id, sessionAgentOf(s)]));

  const governedBySessionId: Record<string, boolean> = {};
  for (const s of sessions) governedBySessionId[s.id] = s.governed ?? true;
  for (const id of Object.keys(governedById)) governedBySessionId[id] = governedById[id] ?? true;
  const windowIsAgentLive = (w: MuxWindow): boolean =>
    allLeaves(w.root).some((leaf) => {
      const agentId = sessionAgentById.get(leaf.sessionId) || liveAgentById[leaf.sessionId];
      return !!agentId && sessionStates[leaf.sessionId] !== "dead";
    });
  const windowsAgentLive: Record<string, boolean> = {};
  return { ...m, governedBySessionId, sessionAgentById, windowIsAgentLive, windowStates, windowsAgentLive };
}

type WindowStatesModel = ReturnType<typeof useWindowStates>;

function useAttentionScan(m: WindowStatesModel) {
  const {
    bellPendingBySessionId,
    completedWhileUnfocusedBySessionId,
    muxState,
    sessionStates,
    windowIsAgentLive,
    windowsAgentLive,
  } = m;

  if (muxState) {
    for (const w of muxState.windows) {
      windowsAgentLive[w.id] = windowIsAgentLive(w);
    }
  }

  const leafNeedsAttention = (leaf: PaneLeaf): boolean => {
    const state = sessionStates[leaf.sessionId];
    if (state === undefined) return false;
    return needsAttention({
      bellPending: bellPendingBySessionId[leaf.sessionId] === true,
      completedWhileUnfocused: completedWhileUnfocusedBySessionId[leaf.sessionId] === true,
      exited: state === "dead",
      wsStatus: "connected",
    });
  };
  const windowsNeedingAttention: Record<string, boolean> = {};
  if (muxState) {
    for (const w of muxState.windows) {
      windowsNeedingAttention[w.id] = windowNeedsAttention(
        allLeaves(w.root).map(leafNeedsAttention),
      );
    }
  }
  const bottomWindow = muxState ? muxState.windows[muxState.windows.length - 1] : undefined;
  return { ...m, bottomWindow, leafNeedsAttention, windowsNeedingAttention };
}

type AttentionScanModel = ReturnType<typeof useAttentionScan>;

function useAttentionReasons(m: AttentionScanModel) {
  const {
    bellPendingBySessionId,
    bottomWindow,
    completedWhileUnfocusedBySessionId,
    leafNeedsAttention,
    sessionStates,
    windowsNeedingAttention,
  } = m;

  const attentionSessionIds: Set<string> = bottomWindow && windowsNeedingAttention[bottomWindow.id]
    ? new Set(
        allLeaves(bottomWindow.root)
          .filter(leafNeedsAttention)
          .map((l) => l.sessionId),
      )
    : new Set<string>();

  const sessionAttentionReason = (sessionId: string): AttentionReason => {
    const state = sessionStates[sessionId];
    if (state === undefined) return "none";
    return attentionReason({
      bellPending: bellPendingBySessionId[sessionId] === true,
      completedWhileUnfocused: completedWhileUnfocusedBySessionId[sessionId] === true,
      exited: state === "dead",
      wsStatus: "connected",
    });
  };
  const leafAttentionReason = (leaf: PaneLeaf): AttentionReason =>
    sessionAttentionReason(leaf.sessionId);
  const attentionReasonBySessionId: Record<string, AttentionReason> =
    bottomWindow && windowsNeedingAttention[bottomWindow.id]
      ? Object.fromEntries(
          allLeaves(bottomWindow.root)
            .filter(leafNeedsAttention)
            .map((l): [string, AttentionReason] => [l.sessionId, leafAttentionReason(l)]),
        )
      : {};
  const windowAttentionReason = (leafReasons: AttentionReason[]): AttentionReason => {
    if (leafReasons.includes("needs-response")) return "needs-response";
    if (leafReasons.includes("finished")) return "finished";
    return "none";
  };
  const windowsAttentionReason: Record<string, AttentionReason> = {};
  return { ...m, attentionReasonBySessionId, attentionSessionIds, leafAttentionReason, sessionAttentionReason, windowAttentionReason, windowsAttentionReason };
}

type AttentionReasonsModel = ReturnType<typeof useAttentionReasons>;

function usePageAttention(m: AttentionReasonsModel) {
  const { leafAttentionReason, muxState, windowAttentionReason, windowsAttentionReason } = m;

  if (muxState) {
    for (const w of muxState.windows) {
      windowsAttentionReason[w.id] = windowAttentionReason(
        allLeaves(w.root).map(leafAttentionReason),
      );
    }
  }
  let pageAttentionReason: AttentionReason = "none";
  if (muxState) {
    for (const w of muxState.windows) {
      const r = windowsAttentionReason[w.id] ?? "none";
      if (r === "needs-response") { pageAttentionReason = "needs-response"; break; }
      if (r === "finished" && pageAttentionReason === "none") pageAttentionReason = "finished";
    }
  }
  return { ...m, pageAttentionReason };
}

type PageAttentionModel = ReturnType<typeof usePageAttention>;

function useNeedsInputWiring(m: PageAttentionModel) {
  const {
    claudeAccounts,
    claudeStateById,
    dispatch,
    focusedSessionId,
    getTermHandle,
    muxState,
    pageAttentionReason,
    restoreTerminalFocus,
    sessionAttentionReason,
  } = m;

  const waitingSessions = collectWaiting(
    muxState,
    (sessionId) =>
      sessionAttentionReason(sessionId) === "needs-response" ||
      isDraftHeldLimit(claudeStateById[sessionId]?.claudeFailover),
  );
  const jumpToSession = useCallback(
    (sessionId: string) => {
      dispatch({ type: "focus-session", sessionId });
      restoreTerminalFocus();
    },
    [restoreTerminalFocus],
  );
  useEffect(() => {
    function handleFocusSession(event: MessageEvent) {
      const id = parseFocusSessionMessage(event, window.parent);
      if (id !== null) jumpToSession(id);
    }
    window.addEventListener("message", handleFocusSession);
    return () => window.removeEventListener("message", handleFocusSession);
  }, [jumpToSession]);
  const needsInput = useNeedsInputAlerts({
    waiting: waitingSessions,
    focusedSessionId,
    readLine: (w) => {
      const failover = claudeStateById[w.sessionId]?.claudeFailover;
      if (failover !== undefined && isDraftHeldLimit(failover)) {
        return draftHeldNeedsInputLine(failover, claudeAccounts);
      }
      return getTermHandle(w.leafId)?.getPromptLine?.() ?? "";
    },
    onActivate: jumpToSession,
  });
  const waitingCount = waitingSessions.length;
  useEffect(() => {
    const message = needsInputMessage(waitingCount);
    if (message === null || window.parent === window) return;
    try {
      window.parent.postMessage(message, "*");
    } catch {
    }
  }, [waitingCount]);
  useEffect(() => startTerminalIdleReporter(), []);
  const decisionBySession = useDecisionSignals().accept.bySession;
  const emergency = useEmergency();
  const emergencySince = useMemo(() => emergencySinceBySession(emergency), [emergency]);
  const claudeLoops = useClaudeLoops();
  const gateFeed = useGateState();

  useEffect(() => {
    startWindowFlash(pageAttentionReason);
  }, [pageAttentionReason]);
  useEffect(() => stopWindowFlash, []);
  return { ...m, claudeLoops, decisionBySession, emergency, emergencySince, gateFeed, needsInput, waitingSessions };
}

type NeedsInputWiringModel = ReturnType<typeof useNeedsInputWiring>;

export function pruneDispatchedTitles(cache: Map<string, string>, mux: MuxState | null): void {
  if (cache.size === 0 || !mux) return;
  const live = new Set<string>();
  for (const win of mux.windows) {
    for (const leaf of allLeaves(win.root)) live.add(leaf.id);
  }
  for (const leafId of [...cache.keys()]) {
    if (!live.has(leafId)) cache.delete(leafId);
  }
}

function useGlowHudState(m: NeedsInputWiringModel) {
  const { desktopHost, dispatch, muxState, muxStateRef, pageGlowRef, renameWindowIdRef, terminalRefs } = m;

  useEffect(() => {
    const el = pageGlowRef.current;
    if (!el) return;
    return startSweep(el, { loop: true, periodMs: 8000 });
  }, [desktopHost]);

  const lastDispatchedTitleRef = useRef<Map<string, string>>(new Map());
  useEffect(() => {
    pruneDispatchedTitles(lastDispatchedTitleRef.current, muxState);
  }, [muxState]);
  const updateTitle = useCallback(
    (leafId: string, title: string) => {
      if (isRedundantTitleUpdate(muxStateRef.current, lastDispatchedTitleRef.current, leafId, title)) return;
      lastDispatchedTitleRef.current.set(leafId, title);
      dispatch({ type: "update-title", leafId, title });
    },
    [],
  );
  const updateRatio = useCallback(
    (nodeId: string, ratio: number) => dispatch({ type: "update-ratio", nodeId, ratio }),
    [],
  );
  const focusLeaf = useCallback(
    (leafId: string) => dispatch({ type: "focus-pane", leafId }),
    [],
  );
  const setTermRef = useCallback(
    (leafId: string, h: TerminalHandle | null) => { terminalRefs.current.set(leafId, h); },
    [],
  );

  const [renameWindowId, setRenameWindowId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState("");
  useEffect(() => { renameWindowIdRef.current = renameWindowId; }, [renameWindowId]);

  const [searchQuery, setSearchQuery] = useState("");
  const [showSearch, setShowSearch] = useState(false);

  const [hud, setHud] = useDedupedState<HudState>(IDLE_HUD);
  const hudTimerRef = useRef<(() => void) | null>(null);
  return { ...m, focusLeaf, hud, hudTimerRef, renameValue, renameWindowId, searchQuery, setHud, setRenameValue, setRenameWindowId, setSearchQuery, setShowSearch, setTermRef, showSearch, updateRatio, updateTitle };
}

type GlowHudStateModel = ReturnType<typeof useGlowHudState>;

function useHudTimer(m: GlowHudStateModel) {
  const { hud, hudTimerRef, setHud } = m;

  useEffect(() => {
    if (hudTimerRef.current !== null) {
      hudTimerRef.current();
      hudTimerRef.current = null;
    }
    if (hud.phase === "armed") {
      if (!hud.suppressTimeout) {
        hudTimerRef.current = after(10_000, () => {
          setHud(IDLE_HUD);
        });
      }
    } else if (hud.phase === "firing") {
      hudTimerRef.current = after(820, () => {
        setHud(IDLE_HUD);
      });
    }
    return () => {
      if (hudTimerRef.current !== null) {
        hudTimerRef.current();
        hudTimerRef.current = null;
      }
    };
  }, [hud]);
  return { ...m };
}

type HudTimerModel = ReturnType<typeof useHudTimer>;

function usePopupDismiss(m: HudTimerModel) {
  const { resolverStateRef, setHud } = m;

  const cancelArmed = useCallback(() => {
    if (resolverStateRef.current.inPrefix) {
      resolverStateRef.current.inPrefix = false;
      resolverStateRef.current.pendingSequence = [];
    }
    setHud(IDLE_HUD);
  }, []);

  useEffect(() => {
    function onBlur() { cancelArmed(); }
    window.addEventListener("blur", onBlur);
    return () => window.removeEventListener("blur", onBlur);
  }, [cancelArmed]);
  return { ...m, cancelArmed };
}

type PopupDismissModel = ReturnType<typeof usePopupDismiss>;

function useCaretRect(m: PopupDismissModel) {
  const { resolverStateRef, setHud } = m;

  useEffect(() => {
    function onDocClick() {
      setHud((prev) => {
        if (prev.phase === "armed") {
          if (resolverStateRef.current.inPrefix) {
            resolverStateRef.current.inPrefix = false;
            resolverStateRef.current.pendingSequence = [];
          }
          return IDLE_HUD;
        }
        return prev;
      });
    }
    document.addEventListener("click", onDocClick, true);
    return () => document.removeEventListener("click", onDocClick, true);
  }, []);

  const [caretRect, setCaretRect] = useState<CaretRect | null>(null);
  return { ...m, caretRect, setCaretRect };
}

type CaretRectModel = ReturnType<typeof useCaretRect>;

function useWhichKeyState(m: CaretRectModel) {
  const { hud, muxStateRef, setCaretRect, terminalRefs } = m;

  useEffect(() => {
    if (hud.phase !== "armed") {
      setCaretRect(null);
      return;
    }
    const win = getActiveWindow(muxStateRef.current);
    if (!win) return;
    const handle = terminalRefs.current.get(win.focusedLeafId) ?? null;
    if (!handle) return;
    setCaretRect(handle.getCaretRect());
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hud.phase]);

  const [whichKeySearch, setWhichKeySearch] = useState("");
  const whichKeySearchRef = useRef("");
  useEffect(() => { whichKeySearchRef.current = whichKeySearch; }, [whichKeySearch]);

  const [whichKeyHighlight, setWhichKeyHighlight] = useState(0);
  const whichKeyHighlightRef = useRef(0);
  useEffect(() => { whichKeyHighlightRef.current = whichKeyHighlight; }, [whichKeyHighlight]);

  const hudPhaseRef = useRef<HudState["phase"]>("idle");
  useEffect(() => { hudPhaseRef.current = hud.phase; }, [hud.phase]);

  useEffect(() => {
    if (hud.phase !== "armed") {
      setWhichKeySearch("");
      setWhichKeyHighlight(0);
    }
  }, [hud.phase]);

  const [agentNotice, setAgentNotice] = useState<string | null>(null);
  const agentLaunchBusyRef = useRef(false);

  const [clipboardNotice, setClipboardNotice] = useState<string | null>(null);
  return { ...m, agentLaunchBusyRef, agentNotice, clipboardNotice, hudPhaseRef, setAgentNotice, setClipboardNotice, setWhichKeyHighlight, setWhichKeySearch, whichKeyHighlight, whichKeyHighlightRef, whichKeySearch, whichKeySearchRef };
}

type WhichKeyStateModel = ReturnType<typeof useWhichKeyState>;

function useWindowCreateAndNotices(m: WhichKeyStateModel) {
  const {
    activeWorkspaceIdRef,
    agentNotice,
    bootError,
    booting,
    channelMenuOpen,
    clipboardNotice,
    dispatch,
    focusOwnedByOverlayRef,
    gettingStartedOpen,
    keysOwnedByOverlayRef,
    layoutNoticeState,
    leaderPopoverOpen,
    muxState,
    muxStateRef,
    forgetUserClose,
    noteUserClose,
    onboarding,
    overflowMenuOpen,
    refreshFactoryInputs,
    refreshSessions,
    restoreNotice,
    restoreTerminalFocus,
    setClipboardNotice,
    showHelp,
    showSettings,
    showWorkspaceLoader,
  } = m;

  useEffect(() => {
    if (!clipboardNotice) return;
    return after(6_000, () => setClipboardNotice(null));
  }, [clipboardNotice]);

  const [sessionCapNotice, setSessionCapNotice] = useState<string | null>(null);
  const showSessionCapNotice = useCallback((serverText?: string) => {
    setSessionCapNotice(capNoticeText(serverText));
    after(6_000, () => setSessionCapNotice(null));
  }, []);

  const [createWindowNotice, setCreateWindowNotice] = useState<string | null>(null);
  const handleCreateWindowFailed = useCallback((message: string) => {
    setCreateWindowNotice(message);
    after(6_000, () => setCreateWindowNotice(null));
  }, []);
  const createWindowBusyRef = useRef(false);

  const [lastPaneNotice, setLastPaneNotice] = useState<string | null>(null);
  const showLastPaneNotice = useCallback(() => {
    setLastPaneNotice("Can't close the last pane — it's the only window left");
    after(6_000, () => setLastPaneNotice(null));
  }, []);

  const batchUi = useBatchCloseUi({ activeWorkspaceIdRef, refreshFactoryInputs, refreshSessions });

  const noticeAnnouncement = useNoticeAnnouncement([
    { text: batchUi.noticeText, tone: batchUi.noticeTone, count: batchUi.noticeCount },
    { text: layoutNoticeState.text, tone: layoutNoticeState.tone, count: layoutNoticeState.count },
    { text: agentNotice, tone: "error" },
    { text: sessionCapNotice, tone: "error" },
    { text: createWindowNotice, tone: "error" },
    { text: clipboardNotice, tone: "error" },
    { text: lastPaneNotice, tone: "error" },
    { text: restoreNotice.text, tone: restoreNotice.tone, count: restoreNotice.count },
  ]);

  const closeConfirm = useCloseWindowConfirm({
    mux: muxState,
    muxRef: muxStateRef,
    dispatch,
    restoreFocus: restoreTerminalFocus,
    showLastPaneNotice,
    noteUserClose,
    forgetUserClose,
    worktreeSection: true,
    ...batchUi.options,
  });
  const { requestCloseWindow, requestClosePane } = closeConfirm;
  const peerAwareClosePane = usePeerAwareClosePane(
    { requestClosePane, closePaneNow: closeConfirm.closePaneNow },
    muxStateRef,
  );

  const keysOwnedByOverlay = [
    showSettings,
    showHelp,
    channelMenuOpen,
    overflowMenuOpen,
    showWorkspaceLoader,
    closeConfirm.open,
  ].some(Boolean);
  const focusOwnedByOverlay =
    keysOwnedByOverlay || leaderPopoverOpen || (gettingStartedOpen && onboarding.gettingStartedReopened);
  focusOwnedByOverlayRef.current = focusOwnedByOverlay;
  keysOwnedByOverlayRef.current = keysOwnedByOverlay;

  const countAllSessions = useCallback((): number => {
    const ms = muxStateRef.current;
    if (!ms) return 0;
    return ms.windows.reduce((n, w) => n + localSessionLeavesOf(w.root).length, 0);
  }, []);

  const newSessionReady =
    !booting && bootError === null && muxState !== null;
  const createUserWindow = useCallback(async (): Promise<void> => {
    if (createWindowBusyRef.current) return;
    createWindowBusyRef.current = true;
    const lineage = newWindowLineage(muxStateRef.current);
    try {
      await createUserWindowHandler({
        ready: newSessionReady,
        countAllSessions,
        createSession: () =>
          createSessionEx(
            undefined,
            undefined,
            undefined,
            undefined,
            workspaceIdOf(activeWorkspaceIdRef),
            undefined,
            lineage.sourceId,
          ),
        windowLineage: lineage,
        dispatch,
        userCreatedSession: onboarding.userCreatedSession,
        refreshFactoryInputs,
        showSessionCapNotice,
        restoreFocus: restoreTerminalFocus,
        onCreateFailed: handleCreateWindowFailed,
      });
    } finally {
      createWindowBusyRef.current = false;
    }
  }, [
    countAllSessions,
    newSessionReady,
    onboarding.userCreatedSession,
    refreshFactoryInputs,
    showSessionCapNotice,
    restoreTerminalFocus,
    handleCreateWindowFailed,
  ]);
  return { ...m, batchUi, closeConfirm, countAllSessions, createUserWindow, createWindowNotice, lastPaneNotice, newSessionReady, noticeAnnouncement, requestClosePane: peerAwareClosePane, requestCloseWindow, sessionCapNotice, setCreateWindowNotice, setLastPaneNotice, setSessionCapNotice, showSessionCapNotice };
}

type WindowCreateAndNoticesModel = ReturnType<typeof useWindowCreateAndNotices>;

function useDefaultAgentLaunch(m: WindowCreateAndNoticesModel) {
  const { agentLaunchBusyRef, configRef, getTermHandle, muxStateRef, setAgentNotice } = m;

  const launchDefaultAgent = useCallback(async () => {
    if (agentLaunchBusyRef.current) return;

    const cfg = configRef.current;
    const agentId = cfg.defaultAgent;
    if (!agentId || agentId === "none") return;

    const currentMux = muxStateRef.current;
    const win = currentMux ? getActiveWindow(currentMux) : null;
    if (!win) return;

    agentLaunchBusyRef.current = true;
    try {
      const launch = await resolveAgentLaunch(agentId, cfg.agentPaths?.[agentId]);
      const { launchCmd } = launch;

      if (!launch.available) {
        flashNotice(setAgentNotice, `'${agentId}' not found — opened a plain shell`);
        return;
      }

      const staleNote = agentLaunchNotice(launch, agentId);
      if (staleNote !== null) flashNotice(setAgentNotice, staleNote);

      const handle = getTermHandle(win.focusedLeafId);
      if (handle) {
        handle.focus();
        handle.sendInput(launchCmd + "\r");
      }
    } finally {
      agentLaunchBusyRef.current = false;
    }
  }, [getTermHandle]);
  return { ...m, launchDefaultAgent };
}

type DefaultAgentLaunchModel = ReturnType<typeof useDefaultAgentLaunch>;

function useAgentLaunchRef(m: DefaultAgentLaunchModel) {

  const startAgentWindowRef = useRef<
    ((agentId: string, opts?: StartAgentOptions) => Promise<void>) | null
  >(null);
  return { ...m, startAgentWindowRef };
}

type AgentLaunchRefModel = ReturnType<typeof useAgentLaunchRef>;

function claudeAccountFor(agentId: string, opts: StartAgentOptions | undefined): string | undefined {
  return agentId === "claude" ? opts?.claudeAccount : undefined;
}

function reportAgentLaunchFailure(
  result: FailedApiResult,
  agentId: string,
  claudeAccount: string | undefined,
  opts: StartAgentOptions | undefined,
  setAgentNotice: (notice: string | null) => void,
): void {
  setAgentNotice(
    claudeAccount !== undefined
      ? claudeLaunchFailureMessage(result, opts?.label ?? "Claude Code")
      : `'${agentId}': ${newWindowFailureMessage(result)}`,
  );
  after(claudeAccount !== undefined ? 12_000 : 6_000, () => setAgentNotice(null));
  console.warn(
    `[ghostmux] start-agent(${agentId}): session create failed (${result.kind}${
      result.status !== null ? `, status ${result.status}` : ""
    })`,
  );
}

function typeIntoNewestWindow(
  muxStateRef: React.MutableRefObject<MuxState | null>,
  getTermHandle: (leafId: string) => TerminalHandle | null | undefined,
  text: string,
): void {
  const ms = muxStateRef.current;
  if (!ms) return;
  const latestWin = ms.windows[ms.windows.length - 1];
  if (!latestWin) return;
  const leafId = latestWin.focusedLeafId;
  getTermHandle(leafId)?.focus();
  getTermHandle(leafId)?.sendInput(text + "\r");
}

function useAgentWindowStart(m: AgentLaunchRefModel) {
  const {
    activeWorkspaceIdRef,
    configRef,
    countAllSessions,
    dispatch,
    getTermHandle,
    muxStateRef,
    refreshFactoryInputs,
    setAgentNotice,
    showSessionCapNotice,
  } = m;

  const startAgentWindow = useCallback(
    async (agentId: string, opts?: StartAgentOptions) => {
      const claudeAccount = claudeAccountFor(agentId, opts);
      if (countAllSessions() >= SESSION_CAP) {
        showSessionCapNotice();
        console.warn(`[ghostmux] start-agent(${agentId}): session cap (${SESSION_CAP}) reached`);
        return;
      }

      const cfg = configRef.current;
      const launch = await resolveAgentLaunch(agentId, cfg.agentPaths?.[agentId]);
      const { launchCmd } = launch;
      if (!announceLaunch(launch, agentId, setAgentNotice)) return;

      const lineage = newWindowLineage(muxStateRef.current);
      const result = await createAgentSessionEx(
        agentId,
        undefined,
        claudeAccount,
        workspaceIdOf(activeWorkspaceIdRef),
        lineage.sourceId,
        opts?.envOverride,
      );
      if (result.kind !== "success") {
        reportAgentLaunchFailure(result, agentId, claudeAccount, opts, setAgentNotice);
        return;
      }
      const newId = result.data.id;
      if (claudeAccount !== undefined && !(result.data.launch ?? "").trim()) {
        void killSession(newId);
        setAgentNotice(
          `${opts?.label ?? "Claude Code"} — the daemon returned no account-bound launch command, nothing launched`,
        );
        after(12_000, () => setAgentNotice(null));
        return;
      }
      dispatch({ type: "new-window", sessionId: newId, windowId: adoptWindowLineage(lineage) });
      void refreshFactoryInputs();
      const resolvedLaunch = pickAgentLaunch(launchCmd, result.data);
      after(100, () => typeIntoNewestWindow(muxStateRef, getTermHandle, resolvedLaunch));
    },
    [countAllSessions, showSessionCapNotice, refreshFactoryInputs, getTermHandle],
  );
  return { ...m, startAgentWindow };
}

type AgentWindowStartModel = ReturnType<typeof useAgentWindowStart>;

function useClaudeSignInAndRefs(m: AgentWindowStartModel) {
  const {
    dispatch,
    getTermHandle,
    launchDefaultAgent,
    muxStateRef,
    refreshFactoryInputs,
    setSettingsInitialTab,
    setShowSettings,
    startAgentWindow,
    startAgentWindowRef,
  } = m;

  useEffect(() => { startAgentWindowRef.current = startAgentWindow; }, [startAgentWindow]);

  const handleClaudeSignIn = useCallback(
    (login: ClaudeLoginLaunch) => {
      setShowSettings(false);
      setSettingsInitialTab(undefined);
      dispatch({ type: "new-window", sessionId: login.sessionId });
      void refreshFactoryInputs();
      after(100, () => typeIntoNewestWindow(muxStateRef, getTermHandle, login.launch));
    },
    [refreshFactoryInputs, getTermHandle],
  );

  const launchDefaultAgentRef = useRef(launchDefaultAgent);
  useEffect(() => { launchDefaultAgentRef.current = launchDefaultAgent; }, [launchDefaultAgent]);

  useEffect(() => {
    function handleAgentLaunchEvent() {
      void launchDefaultAgentRef.current();
    }
    window.addEventListener("sigmashake:agent-launch", handleAgentLaunchEvent);
    return () => {
      window.removeEventListener("sigmashake:agent-launch", handleAgentLaunchEvent);
    };
  }, []);

  const dispatchMuxActionRef = useRef<
    ((action: KeymapAction, index?: number, targetLeafId?: string) => Promise<void>) | null
  >(null);
  return { ...m, dispatchMuxActionRef, handleClaudeSignIn };
}

type ClaudeSignInAndRefsModel = ReturnType<typeof useClaudeSignInAndRefs>;

function useVoiceChannel(m: ClaudeSignInAndRefsModel) {
  const { dispatchMuxActionRef } = m;

  useEffect(() => {
    if (typeof BroadcastChannel === "undefined") return;
    const bc = new BroadcastChannel("ghostmux-control");
    bc.onmessage = (evt: MessageEvent) => {
      const action = voiceIntentToMuxAction(evt.data);
      if (action === null) return;
      const fn = dispatchMuxActionRef.current;
      if (fn) void fn(action as KeymapAction);
    };
    return () => {
      bc.close();
    };
  }, []);
  return { ...m };
}

type VoiceChannelModel = ReturnType<typeof useVoiceChannel>;

type MuxActionCtx = Pick<
  VoiceChannelModel,
  | "activeWorkspaceIdRef"
  | "chooserModeRef"
  | "countAllSessions"
  | "dispatch"
  | "getTermHandle"
  | "handleHelpActivation"
  | "muxState"
  | "muxStateRef"
  | "needsInput"
  | "refreshFactoryInputs"
  | "requestClosePane"
  | "requestCloseWindow"
  | "resolverStateRef"
  | "restoreTerminalFocus"
  | "setChooserMode"
  | "setClipboardNotice"
  | "setRenameValue"
  | "setRenameWindowId"
  | "setShowCommandPalette"
  | "setShowSearch"
  | "setShowSessionList"
  | "showSessionCapNotice"
  | "showSessionListRef"
  | "startAgentWindowRef"
>;

type MuxActionGroup = (
  c: MuxActionCtx,
  action: KeymapAction,
  win: MuxWindow,
  focusedLeafId: string,
  index: number | undefined,
) => boolean;

const runWindowAction: MuxActionGroup = (c, action, win, _focusedLeafId, index) => {
  const { dispatch, restoreTerminalFocus, requestCloseWindow, setRenameWindowId, setRenameValue } = c;
  switch (action) {
    case "close-window": {
      requestCloseWindow(win.id);
      return true;
    }
    case "next-window":  dispatch({ type: "next-window" }); restoreTerminalFocus(); return true;
    case "prev-window":  dispatch({ type: "prev-window" }); restoreTerminalFocus(); return true;
    case "rename-window": {
      setRenameWindowId(win.id);
      setRenameValue(win.name);
      return true;
    }
    case "last-window":  dispatch({ type: "last-window" }); restoreTerminalFocus(); return true;
    case "grid":
      dispatch({ type: "grid" });
      return true;
    case "select-window": {
      if (index !== undefined) {
        dispatch({ type: "select-window", index });
        restoreTerminalFocus();
      }
      return true;
    }
    default:
      return false;
  }
};

function cycleFocusedPaneView(win: MuxWindow, focusedLeafId: string): void {
  const leaf = findLeaf(win.root, focusedLeafId);
  if (leaf === null || !ownsLocalSession(leaf)) return;
  setPaneViewMode(leaf.id, nextPaneViewMode(paneViewModeOf(currentPaneViewModes(), leaf.id)));
}

const runPaneAction: MuxActionGroup = (c, action, win, focusedLeafId) => {
  const { dispatch, requestClosePane } = c;
  switch (action) {
    case "cycle-pane-view": {
      cycleFocusedPaneView(win, focusedLeafId);
      return true;
    }
    case "close-pane": {
      requestClosePane(focusedLeafId);
      return true;
    }
    case "zoom-pane":    dispatch({ type: "zoom-pane",    leafId: focusedLeafId }); return true;
    case "swap-pane":    dispatch({ type: "swap-pane",    leafId: focusedLeafId }); return true;
    case "pane-left":    dispatch({ type: "navigate", dir: "left" });  return true;
    case "pane-right":   dispatch({ type: "navigate", dir: "right" }); return true;
    case "pane-up":      dispatch({ type: "navigate", dir: "up" });    return true;
    case "pane-down":    dispatch({ type: "navigate", dir: "down" });  return true;
    default:
      return false;
  }
};

const runResizeAction: MuxActionGroup = (c, action, _win, focusedLeafId) => {
  const { dispatch, handleHelpActivation, setShowCommandPalette } = c;
  switch (action) {
    case "resize-left":  dispatch({ type: "resize", leafId: focusedLeafId, dir: "left" });  return true;
    case "resize-right": dispatch({ type: "resize", leafId: focusedLeafId, dir: "right" }); return true;
    case "resize-up":    dispatch({ type: "resize", leafId: focusedLeafId, dir: "up" });    return true;
    case "resize-down":  dispatch({ type: "resize", leafId: focusedLeafId, dir: "down" });  return true;
    case "show-help":    handleHelpActivation(); return true;
    case "command-palette":
      setShowCommandPalette(true);
      return true;
    default:
      return false;
  }
};

const runTermAction: MuxActionGroup = (c, action, _win, focusedLeafId) => {
  const { getTermHandle } = c;
  switch (action) {
    case "redraw": {
      const handle = getTermHandle(focusedLeafId);
      handle?.redraw();
      return true;
    }
    case "run-checks":
      {
        const handle = getTermHandle(focusedLeafId);
        if (handle) {
          handle.focus();
          handle.sendInput("ssg check .\r");
        }
      }
      return true;
    case "clear": {
      const handle = getTermHandle(focusedLeafId);
      handle?.clear();
      return true;
    }
    case "select-all": {
      const handle = getTermHandle(focusedLeafId);
      handle?.selectAll();
      return true;
    }
    case "copy-selection":
      copyFocusedSelection(c, focusedLeafId);
      return true;
    default:
      return false;
  }
};

function copyFocusedSelection(c: MuxActionCtx, focusedLeafId: string): void {
  const { getTermHandle, setClipboardNotice } = c;
  const handle = getTermHandle(focusedLeafId);
  if (!handle?.hasSelection()) return;
  if (!document.execCommand("copy")) {
    setClipboardNotice("Copy unavailable — select the text again and retry");
  }
}

const runSessionAction: MuxActionGroup = (c, action) => {
  const {
    chooserModeRef,
    resolverStateRef,
    setChooserMode,
    setShowSearch,
    setShowSessionList,
    showSessionListRef,
  } = c;
  switch (action) {
    case "copy-mode":
      setMode(resolverStateRef.current, "copy");
      return true;
    case "cancel":
      setMode(resolverStateRef.current, "insert");
      return true;
    case "search":
      setShowSearch((v) => !v);
      return true;
    case "session-list":
      toggleChooser("sessions", showSessionListRef, chooserModeRef, setChooserMode, setShowSessionList);
      return true;
    case "choose-tree":
      toggleChooser("tree", showSessionListRef, chooserModeRef, setChooserMode, setShowSessionList);
      return true;
    case "find-window":
      toggleChooser("find", showSessionListRef, chooserModeRef, setChooserMode, setShowSessionList);
      return true;
    case "detach":
      window.history.pushState({}, "", "/");
      window.dispatchEvent(new PopStateEvent("popstate"));
      return true;
    default:
      return false;
  }
};

const runWaitingAction: MuxActionGroup = (c, action) => {
  const { needsInput } = c;
  switch (action) {
    case "next-waiting": {
      const target = needsInput.nextWaitingSessionId();
      if (target !== null) needsInput.activate(target);
      return true;
    }
    default:
      return false;
  }
};

const SYNC_MUX_ACTION_GROUPS: readonly MuxActionGroup[] = [
  runWindowAction,
  runPaneAction,
  runResizeAction,
  runTermAction,
  runSessionAction,
  runWaitingAction,
];

async function runSplitAction(
  c: MuxActionCtx,
  action: "split-h" | "split-v",
  win: MuxWindow,
  focusedLeafId: string,
): Promise<void> {
  const {
    activeWorkspaceIdRef,
    countAllSessions,
    dispatch,
    muxState,
    muxStateRef,
    refreshFactoryInputs,
    showSessionCapNotice,
  } = c;
  if (countAllSessions() >= SESSION_CAP) {
    showSessionCapNotice();
    console.warn(`[ghostmux] ${action}: session cap (${SESSION_CAP}) reached`);
    return;
  }
  const targetWindowId = win.id;
  const targetLeafId = focusedLeafId;
  const id = await createSplitSession(action, showSessionCapNotice, workspaceIdOf(activeWorkspaceIdRef), targetWindowId);
  if (id) {
    if (canSplitInWindow(muxStateRef.current ?? muxState, targetWindowId, targetLeafId)) {
      dispatch({ type: action, leafId: targetLeafId, sessionId: id, windowId: targetWindowId });
      void refreshFactoryInputs();
    } else {
      void killSession(id);
    }
  }
}

function runMuxAction(
  c: MuxActionCtx,
  action: KeymapAction,
  win: MuxWindow,
  focusedLeafId: string,
  index: number | undefined,
): Promise<void> | void {
  if (action === "split-h" || action === "split-v") {
    return runSplitAction(c, action, win, focusedLeafId);
  }
  if (action === "new-claude") {
    return c.startAgentWindowRef.current?.("claude");
  }
  for (const runGroup of SYNC_MUX_ACTION_GROUPS) {
    if (runGroup(c, action, win, focusedLeafId, index)) return;
  }
}

function useMuxActionDispatch(m: VoiceChannelModel) {
  const {
    activeWorkspaceIdRef,
    chooserModeRef,
    countAllSessions,
    createUserWindow,
    dispatch,
    getTermHandle,
    handleHelpActivation,
    muxState,
    muxStateRef,
    needsInput,
    refreshFactoryInputs,
    requestClosePane,
    requestCloseWindow,
    resolverStateRef,
    restoreTerminalFocus,
    setChooserMode,
    setClipboardNotice,
    setRenameValue,
    setRenameWindowId,
    setShowCommandPalette,
    setShowSearch,
    setShowSessionList,
    showSessionCapNotice,
    showSessionListRef,
    startAgentWindowRef,
  } = m;

  const dispatchMuxAction = useCallback(
    async (action: KeymapAction, index?: number, targetLeafId?: string) => {
      if (action === "new-window") {
        await createUserWindow();
        return;
      }

      const win = getActiveWindow(muxState);
      if (!win) return;
      const focusedLeafId = targetLeafId ?? win.focusedLeafId;

      return runMuxAction(
        {
          activeWorkspaceIdRef,
          chooserModeRef,
          countAllSessions,
          dispatch,
          getTermHandle,
          handleHelpActivation,
          muxState,
          muxStateRef,
          needsInput,
          refreshFactoryInputs,
          requestClosePane,
          requestCloseWindow,
          resolverStateRef,
          restoreTerminalFocus,
          setChooserMode,
          setClipboardNotice,
          setRenameValue,
          setRenameWindowId,
          setShowCommandPalette,
          setShowSearch,
          setShowSessionList,
          showSessionCapNotice,
          showSessionListRef,
          startAgentWindowRef,
        },
        action,
        win,
        focusedLeafId,
        index,
      );
    },
    [
      muxState,
      getTermHandle,
      countAllSessions,
      createUserWindow,
      handleHelpActivation,
      refreshFactoryInputs,
      showSessionCapNotice,
      requestCloseWindow,
      requestClosePane,
      restoreTerminalFocus,
      needsInput.nextWaitingSessionId,
      needsInput.activate,
    ],
  );
  return { ...m, dispatchMuxAction };
}

type MuxActionDispatchModel = ReturnType<typeof useMuxActionDispatch>;

function useMuxActionRefSync(m: MuxActionDispatchModel) {
  const { dispatchMuxAction, dispatchMuxActionRef } = m;

  useEffect(() => { dispatchMuxActionRef.current = dispatchMuxAction; }, [dispatchMuxAction]);
  return { ...m };
}

type MuxActionRefSyncModel = ReturnType<typeof useMuxActionRefSync>;

function useGovernedToggle(m: MuxActionRefSyncModel) {
  const {
    activeWorkspaceIdRef,
    dispatch,
    governedBySessionId,
    muxState,
    muxStateRef,
    setGovernedById,
    showSessionCapNotice,
  } = m;

  const toggleGovernedForPane = useCallback(
    async (leafId: string) => {
      const win = getActiveWindow(muxStateRef.current ?? muxState);
      if (!win) return;
      const leaf = findLeaf(win.root, leafId);
      if (!leaf || !ownsLocalSession(leaf)) return;
      const targetWindowId = win.id;
      const priorSessionId = leaf.sessionId;
      const currentlyGoverned = governedBySessionId[priorSessionId] ?? true;
      const createResult = await createSessionEx(
        undefined,
        undefined,
        undefined,
        !currentlyGoverned,
        workspaceIdOf(activeWorkspaceIdRef),
        undefined,
        targetWindowId,
      );
      finishGovernedToggle(
        { dispatch, muxState, muxStateRef, setGovernedById, showSessionCapNotice },
        createResult,
        { leafId, targetWindowId, priorSessionId, currentlyGoverned },
      );
    },
    [muxState, governedBySessionId, showSessionCapNotice],
  );
  return { ...m, toggleGovernedForPane };
}

type GovernedToggleModel = ReturnType<typeof useGovernedToggle>;

type GovernedToggleCtx = Pick<
  MuxActionRefSyncModel,
  "dispatch" | "muxState" | "muxStateRef" | "setGovernedById" | "showSessionCapNotice"
>;

function finishGovernedToggle(
  c: GovernedToggleCtx,
  createResult: Awaited<ReturnType<typeof createSessionEx>>,
  target: {
    leafId: string;
    targetWindowId: string;
    priorSessionId: string;
    currentlyGoverned: boolean;
  },
): void {
  const { dispatch, muxState, muxStateRef, setGovernedById, showSessionCapNotice } = c;
  const { leafId, targetWindowId, priorSessionId, currentlyGoverned } = target;
  const newId = createResult.data?.id ?? null;
  if (!newId) {
    showSessionCapNotice(newWindowFailureMessage(createResult));
    console.warn("[ghostmux] toggle-governed: replacement session create failed");
    return;
  }
  const newGoverned = createResult.data?.governed ?? !currentlyGoverned;
  if (!canSplitInWindow(muxStateRef.current ?? muxState, targetWindowId, leafId)) {
    void killSession(newId);
    return;
  }
  dispatch({
    type: "rebind-leaf-session",
    leafId,
    sessionId: newId,
    windowId: targetWindowId,
  });
  setGovernedById((m) => ({ ...m, [newId]: newGoverned }));
  void killSession(priorSessionId);
}

function usePaneContextMenu(m: GovernedToggleModel) {
  const {
    dispatch,
    dispatchMuxAction,
    focusLeaf,
    getTermHandle,
    muxState,
    restoreTerminalFocus,
    setPaneContextMenu,
    toggleGovernedForPane,
  } = m;

  const setPreviewUrlForLeaf = useCallback(
    (leafId: string, url: string) => dispatch({ type: "set-preview-url", leafId, url }),
    [dispatch],
  );
  const openPreviewLogWindow = useCallback(
    (sessionId: string) => dispatch({ type: "new-window", sessionId }),
    [dispatch],
  );
  const previewHost = usePreviewHost(m.sessions, openPreviewLogWindow);
  useGengAutoPreview({
    enabled: autoGengPreviewOf(m.config),
    sessions: m.sessions,
    state: muxState ?? null,
    dispatch,
    workspaceId: m.activeWorkspaceId,
  });

  const showPaneContextMenu = useCallback(
    (leafId: string, point: { x: number; y: number }) => {
      focusLeaf(leafId);
      setPaneContextMenu({ leafId, point });
    },
    [focusLeaf],
  );

  const openPaneContextMenu = useCallback(
    (leafId: string, point: { x: number; y: number }) => {
      if (getTermHandle(leafId)?.isMouseTrackingActive()) {
        focusLeaf(leafId);
        return;
      }
      showPaneContextMenu(leafId, point);
    },
    [focusLeaf, getTermHandle, showPaneContextMenu],
  );

  const closePaneContextMenu = useCallback(() => {
    setPaneContextMenu(null);
    restoreTerminalFocus();
  }, [restoreTerminalFocus]);

  const openPaneContextMenuAtFocused = useCallback(() => {
    const win = getActiveWindow(muxState);
    if (!win) return;
    const leafId = win.focusedLeafId;
    const caret = getTermHandle(leafId)?.getCaretRect();
    const point = caret ? { x: caret.left, y: caret.bottom } : { x: 24, y: 24 };
    showPaneContextMenu(leafId, point);
  }, [muxState, getTermHandle, showPaneContextMenu]);

  const onPaneControlAction = useCallback(
    (
      action: PaneControlAction,
      leafId: string,
    ) => {
      if (action === "preview-h") {
        dispatch({ type: "split-preview", leafId, direction: "h" });
        return;
      }
      if (action === "refresh-pane") {
        getTermHandle(leafId)?.refreshRender();
        return;
      }
      if (action === "toggle-governed") {
        void toggleGovernedForPane(leafId);
        return;
      }
      void dispatchMuxAction(action, undefined, leafId);
    },
    [dispatch, dispatchMuxAction, getTermHandle, toggleGovernedForPane],
  );
  return { ...m, closePaneContextMenu, onPaneControlAction, openPaneContextMenu, openPaneContextMenuAtFocused, previewHost, setPreviewUrlForLeaf };
}

type PaneContextMenuModel = ReturnType<typeof usePaneContextMenu>;

function useQuickSwitcher(m: PaneContextMenuModel) {
  const {
    keysOwnedByOverlayRef,
    paneContextMenuOpenRef,
    renameWindowIdRef,
    setShowCommandPalette,
    showCommandPaletteRef,
    showHostsRef,
    showLimitsRef,
    showSessionListRef,
  } = m;

  const tryOpenQuickSwitcher = useCallback((evt: KeyboardEvent): boolean => {
    if (!shouldOpenQuickSwitcher(evt, evt.target)) return false;
    if (
      keysOwnedByOverlayRef.current ||
      showSessionListRef.current ||
      showHostsRef.current ||
      showLimitsRef.current ||
      paneContextMenuOpenRef.current ||
      renameWindowIdRef.current !== null ||
      showCommandPaletteRef.current
    ) {
      return false;
    }
    evt.preventDefault();
    evt.stopPropagation();
    setShowCommandPalette(true);
    return true;
  }, []);

  useEffect(() => {
    function onBodyKey(e: KeyboardEvent) {
      if (e.target === document.body || e.target === document.documentElement) {
        tryOpenQuickSwitcher(e);
      }
    }
    document.addEventListener("keydown", onBodyKey);
    return () => document.removeEventListener("keydown", onBodyKey);
  }, [tryOpenQuickSwitcher]);
  return { ...m, tryOpenQuickSwitcher };
}

type QuickSwitcherModel = ReturnType<typeof useQuickSwitcher>;

type KeyDownCtx = Pick<
  QuickSwitcherModel,
  | "cancelArmed"
  | "configRef"
  | "dispatchMuxAction"
  | "getTermHandle"
  | "hudPhaseRef"
  | "muxState"
  | "openPaneContextMenuAtFocused"
  | "paneContextMenuOpenRef"
  | "resolverStateRef"
  | "setHud"
  | "setWhichKeyHighlight"
  | "setWhichKeySearch"
  | "showCommandPaletteRef"
  | "showHostsRef"
  | "showLimitsRef"
  | "whichKeyHighlightRef"
  | "whichKeyItems"
  | "whichKeySearchRef"
>;

function consumeKey(evt: React.KeyboardEvent): void {
  evt.preventDefault();
  evt.stopPropagation();
}

function keyHitsOverlayGate(c: KeyDownCtx, evt: React.KeyboardEvent): boolean {
  const {
    openPaneContextMenuAtFocused,
    paneContextMenuOpenRef,
    showCommandPaletteRef,
    showHostsRef,
    showLimitsRef,
  } = c;
  if (showHostsRef.current) {
    consumeKey(evt);
    return true;
  }
  if (showLimitsRef.current) {
    consumeKey(evt);
    return true;
  }
  if (paneContextMenuOpenRef.current) {
    return true;
  }
  if (showCommandPaletteRef.current) {
    return true;
  }
  if (evt.key === "ContextMenu" || (evt.key === "F10" && evt.shiftKey)) {
    consumeKey(evt);
    openPaneContextMenuAtFocused();
    return true;
  }
  return false;
}

function isBarePrintableKey(evt: React.KeyboardEvent): boolean {
  return evt.key.length === 1 && !evt.ctrlKey && !evt.altKey && !evt.metaKey;
}

function moveWhichKeyHighlight(c: KeyDownCtx, evt: React.KeyboardEvent): void {
  const { whichKeyItems, whichKeySearchRef, setWhichKeyHighlight } = c;
  const list = filterWhichKeyByName(whichKeyItems, whichKeySearchRef.current);
  if (list.length > 0) {
    const delta = evt.key === "ArrowDown" ? 1 : -1;
    setWhichKeyHighlight(
      (i) => (i + delta + list.length) % list.length,
    );
  }
}

function runWhichKeyHighlighted(c: KeyDownCtx): void {
  const { cancelArmed, dispatchMuxAction, whichKeyHighlightRef, whichKeyItems, whichKeySearchRef } = c;
  const list = filterWhichKeyByName(whichKeyItems, whichKeySearchRef.current);
  const item = list[whichKeyHighlightRef.current];
  if (item?.action) {
    cancelArmed();
    void dispatchMuxAction(item.action, item.index);
  }
}

function editWhichKeySearch(c: KeyDownCtx, evt: React.KeyboardEvent): void {
  const { setWhichKeyHighlight, setWhichKeySearch } = c;
  consumeKey(evt);
  if (evt.key === "Escape") {
    setWhichKeySearch("");
    setWhichKeyHighlight(0);
  } else if (evt.key === "ArrowDown" || evt.key === "ArrowUp") {
    moveWhichKeyHighlight(c, evt);
  } else if (evt.key === "Enter") {
    runWhichKeyHighlighted(c);
  } else if (evt.key === "Backspace") {
    setWhichKeySearch((s) => s.slice(0, -1));
    setWhichKeyHighlight(0);
  } else if (isBarePrintableKey(evt)) {
    setWhichKeySearch((s) => s + evt.key);
    setWhichKeyHighlight(0);
  }
}

function startWhichKeySearchOnNonChord(c: KeyDownCtx, evt: React.KeyboardEvent): boolean {
  const { configRef, resolverStateRef, setWhichKeyHighlight, setWhichKeySearch } = c;
  const trialState: ResolverState = {
    mode: resolverStateRef.current.mode,
    pendingSequence: [...resolverStateRef.current.pendingSequence],
    countPrefix: resolverStateRef.current.countPrefix,
    inPrefix: resolverStateRef.current.inPrefix,
    variables: { ...resolverStateRef.current.variables },
    lastKeyAt: resolverStateRef.current.lastKeyAt,
  };
  const trial = resolve(evt.nativeEvent, configRef.current, trialState);
  if (trial.kind === "action" || trial.kind === "pending") return false;
  consumeKey(evt);
  resolverStateRef.current.pendingSequence = [];
  setWhichKeySearch(evt.key);
  setWhichKeyHighlight(0);
  return true;
}

function whichKeyGateTakesKey(c: KeyDownCtx, evt: React.KeyboardEvent): boolean {
  const { cancelArmed, configRef, hudPhaseRef, whichKeySearchRef } = c;
  if (!(hudPhaseRef.current === "armed" && (configRef.current.showPrefixHelp ?? true))) {
    return false;
  }
  if (whichKeySearchRef.current !== "") {
    editWhichKeySearch(c, evt);
    return true;
  }
  if (evt.key === "Escape") {
    consumeKey(evt);
    cancelArmed();
    return true;
  }
  if (isBarePrintableKey(evt)) return startWhichKeySearchOnNonChord(c, evt);
  return false;
}

const NAMED_CHORD_KEYS: Readonly<Record<string, string>> = {
  " ":          "<Space>",
  "Enter":      "<Enter>",
  "Tab":        "<Tab>",
  "Escape":     "<Esc>",
  "Backspace":  "<BS>",
  "Delete":     "<Del>",
  "ArrowUp":    "<Up>",
  "ArrowDown":  "<Down>",
  "ArrowLeft":  "<Left>",
  "ArrowRight": "<Right>",
  "Home":       "<Home>",
  "End":        "<End>",
};

function firedKeyLabel(native: KeyboardEvent): string {
  const k = native.key;
  const ctrl  = native.ctrlKey  ? "C-" : "";
  const alt   = native.altKey   ? "M-" : "";
  const meta  = native.metaKey  ? "D-" : "";
  const keyPart = NAMED_CHORD_KEYS[k] ?? k;
  return prettyChord(`${ctrl}${alt}${meta}${keyPart}`);
}

function applyResolveResult(
  c: KeyDownCtx,
  evt: React.KeyboardEvent,
  result: ReturnType<typeof resolve>,
): void {
  const { dispatchMuxAction, getTermHandle, muxState } = c;
  if (result.kind === "action") {
    consumeKey(evt);
    void dispatchMuxAction(result.action, result.index);
  } else if (result.kind === "pending") {
    consumeKey(evt);
  } else if (result.kind === "passthrough") {
    const bytes = chordToBytes(result.chord);
    if (bytes != null) {
      consumeKey(evt);
      const win = getActiveWindow(muxState);
      if (win) {
        getTermHandle(win.focusedLeafId)?.sendInput(bytes);
      }
    }
  }
}

function driveLeaderHud(
  c: KeyDownCtx,
  evt: React.KeyboardEvent,
  result: ReturnType<typeof resolve>,
): void {
  const { configRef, resolverStateRef, setHud } = c;
  const leaderChord = getLeaderChord(configRef.current);
  const leaderDisplay = leaderChord ? prettyChord(leaderChord) : null;

  const firedKeyDisplay = result.kind === "action" ? firedKeyLabel(evt.nativeEvent) : null;

  setHud((prev) =>
    nextHudState(prev, {
      inPrefix: resolverStateRef.current.inPrefix,
      pendingSequence: resolverStateRef.current.pendingSequence,
      firedKeyDisplay,
      leaderDisplay,
    }),
  );
}

function resolveKeyDown(c: KeyDownCtx, evt: React.KeyboardEvent): void {
  const { configRef, resolverStateRef } = c;
  const result = resolve(
    evt.nativeEvent,
    configRef.current,
    resolverStateRef.current,
  );
  applyResolveResult(c, evt, result);
  driveLeaderHud(c, evt, result);
}

function useKeyDownHandler(m: QuickSwitcherModel) {
  const {
    cancelArmed,
    configRef,
    dispatchMuxAction,
    getTermHandle,
    hudPhaseRef,
    keysOwnedByOverlayRef,
    muxState,
    openPaneContextMenuAtFocused,
    paneContextMenuOpenRef,
    resolverStateRef,
    setHud,
    setWhichKeyHighlight,
    setWhichKeySearch,
    showCommandPaletteRef,
    showHostsRef,
    showLimitsRef,
    showSessionListRef,
    tryOpenQuickSwitcher,
    whichKeyHighlightRef,
    whichKeyItems,
    whichKeySearchRef,
  } = m;

  const handleKeyDown = useCallback(
    (evt: React.KeyboardEvent) => {
      if (keysOwnedByOverlayRef.current) {
        return;
      }
      if (tryOpenQuickSwitcher(evt.nativeEvent)) {
        return;
      }
      if (keysStandDownFor(evt.target)) {
        return;
      }
      if (showSessionListRef.current) {
        chooserKeyGate(evt);
        return;
      }
      const ctx: KeyDownCtx = {
        cancelArmed,
        configRef,
        dispatchMuxAction,
        getTermHandle,
        hudPhaseRef,
        muxState,
        openPaneContextMenuAtFocused,
        paneContextMenuOpenRef,
        resolverStateRef,
        setHud,
        setWhichKeyHighlight,
        setWhichKeySearch,
        showCommandPaletteRef,
        showHostsRef,
        showLimitsRef,
        whichKeyHighlightRef,
        whichKeyItems,
        whichKeySearchRef,
      };
      if (keyHitsOverlayGate(ctx, evt)) return;
      if (whichKeyGateTakesKey(ctx, evt)) return;
      resolveKeyDown(ctx, evt);
    },
    [dispatchMuxAction, muxState, getTermHandle, openPaneContextMenuAtFocused, whichKeyItems, cancelArmed, tryOpenQuickSwitcher],
  );
  return { ...m, handleKeyDown };
}

type KeyDownHandlerModel = ReturnType<typeof useKeyDownHandler>;

function usePageStyle(m: KeyDownHandlerModel) {
  const { desktopHost, effectiveBg, focusBlocked, getTermHandle, glassActive, muxState, muxStateRef } = m;

  const prevFocusedRef = useRef<string | null>(null);
  useEffect(() => {
    const win = getActiveWindow(muxState);
    if (!win) return;
    const leafId = win.focusedLeafId;
    if (leafId !== prevFocusedRef.current) {
      prevFocusedRef.current = leafId;
      after(20, () => refocusLeafIfCurrent(muxStateRef.current, leafId, getTermHandle, focusBlocked));
    }
  }, [muxState, getTermHandle, focusBlocked]);

  const computedPageStyle: React.CSSProperties = {
    ...pageStyle,
    background: glassSurfaceTransparent(effectiveBg.kind, glassActive) ? "transparent" : "var(--color-surface-0)",
  };
  const glassChromeClassName = glassActive
    ? ` govterm-glass${desktopHost === "linux" ? " govterm-glass--flat" : ""}`
    : "";
  const activeHeaderWindow = muxState ? getActiveWindow(muxState) : undefined;
  return { ...m, activeHeaderWindow, computedPageStyle, glassChromeClassName };
}

type PageStyleModel = ReturnType<typeof usePageStyle>;

function useOverflowItems(m: PageStyleModel) {
  const {
    activeHeaderWindow,
    activeWorkspaceId,
    claudeAccounts,
    config,
    handleApplyProjectLayout,
    handleDownloadLayoutJson,
    handleExportToProjectFile,
    importLayoutInputRef,
    muxState,
    narrowViewport,
    onboarding,
    openWorkspaceDrawer,
    refreshClaudeList,
    requestCloseWindow,
    sessionAgentById,
    setChooserMode,
    setDrawerOpen,
    setRenameValue,
    setRenameWindowId,
    setSettingsInitialTab,
    setShowHelp,
    setShowHosts,
    setShowLimits,
    setShowSessionList,
    setShowSettings,
    startAgentWindow,
  } = m;

  const claudeLauncherItems: OverflowMenuItem[] = buildClaudeLauncherEntries(claudeAccounts).map(
    (entry) => ({
      id: entry.id,
      label: entry.hint !== undefined ? `${entry.label} — ${entry.hint}` : entry.label,
      disabled: entry.disabled,
      onSelect: () => {
        void startAgentWindow("claude", { claudeAccount: entry.claudeAccount, label: entry.label });
      },
    }),
  );

  const terminalOverflowItems: OverflowMenuItem[] = [
    {
      id: "sessions",
      label: "Manage or kill sessions…",
      onSelect: () => {
        setChooserMode("sessions");
        setShowSessionList(true);
      },
    },
    {
      id: "rename-window",
      label: "Rename window…",
      disabled: !activeHeaderWindow,
      onSelect: () => {
        if (!activeHeaderWindow) return;
        setRenameWindowId(activeHeaderWindow.id);
        setRenameValue(activeHeaderWindow.name);
      },
    },
    {
      id: "close-window",
      label: "Close current window",
      disabled: !activeHeaderWindow || muxState?.windows.length === 1,
      danger: true,
      shortcut: actionShortcut(config, "close-window") ?? undefined,
      onSelect: () => {
        if (activeHeaderWindow) requestCloseWindow(activeHeaderWindow.id);
      },
    },
    {
      id: "workspaces",
      label: "Workspaces and layouts…",
      onSelect: openWorkspaceDrawer,
    },
    {
      id: "hosts",
      label: "Hosts…",
      ariaLabel: "Show terminal hosts and remote sessions",
      onSelect: () => setShowHosts(true),
    },
    ...claudeLauncherItems,
    {
      id: "claude-limits",
      label: "Limits",
      ariaLabel: "Show Claude usage limits",
      onSelect: () => setShowLimits(true),
    },
    {
      id: "claude-accounts",
      label: "Claude accounts…",
      onSelect: () => {
        setSettingsInitialTab("agents");
        setShowSettings(true);
      },
    },
    {
      id: "export-layout-to-project",
      label: "Export layout to project file",
      ariaLabel: "Export layout to project file (.sigmashake/terminal-layout.json)",
      disabled: !activeWorkspaceId,
      onSelect: () => { void handleExportToProjectFile(); },
    },
    {
      id: "download-layout-json",
      label: "Download layout JSON",
      ariaLabel: "Download layout JSON file",
      disabled: !activeWorkspaceId,
      onSelect: () => { void handleDownloadLayoutJson(); },
    },
    {
      id: "import-layout-json",
      label: "Import layout JSON…",
      ariaLabel: "Import layout JSON file",
      onSelect: () => { importLayoutInputRef.current?.click(); },
    },
    {
      id: "apply-project-layout",
      label: "Apply project layout",
      ariaLabel: "Apply project layout from .sigmashake/terminal-layout.json",
      onSelect: () => { void handleApplyProjectLayout(); },
    },
    {
      id: "keybindings",
      label: "Keybindings…",
      onSelect: () => {
        setSettingsInitialTab("keybindings");
        setShowSettings(true);
      },
    },
    {
      id: "getting-started",
      label: "Getting started",
      onSelect: () => {
        setShowHelp(false);
        if (narrowViewport) setDrawerOpen(true);
        onboarding.reopenGettingStarted();
      },
    },
    {
      id: "settings",
      label: "Terminal settings…",
      onSelect: () => setShowSettings(true),
    },
  ];

  useOverflowItemsRelay(terminalOverflowItems, refreshClaudeList);

  const agentForSidebar = new Map<string, string | undefined>(sessionAgentById);
  return { ...m, agentForSidebar, terminalOverflowItems };
}

type OverflowItemsModel = ReturnType<typeof useOverflowItems>;

const ProjectChipContext = React.createContext<(sessionId: string) => ProjectChipMeta | null>(
  () => null,
);

function useProjectChips(sessions: readonly SessionInfo[], host: ProjectActivity) {
  const chipBySession = useMemo(() => {
    const rows = sessions.map((s) => ({
      id: s.id,
      title: s.title,
      ...(s.project === undefined ? {} : { project: s.project }),
      ...(s.dormant === undefined ? {} : { dormant: s.dormant }),
    }));
    const map = new Map<string, ProjectChipMeta | null>();
    for (const s of sessions) {
      const collisions = projectCollisions(s.id, s.project, rows, host.jobs, host.claims);
      map.set(s.id, projectChipMeta(s.project, s.projectSource, collisions));
    }
    return map;
  }, [sessions, host]);
  return useCallback((sessionId: string) => chipBySession.get(sessionId) ?? null, [chipBySession]);
}

function sameChipMap(
  a: Readonly<Record<string, ProjectChipMeta>>,
  b: Readonly<Record<string, ProjectChipMeta>>,
): boolean {
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((k) => a[k] === b[k]);
}

function windowProjectChips(
  groups: readonly { rows: readonly { windowId: string; sessionIds?: readonly string[] | undefined }[] }[],
  chipFor: (sessionId: string) => ProjectChipMeta | null,
): Record<string, ProjectChipMeta> {
  const out: Record<string, ProjectChipMeta> = {};
  for (const group of groups) {
    for (const row of group.rows) {
      const chips = (row.sessionIds ?? []).flatMap((id) => chipFor(id) ?? []);
      const chip = chips.find((c) => c.level === "collision") ?? chips[0];
      if (chip) out[row.windowId] = chip;
    }
  }
  return out;
}

function useSidebarModel(m: OverflowItemsModel) {
  const {
    agentForSidebar,
    claudeBannerCtx,
    claudeChipFor,
    claudeExpiredKeys,
    claudeLoops,
    claudeStateById,
    dispatch,
    emergencySince,
    focusedSessionId,
    liveAgentById,
    muxState,
    projectActivity,
    restoreTerminalFocus,
    sessionAttentionReason,
    sessions,
    setDrawerOpen,
    windowStates,
    windowsAttentionReason,
  } = m;

  for (const [id, agent] of Object.entries(liveAgentById)) {
    if (agent && !agentForSidebar.get(id)) agentForSidebar.set(id, agent);
  }
  const sidebarGroups = muxState
    ? buildSidebarModel({
        mux: muxState,
        agentBySession: agentForSidebar,
        dormantSessions: new Set(sessions.filter((s) => s.dormant === true).map((s) => s.id)),
        windowStates,
        windowAttention: windowsAttentionReason,
        sessionAttention: sessionAttentionReason,
        accountBySession: claudeChipFor,
        emergencySinceBySession: emergencySince,
        loopBySession: claudeLoops,
      })
    : [];
  const claudeWindowNotices = pickWindowNotices(
    sidebarGroups.flatMap((group) =>
      group.rows.map((row) => ({
        windowId: row.windowId,
        label: row.label,
        displayNumber: row.displayNumber,
        sessionIds: row.sessionIds,
      })),
    ),
    Object.values(claudeStateById),
    claudeBannerCtx,
  );
  const claudeBannerCandidates = bannerWindowNotices(claudeWindowNotices, new Set(claudeExpiredKeys));
  const claudeBannerNotices = capWindowNotices(claudeBannerCandidates, muxState?.activeWindowId);
  const claudeShownKeys = new Set(claudeBannerNotices.shown.map((n) => n.key));
  const claudeHiddenNoticeKeys = claudeBannerCandidates.filter((n) => !claudeShownKeys.has(n.key)).map((n) => n.key);
  const claudeNoticeByWindow = indexNoticesByWindow(claudeWindowNotices);
  const selectWindowById = (windowId: string) => {
    dispatch({ type: "select-window-by-id", windowId });
    setDrawerOpen(false);
    restoreTerminalFocus();
  };
  const focusedSessionInfo = sessions.find((s) => s.id === focusedSessionId);
  const focusedAgentGroup = agentGroupOf(
    focusedSessionId !== undefined ? agentForSidebar.get(focusedSessionId) : undefined,
  );
  const focusedAgentLabel = focusedAgentGroup === "shell" ? "Shell" : GROUP_LABEL[focusedAgentGroup];
  const projectChipFor = useProjectChips(sessions, projectActivity);
  const paneApi = usePaneApiModelWith(sessions, m.inference, m.refreshSessions);
  const projectChipByWindowRef = useRef<Record<string, ProjectChipMeta>>({});
  const nextProjectChips = windowProjectChips(sidebarGroups, projectChipFor);
  if (!sameChipMap(projectChipByWindowRef.current, nextProjectChips)) {
    projectChipByWindowRef.current = nextProjectChips;
  }
  const projectChipByWindow = projectChipByWindowRef.current;
  return { ...m, claudeBannerNotices, claudeHiddenNoticeKeys, claudeNoticeByWindow, focusedAgentLabel, focusedSessionInfo, paneApi, projectChipByWindow, projectChipFor, selectWindowById, sidebarGroups };
}

type SidebarModelModel = ReturnType<typeof useSidebarModel>;

function useSidebarActions(m: SidebarModelModel) {
  const {
    agentForSidebar,
    bellPendingBySessionId,
    completedWhileUnfocusedBySessionId,
    focusedAgentLabel,
    focusedSessionInfo,
    liveAgentById,
    metricsAvailable,
    muxState,
    narrowViewport,
    onboarding,
    restoreTerminalFocus,
    sessionAttentionReason,
    sessionStates,
    sessions,
    setChooserMode,
    setDockMenuPoint,
    setDrawerOpen,
    setSettingsInitialTab,
    setShowHelp,
    setShowSessionList,
    setShowSettings,
    showHelp,
    terminalOverflowItems,
  } = m;

  const channelTopic = [focusedSessionInfo?.cwd ?? "", focusedAgentLabel]
    .filter((part) => part !== "")
    .join(" · ");
  const boardSessionRows = useMemo(
    () =>
      buildSessionRows(
        getActiveWindow(muxState)?.root,
        sessions,
        agentForSidebar,
        sessionStates,
        (sessionId) => sessionAttentionReason(sessionId) === "needs-response",
      ),
    [
      muxState,
      sessions,
      liveAgentById,
      sessionStates,
      bellPendingBySessionId,
      completedWhileUnfocusedBySessionId,
    ],
  );
  const openSessionManager = () => {
    setChooserMode("sessions");
    setShowSessionList(true);
  };
  const openGettingStarted = () => {
    setShowHelp(false);
    if (narrowViewport) setDrawerOpen(true);
    onboarding.reopenGettingStarted();
  };
  const channelMenuItems = terminalOverflowItems.filter((item) =>
    ["rename-window", "close-window", "sessions", "claude-limits"].includes(item.id),
  );
  const windowCount = muxState?.windows.length ?? 0;

  const onSidebarContextMenu = useDockContextMenu(setDockMenuPoint);

  const gettingStartedCard =
    !showHelp && onboarding.surface === "getting-started" ? (
      <GettingStarted
        placement="sidebar"
        tasks={{
          create: onboarding.prefs["task_create_done"] === true,
          type: onboarding.prefs["task_type_done"] === true,
          help: onboarding.prefs["task_help_done"] === true,
          metrics: onboarding.prefs["task_metrics_done"] === true,
        }}
        showMetricsTask={metricsAvailable}
        keybindingsDone={onboarding.prefs["wizard_done"] === true}
        focusOnMount={onboarding.gettingStartedReopened}
        onOpenKeybindings={() => {
          setSettingsInitialTab("keybindings");
          setShowSettings(true);
        }}
        onDismiss={() => {
          onboarding.gettingStartedDismissed();
          if (narrowViewport) setDrawerOpen(false);
          restoreTerminalFocus();
        }}
        onVisibilityChange={onboarding.gettingStartedVisibilityChanged}
      />
    ) : null;
  return { ...m, boardSessionRows, channelMenuItems, channelTopic, gettingStartedCard, onSidebarContextMenu, openGettingStarted, openSessionManager, windowCount };
}

type SidebarActionsModel = ReturnType<typeof useSidebarActions>;

function isSessionsCollapsed(sidePanes: SidePanes): boolean {
  return sidePanes.active && sidePanes.layout.collapsed.sessions;
}

function renderSessionsHeader(sidePanes: SidePanes, sessionsCollapsed: boolean) {
  if (!sidePanes.active) return null;
  return (
    <SidePaneHeader
      pane="sessions"
      side={sidePanes.sessionsSide}
      collapsed={sessionsCollapsed}
      onSwap={sidePanes.swap}
      onToggle={() => sidePanes.toggle("sessions")}
    />
  );
}

function renderSessionsHandle(
  sidebarWidth: ReturnType<typeof useSidebarWidth>,
  sidePanes: SidePanes,
  sessionsCollapsed: boolean,
) {
  if (sessionsCollapsed) return null;
  return (
    <SidebarResizeHandle
      widthPx={sidebarWidth.widthPx}
      viewportWidthPx={sidebarWidth.viewportWidthPx}
      reservedPx={sidebarWidth.reservedPx + sidePanes.personaReservePx}
      edge={sidePanes.active && sidePanes.sessionsSide === "right" ? "left" : "right"}
      onCommit={sidebarWidth.commit}
      onReset={sidebarWidth.reset}
    />
  );
}

function windowSwitchIds(win: MuxWindow | undefined): string[] {
  if (!win) return [];
  return localSessionLeavesOf(win.root).filter((l) => !l.sessionMissing).map((l) => l.sessionId);
}


function useSidebarElement(m: SidebarActionsModel) {
  const {
    activeWorkspaceId,
    bootError,
    booting,
    claudeChipFor,
    claudeNoticeByWindow,
    closeConfirm,
    createUserWindow,
    decisionBySession,
    dispatch,
    dockPos,
    drawerOpen,
    emergency,
    factoryMetrics,
    focusedSessionId,
    gateFeed,
    gettingStartedCard,
    muxState,
    narrowViewport,
    needsInput,
    newSessionReady,
    onSidebarContextMenu,
    openGettingStarted,
    openWorkspaceDrawer,
    overflowAnchorRect,
    overflowMenuOpen,
    pageGlowRef,
    projectChipByWindow,
    requestClosePane,
    requestCloseWindow,
    restoreTerminalFocus,
    setDrawerOpen,
    setOverflowAnchorRect,
    setOverflowMenuOpen,
    setRenameValue,
    setRenameWindowId,
    setShowSettings,
    sidebarGroups,
    sidebarWidth,
    startAgentWindow,
    terminalOverflowItems,
    windowCount,
    sidePanes,
    workspaceList,
  } = m;
  const sessionsCollapsed = isSessionsCollapsed(sidePanes);

  const sidebar = (
    <aside className="ss-sidebar" aria-label="Terminal sessions" data-dock={dockPos} data-collapsed={sessionsCollapsed ? "" : undefined} onContextMenu={onSidebarContextMenu}>
      {renderSessionsHeader(sidePanes, sessionsCollapsed)}
      <WorkspaceHeader
        workspaces={workspaceList.workspaces}
        activeId={activeWorkspaceId}
        onOpen={bootSafeOpen(openWorkspaceDrawer, { booting, bootError, muxState })}
      />
      <TerminalHeader
        factoryMetrics={factoryMetrics}
        newSessionReady={newSessionReady}
        onNewSession={() => { void createUserWindow(); }}
        overflowItems={terminalOverflowItems}
        overflowMenuOpen={overflowMenuOpen}
        onOverflowMenuClose={() => {
          setOverflowMenuOpen(false);
          restoreTerminalFocus();
        }}
        onOverflowMenuToggle={(anchor) => {
          setOverflowAnchorRect(anchor);
          setOverflowMenuOpen((open) => !open);
        }}
        overflowAnchorRect={overflowAnchorRect}
        alerts={
          narrowViewport ? (
            <>
              <NeedsInputToastStack
                live={false}
                decisions={decisionBySession}
                shown={drawerOpen ? needsInput.shown : []}
                overflow={drawerOpen ? needsInput.overflow : 0}
                onActivate={(sessionId) => {
                  needsInput.activate(sessionId);
                  setDrawerOpen(false);
                }}
                onExpire={(sessionId) => needsInput.expire([sessionId])}
              />
              {gettingStartedCard}
            </>
          ) : (
            gettingStartedCard
          )
        }
        statusItems={<>
          <AutoAcceptToggle />
          {muxState ? <SessionRunHeader groups={sidebarGroups} /> : null}
          {muxState ? (
          <SessionChannelList
            groups={sidebarGroups}
            newClaudeSettings={
              <NewClaudeSettings
                onStart={(env) => void startAgentWindow("claude", {envOverride: env})}
              />
            }
            decisions={pickWindowDecisions(muxState, decisionBySession, Date.now())}
            projectChips={projectChipByWindow}
            gateJobs={pickWindowGateJobs(muxState, gateFeed.panes)}
            gateLists={pickWindowGateLists(muxState, gateFeed.jobs)}
            emergency={emergency}
            onFocusSession={(sessionId) => {
              dispatch({ type: "focus-session", sessionId });
              setDrawerOpen(false);
              restoreTerminalFocus();
            }}
            position={dockPos}
            canCloseWindow={windowCount > 1}
            notices={claudeNoticeByWindow}
            onSelectWindow={(windowId) => {
              dispatch({ type: "select-window-by-id", windowId });
              setDrawerOpen(false);
              restoreTerminalFocus();
            }}
            onSelectPane={(leafId) => {
              dispatch({ type: "focus-pane", leafId });
              restoreTerminalFocus();
            }}
            onOpenPeerSession={(peer, remoteId, title) => {
              dispatch(peerOpenAction(muxState, peer, remoteId, title));
              setDrawerOpen(false);
              restoreTerminalFocus();
            }}
            onCreate={(group: AgentGroupId) => {
              const agentId = groupAgentId(group);
              if (agentId !== null) void startAgentWindow(agentId);
              else void createUserWindow();
            }}
            onRename={(windowId, currentName) => {
              setRenameWindowId(windowId);
              setRenameValue(currentName);
            }}
            onCloseWindow={requestCloseWindow}
            onCloseWindows={closeConfirm.requestCloseWindows}
            onClosePane={requestClosePane}
            onDragStart={() => {
              pageGlowRef.current?.classList.add("ghostmux-dnd-window");
            }}
            onDragEnd={() => {
              pageGlowRef.current?.classList.remove("ghostmux-dnd-window");
            }}
            onReorderWindows={(sourceWindowId, toIndex) => {
              dispatch({ type: "reorder-windows", sourceWindowId, toIndex });
            }}
            onBreakPaneToWindow={(leafId, insertIndex) => {
              const lineage: WindowLineage = {
                sourceId: promotableSourceWindowId(muxState, leafId),
                newId: nanoid(),
              };
              dispatch({ type: "break-pane-to-window", leafId, insertIndex, windowId: adoptWindowLineage(lineage) });
            }}
          />
        ) : null}
        </>}
      />
      <SidebarUserPanel
        claudeAccount={
          focusedSessionId !== undefined ? (claudeChipFor(focusedSessionId) ?? "") : ""
        }
        status={`${windowCount} window${windowCount === 1 ? "" : "s"}`}
        online={muxState !== null && bootError === null}
        onOpenGettingStarted={openGettingStarted}
        onOpenSettings={() => setShowSettings(true)}
      />
      {renderSessionsHandle(sidebarWidth, sidePanes, sessionsCollapsed)}
    </aside>
  );
  return { ...m, sidebar };
}

type SidebarElementModel = ReturnType<typeof useSidebarElement>;

function useAppStyle(m: SidebarElementModel) {
  const { effectiveBg, glassActive, sidebarWidth, sidePanes } = m;

  const appStyle: React.CSSProperties | undefined = (() => {
    const base: React.CSSProperties = glassSurfaceTransparent(effectiveBg.kind, glassActive)
      ? { background: "transparent" }
      : {};
    const merged = { ...base, ...sidebarWidthStyle(sidebarWidth.widthPx), ...sidePanes.appVars };
    return Object.keys(merged).length > 0 ? merged : undefined;
  })();
  const appClassName = "ss-app term-app";
  return { ...m, appClassName, appStyle };
}

type AppStyleModel = ReturnType<typeof useAppStyle>;

function usePersonaPaneApi(m: AppStyleModel) {
  const { dispatch, getTermHandle, muxState, restoreTerminalFocus, setDrawerOpen } = m;
  const liveRef = useRef({ dispatch, getTermHandle, muxState, restoreTerminalFocus, setDrawerOpen });
  liveRef.current = { dispatch, getTermHandle, muxState, restoreTerminalFocus, setDrawerOpen };
  const personaApi = useMemo<PersonaPaneApi>(
    () => ({
      focusSession: (sessionId) => {
        const cur = liveRef.current;
        cur.dispatch({ type: "focus-session", sessionId });
        cur.setDrawerOpen(false);
        cur.restoreTerminalFocus();
      },
      resolveHandle: (sessionId) => {
        const { getTermHandle: getHandle, muxState: mux } = liveRef.current;
        return mux === null ? null : handleForSession(mux, sessionId, getHandle);
      },
    }),
    [],
  );
  return { ...m, personaApi };
}

type PersonaApiModel = ReturnType<typeof usePersonaPaneApi>;

type PageModel = PersonaApiModel;

type ReadyPageModel = PageModel & {
  muxState: MuxState;
  activeWindow: MuxWindow | undefined;
};

function renderBootError(v: PageModel & { bootError: BootErrorKind }) {
  const {
    appClassName,
    appStyle,
    bootError,
    bootErrorCode,
    bootErrorEndpoint,
    bootErrorHint,
    bootErrorLimitCopy,
    bootErrorStatus,
    bootRetryAt,
    computedPageStyle,
    dockPos,
    retryBoot,
    sidebar,
  } = v;
  const copy = resolveBootErrorCopy(bootError, bootErrorCode, bootErrorLimitCopy);
  return (
    <div className={appClassName} style={appStyle} data-dock={dockPos}>
    {sidebar}
    <div className="ss-main" style={computedPageStyle}>
      <div
        role="alert"
        style={{
          margin: "auto",
          maxWidth: 420,
          textAlign: "center",
          display: "flex",
          flexDirection: "column",
          gap: 12,
          padding: 24,
        }}
      >
        <div style={{ color: "var(--color-fg-0)", fontSize: 15, fontWeight: 600 }}>
          {copy.title}
        </div>
        <div style={{ color: "var(--color-fg-3)", fontSize: 13 }}>{copy.detail}</div>
        {bootRetryAt !== null ? (
          <div style={{ color: "var(--color-fg-3)", fontSize: 12 }}>
            <BootRetryNote retryAt={bootRetryAt} />
          </div>
        ) : null}
        {bootErrorHint ? (
          <div style={{ color: "var(--color-fg-2)", fontSize: 12, fontStyle: "italic" }}>
            {bootErrorHint}
          </div>
        ) : null}
        {bootErrorEndpoint ? (
          <div
            style={{
              color: "var(--color-fg-4)",
              fontSize: 11,
              fontFamily: "var(--ss-font-code)",
              opacity: 0.75,
            }}
          >
            {bootErrorStatus !== null
              ? `${bootErrorEndpoint} → ${bootErrorStatus}`
              : bootErrorEndpoint}
          </div>
        ) : null}
        {bootErrorCode ? (
          <div
            style={{
              color: "var(--color-fg-4)",
              fontSize: 11,
              fontFamily: "var(--ss-font-code)",
              opacity: 0.75,
            }}
          >
            {bootErrorCode}
          </div>
        ) : null}
        <button
          type="button"
          onClick={retryBoot}
          className="ss-btn ss-btn--sm"
          style={{ alignSelf: "center", marginTop: 8 }}
        >
          Retry
        </button>
      </div>
    </div>
    </div>
  );

}

function renderBooting(v: PageModel) {
  const { appClassName, appStyle, bootSkeletonTree, computedPageStyle, dockPos, sidebar } = v;
  return (
    <div className={appClassName} style={appStyle} data-dock={dockPos}>
      {sidebar}
      <div className="ss-main" style={computedPageStyle}>
        <LayoutSkeleton tree={bootSkeletonTree} />
      </div>
    </div>
  );

}

function sidePaneAppAttrs(sidePanes: SidePanes) {
  return {
    "data-sides": sidePanes.active ? "" : undefined,
    "data-persona-side": sidePanes.active ? sidePanes.layout.personaSide : undefined,
    "data-sessions-collapsed": isSessionsCollapsed(sidePanes) ? "" : undefined,
  };
}

function renderPersonaPane(sidePanes: SidePanes, viewportWidthPx: number, personaApi: PersonaPaneApi) {
  if (!sidePanes.personaOn || !sidePanes.active || sidePanes.personaPx === null) return null;
  return (
    <PersonaPaneFrame panes={sidePanes} viewportWidthPx={viewportWidthPx}>
      {renderPersonaBody(personaApi)}
    </PersonaPaneFrame>
  );
}

function renderTerminalPage(v: ReadyPageModel) {
  const {
    activeWindow,
    activeWorkspaceId,
    appClassName,
    appStyle,
    claudeChipFor,
    closeDetail,
    decisionBySession,
    detailOpen,
    dockPos,
    drawerOpen,
    factoryMetrics,
    focusedAgentLabel,
    paneApi,
    projectChipFor,
    focusedSessionId,
    focusedSessionInfo,
    governedBySessionId,
    handleKeyDown,
    localHost,
    openSessionManager,
    openWorkspaceCreate,
    openWorkspaceDrawer,
    paneChromeDndApi,
    personaApi,
    restoreTerminalFocus,
    setDrawerOpen,
    setShowHosts,
    setShowLimits,
    sidebar,
    sidePanes,
    setPreviewUrlForLeaf,
    previewHost,
    sidebarWidth,
    switchFromChromeStatus,
    windowStates,
    workspaceList,
  } = v;

  return (
    <PreviewUrlChangeContext.Provider value={setPreviewUrlForLeaf}>
    <PreviewHostContext.Provider value={previewHost}>
    <TerminalSwitchesProvider
      windowId={activeWindow?.id ?? null}
      windowTitle={activeWindow?.name ?? ""}
      sessionIds={windowSwitchIds(activeWindow)}
    >
    <PaneChromeDndContext.Provider value={paneChromeDndApi}>
    <ClaudeAccountChipContext.Provider value={claudeChipFor}>
    <ProjectChipContext.Provider value={projectChipFor}>
    <DecisionBySessionContext.Provider value={decisionBySession}>
    <PaneApiContext.Provider value={paneApi}>
    <div
      className={appClassName}
      style={appStyle}
      data-detail={detailOpen ? "open" : undefined}
      {...sidePaneAppAttrs(sidePanes)}
      data-drawer={drawerOpen ? "open" : undefined}
      data-dock={dockPos}
      data-rail="workspaces"
      onKeyDownCapture={handleKeyDown}
      onClick={(e) => {
        if (e.target !== e.currentTarget) return;
        if (drawerOpen) {
          setDrawerOpen(false);
          restoreTerminalFocus();
          return;
        }
        if (detailOpen && window.matchMedia("(max-width: 1279px)").matches) closeDetail();
      }}
    >
    <WorkspaceRail
      workspaces={workspaceList.workspaces}
      activeId={activeWorkspaceId}
      hide={shouldHideEmptyDefaultWorkspace}
      onSwitch={switchFromChromeStatus}
      onNew={openWorkspaceCreate}
    />
    {renderPersonaPane(sidePanes, sidebarWidth.viewportWidthPx, personaApi)}
    {sidebar}
    {renderMainColumn(v)}
    <DetailPane
      open={detailOpen}
      onClose={closeDetail}
      session={activeWindow ? {
        name: activeWindow.name,
        cwd: focusedSessionInfo?.cwd ?? "—",
        agent: focusedAgentLabel,
        state: windowStates[activeWindow.id] ?? "idle",
        governed: focusedSessionId !== undefined ? (governedBySessionId[focusedSessionId] ?? true) : true,
        panes: allLeaves(activeWindow.root).length,
      } : null}
      localHost={localHost}
      metrics={factoryMetrics}
      onOpenSessions={openSessionManager}
      onOpenWorkspaces={openWorkspaceDrawer}
      onOpenHosts={() => setShowHosts(true)}
      onOpenLimits={() => setShowLimits(true)}
    />
    </div>
    </PaneApiContext.Provider>
    </DecisionBySessionContext.Provider>
    </ProjectChipContext.Provider>
    </ClaudeAccountChipContext.Provider>
    </PaneChromeDndContext.Provider>
    </TerminalSwitchesProvider>
    </PreviewHostContext.Provider>
    </PreviewUrlChangeContext.Provider>
  );
}

const PersonaPaneLazy = React.lazy(() => import("./persona/PersonaPane"));

function renderPersonaBody(api: PersonaPaneApi) {
  return (
    <div data-testid="persona-pane-slot">
      <Suspense fallback={null}>
        <PersonaPaneLazy api={api} />
      </Suspense>
    </div>
  );
}

function renderMainColumn(v: ReadyPageModel) {
  const { computedPageStyle, glassChromeClassName, pageAttentionReason, pageGlowRef } = v;
  return (
    <div
      ref={pageGlowRef}
      className={`ghostmux-page ss-main${glassChromeClassName}`}
      style={computedPageStyle}
      tabIndex={-1}
      data-glow={pageAttentionReason !== "none" ? pageAttentionReason : undefined}
    >
      {renderMainHeader(v)}

      {renderRestoreBanner(v)}

      {renderPageBanners(v)}
      {renderQuotaBanner(v)}

      {renderSearchBar(v)}

      {renderPaneArea(v)}

      {renderStatusAndNotices(v)}

      {renderWhichKey(v)}

      {renderSessionChooser(v)}

      {renderOverlayPanels(v)}

      {renderCommandPalette(v)}

      {renderLeaderAndContextMenu(v)}

    </div>
  );
}

function renderRestoreBanner(v: ReadyPageModel) {
  const {
    autoRestore,
    autoRestoreError,
    handleDismissRestoreBanner,
    handleRestoreAllSessions,
    handleToggleAutoRestore,
    interruptedSessions,
    restoreAllBusy,
    restoreAllError,
    restoreFailedIds,
    restoreKey,
    restoreTerminalFocus,
    showRestoreBanner,
  } = v;
  return showRestoreBanner && (
        <InterruptedSessionsBanner
          key={restoreKey}
          dormantCount={interruptedSessions.length}
          busy={restoreAllBusy}
          failedIds={restoreFailedIds}
          restoreAllError={restoreAllError}
          autoRestore={autoRestore}
          autoRestoreError={autoRestoreError}
          onRestoreAll={handleRestoreAllSessions}
          onExpire={handleDismissRestoreBanner}
          onDismiss={() => {
            handleDismissRestoreBanner();
            restoreTerminalFocus();
          }}
          onToggleAutoRestore={handleToggleAutoRestore}
        />
      );
}

function renderQuotaBanner(v: ReadyPageModel) {
  const {
    handleConfirmQuotaFailover,
    handleDismissQuotaFailoverBanner,
    quotaBannerIds,
    quotaBannerSession,
    quotaFailoverBusy,
    quotaFailoverError,
    quotaPeer,
    restoreTerminalFocus,
    showQuotaFailoverBanner,
  } = v;
  return showQuotaFailoverBanner && quotaBannerSession && quotaPeer && (
        <QuotaFailoverBanner
          key={quotaDismissKey(quotaBannerIds)}
          copy={quotaBannerCopy(
            quotaBannerSession.agent ?? "Agent",
            quotaBannerSession.quotaKind,
            quotaPeer.label || quotaPeer.id,
          )}
          busy={quotaFailoverBusy}
          error={quotaFailoverError}
          onConfirm={handleConfirmQuotaFailover}
          onExpire={handleDismissQuotaFailoverBanner}
          onDismiss={() => {
            handleDismissQuotaFailoverBanner();
            restoreTerminalFocus();
          }}
        />
      );
}

function renderOverlayPanels(v: ReadyPageModel) {
  const {
    activeWorkspaceId,
    activeWorkspaceIdRef,
    closeWorkspaceLoader,
    config,
    deletedWorkspaceIdRef,
    dispatch,
    drawerHandlers,
    refreshFactoryInputs,
    refreshWorkspaces,
    renameValue,
    renameWindowId,
    restoreTerminalFocus,
    savePendingRef,
    saveTimerRef,
    setRenameValue,
    setRenameWindowId,
    setShowHelp,
    setShowLimits,
    showHelp,
    showLayoutNotice,
    showLimits,
    showWorkspaceLoader,
    workspaceCreateDefaultProps,
    workspaceList,
    workspaceManageDeps,
  } = v;
  return (
    <>
      {showWorkspaceLoader && (
        <WorkspaceDrawer
          activeWorkspaceId={activeWorkspaceId}
          workspaces={workspaceList.workspaces}
          loaded={workspaceList.loaded}
          hide={shouldHideEmptyDefaultWorkspace}
          formatUpdated={formatRelTime}
          {...workspaceCreateDefaultProps}
          deps={workspaceManageDeps}
          onRefresh={refreshWorkspaces}
          refreshFactoryInputs={refreshFactoryInputs}
          onNotice={showLayoutNotice}
          onActiveDeleted={(wsId) => {
            deletedWorkspaceIdRef.current = wsId;
            if (activeWorkspaceIdRef.current === wsId) cancelPendingSave(saveTimerRef, savePendingRef);
          }}
          onLoad={drawerHandlers.onLoad}
          onNew={drawerHandlers.onNew}
          onClose={closeWorkspaceLoader}
        />
      )}

      {renderPanels(v)}
      {showLimits && (
        <LimitsView
          onClose={() => {
            setShowLimits(false);
            restoreTerminalFocus();
          }}
        />
      )}

      {renderRestoreChip(v)}

      {renameWindowId && (
        <RenameModal
          value={renameValue}
          onChange={setRenameValue}
          onConfirm={() => {
            dispatch({ type: "rename-window", windowId: renameWindowId, name: renameValue });
            setRenameWindowId(null);
            restoreTerminalFocus();
          }}
          onCancel={() => {
            setRenameWindowId(null);
            restoreTerminalFocus();
          }}
        />
      )}

      {renderDialogs(v)}
      {showHelp && (
        <KeymapHelpOverlay
          config={config}
          onClose={() => {
            setShowHelp(false);
            restoreTerminalFocus();
          }}
        />
      )}
    </>
  );
}


function renderMainHeader(v: ReadyPageModel) {
  const {
    activeWindow,
    channelMenuAnchor,
    channelMenuItems,
    channelMenuOpen,
    channelTopic,
    config,
    dispatch,
    configRef,
    decisionBySession,
    detailOpen,
    drawerOpen,
    handleConfigChange,
    muxState,
    narrowViewport,
    needsInput,
    onPaneControlAction,
    restoreTerminalFocus,
    setChannelMenuAnchor,
    setChannelMenuOpen,
    setDrawerOpen,
    setShowCommandPalette,
    sidebarGroups,
    toggleDetail,
    workspaceNarrowHeaderProps,
  } = v;
  return (
    <>
      <span className="ghostmux-glow-edge" aria-hidden="true" />

      {!narrowViewport && (
        <NeedsInputToastStack
          shown={needsInput.shown}
          overflow={needsInput.overflow}
          decisions={decisionBySession}
          onActivate={(sessionId) => {
            needsInput.activate(sessionId);
            setDrawerOpen(false);
          }}
          onExpire={(sessionId) => needsInput.expire([sessionId])}
        />
      )}

      <ChannelHeader
        name={activeWindow?.name ?? ""}
        windowNumber={windowDisplayNumber(sidebarGroups, muxState.activeWindowId)}
        topic={channelTopic}
        onSplit={() => {
          if (activeWindow) onPaneControlAction("split-h", activeWindow.focusedLeafId);
        }}
        onSearch={() => setShowCommandPalette(true)}
        detailOpen={detailOpen}
        onToggleDetail={toggleDetail}
        moreOpen={channelMenuOpen}
        onToggleMore={(anchor) => {
          setChannelMenuAnchor(anchor);
          setChannelMenuOpen((open) => !open);
        }}
        drawerOpen={drawerOpen}
        onToggleDrawer={() => setDrawerOpen((open) => !open)}
        windowId={activeWindow?.id}
        gatePrio={activeWindow?.gatePrio}
        onGatePrio={(windowId, gate, on) => dispatch({ type: "set-gate-prio", windowId, gate, on })}
        sessionEnv={
          activeWindow ? <WindowSessionEnvControl key={activeWindow.id} windowId={activeWindow.id} /> : undefined
        }
        workingDir={
          <WorkingDirChip
            value={config.defaultCwd ?? ""}
            onChange={(path) => handleConfigChange({ ...configRef.current, defaultCwd: path })}
          />
        }
        {...workspaceNarrowHeaderProps}
        alert={
          narrowViewport ? (
            <NeedsInputPill
              shown={needsInput.shown}
              overflow={needsInput.overflow}
              overflowKeys={needsInput.overflowKeys}
              onOpen={() => setDrawerOpen(true)}
              paused={drawerOpen}
              onExpire={() => needsInput.expireAll()}
            />
          ) : null
        }
      >
        <BrainChip />
        <OverflowMenu
          items={channelMenuItems}
          open={channelMenuOpen}
          onClose={() => {
            setChannelMenuOpen(false);
            restoreTerminalFocus();
          }}
          anchor="header"
          anchorRect={channelMenuAnchor}
          label="Session actions"
        />
      </ChannelHeader>

      <PointerGlow />
      <TargetReticle />
    </>
  );
}

function renderPageBanners(v: ReadyPageModel) {
  const {
    claudeBannerNotices,
    claudeContinueBusy,
    claudeContinueError,
    claudeHiddenNoticeKeys,
    dismissClaudeBanner,
    expireClaudeBanner,
    handleCancelClaudeHold,
    handleClaudeContinue,
    handleContinueOnApi,
    restoreTerminalFocus,
    selectWindowById,
  } = v;
  return (
    <>
      <JudgeDownBanner />
      {claudeBannerNotices.shown.map((notice) =>
          notice.kind === "usage-out" ? (
            <ClaudeExhaustedBanner
              key={notice.key}
              text={notice.text}
              candidateLabel={notice.candidate?.label ?? null}
              windowName={notice.windowName}
              busy={claudeContinueBusy[notice.sessionId] === true}
              error={claudeContinueError[notice.sessionId] ?? null}
              onContinue={() => handleClaudeContinue(notice)}
              apiOffer={notice.apiOffer}
              onContinueOnApi={() => handleContinueOnApi(notice)}
              onFocusWindow={() => selectWindowById(notice.windowId)}
              onExpire={() => expireClaudeBanner(notice.key)}
              onDismiss={() => {
                dismissClaudeBanner(notice.key);
                restoreTerminalFocus();
              }}
            />
          ) : (
            <ClaudeSwitchedBanner
              key={notice.key}
              kind={notice.kind}
              text={notice.text}
              windowName={notice.windowName}
              {...(notice.held ? { onCancel: () => handleCancelClaudeHold(notice) } : {})}
              {...(notice.autoWait !== undefined ? { autoWait: notice.autoWait } : {})}
              onFocusWindow={() => selectWindowById(notice.windowId)}
              onExpire={() => expireClaudeBanner(notice.key)}
              onDismiss={() => {
                dismissClaudeBanner(notice.key);
                restoreTerminalFocus();
              }}
            />
          ),
        )}
      <ClaudeMoreNoticesBanner count={claudeBannerNotices.hidden} noticeKeys={claudeHiddenNoticeKeys} />
    </>
  );
}

function renderSearchBar(v: ReadyPageModel) {
  const { getTermHandle, muxState, searchQuery, setSearchQuery, setShowSearch, showSearch } = v;
  return showSearch && (
        <div className="ghostmux-topbar">
          <input
            autoFocus
            value={searchQuery}
            onChange={(e) => {
              setSearchQuery(e.target.value);
              const win = getActiveWindow(muxState);
              if (win) getTermHandle(win.focusedLeafId)?.search(e.target.value);
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape") { setShowSearch(false); setSearchQuery(""); }
              if (e.key === "Enter") {
                const win = getActiveWindow(muxState);
                if (win) getTermHandle(win.focusedLeafId)?.search(searchQuery);
              }
            }}
            placeholder="Search terminal…"
            className="ghostmux-field ghostmux-topbar-field"
          />
          <button
            onClick={() => { setShowSearch(false); setSearchQuery(""); }}
            className="ghostmux-icon-btn"
            aria-label="Close search"
            title="Close search (Esc)"
          >
            ×
          </button>
        </div>
      );
}

function renderPaneArea(v: ReadyPageModel) {
  const { activeWindow, bg, effectiveBg, glassActive, handleBackgroundPatch } = v;
  return (
    <div
        className="ghostmux-pane-area"
        data-window-split={activeWindow?.root.type === "node" || undefined}
        style={{ flex: 1, minHeight: 0, position: "relative", overflow: "hidden" }}
      >
        <BackgroundLayer background={effectiveBg} glass={glassActive} onBackgroundPatch={handleBackgroundPatch} />

        {bg.blur !== undefined && bg.blur > 0 && (
          <div
            style={{
              position: "absolute",
              inset: 0,
              zIndex: 0,
              backdropFilter: `blur(${bg.blur}px)`,
              WebkitBackdropFilter: `blur(${bg.blur}px)`,
              pointerEvents: "none",
            }}
            aria-hidden="true"
          />
        )}

        {renderWindowLayers(v)}

        {renderDropZones(v)}
      </div>
  );
}

function renderWindowLayers(v: ReadyPageModel) {
  const { muxState } = v;
  return muxState.windows.map((w) => renderPaneWindow(v, w));
}

function renderPaneWindow(v: ReadyPageModel, w: MuxWindow) {
  const {
    attentionReasonBySessionId,
    attentionSessionIds,
    boardSessionRows,
    config,
    effectiveTheme,
    focusLeaf,
    governedBySessionId,
    handleBellPending,
    handleCommandCompleted,
    handlePrintableKeyForAttention,
    handleSessionState,
    handleStatusChange,
    leafStatuses,
    muxState,
    onPaneControlAction,
    openPaneContextMenu,
    setTermRef,
    termOpacity,
    updateRatio,
    updateTitle,
    windowsAgentLive,
  } = v;
          const isActive = w.id === muxState.activeWindowId;
          const windowZoomedLeaf = allLeaves(w.root).find((l) => l.zoomed);
          const windowAgentLive = windowsAgentLive[w.id] === true;

          return (
            <PaneTabNameContext.Provider key={w.id} value={w.name}>
              <div
                className={`ghostmux-window ${
                  isActive
                    ? "ghostmux-window--active"
                    : "ghostmux-window--inactive"
                }`}
                aria-hidden={isActive ? undefined : true}
                style={
                  isActive
                    ? undefined
                    : {
                        visibility: "hidden",
                        pointerEvents: "none",
                        position: "absolute",
                        inset: 0,
                        ...OUT_OF_LAYOUT_STYLE,
                      }
                }
              >
                <FactoryBoardSplit
                  windowId={w.id}
                  active={isActive}
                  sessionRows={boardSessionRows}
                >
                <NetworkSwitchSplit w={w} active={isActive}>
                {windowZoomedLeaf ? (
                  <ZoomedPane
                    leaf={windowZoomedLeaf}
                    config={config}
                    theme={effectiveTheme}
                    isFocused={isActive}
                    focusLeaf={focusLeaf}
                    updateTitle={updateTitle}
                    handleStatusChange={handleStatusChange}
                    setTermRef={setTermRef}
                    onSessionState={handleSessionState}
                    onBellPending={handleBellPending}
                    onCommandCompleted={handleCommandCompleted}
                    onPrintableKey={handlePrintableKeyForAttention}
                    attentionSessionIds={attentionSessionIds}
                    attentionReasonBySessionId={attentionReasonBySessionId}
                    governedBySessionId={governedBySessionId}
                    agentLive={windowAgentLive}
                    opacity={termOpacity}
                    onPaneAction={onPaneControlAction}
                    onOpenContextMenu={openPaneContextMenu}
                    windowActive={isActive}
                  />
                ) : (
                  <PaneTreeView
                    tree={w.root}
                    focusedLeafId={w.focusedLeafId}
                    config={config}
                    theme={effectiveTheme}
                    leafStatuses={leafStatuses}
                    focusLeaf={focusLeaf}
                    handleStatusChange={handleStatusChange}
                    setTermRef={setTermRef}
                    updateTitle={updateTitle}
                    updateRatio={updateRatio}
                    onSessionState={handleSessionState}
                    onBellPending={handleBellPending}
                    onCommandCompleted={handleCommandCompleted}
                    onPrintableKey={handlePrintableKeyForAttention}
                    attentionSessionIds={attentionSessionIds}
                    attentionReasonBySessionId={attentionReasonBySessionId}
                    governedBySessionId={governedBySessionId}
                    agentLive={windowAgentLive}
                    opacity={termOpacity}
                    onPaneAction={onPaneControlAction}
                    onOpenContextMenu={openPaneContextMenu}
                    windowActive={isActive}
                  />
                )}
                </NetworkSwitchSplit>
                </FactoryBoardSplit>
              </div>
            </PaneTabNameContext.Provider>
          );
      }

function acceptDndDragOver(e: React.DragEvent): void {
  if (
    !dataTransferHasType(e.dataTransfer, GHOSTMUX_WINDOW_MIME) &&
    !dataTransferHasType(e.dataTransfer, GHOSTMUX_PANE_MIME)
  ) {
    return;
  }
  e.preventDefault();
  e.dataTransfer.dropEffect = "move";
}

function renderDropZones(v: ReadyPageModel) {
  const { activeWindow, dispatch, pageGlowRef } = v;
  return activeWindow && (
          <>
            <div
              className="ghostmux-drop-split-left"
              role="region"
              aria-label="Move left"
              onDragOver={acceptDndDragOver}
              onDrop={(e) => {
                e.preventDefault();
                pageGlowRef.current?.classList.remove("ghostmux-dnd-window");
                const leafId = e.dataTransfer.getData(GHOSTMUX_PANE_MIME);
                if (leafId) {
                  dispatch({ type: "move-leaf-in-split", leafId, dest: "left" });
                  return;
                }
                const sourceWindowId = e.dataTransfer.getData(GHOSTMUX_WINDOW_MIME);
                if (!sourceWindowId) return;
                dispatch({
                  type: "join-window-as-split",
                  sourceWindowId,
                  targetWindowId: activeWindow.id,
                  targetLeafId: null,
                  direction: "h",
                  side: "first",
                });
              }}
            >
              <span className="ghostmux-drop-split-left-label">
                Move left
              </span>
            </div>
            <div
              className="ghostmux-drop-split-right"
              role="region"
              aria-label="Move right"
              onDragOver={acceptDndDragOver}
              onDrop={(e) => {
                e.preventDefault();
                pageGlowRef.current?.classList.remove("ghostmux-dnd-window");
                const leafId = e.dataTransfer.getData(GHOSTMUX_PANE_MIME);
                if (leafId) {
                  dispatch({ type: "move-leaf-in-split", leafId, dest: "right" });
                  return;
                }
                const sourceWindowId = e.dataTransfer.getData(GHOSTMUX_WINDOW_MIME);
                if (!sourceWindowId) return;
                dispatch({
                  type: "join-window-as-split",
                  sourceWindowId,
                  targetWindowId: activeWindow.id,
                  targetLeafId: null,
                  direction: "h",
                });
              }}
            >
              <span className="ghostmux-drop-split-right-label">
                Move right
              </span>
            </div>
            <div
              className="ghostmux-drop-split-bottom"
              role="region"
              aria-label="Move below"
              onDragOver={acceptDndDragOver}
              onDrop={(e) => {
                e.preventDefault();
                pageGlowRef.current?.classList.remove("ghostmux-dnd-window");
                const leafId = e.dataTransfer.getData(GHOSTMUX_PANE_MIME);
                if (leafId) {
                  dispatch({ type: "move-leaf-in-split", leafId, dest: "bottom" });
                  return;
                }
                const sourceWindowId = e.dataTransfer.getData(GHOSTMUX_WINDOW_MIME);
                if (!sourceWindowId) return;
                dispatch({
                  type: "join-window-as-split",
                  sourceWindowId,
                  targetWindowId: activeWindow.id,
                  targetLeafId: null,
                  direction: "v",
                });
              }}
            >
              <span className="ghostmux-drop-split-bottom-label">
                Move below
              </span>
            </div>
          </>
        );
}


function renderStatusAndNotices(v: ReadyPageModel) {
  const {
    agentNotice,
    batchUi,
    clipboardNotice,
    closeDockMenu,
    configRef,
    createWindowNotice,
    dockMenuPoint,
    dockPos,
    handleConfigChange,
    handleImportLayoutFile,
    importLayoutInputRef,
    lastPaneNotice,
    layoutNoticeState,
    noticeAnnouncement,
    restoreNotice,
    restoreTerminalFocus,
    sessionCapNotice,
    setAgentNotice,
    setClipboardNotice,
    setCreateWindowNotice,
    setLastPaneNotice,
    setSessionCapNotice,
    sidePanes,
  } = v;
  return (
    <>
      {isTopLevelDocument() && <HostStatusStrip dock={dockPos} />}

      <WindowListDockMenu
        point={dockMenuPoint}
        position={dockPos}
        personaOn={sidePanes.personaOn}
        onTogglePersona={() => sidePanes.setPersona(!sidePanes.personaOn)}
        configRef={configRef}
        onClose={() => {
          closeDockMenu();
          restoreTerminalFocus();
        }}
        onChange={(next) => {
          sidePanes.chooseDock(next.windowListPosition);
          handleConfigChange(next);
        }}
      />

      <NoticeLiveRegions announcement={noticeAnnouncement} />

      {agentNotice && (
        <AgentNoticeChip
          notice={agentNotice}
          onDismiss={() => {
            setAgentNotice(null);
            restoreTerminalFocus();
          }}
        />
      )}

      {sessionCapNotice && (
        <AgentNoticeChip
          notice={sessionCapNotice}
          onDismiss={() => {
            setSessionCapNotice(null);
            restoreTerminalFocus();
          }}
        />
      )}

      {createWindowNotice && (
        <AgentNoticeChip
          notice={createWindowNotice}
          onDismiss={() => {
            setCreateWindowNotice(null);
            restoreTerminalFocus();
          }}
        />
      )}

      {clipboardNotice && (
        <AgentNoticeChip
          notice={clipboardNotice}
          onDismiss={() => {
            setClipboardNotice(null);
            restoreTerminalFocus();
          }}
        />
      )}

      {lastPaneNotice && (
        <AgentNoticeChip
          notice={lastPaneNotice}
          onDismiss={() => {
            setLastPaneNotice(null);
            restoreTerminalFocus();
          }}
        />
      )}

      <NoticeSlot
        text={batchUi.noticeText}
        tone={batchUi.noticeTone}
        count={batchUi.noticeCount}
        onDismiss={() => {
          batchUi.dismissNotice();
          restoreTerminalFocus();
        }}
      />

      <NoticeSlot
        text={layoutNoticeState.text}
        tone={layoutNoticeState.tone}
        count={layoutNoticeState.count}
        onDismiss={() => {
          layoutNoticeState.dismiss();
          restoreTerminalFocus();
        }}
      />

      <NoticeSlot
        text={restoreNotice.text}
        tone={restoreNotice.tone}
        count={restoreNotice.count}
        onDismiss={() => {
          restoreNotice.dismiss();
          restoreTerminalFocus();
        }}
      />

      <input
        ref={importLayoutInputRef}
        type="file"
        accept="application/json"
        style={{ display: "none" }}
        onChange={handleImportLayoutFile}
        aria-hidden="true"
        tabIndex={-1}
      />
    </>
  );
}

function renderWhichKey(v: ReadyPageModel) {
  const { caretRect, config, hud, resolverStateRef, whichKeyHighlight, whichKeyItems, whichKeySearch } = v;
  return (
    <>
      <PrefixIndicator state={hud} />

      {(() => {
        const isVisible = hud.phase === "armed" && (config.showPrefixHelp ?? true);
        if (!isVisible) return null;

        const searching = whichKeySearch.length > 0;
        const filtered = searching
          ? filterWhichKeyByName(whichKeyItems, whichKeySearch)
          : filterWhichKey(whichKeyItems, resolverStateRef.current.pendingSequence);

        const ghostAnchor = caretRect
          ? {
              left: caretRect.left + caretRect.height * 0.6,
              top:  caretRect.top,
            }
          : null;

        return (
          <WhichKeyPopup
            visible={true}
            leaderLabel={leaderLabel(config)}
            items={whichKeyItems}
            filteredItems={filtered}
            ghostAnchor={ghostAnchor}
            pendingChords={resolverStateRef.current.pendingSequence.map(prettyChord)}
            searchQuery={whichKeySearch}
            highlightIndex={whichKeyHighlight}
          />
        );
      })()}
    </>
  );
}

export function chooserWindows(muxState: MuxState | null) {
  return muxState
    ? muxState.windows.map((w) => ({
        id: w.id,
        name: w.name,
        focusedLeafId: w.focusedLeafId,
        panes: sessionLeavesOf(w.root).map((l) => ({
          id: l.id,
          title: l.title,
          sessionId: l.sessionId,
        })),
      }))
    : [];
}

function chooserPaneStatuses(
  sessions: SessionInfo[],
  sessionAttentionReason: (sessionId: string) => AttentionReason,
  sessionStates: Record<string, SessionState>,
): Record<string, ChoosePaneStatus> {
  return Object.fromEntries(
    sessions.map((sess): [string, ChoosePaneStatus] => [
      sess.id,
      paneStatus(
        sessionAttentionReason(sess.id),
        sessionStates[sess.id],
      ),
    ]),
  );
}

async function attachChosenSession(v: ReadyPageModel, id: string): Promise<void> {
  const {
    dispatch,
    noteManualBridgeAttach,
    restoreTerminalFocus,
    sessions,
    setShowSessionList,
    switchFromChromeHosted,
  } = v;
  const meta = sessions.find((s) => s.id === id);
  noteManualBridgeAttach(id, sessions);
  const decision = resolveSessionAttach(id, meta?.workspaceId);
  if (decision.kind === "hydrate-workspace") {
    const hosted = await switchFromChromeHosted(decision.workspaceId, id);
    if (hosted !== null && resolveAttachWindow(id, hosted) === "open-new-window") {
      dispatch({ type: "new-window", sessionId: id });
    }
  } else {
    dispatch({ type: "new-window", sessionId: decision.sessionId });
  }
  setShowSessionList(false);
  restoreTerminalFocus();
}

function reconcileRemovedSessions(v: ReadyPageModel, ids: string[]): void {
  const { dispatch, setRestoreCommands } = v;
  dispatch({ type: "prune-dead-sessions", sessionIds: ids });
  setRestoreCommands((prev) => {
    if (ids.every((id) => !prev.has(id))) return prev;
    const next = new Map(prev);
    for (const id of ids) next.delete(id);
    return next;
  });
}

function renderSessionChooser(v: ReadyPageModel) {
  const {
    activeWorkspaceId,
    chooserMode,
    closeConfirm,
    config,
    dispatch,
    effectiveTheme,
    emergencySince,
    focusedSessionId,
    muxState,
    paneSnapshot,
    refreshFactoryInputs,
    refreshSessions,
    restoreTerminalFocus,
    sessionAttentionReason,
    sessionListLoading,
    sessionStates,
    sessions,
    setShowSessionList,
    showSessionList,
  } = v;
  const listed = withoutPreviewOf(sessions);
  return showSessionList && (
        <SessionListSidebar
          mode={chooserMode}
          sessions={listed}
          loading={sessionListLoading}
          {...(muxState ? { muxWindowCount: muxState.windows.length } : {})}
          {...(chooserMode !== "sessions"
            ? {
                chooseTree: buildChooseTreeModel(
                  listed,
                  chooserWindows(muxState),
                  muxState ? muxState.activeWindowId : null,
                  chooserPaneStatuses(listed, sessionAttentionReason, sessionStates),
                  emergencySince,
                ),
              }
            : {})}
          emergencySince={emergencySince}
          {...(focusedSessionId !== undefined ? { focusedSessionId } : {})}
          previewLook={{
            theme: effectiveTheme,
            fontFamily: config.fontFamily,
            fontSize: config.fontSize,
          }}
          paneSnapshot={paneSnapshot}
          onRefresh={refreshSessions}
          onAttach={async (id) => {
            await attachChosenSession(v, id);
          }}
          onSelectWindow={(windowId) => {
            dispatch({ type: "select-window-by-id", windowId });
            setShowSessionList(false);
            restoreTerminalFocus();
          }}
          onSelectPane={(leafId) => {
            dispatch({ type: "focus-pane", leafId });
            setShowSessionList(false);
            restoreTerminalFocus();
          }}
          onCloseWindow={closeConfirm.closeWindowNow}
          onClosePane={closeConfirm.closePaneNow}
          onKill={async (id) => {
            const result = await endSessionInWorkspace(id, activeWorkspaceId);
            if (result.ok && result.kept) {
              return { ok: false, error: "Another workspace shows this session. It stays open.", status: null };
            }
            if (result.ok) {
              void refreshFactoryInputs();
              return { ok: true };
            }
            return { ok: false, error: result.error, status: null };
          }}
          onRename={async (id, title) => {
            await renameSession(id, title);
            refreshSessions();
            void refreshFactoryInputs();
          }}
          onClose={() => {
            setShowSessionList(false);
            restoreTerminalFocus();
          }}
          onSessionsRemoved={(ids) => {
            reconcileRemovedSessions(v, ids);
          }}
        />
      );
}

function renderPanels(v: ReadyPageModel) {
  const { getTermHandle, muxState, restoreTerminalFocus, setShowHosts, showHosts } = v;
  return (
    <>
      <BangCommandsHost
        resolveHandle={(sid) => handleForSession(muxState, sid, getTermHandle)}
        restoreFocus={restoreTerminalFocus}
      />
      {showHosts && (
        <HostsPanel
          onClose={() => {
            setShowHosts(false);
            restoreTerminalFocus();
          }}
        />
      )}
    </>
  );
}

function withoutRestoreCommand(
  prev: Map<string, string>,
  leaf: PaneLeaf | undefined,
): Map<string, string> {
  if (!leaf) return prev;
  const next = new Map(prev);
  next.delete(leaf.sessionId);
  return next;
}

function renderRestoreChip(v: ReadyPageModel) {
  const { activeWindow, getTermHandle, restoreCommands, restoreTerminalFocus, setRestoreCommands } = v;
  if (restoreCommands.size === 0 || !activeWindow) return null;
  const focusedLeaf = allLeaves(activeWindow.root).find(
    (l) => l.id === activeWindow.focusedLeafId,
  );
  const cmd = focusedLeaf ? restoreCommands.get(focusedLeaf.sessionId) : undefined;
  if (!cmd) return null;
  return (
        <RestoreCommandChip
          command={cmd}
          onRun={() => {
            const handle = getTermHandle(activeWindow.focusedLeafId);
            if (handle) {
              handle.focus();
              handle.sendInput(cmd + "\r");
            }
            setRestoreCommands((prev) => withoutRestoreCommand(prev, focusedLeaf));
          }}
          onDismiss={() => {
            setRestoreCommands((prev) => withoutRestoreCommand(prev, focusedLeaf));
            restoreTerminalFocus();
          }}
        />
  );
}

export function sessionTitlesOf(mux: MuxState, groups: readonly SidebarGroup[]) {
  const leavesOf = new Map(mux.windows.map((w) => [w.id, sessionLeavesOf(w.root)]));
  return windowSessionTitles(
    groups.flatMap((g) =>
      g.rows.map((row) => ({
        label: row.label,
        panes: (leavesOf.get(row.windowId) ?? []).map((l, i) => ({
          sessionId: l.sessionId,
          title: paneRowTitle(l.title, l.sessionId, i),
        })),
      })),
    ),
  );
}

function renderDialogs(v: ReadyPageModel) {
  const {
    closeConfirm,
    config,
    desktopHost,
    desktopHostTranslucent,
    focusGettingStarted,
    gateFeed,
    gettingStartedOpenRef,
    handleClaudeSignIn,
    handleConfigChange,
    muxState,
    narrowViewport,
    onboarding,
    refreshClaudeList,
    restoreTerminalFocus,
    sessionStates,
    setDrawerOpen,
    setSettingsInitialTab,
    setShowHelp,
    setShowSettings,
    settingsInitialTab,
    showSettings,
    sidebarGroups,
  } = v;
  return (
    <>
      <PublishSessionTitles titles={sessionTitlesOf(muxState, sidebarGroups)} />
      <CloseWindowConfirmHost
        mux={muxState}
        windowId={closeConfirm.windowId}
        paneLeafId={closeConfirm.paneLeafId}
        batchWindowIds={closeConfirm.batchWindowIds}
        groups={sidebarGroups}
        sessionStates={sessionStates}
        gatePanes={gateFeed.panes}
        worktrees={closeConfirm.worktrees}
        onConfirm={closeConfirm.confirm}
        onCancel={closeConfirm.cancel}
      />

      {showSettings && (
        <TerminalSettings
          config={config}
          onChange={handleConfigChange}
          onClose={() => {
            setShowSettings(false);
            setSettingsInitialTab(undefined);
            refreshClaudeList();
            if (gettingStartedOpenRef.current) focusGettingStarted();
            else restoreTerminalFocus();
          }}
          desktopHost={desktopHost}
          desktopHostTranslucent={desktopHostTranslucent}
          {...(settingsInitialTab !== undefined ? { initialTab: settingsInitialTab } : {})}
          onClaudeSignIn={handleClaudeSignIn}
          onShowGettingStarted={() => {
            setShowSettings(false);
            setSettingsInitialTab(undefined);
            setShowHelp(false);
            if (narrowViewport) setDrawerOpen(true);
            onboarding.reopenGettingStarted();
          }}
          onWizardCompleted={onboarding.wizardCompleted}
          onWizardDismissed={onboarding.wizardDismissed}
        />
      )}
    </>
  );
}

function paletteBasicReason(v: ReadyPageModel, action: KeymapAction): string | null {
  const { activeHeaderWindow, waitingSessions } = v;
  if (action === "select-window") return "use its number-key shortcut";
  if (action === "next-waiting" && waitingSessions.length === 0) return "no session needs input";
  if (action !== "new-window" && action !== "command-palette" && !activeHeaderWindow) {
    return "no active window";
  }
  return null;
}

function paletteCloseReason(v: ReadyPageModel, action: KeymapAction): string | null {
  const { activeHeaderWindow, muxState } = v;
  const windowCount = muxState?.windows.length ?? 0;
  if (action === "close-window" && windowCount <= 1) {
    return "only window open";
  }
  if (action === "close-pane" && activeHeaderWindow) {
    const paneCount = allLeaves(activeHeaderWindow.root).length;
    if (paneCount <= 1 && windowCount <= 1) {
      return "only pane open";
    }
  }
  return null;
}

function paletteAvailability(
  v: ReadyPageModel,
  action: KeymapAction,
): { available: boolean; reason?: string } {
  const { activeHeaderWindow, getTermHandle } = v;
  const reason = paletteBasicReason(v, action) ?? paletteCloseReason(v, action);
  if (reason !== null) return { available: false, reason };
  if (action === "copy-selection" && activeHeaderWindow) {
    const handle = getTermHandle(activeHeaderWindow.focusedLeafId);
    if (!handle?.hasSelection()) {
      return { available: false, reason: "no selection" };
    }
  }
  return { available: true };
}

function renderCommandPalette(v: ReadyPageModel) {
  const { config, dispatchMuxAction, restoreTerminalFocus, setShowCommandPalette, showCommandPalette } = v;
  return showCommandPalette && (
        <CommandPalette
          config={config}
          onDispatch={(action) => { void dispatchMuxAction(action); }}
          onClose={() => {
            setShowCommandPalette(false);
            restoreTerminalFocus();
          }}
          isAvailable={(action) => paletteAvailability(v, action)}
        />
      );
}

function renderLeaderAndContextMenu(v: ReadyPageModel) {
  const {
    closePaneContextMenu,
    config,
    dispatchMuxAction,
    getTermHandle,
    handleSetAction,
    handleSetLeader,
    leaderPopoverOpen,
    paneContextMenu,
    restoreTerminalFocus,
    setClipboardNotice,
    setLeaderPopoverOpen,
  } = v;
  return (
    <>
      <LeaderControl
        config={config}
        onSetLeader={handleSetLeader}
        onSetAction={handleSetAction}
        open={leaderPopoverOpen}
        onClose={() => {
          setLeaderPopoverOpen(false);
          restoreTerminalFocus();
        }}
      />

      {paneContextMenu && (
        <ContextMenu
          point={paneContextMenu.point}
          onClose={closePaneContextMenu}
          hint={pasteHintText()}
          commands={buildContextMenuCommands(
            {
              hasSelection: getTermHandle(paneContextMenu.leafId)?.hasSelection() ?? false,
            },
            {
              onCopy: () => {
                void dispatchMuxAction("copy-selection", undefined, paneContextMenu.leafId);
              },
              onCopyOneLine: () => {
                const handle = getTermHandle(paneContextMenu.leafId);
                if (!handle?.hasSelection()) return;
                if (!copyTextViaCopyEvent(handle.getSelectionOneLine(), document)) {
                  setClipboardNotice("Copy unavailable — select the text again and retry");
                }
              },
              onSelectAll: () => {
                void dispatchMuxAction("select-all", undefined, paneContextMenu.leafId);
              },
              onClear: () => {
                void dispatchMuxAction("clear", undefined, paneContextMenu.leafId);
              },
            },
          )}
        />
      )}
    </>
  );
}



function TerminalPageInner() {
  const m1 = useConfigState();
  const m2 = useConfigHandlers(m1);
  const m3 = useDesktopHostSync(m2);
  const m4 = useParentGlowRelay(m3);
  const m5 = useGlassBackground(m4);
  const m6 = useGlassTheme(m5);
  const m7 = useBootState(m6);
  const m8 = useWorkspaceSaveState(m7);
  const m9 = useLayoutSave(m8);
  const m10 = useLayoutFlush(m9);
  const m11 = useStructuralSave(m10);
  const m12 = useUnloadFlush(m11);
  const m13 = useBootRunRef(m12);
  const m14 = useBootEffect(m13);
  const m15 = useBootRetryAndChooser(m14);
  const m16 = useWorkspaceSwitchFlow(m15);
  const m17 = useWorkspaceManageDeps(m16);
  const m18 = useLayoutImportExport(m17);
  const m19 = useSessionRows(m18);
  const m20 = useSessionRefresh(m19);
  const m21 = usePolledSessions(m20);
  const m22 = useLiveAgentPoll(m21);
  const m23 = useRestoreBannerState(m22);
  const m24 = useRestoreBannerActions(m23);
  const m25 = useDetailPaneState(m24);
  const m26 = useDrawerAndMenuState(m25);
  const m27 = useShellUiChannel(m26);
  const m28 = useWindowSwitchRedraw(m27);
  const m29 = useOverlayOwnership(m28);
  const m30 = useRestoreFocus(m29);
  const m31 = useWorkspaceDrawerHandlers(m30);
  const m32 = useSessionStateMaps(m31);
  const m33 = useBellAndCompletedState(m32);
  const m34 = useCommandCompleted(m33);
  const m35 = useQuotaBannerCandidates(m34);
  const m36 = useQuotaBannerTargets(m35);
  const m37 = useQuotaFailoverState(m36);
  const m38 = useQuotaFailoverConfirm(m37);
  const m39 = useClaudeAccountState(m38);
  const m40 = useClaudeNoticeActions(m39);
  const m41 = useClaudeContinue(m40);
  const m42 = usePrintableKeyAttention(m41);
  const m43 = usePruneClosedSessions(m42);
  const m44 = useWindowStates(m43);
  const m45 = useAttentionScan(m44);
  const m46 = useAttentionReasons(m45);
  const m47 = usePageAttention(m46);
  const m48 = useNeedsInputWiring(m47);
  const m49 = useGlowHudState(m48);
  const m50 = useHudTimer(m49);
  const m51 = usePopupDismiss(m50);
  const m52 = useCaretRect(m51);
  const m53 = useWhichKeyState(m52);
  const m54 = useWindowCreateAndNotices(m53);
  const m55 = useDefaultAgentLaunch(m54);
  const m56 = useAgentLaunchRef(m55);
  const m57 = useAgentWindowStart(m56);
  const m58 = useClaudeSignInAndRefs(m57);
  const m59 = useVoiceChannel(m58);
  const m60 = useMuxActionDispatch(m59);
  const m61 = useMuxActionRefSync(m60);
  const m62 = useGovernedToggle(m61);
  const m63 = usePaneContextMenu(m62);
  const m64 = useQuickSwitcher(m63);
  const m65 = useKeyDownHandler(m64);
  const m66 = usePageStyle(m65);
  const m67 = useOverflowItems(m66);
  const m68 = useSidebarModel(m67);
  const m69 = useSidebarActions(m68);
  const m70 = useSidebarElement(m69);
  const m71 = useAppStyle(m70);
  const page = usePersonaPaneApi(m71);
  const { bootError } = page;
  if (bootError) return renderBootError({ ...page, bootError });
  const { muxState } = page;
  if (page.booting || !muxState) return renderBooting(page);
  return renderTerminalPage({ ...page, muxState, activeWindow: getActiveWindow(muxState) });
}


export function TerminalPage() {
  const gate = useRoleGate("exec");
  if (isTerminalDemoMode()) {
    return <TerminalDemo />;
  }
  if (gate === "pending") return <TerminalRolePending />;
  if (gate === "failed") return <TerminalRoleUnknown />;
  if (gate === "denied") return <TerminalRoleLimited />;
  return (
    <TerminalErrorBoundary>
      <TerminalPageInner />
    </TerminalErrorBoundary>
  );
}

function TerminalRolePending() {
  return (
    <div
      role="status"
      aria-busy="true"
      style={{
        width: "100%",
        height: "100%",
        padding: 24,
        color: "var(--color-fg-3)",
        fontSize: 14,
      }}
    >
      Checking your role
    </div>
  );
}

function TerminalRoleUnknown() {
  return (
    <div
      role="status"
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        gap: 12,
        width: "100%",
        height: "100%",
        padding: 24,
        color: "var(--color-fg-3)",
        fontSize: 14,
      }}
    >
      <span>Could not read your role</span>
      <WhoamiRetryButton />
    </div>
  );
}

function TerminalRoleLimited() {
  const { role } = useWhoami();
  return (
    <div
      role="status"
      title={roleLimitText(role, "exec")}
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        width: "100%",
        height: "100%",
        padding: 24,
        color: "var(--color-fg-3)",
        fontSize: 14,
      }}
    >
      Your role cannot open a terminal
    </div>
  );
}

interface PaneHostProps {
  leaf: PaneLeaf;
  isFocused: boolean;
  config: TerminalConfig;
  theme: ITheme;
  status: SocketStatus | undefined;
  isAttention: boolean;
  attnReason: AttentionReason;
  governed: boolean;
  agentLive: boolean;
  focusLeaf: (leafId: string) => void;
  updateTitle: (leafId: string, t: string) => void;
  handleStatusChange: (leafId: string, s: SocketStatus) => void;
  setTermRef: (leafId: string, h: TerminalHandle | null) => void;
  onSessionState: (sessionId: string, state: SessionState) => void;
  onBellPending: (sessionId: string, pending: boolean) => void;
  onCommandCompleted: (sessionId: string) => void;
  onPrintableKey: () => void;
  opacity: number;
  onPaneAction: (
    action: PaneControlAction,
    leafId: string,
  ) => void;
  onOpenContextMenu: (leafId: string, point: { x: number; y: number }) => void;
  windowActive?: boolean;
}

function MissingSessionPane({
  isFocused,
  onClose,
}: {
  isFocused: boolean;
  onClose: () => void;
}) {
  return (
    <div
      role="status"
      className={isFocused ? "ghostmux-pane ghostmux-pane--focused" : "ghostmux-pane"}
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        gap: 10,
        width: "100%",
        height: "100%",
        color: "var(--color-fg-3)",
        fontFamily: "var(--ss-font-code)",
        fontSize: 12,
        textAlign: "center",
        padding: 16,
      }}
    >
      <div>Session expired — this terminal no longer exists on the server.</div>
      <button
        type="button"
        onClick={onClose}
        className="ss-btn ss-btn--sm"
      >
        Close pane
      </button>
    </div>
  );
}

function usePaneHostGlow(
  hostRef: React.RefObject<HTMLDivElement | null>,
  isAttention: boolean,
  attnReason: AttentionReason,
  agentLive: boolean,
  isFocused: boolean,
): void {
  useEffect(() => {
    const el = hostRef.current;
    if (!el) return;
    const stopPointer = attachPointerGlow(el, ".ghostmux-pane-host");
    const stopIntro = startSweep(el);
    return () => {
      stopPointer();
      stopIntro();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const el = hostRef.current;
    if (!el || !isAttention || attnReason === "none") return;
    return startSweep(el, { loop: true, periodMs: attnReason === "needs-response" ? 3750 : 5200, turn: true });
  }, [isAttention, attnReason]);

  useEffect(() => {
    const el = hostRef.current;
    if (!el || (isAttention && attnReason !== "none") || !agentLive) return;
    return startSweep(el, { loop: true, periodMs: 6000, turn: true, still: !isFocused });
  }, [isAttention, attnReason, agentLive, isFocused]);
}

function paneGlowOf(
  isAttention: boolean,
  attnReason: AttentionReason,
  agentLive: boolean,
): AttentionReason | "agent" | undefined {
  return isAttention && attnReason !== "none" ? attnReason : agentLive ? "agent" : undefined;
}

function paneHostClassName(isAttention: boolean, attnReason: AttentionReason): string {
  return [
    "ghostmux-pane-host",
    isAttention ? "ghostmux-pane-attention" : "",
    isAttention && attnReason !== "none" ? `ghostmux-pane-attention--${attnReason}` : "",
  ].filter(Boolean).join(" ");
}

function isPaneControlTarget(target: EventTarget): boolean {
  return target instanceof Element && target.closest(".ghostmux-pane-controls") !== null;
}

function openPaneHostMenu(
  e: React.MouseEvent,
  leafId: string,
  onOpenContextMenu: (leafId: string, point: { x: number; y: number }) => void,
): void {
  if (e.shiftKey) return;
  e.preventDefault();
  onOpenContextMenu(leafId, { x: e.clientX, y: e.clientY });
}

function paneStatusBadge(status: SocketStatus | undefined): React.ReactNode {
  if (status === "reconnecting") {
    return <div key="reconnecting" className="ghostmux-reconnect-badge">Reconnecting…</div>;
  }
  if (status === "error") {
    return <div key="error" className="ghostmux-reconnect-badge ghostmux-reconnect-badge--error">Connection error</div>;
  }
  return null;
}

export function chromeSessionKeyOf(leaf: PaneLeaf): string {
  return ownsLocalSession(leaf) ? leaf.sessionId : "";
}

function useLeafViewMode(leaf: PaneLeaf): [PaneViewMode, ((mode: PaneViewMode) => void) | undefined] {
  const [stored, setStored] = usePaneViewMode(leaf.id);
  if (isPeerSessionId(leaf.sessionId)) return ["terminal", undefined];
  return [stored, ownsLocalSession(leaf) ? setStored : undefined];
}

function PaneHost({
  leaf, isFocused, config, theme, status, isAttention, attnReason, governed, agentLive,
  focusLeaf, updateTitle, handleStatusChange, setTermRef,
  onSessionState, onBellPending, onCommandCompleted, onPrintableKey, opacity,
  onPaneAction, onOpenContextMenu, windowActive = true,
}: PaneHostProps) {
  const [hovered, setHovered] = useState(false);
  const [focusWithin, setFocusWithin] = useState(false);
  const revealed = hovered || focusWithin;
  const hostRef = useRef<HTMLDivElement>(null);
  const paneDnd = useContext(PaneChromeDndContext);
  const paneSwitches = useContext(PaneSwitchesContext);
  const [viewMode, setViewMode] = useLeafViewMode(leaf);
  const sessionKey = chromeSessionKeyOf(leaf);
  const claudeAccountLabel = useContext(ClaudeAccountChipContext)(sessionKey);
  const decision = useContext(DecisionBySessionContext)[sessionKey];
  const projectChip = useContext(ProjectChipContext)(sessionKey);
  const windowTabName = useContext(PaneTabNameContext);
  const paneTitle = paneDisplayTitle(leaf.tabName ?? windowTabName, leaf.title, sessionKey);
  const allowAllDomains = useLeafAllowAllOn(withoutPeerSession(leaf));
  const paneRun = usePaneRun(sessionKey);

  usePaneHostGlow(hostRef, isAttention, attnReason, agentLive, isFocused);

  const paneGlow = paneGlowOf(isAttention, attnReason, agentLive);

  return (
    <div
      ref={hostRef}
      className={paneHostClassName(isAttention, attnReason)}
      data-glow={paneGlow}
      onClick={() => focusLeaf(leaf.id)}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onFocus={(e) => {
        setFocusWithin(isPaneControlTarget(e.target));
      }}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setFocusWithin(false);
        }
      }}
      onContextMenu={(e) => openPaneHostMenu(e, leaf.id, onOpenContextMenu)}
    >
      <span className="ghostmux-glow-edge" aria-hidden="true" />
      <PaneControls
        zoomed={leaf.zoomed}
        revealed={revealed}
        attentionReason={attnReason}
        chromeDraggable={paneDnd !== null}
        onChromeDragStart={
          paneDnd
            ? (e) => paneDnd.onDragStart(leaf.id, e)
            : undefined
        }
        onChromeDragEnd={paneDnd?.onDragEnd}
        onSplitRight={() => onPaneAction("split-h", leaf.id)}
        onSplitDown={() => onPaneAction("split-v", leaf.id)}
        onPreviewRight={() => onPaneAction("preview-h", leaf.id)}
        onZoom={() => onPaneAction("zoom-pane", leaf.id)}
        onRefresh={() => onPaneAction("refresh-pane", leaf.id)}
        onClose={() => onPaneAction("close-pane", leaf.id)}
        governed={governed}
        onToggleGoverned={() => onPaneAction("toggle-governed", leaf.id)}
        claudeAccountLabel={claudeAccountLabel ?? undefined}
        projectChip={projectChip}
        title={paneTitle}
        sessionId={sessionKey}
        sessionMissing={leaf.sessionMissing}
        decision={decision}
        allowAllDomains={allowAllDomains}
        paneRun={paneRun}
        switches={windowActive && paneSwitches !== null ? paneSwitches(leaf.id) : null}
        showApiSwitch={windowActive}
        viewMode={viewMode}
        onViewModeChange={setViewMode}
        previewPane={!ownsLocalSession(leaf)}
        remotePane={isPeerSessionId(leaf.sessionId)}
      />
      {leaf.sessionMissing ? (
        <MissingSessionPane
          isFocused={isFocused}
          onClose={() => onPaneAction("close-pane", leaf.id)}
        />
      ) : (
        <PaneLeafView
          leaf={leaf}
          isFocused={isFocused}
          config={config}
          theme={theme}
          focusLeaf={focusLeaf}
          updateTitle={updateTitle}
          handleStatusChange={handleStatusChange}
          setTermRef={setTermRef}
          status={status}
          onSessionState={onSessionState}
          onBellPending={onBellPending}
          onCommandCompleted={onCommandCompleted}
          onPrintableKey={onPrintableKey}
          opacity={opacity}
          windowActive={windowActive}
          viewMode={viewMode}
        />
      )}
      <BangStrip sessionId={sessionKey} sessionMissing={leaf.sessionMissing} />
      {paneStatusBadge(status)}
    </div>
  );
}

function ZoomedPane({
  leaf, config, theme, isFocused,
  focusLeaf, updateTitle, handleStatusChange, setTermRef,
  onSessionState, onBellPending, onCommandCompleted, onPrintableKey,
  attentionSessionIds, attentionReasonBySessionId, governedBySessionId, agentLive, opacity,
  onPaneAction, onOpenContextMenu, windowActive = true,
}: {
  leaf: PaneLeaf;
  config: TerminalConfig;
  theme: ITheme;
  isFocused: boolean;
  focusLeaf: (leafId: string) => void;
  updateTitle: (leafId: string, t: string) => void;
  handleStatusChange: (leafId: string, s: SocketStatus) => void;
  setTermRef: (leafId: string, h: TerminalHandle | null) => void;
  onSessionState: (sessionId: string, state: SessionState) => void;
  onBellPending: (sessionId: string, pending: boolean) => void;
  onCommandCompleted: (sessionId: string) => void;
  onPrintableKey: () => void;
  attentionSessionIds: Set<string>;
  attentionReasonBySessionId: Record<string, AttentionReason>;
  governedBySessionId: Record<string, boolean>;
  agentLive: boolean;
  opacity: number;
  onPaneAction: (
    action: PaneControlAction,
    leafId: string,
  ) => void;
  onOpenContextMenu: (leafId: string, point: { x: number; y: number }) => void;
  windowActive?: boolean;
}) {
  const isAttention = attentionSessionIds.has(leaf.sessionId);
  const attnReason = attentionReasonBySessionId[leaf.sessionId] ?? "none";
  const governed = governedBySessionId[leaf.sessionId] ?? true;
  return (
    <PaneHost
      leaf={leaf}
      isFocused={isFocused}
      config={config}
      theme={theme}
      status={undefined}
      isAttention={isAttention}
      attnReason={attnReason}
      governed={governed}
      agentLive={agentLive}
      focusLeaf={focusLeaf}
      updateTitle={updateTitle}
      handleStatusChange={handleStatusChange}
      setTermRef={setTermRef}
      onSessionState={onSessionState}
      onBellPending={onBellPending}
      onCommandCompleted={onCommandCompleted}
      onPrintableKey={onPrintableKey}
      opacity={opacity}
      onPaneAction={onPaneAction}
      onOpenContextMenu={onOpenContextMenu}
      windowActive={windowActive}
    />
  );
}

interface PaneTreeViewProps {
  tree: PaneTree;
  focusedLeafId: string;
  config: TerminalConfig;
  theme: ITheme;
  leafStatuses: Map<string, SocketStatus>;
  focusLeaf: (leafId: string) => void;
  handleStatusChange: (leafId: string, s: SocketStatus) => void;
  setTermRef: (leafId: string, h: TerminalHandle | null) => void;
  updateTitle: (leafId: string, t: string) => void;
  updateRatio: (nodeId: string, r: number) => void;
  onSessionState: (sessionId: string, state: SessionState) => void;
  onBellPending: (sessionId: string, pending: boolean) => void;
  onCommandCompleted: (sessionId: string) => void;
  onPrintableKey: () => void;
  attentionSessionIds: Set<string>;
  attentionReasonBySessionId: Record<string, AttentionReason>;
  governedBySessionId: Record<string, boolean>;
  agentLive: boolean;
  opacity: number;
  onPaneAction: (
    action: PaneControlAction,
    leafId: string,
  ) => void;
  onOpenContextMenu: (leafId: string, point: { x: number; y: number }) => void;
  windowActive?: boolean;
}

function PaneTreeView({
  tree, focusedLeafId, config, theme, leafStatuses,
  focusLeaf, handleStatusChange, setTermRef, updateTitle, updateRatio,
  onSessionState, onBellPending, onCommandCompleted, onPrintableKey,
  attentionSessionIds, attentionReasonBySessionId, governedBySessionId, agentLive, opacity,
  onPaneAction, onOpenContextMenu, windowActive = true,
}: PaneTreeViewProps) {
  if (tree.type === "leaf") {
    const isFocused = tree.id === focusedLeafId;
    const status = leafStatuses.get(tree.id);
    const isAttention = attentionSessionIds.has(tree.sessionId);
    const attnReason = attentionReasonBySessionId[tree.sessionId] ?? "none";
    const governed = governedBySessionId[tree.sessionId] ?? true;
    return (
      <PaneHost
        leaf={tree}
        isFocused={isFocused}
        config={config}
        theme={theme}
        status={status}
        isAttention={isAttention}
        attnReason={attnReason}
        governed={governed}
        agentLive={agentLive}
        focusLeaf={focusLeaf}
        updateTitle={updateTitle}
        handleStatusChange={handleStatusChange}
        setTermRef={setTermRef}
        onSessionState={onSessionState}
        onBellPending={onBellPending}
        onCommandCompleted={onCommandCompleted}
        onPrintableKey={onPrintableKey}
        opacity={opacity}
        onPaneAction={onPaneAction}
        onOpenContextMenu={onOpenContextMenu}
        windowActive={windowActive}
      />
    );
  }

  return (
    <SplitNode
      node={tree}
      focusedLeafId={focusedLeafId}
      config={config}
      theme={theme}
      leafStatuses={leafStatuses}
      focusLeaf={focusLeaf}
      handleStatusChange={handleStatusChange}
      setTermRef={setTermRef}
      updateTitle={updateTitle}
      updateRatio={updateRatio}
      onSessionState={onSessionState}
      onBellPending={onBellPending}
      onCommandCompleted={onCommandCompleted}
      onPrintableKey={onPrintableKey}
      attentionSessionIds={attentionSessionIds}
      attentionReasonBySessionId={attentionReasonBySessionId}
      governedBySessionId={governedBySessionId}
      agentLive={agentLive}
      opacity={opacity}
      onPaneAction={onPaneAction}
      onOpenContextMenu={onOpenContextMenu}
      windowActive={windowActive}
    />
  );
}

interface PaneLeafViewProps {
  leaf: PaneLeaf;
  isFocused: boolean;
  config: TerminalConfig;
  theme: ITheme;
  focusLeaf: (leafId: string) => void;
  updateTitle: (leafId: string, t: string) => void;
  handleStatusChange: (leafId: string, s: SocketStatus) => void;
  setTermRef: (leafId: string, h: TerminalHandle | null) => void;
  status: SocketStatus | undefined;
  onSessionState: (sessionId: string, state: SessionState) => void;
  onBellPending?: (sessionId: string, pending: boolean) => void;
  onCommandCompleted?: (sessionId: string) => void;
  onPrintableKey: () => void;
  opacity: number;
  windowActive?: boolean;
  viewMode?: PaneViewMode;
}

const CHAT_SUBMIT_DELAY_MS = 40;

const PANE_BODY_STYLE = {
  display: "flex",
  flexDirection: "column",
  flex: 1,
  minHeight: 0,
  width: "100%",
} as const;

const PANE_TERMINAL_HIDDEN_STYLE = {
  ...PANE_BODY_STYLE,
  position: "absolute",
  inset: 0,
  pointerEvents: "none",
  ...OUT_OF_LAYOUT_STYLE,
  visibility: "hidden",
} as const;

const PreviewLeafView = memo(function PreviewLeafView({
  leafId, url, isFocused,
}: { leafId: string; url: string; isFocused: boolean }) {
  const setUrl = useContext(PreviewUrlChangeContext);
  const onUrlChange = useCallback((next: string) => setUrl(leafId, next), [leafId, setUrl]);
  return (
    <PreviewPane
      url={url}
      dashboardOrigin={window.location.origin}
      focused={isFocused}
      onUrlChange={onUrlChange}
    />
  );
});

const ProjectPreviewLeafView = memo(function ProjectPreviewLeafView({ project }: { project: string }) {
  const host = useContext(PreviewHostContext);
  return (
    <PreviewView
      projectDir={project}
      dashboardOrigin={window.location.origin}
      active
      onOpenLog={host.openLog}
    />
  );
});

const PaneLeafView = memo(function PaneLeafView(props: PaneLeafViewProps) {
  const { leaf, isFocused } = props;
  if (isPreviewLeaf(leaf) && leaf.preview.project !== undefined) {
    return <ProjectPreviewLeafView project={leaf.preview.project} />;
  }
  if (isPreviewLeaf(leaf)) {
    return <PreviewLeafView leafId={leaf.id} url={leaf.preview.url} isFocused={isFocused} />;
  }
  return <TerminalLeafView {...props} />;
});

interface PaneViewBodyProps {
  viewMode: PaneViewMode;
  sessionId: string;
  windowActive: boolean;
  isFocused: boolean;
  chatRefresh: number;
  sessionState: SessionState | undefined;
  browserUrl: string;
  onChatSend: (text: string) => Promise<boolean>;
  onSendKeys: (keys: string) => boolean;
  onOpenPreview: (url: string) => void;
  onBrowserUrlChange: (url: string) => void;
}

function PaneViewBody({
  viewMode, sessionId, windowActive, isFocused, chatRefresh, sessionState, browserUrl,
  onChatSend, onSendKeys, onOpenPreview, onBrowserUrlChange,
}: PaneViewBodyProps) {
  switch (viewMode) {
    case "preview":
      return (
        <div style={PANE_BODY_STYLE}>
          <PaneSessionPreview sessionId={sessionId} active={windowActive} />
        </div>
      );
    case "chat":
      return (
        <div style={PANE_BODY_STYLE}>
          <ChatView
            sessionId={sessionId}
            active={windowActive}
            onSend={onChatSend}
            refreshKey={chatRefresh}
            sessionState={sessionState}
            onSendKeys={onSendKeys}
            onOpenPreview={onOpenPreview}
          />
        </div>
      );
    case "browser":
      return (
        <div style={PANE_BODY_STYLE}>
          <PreviewPane
            url={browserUrl}
            dashboardOrigin={window.location.origin}
            focused={isFocused}
            onUrlChange={onBrowserUrlChange}
          />
        </div>
      );
    default:
      return null;
  }
}

const TerminalLeafView = memo(function TerminalLeafView({
  leaf, isFocused, config, theme,
  focusLeaf, updateTitle, handleStatusChange, setTermRef,
  onSessionState, onBellPending, onCommandCompleted, onPrintableKey, opacity,
  windowActive = true, viewMode = "terminal",
}: PaneLeafViewProps) {
  const id = leaf.id;
  const sessionId = leaf.sessionId;
  const onTitle = useCallback((t: string) => updateTitle(id, t), [id, updateTitle]);
  const onFocus = useCallback(() => focusLeaf(id), [id, focusLeaf]);
  const onStatus = useCallback((s: SocketStatus) => handleStatusChange(id, s), [id, handleStatusChange]);
  const termRef = useRef<TerminalHandle | null>(null);
  const onRef = useCallback((h: TerminalHandle | null) => {
    termRef.current = h;
    setTermRef(id, h);
  }, [id, setTermRef]);
  const onChatSend = useCallback(
    (text: string): Promise<boolean> => submitChatText(() => termRef.current, text, CHAT_SUBMIT_DELAY_MS, sleepFor),
    [],
  );
  const chatMode = viewMode === "chat";
  const overlayMode = viewMode !== "terminal";
  const termProps = paneTerminalProps({ windowActive, isFocused, chatMode: overlayMode });
  const [chatRefresh, setChatRefresh] = useState(0);
  const [sessionState, setSessionState] = useState<SessionState | undefined>(undefined);
  const [browserUrl, setBrowserUrl] = usePaneBrowserUrl(id);
  const chatModeRef = useRef(false);
  chatModeRef.current = chatMode;
  const onSendKeys = useCallback((keys: string): boolean => termRef.current?.trySendInput(keys) ?? false, []);
  const onOpenPreview = useCallback(
    (url: string) => {
      const check = checkPreviewUrl(url, window.location.origin);
      if (!check.ok) return;
      setBrowserUrl(check.url);
      setPaneViewMode(id, "browser");
    },
    [id, setBrowserUrl],
  );
  const onSessState = useCallback(
    (st: SessionState) => {
      if (chatModeRef.current) setChatRefresh((n) => n + 1);
      setSessionState(st);
      onSessionState(sessionId, st);
    },
    [sessionId, onSessionState],
  );
  const onBell = useCallback(
    (pending: boolean) => onBellPending?.(sessionId, pending),
    [sessionId, onBellPending],
  );
  const onCmdCompleted = useCallback(
    () => onCommandCompleted?.(sessionId),
    [sessionId, onCommandCompleted],
  );
  const onOutputTick = useCallback(() => {
    if (chatModeRef.current) setChatRefresh((n) => n + 1);
  }, []);

  const terminal = (
    <Terminal
      ref={onRef}
      key={id}
      sessionId={leaf.sessionId}
      theme={theme}
      fontFamily={config.fontFamily}
      fontSize={config.fontSize}
      onTitle={onTitle}
      onFocus={onFocus}
      onStatusChange={onStatus}
      onSessionState={onSessState}
      onBellPending={onBell}
      onCommandCompleted={onCmdCompleted}
      onOutputTick={onOutputTick}
      onPrintableKey={onPrintableKey}
      className={isFocused ? "ghostmux-pane ghostmux-pane--focused" : "ghostmux-pane"}
      opacity={opacity}
      windowActive={termProps.windowActive}
      attachPriority={termProps.attachPriority}
    />
  );
  return (
    <>
      <div style={overlayMode ? PANE_TERMINAL_HIDDEN_STYLE : PANE_BODY_STYLE}>{terminal}</div>
      <PaneViewBody
        viewMode={viewMode}
        sessionId={sessionId}
        windowActive={windowActive}
        isFocused={isFocused}
        chatRefresh={chatRefresh}
        sessionState={sessionState}
        browserUrl={browserUrl}
        onChatSend={onChatSend}
        onSendKeys={onSendKeys}
        onOpenPreview={onOpenPreview}
        onBrowserUrlChange={setBrowserUrl}
      />
    </>
  );
});

function trackGutterDrag(
  container: HTMLDivElement,
  draggingRef: React.MutableRefObject<boolean>,
  isHorizontal: boolean,
  nodeId: string,
  updateRatio: (nodeId: string, ratio: number) => void,
): void {
  const onMouseMove = (me: MouseEvent) => {
    if (!draggingRef.current) return;
    const rect = container.getBoundingClientRect();
    let ratio: number;
    if (isHorizontal) {
      ratio = (me.clientX - rect.left) / rect.width;
    } else {
      ratio = (me.clientY - rect.top) / rect.height;
    }
    updateRatio(nodeId, ratio);
  };
  const onMouseUp = () => {
    draggingRef.current = false;
    window.removeEventListener("mousemove", onMouseMove);
    window.removeEventListener("mouseup", onMouseUp);
  };
  window.addEventListener("mousemove", onMouseMove);
  window.addEventListener("mouseup", onMouseUp);
}

function SplitNode({
  node, focusedLeafId, config, theme, leafStatuses,
  focusLeaf, handleStatusChange, setTermRef, updateTitle, updateRatio,
  onSessionState, onBellPending, onCommandCompleted, onPrintableKey,
  attentionSessionIds, attentionReasonBySessionId, governedBySessionId, agentLive, opacity,
  onPaneAction, onOpenContextMenu, windowActive = true,
}: Omit<PaneTreeViewProps, "tree"> & { node: PaneNode }) {
  const containerRef = useRef<HTMLDivElement>(null);
  const draggingRef = useRef(false);

  const narrow = useNarrowViewport();
  const isHorizontal = node.direction === "h" && !narrow;
  const firstSize = `${node.ratio * 100}%`;

  const onGutterMouseDown = useCallback(
    (e: React.MouseEvent) => {
      e.preventDefault();
      draggingRef.current = true;
      const container = containerRef.current;
      if (!container) return;
      trackGutterDrag(container, draggingRef, isHorizontal, node.id, updateRatio);
    },
    [isHorizontal, node.id, updateRatio],
  );

  const commonChildStyle: React.CSSProperties = {
    position: "relative",
    overflow: "hidden",
    flexShrink: 0,
    ...(narrow ? { minHeight: 160 } : {}),
  };

  return (
    <div
      ref={containerRef}
      style={{
        position: "absolute",
        inset: 0,
        display: "flex",
        flexDirection: isHorizontal ? "row" : "column",
      }}
    >
      <div style={{ ...commonChildStyle, [isHorizontal ? "width" : "height"]: firstSize }}>
        <PaneTreeView
          tree={node.first}
          focusedLeafId={focusedLeafId}
          config={config}
          theme={theme}
          leafStatuses={leafStatuses}
          focusLeaf={focusLeaf}
          handleStatusChange={handleStatusChange}
          setTermRef={setTermRef}
          updateTitle={updateTitle}
          updateRatio={updateRatio}
          onSessionState={onSessionState}
          onBellPending={onBellPending}
          onCommandCompleted={onCommandCompleted}
          onPrintableKey={onPrintableKey}
          attentionSessionIds={attentionSessionIds}
          attentionReasonBySessionId={attentionReasonBySessionId}
          governedBySessionId={governedBySessionId}
          agentLive={agentLive}
          opacity={opacity}
          onPaneAction={onPaneAction}
          onOpenContextMenu={onOpenContextMenu}
          windowActive={windowActive}
        />
      </div>

      <div
        className="ghostmux-pane-split"
        onMouseDown={onGutterMouseDown}
        style={{
          [isHorizontal ? "width" : "height"]: narrow ? 1 : 4,
          cursor: isHorizontal ? "col-resize" : "row-resize",
          flexShrink: 0,
          zIndex: 1,
        }}
      />

      <div style={{ ...commonChildStyle, flex: 1 }}>
        <PaneTreeView
          tree={node.second}
          focusedLeafId={focusedLeafId}
          config={config}
          theme={theme}
          leafStatuses={leafStatuses}
          focusLeaf={focusLeaf}
          handleStatusChange={handleStatusChange}
          setTermRef={setTermRef}
          updateTitle={updateTitle}
          updateRatio={updateRatio}
          onSessionState={onSessionState}
          onBellPending={onBellPending}
          onCommandCompleted={onCommandCompleted}
          onPrintableKey={onPrintableKey}
          attentionSessionIds={attentionSessionIds}
          attentionReasonBySessionId={attentionReasonBySessionId}
          governedBySessionId={governedBySessionId}
          agentLive={agentLive}
          opacity={opacity}
          onPaneAction={onPaneAction}
          onOpenContextMenu={onOpenContextMenu}
          windowActive={windowActive}
        />
      </div>
    </div>
  );
}

const CHOOSER_HEADING_ID = "ghostmux-chooser-heading";

function chooserRowDomId(rowId: string): string {
  return `ghostmux-chooser-row-${rowId}`;
}

const SENTINEL_STYLE: React.CSSProperties = {
  position: "absolute",
  width: 0,
  height: 0,
  overflow: "hidden",
  opacity: 0,
  pointerEvents: "none",
};

const PREVIEW_MIRROR_MS = 400;

interface PreviewLook {
  theme: ITheme;
  fontFamily: string;
  fontSize: number;
}

type PreviewTerminalFactory = (look: PreviewLook) => XTerm;

const DEFAULT_PREVIEW_LOOK: PreviewLook = {
  theme: {},
  fontFamily: DEFAULT_XTERM_FONT_FAMILY,
  fontSize: 13,
};

function resolvePreviewFont(look: PreviewLook): PreviewLook {
  const fontFamily = resolveXtermFontFamily(look.fontFamily);
  return fontFamily === look.fontFamily ? look : {...look, fontFamily};
}

function createPreviewTerminal(look: PreviewLook): XTerm {
  const term = new XTerm(previewTerminalOptions(look));
  term.loadAddon(new Unicode11Addon());
  term.unicode.activeVersion = "11";
  term.parser.registerCsiHandler({ prefix: "?", final: "h" }, csiSyncOutputHandler);
  term.parser.registerCsiHandler({ prefix: "?", final: "l" }, csiSyncOutputHandler);
  return term;
}

type PreviewSnapshotState = "idle" | "loading" | "empty" | "error" | "ready";

type PaneSnapshotFn = (sessionId: string) => ScreenSnapshot | null;

function usePreviewSource(
  paneSnapshot: PaneSnapshotFn | undefined,
  live: boolean,
  sessionId: string,
) {
  const paneSnapshotRef = useRef(paneSnapshot);
  paneSnapshotRef.current = paneSnapshot;
  const mirrored = useMemo(
    () => live && (paneSnapshotRef.current?.(sessionId) ?? null) !== null,
    [live, sessionId],
  );
  return { paneSnapshotRef, mirrored, attach: live && !mirrored };
}

function usePreviewRepaint(
  gate: PreviewRepaintGate,
  sessionId: string,
  attach: boolean,
): () => boolean {
  return () => gate.take(sessionId, attach);
}

function useMirrorPaint({
  mirrored,
  term,
  sessionId,
  paneSnapshotRef,
  rescaleRef,
  setHasScreen,
}: {
  mirrored: boolean;
  term: XTerm | null;
  sessionId: string;
  paneSnapshotRef: React.MutableRefObject<PaneSnapshotFn | undefined>;
  rescaleRef: React.MutableRefObject<() => void>;
  setHasScreen: (value: boolean) => void;
}): void {
  useEffect(() => {
    if (!mirrored || term === null) return;
    let last = "";
    const paint = () => {
      const snap = paneSnapshotRef.current?.(sessionId) ?? null;
      if (snap === null) return;
      if (snap.cols !== term.cols || snap.rows !== term.rows) {
        term.resize(snap.cols, snap.rows);
      }
      if (snap.data !== last) {
        last = snap.data;
        term.write(snap.data);
      }
      setHasScreen(true);
      rescaleRef.current();
    };
    paint();
    const timer = setInterval(paint, PREVIEW_MIRROR_MS);
    return () => clearInterval(timer);
  }, [mirrored, term, sessionId, paneSnapshotRef, rescaleRef, setHasScreen]);
}

function liveNote(status: SocketStatus, hasScreen: boolean): string | null {
  if (hasScreen) return null;
  return status === "error" || status === "closed" ? "Preview unavailable." : "Loading preview…";
}

function snapshotNote(snapshot: PreviewSnapshotState): string | null {
  if (snapshot === "empty") return "No output yet.";
  if (snapshot === "error") return "Preview unavailable.";
  return snapshot === "ready" ? null : "Loading preview…";
}

function previewMessage(v: {
  failed: boolean;
  mirrored: boolean;
  live: boolean;
  status: SocketStatus;
  hasScreen: boolean;
  snapshot: PreviewSnapshotState;
}): string | null {
  if (v.failed) return "Preview unavailable.";
  if (v.live) return liveNote(v.mirrored ? "connecting" : v.status, v.hasScreen);
  return snapshotNote(v.snapshot);
}

function previewDim(v: {
  stale: boolean;
  mirrored: boolean;
  live: boolean;
  status: SocketStatus;
  snapshot: PreviewSnapshotState;
}): boolean {
  if (v.stale) return true;
  if (v.live) return !v.mirrored && v.status !== "connected";
  return v.snapshot !== "ready";
}

const CHOOSER_COPY: Record<
  ChooserMode,
  { title: string; placeholder: string; listLabel: string; footer: string }
> = {
  sessions: {
    title: "Choose session",
    placeholder: "type to search windows, panes and paths",
    listLabel: "Sessions",
    footer: "↑/k · ↓/j · g/G · Enter=attach · x=kill · Esc=close",
  },
  tree: {
    title: "Choose tree",
    placeholder: "type to search windows, panes and paths",
    listLabel: "Window tree",
    footer: "↑↓ move · ←→ fold · Enter switch · type to search · Del close · Esc clear/close",
  },
  find: {
    title: "Find window",
    placeholder: "type to search window titles",
    listLabel: "Windows",
    footer: "↑↓ move · Enter switch · type to search titles · Esc clear/close",
  },
};

function chooserRows(
  mode: ChooserMode,
  treeModel: Parameters<typeof flattenChooseTree>[0],
  expanded: Parameters<typeof flattenChooseTree>[1],
  query: string,
): ChooseTreeNode[] {
  return mode === "find"
    ? flattenFindWindows(treeModel, query)
    : flattenChooseTree(treeModel, expanded, query);
}

function ChooserPreview({
  sessionId,
  live,
  stale,
  look,
  createTerminal,
  paneSnapshot,
  repaintGate,
}: {
  sessionId: string;
  live: boolean;
  stale: boolean;
  look: PreviewLook;
  createTerminal?: PreviewTerminalFactory;
  paneSnapshot?: PaneSnapshotFn | undefined;
  repaintGate: PreviewRepaintGate;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const hostRef = useRef<HTMLDivElement>(null);
  const rescaleRef = useRef<() => void>(() => {});
  const [failed, setFailed] = useState(false);
  const [hasScreen, setHasScreen] = useState(false);
  const [snapshot, setSnapshot] = useState<PreviewSnapshotState>("idle");
  const { paneSnapshotRef, mirrored, attach } = usePreviewSource(paneSnapshot, live, sessionId);

  const term = usePreviewXterm({ look, createTerminal, hostRef, boxRef, rescaleRef, setFailed });

  const shouldRepaint = usePreviewRepaint(repaintGate, sessionId, attach);
  const { status } = useTerminalSocket({
    sessionId,
    terminal: attach ? term : null,
    readOnly: true,
    shouldRepaint,
  });

  useMirrorPaint({ mirrored, term, sessionId, paneSnapshotRef, rescaleRef, setHasScreen });

  useEffect(() => {
    if (!attach) return;
    if (status === "connected") {
      setHasScreen(true);
      rescaleRef.current();
    }
  }, [attach, status]);

  useDormantSnapshot({ live, term, sessionId, rescaleRef, setHasScreen, setSnapshot });

  const message = previewMessage({ failed, mirrored, live, status, hasScreen, snapshot });
  const dim = previewDim({ stale, mirrored, live, status, snapshot });

  return (
    <div
      ref={boxRef}
      className="ghostmux-chooser-preview-live"
      style={look.theme.background !== undefined ? { background: look.theme.background } : undefined}
    >
      <div
        ref={hostRef}
        aria-hidden="true"
        className={
          dim
            ? "ghostmux-chooser-preview-xterm ghostmux-chooser-preview-xterm--stale"
            : "ghostmux-chooser-preview-xterm"
        }
      />
      {message !== null && (
        <div className="ghostmux-chooser-preview-empty" role="status">
          {message}
        </div>
      )}
    </div>
  );
}

function openPreviewTerminal(
  createTerminal: PreviewTerminalFactory | undefined,
  look: PreviewLook,
  host: HTMLDivElement,
): XTerm | null {
  let created: XTerm | null = null;
  try {
    created = (createTerminal ?? createPreviewTerminal)(resolvePreviewFont(look));
    created.open(host);
  } catch {
    created?.dispose();
    return null;
  }
  return created;
}

function makePreviewRescale(
  host: HTMLDivElement,
  boxRef: React.RefObject<HTMLDivElement | null>,
  xterm: XTerm,
): () => void {
  return () => {
    const box = boxRef.current;
    if (!box) return;
    const screen = host.querySelector<HTMLElement>(".xterm-screen");
    const sized = screen !== null && screen.offsetWidth > 0 ? screen : xterm.element;
    if (!sized) return;
    const place = previewPlacement(
      { width: box.clientWidth, height: box.clientHeight },
      { width: sized.offsetWidth, height: sized.offsetHeight },
    );
    if (place !== null) {
      host.style.transform = `translate(${place.x}px, ${place.y}px) scale(${place.scale})`;
    }
  };
}

function usePreviewXterm({
  look,
  createTerminal,
  hostRef,
  boxRef,
  rescaleRef,
  setFailed,
}: {
  look: PreviewLook;
  createTerminal: PreviewTerminalFactory | undefined;
  hostRef: React.RefObject<HTMLDivElement | null>;
  boxRef: React.RefObject<HTMLDivElement | null>;
  rescaleRef: React.MutableRefObject<() => void>;
  setFailed: (value: boolean) => void;
}): XTerm | null {
  const [term, setTerm] = useState<XTerm | null>(null);
  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const xterm = openPreviewTerminal(createTerminal, look, host);
    if (xterm === null) {
      setFailed(true);
      return;
    }
    xterm.textarea?.setAttribute("tabindex", "-1");

    const rescale = makePreviewRescale(host, boxRef, xterm);
    rescaleRef.current = rescale;
    let rafId = 0;
    const resizeSub = xterm.onResize(() => {
      cancelAnimationFrame(rafId);
      rafId = requestAnimationFrame(rescale);
    });
    rafId = requestAnimationFrame(rescale);
    let observer: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(rescale);
      if (boxRef.current) observer.observe(boxRef.current);
    }
    setTerm(xterm);

    return () => {
      cancelAnimationFrame(rafId);
      observer?.disconnect();
      resizeSub.dispose();
      rescaleRef.current = () => {};
      setTerm(null);
      xterm.dispose();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return term;
}

function useDormantSnapshot({
  live,
  term,
  sessionId,
  rescaleRef,
  setHasScreen,
  setSnapshot,
}: {
  live: boolean;
  term: XTerm | null;
  sessionId: string;
  rescaleRef: React.MutableRefObject<() => void>;
  setHasScreen: (value: boolean) => void;
  setSnapshot: (value: PreviewSnapshotState) => void;
}): void {
  useEffect(() => {
    if (live || term === null) return;
    if (isPeerSessionId(sessionId)) return;
    const controller = new AbortController();
    setSnapshot("loading");
    void (async () => {
      const result = await fetchSessionPreviewEx(sessionId, controller.signal, "full");
      if (controller.signal.aborted) return;
      if (result.kind !== "success") {
        setSnapshot("error");
        return;
      }
      if (result.data.preview.trim().length === 0) {
        setSnapshot("empty");
        return;
      }
      term.resize(result.data.cols, result.data.rows);
      term.reset();
      term.write(result.data.preview);
      setHasScreen(true);
      setSnapshot("ready");
      rescaleRef.current();
    })();
    return () => controller.abort();
  }, [live, term, sessionId]);
}

function ChooserHighlight({
  text,
  ranges,
}: {
  text: string;
  ranges: readonly TextRange[];
}) {
  if (ranges.length === 0) return <>{text}</>;
  return (
    <>
      {highlightSegments(text, ranges).map((seg, i) =>
        seg.hit ? (
          <mark key={i} className="ghostmux-chooser-hit">
            {seg.text}
          </mark>
        ) : (
          <Fragment key={i}>{seg.text}</Fragment>
        ),
      )}
    </>
  );
}

function ChooserRowIcon({ agent }: { agent: string }) {
  const isAgent = agent !== "";
  return (
    <span
      className={`ghostmux-chooser-row-icon ghostmux-chooser-row-icon--${isAgent ? "agent" : "shell"}`}
      role="img"
      aria-label={isAgent ? `Agent ${agent}` : "Shell"}
      title={isAgent ? `Agent: ${agent}` : "Shell"}
    >
      {isAgent ? "◆" : "❯"}
    </span>
  );
}

const CHOOSER_ACCOUNT_CHIP_CLASS =
  "ghostmux-chooser-row-badge ghostmux-chooser-row-badge--account";

function ChooserRowAccountChip({
  node,
  windows,
}: {
  node: Parameters<typeof chooserRowAccountLabel>[0];
  windows: Parameters<typeof chooserRowAccountLabel>[1];
}) {
  const chipFor = useContext(ClaudeAccountChipContext);
  return (
    <AccountChip
      className={CHOOSER_ACCOUNT_CHIP_CLASS}
      label={chooserRowAccountLabel(node, windows, chipFor)}
    />
  );
}

interface SessionListSidebarProps {
  sessions: SessionInfo[];
  loading: boolean;
  emergencySince?: Readonly<Record<string, number>>;
  mode?: ChooserMode;
  chooseTree?: ChooseTreeModel;
  muxWindowCount?: number;
  focusedSessionId?: string;
  onRefresh: () => void;
  onAttach: (id: string) => void;
  onKill: (id: string) => Promise<KillSessionResult>;
  onRename: (id: string, title: string) => void;
  onClose: () => void;
  onSelectWindow?: (windowId: string) => void;
  onSelectPane?: (leafId: string) => void;
  onCloseWindow?: (windowId: string) => void;
  onClosePane?: (leafId: string) => void;
  previewLook?: PreviewLook;
  previewTerminalFactory?: PreviewTerminalFactory;
  paneSnapshot?: PaneSnapshotFn;
  onSessionsRemoved?: (ids: string[]) => void;
}

export function SessionListSidebar(props: SessionListSidebarProps) {
  const v = useChooserView(props);
  const {
    props: { onClose },
    filterInputRef,
    rowsListRef,
    batchInFlight,
  } = v;
  return (
    <div
      className="ghostmux-chooser-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget && !batchInFlight) onClose();
      }}
    >
      <div
        tabIndex={0}
        style={SENTINEL_STYLE}
        onFocus={() => (filterInputRef.current ?? rowsListRef.current)?.focus()}
      />

      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={CHOOSER_HEADING_ID}
        data-ghostmux-chooser="true"
        className="ghostmux-chooser-card"
        tabIndex={-1}
        onFocus={(e) => {
          if (chooserFocusShouldReturn(e.target, e.currentTarget)) {
            rowsListRef.current?.focus();
          }
        }}
        onKeyDown={v.onContainerKeyDown}
        onPaste={v.onContainerPaste}
        onClick={(e) => e.stopPropagation()}
      >
        {renderChooserHeader(v)}
        {renderChooserSearch(v)}
        {renderChooserBulkBar(v)}
        {renderChooserBatchConfirm(v)}
        {renderChooserBatchError(v)}
        {renderChooserKillError(v)}
        {renderChooserBody(v)}
        {renderChooserFooter(v)}
      </div>

      <div
        tabIndex={0}
        style={SENTINEL_STYLE}
        onFocus={() => (filterInputRef.current ?? rowsListRef.current)?.focus()}
      />
    </div>
  );
}

type ChooserPendingFocus = { kind: "filter" } | { kind: "kill"; id: string } | null;

function initialChooserOpen(
  mode: ChooserMode,
  treeModel: ChooseTreeModel,
  sessions: SessionInfo[],
  focusedSessionId: string | undefined,
) {
  return mode !== "sessions"
    ? chooseTreeInitialState(treeModel)
    : {
        expanded: new Set<string>(),
        selectedId:
          sessions.find((s) => s.id === focusedSessionId)?.id ??
          sessions[0]?.id ??
          null,
      };
}

function useChooserCore(props: SessionListSidebarProps) {
  const {
    sessions,
    mode = "sessions",
    chooseTree,
    muxWindowCount: muxWindowCountProp,
    focusedSessionId,
    emergencySince,
  } = props;
  const [repaintGate] = useState(createPreviewRepaintGate);
  const isTreeMode = mode !== "sessions";
  const copy = CHOOSER_COPY[mode];
  const claudeChipFor = useContext(ClaudeAccountChipContext);
  const treeModel = useMemo(
    () => chooseTree ?? buildChooseTreeModel(sessions, [], null, {}, emergencySince),
    [chooseTree, sessions, emergencySince],
  );
  const muxWindowCount = muxWindowCountProp ?? treeModel.windows.length;
  const [filter, setFilter] = useState("");
  const [treeQuery, setTreeQuery] = useState("");
  const [initialOpen] = useState(() =>
    initialChooserOpen(mode, treeModel, sessions, focusedSessionId),
  );
  const [selectedId, setSelectedId] = useState<string | null>(
    initialOpen.selectedId,
  );
  const [expanded, setExpanded] = useState<Set<string>>(initialOpen.expanded);
  const [killConfirm, setKillConfirm] = useState<KillConfirmState>(KILL_CONFIRM_IDLE);
  const [killError, setKillError] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameVal, setRenameVal] = useState("");

  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [batchError, setBatchError] = useState<
    { failures: { id: string; error: string }[] } | null
  >(null);
  const [batchInFlight, setBatchInFlight] = useState(false);

  const filterInputRef = useRef<HTMLInputElement>(null);
  const rowsListRef = useRef<HTMLDivElement>(null);
  const killButtonRefs = useRef(new Map<string, HTMLButtonElement>());
  const pendingFocusRef = useRef<ChooserPendingFocus>(null);
  const killInFlightRef = useRef(false);
  const batchInFlightRef = useRef(false);
  const isMountedRef = useRef(true);

  return {
    props,
    sessions,
    mode,
    emergencySince,
    repaintGate,
    isTreeMode,
    copy,
    claudeChipFor,
    treeModel,
    muxWindowCount,
    filter,
    setFilter,
    treeQuery,
    setTreeQuery,
    selectedId,
    setSelectedId,
    expanded,
    setExpanded,
    killConfirm,
    setKillConfirm,
    killError,
    setKillError,
    renamingId,
    setRenamingId,
    renameVal,
    setRenameVal,
    selectedIds,
    setSelectedIds,
    batchError,
    setBatchError,
    batchInFlight,
    setBatchInFlight,
    filterInputRef,
    rowsListRef,
    killButtonRefs,
    pendingFocusRef,
    killInFlightRef,
    batchInFlightRef,
    isMountedRef,
  };
}

type ChooserCore = ReturnType<typeof useChooserCore>;

function useChooserPreviewTarget(c: ChooserCore) {
  const { isTreeMode, treeModel, selectedId } = c;
  const [previewTargetId, setPreviewTargetId] = useState<string | null>(null);
  const [shownTargetId, setShownTargetId] = useState<string | null>(null);
  const retargetRef = useRef<RetargetDebouncer | null>(null);

  const showPreviewFor = useCallback((id: string) => {
    setPreviewTargetId((prev) => (prev === id ? prev : id));
  }, []);

  useEffect(() => {
    const debouncer = createRetargetDebouncer({
      delayMs: PREVIEW_RETARGET_DEBOUNCE_MS,
      onCommit: setShownTargetId,
      setTimer: (fn, ms) => after(ms, fn),
      clearTimer: (handle) => (handle as () => void)(),
    });
    retargetRef.current = debouncer;
    return () => {
      debouncer.cancel();
      retargetRef.current = null;
    };
  }, []);

  useEffect(() => {
    retargetRef.current?.target(previewTargetId);
  }, [previewTargetId]);

  const previewSessionIdFor = useCallback(
    (rowId: string | null): string | null => {
      if (rowId === null) return null;
      return isTreeMode ? chooseTreePreviewSessionId(rowId, treeModel) : rowId;
    },
    [isTreeMode, treeModel],
  );

  const onListMouseLeave = useCallback(() => {
    const sid = previewSessionIdFor(selectedId);
    if (sid !== null) {
      showPreviewFor(sid);
    } else {
      setPreviewTargetId(null);
    }
  }, [selectedId, showPreviewFor, previewSessionIdFor]);

  useEffect(() => {
    const sid = previewSessionIdFor(selectedId);
    if (sid !== null) showPreviewFor(sid);
  }, [selectedId, showPreviewFor, previewSessionIdFor]);

  return { previewTargetId, shownTargetId, showPreviewFor, previewSessionIdFor, onListMouseLeave };
}

function useChooserPopulate(c: ChooserCore) {
  const {
    isMountedRef, rowsListRef, selectedId, mode, treeModel, sessions, setExpanded, setSelectedId,
  } = c;
  useEffect(() => {
    isMountedRef.current = true;
    return () => { isMountedRef.current = false; };
  }, []);

  useEffect(() => {
    rowsListRef.current?.focus();
  }, []);

  useEffect(() => {
    if (selectedId !== null) return;
    if (mode !== "sessions") {
      if (treeModel.windows.length === 0 && treeModel.detached.length === 0) return;
      const open = chooseTreeInitialState(treeModel);
      setExpanded(open.expanded);
      setSelectedId(open.selectedId);
      return;
    }
    if (sessions.length === 0) return;
    setSelectedId(sessions[0]?.id ?? null);
  }, [sessions, selectedId, mode, treeModel]);
}

function keepOrFirstSession(prev: string | null, sessions: SessionInfo[]): string | null {
  if (prev !== null && sessions.some((s) => s.id === prev)) return prev;
  return sessions[0]?.id ?? null;
}

function useChooserModeSwitch(c: ChooserCore) {
  const {
    mode, treeModel, sessions, setKillConfirm, setKillError, setTreeQuery, setExpanded, setSelectedId,
  } = c;
  const prevModeRef = useRef(mode);
  useEffect(() => {
    if (prevModeRef.current === mode) return;
    prevModeRef.current = mode;
    setKillConfirm(KILL_CONFIRM_IDLE);
    setKillError(null);
    setTreeQuery("");
    if (mode !== "sessions") {
      const open = chooseTreeInitialState(treeModel);
      setExpanded(open.expanded);
      setSelectedId(open.selectedId);
      return;
    }
    setExpanded(new Set<string>());
    setSelectedId((prev) => keepOrFirstSession(prev, sessions));
  }, [mode, treeModel, sessions]);
}

function filterChooserSessions(
  sessions: SessionInfo[],
  filter: string,
  emergencySince: Readonly<Record<string, number>> | undefined,
): SessionInfo[] {
  const q = filter.trim().toLowerCase();
  const base = !q
    ? sessions
    : sessions.filter(
        (s) =>
          (s.title || s.id).toLowerCase().includes(q) ||
          s.cwd.toLowerCase().includes(q),
      );
  return sortSessionsByLastActivity(base, emergencySince);
}

function useChooserLists(c: ChooserCore) {
  const {
    sessions, filter, emergencySince, isTreeMode, mode, treeModel, expanded, treeQuery, selectedId,
  } = c;
  const filtered = useMemo(
    () => filterChooserSessions(sessions, filter, emergencySince),
    [sessions, filter, emergencySince],
  );

  const treeRows = useMemo(
    (): ChooseTreeNode[] =>
      isTreeMode ? chooserRows(mode, treeModel, expanded, treeQuery) : [],
    [isTreeMode, mode, treeModel, expanded, treeQuery],
  );

  const navList = isTreeMode ? treeRows : filtered;

  const filteredRef = useRef(filtered);
  filteredRef.current = filtered;
  const selectedIdRef = useRef(selectedId);
  selectedIdRef.current = selectedId;
  const treeRowsRef = useRef(treeRows);
  treeRowsRef.current = treeRows;

  return { filtered, treeRows, navList, filteredRef, selectedIdRef, treeRowsRef };
}

type ChooserLists = ReturnType<typeof useChooserLists>;

function trimSelectionToLive(prev: Set<string>, sessions: SessionInfo[]): Set<string> {
  if (prev.size === 0) return prev;
  const live = new Set(sessions.map((s) => s.id));
  let changed = false;
  const next = new Set<string>();
  for (const id of prev) {
    if (live.has(id)) next.add(id);
    else changed = true;
  }
  return changed ? next : prev;
}

function applyChooserPendingFocus(c: ChooserCore): void {
  const target = c.pendingFocusRef.current;
  if (target === null) return;
  const element =
    target.kind === "filter"
      ? c.filterInputRef.current
      : c.killButtonRefs.current.get(target.id);
  (element ?? c.filterInputRef.current ?? c.rowsListRef.current)?.focus();
  c.pendingFocusRef.current = null;
}

function dropStaleKillConfirm(c: ChooserCore, lists: ChooserLists): void {
  const { killConfirm, isTreeMode, sessions } = c;
  if (killConfirm.phase !== "pending") return;
  const targetStillPresent = isTreeMode
    ? lists.treeRows.some((row) => row.id === killConfirm.targetId)
    : sessions.some((session) => session.id === killConfirm.targetId);
  if (targetStillPresent) return;
  c.setKillConfirm(KILL_CONFIRM_IDLE);
  c.setKillError(null);
  const safeId = (isTreeMode ? lists.treeRows : lists.filtered)[0]?.id;
  c.pendingFocusRef.current =
    safeId === undefined ? { kind: "filter" } : { kind: "kill", id: safeId };
}

function useChooserHygiene(c: ChooserCore, lists: ChooserLists) {
  const { sessions, isTreeMode, killConfirm, setSelectedIds } = c;
  const { filtered, treeRows } = lists;
  useEffect(() => {
    setSelectedIds((prev) => trimSelectionToLive(prev, sessions));
  }, [sessions]);

  useLayoutEffect(() => {
    applyChooserPendingFocus(c);
  });

  useEffect(() => {
    dropStaleKillConfirm(c, lists);
  }, [filtered, isTreeMode, killConfirm, sessions, treeRows]);
}

interface KillCtx {
  isTreeMode: boolean;
  selectedId: string | null;
  sessions: SessionInfo[];
  onKill: SessionListSidebarProps["onKill"];
  onRefresh: () => void;
  onCloseWindow: SessionListSidebarProps["onCloseWindow"];
  onClosePane: SessionListSidebarProps["onClosePane"];
  onSessionsRemoved: SessionListSidebarProps["onSessionsRemoved"];
  requestKillFocus: (id: string) => void;
  killInFlightRef: React.MutableRefObject<boolean>;
  treeRowsRef: React.MutableRefObject<ChooseTreeNode[]>;
  filteredRef: React.MutableRefObject<SessionInfo[]>;
  pendingFocusRef: React.MutableRefObject<ChooserPendingFocus>;
  setKillConfirm: (next: KillConfirmState) => void;
  setKillError: (message: string | null) => void;
  setSelectedId: (id: string | null) => void;
}

function pendingFocusAfterKill(nextSelectedId: string | null): ChooserPendingFocus {
  return nextSelectedId === null
    ? { kind: "filter" }
    : { kind: "kill", id: nextSelectedId };
}

function closeTreeRowThenSelectNext(
  k: KillCtx,
  close: () => void,
  actionId: string,
  next: KillConfirmState,
): void {
  k.killInFlightRef.current = true;
  close();
  k.killInFlightRef.current = false;
  k.setKillConfirm(next);
  k.setKillError(null);
  const latest = k.treeRowsRef.current.filter((r) => r.id !== actionId);
  const killedIdx = k.treeRowsRef.current.findIndex((r) => r.id === actionId);
  const nextSelectedId = selectionAfterKill(
    latest,
    killedIdx >= 0 ? killedIdx : 0,
  );
  k.setSelectedId(nextSelectedId);
  k.pendingFocusRef.current = pendingFocusAfterKill(nextSelectedId);
}

function closeTreeRow(k: KillCtx, actionId: string, next: KillConfirmState): boolean {
  const node = k.treeRowsRef.current.find((r) => r.id === actionId);
  const target = node
    ? chooseTreeKillTarget(node)
    : parseChooseTreeRowId(actionId);
  const { windowId, paneId } = target;
  if (target.kind === "window" && windowId) {
    closeTreeRowThenSelectNext(k, () => k.onCloseWindow?.(windowId), actionId, next);
    return true;
  }
  if (target.kind === "pane" && paneId) {
    closeTreeRowThenSelectNext(k, () => k.onClosePane?.(paneId), actionId, next);
    return true;
  }
  return false;
}

function finishSessionKill(k: KillCtx, killedId: string): void {
  k.setKillError(null);
  const latestNav = k.isTreeMode ? k.treeRowsRef.current : k.filteredRef.current;
  const killedIdx = latestNav.findIndex((row) => row.id === killedId);
  const remaining = latestNav.filter((row) => row.id !== killedId);
  const nextSelectedId = selectionAfterKill(
    remaining,
    killedIdx >= 0 ? killedIdx : 0,
  );
  k.setSelectedId(nextSelectedId);
  k.pendingFocusRef.current = pendingFocusAfterKill(nextSelectedId);
  k.onSessionsRemoved?.([killedId]);
  k.onRefresh();
}

async function confirmKillRow(k: KillCtx, targetId: string): Promise<void> {
  if (k.killInFlightRef.current) return;
  const pending: KillConfirmState = { phase: "pending", targetId };
  const { next, action } = killConfirmReducer(pending, "y", k.selectedId);
  if (action.type !== "confirmed") return;

  if (k.isTreeMode && closeTreeRow(k, action.id, next)) return;

  k.killInFlightRef.current = true;
  const result = await k.onKill(action.id);
  k.killInFlightRef.current = false;
  k.setKillConfirm(next);

  if (result.ok) {
    finishSessionKill(k, action.id);
    return;
  }

  k.setKillError(result.error);
  k.requestKillFocus(
    k.sessions.some((session) => session.id === action.id)
      ? action.id
      : (k.filteredRef.current.find((session) => session.id !== action.id)?.id ?? action.id),
  );
}

function useChooserKill(c: ChooserCore, lists: ChooserLists) {
  const {
    props,
    isTreeMode,
    selectedId,
    sessions,
    pendingFocusRef,
    setKillConfirm,
    setKillError,
    setSelectedId,
  } = c;
  const {
    onAttach,
    onSelectPane,
    onSelectWindow,
    onKill,
    onRefresh,
    onSessionsRemoved,
    onCloseWindow,
    onClosePane,
  } = props;
  const { treeRowsRef, filteredRef } = lists;
  const { killInFlightRef } = c;

  const requestKillFocus = useCallback((id: string) => {
    pendingFocusRef.current = { kind: "kill", id };
  }, []);

  const cancelKill = useCallback(
    (targetId: string) => {
      const { next } = killConfirmReducer(
        { phase: "pending", targetId },
        "n",
        selectedId,
      );
      setKillConfirm(next);
      setKillError(null);
      requestKillFocus(targetId);
    },
    [requestKillFocus, selectedId],
  );

  const confirmKill = useCallback(
    (targetId: string) =>
      confirmKillRow(
        {
          isTreeMode,
          selectedId,
          sessions,
          onKill,
          onRefresh,
          onCloseWindow,
          onClosePane,
          onSessionsRemoved,
          requestKillFocus,
          killInFlightRef,
          treeRowsRef,
          filteredRef,
          pendingFocusRef,
          setKillConfirm,
          setKillError,
          setSelectedId,
        },
        targetId,
      ),
    [
      isTreeMode,
      onClosePane,
      onCloseWindow,
      onKill,
      onRefresh,
      onSessionsRemoved,
      requestKillFocus,
      selectedId,
      sessions,
    ],
  );

  const activateTreeNode = useCallback(
    (node: ChooseTreeNode) => {
      const action = resolveChooseTreeActivation(node);
      if (action.kind === "attach") {
        onAttach(action.sessionId);
        return;
      }
      onSelectWindow?.(action.windowId);
      if (action.paneId !== null) onSelectPane?.(action.paneId);
    },
    [onAttach, onSelectPane, onSelectWindow],
  );

  return { requestKillFocus, cancelKill, confirmKill, activateTreeNode };
}

interface BatchCtx {
  onKill: SessionListSidebarProps["onKill"];
  onRefresh: () => void;
  onSessionsRemoved: SessionListSidebarProps["onSessionsRemoved"];
  batchInFlightRef: React.MutableRefObject<boolean>;
  isMountedRef: React.MutableRefObject<boolean>;
  filteredRef: React.MutableRefObject<SessionInfo[]>;
  selectedIdRef: React.MutableRefObject<string | null>;
  pendingFocusRef: React.MutableRefObject<ChooserPendingFocus>;
  setBatchInFlight: (value: boolean) => void;
  setBatchError: (value: { failures: { id: string; error: string }[] } | null) => void;
  setKillConfirm: (next: KillConfirmState) => void;
  setSelectedIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  setSelectedId: (id: string | null) => void;
}

function batchOutcomeOf(
  id: string,
  s: PromiseSettledResult<KillSessionResult> | undefined,
): BatchKillOutcome {
  if (s && s.status === "fulfilled") {
    const r = s.value;
    return r.ok
      ? { id, ok: true, status: null }
      : { id, ok: false, status: r.status, error: r.error };
  }
  const reason = s && s.status === "rejected" ? s.reason : undefined;
  return {
    id,
    ok: false,
    status: null,
    error: reason instanceof Error ? reason.message : "Delete request failed",
  };
}

function settleBatchLocalState(
  b: BatchCtx,
  goneIds: Set<string>,
  failedCount: number,
  failures: { id: string; error: string }[],
): void {
  b.setBatchInFlight(false);
  b.setKillConfirm(KILL_CONFIRM_IDLE);
  b.setSelectedIds((prev) => pruneSelection(prev, goneIds));

  if (goneIds.size > 0) {
    const nextId = nextSelectedIdAfterBatch(
      b.filteredRef.current,
      goneIds,
      b.selectedIdRef.current,
    );
    b.setSelectedId(nextId);
    b.pendingFocusRef.current = pendingFocusAfterKill(nextId);
  }

  if (failedCount > 0) {
    b.setBatchError({ failures });
  }
}

async function confirmBatchKillTargets(b: BatchCtx, targetIds: readonly string[]): Promise<void> {
  if (b.batchInFlightRef.current) return;
  b.batchInFlightRef.current = true;
  b.setBatchInFlight(true);
  b.setBatchError(null);

  const settled = await Promise.allSettled(targetIds.map((id) => b.onKill(id)));
  const outcomes: BatchKillOutcome[] = targetIds.map((id, i) => batchOutcomeOf(id, settled[i]));

  b.batchInFlightRef.current = false;

  const { removedIds, skippedIds, failedIds, failures } =
    partitionBatchResults(outcomes);
  const goneIds = new Set([...removedIds, ...skippedIds]);

  if (goneIds.size > 0) {
    b.onSessionsRemoved?.([...goneIds]);
    b.onRefresh();
  }

  if (!b.isMountedRef.current) return;

  settleBatchLocalState(b, goneIds, failedIds.length, failures);
}

function useChooserBatch(c: ChooserCore, lists: ChooserLists) {
  const {
    props, selectedIds, sessions, setSelectedIds, setBatchError, setKillConfirm,
    batchInFlightRef, isMountedRef, pendingFocusRef, setBatchInFlight, setSelectedId,
  } = c;
  const { filtered, filteredRef, selectedIdRef } = lists;
  const { onKill, onRefresh, onSessionsRemoved } = props;

  const toggleRowSelected = useCallback((id: string) => {
    setSelectedIds((prev) => toggleSelected(prev, id));
  }, []);

  const allFilteredSelected =
    filtered.length > 0 && filtered.every((s) => selectedIds.has(s.id));

  const toggleSelectAllFiltered = useCallback(() => {
    setSelectedIds(allFilteredSelected ? clearSelection() : selectAllIds(filtered));
  }, [allFilteredSelected, filtered]);

  const openBatchConfirm = useCallback(() => {
    const targetIds = freezeBatchTargets(selectedIds, sessions);
    if (targetIds.length === 0) return;
    setBatchError(null);
    setKillConfirm({ phase: "batch-pending", targetIds });
  }, [selectedIds, sessions]);

  const cancelBatchKill = useCallback(() => {
    setKillConfirm(KILL_CONFIRM_IDLE);
    setBatchError(null);
  }, []);

  const confirmBatchKill = useCallback(
    (targetIds: readonly string[]) =>
      confirmBatchKillTargets(
        {
          onKill,
          onRefresh,
          onSessionsRemoved,
          batchInFlightRef,
          isMountedRef,
          filteredRef,
          selectedIdRef,
          pendingFocusRef,
          setBatchInFlight,
          setBatchError,
          setKillConfirm,
          setSelectedIds,
          setSelectedId,
        },
        targetIds,
      ),
    [onKill, onRefresh, onSessionsRemoved],
  );

  return {
    toggleRowSelected,
    allFilteredSelected,
    toggleSelectAllFiltered,
    openBatchConfirm,
    cancelBatchKill,
    confirmBatchKill,
  };
}

function selectionAfterQueryCleared(
  prev: string | null,
  rows: readonly ChooseTreeNode[],
  home: string | null,
): string | null {
  if (prev !== null && rows.some((r) => r.id === prev)) return prev;
  if (home !== null && rows.some((r) => r.id === home)) return home;
  return rows[0]?.id ?? null;
}

function useChooserSearch(c: ChooserCore) {
  const {
    mode, treeModel, expanded, isTreeMode, treeQuery,
    setTreeQuery, setKillConfirm, setKillError, setSelectedId,
  } = c;

  const applyTreeQuery = useCallback(
    (nextQuery: string) => {
      setTreeQuery(nextQuery);
      setKillConfirm(KILL_CONFIRM_IDLE);
      setKillError(null);
      const rows = chooserRows(mode, treeModel, expanded, nextQuery);
      if (compactQuery(nextQuery) === "") {
        const home = chooseTreeInitialState(treeModel).selectedId;
        setSelectedId((prev) => selectionAfterQueryCleared(prev, rows, home));
        return;
      }
      setSelectedId(rows[0]?.id ?? null);
    },
    [treeModel, expanded, mode],
  );

  const onContainerPaste = useCallback(
    (e: React.ClipboardEvent) => {
      if (!isTreeMode) return;
      const text = e.clipboardData?.getData("text") ?? "";
      if (text === "") return;
      e.preventDefault();
      applyTreeQuery(treeQuery + text.replace(/[\r\n]+/g, " "));
    },
    [applyTreeQuery, isTreeMode, treeQuery],
  );

  return { applyTreeQuery, onContainerPaste };
}

interface KeyCtx {
  isTreeMode: boolean;
  treeQuery: string;
  killConfirm: KillConfirmState;
  selectedId: string | null;
  navList: ReadonlyArray<{ id: string }>;
  treeRows: ChooseTreeNode[];
  expanded: Set<string>;
  muxWindowCount: number;
  filterInputRef: React.RefObject<HTMLInputElement | null>;
  activateTreeNode: (node: ChooseTreeNode) => void;
  applyTreeQuery: (query: string) => void;
  cancelBatchKill: () => void;
  confirmBatchKill: (targetIds: readonly string[]) => Promise<void>;
  confirmKill: (targetId: string) => Promise<void>;
  requestKillFocus: (id: string) => void;
  onAttach: (id: string) => void;
  onClose: () => void;
  setKillConfirm: (next: KillConfirmState) => void;
  setKillError: (message: string | null) => void;
  setSelectedId: (id: string | null) => void;
  setExpanded: (expanded: Set<string>) => void;
}

const ALWAYS_NAV_KEYS: ReadonlySet<string> = new Set([
  "ArrowUp",
  "ArrowDown",
  "ArrowLeft",
  "ArrowRight",
  "Enter",
  "Escape",
]);
const TREE_NAV_KEYS: ReadonlySet<string> = new Set(["Delete", "Home", "End"]);
const VI_KEYS: ReadonlySet<string> = new Set(["j", "k", "g", "G", "x", "q"]);

interface ChooserKeyFlags {
  isAlwaysNav: boolean;
  isViKey: boolean;
  treeSearch: ReturnType<typeof searchKeyResult>;
  isTreeSearchKey: boolean;
  isFocusFilterKey: boolean;
  isInKillPending: boolean;
}

function classifyTreeSearchKey(
  k: KeyCtx,
  e: React.KeyboardEvent,
): Pick<ChooserKeyFlags, "treeSearch" | "isTreeSearchKey"> {
  const key = e.key;
  const targetTag = (e.target as { tagName?: string } | null)?.tagName;
  const treeSearch = k.isTreeMode
    ? searchKeyResult(k.treeQuery, key, {
        ctrl: e.ctrlKey,
        alt: e.altKey,
        meta: e.metaKey,
      })
    : { handled: false, query: k.treeQuery };
  const isTreeSearchKey =
    treeSearch.handled &&
    !(key === " " && (targetTag === "BUTTON" || targetTag === "INPUT"));
  return { treeSearch, isTreeSearchKey };
}

function classifyChooserKey(k: KeyCtx, e: React.KeyboardEvent): ChooserKeyFlags {
  const isFilterFocused =
    !k.isTreeMode && document.activeElement === k.filterInputRef.current;
  const key = e.key;

  const isAlwaysNav =
    ALWAYS_NAV_KEYS.has(key) || (k.isTreeMode && TREE_NAV_KEYS.has(key));

  const isViKey = !k.isTreeMode && !isFilterFocused && VI_KEYS.has(key);

  const { treeSearch, isTreeSearchKey } = classifyTreeSearchKey(k, e);

  const isFocusFilterKey = !k.isTreeMode && key === "/" && !isFilterFocused;

  const isInKillPending =
    k.killConfirm.phase === "pending" || k.killConfirm.phase === "batch-pending";

  return { isAlwaysNav, isViKey, treeSearch, isTreeSearchKey, isFocusFilterKey, isInKillPending };
}

function isChooserKey(f: ChooserKeyFlags): boolean {
  return (
    f.isAlwaysNav || f.isViKey || f.isTreeSearchKey || f.isFocusFilterKey || f.isInKillPending
  );
}

function requestKillSelected(k: KeyCtx, hasSelection: boolean): void {
  const selectedId = k.selectedId;
  if (!hasSelection || selectedId === null) return;
  if (k.isTreeMode) {
    const node = k.treeRows.find((n) => n.id === selectedId);
    if (!node || node.kind === "session") return;
    if (node.kind === "window" && !canCloseTreeWindow(k.muxWindowCount)) return;
  }
  const { next } = killConfirmReducer(k.killConfirm, "x", selectedId);
  k.setKillConfirm(next);
  k.setKillError(null);
  k.requestKillFocus(selectedId);
}

const MOVE_KEY_DIRECTION: Readonly<Record<string, "up" | "down" | "top" | "bottom">> = {
  ArrowUp: "up",
  k: "up",
  ArrowDown: "down",
  j: "down",
  Home: "top",
  g: "top",
  End: "bottom",
  G: "bottom",
};

function moveTreeHorizontal(k: KeyCtx, hasSelection: boolean, dir: "left" | "right"): void {
  if (!k.isTreeMode || !hasSelection) return;
  const next = chooseTreeHorizontal(k.treeRows, k.selectedId, k.expanded, dir);
  k.setExpanded(next.expanded);
  k.setSelectedId(next.selectedId);
}

function activateSelected(k: KeyCtx, hasSelection: boolean): void {
  const selectedId = k.selectedId;
  if (!hasSelection || selectedId === null) return;
  if (k.isTreeMode) {
    const node = k.treeRows.find((n) => n.id === selectedId);
    if (node) k.activateTreeNode(node);
  } else {
    k.onAttach(selectedId);
  }
}

function handlePendingKillKey(
  k: KeyCtx,
  confirm: Extract<KillConfirmState, { phase: "pending" }>,
  key: string,
): void {
  const { next, action } = killConfirmReducer(confirm, key, k.selectedId);
  if (action.type === "confirmed") {
    void k.confirmKill(action.id);
  } else {
    k.setKillConfirm(next);
    k.setKillError(null);
    k.requestKillFocus(confirm.targetId);
  }
}

function handleBatchKillKey(
  k: KeyCtx,
  confirm: Extract<KillConfirmState, { phase: "batch-pending" }>,
  key: string,
): void {
  const { action } = killConfirmReducer(confirm, key, k.selectedId);
  if (action.type === "confirmed-batch") {
    void k.confirmBatchKill(action.ids);
  } else {
    k.cancelBatchKill();
  }
}

function moveSelectionByKey(k: KeyCtx, key: string): boolean {
  if (!Object.hasOwn(MOVE_KEY_DIRECTION, key)) return false;
  const dir = MOVE_KEY_DIRECTION[key];
  if (dir !== undefined) k.setSelectedId(moveSelection(k.navList, k.selectedId, dir));
  return true;
}

function handleEscapeKey(k: KeyCtx): void {
  if (k.isTreeMode && escapeAction(k.treeQuery) === "clear-query") {
    k.applyTreeQuery("");
  } else {
    k.onClose();
  }
}

function handleKillKey(k: KeyCtx, hasSelection: boolean, key: string): void {
  if (k.isTreeMode === (key === "Delete")) requestKillSelected(k, hasSelection);
}

const NAV_KEY_HANDLERS: Readonly<
  Record<string, (k: KeyCtx, hasSelection: boolean, key: string) => void>
> = {
  ArrowRight: (k, hasSelection) => moveTreeHorizontal(k, hasSelection, "right"),
  ArrowLeft: (k, hasSelection) => moveTreeHorizontal(k, hasSelection, "left"),
  Enter: activateSelected,
  x: handleKillKey,
  Delete: handleKillKey,
  "/": (k) => k.filterInputRef.current?.focus(),
  Escape: (k) => handleEscapeKey(k),
  q: (k) => k.onClose(),
};

function runNavigationKey(k: KeyCtx, key: string): void {
  const hasSelection =
    k.selectedId !== null && k.navList.some((s) => s.id === k.selectedId);

  if (moveSelectionByKey(k, key)) return;
  if (!Object.hasOwn(NAV_KEY_HANDLERS, key)) return;
  NAV_KEY_HANDLERS[key]?.(k, hasSelection, key);
}

function handleChooserKeyDown(k: KeyCtx, e: React.KeyboardEvent): void {
  if (e.nativeEvent?.isComposing === true) return;
  const flags = classifyChooserKey(k, e);

  if (!isChooserKey(flags)) {
    e.stopPropagation();
    return;
  }

  e.preventDefault();
  e.stopPropagation();

  const key = e.key;
  if (k.killConfirm.phase === "pending") {
    handlePendingKillKey(k, k.killConfirm, key);
    return;
  }

  if (k.killConfirm.phase === "batch-pending") {
    handleBatchKillKey(k, k.killConfirm, key);
    return;
  }

  if (flags.isTreeSearchKey) {
    k.applyTreeQuery(flags.treeSearch.query);
    return;
  }

  runNavigationKey(k, key);
}

function useChooserKeyDown(
  c: ChooserCore,
  lists: ChooserLists,
  kill: ReturnType<typeof useChooserKill>,
  batch: ReturnType<typeof useChooserBatch>,
  search: ReturnType<typeof useChooserSearch>,
) {
  const { isTreeMode, treeQuery, killConfirm, selectedId, expanded, muxWindowCount } = c;
  const { filterInputRef, setKillConfirm, setKillError, setSelectedId, setExpanded } = c;
  const { navList, treeRows } = lists;
  const { activateTreeNode, confirmKill, requestKillFocus } = kill;
  const { confirmBatchKill, cancelBatchKill } = batch;
  const { applyTreeQuery } = search;
  const { onAttach, onClose } = c.props;
  return useCallback(
    (e: React.KeyboardEvent) =>
      handleChooserKeyDown(
        {
          isTreeMode,
          treeQuery,
          killConfirm,
          selectedId,
          navList,
          treeRows,
          expanded,
          muxWindowCount,
          filterInputRef,
          activateTreeNode,
          applyTreeQuery,
          cancelBatchKill,
          confirmBatchKill,
          confirmKill,
          requestKillFocus,
          onAttach,
          onClose,
          setKillConfirm,
          setKillError,
          setSelectedId,
          setExpanded,
        },
        e,
      ),
    [
      activateTreeNode,
      applyTreeQuery,
      cancelBatchKill,
      confirmBatchKill,
      confirmKill,
      expanded,
      isTreeMode,
      killConfirm,
      muxWindowCount,
      navList,
      onAttach,
      onClose,
      requestKillFocus,
      selectedId,
      treeQuery,
      treeRows,
    ],
  );
}

function useChooserView(props: SessionListSidebarProps) {
  const core = useChooserCore(props);
  const preview = useChooserPreviewTarget(core);
  useChooserPopulate(core);
  useChooserModeSwitch(core);
  const lists = useChooserLists(core);
  useChooserHygiene(core, lists);
  const kill = useChooserKill(core, lists);
  const batch = useChooserBatch(core, lists);
  const search = useChooserSearch(core);
  const onContainerKeyDown = useChooserKeyDown(core, lists, kill, batch, search);
  return {
    ...core,
    ...preview,
    ...lists,
    ...kill,
    ...batch,
    ...search,
    onContainerKeyDown,
  };
}

type ChooserView = ReturnType<typeof useChooserView>;

function renderChooserHeader(v: ChooserView) {
  const { copy, batchInFlight } = v;
  const { onRefresh, onClose } = v.props;
  return (
    <div className="ghostmux-chooser-header">
      <h2 id={CHOOSER_HEADING_ID} className="ghostmux-chooser-title">
        {copy.title}
      </h2>
      <div style={{ display: "flex", gap: 6, alignItems: "center" }}>
        <button
          onClick={onRefresh}
          className="ghostmux-chooser-icon-btn"
          aria-label="Refresh sessions"
          title="Refresh"
        >
          ↺
        </button>
        <button
          onClick={() => {
            if (!batchInFlight) onClose();
          }}
          className="ghostmux-chooser-icon-btn"
          aria-disabled={batchInFlight}
          aria-describedby={batchInFlight ? "ghostmux-chooser-close-hint" : undefined}
          title={batchInFlight ? "Deleting selected sessions…" : "Close (Esc)"}
          aria-label={batchInFlight ? "Close (deleting sessions…)" : "Close (Esc)"}
        >
          ×
        </button>
        {batchInFlight && (
          <span id="ghostmux-chooser-close-hint" style={{ display: "none" }}>
            Deleting selected sessions — please wait
          </span>
        )}
      </div>
    </div>
  );
}

function renderChooserSearch(v: ChooserView) {
  const { isTreeMode, treeQuery, copy, filterInputRef, filter, setFilter, setKillConfirm, setKillError } = v;
  return isTreeMode ? (
    <div
      className="ghostmux-chooser-search"
      role="status"
      aria-live="polite"
      aria-label="Search"
    >
      <span className="ghostmux-chooser-search-label" aria-hidden="true">
        Search
      </span>
      {treeQuery === "" ? (
        <span className="ghostmux-chooser-search-placeholder">
          {copy.placeholder}
        </span>
      ) : (
        <span className="ghostmux-chooser-search-query">{treeQuery}</span>
      )}
      <span className="ghostmux-chooser-search-caret" aria-hidden="true" />
    </div>
  ) : (
  <div
    style={{
      padding: "var(--space-2) var(--space-3)",
      borderBottom: "1px solid var(--color-line-0)",
    }}
  >
    <input
      ref={filterInputRef}
      type="text"
      value={filter}
      onChange={(e) => {
        setFilter(e.target.value);
        setKillConfirm(KILL_CONFIRM_IDLE);
        setKillError(null);
      }}
      placeholder={isTreeMode ? "Filter tree…" : "Filter sessions…"}
      className="ghostmux-chooser-filter"
      aria-label={isTreeMode ? "Filter tree" : "Filter sessions"}
      autoComplete="off"
      spellCheck={false}
    />
  </div>
  );
}

function renderChooserBulkBar(v: ChooserView) {
  const {
    isTreeMode,
    filtered,
    allFilteredSelected,
    toggleSelectAllFiltered,
    selectedIds,
    openBatchConfirm,
    batchInFlight,
  } = v;
  return !isTreeMode && (
  <div
    style={{
      display: "flex",
      alignItems: "center",
      justifyContent: "space-between",
      gap: 8,
      padding: "6px var(--space-3)",
      borderBottom: "1px solid var(--color-line-0)",
      fontSize: 12,
    }}
  >
    <label
      style={{ display: "flex", alignItems: "center", gap: 6, cursor: filtered.length === 0 ? "default" : "pointer" }}
    >
      <input
        type="checkbox"
        checked={allFilteredSelected}
        disabled={filtered.length === 0}
        onChange={toggleSelectAllFiltered}
        aria-label={allFilteredSelected ? "Clear selection" : "Select all sessions"}
      />
      <span style={{ color: "var(--color-fg-2)" }} aria-live="polite">
        {selectedIds.size > 0
          ? `${selectedIds.size} selected`
          : "Select all"}
      </span>
    </label>
    <button
      onClick={openBatchConfirm}
      disabled={selectedIds.size === 0 || batchInFlight}
      className="ghostmux-chooser-icon-btn"
      aria-label={
        selectedIds.size > 0
          ? `Delete ${selectedIds.size} selected sessions`
          : "Delete selected sessions"
      }
      title="Delete selected"
      style={{ width: "auto", padding: "0 10px", opacity: selectedIds.size === 0 ? 0.5 : 1 }}
    >
      Delete selected
    </button>
  </div>
  );
}

function renderChooserBatchConfirm(v: ChooserView) {
  const { killConfirm, confirmBatchKill, batchInFlight, cancelBatchKill } = v;
  return killConfirm.phase === "batch-pending" && (
    <div
      role="alertdialog"
      aria-label={`Delete ${killConfirm.targetIds.length} sessions?`}
      className="ghostmux-chooser-kill-confirm"
      style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8, padding: "6px var(--space-3)" }}
    >
      <span>
        Delete {killConfirm.targetIds.length} session
        {killConfirm.targetIds.length !== 1 ? "s" : ""}?
      </span>
      <span style={{ display: "flex", gap: 6 }}>
        <button
          onClick={() => void confirmBatchKill(killConfirm.targetIds)}
          disabled={batchInFlight}
          className="ghostmux-chooser-icon-btn"
          aria-label={`Confirm delete ${killConfirm.targetIds.length} sessions`}
          style={{ width: "auto", padding: "0 10px" }}
          autoFocus
        >
          Delete (y)
        </button>
        <button
          onClick={cancelBatchKill}
          disabled={batchInFlight}
          className="ghostmux-chooser-icon-btn"
          aria-label="Cancel bulk delete"
          style={{ width: "auto", padding: "0 10px" }}
        >
          Cancel
        </button>
      </span>
    </div>
  );
}

function renderChooserBatchError(v: ChooserView) {
  const { batchError } = v;
  return (
    batchError !== null && (
      <div className="ghostmux-chooser-kill-confirm" role="alert">
        {batchError.failures.length === 1
          ? `Failed to delete 1 session: ${batchError.failures[0]?.error ?? "unknown error"}`
          : `Failed to delete ${batchError.failures.length} sessions.`}
      </div>
    )
  );
}

function renderChooserKillError(v: ChooserView) {
  const { killError } = v;
  return (
    killError !== null && (
      <div className="ghostmux-chooser-kill-confirm" role="alert">
        {killError}
      </div>
    )
  );
}

function renderChooserLoading(v: ChooserView) {
  return (
    v.props.loading && (
      <div className="ghostmux-chooser-empty" aria-live="polite">
        Loading…
      </div>
    )
  );
}

function chooserEmptyMessage(v: ChooserView): string | null {
  const { isTreeMode, treeRows, treeQuery, treeModel, sessions, filtered } = v;
  return isTreeMode && treeRows.length === 0 && compactQuery(treeQuery) !== ""
    ? noMatchMessage(treeQuery)
    : emptyStateMessage(
        isTreeMode
          ? treeModel.windows.length + treeModel.detached.length
          : sessions.length,
        isTreeMode ? treeRows.length : filtered.length,
      );
}

function renderChooserEmpty(v: ChooserView) {
  if (v.props.loading) return false;
  const message = chooserEmptyMessage(v);
  return message === null ? null : (
    <div
      className="ghostmux-chooser-empty"
      aria-live="polite"
      role="status"
    >
      {message}
    </div>
  );
}

function stopConfirmKey(event: React.KeyboardEvent): void {
  if (
    event.key === "Enter" ||
    event.key === " " ||
    event.key === "Spacebar"
  ) {
    event.stopPropagation();
  }
}

function onKillButtonClick(v: ChooserView, rowId: string, isKillPending: boolean): void {
  if (isKillPending) {
    void v.confirmKill(rowId);
  } else {
    v.setSelectedId(rowId);
    v.setKillError(null);
    v.setKillConfirm({ phase: "pending", targetId: rowId });
    v.requestKillFocus(rowId);
  }
}

function killButtonRef(v: ChooserView, rowId: string) {
  return (element: HTMLButtonElement | null) => {
    if (element) {
      v.killButtonRefs.current.set(rowId, element);
    } else {
      v.killButtonRefs.current.delete(rowId);
    }
  };
}

function treeKillLabel(node: ChooseTreeNode): string {
  return node.kind === "session"
    ? `session ${node.label}`
    : node.kind === "window"
      ? `window ${node.label}`
      : `pane ${node.label}`;
}

function treeRowClassName(node: ChooseTreeNode, isSelected: boolean, isKillPending: boolean): string {
  return [
    "ghostmux-chooser-row",
    "ghostmux-chooser-row--tree",
    `ghostmux-chooser-row--depth-${node.depth}`,
    `ghostmux-chooser-row--${node.kind}`,
    node.current ? "ghostmux-chooser-row--current" : "",
    isSelected ? "ghostmux-chooser-row--selected" : "",
    isKillPending ? "ghostmux-chooser-row--kill" : "",
  ]
    .filter(Boolean)
    .join(" ");
}

function renderTreeTwisty(v: ChooserView, node: ChooseTreeNode) {
  const { treeRows, expanded, setExpanded, setSelectedId } = v;
  return (
    <button
      type="button"
      className="ghostmux-chooser-twisty"
      tabIndex={-1}
      disabled={!node.expandable}
      aria-hidden={!node.expandable}
      aria-label={
        node.expandable
          ? node.expanded
            ? `Collapse ${node.label}`
            : `Expand ${node.label}`
          : undefined
      }
      onClick={(e) => {
        e.stopPropagation();
        if (!node.expandable) return;
        const next = chooseTreeHorizontal(
          treeRows,
          node.id,
          expanded,
          node.expanded ? "collapse" : "expand",
        );
        setExpanded(next.expanded);
        setSelectedId(node.id);
      }}
    >
      {node.expandable ? (node.expanded ? "−" : "+") : "·"}
    </button>
  );
}

function renderTreeRowText(v: ChooserView, node: ChooseTreeNode) {
  const showStatus =
    node.kind !== "window" || node.status !== "idle";
  return (
    <div style={{ flex: 1, overflow: "hidden", minWidth: 0 }}>
      <div className="ghostmux-chooser-row-title">
        {node.kind !== "window" && <ChooserRowIcon agent={node.agent} />}
        <ChooserHighlight text={node.label} ranges={node.labelRanges} />
        <ChooserRowAccountChip node={node} windows={v.treeModel.windows} />
        {node.current && (
          <span className="ghostmux-chooser-row-badge ghostmux-chooser-row-badge--current">
            current
          </span>
        )}
        {showStatus && (
          <span
            className={`ghostmux-chooser-status ghostmux-chooser-status--${node.status}`}
          >
            {statusLabel(node.status)}
          </span>
        )}
        {!node.governed && (
          <span className="ghostmux-chooser-row-badge ghostmux-chooser-row-badge--dim">
            UNGOVERNED
          </span>
        )}
      </div>
      {node.kind !== "window" && node.cwd !== "" && (
        <div className="ghostmux-chooser-row-sub">
          <ChooserHighlight text={node.cwd} ranges={node.cwdRanges} />
          {node.agent !== "" ? ` · ${node.agent}` : ""}
        </div>
      )}
    </div>
  );
}

function renderTreeRowActions(v: ChooserView, node: ChooseTreeNode, isKillPending: boolean) {
  const killLabel = treeKillLabel(node);
  const showKill =
    node.kind !== "window" || canCloseTreeWindow(v.muxWindowCount);
  return (
    <div
      style={{ display: "flex", gap: 4, flexShrink: 0 }}
      onClick={(e) => e.stopPropagation()}
    >
      {!isKillPending && node.kind === "session" && (
        <button
          onClick={() => v.activateTreeNode(node)}
          className="ghostmux-chooser-icon-btn ghostmux-chooser-icon-btn--attach"
          title="Open in a new window (Enter)"
          aria-label="Attach to session"
        >
          ▶
        </button>
      )}
      {showKill && (
      <button
        key="kill-control"
        ref={killButtonRef(v, node.id)}
        onClick={() => onKillButtonClick(v, node.id, isKillPending)}
        className={[
          "ghostmux-chooser-icon-btn",
          "ghostmux-chooser-icon-btn--kill",
          isKillPending
            ? "ghostmux-chooser-kill-confirm"
            : "",
        ]
          .filter(Boolean)
          .join(" ")}
        title={
          isKillPending ? "Confirm kill" : "Close (Del, then y)"
        }
        aria-label={
          isKillPending
            ? `Confirm kill ${killLabel}`
            : `Kill ${killLabel}`
        }
        onKeyDown={(event) => {
          if (isKillPending) stopConfirmKey(event);
        }}
      >
        {isKillPending ? "Confirm" : "✕"}
      </button>
      )}
      {isKillPending && (
        <button
          onClick={() => v.cancelKill(node.id)}
          className="ghostmux-chooser-icon-btn"
          aria-label="Cancel"
          onKeyDown={stopConfirmKey}
        >
          Cancel
        </button>
      )}
    </div>
  );
}

function renderTreeRow(v: ChooserView, node: ChooseTreeNode) {
  const { selectedId, killConfirm, setSelectedId, activateTreeNode, showPreviewFor, previewSessionIdFor } = v;
  const isSelected = node.id === selectedId;
  const isKillPending =
    killConfirm.phase === "pending" &&
    killConfirm.targetId === node.id;

  return (
    <Fragment key={node.id}>
    {node.groupStart && (
      <div
        className="ghostmux-chooser-group"
        role="presentation"
      >
        {DETACHED_GROUP_LABEL}
      </div>
    )}
    <div
      id={chooserRowDomId(node.id)}
      role="option"
      aria-selected={isSelected}
      aria-current={node.current ? "true" : undefined}
      aria-expanded={
        node.expandable ? node.expanded : undefined
      }
      className={treeRowClassName(node, isSelected, isKillPending)}
      onClick={() => setSelectedId(node.id)}
      onDoubleClick={() => activateTreeNode(node)}
      onMouseEnter={() => showPreviewFor(previewSessionIdFor(node.id) ?? node.sessionId)}
    >
      <span
        className="ghostmux-chooser-row-idx"
        aria-hidden="true"
      >
        {node.kind === "window" ? node.index : ""}
      </span>
      {renderTreeTwisty(v, node)}
      {renderTreeRowText(v, node)}
      {renderTreeRowActions(v, node, isKillPending)}
    </div>
    </Fragment>
  );
}

function renderSessionRowInfo(v: ChooserView, s: SessionInfo) {
  const { renamingId, renameVal, setRenameVal, setRenamingId, claudeChipFor } = v;
  const { onRename } = v.props;
  return (
    <div style={{ flex: 1, overflow: "hidden", minWidth: 0 }}>
      {renamingId === s.id ? (
        <input
          autoFocus
          value={renameVal}
          onChange={(e) => setRenameVal(e.target.value)}
          onKeyDown={(e) => {
            e.stopPropagation();
            if (e.key === "Enter") {
              onRename(s.id, renameVal);
              setRenamingId(null);
            }
            if (e.key === "Escape") setRenamingId(null);
          }}
          onBlur={() => setRenamingId(null)}
          className="ghostmux-chooser-rename-input"
          aria-label="Rename session"
        />
      ) : (
        <>
          <div className="ghostmux-chooser-row-title">
            {s.title || s.id}
            <AccountChip className={CHOOSER_ACCOUNT_CHIP_CLASS} label={claudeChipFor(s.id)} />
            {s.attached === true && (
              <span className="ghostmux-chooser-row-badge">
                attached
              </span>
            )}
            {s.dormant === true && (
              <span className="ghostmux-chooser-row-badge ghostmux-chooser-row-badge--dim">
                restored
              </span>
            )}
          </div>
          <div className="ghostmux-chooser-row-sub">
            {s.cwd} · {formatRelTime(sessionActivityTimestamp(s))}
          </div>
        </>
      )}
    </div>
  );
}

function renderSessionRowActions(v: ChooserView, s: SessionInfo, isKillPending: boolean) {
  const { setRenamingId, setRenameVal } = v;
  const { onAttach } = v.props;
  return (
    <div
      style={{ display: "flex", gap: 4, flexShrink: 0 }}
      onClick={(e) => e.stopPropagation()}
    >
      {!isKillPending && (
        <>
        <button
          onClick={() => {
            setRenamingId(s.id);
            setRenameVal(s.title || s.id);
          }}
          className="ghostmux-chooser-icon-btn"
          title="Rename"
          aria-label="Rename session"
        >
          ✎
        </button>
        <button
          onClick={() => onAttach(s.id)}
          className="ghostmux-chooser-icon-btn ghostmux-chooser-icon-btn--attach"
          title="Attach (Enter)"
          aria-label="Attach to session"
        >
          ▶
        </button>
        </>
      )}
      <button
        key="kill-control"
        ref={killButtonRef(v, s.id)}
        onClick={() => onKillButtonClick(v, s.id, isKillPending)}
        className={[
          "ghostmux-chooser-icon-btn",
          "ghostmux-chooser-icon-btn--kill",
          isKillPending ? "ghostmux-chooser-kill-confirm" : "",
        ].filter(Boolean).join(" ")}
        title={isKillPending ? "Confirm kill" : "Kill (x, then y)"}
        aria-label={
          isKillPending
            ? `Confirm kill session ${s.title || s.id}`
            : `Kill session ${s.title || s.id}`
        }
        onKeyDown={(event) => {
          if (isKillPending) stopConfirmKey(event);
        }}
      >
        {isKillPending ? "Confirm" : "✕"}
      </button>
      {isKillPending && (
        <button
          onClick={() => v.cancelKill(s.id)}
          className="ghostmux-chooser-icon-btn"
          aria-label="Cancel"
          onKeyDown={stopConfirmKey}
        >
          Cancel
        </button>
      )}
    </div>
  );
}

function renderSessionRow(v: ChooserView, s: SessionInfo, i: number) {
  const { selectedId, killConfirm, setSelectedId, showPreviewFor, selectedIds, toggleRowSelected } = v;
  const { onAttach } = v.props;
  const isSelected = s.id === selectedId;
  const isKillPending =
    killConfirm.phase === "pending" && killConfirm.targetId === s.id;

  return (
    <div
      key={s.id}
      id={chooserRowDomId(s.id)}
      role="option"
      aria-selected={isSelected}
      className={[
        "ghostmux-chooser-row",
        isSelected ? "ghostmux-chooser-row--selected" : "",
        isKillPending ? "ghostmux-chooser-row--kill" : "",
      ]
        .filter(Boolean)
        .join(" ")}
      onClick={() => setSelectedId(s.id)}
      onDoubleClick={() => onAttach(s.id)}
      onMouseEnter={() => showPreviewFor(s.id)}
    >
      <input
        type="checkbox"
        checked={selectedIds.has(s.id)}
        onChange={() => toggleRowSelected(s.id)}
        onClick={(e) => e.stopPropagation()}
        aria-label={`Select session ${s.title || s.id}`}
        style={{ flexShrink: 0 }}
      />
      <span className="ghostmux-chooser-row-idx" aria-hidden="true">
        {i + 1}
      </span>

      {renderSessionRowInfo(v, s)}

      {renderSessionRowActions(v, s, isKillPending)}
    </div>
  );
}

function renderChooserRows(v: ChooserView) {
  return v.isTreeMode
    ? v.treeRows.map((node) => renderTreeRow(v, node))
    : v.filtered.map((s, i) => renderSessionRow(v, s, i));
}

function renderChooserPreviewPane(v: ChooserView) {
  const { previewTargetId, shownTargetId, sessions, repaintGate } = v;
  const { previewLook = DEFAULT_PREVIEW_LOOK, previewTerminalFactory, paneSnapshot } = v.props;
  return (
    previewTargetId !== null && (
      <div className="ghostmux-chooser-preview" role="region" aria-label="Live preview, read only">
        {shownTargetId === null ? (
          <div className="ghostmux-chooser-preview-empty" role="status">
            Loading preview…
          </div>
        ) : (
          <ChooserPreview
            sessionId={shownTargetId}
            live={previewUsesLiveAttach(shownTargetId, sessions)}
            stale={shownTargetId !== previewTargetId}
            look={previewLook}
            {...(previewTerminalFactory !== undefined
              ? { createTerminal: previewTerminalFactory }
              : {})}
            paneSnapshot={paneSnapshot}
            repaintGate={repaintGate}
          />
        )}
      </div>
    )
  );
}

function renderChooserBody(v: ChooserView) {
  const { rowsListRef, copy, selectedId, onListMouseLeave } = v;
  return (
    <div className="ghostmux-chooser-body">
      <div
        ref={rowsListRef}
        className="ghostmux-chooser-list"
        role="listbox"
        tabIndex={0}
        aria-label={copy.listLabel}
        aria-activedescendant={
          selectedId !== null ? chooserRowDomId(selectedId) : undefined
        }
        onMouseLeave={onListMouseLeave}
      >
        {renderChooserLoading(v)}

        {renderChooserEmpty(v)}

        {renderChooserRows(v)}
      </div>

      {renderChooserPreviewPane(v)}
    </div>
  );
}

function chooserFooterCount(v: ChooserView): string {
  if (v.props.loading) return "Refreshing…";
  if (v.isTreeMode) {
    const windows = v.treeRows.filter((r) => r.kind === "window").length;
    return `${windows} window${windows !== 1 ? "s" : ""}`;
  }
  return `${v.filtered.length} session${v.filtered.length !== 1 ? "s" : ""}`;
}

function renderChooserFooter(v: ChooserView) {
  return (
    <div className="ghostmux-chooser-footer">
      <span>
        {v.copy.footer}
      </span>
      <span>
        {chooserFooterCount(v)}
      </span>
    </div>
  );
}

function RenameModal({
  value, onChange, onConfirm, onCancel,
}: {
  value: string;
  onChange: (v: string) => void;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  return (
    <div
      className="ghostmux-modal-backdrop"
      style={{ position: "absolute", inset: 0, zIndex: 60, display: "flex", alignItems: "center", justifyContent: "center" }}
    >
      <div className="ghostmux-modal" style={{ padding: "20px 24px", width: 300, display: "flex", flexDirection: "column", gap: 12 }}>
        <div style={{ fontSize: 14, fontWeight: 600, color: "var(--color-fg-0)" }}>Rename window</div>
        <input
          autoFocus
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter") onConfirm(); if (e.key === "Escape") onCancel(); }}
          className="ss-input ghostmux-field"
          style={{ flex: "none" }}
        />
        <div style={{ display: "flex", gap: 8, justifyContent: "flex-end" }}>
          <button className="ss-btn" onClick={onCancel}>Cancel</button>
          <button className="ss-btn ss-btn--accent" onClick={onConfirm}>Rename</button>
        </div>
      </div>
    </div>
  );
}

const HOSTS_HEADING_ID = "ghostmux-hosts-heading";
const HOSTS_REFRESH_INTERVAL_MS = 10_000;

function formatHostRelTime(epochSeconds: number): string {
  if (!Number.isFinite(epochSeconds) || epochSeconds <= 0) return "never";
  const ms = epochSeconds > 1e12 ? epochSeconds : epochSeconds * 1000;
  const diff = Date.now() - ms;
  const m = Math.floor(diff / 60_000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  return `${Math.floor(h / 24)}d ago`;
}

function closeOnBackdropClick(e: React.MouseEvent, onClose: () => void): void {
  if (e.target === e.currentTarget) onClose();
}

function useHostsData() {
  const [data, setData] = useState<NormalizedHosts | null>(null);
  const [loadError, setLoadError] = useState<"failed" | null>(null);
  const [loading, setLoading] = useState(true);
  const isMountedRef = useRef(true);
  useEffect(() => {
    isMountedRef.current = true;
    return () => { isMountedRef.current = false; };
  }, []);

  const load = useCallback(async (signal?: AbortSignal) => {
    const result = await fetchHosts(signal);
    if (!isMountedRef.current) return;
    if (result.kind === "success") {
      setData(normalizeHostsResponse(result.data));
      setLoadError(null);
    } else {
      setLoadError("failed");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    const interval = setInterval(() => { void load(); }, HOSTS_REFRESH_INTERVAL_MS);
    return () => {
      controller.abort();
      clearInterval(interval);
    };
  }, [load]);

  return { data, loadError, loading, setLoading, load };
}

type HostEntry = NormalizedHosts["hosts"][number];

function renderHostSession(s: HostEntry["sessions"][number]) {
  return (
    <div
      key={s.id}
      style={{ fontSize: 11, color: "var(--color-fg-2)", display: "flex", gap: 6 }}
    >
      <span
        style={{
          color: s.dormant ? "var(--color-fg-3)" : "var(--color-hig-green)",
          flexShrink: 0,
        }}
      >
        {s.dormant ? "dormant" : "live"}
      </span>
      <span style={{ flexShrink: 0 }}>{s.title || s.id}</span>
      {s.agent && (
        <span style={{ color: "var(--color-fg-3)", flexShrink: 0 }}>· {s.agent}</span>
      )}
      <span
        style={{
          color: "var(--color-fg-3)",
          overflow: "hidden",
          textOverflow: "ellipsis",
          whiteSpace: "nowrap",
        }}
      >
        · {s.cwd}
      </span>
    </div>
  );
}

function renderHostCard(host: HostEntry) {
  return (
    <div
      key={host.name}
      style={{
        border: "1px solid var(--color-line-0)",
        borderRadius: 8,
        padding: 10,
        display: "flex",
        flexDirection: "column",
        gap: 6,
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
        <strong style={{ fontSize: 12, color: "var(--color-fg-0)" }}>
          {host.name}
        </strong>
        <span
          className="ghostmux-header-chip"
          aria-label={`Host OS: ${host.platformLabel}`}
        >
          {host.platformLabel}
        </span>
        <span style={{ fontSize: 11, color: "var(--color-fg-3)" }}>{host.status}</span>
        {host.self && (
          <span style={{ fontSize: 10, color: "var(--color-hig-blue)", fontWeight: 600 }}>
            self
          </span>
        )}
        <span style={{ fontSize: 10, color: "var(--color-fg-3)", marginLeft: "auto" }}>
          {formatHostRelTime(host.lastSeen)}
        </span>
      </div>

      {!host.ok && (
        <div role="alert" style={{ fontSize: 11, color: "var(--ds-text-primary)", borderLeft: "2px solid var(--color-hig-red)", paddingLeft: 6 }}>
          {host.error || "probe failed"}
        </div>
      )}
      {host.warning && (
        <div style={{ fontSize: 11, color: "var(--color-fg-3)" }}>{host.warning}</div>
      )}

      {host.sessions.length > 0 && (
        <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          {host.sessions.map(renderHostSession)}
          {host.sessionsTruncated && (
            <div style={{ fontSize: 10, color: "var(--color-fg-3)" }}>
              … more sessions not shown
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function renderHostsData(data: NormalizedHosts) {
  return (
    <>
      <div
        style={{
          fontSize: 12,
          color: "var(--color-fg-1)",
          display: "flex",
          alignItems: "center",
          gap: 8,
          flexWrap: "wrap",
        }}
      >
        <strong style={{ color: "var(--color-fg-0)" }}>{data.local.hostname}</strong>
        <span
          className="ghostmux-header-chip"
          aria-label={`Host OS: ${data.local.platformLabel}`}
        >
          {data.local.platformLabel}
        </span>
        <span style={{ color: "var(--color-fg-3)" }}>{data.local.arch}</span>
      </div>

      <div
        role={data.meshReachable ? undefined : "alert"}
        style={meshStatusStyle(data.meshReachable)}
      >
        {data.meshReachable
          ? `mesh: ${data.hosts.length} host${data.hosts.length === 1 ? "" : "s"}`
          : `mesh unreachable: ${data.meshError || "unknown error"}`}
      </div>

      {data.hosts.map(renderHostCard)}
      {data.hostsTruncated && (
        <div style={{ fontSize: 10, color: "var(--color-fg-3)" }}>
          … more hosts not shown
        </div>
      )}
    </>
  );
}

function HostsPanel({ onClose }: { onClose: () => void }) {
  const closeButtonRef = useRef<HTMLButtonElement>(null);
  const { data, loadError, loading, setLoading, load } = useHostsData();

  useEffect(() => {
    closeButtonRef.current?.focus();
  }, []);

  const onContainerKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    },
    [onClose],
  );

  return (
    <div
      className="ghostmux-chooser-backdrop"
      onClick={(e) => closeOnBackdropClick(e, onClose)}
    >
      <div
        tabIndex={0}
        style={SENTINEL_STYLE}
        onFocus={() => closeButtonRef.current?.focus()}
      />

      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={HOSTS_HEADING_ID}
        className="ghostmux-chooser-card"
        onKeyDown={onContainerKeyDown}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={HOSTS_HEADING_ID} className="ghostmux-chooser-title">
            Terminal hosts
          </h2>
          <div style={{ display: "flex", gap: 6, alignItems: "center" }}>
            <button
              onClick={() => { setLoading(true); void load(); }}
              className="ghostmux-chooser-icon-btn"
              aria-label="Refresh hosts"
              title="Refresh"
            >
              ↺
            </button>
            <button
              ref={closeButtonRef}
              onClick={onClose}
              className="ghostmux-chooser-icon-btn"
              aria-label="Close (Esc)"
              title="Close (Esc)"
            >
              ×
            </button>
          </div>
        </div>

        <div
          style={{
            flex: 1,
            overflow: "auto",
            padding: 12,
            display: "flex",
            flexDirection: "column",
            gap: 12,
          }}
        >
          {loading && !data && (
            <div style={{ fontSize: 12, color: "var(--color-fg-3)" }}>Loading…</div>
          )}
          {loadError === "failed" && (
            <div role="alert" style={{ fontSize: 12, color: "var(--ds-text-primary)", borderLeft: "2px solid var(--color-hig-red)", paddingLeft: 6 }}>
              Couldn't load hosts — try refreshing.
            </div>
          )}

          {data && renderHostsData(data)}
        </div>
      </div>

      <div
        tabIndex={0}
        style={SENTINEL_STYLE}
        onFocus={() => closeButtonRef.current?.focus()}
      />
    </div>
  );
}

function RestoreCommandChip({
  command,
  onRun,
  onDismiss,
}: {
  command: string;
  onRun: () => void;
  onDismiss: () => void;
}) {
  const display = command.length > 60 ? command.slice(0, 57) + "…" : command;

  return (
    <div
      className="ghostmux-popup"
      style={{
        position: "absolute",
        bottom: 36,
        left: "50%",
        transform: "translateX(-50%)",
        zIndex: 30,
        borderColor: "color-mix(in oklab, var(--color-hig-blue) 30%, transparent)",
        padding: "8px 12px",
        display: "flex",
        alignItems: "center",
        gap: 10,
        fontSize: 11,
        fontFamily: "var(--ss-font-code)",
        maxWidth: "min(560px, 90vw)",
        pointerEvents: "auto",
        userSelect: "none",
      }}
      title={command}
    >
      <span style={{ opacity: 0.5, flexShrink: 0 }}>last cmd:</span>
      <code style={{ color: "var(--color-hig-blue)", flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
        {display}
      </code>
      <button
        onClick={onRun}
        style={{
          background: "color-mix(in oklab, var(--color-hig-blue) 15%, transparent)",
          border: "1px solid color-mix(in oklab, var(--color-hig-blue) 40%, transparent)",
          borderRadius: 5,
          cursor: "pointer",
          color: "var(--color-hig-blue)",
          fontSize: 11,
          fontFamily: "var(--ss-font-code)",
          padding: "3px 10px",
          fontWeight: 600,
          flexShrink: 0,
        }}
        title={`Re-run: ${command}`}
        aria-label="Re-run last command (governed)"
      >
        Re-run ↵
      </button>
      <button
        onClick={onDismiss}
        style={{ background: "none", border: "none", cursor: "pointer", color: "var(--color-fg-3)", fontSize: 14, padding: "0 2px", lineHeight: 1, flexShrink: 0 }}
        aria-label="Dismiss"
        title="Dismiss"
      >
        ×
      </button>
    </div>
  );
}

function QuotaFailoverBanner({
  copy,
  busy,
  error,
  onConfirm,
  onDismiss,
  onExpire,
}: {
  copy: string;
  busy: boolean;
  error: string | null;
  onConfirm: () => void;
  onDismiss: () => void;
  onExpire?: () => void;
}) {
  const ring = useAttnClass();
  return (
    <div
      role="status"
      aria-live="polite"
      className={ring}
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "center",
        gap: 10,
        padding: "6px 14px",
        fontSize: 12,
        fontFamily: "var(--ss-font-code)",
        color: "var(--color-fg-1)",
        background: "var(--color-surface-1)",
        borderBottom: "1px solid var(--color-border)",
      }}
    >
      <span style={{ flex: 1 }}>{copy}</span>
      <button
        type="button"
        onClick={onConfirm}
        disabled={busy}
        className="ss-btn ss-btn--sm"
      >
        {busy ? "Switching…" : "Confirm"}
      </button>
      <button
        type="button"
        onClick={onDismiss}
        className="ss-btn ss-btn--sm"
      >
        Dismiss
      </button>
      {error && (
        <div style={{ width: "100%", color: "var(--ds-text-primary)", borderLeft: "2px solid var(--color-error)", paddingLeft: 6, fontSize: 11 }}>
          {error}
        </div>
      )}
      {onExpire !== undefined && <AttentionCountdown onExpire={onExpire} paused={busy || error !== null} />}
    </div>
  );
}

function AgentNoticeChip({ notice, onDismiss }: { notice: string; onDismiss: () => void }) {
  return <NoticeChip notice={notice} onDismiss={onDismiss} />;
}

function firstKeymapPrefix(config: TerminalConfig): string | null {
  for (const km of config.keymaps) {
    if (km.prefix) return km.prefix;
  }
  return null;
}

type KeymapMode = TerminalConfig["keymaps"][number];

const KEYMAP_HEADING_STYLE: React.CSSProperties = {
  fontSize: 10,
  fontWeight: 700,
  letterSpacing: "0.1em",
  textTransform: "uppercase",
  color: "var(--color-fg-3)",
  marginBottom: 6,
  borderBottom: "1px solid var(--color-line-0)",
  paddingBottom: 4,
};

const KEYMAP_KEY_LAYOUT: React.CSSProperties = {
  whiteSpace: "nowrap",
  alignSelf: "start",
};

function renderKeymapBinding(
  b: KeymapMode["bindings"][number],
  i: number,
  km: KeymapMode,
  prefixChord: string | null,
) {
  const seqStr = b.sequence.join(" ");
  const label = b.description ?? String(b.action);
  return (
    <React.Fragment key={i}>
      <kbd className="ss-kbd" style={KEYMAP_KEY_LAYOUT}>
        {prefixChord && km.mode === "prefix" ? `${prefixChord} ${seqStr}` : seqStr}
      </kbd>
      <span style={{ fontSize: 11, color: "var(--color-fg-2)", alignSelf: "center" }}>
        {label}
      </span>
    </React.Fragment>
  );
}

function renderKeymapGroup(km: KeymapMode, prefixChord: string | null) {
  return (
    <div key={km.mode} style={{ marginBottom: 16 }}>
      <div style={KEYMAP_HEADING_STYLE}>
        {km.mode} mode
        {km.prefix && (
          <span style={{ marginLeft: 8, fontWeight: 400, textTransform: "none", color: "var(--color-fg-4)" }}>
            (prefix: {km.prefix})
          </span>
        )}
      </div>
      <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", gap: "3px 16px" }}>
        {km.bindings.map((b, i) => renderKeymapBinding(b, i, km, prefixChord))}
      </div>
    </div>
  );
}

const HOME_ROW_LAYER_ROWS: ReadonlyArray<readonly [string, string]> = [
  ["Ctrl + home-row keys", "Digits 1–0 (physical: a s d f g h j k l ;)"],
  ["Ctrl + Super + home-row", "Symbols ! @ # $ % ^ & * ( )"],
  ["Shift + Super + H/J/K/L", "Arrow keys ← ↓ ↑ →"],
];

function renderHomeRowLayer() {
  return (
    <div style={{ marginTop: 4 }}>
      <div style={KEYMAP_HEADING_STYLE}>
        Home-row layer <span style={{ fontWeight: 400, textTransform: "none", color: "var(--color-success)", fontSize: 9, marginLeft: 6 }}>active</span>
      </div>
      <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", gap: "3px 16px" }}>
        {HOME_ROW_LAYER_ROWS.map(([key, desc]) => (
          <React.Fragment key={key}>
            <kbd className="ss-kbd" style={KEYMAP_KEY_LAYOUT}>{key}</kbd>
            <span style={{ fontSize: 11, color: "var(--color-fg-2)", alignSelf: "center" }}>{desc}</span>
          </React.Fragment>
        ))}
      </div>
    </div>
  );
}

function closeOnEscape(e: React.KeyboardEvent, onClose: () => void): void {
  if (e.key === "Escape") {
    e.preventDefault();
    onClose();
  }
}

function KeymapHelpOverlay({
  config,
  onClose,
}: {
  config: TerminalConfig;
  onClose: () => void;
}) {
  const prefixChord = firstKeymapPrefix(config);

  const modeGroups = config.keymaps.filter((km) => km.bindings.length > 0);

  return (
    <div
      className="ghostmux-page ghostmux-modal-backdrop"
      style={{
        position: "absolute",
        inset: 0,
        zIndex: 70,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
      }}
      onClick={(e) => closeOnBackdropClick(e, onClose)}
      onKeyDown={(e) => closeOnEscape(e, onClose)}
      // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
      tabIndex={-1}
    >
      <div
        className="ghostmux-modal"
        style={{
          padding: "20px 28px",
          maxWidth: 600,
          width: "min(96vw, 600px)",
          maxHeight: "80vh",
          overflowY: "auto",
          fontFamily: "var(--ss-font-code)",
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", marginBottom: 16 }}>
          <div style={{ display: "flex", alignItems: "baseline", gap: 10 }}>
            <span style={{ fontSize: 14, fontWeight: 700, color: "var(--color-hig-blue)", letterSpacing: "0.04em" }}>
              SigmaShake Terminal
            </span>
            <span style={{ fontSize: 11, color: "var(--color-fg-3)" }}>key reference</span>
          </div>
          {prefixChord && (
            <span style={{
              fontSize: 11,
              background: "color-mix(in oklab, var(--color-hig-blue) 10%, transparent)",
              border: "1px solid color-mix(in oklab, var(--color-hig-blue) 25%, transparent)",
              borderRadius: 5,
              padding: "2px 10px",
              color: "var(--color-hig-blue)",
            }}>
              prefix: <kbd className="ss-kbd">{prefixChord}</kbd>
            </span>
          )}
          <button
            onClick={onClose}
            className="ghostmux-icon-btn"
            style={{ fontSize: 18, padding: "0 2px" }}
            aria-label="Close help"
            title="Close (Esc)"
          >
            ×
          </button>
        </div>

        {modeGroups.map((km) => renderKeymapGroup(km, prefixChord))}

        {config.homeRowLayer && renderHomeRowLayer()}

        <div style={{ marginTop: 16, fontSize: 10, color: "var(--color-fg-4)", textAlign: "right" }}>
          Press <kbd className="ss-kbd">Esc</kbd> or click outside to close
        </div>
      </div>
    </div>
  );
}

const pageStyle: React.CSSProperties = {
  display: "flex",
  flexDirection: "column",
  height: "100%",
  position: "relative",
  outline: "none",
  overflow: "hidden",
};

export function formatRelTime(iso: string): string {
  const then = new Date(iso).getTime();
  if (!Number.isFinite(then)) return "never";
  const m = Math.floor((Date.now() - then) / 60_000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  return `${Math.floor(h / 24)}d ago`;
}
