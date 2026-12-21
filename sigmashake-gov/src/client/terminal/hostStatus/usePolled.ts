import {useEffect, useRef, useState} from 'react';
import {after} from '../../lib/timers';

export function usePolled<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  intervalMs: number,
): T | undefined {
  const [value, setValue] = useState<T | undefined>(undefined);
  const fetcherRef = useRef(fetcher);
  useEffect(() => {
    fetcherRef.current = fetcher;
  }, [fetcher]);
  useEffect(() => {
    let cancelled = false;
    let controller: AbortController | null = null;
    const load = () => {
      controller?.abort();
      const own = new AbortController();
      controller = own;
      void fetcherRef.current(own.signal).then(next => {
        if (!cancelled && !own.signal.aborted) setValue(next);
      });
    };
    load();
    const timer = setInterval(() => {
      if (!document.hidden) load();
    }, intervalMs);
    const onVisible = () => {
      if (!document.hidden) load();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      cancelled = true;
      controller?.abort();
      clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [intervalMs]);
  return value;
}

export function backoffDelay(baseMs: number, maxMs: number, failures: number): number {
  const doubled = baseMs * 2 ** Math.min(Math.max(0, failures), 16);
  return Math.min(Math.max(baseMs, maxMs), doubled);
}

interface BackoffPoll<T> {
  baseMs: number;
  maxMs: number;
  read: (signal: AbortSignal) => Promise<T>;
  failed: (value: T) => boolean;
  onValue: (value: T) => void;
  cancelled: boolean;
  controller: AbortController | null;
  timer: (() => void) | null;
  failures: number;
}

function pollClear<T>(poll: BackoffPoll<T>): void {
  poll.timer?.();
  poll.timer = null;
}

function pollSchedule<T>(poll: BackoffPoll<T>): void {
  if (poll.cancelled) return;
  pollClear(poll);
  poll.timer = after(
    backoffDelay(poll.baseMs, poll.maxMs, poll.failures),
    () => pollTick(poll),
  );
}

function pollIsCurrent<T>(poll: BackoffPoll<T>, own: AbortController): boolean {
  return !poll.cancelled && poll.controller === own;
}

function pollAnswered<T>(
  poll: BackoffPoll<T>,
  own: AbortController,
  next: T,
): void {
  if (!pollIsCurrent(poll, own)) return;
  poll.failures = poll.failed(next) ? poll.failures + 1 : 0;
  poll.onValue(next);
  pollSchedule(poll);
}

function pollRejected<T>(poll: BackoffPoll<T>, own: AbortController): void {
  if (!pollIsCurrent(poll, own)) return;
  poll.failures++;
  pollSchedule(poll);
}

function pollRun<T>(poll: BackoffPoll<T>): void {
  pollClear(poll);
  poll.controller?.abort();
  const own = new AbortController();
  poll.controller = own;
  new Promise<T>(resolve => resolve(poll.read(own.signal))).then(
    next => pollAnswered(poll, own, next),
    () => pollRejected(poll, own),
  );
}

function pollTick<T>(poll: BackoffPoll<T>): void {
  poll.timer = null;
  if (poll.cancelled) return;
  if (document.hidden) pollSchedule(poll);
  else pollRun(poll);
}

function pollVisible<T>(poll: BackoffPoll<T>): void {
  if (document.hidden || poll.cancelled) return;
  pollRun(poll);
}

function pollStop<T>(poll: BackoffPoll<T>): void {
  poll.cancelled = true;
  poll.controller?.abort();
  pollClear(poll);
}

export function usePolledBackoff<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  baseMs: number,
  maxMs: number,
  failed: (value: T) => boolean,
): T | undefined {
  const [value, setValue] = useState<T | undefined>(undefined);
  const fetcherRef = useRef(fetcher);
  const failedRef = useRef(failed);
  useEffect(() => {
    fetcherRef.current = fetcher;
    failedRef.current = failed;
  }, [fetcher, failed]);
  useEffect(() => {
    const poll: BackoffPoll<T> = {
      baseMs,
      maxMs,
      read: signal => fetcherRef.current(signal),
      failed: next => failedRef.current(next),
      onValue: next => setValue(next),
      cancelled: false,
      controller: null,
      timer: null,
      failures: 0,
    };
    pollRun(poll);
    const onVisible = () => pollVisible(poll);
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      pollStop(poll);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [baseMs, maxMs]);
  return value;
}
