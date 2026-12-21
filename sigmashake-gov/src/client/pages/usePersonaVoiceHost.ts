import {useEffect, useRef, useState, type RefObject} from "react";
import {TERMINAL_PERSONA_FEATURE_ID, useBuiltinFeature} from "../hooks/useBuiltinFeatures";
import {isMASWebview} from "../lib/mas";
import {
  claimS2S,
  currentS2SOwner,
  probeS2S,
  S2sSession,
  type ProbeResult,
  type S2sCallbacks,
} from "../lib/voice-s2s";
import {
  cleanTranscript,
  closeQuietly,
  decidePersonaVoiceAvailability,
  hasGetUserMedia,
  PERSONA_VOICE_OFF,
  personaVoiceReduce,
  startLevelMeter,
  VOICE_FEATURE_ID,
  type LevelMeter,
  type PersonaVoiceEvent,
  type PersonaVoiceModel,
} from "../terminal/persona/personaVoice";
import {
  capsMessage,
  isTrustedSource,
  levelMessage,
  parseToHost,
  stateMessage,
  transcriptMessage,
  type ToHostMessage,
  type ToIframeMessage,
} from "../terminal/personaVoiceBridge";

export const LEVEL_MIN_INTERVAL_MS = 100;

export interface HostVoiceEnv {
  featureOn: boolean;
  mas: boolean;
  hasGetUserMedia: boolean;
  probe: ProbeResult | null;
}

export interface HostVoiceCaps {
  available: boolean;
  reason?: string;
}

export function decideHostCaps(env: HostVoiceEnv): HostVoiceCaps {
  return decidePersonaVoiceAvailability({
    featureOn: env.featureOn,
    mas: env.mas,
    hasGetUserMedia: env.hasGetUserMedia,
    opaqueOrigin: false,
    probe: env.probe,
  });
}

export interface HostStartContext extends HostVoiceEnv {
  userActive: boolean;
  busy: boolean;
  otherOwnerLive: boolean;
}

export type HostStartDecision = {ok: true} | {ok: false; reason: string};

export function decideHostStart(ctx: HostStartContext): HostStartDecision {
  const caps = decideHostCaps(ctx);
  if (!caps.available) return {ok: false, reason: caps.reason ?? "unavailable"};
  if (!ctx.userActive) return {ok: false, reason: "no_user_activation"};
  if (ctx.busy) return {ok: false, reason: "busy"};
  if (ctx.otherOwnerLive) return {ok: false, reason: "busy_other"};
  return {ok: true};
}

export function hostProbeWanted(
  personaOn: boolean,
  env: Pick<HostVoiceEnv, "featureOn" | "mas" | "hasGetUserMedia">,
): boolean {
  return (
    personaOn &&
    env.featureOn &&
    !env.mas &&
    env.hasGetUserMedia
  );
}

export function hostRefusalText(reason: string): string {
  switch (reason) {
    case "no_user_activation":
      return "Click the microphone again to start voice.";
    case "busy":
      return "Voice is already in use.";
    case "busy_other":
      return "Voice is in use by the voice navigator.";
    case "mas_webview":
      return "Voice is not available in this app.";
    default:
      return "Voice is not available.";
  }
}

export function levelDue(lastSentAtMs: number | null, nowMs: number): boolean {
  return lastSentAtMs === null || nowMs - lastSentAtMs >= LEVEL_MIN_INTERVAL_MS;
}

export function acceptHostMessage(
  origin: string,
  source: unknown,
  contentWindow: unknown,
  data: unknown,
): ToHostMessage | null {
  if (origin !== "null") return null;
  if (!isTrustedSource(source, contentWindow)) return null;
  return parseToHost(data);
}

function hasUserActivation(): boolean {
  return typeof navigator !== "undefined" && navigator.userActivation?.isActive === true;
}

export class HostVoiceSession {
  private model: PersonaVoiceModel = PERSONA_VOICE_OFF;
  private session: S2sSession | null = null;
  private meter: LevelMeter | null = null;
  private lastLevelAt: number | null = null;
  private gen = 0;
  private freeSlot: (() => void) | null = null;
  private readonly post: (message: ToIframeMessage) => void;
  private readonly getEnv: () => HostVoiceEnv;

  constructor(post: (message: ToIframeMessage) => void, getEnv: () => HostVoiceEnv) {
    this.post = post;
    this.getEnv = getEnv;
  }

  sendCaps(available: boolean, reason?: string): void {
    this.post(capsMessage(available, reason));
  }

  release(): void {
    this.gen += 1;
    const session = this.session;
    this.session = null;
    this.meter?.stop();
    this.meter = null;
    this.lastLevelAt = null;
    closeQuietly(session);
    const freeSlot = this.freeSlot;
    this.freeSlot = null;
    freeSlot?.();
  }

  closeAll(): void {
    this.release();
    this.commit({type: "stop"});
  }

  start(): void {
    const refusal = this.takeSlot();
    if (refusal === "busy") {
      this.post(stateMessage(this.model.state, this.model.error));
    } else if (refusal !== null) {
      this.refuse(refusal);
    } else {
      this.open();
    }
  }

  private takeSlot(): string | null {
    const decision = decideHostStart({
      ...this.getEnv(),
      userActive: hasUserActivation(),
      busy: this.session !== null,
      otherOwnerLive: currentS2SOwner() === "navigator",
    });
    if (!decision.ok) return decision.reason;
    const slot = claimS2S("persona");
    if (slot === null) return "busy_other";
    this.freeSlot = slot;
    return null;
  }

  private refuse(reason: string): void {
    const error = hostRefusalText(reason);
    this.model = {state: "error", error};
    this.post(stateMessage("error", error));
  }

  private commit(event: PersonaVoiceEvent): void {
    const prev = this.model;
    const next = personaVoiceReduce(prev, event);
    if (next === prev) return;
    this.model = next;
    this.post(stateMessage(next.state, next.error));
  }

  private open(): void {
    const gen = this.gen + 1;
    this.gen = gen;
    const live = (): boolean => this.gen === gen;
    this.commit({type: "start"});
    const session = new S2sSession(this.callbacks(live));
    this.session = session;
    session.open().then(
      () => this.onOpened(session, live),
      (e: unknown) => this.fail(live, e instanceof Error ? e.message : String(e)),
    );
  }

  private callbacks(live: () => boolean): S2sCallbacks {
    return {
      onUserTranscript: text => {
        const clean = cleanTranscript(text);
        if (clean !== null && live()) this.post(transcriptMessage(clean, true));
      },
      onPhase: phase => {
        if (live()) this.commit({type: "phase", phase});
      },
      onError: (message, fatal) => {
        if (fatal) this.fail(live, message);
      },
      onClose: () => {
        if (!live()) return;
        this.release();
        this.commit({type: "closed"});
      },
    };
  }

  private fail(live: () => boolean, code: string): void {
    if (!live()) return;
    this.release();
    this.commit({type: "failed", code});
  }

  private onOpened(session: S2sSession, live: () => boolean): void {
    if (!live()) {
      closeQuietly(session);
      return;
    }
    this.commit({type: "opened"});
    this.meter = startLevelMeter(level => this.onLevel(level, live));
  }

  private onLevel(level: number, live: () => boolean): void {
    if (!live()) return;
    const now = Date.now();
    if (!levelDue(this.lastLevelAt, now)) return;
    this.lastLevelAt = now;
    this.post(levelMessage(level));
  }
}

function routeHostMessage(
  host: HostVoiceSession,
  message: ToHostMessage,
  caps: HostVoiceCaps,
): void {
  if (message.type === "ssg-persona-voice/1:hello") {
    host.closeAll();
    host.sendCaps(caps.available, caps.reason);
  } else if (message.type === "ssg-persona-voice/1:start") {
    host.start();
  } else {
    host.closeAll();
  }
}

function useHostEnv(personaOn: boolean): {env: HostVoiceEnv; caps: HostVoiceCaps} {
  const featureOn = useBuiltinFeature(VOICE_FEATURE_ID);
  const [fixed] = useState(() => ({mas: isMASWebview(), hasGetUserMedia: hasGetUserMedia()}));
  const [probe, setProbe] = useState<ProbeResult | null>(null);

  const probeWanted = hostProbeWanted(personaOn, {
    featureOn,
    mas: fixed.mas,
    hasGetUserMedia: fixed.hasGetUserMedia,
  });
  useEffect(() => {
    if (!probeWanted) {
      setProbe(null);
      return;
    }
    let alive = true;
    void probeS2S().then(result => {
      if (alive) setProbe(result);
    });
    return () => {
      alive = false;
    };
  }, [probeWanted]);

  const env: HostVoiceEnv = {
    featureOn,
    mas: fixed.mas,
    hasGetUserMedia: fixed.hasGetUserMedia,
    probe,
  };
  return {env, caps: decideHostCaps(env)};
}

export function usePersonaVoiceHost(iframeRef: RefObject<HTMLIFrameElement | null>): void {
  const personaOn = useBuiltinFeature(TERMINAL_PERSONA_FEATURE_ID);
  const {env, caps} = useHostEnv(personaOn);
  const envRef = useRef(env);
  envRef.current = env;
  const capsRef = useRef(caps);
  capsRef.current = caps;
  const [host] = useState(
    () =>
      new HostVoiceSession(
        message => iframeRef.current?.contentWindow?.postMessage(message, "*"),
        () => envRef.current,
      ),
  );

  useEffect(() => {
    if (!personaOn) return;
    const onMessage = (event: MessageEvent): void => {
      const message = acceptHostMessage(
        event.origin,
        event.source,
        iframeRef.current?.contentWindow,
        event.data,
      );
      if (message !== null) routeHostMessage(host, message, capsRef.current);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [iframeRef, host, personaOn]);

  useEffect(() => {
    if (!personaOn) return;
    if (!caps.available) host.closeAll();
    host.sendCaps(caps.available, caps.reason);
  }, [caps.available, caps.reason, host, personaOn]);

  useEffect(() => {
    if (!personaOn) return;
    const onPageHide = (): void => host.closeAll();
    window.addEventListener("pagehide", onPageHide);
    return () => {
      window.removeEventListener("pagehide", onPageHide);
      host.closeAll();
    };
  }, [host, personaOn]);
}
