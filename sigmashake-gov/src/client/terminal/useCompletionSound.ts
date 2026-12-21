import { useEffect, useRef } from "react";
import {
  playCompletionSound,
  resolveCompletionSound,
  turnsFinished,
  type TurnSession,
} from "./completionSound";
import { loadPrefs } from "./prefsClient";

async function playIfEnabled(): Promise<void> {
  try {
    const doc = await loadPrefs();
    const pref = resolveCompletionSound(doc?.prefs);
    if (!pref.enabled || pref.path === "") return;
    await playCompletionSound(pref.volume);
  } catch {
    return;
  }
}

export function useCompletionSound(sessions: readonly TurnSession[]): void {
  const seenRef = useRef<Map<string, number>>(new Map());
  useEffect(() => {
    const { next, fired } = turnsFinished(seenRef.current, sessions);
    seenRef.current = next;
    if (fired.length === 0) return;
    void playIfEnabled();
  }, [sessions]);
}
