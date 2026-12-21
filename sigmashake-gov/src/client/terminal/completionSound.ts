import { csrfHeaders } from "../lib/csrf";

export const COMPLETION_SOUND_PREF_KEY = "completion_sound";
export const COMPLETION_SOUND_URL = "/api/terminal/completion-sound";
export const DEFAULT_COMPLETION_SOUND_VOLUME = 0.8;
export const COMPLETION_SOUND_DEBOUNCE_MS = 3_000;

export interface CompletionSoundPrefs {
  enabled: boolean;
  path: string;
  volume: number;
}

export const DEFAULT_COMPLETION_SOUND: CompletionSoundPrefs = {
  enabled: false,
  path: "",
  volume: DEFAULT_COMPLETION_SOUND_VOLUME,
};

export interface TurnSession {
  id: string;
  claude_turn_done_seq?: number;
}

export interface TurnsFinished {
  next: Map<string, number>;
  fired: string[];
}

export function clampVolume(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value)) {
    return DEFAULT_COMPLETION_SOUND_VOLUME;
  }
  return Math.min(1, Math.max(0, value));
}

export function resolveCompletionSound(
  prefs: Record<string, unknown> | null | undefined,
): CompletionSoundPrefs {
  const raw = prefs?.[COMPLETION_SOUND_PREF_KEY];
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    return { ...DEFAULT_COMPLETION_SOUND };
  }
  const value = raw as Record<string, unknown>;
  return {
    enabled: value["enabled"] === true,
    path: typeof value["path"] === "string" ? value["path"] : "",
    volume: clampVolume(value["volume"]),
  };
}

export function turnsFinished(
  prev: ReadonlyMap<string, number>,
  sessions: readonly TurnSession[],
): TurnsFinished {
  const next = new Map<string, number>();
  const fired: string[] = [];
  for (const session of sessions) {
    const seq = session.claude_turn_done_seq;
    if (typeof seq !== "number" || !Number.isFinite(seq)) {
      const kept = prev.get(session.id);
      if (kept !== undefined) next.set(session.id, kept);
      continue;
    }
    const before = prev.get(session.id);
    next.set(session.id, seq);
    if (before !== undefined && seq > 0 && seq !== before) fired.push(session.id);
  }
  return { next, fired };
}

export interface PlayResult {
  ok: boolean;
  status?: number;
  skipped?: "debounce";
  reason?: "blocked" | "decode";
}

export interface SoundAudio {
  setVolume(volume: number): void;
  play(): Promise<void>;
  onDone(listener: () => void): void;
}

export interface SoundDeps {
  now(): number;
  fetch(url: string, init: RequestInit): Promise<Response>;
  createAudio(src: string): SoundAudio;
  createObjectUrl(blob: Blob): string;
  revokeObjectUrl(url: string): void;
}

export function createCompletionSoundPlayer(
  deps: SoundDeps,
): (volume: number) => Promise<PlayResult> {
  let lastStartedAt: number | null = null;
  return async function play(volume: number): Promise<PlayResult> {
    const now = deps.now();
    if (lastStartedAt !== null && now - lastStartedAt < COMPLETION_SOUND_DEBOUNCE_MS) {
      return { ok: false, skipped: "debounce" };
    }
    lastStartedAt = now;
    let response: Response;
    try {
      response = await deps.fetch(COMPLETION_SOUND_URL, {
        headers: { ...csrfHeaders() },
        cache: "no-store",
      });
    } catch {
      lastStartedAt = null;
      return { ok: false };
    }
    if (!response.ok) {
      lastStartedAt = null;
      return { ok: false, status: response.status };
    }
    let url: string;
    try {
      url = deps.createObjectUrl(await response.blob());
    } catch {
      lastStartedAt = null;
      return { ok: false, status: response.status, reason: "decode" };
    }
    const revoke = (): void => deps.revokeObjectUrl(url);
    try {
      const audio = deps.createAudio(url);
      audio.setVolume(clampVolume(volume));
      audio.onDone(revoke);
      await audio.play();
      return { ok: true, status: response.status };
    } catch (error) {
      revoke();
      lastStartedAt = null;
      const blocked = (error as { name?: unknown } | null)?.name === "NotAllowedError";
      return { ok: false, status: response.status, reason: blocked ? "blocked" : "decode" };
    }
  };
}

function defaultAudio(src: string): SoundAudio {
  const audio = new Audio(src);
  return {
    setVolume: (volume) => {
      audio.volume = volume;
    },
    play: () => audio.play(),
    onDone: (listener) => {
      audio.addEventListener("ended", () => listener());
      audio.addEventListener("error", () => listener());
    },
  };
}

const defaultPlayer = createCompletionSoundPlayer({
  now: () => Date.now(),
  fetch: (url, init) => fetch(url, init),
  createAudio: defaultAudio,
  createObjectUrl: (blob) => URL.createObjectURL(blob),
  revokeObjectUrl: (url) => URL.revokeObjectURL(url),
});

export function playCompletionSound(volume: number): Promise<PlayResult> {
  return defaultPlayer(volume).catch((): PlayResult => ({ ok: false }));
}

export function completionSoundMessage(result: PlayResult): string {
  if (result.ok) return "Playing";
  if (result.skipped === "debounce") return "A sound just played. Try again in a moment.";
  if (result.reason === "blocked") {
    return "Your browser blocked audio. Click Test sound once to allow it.";
  }
  switch (result.status) {
    case 404:
      return "File not found or sound off";
    case 415:
      return "Unsupported audio type";
    case 413:
      return "File too large (max 10 MB)";
    case 400:
      return "Path must be an absolute path to a file";
    default:
      return "Could not play the sound";
  }
}

export async function saveCompletionSound(
  next: CompletionSoundPrefs,
  put: (partial: Record<string, unknown>) => Promise<unknown>,
): Promise<boolean> {
  const doc = await put({
    [COMPLETION_SOUND_PREF_KEY]: {
      enabled: next.enabled,
      path: next.path,
      volume: clampVolume(next.volume),
    },
  });
  return doc !== null && doc !== undefined;
}
