/**
 * source: https://reactbits.dev/r/FuzzyText-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useEffect, useRef } from 'react';
import { canvasTextFill } from '../../lib/red-tone';
import { resolveCssColor } from './lib/resolve-color';
import { getCanvas2DContext, hasRAF } from './lib/dom-guards';
import { withDefaults } from './lib/with-defaults';
import { after } from '../../lib/timers';

interface FuzzyTextProps {
  children: React.ReactNode;
  fontSize?: number | string;
  fontWeight?: string | number;
  fontFamily?: string;
  color?: string;
  enableHover?: boolean;
  baseIntensity?: number;
  hoverIntensity?: number;
  fuzzRange?: number;
  fps?: number;
  direction?: 'horizontal' | 'vertical' | 'both';
  transitionDuration?: number;
  clickEffect?: boolean;
  glitchMode?: boolean;
  glitchInterval?: number;
  glitchDuration?: number;
  gradient?: string[] | null;
  letterSpacing?: number;
  className?: string;
}

type FuzzyCanvas = HTMLCanvasElement & { cleanupFuzzyText?: () => void };

interface FuzzyOpts {
  children: React.ReactNode;
  fontSize: number | string;
  fontWeight: string | number;
  fontFamily: string;
  resolvedColor: string;
  enableHover: boolean;
  baseIntensity: number;
  hoverIntensity: number;
  fuzzRange: number;
  fps: number;
  direction: 'horizontal' | 'vertical' | 'both';
  transitionDuration: number;
  clickEffect: boolean;
  glitchMode: boolean;
  glitchInterval: number;
  glitchDuration: number;
  gradient: string[] | null;
  letterSpacing: number;
}

interface Session {
  cancelled: boolean;
  frameId: number;
  cancelGlitch: (() => void) | null;
  cancelGlitchEnd: (() => void) | null;
  cancelClick: (() => void) | null;
}

interface Flags {
  isHovering: boolean;
  isClicking: boolean;
  isGlitching: boolean;
  currentIntensity: number;
  targetIntensity: number;
  lastFrameTime: number;
}

interface TextArea {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

function cancelSession(session: Session): void {
  window.cancelAnimationFrame(session.frameId);
  session.cancelGlitch?.();
  session.cancelGlitchEnd?.();
  session.cancelClick?.();
}

function resolveFontFamily(canvas: HTMLCanvasElement, fontFamily: string): string {
  if (fontFamily !== 'inherit') return fontFamily;
  const computed =
    typeof window !== 'undefined' && typeof window.getComputedStyle === 'function'
      ? window.getComputedStyle(canvas).fontFamily
      : '';
  return computed || 'sans-serif';
}

function numericFontSizeOf(fontSize: number | string): number {
  if (typeof fontSize === 'number') return fontSize;
  const temp = document.createElement('span');
  temp.style.fontSize = fontSize;
  document.body.appendChild(temp);
  const computedSize = window.getComputedStyle(temp).fontSize;
  const numeric = parseFloat(computedSize);
  document.body.removeChild(temp);
  return numeric;
}

function spacedWidth(offCtx: CanvasRenderingContext2D, text: string, letterSpacing: number): number {
  let totalWidth = 0;
  for (const char of text) {
    totalWidth += offCtx.measureText(char).width + letterSpacing;
  }
  return totalWidth - letterSpacing;
}

interface TextBox {
  actualLeft: number;
  actualAscent: number;
  textBoundingWidth: number;
  tightHeight: number;
}

function measureTextBox(
  offCtx: CanvasRenderingContext2D,
  text: string,
  letterSpacing: number,
  numericFontSize: number
): TextBox {
  const totalWidth =
    letterSpacing !== 0 ? spacedWidth(offCtx, text, letterSpacing) : offCtx.measureText(text).width;

  const metrics = offCtx.measureText(text);
  const actualLeft = metrics.actualBoundingBoxLeft ?? 0;
  const actualRight =
    letterSpacing !== 0 ? totalWidth : (metrics.actualBoundingBoxRight ?? metrics.width);
  const actualAscent = metrics.actualBoundingBoxAscent ?? numericFontSize;
  const actualDescent = metrics.actualBoundingBoxDescent ?? numericFontSize * 0.2;

  return {
    actualLeft,
    actualAscent,
    textBoundingWidth: Math.ceil(letterSpacing !== 0 ? totalWidth : actualLeft + actualRight),
    tightHeight: Math.ceil(actualAscent + actualDescent)
  };
}

function setFillStyle(
  offCtx: CanvasRenderingContext2D,
  o: FuzzyOpts,
  offscreenWidth: number
): void {
  const { gradient, resolvedColor } = o;
  if (gradient && Array.isArray(gradient) && gradient.length >= 2) {
    const grad = offCtx.createLinearGradient(0, 0, offscreenWidth, 0);
    gradient.forEach((c, i) => grad.addColorStop(i / (gradient.length - 1), canvasTextFill(c)));
    offCtx.fillStyle = grad;
  } else {
    offCtx.fillStyle = resolvedColor;
  }
}

function fillGlyphs(
  offCtx: CanvasRenderingContext2D,
  text: string,
  box: TextBox,
  xOffset: number,
  letterSpacing: number
): void {
  if (letterSpacing === 0) {
    offCtx.fillText(text, xOffset - box.actualLeft, box.actualAscent);
    return;
  }
  let xPos = xOffset;
  for (const char of text) {
    offCtx.fillText(char, xPos, box.actualAscent);
    xPos += offCtx.measureText(char).width + letterSpacing;
  }
}

interface TextLayout {
  offscreen: HTMLCanvasElement;
  offscreenWidth: number;
  tightHeight: number;
  xOffset: number;
  textBoundingWidth: number;
}

function buildOffscreen(
  o: FuzzyOpts,
  fontString: string,
  numericFontSize: number
): TextLayout | null {
  const text = React.Children.toArray(o.children).join('');

  const offscreen = document.createElement('canvas');
  const offCtx = offscreen.getContext('2d');
  if (!offCtx) return null;

  offCtx.font = fontString;
  offCtx.textBaseline = 'alphabetic';

  const box = measureTextBox(offCtx, text, o.letterSpacing, numericFontSize);

  const extraWidthBuffer = 10;
  const offscreenWidth = box.textBoundingWidth + extraWidthBuffer;

  offscreen.width = offscreenWidth;
  offscreen.height = box.tightHeight;

  const xOffset = extraWidthBuffer / 2;
  offCtx.font = fontString;
  offCtx.textBaseline = 'alphabetic';

  setFillStyle(offCtx, o, offscreenWidth);
  fillGlyphs(offCtx, text, box, xOffset, o.letterSpacing);

  return {
    offscreen,
    offscreenWidth,
    tightHeight: box.tightHeight,
    xOffset,
    textBoundingWidth: box.textBoundingWidth
  };
}

function targetIntensityFor(flags: Flags, o: FuzzyOpts): number {
  if (flags.isClicking || flags.isGlitching) return 1;
  return flags.isHovering ? o.hoverIntensity : o.baseIntensity;
}

function nextIntensity(flags: Flags, o: FuzzyOpts, frameDuration: number): number {
  const { currentIntensity, targetIntensity } = flags;
  if (o.transitionDuration <= 0) return targetIntensity;
  const step = 1 / (o.transitionDuration / frameDuration);
  if (currentIntensity < targetIntensity) {
    return Math.min(currentIntensity + step, targetIntensity);
  }
  if (currentIntensity > targetIntensity) {
    return Math.max(currentIntensity - step, targetIntensity);
  }
  return currentIntensity;
}

function paintFuzzRows(
  ctx: CanvasRenderingContext2D,
  layout: TextLayout,
  o: FuzzyOpts,
  intensity: number
): void {
  const { direction, fuzzRange } = o;
  const { offscreen, offscreenWidth, tightHeight } = layout;
  for (let j = 0; j < tightHeight; j++) {
    let dx = 0,
      dy = 0;
    if (direction === 'horizontal' || direction === 'both') {
      dx = Math.floor(intensity * (Math.random() - 0.5) * fuzzRange);
    }
    if (direction === 'vertical' || direction === 'both') {
      dy = Math.floor(intensity * (Math.random() - 0.5) * fuzzRange * 0.5);
    }
    ctx.drawImage(offscreen, 0, j, offscreenWidth, 1, dx, j + dy, offscreenWidth, 1);
  }
}

function startGlitchLoop(o: FuzzyOpts, flags: Flags, session: Session): void {
  if (!o.glitchMode || session.cancelled) return;
  session.cancelGlitch = after(o.glitchInterval, () => {
    if (session.cancelled) return;
    flags.isGlitching = true;
    session.cancelGlitchEnd = after(o.glitchDuration, () => {
      flags.isGlitching = false;
      startGlitchLoop(o, flags, session);
    });
  });
}

function attachInteraction(
  canvas: HTMLCanvasElement,
  o: FuzzyOpts,
  area: TextArea,
  flags: Flags,
  session: Session
): () => void {
  const { enableHover, clickEffect } = o;
  const isInsideTextArea = (x: number, y: number) =>
    x >= area.left && x <= area.right && y >= area.top && y <= area.bottom;

  const handleMouseMove = (e: MouseEvent) => {
    if (!enableHover) return;
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    flags.isHovering = isInsideTextArea(x, y);
  };

  const handleMouseLeave = () => {
    flags.isHovering = false;
  };

  const handleClick = () => {
    if (!clickEffect) return;
    flags.isClicking = true;
    session.cancelClick?.();
    session.cancelClick = after(150, () => {
      flags.isClicking = false;
    });
  };

  const handleTouchMove = (e: TouchEvent) => {
    if (!enableHover) return;
    e.preventDefault();
    const rect = canvas.getBoundingClientRect();
    const touch = e.touches[0];
    if (!touch) return;
    const x = touch.clientX - rect.left;
    const y = touch.clientY - rect.top;
    flags.isHovering = isInsideTextArea(x, y);
  };

  const handleTouchEnd = () => {
    flags.isHovering = false;
  };

  if (enableHover) {
    canvas.addEventListener('mousemove', handleMouseMove);
    canvas.addEventListener('mouseleave', handleMouseLeave);
    canvas.addEventListener('touchmove', handleTouchMove, { passive: false });
    canvas.addEventListener('touchend', handleTouchEnd);
  }

  if (clickEffect) {
    canvas.addEventListener('click', handleClick);
  }

  return () => {
    cancelSession(session);
    if (enableHover) {
      canvas.removeEventListener('mousemove', handleMouseMove);
      canvas.removeEventListener('mouseleave', handleMouseLeave);
      canvas.removeEventListener('touchmove', handleTouchMove);
      canvas.removeEventListener('touchend', handleTouchEnd);
    }
    if (clickEffect) {
      canvas.removeEventListener('click', handleClick);
    }
  };
}

function startFuzzLoop(
  ctx: CanvasRenderingContext2D,
  layout: TextLayout,
  o: FuzzyOpts,
  flags: Flags,
  session: Session
): void {
  const frameDuration = 1000 / o.fps;
  const { fuzzRange } = o;

  const run = (timestamp: number) => {
    if (session.cancelled) return;
    if (timestamp - flags.lastFrameTime < frameDuration) {
      session.frameId = window.requestAnimationFrame(run);
      return;
    }
    flags.lastFrameTime = timestamp;

    ctx.clearRect(
      -fuzzRange - 20,
      -fuzzRange - 10,
      layout.offscreenWidth + 2 * (fuzzRange + 20),
      layout.tightHeight + 2 * (fuzzRange + 10)
    );

    flags.targetIntensity = targetIntensityFor(flags, o);
    flags.currentIntensity = nextIntensity(flags, o, frameDuration);
    paintFuzzRows(ctx, layout, o, flags.currentIntensity);
    session.frameId = window.requestAnimationFrame(run);
  };

  session.frameId = window.requestAnimationFrame(run);
}

async function loadFont(fontString: string): Promise<void> {
  try {
    await document.fonts.load(fontString);
  } catch {
    await document.fonts.ready;
  }
}

async function initFuzzy(
  canvas: FuzzyCanvas,
  o: FuzzyOpts,
  session: Session
): Promise<void> {
  const ctx = getCanvas2DContext(canvas);
  if (!ctx) return;

  const computedFontFamily = resolveFontFamily(canvas, o.fontFamily);
  const fontSizeStr = typeof o.fontSize === 'number' ? `${o.fontSize}px` : o.fontSize;
  const fontString = `${o.fontWeight} ${fontSizeStr} ${computedFontFamily}`;

  await loadFont(fontString);
  if (session.cancelled) return;

  const layout = buildOffscreen(o, fontString, numericFontSizeOf(o.fontSize));
  if (!layout) return;

  const horizontalMargin = o.fuzzRange + 20;
  const verticalMargin =
    o.direction === 'vertical' || o.direction === 'both' ? o.fuzzRange + 10 : 0;
  canvas.width = layout.offscreenWidth + horizontalMargin * 2;
  canvas.height = layout.tightHeight + verticalMargin * 2;
  ctx.translate(horizontalMargin, verticalMargin);

  const interactiveLeft = horizontalMargin + layout.xOffset;
  const area: TextArea = {
    left: interactiveLeft,
    top: verticalMargin,
    right: interactiveLeft + layout.textBoundingWidth,
    bottom: verticalMargin + layout.tightHeight
  };

  const flags: Flags = {
    isHovering: false,
    isClicking: false,
    isGlitching: false,
    currentIntensity: o.baseIntensity,
    targetIntensity: o.baseIntensity,
    lastFrameTime: 0
  };

  if (o.glitchMode) startGlitchLoop(o, flags, session);
  startFuzzLoop(ctx, layout, o, flags, session);

  canvas.cleanupFuzzyText = attachInteraction(canvas, o, area, flags, session);
}

const FUZZY_DEFAULTS = {
  fontSize: 'clamp(2rem, 8vw, 8rem)',
  fontWeight: 900,
  fontFamily: 'inherit',
  color: 'var(--ds-text-primary)',
  enableHover: true,
  baseIntensity: 0.18,
  hoverIntensity: 0.5,
  fuzzRange: 30,
  fps: 60,
  direction: 'horizontal',
  transitionDuration: 0,
  clickEffect: false,
  glitchMode: false,
  glitchInterval: 2000,
  glitchDuration: 200,
  gradient: null,
  letterSpacing: 0,
  className: ''
} satisfies Partial<FuzzyTextProps>;

type FuzzyBodyProps = FuzzyTextProps &
  Required<Pick<FuzzyTextProps, keyof typeof FUZZY_DEFAULTS>>;

const FuzzyTextBody: React.FC<FuzzyBodyProps> = ({
  children,
  fontSize,
  fontWeight,
  fontFamily,
  color,
  enableHover,
  baseIntensity,
  hoverIntensity,
  fuzzRange,
  fps,
  direction,
  transitionDuration,
  clickEffect,
  glitchMode,
  glitchInterval,
  glitchDuration,
  gradient,
  letterSpacing,
  className
}) => {
  const canvasRef = useRef<FuzzyCanvas>(null);

  useEffect(() => {
    const resolvedColor = canvasTextFill(resolveCssColor(color, '#ffffff'));
    const canvas = canvasRef.current;
    if (!canvas) return;
    if (typeof canvas.getContext !== 'function' || !hasRAF()) return;

    const session: Session = {
      cancelled: false,
      frameId: 0,
      cancelGlitch: null,
      cancelGlitchEnd: null,
      cancelClick: null
    };

    void initFuzzy(
      canvas,
      {
        children,
        fontSize,
        fontWeight,
        fontFamily,
        resolvedColor,
        enableHover,
        baseIntensity,
        hoverIntensity,
        fuzzRange,
        fps,
        direction,
        transitionDuration,
        clickEffect,
        glitchMode,
        glitchInterval,
        glitchDuration,
        gradient,
        letterSpacing
      },
      session
    );

    return () => {
      session.cancelled = true;
      cancelSession(session);
      if (canvas && canvas.cleanupFuzzyText) {
        canvas.cleanupFuzzyText();
      }
    };
  }, [
    children,
    fontSize,
    fontWeight,
    fontFamily,
    color,
    enableHover,
    baseIntensity,
    hoverIntensity,
    fuzzRange,
    fps,
    direction,
    transitionDuration,
    clickEffect,
    glitchMode,
    glitchInterval,
    glitchDuration,
    gradient,
    letterSpacing
  ]);

  return <canvas ref={canvasRef} className={className} />;
};

const FuzzyText: React.FC<FuzzyTextProps> = rawProps => (
  <FuzzyTextBody {...withDefaults(rawProps, FUZZY_DEFAULTS)} />
);

export default FuzzyText;
