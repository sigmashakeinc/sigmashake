/**
 * source: https://reactbits.dev/r/GradualBlur-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { type CSSProperties, useEffect, useRef, useState, useMemo, type PropsWithChildren } from 'react';
import { after } from '../../lib/timers';

type GradualBlurProps = PropsWithChildren<{
  position?: 'top' | 'bottom' | 'left' | 'right';
  strength?: number;
  height?: string;
  width?: string;
  divCount?: number;
  exponential?: boolean;
  zIndex?: number;
  animated?: boolean | 'scroll';
  duration?: string;
  easing?: string;
  opacity?: number;
  curve?: 'linear' | 'bezier' | 'ease-in' | 'ease-out' | 'ease-in-out';
  responsive?: boolean;
  mobileHeight?: string;
  tabletHeight?: string;
  desktopHeight?: string;
  mobileWidth?: string;
  tabletWidth?: string;
  desktopWidth?: string;

  preset?:
    | 'top'
    | 'bottom'
    | 'left'
    | 'right'
    | 'subtle'
    | 'intense'
    | 'smooth'
    | 'sharp'
    | 'header'
    | 'footer'
    | 'sidebar'
    | 'page-header'
    | 'page-footer';
  gpuOptimized?: boolean;
  hoverIntensity?: number;
  target?: 'parent' | 'page';

  onAnimationComplete?: () => void;
  className?: string;
  style?: CSSProperties;
}>;

const DEFAULT_CONFIG: Partial<GradualBlurProps> = {
  position: 'bottom',
  strength: 2,
  height: '6rem',
  divCount: 5,
  exponential: false,
  zIndex: 1000,
  animated: false,
  duration: '0.3s',
  easing: 'ease-out',
  opacity: 1,
  curve: 'linear',
  responsive: false,
  target: 'parent',
  className: '',
  style: {}
};

const PRESETS: Record<string, Partial<GradualBlurProps>> = {
  top: { position: 'top', height: '6rem' },
  bottom: { position: 'bottom', height: '6rem' },
  left: { position: 'left', height: '6rem' },
  right: { position: 'right', height: '6rem' },

  subtle: { height: '4rem', strength: 1, opacity: 0.8, divCount: 3 },
  intense: { height: '10rem', strength: 4, divCount: 8, exponential: true },

  smooth: { height: '8rem', curve: 'bezier', divCount: 10 },
  sharp: { height: '5rem', curve: 'linear', divCount: 4 },

  header: { position: 'top', height: '8rem', curve: 'ease-out' },
  footer: { position: 'bottom', height: '8rem', curve: 'ease-out' },
  sidebar: { position: 'left', height: '6rem', strength: 2.5 },

  'page-header': {
    position: 'top',
    height: '10rem',
    target: 'page',
    strength: 3
  },
  'page-footer': {
    position: 'bottom',
    height: '10rem',
    target: 'page',
    strength: 3
  }
};

const CURVE_FUNCTIONS: Record<string, (p: number) => number> = {
  linear: p => p,
  bezier: p => p * p * (3 - 2 * p),
  'ease-in': p => p * p,
  'ease-out': p => 1 - Math.pow(1 - p, 2),
  'ease-in-out': p => (p < 0.5 ? 2 * p * p : 1 - Math.pow(-2 * p + 2, 2) / 2)
};

const mergeConfigs = (...configs: Partial<GradualBlurProps>[]): Partial<GradualBlurProps> => {
  return configs.reduce((acc, config) => ({ ...acc, ...config }), {});
};

const getGradientDirection = (position: string): string => {
  const directions: Record<string, string> = {
    top: 'to top',
    bottom: 'to bottom',
    left: 'to left',
    right: 'to right'
  };
  return directions[position] || 'to bottom';
};

const debounce = <Args extends unknown[]>(fn: (...args: Args) => void, wait: number) => {
  let cancel: (() => void) | null = null;
  return (...a: Args) => {
    cancel?.();
    cancel = after(wait, () => fn(...a));
  };
};

type ResponsiveDimensionKey = 'height' | 'width';
type ResponsiveVariant = 'mobile' | 'tablet' | 'desktop';

const getResponsiveValue = (
  config: Partial<GradualBlurProps>,
  key: ResponsiveDimensionKey,
  variant: ResponsiveVariant
): string | undefined => {
  if (key === 'height') {
    if (variant === 'mobile') return config.mobileHeight;
    if (variant === 'tablet') return config.tabletHeight;
    return config.desktopHeight;
  }
  if (variant === 'mobile') return config.mobileWidth;
  if (variant === 'tablet') return config.tabletWidth;
  return config.desktopWidth;
};

const useResponsiveDimension = (
  responsive: boolean | undefined,
  config: Partial<GradualBlurProps>,
  key: ResponsiveDimensionKey
): string | undefined => {
  const [val, setVal] = useState<string | undefined>(config[key]);
  useEffect(() => {
    if (!responsive) return;
    if (typeof window === 'undefined' || typeof window.innerWidth !== 'number') return;
    const calc = () => {
      const w = window.innerWidth;
      let v = config[key];
      if (w <= 480 && getResponsiveValue(config, key, 'mobile')) v = getResponsiveValue(config, key, 'mobile');
      else if (w <= 768 && getResponsiveValue(config, key, 'tablet')) v = getResponsiveValue(config, key, 'tablet');
      else if (w <= 1024 && getResponsiveValue(config, key, 'desktop')) v = getResponsiveValue(config, key, 'desktop');
      setVal(v);
    };
    const deb = debounce(calc, 100);
    calc();
    window.addEventListener('resize', deb);
    return () => window.removeEventListener('resize', deb);
  }, [responsive, config, key]);
  return responsive ? val : config[key];
};

const useIntersectionObserver = (ref: React.RefObject<HTMLDivElement>, shouldObserve: boolean = false) => {
  const [isVisible, setIsVisible] = useState(!shouldObserve);

  useEffect(() => {
    if (!shouldObserve || !ref.current) return;
    if (typeof IntersectionObserver !== 'function') {
      setIsVisible(true);
      return;
    }

    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry) setIsVisible(entry.isIntersecting);
      },
      { threshold: 0.1 }
    );

    observer.observe(ref.current);
    return () => observer.disconnect();
  }, [ref, shouldObserve]);

  return isVisible;
};

type BlurConfig = Required<GradualBlurProps>;

const maskGradient = (i: number, increment: number): string => {
  const p1 = Math.round((increment * i - increment) * 10) / 10;
  const p2 = Math.round(increment * i * 10) / 10;
  const p3 = Math.round((increment * i + increment) * 10) / 10;
  const p4 = Math.round((increment * i + increment * 2) * 10) / 10;

  let gradient = `transparent ${p1}%, black ${p2}%`;
  if (p3 <= 100) gradient += `, black ${p3}%`;
  if (p4 <= 100) gradient += `, transparent ${p4}%`;
  return gradient;
};

const blurAmount = (config: BlurConfig, progress: number, strength: number): number => {
  if (config.exponential) {
    return Number(Math.pow(2, progress * 4)) * 0.0625 * strength;
  }
  return 0.0625 * (progress * config.divCount + 1) * strength;
};

const buildBlurDivs = (config: BlurConfig, isHovered: boolean): React.ReactNode[] => {
  const divs: React.ReactNode[] = [];
  const increment = 100 / config.divCount;
  const currentStrength =
    isHovered && config.hoverIntensity ? config.strength * config.hoverIntensity : config.strength;

  const curveFunc = CURVE_FUNCTIONS[config.curve] ?? CURVE_FUNCTIONS.linear ?? ((p: number) => p);
  const direction = getGradientDirection(config.position);
  const transition =
    config.animated && config.animated !== 'scroll'
      ? `backdrop-filter ${config.duration} ${config.easing}`
      : undefined;

  for (let i = 1; i <= config.divCount; i++) {
    const progress = curveFunc(i / config.divCount);
    const blurValue = blurAmount(config, progress, currentStrength);
    const gradient = maskGradient(i, increment);

    const divStyle: CSSProperties = {
      maskImage: `linear-gradient(${direction}, ${gradient})`,
      WebkitMaskImage: `linear-gradient(${direction}, ${gradient})`,
      backdropFilter: `blur(${blurValue.toFixed(3)}rem)`,
      opacity: config.opacity,
      transition
    };

    divs.push(<div key={i} className="absolute inset-0" style={divStyle} />);
  }

  return divs;
};

const buildContainerStyle = (
  config: BlurConfig,
  responsiveHeight: string | undefined,
  responsiveWidth: string | undefined,
  isVisible: boolean
): CSSProperties => {
  const isVertical = ['top', 'bottom'].includes(config.position);
  const isHorizontal = ['left', 'right'].includes(config.position);
  const isPageTarget = config.target === 'page';

  const baseStyle: CSSProperties = {
    position: isPageTarget ? 'fixed' : 'absolute',
    pointerEvents: config.hoverIntensity ? 'auto' : 'none',
    opacity: isVisible ? 1 : 0,
    transition: config.animated ? `opacity ${config.duration} ${config.easing}` : undefined,
    zIndex: isPageTarget ? config.zIndex + 100 : config.zIndex,
    ...config.style
  };

  if (isVertical) {
    baseStyle.height = responsiveHeight;
    baseStyle.width = responsiveWidth || '100%';
    baseStyle[config.position] = 0;
    baseStyle.left = 0;
    baseStyle.right = 0;
  } else if (isHorizontal) {
    baseStyle.width = responsiveWidth || responsiveHeight;
    baseStyle.height = '100%';
    baseStyle[config.position] = 0;
    baseStyle.top = 0;
    baseStyle.bottom = 0;
  }

  return baseStyle;
};

const useAnimationComplete = (config: BlurConfig, isVisible: boolean): void => {
  const { animated, onAnimationComplete, duration } = config;
  useEffect(() => {
    if (isVisible && animated === 'scroll' && onAnimationComplete) {
      const cancel = after(parseFloat(duration) * 1000, () => onAnimationComplete());
      return cancel;
    }
    return undefined;
  }, [isVisible, animated, onAnimationComplete, duration]);
};

const GradualBlur: React.FC<GradualBlurProps> = props => {
  const containerRef = useRef<HTMLDivElement>(null) as React.RefObject<HTMLDivElement>;
  const [isHovered, setIsHovered] = useState(false);

  useEffect(() => {
    injectStyles();
  }, []);

  const config = useMemo(() => {
    const preset = props.preset ? PRESETS[props.preset] : undefined;
    const presetConfig = preset ?? {};
    return mergeConfigs(DEFAULT_CONFIG, presetConfig, props) as Required<GradualBlurProps>;
  }, [props]);

  const responsiveHeight = useResponsiveDimension(config.responsive, config, 'height');
  const responsiveWidth = useResponsiveDimension(config.responsive, config, 'width');

  const isVisible = useIntersectionObserver(containerRef, config.animated === 'scroll');

  const blurDivs = useMemo(() => buildBlurDivs(config, isHovered), [config, isHovered]);

  const containerStyle: CSSProperties = useMemo(
    () => buildContainerStyle(config, responsiveHeight, responsiveWidth, isVisible),
    [config, responsiveHeight, responsiveWidth, isVisible]
  );

  useAnimationComplete(config, isVisible);
  const { hoverIntensity } = config;

  return (
    <div
      ref={containerRef}
      className={`gradual-blur relative isolate ${config.target === 'page' ? 'gradual-blur-page' : 'gradual-blur-parent'} ${config.className}`}
      style={containerStyle}
      onMouseEnter={hoverIntensity ? () => setIsHovered(true) : undefined}
      onMouseLeave={hoverIntensity ? () => setIsHovered(false) : undefined}
    >
      <div className="relative w-full h-full">{blurDivs}</div>
      {props.children && <div className="relative">{props.children}</div>}
    </div>
  );
};

const GradualBlurMemo = React.memo(GradualBlur);
GradualBlurMemo.displayName = 'GradualBlur';

type GradualBlurComponent = typeof GradualBlurMemo & {
  PRESETS: typeof PRESETS;
  CURVE_FUNCTIONS: typeof CURVE_FUNCTIONS;
};
const GradualBlurWithStatics = GradualBlurMemo as GradualBlurComponent;
GradualBlurWithStatics.PRESETS = PRESETS;
GradualBlurWithStatics.CURVE_FUNCTIONS = CURVE_FUNCTIONS;
export default GradualBlurWithStatics;

let stylesInjected = false;

const injectStyles = () => {
  if (stylesInjected) return;
  if (typeof document === 'undefined' || typeof document.createElement !== 'function') {
    return;
  }
  if (!document.head || typeof document.head.appendChild !== 'function') return;
  stylesInjected = true;
  try {
    const el = document.createElement('style');
    el.id = 'gradual-blur-styles';
    el.textContent = `.gradual-blur{pointer-events:none;transition:opacity .3s ease-out}.gradual-blur-inner{pointer-events:none}`;
    document.head.appendChild(el);
  } catch {
  }
};
