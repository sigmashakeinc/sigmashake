import {
  type UiPrefChange,
  uiPrefsChangedMessage,
  uiPrefsRequestMessage,
} from "./uiPrefsBridge";

function framedParent(): Window | null {
  if (typeof window === "undefined") return null;
  return window.parent !== window ? window.parent : null;
}

export function postUiPrefChange(change: UiPrefChange): void {
  const parent = framedParent();
  if (parent === null) return;
  const message = uiPrefsChangedMessage(change);
  if (message === null) return;
  try {
    parent.postMessage(message, "*");
  } catch {
  }
}

export function requestUiPrefs(): void {
  const parent = framedParent();
  if (parent === null) return;
  try {
    parent.postMessage(uiPrefsRequestMessage(), "*");
  } catch {
  }
}
