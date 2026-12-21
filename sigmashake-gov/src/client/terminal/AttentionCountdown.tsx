import { useEffect, useState } from "react";
import {
  chromeMotionAllowed,
  getChromeMotionHost,
  subscribeChromeMotionHost,
  type ChromeMotionHost,
} from "./chrome/borderGlow";

export const ATTN_CLASS = "term-attn";

export const ATTN_STILL_CLASS = "term-attn--still";

function classFor(motion: boolean): string {
  return motion ? ATTN_CLASS : `${ATTN_CLASS} ${ATTN_STILL_CLASS}`;
}

export function attnClass(): string {
  return classFor(chromeMotionAllowed());
}

export function useAttnClass(): string {
  const [host, setHost] = useState<ChromeMotionHost>(getChromeMotionHost);
  useEffect(() => subscribeChromeMotionHost(setHost), []);
  return classFor(chromeMotionAllowed(host));
}

export const ATTN_DRAIN_ANIMATION = "term-attn-drain";

export const ATTN_COUNTDOWN_MS = 15_000;

export function AttentionCountdown({
  onExpire,
  paused = false,
}: {
  onExpire: () => void;
  paused?: boolean;
}) {
  return (
    <span
      aria-hidden="true"
      className="term-attn-count"
      data-attn-countdown=""
      {...(paused ? { "data-attn-paused": "" } : {})}
      onAnimationEnd={(e) => {
        if (e.target === e.currentTarget && e.animationName === ATTN_DRAIN_ANIMATION) onExpire();
      }}
    />
  );
}
