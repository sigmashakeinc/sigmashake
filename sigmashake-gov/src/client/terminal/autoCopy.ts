import {csrfHeaders} from "../lib/csrf";

export interface AutoCopyTerminal {
  hasSelection(): boolean;
  getSelection?(): string;
  writeln(text: string): void;
}

export type HostCopy = (text: string) => Promise<boolean>;

export const AUTO_COPY_UNAVAILABLE_MESSAGE =
  "Auto-copy unavailable; right-click the selection and choose Copy.";

function writeUnavailable(term: AutoCopyTerminal): void {
  term.writeln(
    `\r\n\x1b[33m[SigmaShake Terminal] ${AUTO_COPY_UNAVAILABLE_MESSAGE}\x1b[0m`,
  );
}

export function handleAutoCopySelectionChange(
  term: AutoCopyTerminal,
  execCommand: () => boolean,
  hostCopy?: HostCopy,
): Promise<void> | undefined {
  if (!term.hasSelection()) return undefined;
  if (execCommand()) return undefined;
  const text = term.getSelection?.() ?? "";
  if (hostCopy === undefined || text === "") {
    writeUnavailable(term);
    return undefined;
  }
  let pending: Promise<boolean>;
  try {
    pending = hostCopy(text);
  } catch {
    pending = Promise.resolve(false);
  }
  return pending
    .catch(() => false)
    .then((copied) => {
      if (!copied) writeUnavailable(term);
    });
}

export const HOST_CLIPBOARD_PATH = "/api/terminal/clipboard";

export interface HostCopyRequest {
  method: "POST";
  headers: Record<string, string>;
  body: string;
  signal: AbortSignal;
}

export const HOST_COPY_TIMEOUT_MS = 5000;

export interface HostCopyDeps {
  fetch(url: string, init: HostCopyRequest): Promise<{status: number}>;
  headers(): Record<string, string>;
}

export function createHostCopy(deps: HostCopyDeps): HostCopy {
  return async (text) => {
    try {
      const response = await deps.fetch(HOST_CLIPBOARD_PATH, {
        method: "POST",
        headers: {"Content-Type": "application/json", ...deps.headers()},
        body: JSON.stringify({text}),
        signal: AbortSignal.timeout(HOST_COPY_TIMEOUT_MS),
      });
      return response.status === 200;
    } catch {
      return false;
    }
  };
}

export const hostCopy: HostCopy = createHostCopy({
  fetch: (url, init) => fetch(url, init),
  headers: csrfHeaders,
});

function nonBlankRange(lines: readonly string[]): [number, number] {
  let first = 0;
  let last = lines.length - 1;
  while (first <= last && (lines[first] ?? "") === "") first++;
  while (last >= first && (lines[last] ?? "") === "") last--;
  return [first, last];
}

export function joinWrappedLines(text: string, cols: number): string {
  const lines = text.split(/\r?\n/).map((line) => line.trimEnd());
  const [first, last] = nonBlankRange(lines);
  let out = "";
  for (let i = first; i <= last; i++) {
    const line = lines[i] ?? "";
    if (i === first) {
      out = line;
      continue;
    }
    const prev = lines[i - 1] ?? "";
    out += (prev.length >= cols - 1 ? "" : " ") + line.trimStart();
  }
  return out;
}

export interface CopyEventDocument {
  addEventListener(type: "copy", listener: (e: ClipboardEvent) => void, capture: boolean): void;
  removeEventListener(type: "copy", listener: (e: ClipboardEvent) => void, capture: boolean): void;
  execCommand(command: "copy"): boolean;
}

export function copyTextViaCopyEvent(text: string, doc: CopyEventDocument): boolean {
  const listener = (e: ClipboardEvent): void => {
    e.clipboardData?.setData("text/plain", text);
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  doc.addEventListener("copy", listener, true);
  try {
    return doc.execCommand("copy");
  } finally {
    doc.removeEventListener("copy", listener, true);
  }
}
