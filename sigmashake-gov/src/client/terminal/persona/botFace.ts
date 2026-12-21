export type PersonaMood = "idle" | "listening" | "thinking" | "speaking" | "alert";

export const PERSONA_MOODS: readonly PersonaMood[] = [
  "idle",
  "listening",
  "thinking",
  "speaking",
  "alert",
];

export const BLINK_PERIOD_MS = 4000;
export const BLINK_HOLD_MS = 150;
export const CURSOR_PERIOD_MS = 530;
export const ALERT_PULSE_MS = 1000;

const BAR_CHARS = "▁▂▃▄▅▆▇█";
const SPINNER = "|/-\\";
const LISTEN_BARS = 5;
const SPEAK_BARS = 7;
const LISTEN_DEFAULT_LEVEL = 0.3;

export type FaceTone = "ink" | "amber";

export interface FaceFrame {
  eyes: string;
  mouth: string;
  tone: FaceTone;
  glow: number;
}

export function clampLevel(level: number): number {
  if (!Number.isFinite(level)) return 0;
  return Math.min(1, Math.max(0, level));
}

function bars(level: number, tMs: number, count: number): string {
  const top = BAR_CHARS.length - 1;
  let out = "";
  for (let i = 0; i < count; i += 1) {
    const height = clampLevel(level * (0.55 + 0.45 * Math.sin(tMs / 90 + i * 1.7)));
    out += BAR_CHARS[Math.round(height * top)] ?? "▁";
  }
  return out;
}

export function isBlinking(tMs: number): boolean {
  const phase = ((tMs % BLINK_PERIOD_MS) + BLINK_PERIOD_MS) % BLINK_PERIOD_MS;
  return phase >= BLINK_PERIOD_MS - BLINK_HOLD_MS;
}

export function alertGlow(tMs: number): number {
  return 0.5 + 0.5 * Math.sin((2 * Math.PI * tMs) / ALERT_PULSE_MS);
}

function idleFace(tMs: number): FaceFrame {
  const cursorOn = Math.floor(Math.abs(tMs) / CURSOR_PERIOD_MS) % 2 === 0;
  return {
    eyes: isBlinking(tMs) ? "▬ ▬" : "▮ ▮",
    mouth: cursorOn ? "_" : " ",
    tone: "ink",
    glow: 0,
  };
}

function thinkingFace(tMs: number): FaceFrame {
  return {
    eyes: "· · ·",
    mouth: SPINNER[Math.floor(Math.abs(tMs) / 100) % SPINNER.length] ?? "|",
    tone: "ink",
    glow: 0,
  };
}

export function faceFrame(mood: PersonaMood, tMs: number, level = 0): FaceFrame {
  const lv = clampLevel(level);
  switch (mood) {
    case "idle":
      return idleFace(tMs);
    case "listening":
      return {
        eyes: "◉ ◉",
        mouth: bars(lv > 0 ? lv : LISTEN_DEFAULT_LEVEL, tMs, LISTEN_BARS),
        tone: "ink",
        glow: 0,
      };
    case "thinking":
      return thinkingFace(tMs);
    case "speaking":
      return {eyes: "▮ ▮", mouth: bars(lv, tMs, SPEAK_BARS), tone: "ink", glow: 0};
    case "alert":
      return {eyes: "! !", mouth: "▬▬▬", tone: "amber", glow: alertGlow(tMs)};
  }
}

export function faceText(frame: FaceFrame): string {
  return `${frame.eyes}\n${frame.mouth}`;
}

export interface FacePalette {
  screen: string;
  ink: string;
  amber: string;
}

export const DEFAULT_FACE_PALETTE: FacePalette = {
  screen: "#06120d",
  ink: "#7dffb2",
  amber: "#ffb020",
};

export const FACE_ROLE_VARS = {
  screen: "--ss-bg-floating",
  ink: "--ss-text-header",
  amber: "--ss-text-header",
} as const;

export function resolveFacePalette(read: (name: string) => string): FacePalette {
  const role = (name: string, fallback: string): string => {
    const value = read(name).trim();
    return value === "" ? fallback : value;
  };
  return {
    screen: role(FACE_ROLE_VARS.screen, DEFAULT_FACE_PALETTE.screen),
    ink: role(FACE_ROLE_VARS.ink, DEFAULT_FACE_PALETTE.ink),
    amber: role(FACE_ROLE_VARS.amber, DEFAULT_FACE_PALETTE.amber),
  };
}

export function samePalette(a: FacePalette, b: FacePalette): boolean {
  return a.screen === b.screen && a.ink === b.ink && a.amber === b.amber;
}

export function faceTextAlpha(frame: FaceFrame): number {
  return frame.tone === "amber" ? 0.85 + 0.15 * frame.glow : 1;
}

export const FACE_FONT = 'ui-monospace, "SF Mono", Menlo, Consolas, monospace';

export type FaceContext = Pick<
  CanvasRenderingContext2D,
  | "fillStyle"
  | "font"
  | "textAlign"
  | "textBaseline"
  | "globalAlpha"
  | "fillRect"
  | "fillText"
>;

export function drawFace(
  ctx: FaceContext,
  frame: FaceFrame,
  width: number,
  height: number,
  palette: FacePalette = DEFAULT_FACE_PALETTE,
): void {
  ctx.globalAlpha = 1;
  ctx.fillStyle = palette.screen;
  ctx.fillRect(0, 0, width, height);
  if (frame.glow > 0) {
    ctx.globalAlpha = 0.18 * frame.glow;
    ctx.fillStyle = palette.amber;
    ctx.fillRect(0, 0, width, height);
  }
  ctx.globalAlpha = faceTextAlpha(frame);
  ctx.fillStyle = frame.tone === "amber" ? palette.amber : palette.ink;
  ctx.font = `bold ${Math.round(height * 0.3)}px ${FACE_FONT}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText(frame.eyes, width / 2, height * 0.35);
  ctx.fillText(frame.mouth, width / 2, height * 0.72);
  ctx.globalAlpha = 1;
}
