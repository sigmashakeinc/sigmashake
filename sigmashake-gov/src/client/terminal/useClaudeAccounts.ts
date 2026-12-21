import { useCallback, useEffect, useRef, useState } from "react";
import type { ApiResult } from "./apiResult";
import {
  claudeErrorMessage,
  fetchClaudeAccounts,
  fetchClaudeActivity,
  fetchClaudeSettings,
  fetchClaudeUsage,
  type ClaudeAccountSettings,
  type ClaudeAccountsList,
  type ClaudeActivitySnapshot,
  type ClaudeNext,
  type ClaudeUsageAccount,
} from "./claudeAccountsClient";
import { CLAUDE_USAGE_POLL_MS } from "./claudeAccountsModel";

export interface ClaudeResource<T> {
  data: T | null;
  error: string | null;
  errorStatus: number | null;
  loading: boolean;
  refresh: () => void;
}

interface ResourceState<T> {
  data: T | null;
  error: string | null;
  errorStatus: number | null;
  loading: boolean;
}

type SetResourceState<T> = (update: (prev: ResourceState<T>) => ResourceState<T>) => void;

function applyResult<T>(result: ApiResult<T>, setState: SetResourceState<T>): void {
  if (result.kind === "success") {
    setState(() => ({ data: result.data, error: null, errorStatus: null, loading: false }));
    return;
  }
  setState((prev) => ({
    data: prev.data,
    error: claudeErrorMessage(result),
    errorStatus: result.kind === "http" ? result.status : null,
    loading: false,
  }));
}

function startResourceLoader<T>(
  fetcherRef: { readonly current: (signal: AbortSignal) => Promise<ApiResult<T>> },
  setState: SetResourceState<T>,
  pollMs: number | null,
): () => void {
  let cancelled = false;
  let controller: AbortController | null = null;
  let lastLoadAt = 0;

  const load = () => {
    controller?.abort();
    const own = new AbortController();
    controller = own;
    lastLoadAt = Date.now();
    setState((prev) => ({ ...prev, loading: true }));
    void fetcherRef.current(own.signal).then((result) => {
      if (cancelled || own.signal.aborted) return;
      applyResult(result, setState);
    });
  };

  load();
  let timer: ReturnType<typeof setInterval> | null = null;
  const onVisible = () => {
    if (
      pollMs !== null &&
      document.visibilityState === "visible" &&
      Date.now() - lastLoadAt >= pollMs
    ) {
      load();
    }
  };
  if (pollMs !== null) {
    timer = setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, pollMs);
    document.addEventListener("visibilitychange", onVisible);
  }
  return () => {
    cancelled = true;
    controller?.abort();
    if (timer !== null) clearInterval(timer);
    document.removeEventListener("visibilitychange", onVisible);
  };
}

export function useClaudeResource<T>(
  fetcher: (signal: AbortSignal) => Promise<ApiResult<T>>,
  active: boolean,
  pollMs: number | null,
): ClaudeResource<T> {
  const [state, setState] = useState<ResourceState<T>>({
    data: null,
    error: null,
    errorStatus: null,
    loading: false,
  });
  const [tick, setTick] = useState(0);
  const fetcherRef = useRef(fetcher);
  useEffect(() => {
    fetcherRef.current = fetcher;
  }, [fetcher]);

  useEffect(() => {
    if (!active) return undefined;
    return startResourceLoader(fetcherRef, setState, pollMs);
  }, [active, pollMs, tick]);

  const refresh = useCallback(() => setTick((t) => t + 1), []);
  return { ...state, refresh };
}

export function useNow(intervalMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(timer);
  }, [intervalMs]);
  return now;
}

export function useClaudeAccountList(active: boolean): ClaudeResource<ClaudeAccountsList> {
  return useClaudeResource(fetchClaudeAccounts, active, null);
}

export interface ClaudeUsageResource extends ClaudeResource<ClaudeUsageAccount[]> {
  next: ClaudeNext | null;
}

export function useClaudeUsage(active: boolean): ClaudeUsageResource {
  const res = useClaudeResource(fetchClaudeUsage, active, CLAUDE_USAGE_POLL_MS);
  return {
    ...res,
    data: res.data === null ? null : res.data.accounts,
    next: res.data === null ? null : res.data.next,
  };
}

export function useClaudeSettings(active: boolean): ClaudeResource<ClaudeAccountSettings> {
  return useClaudeResource(fetchClaudeSettings, active, CLAUDE_USAGE_POLL_MS);
}

export const CLAUDE_ACTIVITY_OPEN_POLL_MS = 1_000;
export const CLAUDE_ACTIVITY_CLOSED_POLL_MS = 5_000;

type ActivityFetcher = (signal: AbortSignal) => Promise<ApiResult<ClaudeActivitySnapshot>>;
type ActivitySetState = (update: (prev: ResourceState<ClaudeActivitySnapshot>) => ResourceState<ClaudeActivitySnapshot>) => void;

interface ShownActivity {
  key: string | null;
  error: string | null;
  errorStatus: number | null;
  loading: boolean;
}

function activityKey(snap: ClaudeActivitySnapshot): string {
  const rest: Partial<ClaudeActivitySnapshot> = { ...snap };
  delete rest.at;
  return JSON.stringify(rest);
}

function isShown(shown: ShownActivity, key: string): boolean {
  return key === shown.key && shown.error === null && shown.errorStatus === null && !shown.loading;
}

function showSnapshot(shown: ShownActivity, setState: ActivitySetState, snap: ClaudeActivitySnapshot): void {
  const key = activityKey(snap);
  if (isShown(shown, key)) return;
  Object.assign(shown, { key, error: null, errorStatus: null, loading: false });
  setState(() => ({ data: snap, error: null, errorStatus: null, loading: false }));
}

function showFailure(
  shown: ShownActivity,
  setState: ActivitySetState,
  error: string,
  errorStatus: number | null,
): void {
  if (error === shown.error && errorStatus === shown.errorStatus && !shown.loading) return;
  Object.assign(shown, { error, errorStatus, loading: false });
  setState((prev) => ({ data: prev.data, error, errorStatus, loading: false }));
}

function showFirstLoading(shown: ShownActivity, setState: ActivitySetState): void {
  if (shown.key !== null || shown.loading) return;
  shown.loading = true;
  setState((prev) => ({ ...prev, loading: true }));
}

function createActivityLoader(
  fetcherRef: { current: ActivityFetcher },
  setState: ActivitySetState,
): { load: () => void; cancel: () => void } {
  let cancelled = false;
  let inFlight = false;
  const controller = new AbortController();
  const shown: ShownActivity = { key: null, error: null, errorStatus: null, loading: false };

  const onResult = (result: ApiResult<ClaudeActivitySnapshot>) => {
    inFlight = false;
    if (cancelled) return;
    if (result.kind === "success") {
      showSnapshot(shown, setState, result.data);
      return;
    }
    showFailure(shown, setState, claudeErrorMessage(result), result.kind === "http" ? result.status : null);
  };
  const onReject = () => {
    inFlight = false;
    if (!cancelled) showFailure(shown, setState, "The activity request failed.", null);
  };
  const load = () => {
    if (inFlight) return;
    inFlight = true;
    showFirstLoading(shown, setState);
    fetcherRef.current(controller.signal).then(onResult, onReject);
  };
  const cancel = () => {
    cancelled = true;
    controller.abort();
  };
  return { load, cancel };
}

function startActivityPoll(loadRef: { current: (() => void) | null }, detailsOpen: boolean): () => void {
  const tick = () => {
    if (document.visibilityState === "visible") loadRef.current?.();
  };
  if (detailsOpen) tick();
  const timer = setInterval(tick, detailsOpen ? CLAUDE_ACTIVITY_OPEN_POLL_MS : CLAUDE_ACTIVITY_CLOSED_POLL_MS);
  document.addEventListener("visibilitychange", tick);
  return () => {
    clearInterval(timer);
    document.removeEventListener("visibilitychange", tick);
  };
}

export function useClaudeActivity(
  active: boolean,
  fetcher: (signal: AbortSignal) => Promise<ApiResult<ClaudeActivitySnapshot>> = fetchClaudeActivity,
  detailsOpen = true,
): ClaudeResource<ClaudeActivitySnapshot> {
  const [state, setState] = useState<ResourceState<ClaudeActivitySnapshot>>({
    data: null,
    error: null,
    errorStatus: null,
    loading: false,
  });
  const fetcherRef = useRef(fetcher);
  useEffect(() => {
    fetcherRef.current = fetcher;
  }, [fetcher]);
  const loadRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!active) return undefined;
    const loader = createActivityLoader(fetcherRef, setState);
    loadRef.current = loader.load;
    loader.load();
    return () => {
      loader.cancel();
      loadRef.current = null;
    };
  }, [active]);

  useEffect(() => {
    if (!active) return undefined;
    return startActivityPoll(loadRef, detailsOpen);
  }, [active, detailsOpen]);

  const refresh = useCallback(() => loadRef.current?.(), []);
  return { ...state, refresh };
}
