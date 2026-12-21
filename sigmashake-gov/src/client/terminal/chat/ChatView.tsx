import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
  type ClipboardEvent,
  type CSSProperties,
  type DragEvent,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
  type UIEvent,
} from "react";
import { after } from "../../lib/timers";
import type { ApiResult } from "../apiResult";
import { appendToDraft, filesFromDataTransfer } from "./attachments";
import { takeInputFiles, useAgentActions, useAttachments, type Attachments } from "./chatActions";
import {
  fetchChat,
  type ChatBlock,
  type ChatMessage,
  type ChatPage,
  type ChatPending,
} from "./chatApi";
import { PromptBar } from "./PromptBar";
import { extractFileRefs, fileFailureHint, fileName, isTextFile, type FileRef, type MediaKind } from "./chatMedia";
import { LoopbackRows, ZoomableImage, type OpenPreview } from "./ChatExtras";
import { DiffBlock } from "./DiffBlock";
import { Markdown } from "./Markdown";
import { TextFileCard } from "./TextFileCard";
import { useFileBlobUrl, type FileBlobState } from "./useFileBlobUrl";
import { useMintedPreview } from "./useMintedPreview";
import type { SessionState } from "../sessionState";

const POLL_MS = 10_000;
const NEAR_BOTTOM_PX = 48;
const TOOL_SUMMARY_MAX = 120;
export const MAX_CHAT_MESSAGES = 500;
const NO_TRANSCRIPT =
  "No chat transcript for this pane. Chat view shows Claude Code sessions. Switch to Terminal to use this pane.";

export function mergeMessages(prev: ChatMessage[], page: ChatMessage[], reset: boolean): ChatMessage[] {
  let next: ChatMessage[];
  if (reset) {
    next = page;
  } else {
    const have = new Set(prev.map((m) => m.id));
    const fresh = page.filter((m) => !have.has(m.id));
    if (fresh.length === 0) return prev;
    next = [...prev, ...fresh];
  }
  return next.length > MAX_CHAT_MESSAGES ? next.slice(next.length - MAX_CHAT_MESSAGES) : next;
}

export function isSendKey(key: string, shiftKey: boolean, composing: boolean): boolean {
  return key === "Enter" && !shiftKey && !composing;
}

export interface ChatViewProps {
  sessionId: string;
  active: boolean;
  onSend: (text: string) => Promise<boolean>;
  refreshKey?: number;
  sessionState?: SessionState | undefined;
  onSendKeys?: ((keys: string) => boolean) | undefined;
  onOpenPreview?: ((url: string) => void) | undefined;
}

interface Position {
  cursor: number;
  tid: string | undefined;
}

interface Poller {
  refetch: () => void;
  stop: () => void;
}

function isReset(page: ChatPage, pos: Position): boolean {
  const switched = page.tid !== undefined && pos.tid !== undefined && page.tid !== pos.tid;
  const legacyReset = page.tid === undefined && page.offset < pos.cursor;
  return page.reset || switched || legacyReset;
}

function advance(pos: Position, page: ChatPage): boolean {
  const reset = isReset(page, pos);
  if (page.tid !== undefined) pos.tid = page.tid;
  pos.cursor = page.offset;
  return reset;
}

function startPoller(sessionId: string, pos: Position, onResult: (res: ApiResult<ChatPage>) => void): Poller {
  let stopped = false;
  let ctrl: AbortController | null = null;
  let cancelTimer: (() => void) | null = null;
  let inFlight = false;
  let again = false;
  const tick = async (): Promise<void> => {
    if (inFlight) {
      again = true;
      return;
    }
    inFlight = true;
    cancelTimer?.();
    cancelTimer = null;
    const attempt = new AbortController();
    ctrl = attempt;
    const res = await fetchChat(sessionId, pos.cursor, attempt.signal);
    inFlight = false;
    if (stopped || (res.kind === "transport" && res.reason === "abort")) return;
    onResult(res);
    if (again) {
      again = false;
      void tick();
      return;
    }
    cancelTimer = after(POLL_MS, () => void tick());
  };
  void tick();
  return {
    refetch: () => void tick(),
    stop: () => {
      stopped = true;
      ctrl?.abort();
      cancelTimer?.();
    },
  };
}

function useChatFeed(sessionId: string, active: boolean, refreshKey: number) {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [transcript, setTranscript] = useState<boolean | null>(null);
  const [failing, setFailing] = useState(false);
  const [pending, setPending] = useState<ChatPending | undefined>(undefined);
  const pos = useRef<Position>({ cursor: 0, tid: undefined });
  const current = useRef<() => void>(() => {});
  const refetch = useCallback(() => current.current(), []);
  const readCursor = useCallback(() => pos.current.cursor, []);

  useEffect(() => {
    pos.current.cursor = 0;
    pos.current.tid = undefined;
    setMessages([]);
    setTranscript(null);
    setPending(undefined);
  }, [sessionId]);

  useEffect(() => {
    if (!active) {
      setPending(undefined);
      return;
    }
    const applyPage = (page: ChatPage): void => {
      setFailing(false);
      setTranscript(page.transcript);
      setPending(page.pending);
      const reset = advance(pos.current, page);
      if (reset || page.messages.length > 0) setMessages((prev) => mergeMessages(prev, page.messages, reset));
    };
    const poller = startPoller(sessionId, pos.current, (res) => {
      if (res.kind === "success") applyPage(res.data);
      else setFailing(true);
    });
    current.current = poller.refetch;
    return () => {
      current.current = () => {};
      poller.stop();
    };
  }, [sessionId, active]);

  useEffect(() => {
    if (refreshKey > 0) refetch();
  }, [refreshKey, refetch]);

  return { messages, transcript, failing, pending, refetch, readCursor };
}

async function trySend(onSend: (text: string) => Promise<boolean>, text: string): Promise<boolean> {
  try {
    return await onSend(text);
  } catch {
    return false;
  }
}

function useComposer(onSend: (text: string) => Promise<boolean>, refetch: () => void) {
  const [draft, setDraft] = useState("");
  const [notSent, setNotSent] = useState(false);
  const [sent, setSent] = useState(0);
  const sending = useRef(false);
  const edit = (value: string): void => {
    setDraft(value);
    setNotSent(false);
  };
  const append = useCallback((inserted: string): void => {
    setDraft((d) => appendToDraft(d, inserted));
    setNotSent(false);
  }, []);
  const send = async (text: string): Promise<void> => {
    const trimmed = text.trim();
    if (trimmed === "" || sending.current) return;
    sending.current = true;
    const ok = await trySend(onSend, trimmed);
    sending.current = false;
    if (!ok) {
      setNotSent(true);
      return;
    }
    refetch();
    setNotSent(false);
    setSent((n) => n + 1);
    setDraft((d) => (d === text ? "" : d));
  };
  return { draft, notSent, edit, send, append, sent };
}

export function ChatView(props: ChatViewProps) {
  const { sessionId, active, onSend, refreshKey = 0, sessionState, onSendKeys, onOpenPreview } = props;
  const { messages, transcript, failing, pending, refetch, readCursor } = useChatFeed(sessionId, active, refreshKey);
  const { draft, notSent, edit, send, append, sent } = useComposer(onSend, refetch);
  const actions = useAgentActions({ sessionId, active, pending, onSendKeys, readCursor, refetch });
  const attachments = useAttachments(sessionId, append, sent);
  return (
    <div style={ROOT}>
      <MessageList sessionId={sessionId} messages={messages} transcript={transcript} onOpenPreview={onOpenPreview} />
      {failing ? <p role="status" style={HINT}>Connection lost. A new try starts soon.</p> : null}
      {notSent ? <p role="alert" style={HINT}>Not sent: terminal not connected</p> : null}
      <PromptBar
        pending={pending}
        sessionState={sessionState}
        notice={actions.notice}
        onAnswer={actions.onAnswer}
        onInterrupt={actions.onInterrupt}
      />
      <Composer draft={draft} onEdit={edit} onSend={send} attachments={attachments} />
    </div>
  );
}

function listBody(
  sessionId: string,
  messages: ChatMessage[],
  transcript: boolean | null,
  onOpenPreview: OpenPreview,
): ReactNode {
  if (transcript === false) return <p style={HINT}>{NO_TRANSCRIPT}</p>;
  if (messages.length === 0) return <p style={HINT}>No messages yet.</p>;
  return messages.map((m) => (
    <MessageRow key={m.id} sessionId={sessionId} message={m} onOpenPreview={onOpenPreview} />
  ));
}

function MessageList({
  sessionId,
  messages,
  transcript,
  onOpenPreview,
}: {
  sessionId: string;
  messages: ChatMessage[];
  transcript: boolean | null;
  onOpenPreview: OpenPreview;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const nearBottom = useRef(true);
  useLayoutEffect(() => {
    const el = listRef.current;
    if (el !== null && nearBottom.current) el.scrollTop = el.scrollHeight;
  }, [messages]);
  const onScroll = (e: UIEvent<HTMLDivElement>): void => {
    const el = e.currentTarget;
    nearBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM_PX;
  };
  return (
    <div ref={listRef} role="log" aria-live="polite" aria-label="Chat messages" onScroll={onScroll} style={LIST}>
      {listBody(sessionId, messages, transcript, onOpenPreview)}
    </div>
  );
}

function Composer({
  draft,
  onEdit,
  onSend,
  attachments,
}: {
  draft: string;
  onEdit: (value: string) => void;
  onSend: (text: string) => Promise<void>;
  attachments: Attachments;
}) {
  const { uploading, errors, attach } = attachments;
  const submit = (text: string): void => {
    if (!uploading) void onSend(text);
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (!isSendKey(e.key, e.shiftKey, e.nativeEvent?.isComposing === true)) return;
    e.preventDefault();
    submit(e.currentTarget.value);
  };
  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement>): void => {
    const files = filesFromDataTransfer(e.clipboardData);
    if (files.length === 0) return;
    e.preventDefault();
    attach(files);
  };
  const onDrop = (e: DragEvent<HTMLDivElement>): void => {
    const files = filesFromDataTransfer(e.dataTransfer);
    if (files.length === 0) return;
    e.preventDefault();
    attach(files);
  };
  return (
    <>
      {uploading ? <p role="status" style={ATTACH_NOTE}>Upload in progress.</p> : null}
      {errors.length > 0 ? <AttachErrors errors={errors} /> : null}
      <div style={COMPOSER} onDragOver={(e) => e.preventDefault()} onDrop={onDrop}>
        <textarea
          aria-label="Message to Claude"
          placeholder="Message Claude"
          rows={2}
          value={draft}
          onChange={(e) => onEdit(e.target.value)}
          onKeyDown={onKeyDown}
          onPaste={onPaste}
          style={INPUT}
        />
        <AttachButton onFiles={attach} />
        <button
          type="button"
          className="ss-btn ss-btn--sm ss-btn--primary"
          aria-label="Send message"
          disabled={draft.trim() === "" || uploading}
          onClick={() => submit(draft)}
        >
          Send
        </button>
      </div>
    </>
  );
}

function AttachErrors({ errors }: { errors: string[] }): ReactElement {
  return (
    <div role="alert" data-testid="chat-attach-errors" style={ATTACH_NOTE}>
      {errors.map((text, i) => (
        <p key={`${i}:${text}`} style={HINT}>
          {text}
        </p>
      ))}
    </div>
  );
}

function AttachButton({ onFiles }: { onFiles: (files: File[]) => void }): ReactElement {
  const inputRef = useRef<HTMLInputElement>(null);
  const onPick = (e: ChangeEvent<HTMLInputElement>): void => onFiles(takeInputFiles(e.currentTarget));
  return (
    <>
      <button
        type="button"
        className="ss-btn ss-btn--sm ss-btn--secondary"
        aria-label="Attach a file"
        onClick={() => inputRef.current?.click?.()}
      >
        Attach
      </button>
      <input ref={inputRef} type="file" multiple tabIndex={-1} aria-hidden="true" style={HIDDEN} onChange={onPick} />
    </>
  );
}

function refsInBlocks(blocks: ChatBlock[]): FileRef[] {
  const texts = blocks.flatMap((b): string[] => {
    if (b.kind === "text" || b.kind === "tool_result") return [b.text];
    if (b.kind === "tool") return [b.summary];
    return [];
  });
  const seen = new Map<string, FileRef>();
  for (const t of texts) {
    for (const ref of extractFileRefs(t)) if (!seen.has(ref.path)) seen.set(ref.path, ref);
  }
  return [...seen.values()];
}

const MessageRow = memo(function MessageRow({
  sessionId,
  message,
  onOpenPreview,
}: {
  sessionId: string;
  message: ChatMessage;
  onOpenPreview: OpenPreview;
}) {
  const user = message.role === "user";
  const refs = refsInBlocks(message.blocks);
  return (
    <div
      data-role={message.role}
      style={{
        ...ROW,
        alignSelf: user ? "flex-end" : "flex-start",
        background: user ? "var(--ds-bg-subtle)" : "var(--ds-bg-surface)",
      }}
    >
      <span style={CAPTION}>{user ? "You" : "Claude"}</span>
      {message.blocks.map((b, i) => (
        <BlockView key={`${message.id}:${i}`} block={b} user={user} onOpenPreview={onOpenPreview} />
      ))}
      {refs.map((ref) =>
        message.files?.[ref.path] === false ? (
          <OutsideFile key={ref.path} path={ref.path} />
        ) : (
          <MediaCard key={ref.path} sessionId={sessionId} file={ref} />
        ),
      )}
    </div>
  );
});

function BlockView({
  block,
  user,
  onOpenPreview,
}: {
  block: ChatBlock;
  user: boolean;
  onOpenPreview: OpenPreview;
}): ReactNode {
  switch (block.kind) {
    case "text":
      return <TextBlockView text={block.text} user={user} onOpenPreview={onOpenPreview} />;
    case "tool":
      return <ToolBlock name={block.name} summary={block.summary} />;
    case "tool_result":
      return <ToolResultBlock text={block.text} isError={block.isError} />;
    case "image":
      return <ZoomableImage src={`data:${block.mediaType};base64,${block.data}`} alt="Image from chat" imgStyle={IMG} />;
    case "diff":
      return <DiffBlock path={block.path} oldText={block.oldText} newText={block.newText} truncated={block.truncated} />;
  }
}

function TextBlockView({ text, user, onOpenPreview }: { text: string; user: boolean; onOpenPreview: OpenPreview }) {
  return (
    <>
      {user ? <TextBlock text={text} /> : <Markdown text={text} />}
      <LoopbackRows text={text} onOpenPreview={onOpenPreview} />
    </>
  );
}

function ToolBlock({ name, summary }: { name: string; summary: string }) {
  const long = summary.length > TOOL_SUMMARY_MAX;
  const label = long ? summary.slice(0, TOOL_SUMMARY_MAX) + "…" : summary;
  return (
    <details style={TOOL}>
      <summary style={SUMMARY}>
        ▸ {name} — {label}
      </summary>
      {long ? <pre style={CODE}>{summary}</pre> : null}
    </details>
  );
}

function ToolResultBlock({ text, isError }: { text: string; isError: boolean }) {
  return (
    <details style={{ ...RESULT, border: isError ? "1px solid var(--ss-danger)" : RESULT.border }}>
      <summary style={SUMMARY}>{isError ? "Tool error" : "Tool result"}</summary>
      <pre style={CODE}>{text}</pre>
    </details>
  );
}

function TextBlock({ text }: { text: string }) {
  const parts = text.split("```");
  return (
    <>
      {parts.map((part, i) => {
        if (i % 2 === 1) {
          const code = part.replace(/^[\w+.-]*\n/, "");
          return (
            <pre key={i} style={CODE}>
              <code>{code}</code>
            </pre>
          );
        }
        return part.length === 0 ? null : (
          <div key={i} style={{ whiteSpace: "pre-wrap" }}>
            {part}
          </div>
        );
      })}
    </>
  );
}

interface CardViewProps {
  name: string;
  url: string | null;
  open: boolean;
  setOpen: (open: boolean) => void;
}

function OutsideFile({ path }: { path: string }) {
  return (
    <div style={CARD} data-testid="chat-outside-file">
      <span style={CAPTION}>{path}</span>
      <span style={HINT}>{OUTSIDE_HINT}</span>
    </div>
  );
}

function MediaCard({ sessionId, file }: { sessionId: string; file: FileRef }) {
  const { kind } = file;
  if (kind === "html") return <HtmlMediaCard sessionId={sessionId} file={file} />;
  const blob = <BlobMediaCard sessionId={sessionId} file={file} kind={kind} />;
  if (kind !== "file" || !isTextFile(file.path)) return blob;
  return (
    <>
      <TextFileCard sessionId={sessionId} path={file.path} />
      {blob}
    </>
  );
}

function HtmlMediaCard({ sessionId, file }: { sessionId: string; file: FileRef }) {
  const [open, setOpen] = useState(false);
  const [reloads, setReloads] = useState(0);
  if (!open) return <HtmlOpenCard name={fileName(file.path)} setOpen={setOpen} />;
  return (
    <HtmlLivePreview
      key={reloads}
      sessionId={sessionId}
      file={file}
      setOpen={setOpen}
      onReload={() => setReloads((n) => n + 1)}
    />
  );
}

function HtmlLivePreview({
  sessionId,
  file,
  setOpen,
  onReload,
}: {
  sessionId: string;
  file: FileRef;
  setOpen: (open: boolean) => void;
  onReload: () => void;
}) {
  const name = fileName(file.path);
  const mint = useMintedPreview(sessionId, file.path, true);
  const failed = mint.phase === "failed";
  const { state: blob, retry } = useFileBlobUrl(sessionId, file.path, failed);
  if (mint.phase === "ready") {
    return (
      <HtmlFrame name={name} setOpen={setOpen} src={mint.url} sandbox="allow-scripts" hint={LIVE_HINT} onReload={onReload} />
    );
  }
  if (!failed) return <Loading name={name} />;
  if (blob.phase === "error") return <CardError name={name} status={blob.status} retry={retry} />;
  if (blob.phase !== "ready") return <Loading name={name} />;
  return (
    <HtmlFrame
      name={name}
      setOpen={setOpen}
      src={blob.url}
      sandbox=""
      hint={fallbackHint(mint.status)}
      onReload={onReload}
    />
  );
}

function fallbackHint(status: number | null): string {
  return `Live preview failed (${status === null ? "network error" : status}). This copy runs without scripts.`;
}

function BlobMediaCard({ sessionId, file, kind }: { sessionId: string; file: FileRef; kind: Exclude<MediaKind, "html"> }) {
  const [open, setOpen] = useState(false);
  const name = fileName(file.path);
  const { state: blob, retry } = useFileBlobUrl(sessionId, file.path, kind === "image" || open, kind === "file");
  if (blob.phase === "error") return <CardError name={name} status={blob.status} retry={retry} />;
  if (blob.phase === "loading") return <Loading name={name} />;
  return <MediaBody kind={kind} name={name} blob={blob} open={open} setOpen={setOpen} />;
}

function Loading({ name }: { name: string }) {
  return <p role="status" style={HINT}>Loading {name}…</p>;
}

function CardError({ name, status, retry }: { name: string; status: number | null; retry: () => void }) {
  return (
    <CardShell name={name}>
      <p role="alert" style={HINT}>{loadError(name, status)}</p>
      <CardButton label={`Retry ${name}`} onClick={retry}>
        Retry
      </CardButton>
    </CardShell>
  );
}

function CardButton({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" className="ss-btn ss-btn--sm ss-btn--secondary" aria-label={label} onClick={onClick}>
      {children}
    </button>
  );
}

function MediaBody({
  kind,
  name,
  blob,
  open,
  setOpen,
}: {
  kind: Exclude<MediaKind, "html">;
  name: string;
  blob: FileBlobState;
  open: boolean;
  setOpen: (open: boolean) => void;
}) {
  const view: CardViewProps = { name, url: blob.phase === "ready" ? blob.url : null, open, setOpen };
  if (kind === "image") return <ImageCard {...view} />;
  if (kind === "file") return <FileCard {...view} />;
  return <PlayCard {...view} kind={kind} />;
}

function ImageCard({ name, url }: CardViewProps) {
  if (url === null) return <Loading name={name} />;
  return <ZoomableImage src={url} alt={name} imgStyle={IMG} />;
}

function PlayCard({ name, url, open, setOpen, kind }: CardViewProps & { kind: "video" | "audio" }) {
  if (!open || url === null) {
    const verb = kind === "video" ? "Play video" : "Play audio";
    return (
      <CardShell name={name}>
        <CardButton label={`${verb} ${name}`} onClick={() => setOpen(true)}>
          ▶ {verb}
        </CardButton>
      </CardShell>
    );
  }
  return kind === "video" ? (
    <video controls autoPlay src={url} style={IMG} aria-label={name} />
  ) : (
    <audio controls autoPlay src={url} aria-label={name} />
  );
}

function HtmlOpenCard({ name, setOpen }: { name: string; setOpen: (open: boolean) => void }) {
  return (
    <CardShell name={name}>
      <CardButton label={`Open preview of ${name}`} onClick={() => setOpen(true)}>
        Open preview
      </CardButton>
    </CardShell>
  );
}

interface HtmlFrameProps {
  name: string;
  setOpen: (open: boolean) => void;
  src: string;
  sandbox: string;
  hint: string;
  onReload: () => void;
}

function HtmlFrame({ name, setOpen, src, sandbox, hint, onReload }: HtmlFrameProps) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div style={CARD_COL}>
      <div style={CARD}>
        <span style={CAPTION}>{name}</span>
        <CardButton label={`Reload preview of ${name}`} onClick={onReload}>
          Reload
        </CardButton>
        <button
          type="button"
          className="ss-btn ss-btn--sm ss-btn--secondary"
          aria-pressed={expanded}
          onClick={() => setExpanded((e) => !e)}
        >
          {expanded ? "Shrink" : "Expand"}
        </button>
        <CardButton label={`Close preview of ${name}`} onClick={() => setOpen(false)}>
          Close
        </CardButton>
      </div>
      <p style={HINT}>{hint}</p>
      <iframe
        title={`Preview of ${name}`}
        sandbox={sandbox}
        src={src}
        style={{ ...FRAME, height: expanded ? "80vh" : FRAME.height }}
      />
    </div>
  );
}

function FileCard({ name, url, open, setOpen }: CardViewProps) {
  return (
    <CardShell name={name}>
      {open && url !== null ? (
        <SaveLink name={name} url={url} />
      ) : (
        <CardButton label={`Download ${name}`} onClick={() => setOpen(true)}>
          Download
        </CardButton>
      )}
    </CardShell>
  );
}

function loadError(name: string, status: number | null): string {
  return `Could not load ${name} (${status === null ? "network error" : status}). ${fileFailureHint(status, "select Retry")}`;
}

function SaveLink({ name, url }: { name: string; url: string }) {
  const ref = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    ref.current?.click?.();
  }, [url]);
  return (
    <a ref={ref} href={url} download={name} aria-label={`Save ${name}`}>
      Save {name}
    </a>
  );
}

function CardShell({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div style={CARD}>
      <span style={CAPTION}>{name}</span>
      {children}
    </div>
  );
}

const ROOT: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  height: "100%",
  minHeight: 0,
  color: "var(--ds-text-primary)",
  fontFamily: "var(--ss-font-ui)",
};
const LIST: CSSProperties = {
  flex: "1 1 auto",
  minHeight: 0,
  overflowY: "auto",
  display: "flex",
  flexDirection: "column",
  gap: 8,
  padding: "8px 10px",
};
const ROW: CSSProperties = {
  maxWidth: "85%",
  display: "flex",
  flexDirection: "column",
  gap: 6,
  padding: "8px 10px",
  borderRadius: 8,
  border: "1px solid var(--ds-border-subtle)",
  fontSize: "var(--ss-fs-sm)",
  overflowWrap: "anywhere",
};
const OUTSIDE_HINT = "This pane cannot open this file.";
const CAPTION: CSSProperties = { color: "var(--ds-text-muted)", fontSize: 12 };
const LIVE_HINT = "Preview runs scripts in a restricted frame. It cannot use your dashboard login.";
const HINT: CSSProperties = { color: "var(--ds-text-muted)", margin: 0 };
const TOOL: CSSProperties = { color: "var(--ds-text-secondary)", fontSize: 12 };
const SUMMARY: CSSProperties = { cursor: "pointer", listStyle: "none" };
const RESULT: CSSProperties = { border: "1px solid var(--ds-border-subtle)", borderRadius: 6, padding: "4px 8px" };
const CODE: CSSProperties = {
  margin: 0,
  padding: 8,
  overflowX: "auto",
  background: "var(--ds-bg-canvas)",
  borderRadius: 6,
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
  whiteSpace: "pre",
};
const IMG: CSSProperties = { maxWidth: "100%", maxHeight: 360, borderRadius: 6 };
const CARD: CSSProperties = {
  display: "flex",
  alignItems: "center",
  gap: 8,
  flexWrap: "wrap",
  padding: "6px 8px",
  border: "1px solid var(--ds-border-subtle)",
  borderRadius: 6,
};
const CARD_COL: CSSProperties = { display: "flex", flexDirection: "column", gap: 6 };
const FRAME: CSSProperties = { width: "100%", height: 480, border: "1px solid var(--ds-border-subtle)", borderRadius: 6 };
const ATTACH_NOTE: CSSProperties = { ...HINT, padding: "0 10px" };
const HIDDEN: CSSProperties = { display: "none" };
const COMPOSER: CSSProperties = {
  display: "flex",
  gap: 8,
  padding: "8px 10px",
  borderTop: "1px solid var(--ds-border-subtle)",
  alignItems: "flex-end",
};
const INPUT: CSSProperties = {
  flex: "1 1 auto",
  minHeight: 44,
  resize: "vertical",
  padding: 8,
  font: "inherit",
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-strong)",
  borderRadius: 6,
};
