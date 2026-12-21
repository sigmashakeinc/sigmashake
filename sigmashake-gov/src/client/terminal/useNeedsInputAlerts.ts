import { useCallback, useEffect, useReducer, useRef } from "react";
import {
  EMPTY_TOAST_QUEUE,
  askedAfterAnswer,
  decideNotification,
  nextWaitingSessionId,
  toastQueueReducer,
  visibleToasts,
  type NotifyPermission,
  type WaitingEpisode,
  type WaitingSession,
} from "./needsInputToasts";

const ASKED_KEY = "sigmashake.terminal.needsInputNotifyAsked";

function readPermission(): NotifyPermission {
  if (typeof Notification === "undefined") return "unsupported";
  return Notification.permission;
}

let askedInMemory = false;

function readAsked(): boolean {
  if (askedInMemory) return true;
  try {
    return localStorage.getItem(ASKED_KEY) === "1";
  } catch {
    return false;
  }
}

function markAsked(): void {
  askedInMemory = true;
  try {
    localStorage.setItem(ASKED_KEY, "1");
  } catch {
  }
}

export interface NeedsInputAlerts {
  shown: WaitingEpisode[];
  overflow: number;
  overflowKeys: string[];
  activate: (sessionId: string) => void;
  expire: (sessionIds: readonly string[]) => void;
  expireAll: () => void;
  nextWaitingSessionId: () => string | null;
}

type ToastAction = Parameters<typeof toastQueueReducer>[1];
type ToastQueue = Parameters<typeof toastQueueReducer>[0];

function notifySession(
  w: WaitingSession,
  line: string,
  notified: Set<string>,
  onActivateRef: { readonly current: (sessionId: string) => void },
): void {
  const decision = decideNotification({
    permission: readPermission(),
    hidden: typeof document !== "undefined" && document.hidden,
    asked: readAsked(),
    notified: notified.has(w.sessionId),
    gesture: false,
  });
  if (decision !== "show") return;
  notified.add(w.sessionId);
  try {
    const n = new Notification(`${w.windowName} needs input`, {
      body: line !== "" ? line : "A session is waiting for your answer.",
      tag: `ssg-needs-input-${w.sessionId}`,
    });
    n.onclick = () => {
      try {
        window.focus();
      } catch {
      }
      onActivateRef.current(w.sessionId);
      n.close();
    };
  } catch {
  }
}

interface EpisodeRefs {
  waiting: { readonly current: readonly WaitingSession[] };
  queue: { readonly current: ToastQueue };
  focused: { readonly current: string | undefined };
  readLine: { readonly current: (waiting: WaitingSession) => string };
  notified: { readonly current: Set<string> };
}

function syncEpisodes(
  refs: EpisodeRefs,
  dispatch: (action: ToastAction) => void,
  notifyOne: (w: WaitingSession, line: string) => void,
): void {
  const now = refs.waiting.current;
  const ids = now.map((w) => w.sessionId);
  dispatch({ type: "sync", waiting: ids });
  for (const id of [...refs.notified.current]) {
    if (!ids.includes(id)) refs.notified.current.delete(id);
  }
  for (const w of now) {
    const known = refs.queue.current.episodes.some((e) => e.sessionId === w.sessionId);
    if (known) continue;
    const line = refs.readLine.current(w);
    dispatch({
      type: "add",
      sessionId: w.sessionId,
      windowId: w.windowId,
      windowName: w.windowName,
      line,
      now: Date.now(),
    });
    notifyOne(w, line);
  }
  if (refs.focused.current !== undefined) {
    dispatch({ type: "focus", sessionId: refs.focused.current });
  }
}

function notifyOnHidden(
  refs: EpisodeRefs,
  notifyOne: (w: WaitingSession, line: string) => void,
): void {
  if (!document.hidden) return;
  for (const w of refs.waiting.current) {
    const ep = refs.queue.current.episodes.find((e) => e.sessionId === w.sessionId);
    notifyOne(w, ep?.line ?? "");
  }
}

function requestPermissionFromGesture(
  askingRef: { current: boolean },
  refs: EpisodeRefs,
  notifyOne: (w: WaitingSession, line: string) => void,
): void {
  if (askingRef.current) return;
  const decision = decideNotification({
    permission: readPermission(),
    hidden: typeof document !== "undefined" && document.hidden,
    asked: readAsked(),
    notified: false,
    gesture: true,
  });
  if (decision !== "request") return;
  askingRef.current = true;
  void Notification.requestPermission()
    .then((result) => {
      if (askedAfterAnswer(result)) markAsked();
      for (const still of refs.waiting.current) notifyOne(still, refs.readLine.current(still));
    })
    .catch(() => {
    })
    .finally(() => {
      askingRef.current = false;
    });
}

export function useNeedsInputAlerts(args: {
  waiting: readonly WaitingSession[];
  focusedSessionId: string | undefined;
  readLine: (waiting: WaitingSession) => string;
  onActivate: (sessionId: string) => void;
}): NeedsInputAlerts {
  const { waiting, focusedSessionId } = args;
  const [queue, dispatch] = useReducer(toastQueueReducer, EMPTY_TOAST_QUEUE);

  const queueRef = useRef(queue);
  queueRef.current = queue;
  const waitingRef = useRef(waiting);
  waitingRef.current = waiting;
  const focusedRef = useRef(focusedSessionId);
  focusedRef.current = focusedSessionId;
  const readLineRef = useRef(args.readLine);
  readLineRef.current = args.readLine;
  const onActivateRef = useRef(args.onActivate);
  onActivateRef.current = args.onActivate;
  const notifiedRef = useRef<Set<string>>(new Set());
  const refs: EpisodeRefs = {
    waiting: waitingRef,
    queue: queueRef,
    focused: focusedRef,
    readLine: readLineRef,
    notified: notifiedRef,
  };

  const notifyOne = useCallback((w: WaitingSession, line: string): void => {
    notifySession(w, line, notifiedRef.current, onActivateRef);
  }, []);

  const waitingKey = waiting.map((w) => w.sessionId).join("\n");
  // biome-ignore lint/correctness/useExhaustiveDependencies: waitingKey stands for waitingRef
  useEffect(() => {
    syncEpisodes(refs, dispatch, notifyOne);
  }, [waitingKey, notifyOne]);

  useEffect(() => {
    if (focusedSessionId !== undefined) dispatch({ type: "focus", sessionId: focusedSessionId });
  }, [focusedSessionId]);

  useEffect(() => {
    if (typeof document === "undefined") return;
    const onVisibility = (): void => notifyOnHidden(refs, notifyOne);
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [notifyOne]);

  const askingRef = useRef(false);

  const askFromGesture = useCallback((): void => {
    requestPermissionFromGesture(askingRef, refs, notifyOne);
    // biome-ignore lint/correctness/useExhaustiveDependencies: refs holds stable ref objects
  }, [notifyOne]);

  const activate = useCallback(
    (sessionId: string) => {
      askFromGesture();
      dispatch({ type: "focus", sessionId });
      onActivateRef.current(sessionId);
    },
    [askFromGesture],
  );

  const expire = useCallback((sessionIds: readonly string[]) => {
    for (const sessionId of sessionIds) dispatch({ type: "expire", sessionId });
  }, []);

  const expireAll = useCallback(() => dispatch({ type: "expire-all" }), []);

  const nextWaiting = useCallback(
    () => nextWaitingSessionId(queueRef.current, focusedRef.current),
    [],
  );

  const v = visibleToasts(queue);
  return { shown: v.shown, overflow: v.overflow, overflowKeys: v.overflowKeys, activate, expire, expireAll, nextWaitingSessionId: nextWaiting };
}
