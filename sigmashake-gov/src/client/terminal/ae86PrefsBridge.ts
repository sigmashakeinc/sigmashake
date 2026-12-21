import {
  clampVolume,
  VOLUME_MAX_PCT,
  VOLUME_MIN_PCT,
  type Ae86Prefs,
} from "../components/ae86PushRunModel";

export type Ae86PrefChange =
  | {readonly pref: "enabled"; readonly value: boolean}
  | {readonly pref: "volume"; readonly value: number};

export interface Ae86PrefsMessage extends Ae86Prefs {
  readonly source: "ssg-shell";
  readonly type: "ae86-prefs";
}

export type Ae86PrefSetMessage = Ae86PrefChange & {
  readonly source: "ssg-terminal";
  readonly type: "ae86-pref-set";
};

export interface Ae86PrefsRequestMessage {
  readonly source: "ssg-terminal";
  readonly type: "ae86-prefs-request";
}

export interface Ae86PlayMessage {
  readonly source: "ssg-terminal";
  readonly type: "ae86-play";
}

function isRecord(data: unknown): data is Record<string, unknown> {
  return data !== null && typeof data === "object" && !Array.isArray(data);
}

function isVolume(value: unknown): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= VOLUME_MIN_PCT &&
    value <= VOLUME_MAX_PCT
  );
}

export function ae86PrefsMessage(prefs: Ae86Prefs): Ae86PrefsMessage {
  return {source: "ssg-shell", type: "ae86-prefs", enabled: prefs.enabled, volume: prefs.volume};
}

export function ae86PrefsRequestMessage(): Ae86PrefsRequestMessage {
  return {source: "ssg-terminal", type: "ae86-prefs-request"};
}

export function ae86PlayMessage(): Ae86PlayMessage {
  return {source: "ssg-terminal", type: "ae86-play"};
}

export function ae86PrefSetMessage(change: Ae86PrefChange): Ae86PrefSetMessage {
  if (change.pref === "enabled") {
    return {source: "ssg-terminal", type: "ae86-pref-set", pref: "enabled", value: change.value};
  }
  return {
    source: "ssg-terminal",
    type: "ae86-pref-set",
    pref: "volume",
    value: clampVolume(change.value),
  };
}

export function parseAe86PrefsMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): Ae86Prefs | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!isRecord(data) || Object.keys(data).length !== 4) return null;
  if (data["source"] !== "ssg-shell" || data["type"] !== "ae86-prefs") return null;
  const enabled = data["enabled"];
  const volume = data["volume"];
  if (typeof enabled !== "boolean" || !isVolume(volume)) return null;
  return {enabled, volume};
}

export function parseAe86PrefSet(message: Record<string, unknown>): Ae86PrefSetMessage | null {
  if (Object.keys(message).length !== 4) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "ae86-pref-set") return null;
  const value = message["value"];
  if (message["pref"] === "enabled" && typeof value === "boolean") {
    return {source: "ssg-terminal", type: "ae86-pref-set", pref: "enabled", value};
  }
  if (message["pref"] === "volume" && isVolume(value)) {
    return {source: "ssg-terminal", type: "ae86-pref-set", pref: "volume", value};
  }
  return null;
}

export function parseAe86PrefsRequest(
  message: Record<string, unknown>,
): Ae86PrefsRequestMessage | null {
  if (Object.keys(message).length !== 2) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "ae86-prefs-request") return null;
  return ae86PrefsRequestMessage();
}

export function parseAe86Play(message: Record<string, unknown>): Ae86PlayMessage | null {
  if (Object.keys(message).length !== 2) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "ae86-play") return null;
  return ae86PlayMessage();
}
