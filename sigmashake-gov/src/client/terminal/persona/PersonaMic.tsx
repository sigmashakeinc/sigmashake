import {useEffect, useRef, type CSSProperties} from "react";
import {isPersonaVoiceActive, type PersonaVoice} from "./personaVoice";

export interface PersonaMicProps {
  voice: PersonaVoice;
  className?: string;
  onError?: (text: string) => void;
}

const RING_MIN_PX = 2;
const RING_GROW_PX = 6;

function buttonStyle(voice: PersonaVoice): CSSProperties {
  const active = isPersonaVoiceActive(voice.state);
  const tone =
    voice.state === "error"
      ? "var(--color-warning)"
      : voice.state === "speaking"
        ? "var(--color-fg-1)"
        : "var(--color-success)";
  const ring = active ? RING_MIN_PX + voice.level * RING_GROW_PX : 0;
  return {
    display: "inline-flex",
    alignItems: "center",
    justifyContent: "center",
    width: 28,
    height: 28,
    padding: 0,
    cursor: "pointer",
    borderRadius: "50%",
    border: `1px solid ${active || voice.state === "error" ? tone : "var(--color-line-1)"}`,
    background: active ? "var(--color-surface-0)" : "transparent",
    color: active ? tone : "var(--color-fg-3)",
    boxShadow: active
      ? `0 0 0 ${ring}px color-mix(in srgb, ${tone} 35%, transparent)`
      : "none",
    transition: "box-shadow 80ms linear",
  };
}

function tooltip(voice: PersonaVoice, active: boolean): string {
  if (voice.state === "error" && voice.error) return voice.error;
  if (voice.state === "connecting") return "Connecting voice";
  return active ? "Stop voice" : "Start voice";
}

export function voiceErrorToPost(
  state: PersonaVoice["state"],
  error: string | undefined,
  last: string,
): {text: string; last: string} {
  if (state === "error" && error !== undefined && error !== "") {
    return error === last ? {text: "", last} : {text: error, last: error};
  }
  const running = state === "listening" || state === "speaking" || state === "off";
  return {text: "", last: running ? "" : last};
}

export default function PersonaMic({voice, className, onError}: PersonaMicProps) {
  const lastError = useRef("");
  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;
  useEffect(() => {
    const r = voiceErrorToPost(voice.state, voice.error, lastError.current);
    lastError.current = r.last;
    if (r.text !== "") onErrorRef.current?.(r.text);
  }, [voice.state, voice.error]);
  if (!voice.available) return null;
  const active = isPersonaVoiceActive(voice.state);
  return (
    <button
      type="button"
      className={className}
      style={buttonStyle(voice)}
      aria-pressed={active}
      aria-label={active ? "Stop voice" : "Start voice"}
      title={tooltip(voice, active)}
      onClick={() => (active ? voice.stop() : voice.start())}
    >
      <svg
        width="14"
        height="14"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <rect x="9" y="3" width="6" height="11" rx="3" />
        <path d="M5 11a7 7 0 0 0 14 0" />
        <path d="M12 18v3" />
      </svg>
    </button>
  );
}
