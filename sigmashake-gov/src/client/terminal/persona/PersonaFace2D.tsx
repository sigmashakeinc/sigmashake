import {useEffect, useState, type CSSProperties} from "react";
import {FACE_FONT, faceFrame, faceText, faceTextAlpha, type PersonaMood} from "./botFace";

const FACE_TICK_MS = 250;

export function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState<boolean>(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-reduced-motion: reduce)").matches
      : false,
  );
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const query = window.matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = (): void => setReduced(query.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);
  return reduced;
}

export interface PersonaFace2DProps {
  mood: PersonaMood;
  level?: number;
  className?: string;
}

const SCREEN_STYLE: CSSProperties = {
  display: "flex",
  alignItems: "center",
  justifyContent: "center",
  width: "100%",
  height: "100%",
  minHeight: 96,
  boxSizing: "border-box",
  borderRadius: 18,
  border: "2px solid var(--ss-border-default)",
  background: "var(--ss-bg-floating)",
  overflow: "hidden",
};

const TEXT_STYLE: CSSProperties = {
  margin: 0,
  textAlign: "center",
  fontFamily: FACE_FONT,
  fontWeight: 700,
  fontSize: "clamp(18px, 4vw, 34px)",
  lineHeight: 1.5,
};

const INK_TEXT_STYLE: CSSProperties = {...TEXT_STYLE, color: "var(--ss-text-header)"};
const ALERT_SCREEN_STYLE: CSSProperties = {...SCREEN_STYLE, borderColor: "var(--ss-attention)"};

function FaceClock({mood, level, className}: {mood: PersonaMood; level: number; className: string | undefined}) {
  const reduced = usePrefersReducedMotion();
  const [tMs, setTMs] = useState(0);
  useEffect(() => {
    if (reduced) {
      setTMs(0);
      return;
    }
    const start = performance.now();
    const id = window.setInterval(() => {
      if (!document.hidden) setTMs(performance.now() - start);
    }, FACE_TICK_MS);
    return () => window.clearInterval(id);
  }, [reduced]);

  const frame = faceFrame(mood, tMs, level);
  return (
    <div className={className} aria-hidden="true" style={frame.tone === "amber" ? ALERT_SCREEN_STYLE : SCREEN_STYLE}>
      <div style={{opacity: faceTextAlpha(frame)}}>
        <pre aria-hidden="true" style={INK_TEXT_STYLE}>
          {faceText(frame)}
        </pre>
      </div>
    </div>
  );
}

export default function PersonaFace2D({mood, level = 0, className}: PersonaFace2DProps) {
  return <FaceClock key={mood} mood={mood} level={level} className={className} />;
}
