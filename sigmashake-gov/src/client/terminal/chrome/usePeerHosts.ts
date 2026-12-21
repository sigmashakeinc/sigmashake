import { useCallback, useEffect, useRef, useState } from "react";
import { fetchHosts, normalizeHostsResponse, type NormalizedHosts } from "../hosts";
import type { ApiResult } from "../apiResult";
import { loadPrefs, putPrefs, type TerminalPrefsDocument } from "../prefsClient";

const POLL_MS = 15_000;
const PEER_DOCK_OPEN_KEY = "peer_dock_open";

export interface DockPrefs {
  load: () => Promise<TerminalPrefsDocument | null>;
  put: (partial: Record<string, unknown>) => Promise<TerminalPrefsDocument | null>;
}

const defaultDockPrefs: DockPrefs = { load: loadPrefs, put: putPrefs };

function isVisible(): boolean {
  return typeof document !== "undefined" && document.visibilityState === "visible";
}

function describeFailure(result: ApiResult<unknown>): string {
  if (result.kind === "transport") return result.reason;
  if (result.kind === "http") return result.message || `HTTP ${result.status}`;
  if (result.kind === "protocol") return `unexpected response (HTTP ${result.status})`;
  return "unknown error";
}

function isGatedResult(result: ApiResult<unknown>): boolean {
  return result.kind === "http" && result.status === 401;
}

type Load = () => Promise<void>;

function useHostsLoader(): { data: NormalizedHosts | null; failure: string; gated: boolean; load: Load } {
  const [data, setData] = useState<NormalizedHosts | null>(null);
  const [failure, setFailure] = useState("");
  const [gated, setGated] = useState(false);

  const inflight = useRef<AbortController | null>(null);

  const load = useCallback<Load>(async () => {
    inflight.current?.abort();
    const controller = new AbortController();
    inflight.current = controller;
    const result = await fetchHosts(controller.signal);
    if (controller.signal.aborted) return;
    if (result.kind === "success") {
      setData(normalizeHostsResponse(result.data));
      setFailure("");
      return;
    }
    if (isGatedResult(result)) {
      setGated(true);
      return;
    }
    setFailure(describeFailure(result));
  }, []);

  useEffect(() => {
    void load();
    return () => {
      inflight.current?.abort();
    };
  }, [load]);

  return { data, failure, gated, load };
}

function usePoll(active: boolean, load: Load): void {
  const wasActive = useRef(active);
  useEffect(() => {
    const reopened = active && !wasActive.current;
    wasActive.current = active;
    if (!active) return;
    const refresh = (): void => {
      if (isVisible()) void load();
    };
    if (reopened) refresh();
    const id = setInterval(refresh, POLL_MS);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      clearInterval(id);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [active, load]);
}

function useOpenState(prefs: DockPrefs): [boolean, () => void] {
  const [open, setOpen] = useState(true);
  const current = useRef(true);
  const touched = useRef(false);

  useEffect(() => {
    let live = true;
    void prefs.load().then(
      (doc) => {
        const stored = doc?.prefs[PEER_DOCK_OPEN_KEY];
        if (!live || touched.current || typeof stored !== "boolean") return;
        current.current = stored;
        setOpen(stored);
      },
      () => undefined,
    );
    return () => {
      live = false;
    };
  }, [prefs]);

  const toggle = useCallback(() => {
    touched.current = true;
    const next = !current.current;
    current.current = next;
    setOpen(next);
    void prefs.put({ [PEER_DOCK_OPEN_KEY]: next }).catch(() => undefined);
  }, [prefs]);

  return [open, toggle];
}

export interface PeerHostsState {
  data: NormalizedHosts | null;
  failure: string;
  gated: boolean;
  open: boolean;
  toggle: () => void;
}

export function usePeerHosts(prefs: DockPrefs = defaultDockPrefs): PeerHostsState {
  const { data, failure, gated, load } = useHostsLoader();
  const [open, toggle] = useOpenState(prefs);
  usePoll(open && !gated, load);
  return { data, failure, gated, open, toggle };
}
