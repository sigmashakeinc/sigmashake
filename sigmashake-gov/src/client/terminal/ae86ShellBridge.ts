import {useCallback, useMemo, useRef, type RefObject} from "react";
import {useAe86PushRun, type Ae86PushRunApi} from "../components/Ae86PushRun";
import type {Ae86Prefs} from "../components/ae86PushRunModel";
import {ae86PrefsMessage, type Ae86PrefChange} from "./ae86PrefsBridge";

export type Ae86ShellMessageType = "ae86-pref-set" | "ae86-prefs-request" | "ae86-play";

export type Ae86ShellHandlers = Readonly<Record<Ae86ShellMessageType, (message: object) => void>>;

type Ae86Controls = Pick<Ae86PushRunApi, "play" | "prefs" | "setEnabled" | "setVolume">;

export function createAe86ShellHandlers(
  controls: () => Ae86Controls,
  post: (prefs: Ae86Prefs) => void,
): Ae86ShellHandlers {
  return {
    "ae86-pref-set": (message) => {
      const change = message as Ae86PrefChange;
      if (change.pref === "enabled") controls().setEnabled(change.value);
      else controls().setVolume(change.value);
    },
    "ae86-prefs-request": () => post(controls().prefs),
    "ae86-play": () => controls().play(),
  };
}

export interface Ae86ShellBridge {
  readonly ae86: Ae86PushRunApi;
  readonly handlers: Ae86ShellHandlers;
}

export function useAe86ShellBridge(
  iframeRef: RefObject<HTMLIFrameElement | null>,
): Ae86ShellBridge {
  const post = useCallback(
    (prefs: Ae86Prefs) => {
      iframeRef.current?.contentWindow?.postMessage(ae86PrefsMessage(prefs), "*");
    },
    [iframeRef],
  );
  const ae86 = useAe86PushRun({onExternalPrefs: post});
  const ae86Ref = useRef(ae86);
  ae86Ref.current = ae86;
  const handlers = useMemo(() => createAe86ShellHandlers(() => ae86Ref.current, post), [post]);
  return {ae86, handlers};
}
