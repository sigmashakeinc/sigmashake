import { useEffect, useRef, useState, type CSSProperties } from "react";
import { fetchChatFile } from "./chatApi";
import { fileFailureHint, fileName } from "./chatMedia";
import { Markdown } from "./Markdown";

export const TEXT_FILE_MAX_BYTES = 262_144;

type View =
  | { phase: "closed" }
  | { phase: "loading" }
  | { phase: "error"; status: number | null }
  | { phase: "large" }
  | { phase: "ready"; path: string; text: string };

export function TextFileCard({ sessionId, path }: { sessionId: string; path: string }) {
  const [view, setView] = useState<View>({ phase: "closed" });
  const abort = useRef<AbortController | null>(null);
  const name = fileName(path);

  useEffect(() => () => abort.current?.abort(), []);

  const close = () => {
    abort.current?.abort();
    abort.current = null;
    setView({ phase: "closed" });
  };

  const open = () => {
    const ctl = new AbortController();
    abort.current = ctl;
    setView({ phase: "loading" });
    void load(sessionId, path, ctl.signal).then((next) => {
      if (!ctl.signal.aborted) setView(next);
    });
  };

  return (
    <div data-testid="chat-text-file" style={CARD}>
      <div style={ROW}>
        <span title={path} style={CAPTION}>{name}</span>
        {view.phase === "closed" ? (
          <button type="button" style={BUTTON} onClick={open}>Open</button>
        ) : (
          <button type="button" style={BUTTON} onClick={close}>Close</button>
        )}
      </div>
      <Body view={view} />
    </div>
  );
}

async function load(sessionId: string, path: string, signal: AbortSignal): Promise<View> {
  try {
    const res = await fetchChatFile(sessionId, path, signal);
    if (res.kind === "failure") return { phase: "error", status: res.status };
    if (res.blob.size > TEXT_FILE_MAX_BYTES) return { phase: "large" };
    return { phase: "ready", path, text: await res.blob.text() };
  } catch {
    return { phase: "error", status: null };
  }
}

function Body({ view }: { view: View }) {
  if (view.phase === "closed") return null;
  if (view.phase === "loading") return <p role="status" style={HINT}>Loading</p>;
  if (view.phase === "error") return <p role="alert" style={HINT}>{errorText(view.status)}</p>;
  if (view.phase === "large") {
    return <p style={HINT}>This file is too large to show here. Use Download.</p>;
  }
  return <Content path={view.path} text={view.text} />;
}

function Content({ path, text }: { path: string; text: string }) {
  const lower = path.toLowerCase();
  if (lower.endsWith(".md") || lower.endsWith(".markdown")) return <Markdown text={text} />;
  const shown = lower.endsWith(".json") ? prettyJson(text) : text;
  return <pre style={PRE}>{shown}</pre>;
}

function prettyJson(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function errorText(status: number | null): string {
  const head = status === null ? "Could not load the file" : `Could not load the file (${status})`;
  return `${head}. ${fileFailureHint(status, "open it again")}`;
}

const CARD: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 6,
  padding: "6px 8px",
  border: "1px solid var(--ds-border-subtle)",
  borderRadius: 6,
};
const ROW: CSSProperties = { display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" };
const CAPTION: CSSProperties = { color: "var(--ds-text-muted)", fontSize: 12, overflowWrap: "anywhere" };
const HINT: CSSProperties = { color: "var(--ds-text-muted)", margin: 0 };
const PRE: CSSProperties = {
  margin: 0,
  padding: 8,
  overflow: "auto",
  maxHeight: 480,
  whiteSpace: "pre-wrap",
  background: "var(--ds-bg-canvas)",
  borderRadius: 6,
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
};
const BUTTON: CSSProperties = {
  font: "inherit",
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-strong)",
  borderRadius: 6,
  padding: "2px 10px",
  cursor: "pointer",
};
