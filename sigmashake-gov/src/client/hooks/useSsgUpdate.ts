import {
  type Dispatch,
  type SetStateAction,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import {csrfHeaders} from '../lib/csrf';
import {canOfferUpdate} from '../lib/update-offer';
import {callRefusal} from '../lib/whoami';
import {type HealthResponse} from './useConfigGuard';
import {useFetch} from './useFetch';

const POLL_MS = 30 * 60 * 1000;

const RESTART_TIMEOUT_MS = 60_000;
const RESTART_POLL_MS = 2_000;

export type ApplyPhase =
  | 'idle'
  | 'running'
  | 'restarting'
  | 'done'
  | 'error'
  | 'failed'
  | 'unsupported';

const APPLY_FAILED_PHASES = new Set(['failed', 'incomplete', 'noop', 'no-op']);

export interface ApplyState {
  phase: ApplyPhase;
  lines: string[];
  statusLine: string;
  howToUpdate?: string | undefined;
  exitCode?: number | undefined;
  recovery?: string | undefined;
}

const DEFAULT_RECOVERY_HINT =
  'Run `ssg update` in a terminal, or reinstall from https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh.';

const IDLE_APPLY_STATE: ApplyState = {
  phase: 'idle',
  lines: [],
  statusLine: '',
};

interface ApplyJobResponse {
  jobId?: string;
}

interface ApplyFrame {
  phase?: string;
  line?: string;
  howToUpdate?: string;
  exitCode?: number;
}

interface ApplyCtx {
  applyPhaseRef: {current: ApplyPhase};
  preApplyVersionRef: {current: string};
  applyTargetVersionRef: {current: string};
  applyTerminalRef: {current: boolean};
  updateApplyState: (next: Partial<ApplyState>) => void;
  setApplyState: Dispatch<SetStateAction<ApplyState>>;
  setStaleAfterApply: (stale: boolean) => void;
  health: HealthResponse | null | undefined;
}

interface ApplySession {
  es: EventSource;
  settled: boolean;
}

const DONE_RESTART_STATE: Partial<ApplyState> = {
  phase: 'done',
  statusLine: 'Update applied — reloading…',
};

function readRestartFlags(
  h: HealthResponse,
  targetVersion: string,
  baseStartedAt: unknown,
  priorVersion: string,
) {
  const newVersion = h.version ?? '';
  const startedAtChanged =
    h.startedAt !== undefined && h.startedAt !== baseStartedAt;
  const reachedTarget = targetVersion !== '' && newVersion === targetVersion;
  const cameBackStale =
    startedAtChanged &&
    priorVersion !== '' &&
    newVersion !== '' &&
    newVersion === priorVersion &&
    !reachedTarget;
  return {newVersion, startedAtChanged, reachedTarget, cameBackStale};
}

function judgeRestart(
  h: HealthResponse,
  targetVersion: string,
  baseStartedAt: unknown,
  priorVersion: string,
  deadline: number,
): Partial<ApplyState> | null {
  const flags = readRestartFlags(h, targetVersion, baseStartedAt, priorVersion);

  if (flags.reachedTarget) return DONE_RESTART_STATE;

  if (flags.cameBackStale) {
    return {
      phase: 'failed',
      statusLine: `Update didn't complete — still on v${flags.newVersion}.`,
      recovery: DEFAULT_RECOVERY_HINT,
    };
  }

  if (flags.startedAtChanged && targetVersion === '') return DONE_RESTART_STATE;

  if (Date.now() > deadline) {
    return {
      phase: 'error',
      statusLine:
        'Timed out waiting for the daemon to restart. Check the daemon manually.',
    };
  }
  return null;
}

function waitForRestart(
  ctx: ApplyCtx,
  targetVersion: string,
  baseStartedAt: unknown,
  priorVersion: string,
): void {
  const deadline = Date.now() + RESTART_TIMEOUT_MS;
  const poll = setInterval(async () => {
    try {
      const r = await fetch('/api/health', {credentials: 'same-origin'});
      if (!r.ok) return;
      const h = (await r.json()) as HealthResponse;
      const outcome = judgeRestart(
        h,
        targetVersion,
        baseStartedAt,
        priorVersion,
        deadline,
      );
      if (outcome === null) return;
      clearInterval(poll);
      ctx.applyTerminalRef.current = true;
      ctx.updateApplyState(outcome);
    } catch {
    }
  }, RESTART_POLL_MS);
}

function pollForRestart(ctx: ApplyCtx): void {
  const targetVersion =
    ctx.applyTargetVersionRef.current || ctx.health?.latestVersion || '';
  const currentStartedAt = ctx.health?.startedAt;
  waitForRestart(
    ctx,
    targetVersion,
    currentStartedAt,
    ctx.preApplyVersionRef.current,
  );
}

function settleStream(session: ApplySession): void {
  session.settled = true;
  session.es.close();
}

function onOutputFrame(ctx: ApplyCtx, frame: ApplyFrame): void {
  ctx.setApplyState(prev => ({
    ...prev,
    lines: [...prev.lines, frame.line ?? ''].slice(-80),
    statusLine: frame.line ?? prev.statusLine,
  }));
}

function onRestartingFrame(ctx: ApplyCtx, session: ApplySession): void {
  settleStream(session);
  ctx.updateApplyState({
    phase: 'restarting',
    statusLine: 'Restarting SSG… polling for the new process.',
  });
  pollForRestart(ctx);
}

function onUnsupportedFrame(
  ctx: ApplyCtx,
  session: ApplySession,
  frame: ApplyFrame,
): void {
  settleStream(session);
  ctx.updateApplyState({
    phase: 'unsupported',
    statusLine:
      "One-click version change isn't available for your install method — use the command below.",
    howToUpdate: frame.howToUpdate,
  });
}

function onFailedFrame(
  ctx: ApplyCtx,
  session: ApplySession,
  frame: ApplyFrame,
): void {
  settleStream(session);
  ctx.applyTerminalRef.current = true;
  ctx.updateApplyState({
    phase: 'failed',
    statusLine: `Update didn't complete — still on v${ctx.preApplyVersionRef.current || (ctx.health?.version ?? '?')}.`,
    recovery: frame.line ?? frame.howToUpdate ?? DEFAULT_RECOVERY_HINT,
    exitCode: frame.exitCode,
  });
}

function onDoneFrame(
  ctx: ApplyCtx,
  session: ApplySession,
  frame: ApplyFrame,
): void {
  settleStream(session);
  ctx.applyTerminalRef.current = true;
  ctx.updateApplyState({
    phase: frame.exitCode === 0 ? 'done' : 'error',
    statusLine:
      frame.exitCode === 0
        ? 'Update complete.'
        : `Update failed (exit ${frame.exitCode ?? '?'}).`,
    exitCode: frame.exitCode,
  });
}

function onErrorFrame(
  ctx: ApplyCtx,
  session: ApplySession,
  frame: ApplyFrame,
): void {
  settleStream(session);
  ctx.applyTerminalRef.current = true;
  ctx.updateApplyState({
    phase: 'error',
    statusLine: frame.line ?? 'Update failed.',
    exitCode: frame.exitCode,
  });
}

function handleApplyFrame(
  ctx: ApplyCtx,
  session: ApplySession,
  frame: ApplyFrame,
): void {
  const phase = frame.phase ?? '';
  if (phase === 'output') return onOutputFrame(ctx, frame);
  if (phase === 'restarting') return onRestartingFrame(ctx, session);
  if (phase === 'unsupported') return onUnsupportedFrame(ctx, session, frame);
  if (APPLY_FAILED_PHASES.has(phase)) return onFailedFrame(ctx, session, frame);
  if (phase === 'done') return onDoneFrame(ctx, session, frame);
  if (phase === 'error') onErrorFrame(ctx, session, frame);
}

function parseApplyFrame(data: string): ApplyFrame | undefined {
  try {
    return JSON.parse(data) as ApplyFrame;
  } catch {
    return undefined;
  }
}

function handleStreamDrop(ctx: ApplyCtx, session: ApplySession): void {
  if (session.settled) return;
  session.es.close();
  if (ctx.applyPhaseRef.current !== 'running') return;
  ctx.updateApplyState({
    phase: 'restarting',
    statusLine: 'Connection dropped — waiting for daemon to come back.',
  });
  pollForRestart(ctx);
}

function streamApplyProgress(ctx: ApplyCtx, jobId: string): void {
  const streamUrl = `/api/update/apply/${encodeURIComponent(jobId)}/stream`;
  const session: ApplySession = {es: new EventSource(streamUrl), settled: false};

  session.es.onmessage = (event: MessageEvent) => {
    const frame = parseApplyFrame(event.data as string);
    if (frame === undefined) return;
    handleApplyFrame(ctx, session, frame);
  };

  session.es.onerror = () => handleStreamDrop(ctx, session);
}

type ApplyStart =
  | {ok: true; jobId: string}
  | {ok: false; statusLine: string};

function applyRequest(rollbackTarget: string): {path: string; payload: Record<string, string>} {
  if (rollbackTarget) return {path: '/api/update/rollback', payload: {version: rollbackTarget}};
  return {path: '/api/update/apply', payload: {}};
}

async function startApplyJob(rollbackTarget: string): Promise<ApplyStart> {
  let jobId: string | null = null;
  const {path, payload} = applyRequest(rollbackTarget);
  const refusal = callRefusal('POST', path);
  if (refusal !== null) return {ok: false, statusLine: refusal};
  try {
    const res = await fetch(path, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json',
        ...csrfHeaders(),
      },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      const text = await res.text().catch(() => '');
      return {
        ok: false,
        statusLine: `Failed to start update (HTTP ${res.status})${text ? `: ${text.slice(0, 120)}` : ''}`,
      };
    }
    const body = (await res.json()) as ApplyJobResponse;
    jobId = body?.jobId ?? null;
  } catch (e) {
    return {
      ok: false,
      statusLine: `Network error: ${e instanceof Error ? e.message : String(e)}`,
    };
  }
  if (!jobId) {
    return {
      ok: false,
      statusLine: 'No job ID returned — update may not be supported.',
    };
  }
  return {ok: true, jobId};
}

async function runApply(ctx: ApplyCtx, targetVersion: string): Promise<void> {
  if (
    ctx.applyPhaseRef.current === 'running' ||
    ctx.applyPhaseRef.current === 'restarting'
  ) {
    return;
  }

  const rollbackTarget = targetVersion.trim();
  ctx.preApplyVersionRef.current = ctx.health?.version ?? '';
  ctx.applyTargetVersionRef.current =
    rollbackTarget || ctx.health?.latestVersion || '';
  ctx.applyTerminalRef.current = false;
  ctx.setStaleAfterApply(false);

  ctx.updateApplyState({
    phase: 'running',
    lines: [],
    statusLine: rollbackTarget
      ? `Starting rollback to v${rollbackTarget}…`
      : 'Starting update…',
    howToUpdate: undefined,
    exitCode: undefined,
    recovery: undefined,
  });

  const started = await startApplyJob(rollbackTarget);
  if (!started.ok) {
    ctx.updateApplyState({phase: 'error', statusLine: started.statusLine});
    return;
  }
  streamApplyProgress(ctx, started.jobId);
}

function nextStaleState(
  applyEnded: boolean,
  runningVersion: string,
  preApplyVersion: string,
  stillAvailable: boolean,
): boolean | null {
  if (!applyEnded) return null;
  if (!runningVersion) return null;
  if (runningVersion !== preApplyVersion) return false;
  return stillAvailable;
}

export function useSsgUpdate() {
  const {data, refetch} = useFetch<HealthResponse>('/api/health');

  const storeManaged = data?.storeManaged === true;

  useEffect(() => {
    if (storeManaged) return;
    const id = setInterval(() => refetch(), POLL_MS);
    return () => clearInterval(id);
  }, [refetch, storeManaged]);

  const runningVersion = data?.version ?? '';
  const stillAvailable =
    !storeManaged &&
    canOfferUpdate(
      data?.updateAvailable === true,
      runningVersion,
      data?.latestVersion ?? '',
    );

  const [checking, setChecking] = useState(false);
  const [applyState, setApplyState] = useState<ApplyState>(IDLE_APPLY_STATE);
  const [staleAfterApply, setStaleAfterApply] = useState(false);
  const applyPhaseRef = useRef<ApplyPhase>('idle');
  const preApplyVersionRef = useRef<string>('');
  const applyTargetVersionRef = useRef<string>('');
  const applyTerminalRef = useRef<boolean>(false);

  useEffect(() => {
    const next = nextStaleState(
      applyTerminalRef.current,
      runningVersion,
      preApplyVersionRef.current,
      stillAvailable,
    );
    if (next !== null) setStaleAfterApply(next);
  }, [runningVersion, stillAvailable]);

  const updateApplyState = useCallback((next: Partial<ApplyState>) => {
    setApplyState(prev => {
      const merged = {...prev, ...next};
      applyPhaseRef.current = merged.phase;
      return merged;
    });
  }, []);

  const dismissStale = useCallback(() => {
    applyTerminalRef.current = false;
    setStaleAfterApply(false);
    updateApplyState({...IDLE_APPLY_STATE});
  }, [updateApplyState]);

  const checkNow = useCallback(async (): Promise<boolean> => {
    if (checking) return false;
    setChecking(true);
    try {
      const res = await fetch('/api/update/check', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
          ...csrfHeaders(),
        },
        body: JSON.stringify({}),
      });
      refetch();
      return res.ok;
    } catch {
      return false;
    } finally {
      setChecking(false);
    }
  }, [checking, refetch]);

  const applyNow = useCallback(
    (targetVersion = ''): Promise<void> =>
      runApply(
        {
          applyPhaseRef,
          preApplyVersionRef,
          applyTargetVersionRef,
          applyTerminalRef,
          updateApplyState,
          setApplyState,
          setStaleAfterApply,
          health: data,
        },
        targetVersion,
      ),
    [data, updateApplyState],
  );

  return {
    updateAvailable: stillAvailable,
    latestVersion: data?.latestVersion ?? '',
    runningVersion,
    storeManaged,
    checking,
    checkNow,
    applyNow,
    rollbackTo: (version: string) => applyNow(version),
    applyState,
    staleAfterApply,
    dismissStale,
    refetch,
  };
}
