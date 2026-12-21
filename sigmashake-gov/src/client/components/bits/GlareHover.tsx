/**
 * source: https://reactbits.dev/r/GlareHover-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useRef } from 'react';
import { withDefaults } from './lib/with-defaults';

interface GlareHoverProps {
  width?: string;
  height?: string;
  background?: string;
  borderRadius?: string;
  borderColor?: string;
  children?: React.ReactNode;
  glareColor?: string;
  glareOpacity?: number;
  glareAngle?: number;
  glareSize?: number;
  transitionDuration?: number;
  playOnce?: boolean;
  className?: string;
  style?: React.CSSProperties;
}

const GLARE_DEFAULTS: Required<
  Pick<
    GlareHoverProps,
    | 'width'
    | 'height'
    | 'background'
    | 'borderRadius'
    | 'borderColor'
    | 'glareColor'
    | 'glareOpacity'
    | 'glareAngle'
    | 'glareSize'
    | 'transitionDuration'
    | 'playOnce'
    | 'className'
    | 'style'
  >
> = {
  width: '500px',
  height: '500px',
  background: 'var(--ds-bg-subtle)',
  borderRadius: '10px',
  borderColor: 'var(--ds-border-subtle)',
  glareColor: 'var(--ds-text-primary)',
  glareOpacity: 0.5,
  glareAngle: -45,
  glareSize: 250,
  transitionDuration: 650,
  playOnce: false,
  className: '',
  style: {}
};

function glareRgba(glareColor: string, glareOpacity: number): string {
  const hex = glareColor.replace('#', '');
  if (/^[\dA-Fa-f]{6}$/.test(hex)) {
    const r = parseInt(hex.slice(0, 2), 16);
    const g = parseInt(hex.slice(2, 4), 16);
    const b = parseInt(hex.slice(4, 6), 16);
    return `rgba(${r}, ${g}, ${b}, ${glareOpacity})`;
  }
  if (/^[\dA-Fa-f]{3}$/.test(hex)) {
    const h0 = hex[0] ?? '0';
    const h1 = hex[1] ?? '0';
    const h2 = hex[2] ?? '0';
    const r = parseInt(h0 + h0, 16);
    const g = parseInt(h1 + h1, 16);
    const b = parseInt(h2 + h2, 16);
    return `rgba(${r}, ${g}, ${b}, ${glareOpacity})`;
  }
  return glareColor;
}

const GlareHover: React.FC<GlareHoverProps> = (rawProps) => {
  const {
    width,
    height,
    background,
    borderRadius,
    borderColor,
    children,
    glareColor,
    glareOpacity,
    glareAngle,
    glareSize,
    transitionDuration,
    playOnce,
    className,
    style
  } = withDefaults(rawProps, GLARE_DEFAULTS);
  const rgba = glareRgba(glareColor, glareOpacity);

  const overlayRef = useRef<HTMLDivElement | null>(null);

  const animateIn = () => {
    const el = overlayRef.current;
    if (!el) return;

    el.style.transition = 'none';
    el.style.backgroundPosition = '-100% -100%, 0 0';
    el.style.transition = `${transitionDuration}ms ease`;
    el.style.backgroundPosition = '100% 100%, 0 0';
  };

  const animateOut = () => {
    const el = overlayRef.current;
    if (!el) return;

    el.style.transition = playOnce ? 'none' : `${transitionDuration}ms ease`;
    el.style.backgroundPosition = '-100% -100%, 0 0';
  };

  const overlayStyle: React.CSSProperties = {
    position: 'absolute',
    inset: 0,
    background: `linear-gradient(${glareAngle}deg,
        transparent 60%,
        ${rgba} 70%,
        transparent 100%)`,
    backgroundSize: `${glareSize}% ${glareSize}%, 100% 100%`,
    backgroundRepeat: 'no-repeat',
    backgroundPosition: '-100% -100%, 0 0',
    pointerEvents: 'none'
  };

  return (
    <div
      className={`relative grid place-items-center overflow-hidden border cursor-pointer ${className}`}
      style={{
        width,
        height,
        background,
        borderRadius,
        borderColor,
        ...style
      }}
      onMouseEnter={animateIn}
      onMouseLeave={animateOut}
    >
      <div ref={overlayRef} style={overlayStyle} />
      {children}
    </div>
  );
};

export default GlareHover;
