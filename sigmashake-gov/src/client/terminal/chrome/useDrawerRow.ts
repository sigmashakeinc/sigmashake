import { useEffect, useRef, useState, type KeyboardEvent, type MutableRefObject } from "react";
import { checkWorkspaceName, nameProblemText } from "./workspaceManage";
import type { DrawerWorkspace } from "./WorkspaceDrawer";

export type RowMode = "view" | "rename" | "confirm" | "folder";

type FocusBack = "rename" | "delete" | "folder";

export interface RowRefs {
  input: MutableRefObject<HTMLInputElement | null>;
  rename: MutableRefObject<HTMLButtonElement | null>;
  folder: MutableRefObject<HTMLButtonElement | null>;
  delete: MutableRefObject<HTMLButtonElement | null>;
  keep: MutableRefObject<HTMLButtonElement | null>;
}

export interface RowCore {
  mode: RowMode;
  setMode: (mode: RowMode) => void;
  draft: string;
  setDraft: (draft: string) => void;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  problem: string | null;
  setProblem: (problem: string | null) => void;
  refs: RowRefs;
  stop: (back: FocusBack) => void;
}

function focusForMode(mode: RowMode, refs: RowRefs, back: MutableRefObject<FocusBack | null>): void {
  if (mode === "rename") {
    refs.input.current?.focus();
    refs.input.current?.select();
  } else if (mode === "confirm") {
    refs.keep.current?.focus();
  } else {
    if (back.current !== null) refs[back.current].current?.focus();
    back.current = null;
  }
}

export function useRowCore(ws: DrawerWorkspace): RowCore {
  const [mode, setMode] = useState<RowMode>("view");
  const [draft, setDraft] = useState(ws.name);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const [refs] = useState<RowRefs>(() => ({
    input: { current: null },
    rename: { current: null },
    folder: { current: null },
    delete: { current: null },
    keep: { current: null },
  }));
  const back = useRef<FocusBack | null>(null);

  useEffect(() => {
    focusForMode(mode, refs, back);
  }, [mode, refs]);

  function stop(next: FocusBack) {
    back.current = next;
    setProblem(null);
    setMode("view");
  }

  return { mode, setMode, draft, setDraft, busy, setBusy, problem, setProblem, refs, stop };
}

function idle(busy: boolean, run: () => void): () => void {
  return () => {
    if (!busy) run();
  };
}

async function withBusy<T>(setBusy: (busy: boolean) => void, request: () => Promise<T>): Promise<T> {
  setBusy(true);
  try {
    return await request();
  } finally {
    setBusy(false);
  }
}

export function useRowLoad(
  core: RowCore,
  onLoad: (wsId: string) => Promise<string | null>,
): (wsId: string) => Promise<void> {
  const { setProblem } = core;
  return async (wsId) => {
    setProblem(null);
    const message = await onLoad(wsId);
    if (message !== null) setProblem(message);
  };
}

const RENAME_KEY = new Map<string, "save" | "cancel">([
  ["Enter", "save"],
  ["Escape", "cancel"],
]);

export interface RowRename {
  begin: () => void;
  save: () => Promise<void>;
  cancel: () => void;
  onKeyDown: (e: KeyboardEvent<HTMLInputElement>) => void;
}

export function useRowRename(
  ws: DrawerWorkspace,
  core: RowCore,
  onRename: (ws: DrawerWorkspace, raw: string) => Promise<string | null>,
): RowRename {
  const { busy, draft, setDraft, setBusy, setProblem, setMode, refs, stop } = core;

  function begin() {
    setDraft(ws.name);
    setProblem(null);
    setMode("rename");
  }

  const cancel = idle(busy, () => {
    setDraft(ws.name);
    stop("rename");
  });

  async function save() {
    if (busy) return;
    const check = checkWorkspaceName(draft);
    if (!check.ok) {
      setProblem(nameProblemText(check.reason));
      return;
    }
    const message = await withBusy(setBusy, () => onRename(ws, draft));
    if (message === null) {
      stop("rename");
      return;
    }
    setProblem(message);
    refs.input.current?.focus();
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    const action = RENAME_KEY.get(e.key);
    if (action === undefined) return;
    e.preventDefault();
    if (action === "save") {
      void save();
      return;
    }
    e.stopPropagation();
    cancel();
  }

  return { begin, save, cancel, onKeyDown };
}

export interface RowDelete {
  begin: () => void;
  confirm: () => Promise<void>;
  keep: () => void;
  onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => void;
}

export function useRowDelete(
  ws: DrawerWorkspace,
  core: RowCore,
  onDelete: (ws: DrawerWorkspace) => Promise<string | null>,
): RowDelete {
  const { busy, setBusy, setProblem, setMode, stop } = core;

  function begin() {
    setProblem(null);
    setMode("confirm");
  }

  const keep = idle(busy, () => stop("delete"));

  async function confirm() {
    if (busy) return;
    const message = await withBusy(setBusy, () => onDelete(ws));
    if (message === null) return;
    stop("delete");
    setProblem(message);
  }

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "Escape") return;
    e.preventDefault();
    e.stopPropagation();
    keep();
  }

  return { begin, confirm, keep, onKeyDown };
}
