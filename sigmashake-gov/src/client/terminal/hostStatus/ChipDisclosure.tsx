import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import {createPortal} from 'react-dom';
import './hostStatus.css';
import {claimOpenPanel, releaseOpenPanel} from './openPanel';

const GAP_PX = 6;
const EDGE_PX = 8;

interface Anchor {
  right: number;
  bottom: number;
}

interface ElementRef {
  readonly current: HTMLElement | null;
}

function finiteOr(n: number, fallback: number): number {
  return Number.isFinite(n) ? n : fallback;
}

export function anchorAbove(
  rect: {top: number; right: number},
  viewport: {width: number; height: number},
): Anchor {
  return {
    right: Math.max(EDGE_PX, viewport.width - rect.right),
    bottom: Math.max(EDGE_PX, viewport.height - rect.top + GAP_PX),
  };
}

function anchorFor(el: HTMLElement | null): Anchor | null {
  if (el === null) return null;
  const rect = el.getBoundingClientRect();
  return anchorAbove(
    {top: finiteOr(rect.top, 0), right: finiteOr(rect.right, 0)},
    {
      width: finiteOr(window.innerWidth, 0),
      height: finiteOr(window.innerHeight, 0),
    },
  );
}

function isInside(target: EventTarget | null, nodes: ReadonlyArray<Node | null>): boolean {
  if (!(target instanceof Node)) return false;
  return nodes.some(n => n !== null && n.contains(target));
}

function useAnchorAbove(buttonRef: ElementRef, open: boolean): Anchor | null {
  const [anchor, setAnchor] = useState<Anchor | null>(null);
  const place = useCallback(() => setAnchor(anchorFor(buttonRef.current)), [buttonRef]);

  useLayoutEffect(() => {
    if (open) place();
  }, [open, place]);

  useEffect(() => {
    if (!open) return;
    window.addEventListener('resize', place);
    return () => window.removeEventListener('resize', place);
  }, [open, place]);

  return anchor;
}

function outsidePressHandler(close: () => void, nodes: () => ReadonlyArray<Node | null>): (e: Event) => void {
  return e => {
    if (!isInside(e.target, nodes())) close();
  };
}

function closeOnEscape(
  e: ReactKeyboardEvent<HTMLElement>,
  open: boolean,
  close: () => void,
  button: HTMLElement | null,
): void {
  if (e.key !== 'Escape' || !open) return;
  e.preventDefault();
  e.stopPropagation();
  close();
  button?.focus();
}

function usePanelDismissal(open: boolean, close: () => void, buttonRef: ElementRef, panelRef: ElementRef): void {
  useLayoutEffect(() => {
    if (open) panelRef.current?.focus();
  }, [open, panelRef]);

  useEffect(() => {
    if (!open) return;
    claimOpenPanel(close);
    return () => releaseOpenPanel(close);
  }, [open, close]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = outsidePressHandler(close, () => [buttonRef.current, panelRef.current]);
    document.addEventListener('pointerdown', onPointerDown);
    return () => document.removeEventListener('pointerdown', onPointerDown);
  }, [open, close, buttonRef, panelRef]);
}

export function ChipDisclosure(props: {
  metric: string;
  className?: string;
  level: string;
  aria: string;
  title: string;
  panelLabel: string;
  chip: ReactNode;
  children: ReactNode;
}): ReactElement {
  const [open, setOpen] = useState(false);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const panelId = useId();
  const close = useCallback(() => setOpen(false), []);
  const anchor = useAnchorAbove(buttonRef, open);
  usePanelDismissal(open, close, buttonRef, panelRef);

  const panel = open ? (
    <div
      ref={panelRef}
      id={panelId}
      role="region"
      aria-label={props.panelLabel}
      tabIndex={-1}
      className="hs-panel"
      style={anchor === null ? undefined : {...anchor}}
      onKeyDown={e => closeOnEscape(e, open, close, buttonRef.current)}
    >
      {props.children}
    </div>
  ) : null;

  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={`ghostmux-header-chip ghostmux-header-chip--interactive host-status-chip hs-chip-button${props.className === undefined ? '' : ` ${props.className}`}`}
        data-metric={props.metric}
        data-level={props.level}
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        aria-label={props.aria}
        title={props.title}
        onClick={() => setOpen(o => !o)}
        onKeyDown={e => closeOnEscape(e, open, close, buttonRef.current)}
      >
        {props.chip}
      </button>
      {panel !== null && typeof document !== 'undefined'
        ? createPortal(panel, document.body)
        : null}
    </>
  );
}
