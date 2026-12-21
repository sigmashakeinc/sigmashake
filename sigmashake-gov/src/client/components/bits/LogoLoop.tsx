/**
 * source: https://reactbits.dev/r/LogoLoop-TS-TW.json
 * fetched: 2026-08-15
 * @license MIT + Commons Clause — Copyright (c) David Haz / react-bits
 */

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { hasRAF } from './lib/dom-guards';
import { withDefaults } from './lib/with-defaults';

export type LogoItem =
  | {
      node: React.ReactNode;
      href?: string;
      title?: string;
      ariaLabel?: string;
    }
  | {
      src: string;
      alt?: string;
      href?: string;
      title?: string;
      srcSet?: string;
      sizes?: string;
      width?: number;
      height?: number;
    };

export interface LogoLoopProps {
  logos: LogoItem[];
  speed?: number;
  direction?: 'left' | 'right' | 'up' | 'down';
  width?: number | string;
  logoHeight?: number;
  gap?: number;
  pauseOnHover?: boolean;
  hoverSpeed?: number;
  fadeOut?: boolean;
  fadeOutColor?: string;
  scaleOnHover?: boolean;
  renderItem?: (item: LogoItem, key: React.Key) => React.ReactNode;
  ariaLabel?: string;
  className?: string;
  style?: React.CSSProperties;
}

const ANIMATION_CONFIG = {
  SMOOTH_TAU: 0.25,
  MIN_COPIES: 2,
  COPY_HEADROOM: 2
} as const;

const toCssLength = (value?: number | string): string | undefined =>
  typeof value === 'number' ? `${value}px` : (value ?? undefined);

const cx = (...parts: Array<string | false | null | undefined>) => parts.filter(Boolean).join(' ');

const useResizeObserver = (
  callback: () => void,
  elements: Array<React.RefObject<Element | null>>,
  dependencies: React.DependencyList
) => {
  useEffect(() => {
    if (!window.ResizeObserver) {
      const handleResize = () => callback();
      window.addEventListener('resize', handleResize);
      callback();
      return () => window.removeEventListener('resize', handleResize);
    }

    const observers = elements.map(ref => {
      if (!ref.current) return null;
      const observer = new ResizeObserver(callback);
      observer.observe(ref.current);
      return observer;
    });

    callback();

    return () => {
      observers.forEach(observer => observer?.disconnect());
    };
  }, dependencies);
};

const useImageLoader = (
  seqRef: React.RefObject<HTMLUListElement | null>,
  onLoad: () => void,
  dependencies: React.DependencyList
) => {
  useEffect(() => {
    const images = seqRef.current?.querySelectorAll('img') ?? [];

    if (images.length === 0) {
      onLoad();
      return;
    }

    let remainingImages = images.length;
    const handleImageLoad = () => {
      remainingImages -= 1;
      if (remainingImages === 0) {
        onLoad();
      }
    };

    images.forEach(img => {
      const htmlImg = img as HTMLImageElement;
      if (htmlImg.complete) {
        handleImageLoad();
      } else {
        htmlImg.addEventListener('load', handleImageLoad, { once: true });
        htmlImg.addEventListener('error', handleImageLoad, { once: true });
      }
    });

    return () => {
      images.forEach(img => {
        img.removeEventListener('load', handleImageLoad);
        img.removeEventListener('error', handleImageLoad);
      });
    };
  }, dependencies);
};

const transformFor = (isVertical: boolean, offset: number): string =>
  isVertical ? `translate3d(0, ${-offset}px, 0)` : `translate3d(${-offset}px, 0, 0)`;

const prefersReducedMotion = (): boolean =>
  typeof window !== 'undefined' &&
  !!window.matchMedia &&
  window.matchMedia('(prefers-reduced-motion: reduce)').matches;

interface LoopRefs {
  rafRef: React.MutableRefObject<number | null>;
  lastTimestampRef: React.MutableRefObject<number | null>;
  offsetRef: React.MutableRefObject<number>;
  velocityRef: React.MutableRefObject<number>;
}

interface LoopOpts {
  targetVelocity: number;
  seqSize: number;
  isHovered: boolean;
  hoverSpeed: number | undefined;
  isVertical: boolean;
}

const applyOffset = (
  track: HTMLDivElement,
  refs: LoopRefs,
  o: LoopOpts,
  nextOffset: number
): void => {
  const { seqSize, isVertical } = o;
  refs.offsetRef.current = ((nextOffset % seqSize) + seqSize) % seqSize;
  track.style.transform = transformFor(isVertical, refs.offsetRef.current);
};

const startTrackLoop = (track: HTMLDivElement, refs: LoopRefs, o: LoopOpts): (() => void) => {
  const animate = (timestamp: number) => {
    if (refs.lastTimestampRef.current === null) {
      refs.lastTimestampRef.current = timestamp;
    }

    const deltaTime = Math.max(0, timestamp - refs.lastTimestampRef.current) / 1000;
    refs.lastTimestampRef.current = timestamp;

    const target = o.isHovered && o.hoverSpeed !== undefined ? o.hoverSpeed : o.targetVelocity;

    const easingFactor = 1 - Math.exp(-deltaTime / ANIMATION_CONFIG.SMOOTH_TAU);
    refs.velocityRef.current += (target - refs.velocityRef.current) * easingFactor;

    if (o.seqSize > 0) {
      applyOffset(track, refs, o, refs.offsetRef.current + refs.velocityRef.current * deltaTime);
    }

    refs.rafRef.current = requestAnimationFrame(animate);
  };

  refs.rafRef.current = requestAnimationFrame(animate);

  return () => {
    if (refs.rafRef.current !== null) {
      cancelAnimationFrame(refs.rafRef.current);
      refs.rafRef.current = null;
    }
    refs.lastTimestampRef.current = null;
  };
};

const useAnimationLoop = (
  trackRef: React.RefObject<HTMLDivElement | null>,
  targetVelocity: number,
  seqWidth: number,
  seqHeight: number,
  isHovered: boolean,
  hoverSpeed: number | undefined,
  isVertical: boolean
) => {
  const rafRef = useRef<number | null>(null);
  const lastTimestampRef = useRef<number | null>(null);
  const offsetRef = useRef(0);
  const velocityRef = useRef(0);

  useEffect(() => {
    const track = trackRef.current;
    if (!track) return;

    const refs: LoopRefs = { rafRef, lastTimestampRef, offsetRef, velocityRef };
    const seqSize = isVertical ? seqHeight : seqWidth;
    const opts: LoopOpts = { targetVelocity, seqSize, isHovered, hoverSpeed, isVertical };

    if (seqSize > 0) {
      applyOffset(track, refs, opts, offsetRef.current);
    }

    if (prefersReducedMotion() || !hasRAF()) {
      track.style.transform = 'translate3d(0, 0, 0)';
      return () => {
        lastTimestampRef.current = null;
      };
    }

    return startTrackLoop(track, refs, opts);
  }, [targetVelocity, seqWidth, seqHeight, isHovered, hoverSpeed, isVertical]);
};

const effectiveHoverSpeedOf = (
  hoverSpeed: number | undefined,
  pauseOnHover: boolean | undefined
): number | undefined => {
  if (hoverSpeed !== undefined) return hoverSpeed;
  if (pauseOnHover === false) return undefined;
  return 0;
};

const targetVelocityOf = (
  speed: number,
  direction: NonNullable<LogoLoopProps['direction']>
): number => {
  const isVertical = direction === 'up' || direction === 'down';
  const magnitude = Math.abs(speed);
  const forward = isVertical ? direction === 'up' : direction === 'left';
  const directionMultiplier = forward ? 1 : -1;
  const speedMultiplier = speed < 0 ? -1 : 1;
  return magnitude * directionMultiplier * speedMultiplier;
};

interface DimensionSetters {
  setSeqWidth: (n: number) => void;
  setSeqHeight: (n: number) => void;
  setCopyCount: (n: number) => void;
}

const fitContainerHeight = (container: HTMLDivElement | null, parentHeight: number): void => {
  if (!container || parentHeight <= 0) return;
  const targetHeight = Math.ceil(parentHeight);
  if (container.style.height !== `${targetHeight}px`) container.style.height = `${targetHeight}px`;
};

const syncVertical = (
  container: HTMLDivElement | null,
  sequenceHeight: number,
  set: DimensionSetters
): void => {
  const parentHeight = container?.parentElement?.clientHeight ?? 0;
  fitContainerHeight(container, parentHeight);
  if (sequenceHeight > 0) {
    set.setSeqHeight(Math.ceil(sequenceHeight));
    const viewport = container?.clientHeight ?? parentHeight ?? sequenceHeight;
    const copiesNeeded = Math.ceil(viewport / sequenceHeight) + ANIMATION_CONFIG.COPY_HEADROOM;
    set.setCopyCount(Math.max(ANIMATION_CONFIG.MIN_COPIES, copiesNeeded));
  }
};

const syncHorizontal = (
  containerWidth: number,
  sequenceWidth: number,
  set: DimensionSetters
): void => {
  set.setSeqWidth(Math.ceil(sequenceWidth));
  const copiesNeeded = Math.ceil(containerWidth / sequenceWidth) + ANIMATION_CONFIG.COPY_HEADROOM;
  set.setCopyCount(Math.max(ANIMATION_CONFIG.MIN_COPIES, copiesNeeded));
};

const ITEM_BASE = 'flex-none text-[length:var(--logoloop-logoHeight)] leading-[1]';
const HOVER_SCALE =
  'transition-transform duration-300 ease-[cubic-bezier(0.4,0,0.2,1)] group-hover/item:scale-120';

interface ItemStyleOpts {
  isVertical: boolean;
  scaleOnHover: boolean;
}

const itemClass = ({ isVertical, scaleOnHover }: ItemStyleOpts): string =>
  cx(
    ITEM_BASE,
    isVertical ? 'mb-[var(--logoloop-gap)]' : 'mr-[var(--logoloop-gap)]',
    scaleOnHover && 'overflow-visible group/item'
  );

type NodeLogo = Extract<LogoItem, { node: React.ReactNode }>;
type ImageLogo = Extract<LogoItem, { src: string }>;

const NodeLogoContent = ({ item, scaleOnHover }: { item: NodeLogo; scaleOnHover: boolean }) => (
  <span
    className={cx('inline-flex items-center', 'motion-reduce:transition-none', scaleOnHover && HOVER_SCALE)}
    aria-hidden={!!item.href && !item.ariaLabel}
  >
    {item.node}
  </span>
);

const ImageLogoContent = ({ item, scaleOnHover }: { item: ImageLogo; scaleOnHover: boolean }) => (
  <img
    className={cx(
      'h-[var(--logoloop-logoHeight)] w-auto block object-contain',
      '[-webkit-user-drag:none] pointer-events-none',
      '[image-rendering:-webkit-optimize-contrast]',
      'motion-reduce:transition-none',
      scaleOnHover && HOVER_SCALE
    )}
    src={item.src}
    srcSet={item.srcSet}
    sizes={item.sizes}
    width={item.width}
    height={item.height}
    alt={item.alt ?? ''}
    title={item.title}
    loading="lazy"
    decoding="async"
    draggable={false}
  />
);

const logoAriaLabel = (item: LogoItem): string | undefined =>
  'node' in item ? (item.ariaLabel ?? item.title) : (item.alt ?? item.title);

const LogoContent = ({ item, scaleOnHover }: { item: LogoItem; scaleOnHover: boolean }) =>
  'node' in item ? (
    <NodeLogoContent item={item} scaleOnHover={scaleOnHover} />
  ) : (
    <ImageLogoContent item={item} scaleOnHover={scaleOnHover} />
  );

interface LogoEntryProps extends ItemStyleOpts {
  item: LogoItem;
  itemKey: React.Key;
  renderItem: LogoLoopProps['renderItem'];
}

const LogoEntry = ({ item, itemKey, renderItem, isVertical, scaleOnHover }: LogoEntryProps) => {
  const className = itemClass({ isVertical, scaleOnHover });
  if (renderItem) {
    return (
      <li className={className} role="listitem">
        {renderItem(item, itemKey)}
      </li>
    );
  }

  const content = <LogoContent item={item} scaleOnHover={scaleOnHover} />;

  const inner = item.href ? (
    <a
      className={cx(
        'inline-flex items-center no-underline rounded',
        'transition-opacity duration-200 ease-linear',
        'hover:opacity-80',
        'focus-visible:outline focus-visible:outline-current focus-visible:outline-offset-2'
      )}
      href={item.href}
      aria-label={logoAriaLabel(item) || 'logo link'}
      target="_blank"
      rel="noreferrer noopener"
    >
      {content}
    </a>
  ) : (
    content
  );

  return (
    <li className={className} role="listitem">
      {inner}
    </li>
  );
};

const containerWidthOf = (
  width: number | string | undefined,
  isVertical: boolean
): string | undefined => {
  const css = toCssLength(width);
  if (isVertical) return css === '100%' ? undefined : css;
  return css ?? '100%';
};

const FadeEdge = ({
  position,
  size,
  gradient
}: {
  position: string;
  size: string;
  gradient: string;
}) => (
  <div
    aria-hidden
    className={cx(`pointer-events-none absolute ${position} z-10`, size, gradient)}
  />
);

const FadeEdges = ({ isVertical }: { isVertical: boolean }) =>
  isVertical ? (
    <>
      <FadeEdge
        position="inset-x-0 top-0"
        size="h-[clamp(24px,8%,120px)]"
        gradient="bg-[linear-gradient(to_bottom,var(--logoloop-fadeColor,var(--logoloop-fadeColorAuto))_0%,transparent_100%)]"
      />
      <FadeEdge
        position="inset-x-0 bottom-0"
        size="h-[clamp(24px,8%,120px)]"
        gradient="bg-[linear-gradient(to_top,var(--logoloop-fadeColor,var(--logoloop-fadeColorAuto))_0%,transparent_100%)]"
      />
    </>
  ) : (
    <>
      <FadeEdge
        position="inset-y-0 left-0"
        size="w-[clamp(24px,8%,120px)]"
        gradient="bg-[linear-gradient(to_right,var(--logoloop-fadeColor,var(--logoloop-fadeColorAuto))_0%,transparent_100%)]"
      />
      <FadeEdge
        position="inset-y-0 right-0"
        size="w-[clamp(24px,8%,120px)]"
        gradient="bg-[linear-gradient(to_left,var(--logoloop-fadeColor,var(--logoloop-fadeColorAuto))_0%,transparent_100%)]"
      />
    </>
  );

const readSizes = (container: HTMLDivElement | null, seq: HTMLUListElement | null) => {
  const sequenceRect = seq?.getBoundingClientRect?.();
  return {
    containerWidth: container?.clientWidth ?? 0,
    sequenceWidth: sequenceRect?.width ?? 0,
    sequenceHeight: sequenceRect?.height ?? 0
  };
};

const useDimensions = (
  containerRef: React.RefObject<HTMLDivElement | null>,
  seqRef: React.RefObject<HTMLUListElement | null>,
  isVertical: boolean
) => {
  const [seqWidth, setSeqWidth] = useState<number>(0);
  const [seqHeight, setSeqHeight] = useState<number>(0);
  const [copyCount, setCopyCount] = useState<number>(ANIMATION_CONFIG.MIN_COPIES);

  const updateDimensions = useCallback(() => {
    const { containerWidth, sequenceWidth, sequenceHeight } = readSizes(
      containerRef.current,
      seqRef.current
    );
    const set = { setSeqWidth, setSeqHeight, setCopyCount };
    if (isVertical) {
      syncVertical(containerRef.current, sequenceHeight, set);
    } else if (sequenceWidth > 0) {
      syncHorizontal(containerWidth, sequenceWidth, set);
    }
  }, [isVertical]);

  return { seqWidth, seqHeight, copyCount, updateDimensions };
};

const LOGO_DEFAULTS = {
  speed: 120,
  direction: 'left',
  width: '100%',
  logoHeight: 28,
  gap: 32,
  fadeOut: false,
  fadeOutColor: 'var(--ds-bg-surface)',
  scaleOnHover: false,
  ariaLabel: 'Partner logos'
} satisfies Partial<LogoLoopProps>;

export const LogoLoop = React.memo<LogoLoopProps>(rawProps => {
    const {
      logos,
      speed,
      direction,
      width,
      logoHeight,
      gap,
      pauseOnHover,
      hoverSpeed,
      fadeOut,
      fadeOutColor,
      scaleOnHover,
      renderItem,
      ariaLabel,
      className,
      style
    } = withDefaults(rawProps, LOGO_DEFAULTS);
    const containerRef = useRef<HTMLDivElement>(null);
    const trackRef = useRef<HTMLDivElement>(null);
    const seqRef = useRef<HTMLUListElement>(null);

    const [isHovered, setIsHovered] = useState<boolean>(false);

    const effectiveHoverSpeed = useMemo(
      () => effectiveHoverSpeedOf(hoverSpeed, pauseOnHover),
      [hoverSpeed, pauseOnHover]
    );

    const isVertical = direction === 'up' || direction === 'down';

    const targetVelocity = useMemo(() => targetVelocityOf(speed, direction), [speed, direction]);

    const { seqWidth, seqHeight, copyCount, updateDimensions } = useDimensions(
      containerRef,
      seqRef,
      isVertical
    );

    useResizeObserver(updateDimensions, [containerRef, seqRef], [logos, gap, logoHeight, isVertical]);

    useImageLoader(seqRef, updateDimensions, [logos, gap, logoHeight, isVertical]);

    useAnimationLoop(trackRef, targetVelocity, seqWidth, seqHeight, isHovered, effectiveHoverSpeed, isVertical);

    const cssVariables = useMemo(
      () =>
        ({
          '--logoloop-gap': `${gap}px`,
          '--logoloop-logoHeight': `${logoHeight}px`,
          ...(fadeOutColor && { '--logoloop-fadeColor': fadeOutColor })
        }) as React.CSSProperties,
      [gap, logoHeight, fadeOutColor]
    );

    const rootClasses = useMemo(
      () =>
        cx(
          'relative group',
          isVertical ? 'overflow-hidden h-full inline-block' : 'overflow-x-hidden',
          '[--logoloop-gap:32px]',
          '[--logoloop-logoHeight:28px]',
          '[--logoloop-fadeColorAuto:var(--ds-bg-canvas)]',
          scaleOnHover && 'py-[calc(var(--logoloop-logoHeight)*0.1)]',
          className
        ),
      [isVertical, scaleOnHover, className]
    );

    const handleMouseEnter = useCallback(() => {
      if (effectiveHoverSpeed !== undefined) setIsHovered(true);
    }, [effectiveHoverSpeed]);
    const handleMouseLeave = useCallback(() => {
      if (effectiveHoverSpeed !== undefined) setIsHovered(false);
    }, [effectiveHoverSpeed]);

    const renderLogoItem = useCallback(
      (item: LogoItem, key: React.Key) => (
        <LogoEntry
          key={key}
          item={item}
          itemKey={key}
          renderItem={renderItem}
          isVertical={isVertical}
          scaleOnHover={scaleOnHover}
        />
      ),
      [isVertical, scaleOnHover, renderItem]
    );

    const logoLists = useMemo(
      () =>
        Array.from({ length: copyCount }, (_, copyIndex) => (
          <ul
            className={cx('flex items-center', isVertical && 'flex-col')}
            key={`copy-${copyIndex}`}
            role="list"
            aria-hidden={copyIndex > 0}
            ref={copyIndex === 0 ? seqRef : undefined}
          >
            {logos.map((item, itemIndex) => renderLogoItem(item, `${copyIndex}-${itemIndex}`))}
          </ul>
        )),
      [copyCount, logos, renderLogoItem, isVertical]
    );

    const containerStyle = useMemo(
      (): React.CSSProperties => ({
        width: containerWidthOf(width, isVertical),
        ...cssVariables,
        ...style
      }),
      [width, cssVariables, style, isVertical]
    );

    return (
      <div ref={containerRef} className={rootClasses} style={containerStyle} role="region" aria-label={ariaLabel}>
        {fadeOut && <FadeEdges isVertical={isVertical} />}

        <div
          className={cx(
            'flex will-change-transform select-none relative z-0',
            'motion-reduce:transform-none',
            isVertical ? 'flex-col h-max w-full' : 'flex-row w-max'
          )}
          ref={trackRef}
          onMouseEnter={handleMouseEnter}
          onMouseLeave={handleMouseLeave}
        >
          {logoLists}
        </div>
      </div>
    );
});

LogoLoop.displayName = 'LogoLoop';

export default LogoLoop;
