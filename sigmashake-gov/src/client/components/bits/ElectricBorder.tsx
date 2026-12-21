import React, { type CSSProperties, type ReactNode } from 'react';
import { decorativeMotionAllowed } from './lib/dom-guards';
import { ENGINE_ATTR } from '../../terminal/desktopHost';

export interface BorderLoopEnv {
  requestFrame: (callback: (time: number) => void) => number;
  cancelFrame: (id: number) => void;
  isHidden: () => boolean;
  isSwitching: () => boolean;
}

export interface BorderLoop {
  start: () => void;
  setVisible: (visible: boolean) => void;
  stop: () => void;
}

interface BorderLoopState {
  id: number | null;
  visible: boolean;
  stopped: boolean;
  skipped: boolean;
}

function stepBorderLoop(
  s: BorderLoopState,
  env: BorderLoopEnv,
  draw: (time: number, resumed: boolean) => boolean,
  time: number
): boolean {
  s.id = null;
  if (s.stopped) return false;
  if (!s.visible || env.isHidden()) {
    s.skipped = true;
    return false;
  }
  if (env.isSwitching()) {
    s.skipped = true;
    return true;
  }
  const resumed = s.skipped;
  s.skipped = false;
  return draw(time, resumed);
}

function cancelBorderFrame(s: BorderLoopState, env: BorderLoopEnv, markSkipped = true): void {
  if (s.id === null) return;
  env.cancelFrame(s.id);
  s.id = null;
  if (markSkipped) s.skipped = true;
}

export function createBorderLoop(
  env: BorderLoopEnv,
  draw: (time: number, resumed: boolean) => boolean,
  startVisible = true
): BorderLoop {
  const s: BorderLoopState = { id: null, visible: startVisible, stopped: false, skipped: false };

  const schedule = () => {
    if (s.id !== null || s.stopped || !s.visible || env.isHidden()) return;
    s.id = env.requestFrame(tick);
  };

  const tick = (time: number) => {
    if (stepBorderLoop(s, env, draw, time)) schedule();
  };

  return {
    start: schedule,
    setVisible: (next) => {
      s.visible = next;
      if (next) schedule();
      else cancelBorderFrame(s, env);
    },
    stop: () => {
      s.stopped = true;
      cancelBorderFrame(s, env, false);
    }
  };
}

interface ElectricBorderProps {
  children?: ReactNode;
  color?: string;
  speed?: number;
  chaos?: number;
  borderRadius?: number;
  className?: string;
  style?: CSSProperties;
}

export interface MotionRoot {
  hasAttribute(name: string): boolean;
}

export function borderMotionAllowed(
  root: MotionRoot | undefined = typeof document !== 'undefined' ? document.documentElement : undefined
): boolean {
  if (root !== undefined && root.hasAttribute(ENGINE_ATTR)) return false;
  return decorativeMotionAllowed();
}


const ElectricBorder: React.FC<ElectricBorderProps> = ({
  children,
  color = 'var(--ss-brand)',
  borderRadius = 24,
  className,
  style
}) => {
  const frame = { borderRadius, '--ss-state-color': color, ...style } as CSSProperties;
  return (
    <div className={`relative ${className ?? ''}`} style={frame}>
      {children}
    </div>
  );
};

export default ElectricBorder;
