import { LOG_MAX, capLog } from "./personaModel";

export type LogKind = "bot" | "user" | "alert" | "error";

export interface LogLine {
  id: number;
  kind: LogKind;
  text: string;
  sessionId: string | null;
  key: string | null;
}

export interface AutoPostMemo {
  seen: ReadonlySet<string>;
  lastTick: string | null;
}

export interface ChatLogStore {
  getSnapshot: () => readonly LogLine[];
  subscribe: (fn: () => void) => () => void;
  post: (kind: LogKind, text: string, sessionId?: string, key?: string) => void;
  memo: AutoPostMemo;
  clear: () => void;
}

const NO_LINES: readonly LogLine[] = Object.freeze([]);

export function createChatLogStore(max: number = LOG_MAX): ChatLogStore {
  let lines: readonly LogLine[] = NO_LINES;
  let nextId = 1;
  const subs = new Set<() => void>();
  const store: ChatLogStore = {
    getSnapshot: () => lines,
    subscribe: (fn) => {
      subs.add(fn);
      return () => {
        subs.delete(fn);
      };
    },
    post: (kind, text, sessionId, key) => {
      const line: LogLine = { id: nextId++, kind, text, sessionId: sessionId ?? null, key: key ?? null };
      lines = capLog(lines, [line], max);
      for (const fn of [...subs]) fn();
    },
    memo: { seen: new Set(), lastTick: null },
    clear: () => {
      lines = NO_LINES;
      store.memo = { seen: new Set(), lastTick: null };
      for (const fn of [...subs]) fn();
    },
  };
  return store;
}

export const chatLog: ChatLogStore = createChatLogStore();
