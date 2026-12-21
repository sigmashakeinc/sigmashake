import {useCallback, useEffect, useMemo, useRef, useState} from "react";
import type {ProbeResult, S2sPhase, S2sSession} from "../../lib/voice-s2s";
import {
  helloMessage,
  isTrustedSource,
  parseToIframe,
  startMessage,
  stopMessage,
  type ToIframeMessage,
} from "../personaVoiceBridge";
import {clampLevel} from "./botFace";

export type PersonaVoiceState = "off" | "connecting" | "listening" | "speaking" | "error";

export interface PersonaVoice {
  available: boolean;
  state: PersonaVoiceState;
  level: number;
  error?: string;
  start(): void;
  stop(): void;
}

export const VOICE_FEATURE_ID = "voice-navigator";

export const LEVEL_POLL_MS = 80;

const LEVEL_GAIN = 4;

export interface PersonaVoiceEnv {
  featureOn: boolean;
  mas: boolean;
  hasGetUserMedia: boolean;
  opaqueOrigin: boolean;
  probe: ProbeResult | null;
}

export interface PersonaVoiceAvailability {
  available: boolean;
  reason?: string;
}

export function decidePersonaVoiceAvailability(env: PersonaVoiceEnv): PersonaVoiceAvailability {
  if (!env.featureOn) return {available: false, reason: "feature_off"};
  if (env.mas) return {available: false, reason: "mas_webview"};
  if (!env.hasGetUserMedia) return {available: false, reason: "no_get_user_media"};
  if (env.opaqueOrigin) return {available: false, reason: "opaque_origin"};
  if (env.probe === null) return {available: false, reason: "probe_pending"};
  if (env.probe.kind !== "status") return {available: false, reason: "probe_unreachable"};
  if (!env.probe.status.available) return {available: false, reason: "bridge_unavailable"};
  return {available: true};
}

export interface PersonaVoiceModel {
  state: PersonaVoiceState;
  error?: string;
}

export type PersonaVoiceEvent =
  | {type: "start"}
  | {type: "opened"}
  | {type: "phase"; phase: S2sPhase}
  | {type: "failed"; code: string}
  | {type: "closed"}
  | {type: "stop"};

export const PERSONA_VOICE_OFF: PersonaVoiceModel = {state: "off"};

export function isPersonaVoiceActive(state: PersonaVoiceState): boolean {
  return state === "connecting" || state === "listening" || state === "speaking";
}

export function personaVoiceReduce(
  prev: PersonaVoiceModel,
  event: PersonaVoiceEvent,
): PersonaVoiceModel {
  switch (event.type) {
    case "start":
      return reduceStart(prev);
    case "opened":
      return prev.state === "connecting" ? {state: "listening"} : prev;
    case "phase":
      return reducePhase(prev, event.phase);
    case "failed":
      return {state: "error", error: personaVoiceErrorText(event.code)};
    case "closed":
      return reduceClosed(prev);
    case "stop":
      return reduceStop(prev);
  }
}

function reduceStart(prev: PersonaVoiceModel): PersonaVoiceModel {
  return prev.state === "off" || prev.state === "error" ? {state: "connecting"} : prev;
}

function reduceClosed(prev: PersonaVoiceModel): PersonaVoiceModel {
  return prev.state === "error" || prev.state === "off" ? prev : PERSONA_VOICE_OFF;
}

function reduceStop(prev: PersonaVoiceModel): PersonaVoiceModel {
  return prev.state === "off" && prev.error === undefined ? prev : PERSONA_VOICE_OFF;
}

function reducePhase(prev: PersonaVoiceModel, phase: S2sPhase): PersonaVoiceModel {
  if (prev.state !== "listening" && prev.state !== "speaking") return prev;
  if (phase === "closed") return PERSONA_VOICE_OFF;
  if (phase === "speaking") return prev.state === "speaking" ? prev : {state: "speaking"};
  if (phase === "listening" || phase === "thinking" || phase === "rotating") {
    return prev.state === "listening" ? prev : {state: "listening"};
  }
  return prev;
}

const ERROR_TEXT_DEFAULT = "Voice is not available.";

const ERROR_TEXT_BY_CODE: ReadonlyMap<string, string> = new Map([
  ["mic_permission_denied", "Microphone access was denied."],
  ["mic_unavailable", "No microphone is available."],
  ["audio_unavailable", "No microphone is available."],
  ["ws_open_failed", "The voice service is not reachable."],
  ["ws_closed", "The voice service is not reachable."],
  ["ready_timeout", "The voice service is not reachable."],
  ["transport_error", "The voice service is not reachable."],
  ["upstream_dial_failed", "The voice service is not reachable."],
  ["upstream_unavailable", "The voice service is not reachable."],
]);

export function personaVoiceErrorText(code: string): string {
  return ERROR_TEXT_BY_CODE.get(code) ?? ERROR_TEXT_DEFAULT;
}

export function cleanTranscript(text: string): string | null {
  const trimmed = text.trim();
  return trimmed === "" ? null : trimmed;
}

export function levelFromSamples(samples: ArrayLike<number>): number {
  const n = samples.length;
  if (n === 0) return 0;
  let sum = 0;
  for (let i = 0; i < n; i += 1) {
    const v = samples[i] ?? 0;
    sum += v * v;
  }
  return clampLevel(Math.sqrt(sum / n) * LEVEL_GAIN);
}

export function roundLevel(level: number): number {
  return Math.round(clampLevel(level) * 100) / 100;
}

export function hasGetUserMedia(): boolean {
  return (
    typeof navigator !== "undefined" &&
    typeof navigator.mediaDevices?.getUserMedia === "function"
  );
}

export interface LevelMeter {
  stop(): void;
}

export function startLevelMeter(onLevel: (level: number) => void): LevelMeter {
  let cancelled = false;
  let timer: ReturnType<typeof setInterval> | null = null;
  let stream: MediaStream | null = null;
  let ctx: AudioContext | null = null;

  const release = (): void => {
    if (timer !== null) clearInterval(timer);
    timer = null;
    for (const t of stream?.getTracks() ?? []) t.stop();
    stream = null;
    void ctx?.close().catch(() => {});
    ctx = null;
  };

  void (async () => {
    try {
      const media = await navigator.mediaDevices.getUserMedia({audio: true});
      if (cancelled) {
        for (const t of media.getTracks()) t.stop();
        return;
      }
      stream = media;
      const Ctor = window.AudioContext;
      const audio = new Ctor();
      ctx = audio;
      const analyser = audio.createAnalyser();
      analyser.fftSize = 1024;
      audio.createMediaStreamSource(media).connect(analyser);
      const buf = new Float32Array(analyser.fftSize);
      timer = setInterval(() => {
        analyser.getFloatTimeDomainData(buf);
        onLevel(roundLevel(levelFromSamples(buf)));
      }, LEVEL_POLL_MS);
    } catch {
      release();
    }
  })();

  return {
    stop() {
      cancelled = true;
      release();
    },
  };
}

export function closeQuietly(session: S2sSession | null): void {
  try {
    session?.close();
  } catch {
  }
}

function isInFrame(): boolean {
  try {
    return typeof window !== "undefined" && window.parent !== window;
  } catch {
    return true;
  }
}

interface PersonaVoiceOptions {
  enabled: boolean;
  onTranscript(text: string, final: boolean): void;
}

export interface BridgeVoiceView {
  available: boolean;
  state: PersonaVoiceState;
  level: number;
  error?: string;
}

export const BRIDGE_VOICE_OFF: BridgeVoiceView = {available: false, state: "off", level: 0};

export function bridgeVoiceReduce(
  prev: BridgeVoiceView,
  message: ToIframeMessage,
): BridgeVoiceView {
  switch (message.type) {
    case "ssg-persona-voice/1:caps":
      return reduceBridgeCaps(prev, message.available);
    case "ssg-persona-voice/1:state":
      return reduceBridgeState(prev, message.state, message.error);
    case "ssg-persona-voice/1:level":
      return reduceBridgeLevel(prev, message.level);
    case "ssg-persona-voice/1:transcript":
      return prev;
  }
}

function reduceBridgeCaps(prev: BridgeVoiceView, available: boolean): BridgeVoiceView {
  if (available) return prev.available ? prev : {...prev, available: true};
  const dirty = prev.available || prev.state !== "off" || prev.level !== 0;
  return dirty ? BRIDGE_VOICE_OFF : prev;
}

function reduceBridgeState(
  prev: BridgeVoiceView,
  state: PersonaVoiceState,
  error: string | undefined,
): BridgeVoiceView {
  if (!prev.available) return prev;
  const next: BridgeVoiceView = {
    available: true,
    state,
    level: isPersonaVoiceActive(state) ? prev.level : 0,
  };
  return state === "error" && error !== undefined ? {...next, error} : next;
}

function reduceBridgeLevel(prev: BridgeVoiceView, level: number): BridgeVoiceView {
  if (!prev.available || !isPersonaVoiceActive(prev.state)) return prev;
  return prev.level === level ? prev : {...prev, level};
}

function postToHost(message: unknown): void {
  try {
    window.parent.postMessage(message, "*");
  } catch {
  }
}

function deliverTranscript(
  consume: (text: string, final: boolean) => void,
  text: string,
  final: boolean,
): void {
  try {
    consume(text, final);
  } catch {
  }
}

function handleHostEvent(
  event: MessageEvent,
  consume: (text: string, final: boolean) => void,
  setView: (update: (prev: BridgeVoiceView) => BridgeVoiceView) => void,
): void {
  if (!isTrustedSource(event.source, window.parent)) return;
  const message = parseToIframe(event.data);
  if (message === null) return;
  if (message.type === "ssg-persona-voice/1:transcript") {
    deliverTranscript(consume, message.text, message.final);
    return;
  }
  setView(prev => bridgeVoiceReduce(prev, message));
}

function viewAfterStop(prev: BridgeVoiceView): BridgeVoiceView {
  return prev.state === "off" && prev.level === 0 ? prev : {...prev, state: "off", level: 0};
}

function voiceOfView(
  enabled: boolean,
  view: BridgeVoiceView,
  start: () => void,
  stop: () => void,
): PersonaVoice {
  return {
    available: enabled && view.available,
    state: view.state,
    level: view.level,
    ...(view.error !== undefined ? {error: view.error} : {}),
    start,
    stop,
  };
}

function useBridgePersonaVoice(opts: PersonaVoiceOptions): PersonaVoice {
  const {enabled} = opts;
  const [view, setView] = useState<BridgeVoiceView>(BRIDGE_VOICE_OFF);
  const onTranscriptRef = useRef(opts.onTranscript);
  onTranscriptRef.current = opts.onTranscript;
  const availableRef = useRef(false);
  availableRef.current = view.available;

  useEffect(() => {
    if (!enabled) return;
    const onMessage = (event: MessageEvent): void =>
      handleHostEvent(event, (text, final) => onTranscriptRef.current(text, final), setView);
    window.addEventListener("message", onMessage);
    postToHost(helloMessage());
    return () => {
      window.removeEventListener("message", onMessage);
      postToHost(stopMessage());
      setView(BRIDGE_VOICE_OFF);
    };
  }, [enabled]);

  const start = useCallback((): void => {
    if (availableRef.current) postToHost(startMessage());
  }, []);
  const stop = useCallback((): void => {
    postToHost(stopMessage());
    setView(viewAfterStop);
  }, []);

  return useMemo<PersonaVoice>(
    () => voiceOfView(enabled, view, start, stop),
    [enabled, view, start, stop],
  );
}

export const PERSONA_VOICE_NO_FRAME_TEXT = "Voice runs inside the terminal pane only.";

export const PERSONA_VOICE_NO_FRAME: PersonaVoice = {
  available: false,
  state: "off",
  level: 0,
  error: PERSONA_VOICE_NO_FRAME_TEXT,
  start() {},
  stop() {},
};

export function usePersonaVoice(opts: PersonaVoiceOptions): PersonaVoice {
  const [inFrame] = useState(isInFrame);
  const viaBridge = useBridgePersonaVoice({...opts, enabled: opts.enabled && inFrame});
  return inFrame ? viaBridge : PERSONA_VOICE_NO_FRAME;
}
