import { useCallback, useEffect, useRef, useState } from "react";
import type { NoticeTone } from "./NoticeChip";
import { after } from "../../lib/timers";

export const NOTICE_MS = 6_000;

export interface TimedNotice {
  text: string | null;
  tone: NoticeTone;
  count: number;
  show: (text: string, tone?: NoticeTone) => void;
  dismiss: () => void;
}

export function useTimedNotice(ms: number = NOTICE_MS): TimedNotice {
  const [state, setState] = useState<{ text: string | null; tone: NoticeTone; count: number }>({
    text: null,
    tone: "error",
    count: 0,
  });
  const timer = useRef<(() => void) | null>(null);
  const stop = useCallback(() => {
    timer.current?.();
    timer.current = null;
  }, []);
  const dismiss = useCallback(() => {
    stop();
    setState((previous) => ({ ...previous, text: null }));
  }, [stop]);
  const show = useCallback(
    (text: string, tone: NoticeTone = "error") => {
      stop();
      setState((previous) => ({ text, tone, count: previous.count + 1 }));
      timer.current = after(ms, dismiss);
    },
    [stop, dismiss, ms],
  );
  useEffect(() => stop, [stop]);
  return { text: state.text, tone: state.tone, count: state.count, show, dismiss };
}
