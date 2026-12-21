import { useSyncExternalStore } from "react";

export const NARROW_MEDIA_QUERY = "(max-width: 767px)";

let sharedMedia: MediaQueryList | null = null;
let sharedSource: typeof window.matchMedia | null = null;
let sharedWindow: typeof window | null = null;

function narrowMedia(): MediaQueryList | null {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function")
    return null;
  const source = window.matchMedia;
  if (sharedMedia && sharedSource === source && sharedWindow === window)
    return sharedMedia;
  sharedMedia = window.matchMedia(NARROW_MEDIA_QUERY);
  sharedSource = source;
  sharedWindow = window;
  return sharedMedia;
}

function subscribe(onChange: () => void): () => void {
  const media = narrowMedia();
  if (!media) return () => {};
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

function snapshot(): boolean {
  const media = narrowMedia();
  return media ? media.matches : false;
}

export function useNarrowViewport(): boolean {
  return useSyncExternalStore(subscribe, snapshot, () => false);
}
