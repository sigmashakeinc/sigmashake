/**
 * source: https://reactbits.dev/r/TextPressure-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useEffect, useRef, useState, useMemo, useCallback } from 'react';
import { inkIfRed } from '../../lib/red-tone';
import { getBoundingRectSafe, hasRAF } from './lib/dom-guards';
import { withDefaults } from './lib/with-defaults';
import { after } from '../../lib/timers';

interface TextPressureProps {
  text?: string;
  fontFamily?: string;
  width?: boolean;
  weight?: boolean;
  italic?: boolean;
  alpha?: boolean;
  flex?: boolean;
  stroke?: boolean;
  scale?: boolean;
  textColor?: string;
  strokeColor?: string;
  strokeWidth?: number;
  className?: string;
  minFontSize?: number;
}

const dist = (a: { x: number; y: number }, b: { x: number; y: number }) => {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  return Math.sqrt(dx * dx + dy * dy);
};

const getAttr = (distance: number, maxDist: number, minVal: number, maxVal: number) => {
  const val = maxVal - Math.abs((maxVal * distance) / maxDist);
  return Math.max(minVal, val + minVal);
};

const debounce = <Args extends unknown[]>(func: (...args: Args) => void, delay: number) => {
  let cancel: (() => void) | null = null;
  return (...args: Args) => {
    cancel?.();
    cancel = after(delay, () => {
      func(...args);
    });
  };
};

const PRESSURE_DEFAULTS = {
  text: 'Compressa',
  fontFamily: 'var(--ss-font-system)',
  width: true,
  weight: true,
  italic: true,
  alpha: false,
  flex: true,
  stroke: false,
  scale: false,
  textColor: 'var(--ds-text-primary)',
  strokeColor: 'var(--ds-text-secondary)',
  strokeWidth: 2,
  className: '',
  minFontSize: 24
} satisfies TextPressureProps;

type PressureProps = TextPressureProps &
  Required<Pick<TextPressureProps, keyof typeof PRESSURE_DEFAULTS>>;

interface Pointer {
  x: number;
  y: number;
}

function usePointerTracking(
  containerRef: React.RefObject<HTMLDivElement | null>,
  mouseRef: React.MutableRefObject<Pointer>,
  cursorRef: React.MutableRefObject<Pointer>
) {
  useEffect(() => {
    const handleMouseMove = (e: MouseEvent) => {
      cursorRef.current.x = e.clientX;
      cursorRef.current.y = e.clientY;
    };
    const handleTouchMove = (e: TouchEvent) => {
      const t = e.touches[0];
      if (!t) return;
      cursorRef.current.x = t.clientX;
      cursorRef.current.y = t.clientY;
    };

    window.addEventListener('mousemove', handleMouseMove);
    window.addEventListener('touchmove', handleTouchMove, { passive: true });

    if (containerRef.current) {
      const { left, top, width, height } = getBoundingRectSafe(containerRef.current);
      mouseRef.current.x = left + width / 2;
      mouseRef.current.y = top + height / 2;
      cursorRef.current.x = mouseRef.current.x;
      cursorRef.current.y = mouseRef.current.y;
    }

    return () => {
      window.removeEventListener('mousemove', handleMouseMove);
      window.removeEventListener('touchmove', handleTouchMove);
    };
  }, []);
}

function useFitSize(
  containerRef: React.RefObject<HTMLDivElement | null>,
  titleRef: React.RefObject<HTMLHeadingElement | null>,
  charCount: number,
  minFontSize: number,
  scale: boolean
) {
  const [fontSize, setFontSize] = useState(minFontSize);
  const [scaleY, setScaleY] = useState(1);
  const [lineHeight, setLineHeight] = useState(1);

  const setSize = useCallback(() => {
    if (!containerRef.current || !titleRef.current) return;

    const { width: containerW, height: containerH } = getBoundingRectSafe(containerRef.current);

    let newFontSize = containerW / (charCount / 2);
    newFontSize = Math.max(newFontSize, minFontSize);

    setFontSize(newFontSize);
    setScaleY(1);
    setLineHeight(1);

    if (!hasRAF()) return;
    requestAnimationFrame(() => {
      if (!titleRef.current) return;
      const textRect = getBoundingRectSafe(titleRef.current);

      if (scale && textRect.height > 0) {
        const yRatio = containerH / textRect.height;
        setScaleY(yRatio);
        setLineHeight(yRatio);
      }
    });
  }, [charCount, minFontSize, scale]);

  useEffect(() => {
    const debouncedSetSize = debounce(setSize, 100);
    debouncedSetSize();
    window.addEventListener('resize', debouncedSetSize);
    return () => window.removeEventListener('resize', debouncedSetSize);
  }, [setSize]);

  return { fontSize, scaleY, lineHeight };
}

interface AxisFlags {
  width: boolean;
  weight: boolean;
  italic: boolean;
  alpha: boolean;
}

function styleSpan(span: HTMLSpanElement, d: number, maxDist: number, f: AxisFlags) {
  const wdth = f.width ? Math.floor(getAttr(d, maxDist, 5, 200)) : 100;
  const wght = f.weight ? Math.floor(getAttr(d, maxDist, 100, 900)) : 400;
  const italVal = f.italic ? getAttr(d, maxDist, 0, 1).toFixed(2) : '0';
  const alphaVal = f.alpha ? getAttr(d, maxDist, 0, 1).toFixed(2) : '1';

  const newFontVariationSettings = `'wght' ${wght}, 'wdth' ${wdth}, 'ital' ${italVal}`;

  if (span.style.fontVariationSettings !== newFontVariationSettings) {
    span.style.fontVariationSettings = newFontVariationSettings;
  }
  if (f.alpha && span.style.opacity !== alphaVal) {
    span.style.opacity = alphaVal;
  }
}

function pressureFrame(
  titleEl: HTMLHeadingElement | null,
  spans: (HTMLSpanElement | null)[],
  mouse: Pointer,
  cursor: Pointer,
  flags: AxisFlags
) {
  mouse.x += (cursor.x - mouse.x) / 15;
  mouse.y += (cursor.y - mouse.y) / 15;

  if (!titleEl) return;
  const maxDist = getBoundingRectSafe(titleEl).width / 2;

  spans.forEach(span => {
    if (!span) return;

    const rect = getBoundingRectSafe(span);
    const charCenter = {
      x: rect.x + rect.width / 2,
      y: rect.y + rect.height / 2
    };

    styleSpan(span, dist(mouse, charCenter), maxDist, flags);
  });
}

function usePressureLoop(
  titleRef: React.RefObject<HTMLHeadingElement | null>,
  spansRef: React.MutableRefObject<(HTMLSpanElement | null)[]>,
  mouseRef: React.MutableRefObject<Pointer>,
  cursorRef: React.MutableRefObject<Pointer>,
  flags: AxisFlags
) {
  const { width, weight, italic, alpha } = flags;
  useEffect(() => {
    if (!hasRAF()) return;
    let rafId: number;
    const animate = () => {
      pressureFrame(titleRef.current, spansRef.current, mouseRef.current, cursorRef.current, {
        width,
        weight,
        italic,
        alpha
      });
      rafId = requestAnimationFrame(animate);
    };

    animate();
    return () => cancelAnimationFrame(rafId);
  }, [width, weight, italic, alpha]);
}

const StrokeStyle = ({
  textColor,
  strokeColor,
  strokeWidth
}: {
  textColor: string;
  strokeColor: string;
  strokeWidth: number;
}) => (
  <style>{`
        .stroke span {
          position: relative;
          color: ${textColor};
        }
        .stroke span::after {
          content: attr(data-char);
          position: absolute;
          left: 0;
          top: 0;
          color: transparent;
          z-index: -1;
          -webkit-text-stroke-width: ${strokeWidth}px;
          -webkit-text-stroke-color: ${strokeColor};
        }
      `}</style>
);

const TextPressureBody: React.FC<PressureProps> = ({
  text,
  fontFamily,
  width,
  weight,
  italic,
  alpha,
  flex,
  stroke,
  scale,
  textColor: textColorProp,
  strokeColor: strokeColorProp,
  strokeWidth,
  className,
  minFontSize
}) => {
  const textColor = inkIfRed(textColorProp);
  const strokeColor = inkIfRed(strokeColorProp);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const titleRef = useRef<HTMLHeadingElement | null>(null);
  const spansRef = useRef<(HTMLSpanElement | null)[]>([]);

  const mouseRef = useRef({ x: 0, y: 0 });
  const cursorRef = useRef({ x: 0, y: 0 });

  const chars = text.split('');

  usePointerTracking(containerRef, mouseRef, cursorRef);
  const { fontSize, scaleY, lineHeight } = useFitSize(
    containerRef,
    titleRef,
    chars.length,
    minFontSize,
    scale
  );
  usePressureLoop(titleRef, spansRef, mouseRef, cursorRef, { width, weight, italic, alpha });

  const styleElement = useMemo(() => {
    return <StrokeStyle textColor={textColor} strokeColor={strokeColor} strokeWidth={strokeWidth} />;
  }, [fontFamily, stroke, textColor, strokeColor, strokeWidth]);

  return (
    <div ref={containerRef} className="relative w-full h-full overflow-hidden bg-transparent">
      {styleElement}
      <h1
        ref={titleRef}
        className={`text-pressure-title ${className} ${
          flex ? 'flex justify-between' : ''
        } ${stroke ? 'stroke' : ''} uppercase text-center`}
        style={{
          fontFamily,
          fontSize: fontSize,
          lineHeight,
          transform: `scale(1, ${scaleY})`,
          transformOrigin: 'center top',
          margin: 0,
          fontWeight: 100,
          color: stroke ? undefined : textColor
        }}
      >
        {chars.map((char, i) => (
          <span
            key={i}
            ref={el => {
              spansRef.current[i] = el;
            }}
            data-char={char}
            className="inline-block"
          >
            {char}
          </span>
        ))}
      </h1>
    </div>
  );
};

const TextPressure: React.FC<TextPressureProps> = rawProps => (
  <TextPressureBody {...withDefaults(rawProps, PRESSURE_DEFAULTS)} />
);

export default TextPressure;
