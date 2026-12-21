import {useCallback, useEffect, useState} from "react";
import {clampVolume, DEFAULT_PREFS, type Ae86Prefs} from "../components/ae86PushRunModel";
import {
  ae86PlayMessage,
  ae86PrefSetMessage,
  ae86PrefsRequestMessage,
  parseAe86PrefsMessage,
} from "./ae86PrefsBridge";

function framedParent(): Window | null {
  if (typeof window === "undefined") return null;
  const parent: Window | undefined = window.parent;
  return parent !== undefined && parent !== window ? parent : null;
}

function post(message: unknown): void {
  const parent = framedParent();
  if (parent === null) return;
  try {
    parent.postMessage(message, "*");
  } catch {
  }
}

export interface Ae86PrefsBridge {
  readonly prefs: Ae86Prefs;
  readonly connected: boolean;
  readonly setEnabled: (enabled: boolean) => void;
  readonly setVolume: (volume: number) => void;
  readonly testRun: () => void;
}

export function useAe86PrefsBridge(): Ae86PrefsBridge {
  const [prefs, setPrefs] = useState<Ae86Prefs>(DEFAULT_PREFS);
  const connected = framedParent() !== null;

  useEffect(() => {
    const parent = framedParent();
    if (parent === null) return undefined;
    const onMessage = (event: MessageEvent): void => {
      const next = parseAe86PrefsMessage(event, parent);
      if (next !== null) setPrefs(next);
    };
    window.addEventListener("message", onMessage);
    post(ae86PrefsRequestMessage());
    return () => window.removeEventListener("message", onMessage);
  }, []);

  const setEnabled = useCallback((enabled: boolean): void => {
    setPrefs((p) => ({...p, enabled}));
    post(ae86PrefSetMessage({pref: "enabled", value: enabled}));
  }, []);

  const setVolume = useCallback((volume: number): void => {
    const clamped = clampVolume(volume);
    setPrefs((p) => ({...p, volume: clamped}));
    post(ae86PrefSetMessage({pref: "volume", value: clamped}));
  }, []);

  const testRun = useCallback((): void => post(ae86PlayMessage()), []);

  return {prefs, connected, setEnabled, setVolume, testRun};
}
