import {
  Suspense,
  lazy,
  memo,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentType,
  type FormEvent,
  type MutableRefObject,
  type ReactElement,
} from "react";
import { delay } from "../../lib/timers";
import { bangDeps } from "../BangCommandsPanel";
import {
  NO_BANG,
  bangRunBlocker,
  fetchBangOnce,
  normalizeBang,
  runBangItem,
  sanitizeBang,
  type BangDeps,
  type BangItem,
  type BangResponse,
} from "../bangCommands";
import { browserDeps, createPollingStore, structurallyEqual, type PollingStore } from "../emergency";
import type { TerminalHandle } from "../Terminal";
import type { PersonaMood } from "./botFace";
import { chatLog, type LogKind, type LogLine } from "./chatLogStore";
import PersonaFace2D from "./PersonaFace2D";
import PersonaMic from "./PersonaMic";
import {
  ATTENTION_URL,
  BRAIN_STATUS_URL,
  answerHeldDialog,
  askFailureText,
  askSession,
  brainControl,
  decideAsk,
  failureText,
  fetchAttention,
  getRaw,
  type BrainAction,
  type Decision,
} from "./personaApi";
import {
  HELP_LINES,
  NO_ATTENTION,
  NO_BRAIN,
  alertText,
  brainCheckIn,
  brainIsOffline,
  clip,
  clockTime,
  confirmLabel,
  countsText,
  deriveMood,
  isWaiting,
  needsConfirm,
  newAlerts,
  parseAttention,
  parseBrain,
  parseIntent,
  pickLine,
  resolveAskTarget,
  shownTarget,
  stateLabel,
  statusLines,
  type AttentionView,
  type BrainView,
  type Intent,
  type NativeChoice,
  type PersonaSession,
  type MoodVoiceState,
  type Source,
} from "./personaModel";
import { usePersonaVoice, type PersonaVoice } from "./personaVoice";
import { answerPrompt, type PromptDeps } from "./promptActions";
import { ConfirmCard, type Pending } from "./ConfirmCard";
import PromptButtons, { ArmAnnouncer, buildHandlers, type Armed, type PromptHandlers } from "./PromptButtons";

export interface PersonaPaneApi {
  focusSession(id: string): void;
  resolveHandle(id: string): TerminalHandle | null;
}

export interface PersonaPaneProps {
  api: PersonaPaneApi;
}

export const ATTENTION_POLL_MS = 3_000;
export const BRAIN_POLL_MS = 10_000;
export const HANDLE_WAIT_MS = 2_000;
const HANDLE_STEP_MS = 50;
const REPLY_MAX_CHARS = 2_000;
const COMMAND_SHOW_CHARS = 60;

interface BotProps {
  mood: PersonaMood;
  level?: number;
  className?: string;
  onFallback?: () => void;
}

async function loadBot(): Promise<{ default: ComponentType<BotProps> }> {
  try {
    return await import("./PersonaBot3D");
  } catch {
    return { default: PersonaFace2D };
  }
}

const PersonaBot3D = lazy(loadBot);

function BotView({ mood, level }: { mood: PersonaMood; level: number }): ReactElement {
  const [fallback, setFallback] = useState(false);
  const face = <PersonaFace2D mood={mood} level={level} className="persona-bot-face" />;
  return (
    <div className="persona-bot" role="img" aria-label={`Navi is ${mood}`}>
      {fallback ? (
        face
      ) : (
        <Suspense fallback={face}>
          <PersonaBot3D mood={mood} level={level} className="persona-bot-face" onFallback={() => setFallback(true)} />
        </Suspense>
      )}
    </div>
  );
}

interface Stores {
  attention: PollingStore<AttentionView>;
  brain: PollingStore<BrainView>;
}

interface Control {
  ctl: { current: AbortController };
}

function makeStore<T>(
  url: string,
  parse: (raw: unknown) => T | null,
  unavailable: T,
  intervalMs: number,
  c: Control,
): PollingStore<T> {
  return createPollingStore<T>({
    ...browserDeps,
    fetchRaw: async () => {
      const r = await getRaw(url, c.ctl.current.signal);
      if (r.kind !== "success") throw new Error(`persona poll: ${r.kind}`);
      return r.data;
    },
    parse,
    unavailable,
    intervalMs,
    graceMs: intervalMs * 3,
    equals: structurallyEqual,
  });
}

function makeStores(c: Control): Stores {
  return {
    attention: makeStore(ATTENTION_URL, parseAttention, NO_ATTENTION, ATTENTION_POLL_MS, c),
    brain: makeStore(BRAIN_STATUS_URL, parseBrain, NO_BRAIN, BRAIN_POLL_MS, c),
  };
}

function useStore<T>(store: PollingStore<T>, fallback: T): T {
  return useSyncExternalStore(store.subscribe, store.getSnapshot, () => fallback);
}

function sleep(ms: number): Promise<void> {
  return delay(ms);
}

async function waitForHandle(
  api: PersonaPaneApi,
  id: string,
  stillAlive: () => boolean,
): Promise<TerminalHandle | null> {
  const end = Date.now() + HANDLE_WAIT_MS;
  for (;;) {
    const handle = api.resolveHandle(id);
    if (handle !== null) return handle;
    if (!stillAlive() || Date.now() >= end) return null;
    await sleep(HANDLE_STEP_MS);
  }
}

interface ActionEnv {
  api: PersonaPaneApi;
  stores: Stores;
  ctl: { current: AbortController };
  sessions: () => readonly PersonaSession[];
  alive: () => boolean;
  stopped: MutableRefObject<boolean>;
  post: (kind: LogKind, text: string, sessionId?: string, key?: string) => void;
  track: (work: () => Promise<void>) => Promise<void>;
  markNative: (key: string) => void;
}

function sendDeps(env: ActionEnv, sessionId: string): BangDeps {
  return bangDeps({ sessionId, resolveHandle: (sid) => env.api.resolveHandle(sid), stopped: env.stopped });
}

function promptDeps(env: ActionEnv): PromptDeps {
  return {
    current: (id) => env.sessions().find((x) => x.id === id),
    decideAsk: (id, key, decision) => decideAsk(id, key, decision, env.ctl.current.signal),
    answerHeld: (id, approve, decision) => answerHeldDialog(id, approve, decision, env.ctl.current.signal),
    refresh: () => env.stores.attention.refresh(),
    post: (kind, text, sessionId, key) => env.post(kind, text, sessionId, key),
    markNative: env.markNative,
  };
}

async function sendNativeChoice(env: ActionEnv, id: string, key: string, choice: NativeChoice): Promise<void> {
  env.api.focusSession(id);
  if ((await waitForHandle(env.api, id, env.alive)) === null) {
    env.post("error", "The pane is not open. Nothing was typed.");
    return;
  }
  const r = await fetchAttention(env.ctl.current.signal);
  const again = r.kind === "success" ? r.data.sessions.find((x) => x.id === id) : undefined;
  if (r.kind !== "success") {
    env.post("error", "Could not read the prompt again. Nothing was typed.");
  } else if (again === undefined || !isWaiting(again) || again.attentionKey !== key) {
    env.stores.attention.refresh();
    env.post("error", "That prompt changed. Nothing was typed.");
  } else if (sendDeps(env, id).trySend(choice.send)) {
    env.post("bot", `Sent ${choice.label} to ${again.title}.`);
    env.stores.attention.refresh();
  } else {
    env.post("error", "The pane is not connected. Nothing was typed.");
  }
}

async function runBang(env: ActionEnv, s: PersonaSession, item: BangItem, turnId: string): Promise<void> {
  const shown = clip(item.command, COMMAND_SHOW_CHARS);
  const blocker = bangRunBlocker(item);
  if (blocker !== null) {
    env.post("error", `!${shown}: ${blocker}`);
    return;
  }
  env.api.focusSession(s.id);
  if ((await waitForHandle(env.api, s.id, env.alive)) === null) {
    env.post("error", `!${shown}: the pane of ${s.title} is not open.`);
    return;
  }
  const out = await runBangItem(sendDeps(env, s.id), s.id, item, turnId);
  if (out.kind === "done") env.post("bot", `Ran !${shown} in ${s.title}.`);
  else env.post("error", `!${shown} in ${s.title}: ${out.message}`);
}

async function runTyped(env: ActionEnv, s: PersonaSession, command: string): Promise<void> {
  if (!sanitizeBang(command, false)) {
    env.post("error", "Blocked: the text has control or hidden characters.");
    return;
  }
  const res = await fetchBangOnce(s.id);
  const norm = normalizeBang(command);
  const item = res?.items.find((it) => it.command === command || normalizeBang(it.command) === norm);
  if (res === null || !res.supported || item === undefined) {
    env.post("error", `!${clip(command, COMMAND_SHOW_CHARS)} is not a command that ${s.title} recommended.`);
    return;
  }
  await runBang(env, s, item, res.turnId);
}

async function askTyped(env: ActionEnv, text: string, chosen: string): Promise<void> {
  const resolved = resolveAskTarget(env.sessions(), chosen);
  if (!resolved.ok) {
    env.post("bot", resolved.message);
    return;
  }
  const target = resolved.session;
  const r = await askSession(target.id, text, env.ctl.current.signal);
  if (r.kind === "success") {
    env.post("bot", `${target.title}: ${clip(r.data.reply === "" ? "Sent." : r.data.reply, REPLY_MAX_CHARS)}`);
  } else {
    env.post("error", askFailureText(r));
  }
}

async function brainAct(env: ActionEnv, action: BrainAction): Promise<void> {
  const r = await brainControl(action, env.ctl.current.signal);
  env.stores.brain.refresh();
  if (r.kind === "success") {
    env.post(r.data.ok ? "bot" : "error", `Brain ${action}: ok ${String(r.data.ok)}, status ${r.data.status || "none"}.`);
  } else if (r.kind === "http" && r.status === 502) {
    env.post("error", "Brain is not reachable.");
  } else {
    env.post("error", failureText(r, `Brain ${action}`));
  }
}

function focusIntent(env: ActionEnv, s: PersonaSession): void {
  env.api.focusSession(s.id);
  env.post("bot", `Showing ${s.title}.`);
}

interface IntentCtx {
  native: (key: string) => boolean;
  askTarget: string;
}

function replyIntent(env: ActionEnv, intent: Intent): boolean {
  switch (intent.kind) {
    case "help":
      env.post("bot", HELP_LINES.join("\n"));
      return true;
    case "status":
      env.post("bot", statusLines(env.sessions()).join("\n"));
      return true;
    case "pick":
      env.post("bot", pickLine(intent));
      return true;
    case "invalid":
      env.post("error", intent.message);
      return true;
    case "focus":
      focusIntent(env, intent.session);
      return true;
    default:
      return false;
  }
}

async function runIntent(env: ActionEnv, intent: Intent, ctx: IntentCtx): Promise<void> {
  if (replyIntent(env, intent)) return;
  switch (intent.kind) {
    case "approve":
    case "deny": {
      const id = intent.session.id;
      const decision: Decision = intent.kind === "approve" ? "allow" : "block";
      const seen = intent.session.attentionKey;
      return env.track(() => answerPrompt(promptDeps(env), id, seen, decision, ctx.native(seen)));
    }
    case "run": {
      const { session, command } = intent;
      return env.track(() => runTyped(env, session, command));
    }
    case "brain":
      return env.track(() => brainAct(env, intent.action));
    case "ask":
      return env.track(() => askTyped(env, intent.text, ctx.askTarget));
    default:
      return;
  }
}

function BrainCard({
  brain,
  busy,
  onAct,
}: {
  brain: BrainView;
  busy: boolean;
  onAct: (a: BrainAction) => void;
}): ReactElement {
  const offline = brainIsOffline(brain);
  return (
    <section className="persona-brain" aria-label="sigmashake-brain">
      <h3 className="persona-heading">
        sigmashake-brain <span className="persona-chip" data-status={brain.status}>{brain.status}</span>
        {brain.paused === true && <span className="persona-chip">paused</span>}
      </h3>
      {offline ? (
        <p>Brain offline</p>
      ) : (
        <>
          <p title={brain.lastTickAt ?? undefined}>{`Last tick ${clockTime(brain.lastTickAt)}`}</p>
          <ol className="persona-top">
            {brain.top.map((t) => (
              <li key={t.id || t.title}>{`${t.title} (${t.score})`}</li>
            ))}
          </ol>
        </>
      )}
      <span className="persona-actions">
        <button
          type="button"
          className="ss-btn ss-btn--secondary ss-btn--sm"
          disabled={offline || busy}
          onClick={() => onAct(brain.paused === true ? "resume" : "pause")}
        >
          {brain.paused === true ? "Resume" : "Pause"}
        </button>
        <button type="button" className="ss-btn ss-btn--secondary ss-btn--sm" disabled={offline || busy} onClick={() => onAct("tick")}>
          Tick
        </button>
      </span>
    </section>
  );
}

interface BangMenu {
  sessionId: string;
  res: BangResponse | null;
}

function BangList({ menu, onRun, onClose }: { menu: BangMenu; onRun: (item: BangItem) => void; onClose: () => void }): ReactElement {
  const items = menu.res?.supported === true ? menu.res.items : [];
  return (
    <fieldset
      className="persona-bang"
      aria-label="Commands from the agent"
      onKeyDown={(e) => {
        if (e.key === "Escape") onClose();
      }}
    >
      {menu.res === null && <p>Loading commands.</p>}
      {menu.res !== null && items.length === 0 && <p>No commands from the agent.</p>}
      {items.map((item) => {
        const blocker = bangRunBlocker(item);
        return (
          <button
            key={`${item.index}:${item.command}`}
            type="button"
            className="ss-btn ss-btn--ghost ss-btn--sm persona-bang-item"
            disabled={blocker !== null}
            title={blocker ?? item.command}
            aria-label={`Run !${clip(item.command, COMMAND_SHOW_CHARS)}`}
            onClick={() => onRun(item)}
          >
            {`!${clip(item.command, COMMAND_SHOW_CHARS)}`}
          </button>
        );
      })}
    </fieldset>
  );
}

export interface CardProps {
  s: PersonaSession;
  index: number;
  native: boolean;
  menu: BangMenu | null;
  h: PromptHandlers;
  onFocus: (id: string) => void;
  onBang: (id: string) => void;
  onRun: (item: BangItem) => void;
  onCloseMenu: () => void;
}

export function SessionCard(p: CardProps): ReactElement {
  const { s } = p;
  return (
    <li className="persona-session" data-state={s.state}>
      <div className="persona-session-head">
        <span className="persona-session-title">{`${p.index + 1}. ${s.title}`}</span>
        <span className="persona-chip" data-state={s.state}>{stateLabel(s.state)}</span>
        {s.brainOwned && <span className="persona-chip">brain</span>}
        <button type="button" className="ss-btn ss-btn--ghost ss-btn--sm" aria-label={`Focus ${s.title}`} onClick={() => p.onFocus(s.id)}>
          Focus
        </button>
        <button
          type="button"
          className="ss-btn ss-btn--ghost ss-btn--sm"
          aria-label={`Commands from the agent in ${s.title}`}
          aria-expanded={p.menu !== null}
          onClick={() => p.onBang(s.id)}
        >
          !
        </button>
      </div>
      {isWaiting(s) && <PromptButtons s={s} native={p.native} h={p.h} showAsk control={`card:${s.id}`} />}
      {p.menu !== null && <BangList menu={p.menu} onRun={p.onRun} onClose={p.onCloseMenu} />}
    </li>
  );
}

export function alertIsLive(line: Pick<LogLine, "kind" | "key" | "text">, current: PersonaSession | undefined): current is PersonaSession {
  return (
    line.kind === "alert" &&
    current !== undefined &&
    isWaiting(current) &&
    current.attentionKey === line.key &&
    line.text === alertText(current)
  );
}

function ChatLine({
  line,
  current,
  native,
  h,
}: {
  line: LogLine;
  current: PersonaSession | undefined;
  native: boolean;
  h: PromptHandlers;
}): ReactElement {
  const live = alertIsLive(line, current);
  return (
    <li className="persona-line" data-kind={line.kind}>
      <span className="persona-line-text">{line.text}</span>
      {live && current !== undefined && (
        <PromptButtons s={current} native={native} h={h} showAsk={false} control={`alert:${line.id}`} />
      )}
    </li>
  );
}

function useMountFlags(ctl: { current: AbortController }) {
  const aliveRef = useRef(true);
  const stopped = useRef(false);
  useEffect(() => {
    aliveRef.current = true;
    stopped.current = false;
    ctl.current = new AbortController();
    return () => {
      aliveRef.current = false;
      stopped.current = true;
      ctl.current.abort();
    };
  }, [ctl]);
  return { aliveRef, stopped };
}

const subscribeLog = chatLog.subscribe;
const readLog = chatLog.getSnapshot;
const NO_LOG: readonly LogLine[] = Object.freeze([]);

function useChat() {
  const log = useSyncExternalStore(subscribeLog, readLog, () => NO_LOG);
  const [busy, setBusy] = useState(0);
  return { log, busy, setBusy, post: chatLog.post };
}

function useAutoPosts(
  attention: AttentionView,
  brain: BrainView,
  post: (kind: LogKind, text: string, sessionId?: string, key?: string) => void,
): void {
  const postRef = useRef(post);
  postRef.current = post;
  useEffect(() => {
    const r = newAlerts(attention.sessions, chatLog.memo.seen);
    chatLog.memo.seen = r.seen;
    for (const s of r.alerts) postRef.current("alert", alertText(s), s.id, s.attentionKey);
  }, [attention]);
  useEffect(() => {
    const r = brainCheckIn(brain, attention, chatLog.memo.lastTick);
    chatLog.memo.lastTick = r.last;
    if (r.line !== null) postRef.current("bot", r.line);
  }, [brain, attention]);
}

function ChatForm({
  sessions,
  target,
  onTarget,
  onSend,
}: {
  sessions: readonly PersonaSession[];
  target: string;
  onTarget: (id: string) => void;
  onSend: (text: string) => void;
}): ReactElement {
  const [text, setText] = useState("");
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    if (text.trim() === "") return;
    onSend(text);
    setText("");
  };
  return (
    <form className="persona-form" onSubmit={submit}>
      <label className="persona-target">
        <span className="persona-sr">Target session</span>
        <select aria-label="Target session" value={target} onChange={(e) => onTarget(e.target.value)}>
          {target === "" && <option value="">Pick a session</option>}
          {sessions.map((s, i) => (
            <option key={s.id} value={s.id}>{`${i + 1}. ${s.title}`}</option>
          ))}
        </select>
      </label>
      <input
        type="text"
        aria-label="Message to the persona"
        value={text}
        placeholder="Type help"
        autoComplete="off"
        onChange={(e) => setText(e.target.value)}
      />
      <button type="submit" className="ss-btn ss-btn--primary ss-btn--sm">
        Send
      </button>
    </form>
  );
}

let activeSubmit: ((text: string, source: Source) => void) | null = null;

export function submitUtterance(text: string, source: Source): boolean {
  if (activeSubmit === null) return false;
  activeSubmit(text, source);
  return true;
}

function pendingOf(intent: Intent, sessions: readonly PersonaSession[], chosen: string): Pending | string {
  if (intent.kind !== "ask") return { intent, target: null };
  const r = resolveAskTarget(sessions, chosen);
  return r.ok ? { intent, target: r.session } : r.message;
}

type Step = { kind: "run"; intent: Intent } | { kind: "line"; text: string; pending: Pending | null };

export function stepOf(intent: Intent, source: Source, sessions: readonly PersonaSession[], chosen: string): Step {
  if (!needsConfirm(intent, source)) return { kind: "run", intent };
  const p = pendingOf(intent, sessions, chosen);
  if (typeof p === "string") return { kind: "line", text: p, pending: null };
  return { kind: "line", text: confirmLabel(p.intent, p.target ?? undefined), pending: p };
}

function useActiveSubmit(submit: (text: string, source: Source) => void): void {
  const submitRef = useRef(submit);
  submitRef.current = submit;
  useEffect(() => {
    const fn = (text: string, source: Source): void => submitRef.current(text, source);
    activeSubmit = fn;
    return () => {
      if (activeSubmit === fn) activeSubmit = null;
    };
  }, []);
}

function moodVoiceState(voice: PersonaVoice | null): MoodVoiceState {
  return voice?.state === "listening" || voice?.state === "speaking" ? voice.state : "off";
}

interface Live {
  env: MutableRefObject<ActionEnv>;
  sessions: MutableRefObject<readonly PersonaSession[]>;
  target: MutableRefObject<string>;
  native: MutableRefObject<ReadonlySet<string>>;
}

function useNativeKeys() {
  const [keys, setKeys] = useState<ReadonlySet<string>>(new Set());
  const ref = useRef(keys);
  ref.current = keys;
  const mark = (key: string): void => setKeys((prev) => new Set(prev).add(key));
  return { keys, ref, mark };
}

function useBangMenu(aliveRef: MutableRefObject<boolean>) {
  const [menu, setMenu] = useState<BangMenu | null>(null);
  const toggle = (id: string): void => {
    if (menu?.sessionId === id) {
      setMenu(null);
      return;
    }
    setMenu({ sessionId: id, res: null });
    void fetchBangOnce(id).then((res) => {
      if (!aliveRef.current) return;
      setMenu((cur) => (cur?.sessionId === id ? { sessionId: id, res: res ?? NO_BANG } : cur));
    });
  };
  return { menu, close: () => setMenu(null), toggle };
}

type PostFn = (kind: LogKind, text: string, sessionId?: string, key?: string) => void;

function useUtterance(live: Live, post: PostFn, disarm: () => void) {
  const [pending, setPendingRaw] = useState<Pending | null>(null);
  const setPending = (p: Pending | null): void => {
    disarm();
    setPendingRaw(p);
  };
  const ctx = (askTarget: string): IntentCtx => ({ native: (key) => live.native.current.has(key), askTarget });
  const submit = (text: string, source: Source): void => {
    const t = text.trim();
    if (t === "") return;
    post("user", source === "voice" ? `(voice) ${t}` : t);
    const step = stepOf(parseIntent(t, live.sessions.current), source, live.sessions.current, live.target.current);
    setPending(step.kind === "line" ? step.pending : null);
    if (step.kind === "run") void runIntent(live.env.current, step.intent, ctx(live.target.current));
    else post("bot", step.text);
  };
  useActiveSubmit(submit);
  const confirm = (): void => {
    const p = pending;
    setPending(null);
    if (p !== null) void runIntent(live.env.current, p.intent, ctx(p.target?.id ?? ""));
  };
  return { pending, submit, confirm, cancel: () => setPending(null) };
}

function buildEnv(
  api: PersonaPaneApi,
  stores: Stores,
  m: {
    ctl: { current: AbortController };
    aliveRef: MutableRefObject<boolean>;
    stopped: MutableRefObject<boolean>;
    sessionsRef: MutableRefObject<readonly PersonaSession[]>;
    setBusy: (fn: (n: number) => number) => void;
    post: PostFn;
    markNative: (key: string) => void;
  },
): ActionEnv {
  return {
    api,
    stores,
    ctl: m.ctl,
    sessions: () => m.sessionsRef.current,
    alive: () => m.aliveRef.current,
    stopped: m.stopped,
    post: (kind, text, sessionId, key) => {
      if (m.aliveRef.current) m.post(kind, text, sessionId, key);
    },
    track: async (work) => {
      m.setBusy((n) => n + 1);
      try {
        await work();
      } finally {
        if (m.aliveRef.current) m.setBusy((n) => n - 1);
      }
    },
    markNative: m.markNative,
  };
}

function SessionsSection({
  attention,
  native,
  menu,
  h,
  onFocus,
  onBang,
  onRun,
  onCloseMenu,
}: {
  attention: AttentionView;
  native: ReadonlySet<string>;
  menu: BangMenu | null;
  h: PromptHandlers;
  onFocus: (id: string) => void;
  onBang: (id: string) => void;
  onRun: (s: PersonaSession, item: BangItem) => void;
  onCloseMenu: () => void;
}): ReactElement {
  return (
    <section className="persona-sessions" aria-label="Sessions">
      <h3 className="persona-heading">{`Sessions: ${countsText(attention.sessions)}`}</h3>
      {!attention.ok && <p>Reading the sessions.</p>}
      <ul className="persona-session-list">
        {attention.sessions.map((s, i) => (
          <SessionCard
            key={s.id}
            s={s}
            index={i}
            native={native.has(s.attentionKey)}
            menu={menu?.sessionId === s.id ? menu : null}
            h={h}
            onFocus={onFocus}
            onBang={onBang}
            onRun={(item) => onRun(s, item)}
            onCloseMenu={onCloseMenu}
          />
        ))}
      </ul>
    </section>
  );
}

function ChatLog({
  log,
  sessions,
  native,
  h,
}: {
  log: readonly LogLine[];
  sessions: readonly PersonaSession[];
  native: ReadonlySet<string>;
  h: PromptHandlers;
}): ReactElement {
  return (
    <ol className="persona-log" role="log" aria-live="polite" aria-label="Persona chat">
      {log.map((line) => {
        const current = sessions.find((s) => s.id === line.sessionId);
        return <ChatLine key={line.id} line={line} current={current} native={current !== undefined && native.has(current.attentionKey)} h={h} />;
      })}
    </ol>
  );
}

function PersonaUnlocked({ api, voice }: PersonaPaneProps & { voice: PersonaVoice | null }): ReactElement {
  const [ctl] = useState<{ current: AbortController }>(() => ({ current: new AbortController() }));
  const { aliveRef, stopped } = useMountFlags(ctl);
  const [stores] = useState(() => makeStores({ ctl }));
  const attention = useStore(stores.attention, NO_ATTENTION);
  const brain = useStore(stores.brain, NO_BRAIN);
  const { log, busy, setBusy, post } = useChat();
  useAutoPosts(attention, brain, post);

  const native = useNativeKeys();
  const bang = useBangMenu(aliveRef);
  const [armed, setArmed] = useState<Armed | null>(null);
  const [target, setTarget] = useState("");
  const sessionsRef = useRef<readonly PersonaSession[]>([]);
  sessionsRef.current = attention.sessions;
  const shown = shownTarget(attention.sessions, target);
  const targetRef = useRef("");
  targetRef.current = target;

  const env = buildEnv(api, stores, { ctl, aliveRef, stopped, sessionsRef, setBusy, post, markNative: native.mark });
  const envRef = useRef(env);
  envRef.current = env;
  const utter = useUtterance({ env: envRef, sessions: sessionsRef, target: targetRef, native: native.ref }, post, () => setArmed(null));

  const handlers = buildHandlers({
    armed,
    setArmed,
    focus: (id) => api.focusSession(id),
    answer: (id, key, decision) => {
      void env.track(() => answerPrompt(promptDeps(env), id, key, decision, native.ref.current.has(key)));
    },
    choice: (id, key, choice) => void env.track(() => sendNativeChoice(env, id, key, choice)),
    now: Date.now,
  });
  const runMenuItem = (s: PersonaSession, item: BangItem): void => {
    const turnId = bang.menu?.res?.turnId ?? "";
    bang.close();
    void env.track(() => runBang(env, s, item, turnId));
  };
  const mood = deriveMood({ sessions: attention.sessions, voiceState: moodVoiceState(voice), inFlight: busy > 0 });

  return (
    <section className="persona-pane" aria-label="Persona" data-testid="persona-pane">
      <BotView mood={mood} level={voice?.level ?? 0} />
      <ArmAnnouncer armed={armed} sessions={attention.sessions} />
      {voice?.available === true && <PersonaMic voice={voice} className="persona-mic" onError={(text) => env.post("error", text)} />}
      <BrainCard brain={brain} busy={busy > 0} onAct={(a) => void env.track(() => brainAct(env, a))} />
      <SessionsSection
        attention={attention}
        native={native.keys}
        menu={bang.menu}
        h={handlers}
        onFocus={(id) => api.focusSession(id)}
        onBang={bang.toggle}
        onRun={runMenuItem}
        onCloseMenu={bang.close}
      />
      <ChatLog log={log} sessions={attention.sessions} native={native.keys} h={handlers} />
      {utter.pending !== null && (
        <ConfirmCard
          pending={utter.pending}
          sessions={attention.sessions}
          h={handlers}
          onConfirm={utter.confirm}
          onCancel={utter.cancel}
        />
      )}
      <ChatForm sessions={attention.sessions} target={shown} onTarget={setTarget} onSend={(t) => utter.submit(t, "typed")} />
    </section>
  );
}

function PersonaPane({ api }: PersonaPaneProps): ReactElement {
  const voice = usePersonaVoice({
    enabled: true,
    onTranscript: (text, final) => {
      if (final) submitUtterance(text, "voice");
    },
  });
  return <PersonaUnlocked api={api} voice={voice} />;
}

export default memo(PersonaPane);
