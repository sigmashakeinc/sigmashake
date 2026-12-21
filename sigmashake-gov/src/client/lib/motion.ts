import {animate} from 'animejs';

import {shouldReduceMotion} from './anima';

export interface EnterStaggerOptions {
  stepMs?: number;
  startMs?: number;
  durationMs?: number;
  maxTargets?: number;
}

export interface EnterPlan {
  delays: number[];
  durationMs: number;
  totalMs: number;
}

const TOTAL_CAP_MS = 540;
const COHORT_CAP = 8;
export const INSIDE_ATTRIBUTE = 'data-motion-inside';

export function planEnterStagger(
  count: number,
  opts: EnterStaggerOptions = {},
): EnterPlan {
  const stepMs = Math.max(0, opts.stepMs ?? 38);
  const startMs = Math.max(0, opts.startMs ?? 60);
  const durationMs = Math.max(1, opts.durationMs ?? 300);
  const cohorts = Math.min(Math.max(count, 0), COHORT_CAP);
  const lastCohort = Math.max(cohorts - 1, 0);
  const room = TOTAL_CAP_MS - durationMs - startMs;
  const step =
    lastCohort > 0 ? Math.min(stepMs, Math.max(0, room) / lastCohort) : 0;
  const delays: number[] = [];
  for (let i = 0; i < count; i++) {
    delays.push(startMs + step * Math.min(i, COHORT_CAP - 1));
  }
  const totalMs = (delays[count - 1] ?? startMs) + durationMs;
  return {delays, durationMs, totalMs};
}

export function resolveTargets(
  container: Element,
  selector: string | undefined,
  maxTargets: number,
): HTMLElement[] {
  if (selector) {
    return Array.from(container.querySelectorAll<HTMLElement>(selector)).slice(
      0,
      maxTargets,
    );
  }
  const marked = container.querySelectorAll<HTMLElement>(
    '[data-motion="enter"]',
  );
  if (marked.length > 0) return Array.from(marked).slice(0, maxTargets);
  const pageRoot = container.firstElementChild;
  if (!pageRoot) return [];
  const blocks = Array.from(pageRoot.children);
  const level = pageRoot.hasAttribute(INSIDE_ATTRIBUTE)
    ? blocks.flatMap(block => Array.from(block.children))
    : blocks;
  return level
    .filter((el): el is HTMLElement => el instanceof HTMLElement)
    .slice(0, maxTargets);
}

export function enterStagger(
  container: Element | null,
  selector?: string,
  opts: EnterStaggerOptions = {},
): void {
  if (!container || shouldReduceMotion()) return;
  const maxTargets = opts.maxTargets ?? 12;
  const targets = resolveTargets(container, selector, maxTargets);
  if (targets.length === 0) return;
  const plan = planEnterStagger(targets.length, opts);
  for (const el of targets) el.style.willChange = 'transform, opacity, filter';
  targets.forEach((el, i) => {
    animate(el, {
      opacity: [0, 1],
      y: [18, 0],
      filter: ['blur(6px)', 'blur(0px)'],
      delay: plan.delays[i] ?? 0,
      duration: plan.durationMs,
      ease: 'out(3)',
      onComplete: () => {
        el.style.willChange = '';
        el.style.filter = '';
        el.style.transform = '';
        el.style.opacity = '';
      },
    });
  });
}

export function afterPaint(run: () => void): () => void {
  let second = 0;
  const first = requestAnimationFrame(() => {
    second = requestAnimationFrame(run);
  });
  return () => {
    cancelAnimationFrame(first);
    cancelAnimationFrame(second);
  };
}

export function enterStaggerAfterPaint(
  container: Element | null,
  selector?: string,
  opts: EnterStaggerOptions = {},
): () => void {
  if (!container || shouldReduceMotion()) return () => {};
  const hidden = resolveTargets(container, selector, opts.maxTargets ?? 12);
  const show = () => {
    for (const el of hidden) el.style.opacity = '';
  };
  for (const el of hidden) el.style.opacity = '0';
  let started = false;
  const cancel = afterPaint(() => {
    started = true;
    show();
    enterStagger(container, selector, opts);
  });
  return () => {
    cancel();
    if (!started) show();
  };
}

export function pulseGlow(el: Element | null): void {
  if (!el || shouldReduceMotion()) return;
  animate(el, {scale: [1.015, 1], duration: 260, ease: 'out(2)'});
}

export function hoverLift(el: HTMLElement | null): () => void {
  if (!el || shouldReduceMotion()) return () => {};
  const enter = () => animate(el, {y: -3, duration: 180, ease: 'out(2)'});
  const leave = () => animate(el, {y: 0, duration: 180, ease: 'out(2)'});
  el.addEventListener('pointerenter', enter);
  el.addEventListener('pointerleave', leave);
  return () => {
    el.removeEventListener('pointerenter', enter);
    el.removeEventListener('pointerleave', leave);
  };
}
