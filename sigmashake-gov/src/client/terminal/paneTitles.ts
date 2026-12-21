import {
  Fragment,
  createElement,
  useEffect,
  useRef,
  useSyncExternalStore,
  type ReactElement,
} from 'react';

export const PANE_ID_MAX = 128;
export const PANE_TITLE_MAX = 200;
export const PANE_STORE_MAX = 500;

export interface PaneTitleMessage {
  readonly source: 'ssg-terminal';
  readonly type: 'pane-title';
  readonly id: string;
  readonly title: string;
  readonly frame: string;
  readonly pane?: string;
}

export type PaneTitles = ReadonlyMap<string, string>;

export const PANE_FRAME_MAX = 64;

export const PANE_FRAME_ID = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;

export function paneTitleMessage(
  id: string,
  title: string,
  frame: string = PANE_FRAME_ID,
  pane = '',
): PaneTitleMessage | null {
  if (id === '' || id.length > PANE_ID_MAX) return null;
  if (frame === '' || frame.length > PANE_FRAME_MAX) return null;
  const base = {
    source: 'ssg-terminal',
    type: 'pane-title',
    id,
    title: title.trim().slice(0, PANE_TITLE_MAX),
    frame,
  } as const;
  const paneName = pane.trim().slice(0, PANE_TITLE_MAX);
  return paneName === '' ? base : {...base, pane: paneName};
}

function stringFields(
  m: Record<string, unknown>,
): {id: string; title: string; frame: string} | null {
  const {id, title, frame} = m;
  if (typeof id !== 'string' || typeof title !== 'string' || typeof frame !== 'string') return null;
  return title.length > PANE_TITLE_MAX ? null : {id, title, frame};
}

function paneNameOf(m: Record<string, unknown>, keys: number): string | null {
  const pane = keys === 6 ? m['pane'] : '';
  return typeof pane !== 'string' || pane.length > PANE_TITLE_MAX ? null : pane;
}

export function parsePaneTitle(data: unknown): PaneTitleMessage | null {
  if (typeof data !== 'object' || data === null || Array.isArray(data)) return null;
  const m = data as Record<string, unknown>;
  const keys = Object.keys(m).length;
  if (keys !== 5 && keys !== 6) return null;
  if (m['source'] !== 'ssg-terminal' || m['type'] !== 'pane-title') return null;
  const fields = stringFields(m);
  const pane = paneNameOf(m, keys);
  if (fields === null || pane === null) return null;
  return paneTitleMessage(fields.id, fields.title, fields.frame, pane);
}

let titles: PaneTitles = new Map();
let paneNames: PaneTitles = new Map();
let currentFrame: string | null = null;
const listeners = new Set<() => void>();

export function getPaneTitles(): PaneTitles {
  return titles;
}

export function getPaneNames(): PaneTitles {
  return paneNames;
}

export function subscribePaneTitles(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

function withEntry(map: PaneTitles, id: string, value: string): PaneTitles {
  if ((map.get(id) ?? '') === value) return map;
  const copy = new Map(map);
  if (value === '') copy.delete(id);
  else copy.set(id, value);
  return copy;
}

export function setPaneTitle(id: string, title: string, pane = ''): void {
  const next = title.trim();
  if (next !== '' && !titles.has(id) && titles.size >= PANE_STORE_MAX) return;
  const nextTitles = withEntry(titles, id, next);
  const nextNames = withEntry(paneNames, id, next === '' ? '' : pane.trim());
  if (nextTitles === titles && nextNames === paneNames) return;
  titles = nextTitles;
  paneNames = nextNames;
  for (const fn of [...listeners]) fn();
}

export function clearPaneTitles(): void {
  currentFrame = null;
  if (titles.size === 0) return;
  titles = new Map();
  paneNames = new Map();
  for (const fn of [...listeners]) fn();
}

export function resetPaneTitles(): void {
  titles = new Map();
  paneNames = new Map();
  currentFrame = null;
  publishers.clear();
}

export function usePaneTitles(): PaneTitles {
  return useSyncExternalStore(subscribePaneTitles, getPaneTitles, getPaneTitles);
}

export function usePaneNames(): PaneTitles {
  return useSyncExternalStore(subscribePaneTitles, getPaneNames, getPaneNames);
}

function postToParent(message: PaneTitleMessage): void {
  try {
    if (window.parent === window) return;
    window.parent.postMessage(message, '*');
  } catch {
  }
}

interface Published {
  readonly title: string;
  readonly pane: string;
}

const publishers = new Map<string, Map<object, Published>>();

function shown(own: ReadonlyMap<object, Published>): Published {
  return [...own.values()].pop() ?? {title: '', pane: ''};
}

function repostTitles(): void {
  for (const [id, own] of publishers) {
    const {title, pane} = shown(own);
    const message = paneTitleMessage(id, title, PANE_FRAME_ID, pane);
    if (message !== null) postToParent(message);
  }
}

function watchLoad(): void {
  if (typeof document !== 'undefined' && document.readyState === 'complete') return;
  if (typeof window === 'undefined' || typeof window.addEventListener !== 'function') return;
  window.addEventListener('load', repostTitles);
}

function publish(id: string, owner: object, title: string, pane: string): void {
  const next = title.trim();
  let own = publishers.get(id);
  if (own === undefined) {
    if (next === '') return;
    own = new Map();
    publishers.set(id, own);
  }
  own.delete(owner);
  if (next !== '') own.set(owner, {title: next, pane: pane.trim()});
  else if (own.size === 0) publishers.delete(id);
  const now = shown(own);
  const message = paneTitleMessage(id, now.title, PANE_FRAME_ID, now.pane);
  if (message === null) return;
  watchLoad();
  setPaneTitle(message.id, message.title, message.pane ?? '');
  postToParent(message);
}

export function usePublishPaneTitle(sessionId: string, title: string, pane = ''): void {
  const owner = useRef({}).current;
  useEffect(() => {
    publish(sessionId, owner, title, pane);
  }, [sessionId, owner, title, pane]);
  useEffect(() => () => publish(sessionId, owner, '', ''), [sessionId, owner]);
}

export interface TitledWindow {
  readonly label: string;
  readonly panes: readonly {readonly sessionId: string; readonly title: string}[];
}

export interface SessionTitle {
  readonly label: string;
  readonly pane: string;
}

export function windowSessionTitles(windows: readonly TitledWindow[]): Map<string, SessionTitle> {
  const out = new Map<string, SessionTitle>();
  for (const w of windows) {
    for (const p of w.panes) {
      out.set(p.sessionId, {label: w.label, pane: w.panes.length > 1 ? p.title : ''});
    }
  }
  return out;
}

function SessionTitleItem(props: {id: string; name: SessionTitle}): null {
  usePublishPaneTitle(props.id, props.name.label, props.name.pane);
  return null;
}

export function PublishSessionTitles(props: {
  titles: ReadonlyMap<string, SessionTitle>;
}): ReactElement {
  return createElement(
    Fragment,
    null,
    [...props.titles].map(([id, name]) => createElement(SessionTitleItem, {key: id, id, name})),
  );
}

export function noteFrameLoad(): void {
  clearPaneTitles();
}

export function acceptPaneTitle(message: PaneTitleMessage): void {
  if (currentFrame !== message.frame) {
    clearPaneTitles();
    currentFrame = message.frame;
  }
  setPaneTitle(message.id, message.title, message.pane ?? '');
}
