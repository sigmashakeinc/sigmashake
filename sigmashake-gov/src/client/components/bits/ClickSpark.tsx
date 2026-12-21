/**
 * source: https://reactbits.dev/r/ClickSpark-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useRef, useEffect, useCallback, useState } from 'react';
import { resolveCssColor } from './lib/resolve-color';
import { getBoundingRectSafe, getCanvas2DContext, hasRAF, hasResizeObserver } from './lib/dom-guards';
import { after } from '../../lib/timers';

export function clickSparkShouldStop(activeSparkCount: number): boolean {
  return activeSparkCount <= 0;
}

interface ClickSparkProps {
  sparkColor?: string;
  sparkSize?: number;
  sparkRadius?: number;
  sparkCount?: number;
  duration?: number;
  easing?: 'linear' | 'ease-in' | 'ease-out' | 'ease-in-out';
  extraScale?: number;
  children?: React.ReactNode;
}

interface Spark {
  x: number;
  y: number;
  angle: number;
  startTime: number;
}

type Easing = NonNullable<ClickSparkProps['easing']>;

function easeValue(easing: Easing, t: number): number {
  switch (easing) {
    case 'linear':
      return t;
    case 'ease-in':
      return t * t;
    case 'ease-in-out':
      return t < 0.5 ? 2 * t * t : -1 + (4 - 2 * t) * t;
    default:
      return t * (2 - t);
  }
}

interface SparkParams {
  duration: number;
  sparkRadius: number;
  extraScale: number;
  sparkSize: number;
  easeFunc: (t: number) => number;
  color: string;
}

function drawSpark(
  ctx: CanvasRenderingContext2D,
  spark: Spark,
  timestamp: number,
  p: SparkParams
): boolean {
  const elapsed = timestamp - spark.startTime;
  if (elapsed >= p.duration) {
    return false;
  }

  const progress = elapsed / p.duration;
  const eased = p.easeFunc(progress);

  const distance = eased * p.sparkRadius * p.extraScale;
  const lineLength = p.sparkSize * (1 - eased);

  const x1 = spark.x + distance * Math.cos(spark.angle);
  const y1 = spark.y + distance * Math.sin(spark.angle);
  const x2 = spark.x + (distance + lineLength) * Math.cos(spark.angle);
  const y2 = spark.y + (distance + lineLength) * Math.sin(spark.angle);

  ctx.strokeStyle = p.color;
  ctx.lineWidth = 2;
  ctx.beginPath();
  ctx.moveTo(x1, y1);
  ctx.lineTo(x2, y2);
  ctx.stroke();

  return true;
}

function drawSparks(
  ctx: CanvasRenderingContext2D,
  canvas: HTMLCanvasElement,
  sparks: Spark[],
  timestamp: number,
  p: SparkParams
): Spark[] {
  ctx.clearRect(0, 0, canvas.width, canvas.height);
  return sparks.filter((spark: Spark) => drawSpark(ctx, spark, timestamp, p));
}

interface LoopRefs {
  sparksRef: React.MutableRefObject<Spark[]>;
  startTimeRef: React.MutableRefObject<number | null>;
  startLoopRef: React.MutableRefObject<(() => void) | null>;
}

function startSparkLoop(
  canvas: HTMLCanvasElement,
  ctx: CanvasRenderingContext2D,
  refs: LoopRefs,
  params: SparkParams
): () => void {
  let animationId: number;
  let running = false;

  const draw = (timestamp: number) => {
    if (!refs.startTimeRef.current) {
      refs.startTimeRef.current = timestamp;
    }
    refs.sparksRef.current = drawSparks(
      ctx,
      canvas,
      refs.sparksRef.current,
      timestamp,
      params
    );

    if (clickSparkShouldStop(refs.sparksRef.current.length)) {
      running = false;
      return;
    }
    animationId = requestAnimationFrame(draw);
  };

  const startLoop = () => {
    if (running || (typeof document !== 'undefined' && document.hidden)) return;
    running = true;
    animationId = requestAnimationFrame(draw);
  };

  const onVisibilityChange = () => {
    if (document.hidden) {
      cancelAnimationFrame(animationId);
      running = false;
    } else {
      startLoop();
    }
  };
  document.addEventListener('visibilitychange', onVisibilityChange);

  refs.startLoopRef.current = startLoop;
  startLoop();

  return () => {
    cancelAnimationFrame(animationId);
    running = false;
    refs.startLoopRef.current = null;
    document.removeEventListener('visibilitychange', onVisibilityChange);
  };
}

function useCanvasResize(
  canvasRef: React.RefObject<HTMLCanvasElement | null>,
  armed: boolean
) {
  useEffect(() => {
    if (!armed) return;
    const canvas = canvasRef.current;
    if (!canvas) return;

    const parent = canvas.parentElement;
    if (!parent) return;

    let cancelResize: (() => void) | null = null;

    const resizeCanvas = () => {
      const { width, height } = getBoundingRectSafe(parent);
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width;
        canvas.height = height;
      }
    };

    const handleResize = () => {
      cancelResize?.();
      cancelResize = after(100, resizeCanvas);
    };

    const ro = hasResizeObserver() ? new ResizeObserver(handleResize) : null;
    ro?.observe(parent);

    resizeCanvas();

    return () => {
      ro?.disconnect();
      cancelResize?.();
    };
  }, [canvasRef, armed]);
}

const ClickSpark: React.FC<ClickSparkProps> = ({
  sparkColor = 'var(--ds-text-primary)',
  sparkSize = 10,
  sparkRadius = 15,
  sparkCount = 8,
  duration = 400,
  easing = 'ease-out',
  extraScale = 1.0,
  children
}) => {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const sparksRef = useRef<Spark[]>([]);
  const startTimeRef = useRef<number | null>(null);
  const startLoopRef = useRef<(() => void) | null>(null);
  const [armed, setArmed] = useState(false);
  const arm = () => setArmed(true);

  useCanvasResize(canvasRef, armed);

  const easeFunc = useCallback((t: number) => easeValue(easing, t), [easing]);

  useEffect(() => {
    if (!armed) return;
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = getCanvas2DContext(canvas);
    if (!ctx) return;
    if (!hasRAF()) return;
    const resolvedSparkColor = resolveCssColor(sparkColor, '#ffffff');

    return startSparkLoop(
      canvas,
      ctx,
      { sparksRef, startTimeRef, startLoopRef },
      {
        duration,
        sparkRadius,
        extraScale,
        sparkSize,
        easeFunc,
        color: resolvedSparkColor
      }
    );
  }, [armed, sparkColor, sparkSize, sparkRadius, sparkCount, duration, easeFunc, extraScale]);

  const handleClick = (e: React.MouseEvent<HTMLDivElement>): void => {
    arm();
    const canvas = canvasRef.current;
    if (!canvas) return;
    const rect = getBoundingRectSafe(canvas);
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;

    const now = performance.now();
    const newSparks: Spark[] = Array.from({ length: sparkCount }, (_, i) => ({
      x,
      y,
      angle: (2 * Math.PI * i) / sparkCount,
      startTime: now
    }));

    sparksRef.current.push(...newSparks);
    startLoopRef.current?.();
  };

  return (
    <div
      className="relative w-full h-full"
      onPointerDown={arm}
      onKeyDown={arm}
      onClick={handleClick}
    >
      <canvas ref={canvasRef} className="absolute inset-0 pointer-events-none" />
      {children}
    </div>
  );
};

export default ClickSpark;
