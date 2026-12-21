import {useSyncExternalStore} from 'react';

const CHANNEL_NAME = 'ssg-dashboard-tabs';
const HEARTBEAT_MS = 2_000;
const TIMEOUT_MS = 6_000;
const HIDDEN_TIMEOUT_MS = 75_000;

type TabMessage = {
  type: 'join' | 'heartbeat' | 'leave';
  id: string;
  hidden?: boolean;
};

type TabMessageEvent = {data: TabMessage};
type TabMessageListener = (evt: TabMessageEvent) => void;

interface BroadcastChannelLike {
  postMessage(message: TabMessage): void;
  addEventListener(type: 'message', listener: TabMessageListener): void;
  removeEventListener(type: 'message', listener: TabMessageListener): void;
  close(): void;
}

interface VisibilityTarget {
  addEventListener(type: 'visibilitychange', listener: () => void): void;
  removeEventListener(type: 'visibilitychange', listener: () => void): void;
}

interface TabGuardEnv {
  makeChannel(name: string): BroadcastChannelLike | null;
  setInterval(handler: () => void, timeout: number): unknown;
  clearInterval(handle: unknown): void;
  now(): number;
  makeId(): string;
  isHidden(): boolean;
  window?: Pick<Window, 'addEventListener' | 'removeEventListener'>;
  document?: VisibilityTarget;
}

export interface PeerSeen {
  at: number;
  hidden: boolean;
}

export function isPeerExpired(peer: PeerSeen, now: number): boolean {
  const limit = peer.hidden ? HIDDEN_TIMEOUT_MS : TIMEOUT_MS;
  return now - peer.at > limit;
}

function makeId() {
  return `tab-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
}

export interface TabGuardState {
  otherTabCount: number;
  isLeader: boolean;
}

const INITIAL_STATE: TabGuardState = Object.freeze({
  otherTabCount: 0,
  isLeader: true,
});

function defaultMakeChannel(name: string): BroadcastChannelLike | null {
  if (typeof BroadcastChannel === 'undefined') return null;
  const channel = new BroadcastChannel(name);
  return {
    postMessage(message) {
      channel.postMessage(message);
    },
    addEventListener(type, listener) {
      channel.addEventListener(type, listener as unknown as EventListener);
    },
    removeEventListener(type, listener) {
      channel.removeEventListener(type, listener as unknown as EventListener);
    },
    close() {
      channel.close();
    },
  };
}

function defaultEnv(): TabGuardEnv {
  const env: TabGuardEnv = {
    makeChannel: defaultMakeChannel,
    setInterval: (handler, timeout) => setInterval(handler, timeout),
    clearInterval: handle =>
      clearInterval(handle as ReturnType<typeof setInterval>),
    now: () => Date.now(),
    makeId,
    isHidden: () =>
      typeof document !== 'undefined' && document.visibilityState === 'hidden',
  };
  if (typeof window !== 'undefined') env.window = window;
  if (typeof document !== 'undefined') env.document = document;
  return env;
}

interface TabGuardCore {
  env: TabGuardEnv;
  myId: string;
  state: TabGuardState;
  listeners: Set<() => void>;
  knownTabs: Map<string, PeerSeen>;
  channel: BroadcastChannelLike | null;
  heartbeat: unknown;
  subscribers: number;
  onMessage: TabMessageListener;
  onUnload: () => void;
  onVisibility: () => void;
}

function emit(core: TabGuardCore, next: TabGuardState) {
  if (
    core.state.otherTabCount === next.otherTabCount &&
    core.state.isLeader === next.isLeader
  ) {
    return;
  }
  core.state = next;
  for (const listener of core.listeners) listener();
}

function post(core: TabGuardCore, type: TabMessage['type']) {
  core.channel?.postMessage({type, id: core.myId, hidden: core.env.isHidden()});
}

function recount(core: TabGuardCore) {
  const now = core.env.now();
  for (const [id, peer] of core.knownTabs.entries()) {
    if (isPeerExpired(peer, now)) core.knownTabs.delete(id);
  }
  const allIds = [...core.knownTabs.keys(), core.myId].sort();
  emit(core, {
    otherTabCount: core.knownTabs.size,
    isLeader: allIds[0] === core.myId,
  });
}

function handleMessage(core: TabGuardCore, evt: TabMessageEvent) {
  const msg = evt.data;
  if (!msg || msg.id === core.myId) return;

  if (msg.type === 'leave') {
    core.knownTabs.delete(msg.id);
  } else {
    core.knownTabs.set(msg.id, {
      at: core.env.now(),
      hidden: msg.hidden === true,
    });
    if (msg.type === 'join') {
      post(core, 'heartbeat');
    }
  }
  recount(core);
}

function startGuard(core: TabGuardCore) {
  if (core.channel !== null) return;
  core.channel = core.env.makeChannel(CHANNEL_NAME);
  if (core.channel === null) {
    emit(core, INITIAL_STATE);
    return;
  }
  core.channel.addEventListener('message', core.onMessage);
  core.env.window?.addEventListener('beforeunload', core.onUnload);
  core.env.document?.addEventListener('visibilitychange', core.onVisibility);
  post(core, 'join');
  core.heartbeat = core.env.setInterval(() => {
    post(core, 'heartbeat');
    recount(core);
  }, HEARTBEAT_MS);
  recount(core);
}

function stopGuard(core: TabGuardCore) {
  if (core.channel === null) return;
  post(core, 'leave');
  if (core.heartbeat !== null) {
    core.env.clearInterval(core.heartbeat);
    core.heartbeat = null;
  }
  core.env.window?.removeEventListener('beforeunload', core.onUnload);
  core.env.document?.removeEventListener('visibilitychange', core.onVisibility);
  core.channel.removeEventListener('message', core.onMessage);
  core.channel.close();
  core.channel = null;
  core.knownTabs.clear();
  emit(core, INITIAL_STATE);
}

function subscribeGuard(core: TabGuardCore, listener: () => void) {
  core.listeners.add(listener);
  core.subscribers += 1;
  if (core.subscribers === 1) startGuard(core);
  return () => {
    if (!core.listeners.delete(listener)) return;
    core.subscribers = Math.max(0, core.subscribers - 1);
    if (core.subscribers === 0) stopGuard(core);
  };
}

export function createTabGuardStore(env: TabGuardEnv = defaultEnv()) {
  const core: TabGuardCore = {
    env,
    myId: env.makeId(),
    state: INITIAL_STATE,
    listeners: new Set<() => void>(),
    knownTabs: new Map<string, PeerSeen>(),
    channel: null,
    heartbeat: null,
    subscribers: 0,
    onMessage: evt => handleMessage(core, evt),
    onUnload: () => post(core, 'leave'),
    onVisibility: () => post(core, 'heartbeat'),
  };

  return {
    subscribe(listener: () => void) {
      return subscribeGuard(core, listener);
    },
    getSnapshot() {
      return core.state;
    },
    getServerSnapshot() {
      return INITIAL_STATE;
    },
  };
}

const tabGuardStore = createTabGuardStore();

export function useTabGuard(): TabGuardState {
  return useSyncExternalStore(
    tabGuardStore.subscribe,
    tabGuardStore.getSnapshot,
    tabGuardStore.getServerSnapshot,
  );
}
