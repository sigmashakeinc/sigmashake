/**
 * source: https://reactbits.dev/r/MagnetLines-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useRef, useEffect, type CSSProperties } from 'react';
import { getBoundingRectSafe } from './lib/dom-guards';

interface MagnetLinesProps {
  rows?: number;
  columns?: number;
  containerSize?: string;
  lineColor?: string;
  lineWidth?: string;
  lineHeight?: string;
  baseAngle?: number;
  className?: string;
  style?: CSSProperties;
}

const rotateItems = (items: NodeListOf<HTMLSpanElement>, pointer: { x: number; y: number }) => {
  items.forEach(item => {
    const rect = getBoundingRectSafe(item);
    const centerX = rect.x + rect.width / 2;
    const centerY = rect.y + rect.height / 2;

    const b = pointer.x - centerX;
    const a = pointer.y - centerY;
    const c = Math.sqrt(a * a + b * b) || 1;
    const r = ((Math.acos(b / c) * 180) / Math.PI) * (pointer.y > centerY ? 1 : -1);

    if (typeof item.style.setProperty === 'function') {
      item.style.setProperty('--rotate', `${r}deg`);
    }
  });
};

const trackPointer = (container: HTMLElement | null): (() => void) | undefined => {
  if (!container) return;

  const items = container.querySelectorAll<HTMLSpanElement>('span');

  const handlePointerMove = (e: PointerEvent) => {
    rotateItems(items, { x: e.x, y: e.y });
  };

  window.addEventListener('pointermove', handlePointerMove);

  if (items.length) {
    const middleIndex = Math.floor(items.length / 2);
    const middleItem = items[middleIndex];
    if (middleItem) {
      const rect = getBoundingRectSafe(middleItem);
      rotateItems(items, { x: rect.x, y: rect.y });
    }
  }

  return () => {
    window.removeEventListener('pointermove', handlePointerMove);
  };
};

const MagnetLines: React.FC<MagnetLinesProps> = ({
  rows = 9,
  columns = 9,
  containerSize = '80vmin',
  lineColor = 'var(--ds-border-strong)',
  lineWidth = '1vmin',
  lineHeight = '6vmin',
  baseAngle = -10,
  className = '',
  style = {}
}) => {
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => trackPointer(containerRef.current), [rows, columns]);

  const total = rows * columns;
  const spans = Array.from({ length: total }, (_, i) => {
    const spanStyle: CSSProperties & { '--rotate': string } = {
      backgroundColor: lineColor,
      width: lineWidth,
      height: lineHeight,
      '--rotate': `${baseAngle}deg`,
      transform: 'rotate(var(--rotate))',
      willChange: 'transform'
    };
    return <span key={i} className="block origin-center" style={spanStyle} />;
  });

  return (
    <div
      ref={containerRef}
      className={`grid place-items-center ${className}`}
      style={{
        gridTemplateColumns: `repeat(${columns}, 1fr)`,
        gridTemplateRows: `repeat(${rows}, 1fr)`,
        width: containerSize,
        height: containerSize,
        ...style
      }}
    >
      {spans}
    </div>
  );
};

export default MagnetLines;
