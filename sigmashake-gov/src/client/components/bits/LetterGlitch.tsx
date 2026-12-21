/**
 * source: https://reactbits.dev/r/LetterGlitch-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import { useMemo, useRef, useEffect, type MutableRefObject } from 'react';
import { canvasTextFill } from '../../lib/red-tone';
import { resolveCssColor } from './lib/resolve-color';
import { getBoundingRectSafe, getCanvas2DContext, hasRAF } from './lib/dom-guards';
import { after } from '../../lib/timers';

interface Letter {
  char: string;
  color: string;
  targetColor: string;
  colorProgress: number;
}

interface GlitchRefs {
  canvasRef: MutableRefObject<HTMLCanvasElement | null>;
  animationRef: MutableRefObject<number | null>;
  letters: MutableRefObject<Letter[]>;
  grid: MutableRefObject<{ columns: number; rows: number }>;
  context: MutableRefObject<CanvasRenderingContext2D | null>;
  lastGlitchTime: MutableRefObject<number>;
}

interface GlitchParams {
  colors: string[];
  characters: string;
  symbols: string[];
  glitchSpeed: number;
  smooth: boolean;
}

const FONT_SIZE = 16;
const CHAR_WIDTH = 10;
const CHAR_HEIGHT = 20;

function getRandomChar(p: GlitchParams): string {
  return (
    p.symbols[Math.floor(Math.random() * p.symbols.length)] ??
    p.characters[0] ??
    ' '
  );
}

function getRandomColor(p: GlitchParams): string {
  return p.colors[Math.floor(Math.random() * p.colors.length)] ?? p.colors[0] ?? '#61dca3';
}

const hexToRgb = (hex: string) => {
  const shorthandRegex = /^#?([a-f\d])([a-f\d])([a-f\d])$/i;
  hex = hex.replace(shorthandRegex, (_m, r, g, b) => {
    return r + r + g + g + b + b;
  });

  const result = /^#?([a-f\d]{2})([a-f\d]{2})([a-f\d]{2})$/i.exec(hex);
  return result
    ? {
        r: parseInt(result[1] ?? '0', 16),
        g: parseInt(result[2] ?? '0', 16),
        b: parseInt(result[3] ?? '0', 16)
      }
    : null;
};

const interpolateColor = (
  start: { r: number; g: number; b: number },
  end: { r: number; g: number; b: number },
  factor: number
) => {
  const result = {
    r: Math.round(start.r + (end.r - start.r) * factor),
    g: Math.round(start.g + (end.g - start.g) * factor),
    b: Math.round(start.b + (end.b - start.b) * factor)
  };
  return `rgb(${result.r}, ${result.g}, ${result.b})`;
};

const calculateGrid = (width: number, height: number) => {
  const columns = Math.ceil(width / CHAR_WIDTH);
  const rows = Math.ceil(height / CHAR_HEIGHT);
  return { columns, rows };
};

function initializeLetters(refs: GlitchRefs, p: GlitchParams, columns: number, rows: number) {
  refs.grid.current = { columns, rows };
  const totalLetters = columns * rows;
  refs.letters.current = Array.from({ length: totalLetters }, () => ({
    char: getRandomChar(p),
    color: getRandomColor(p),
    targetColor: getRandomColor(p),
    colorProgress: 1
  }));
}

function drawLetters(refs: GlitchRefs) {
  if (!refs.context.current || refs.letters.current.length === 0) return;
  const ctx = refs.context.current;
  const { width, height } = getBoundingRectSafe(refs.canvasRef.current);
  ctx.clearRect(0, 0, width, height);
  ctx.font = `${FONT_SIZE}px monospace`;
  ctx.textBaseline = 'top';

  refs.letters.current.forEach((letter, index) => {
    const x = (index % refs.grid.current.columns) * CHAR_WIDTH;
    const y = Math.floor(index / refs.grid.current.columns) * CHAR_HEIGHT;
    ctx.fillStyle = canvasTextFill(letter.color);
    ctx.fillText(letter.char, x, y);
  });
}

function resizeCanvas(refs: GlitchRefs, p: GlitchParams) {
  const canvas = refs.canvasRef.current;
  if (!canvas) return;
  const parent = canvas.parentElement;
  if (!parent) return;

  const dpr = window.devicePixelRatio || 1;
  const rect = getBoundingRectSafe(parent);

  canvas.width = rect.width * dpr;
  canvas.height = rect.height * dpr;

  canvas.style.width = `${rect.width}px`;
  canvas.style.height = `${rect.height}px`;

  if (refs.context.current) {
    refs.context.current.setTransform(dpr, 0, 0, dpr, 0, 0);
  }

  const { columns, rows } = calculateGrid(rect.width, rect.height);
  initializeLetters(refs, p, columns, rows);
  drawLetters(refs);
}

function retargetLetter(letter: Letter, p: GlitchParams) {
  letter.char = getRandomChar(p);
  letter.targetColor = getRandomColor(p);

  if (p.smooth) {
    letter.colorProgress = 0;
  } else {
    letter.color = letter.targetColor;
    letter.colorProgress = 1;
  }
}

function updateLetters(refs: GlitchRefs, p: GlitchParams) {
  const letters = refs.letters.current;
  if (!letters || letters.length === 0) return;

  const updateCount = Math.max(1, Math.floor(letters.length * 0.05));

  for (let i = 0; i < updateCount; i++) {
    const letter = letters[Math.floor(Math.random() * letters.length)];
    if (!letter) continue;
    retargetLetter(letter, p);
  }
}

function stepLetterColor(letter: Letter): boolean {
  if (letter.colorProgress >= 1) return false;
  letter.colorProgress += 0.05;
  if (letter.colorProgress > 1) letter.colorProgress = 1;

  const startRgb = hexToRgb(letter.color);
  const endRgb = hexToRgb(letter.targetColor);
  if (!startRgb || !endRgb) return false;
  letter.color = interpolateColor(startRgb, endRgb, letter.colorProgress);
  return true;
}

function handleSmoothTransitions(refs: GlitchRefs) {
  let needsRedraw = false;
  refs.letters.current.forEach((letter) => {
    if (stepLetterColor(letter)) needsRedraw = true;
  });

  if (needsRedraw) {
    drawLetters(refs);
  }
}

function animate(refs: GlitchRefs, p: GlitchParams) {
  const now = Date.now();
  if (now - refs.lastGlitchTime.current >= p.glitchSpeed) {
    updateLetters(refs, p);
    drawLetters(refs);
    refs.lastGlitchTime.current = now;
  }

  if (p.smooth) {
    handleSmoothTransitions(refs);
  }

  refs.animationRef.current = requestAnimationFrame(() => animate(refs, p));
}

function startGlitch(refs: GlitchRefs, p: GlitchParams): () => void {
  resizeCanvas(refs, p);
  animate(refs, p);

  let cancelResize: (() => void) | null = null;

  const handleResize = () => {
    cancelResize?.();
    cancelResize = after(100, () => {
      cancelAnimationFrame(refs.animationRef.current as number);
      resizeCanvas(refs, p);
      animate(refs, p);
    });
  };

  window.addEventListener('resize', handleResize);

  return () => {
    cancelAnimationFrame(refs.animationRef.current!);
    window.removeEventListener('resize', handleResize);
  };
}

const LetterGlitch = ({
  glitchColors,
  glitchSpeed = 50,
  centerVignette = false,
  outerVignette = true,
  smooth = true,
  characters = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$&*()-_+=/[]{};:<>.,0123456789'
}: {
  glitchColors?: string[];
  glitchSpeed?: number;
  centerVignette?: boolean;
  outerVignette?: boolean;
  smooth?: boolean;
  characters?: string;
}) => {
  const defaultGlitchColors = useMemo(
    () => [
      resolveCssColor('var(--ds-decision-allow)', '#34C759'),
      resolveCssColor('var(--ds-decision-force)', '#5AC8FA'),
      resolveCssColor('var(--ds-link)', '#007AFF')
    ],
    []
  );
  const colors = (glitchColors ?? defaultGlitchColors).map((c) => canvasTextFill(c));
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const animationRef = useRef<number | null>(null);
  const letters = useRef<Letter[]>([]);
  const grid = useRef({ columns: 0, rows: 0 });
  const context = useRef<CanvasRenderingContext2D | null>(null);
  const lastGlitchTime = useRef(Date.now());

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    if (!hasRAF()) return;

    context.current = getCanvas2DContext(canvas);
    return startGlitch(
      { canvasRef, animationRef, letters, grid, context, lastGlitchTime },
      { colors, characters, symbols: Array.from(characters), glitchSpeed, smooth }
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [glitchSpeed, smooth]);

  return (
    <div className="relative w-full h-full bg-[var(--ds-bg-canvas)] overflow-hidden">
      <canvas ref={canvasRef} className="block w-full h-full" />
      {outerVignette && (
        <div className="absolute top-0 left-0 w-full h-full pointer-events-none bg-[radial-gradient(circle,_transparent_60%,_var(--ds-bg-canvas)_100%)]"></div>
      )}
      {centerVignette && (
        <div className="absolute top-0 left-0 w-full h-full pointer-events-none bg-[radial-gradient(circle,_color-mix(in_srgb,var(--ds-bg-canvas)_80%,transparent)_0%,_transparent_60%)]"></div>
      )}
    </div>
  );
};

export default LetterGlitch;
