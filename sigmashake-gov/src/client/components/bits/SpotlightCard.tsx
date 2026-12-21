import React from 'react';

interface SpotlightCardProps extends React.PropsWithChildren {
  className?: string;
  spotlightColor?: string;
  bare?: boolean;
}

const FLAT_CHROME =
  'rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)] p-3';

const SpotlightCard: React.FC<SpotlightCardProps> = ({
  children,
  className = '',
  bare = false
}) => (
  <div className={`relative overflow-hidden ${bare ? '' : FLAT_CHROME} ${className}`}>
    {children}
  </div>
);

export default SpotlightCard;
