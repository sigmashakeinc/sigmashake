import React from 'react';

type StarBorderOwnProps<T extends React.ElementType> = {
  as?: T;
  className?: string;
  innerClassName?: string;
  children?: React.ReactNode;
  color?: string;
  speed?: React.CSSProperties['animationDuration'];
  thickness?: number;
};

type StarBorderRenderProps = {
  className?: string;
  style?: React.CSSProperties;
  children?: React.ReactNode;
};

type StarBorderProps<T extends React.ElementType> = StarBorderOwnProps<T> &
  Omit<React.ComponentPropsWithoutRef<T>, keyof StarBorderOwnProps<T> | 'style'> & {
    style?: React.CSSProperties;
  };

const FLAT_INNER =
  'relative bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-subtle)] text-[var(--ds-text-primary)] text-center text-base py-2 px-4 rounded-[var(--ss-radius-sm)]';

const StarBorder = <T extends React.ElementType = 'button'>({
  as,
  className = '',
  innerClassName = '',
  children,
  style,
  color: _color,
  speed: _speed,
  thickness: _thickness,
  ...rest
}: StarBorderProps<T>) => {
  const Component = (as ?? 'button') as React.ElementType<StarBorderRenderProps>;

  return (
    <Component
      className={`relative inline-block overflow-hidden rounded-[var(--ss-radius-sm)] ${className}`}
      style={style}
      {...rest}
    >
      <div className={`${FLAT_INNER} ${innerClassName}`}>{children}</div>
    </Component>
  );
};

export default StarBorder;
