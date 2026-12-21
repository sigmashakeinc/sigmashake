export type OscAttentionReason = "needs-response";

export function attentionFromOsc(
  code: number,
  data: string,
): OscAttentionReason | null {
  switch (code) {
    case 9:
      return data.length > 0 ? "needs-response" : null;
    case 777: {
      const [subtype] = data.split(";", 1);
      return subtype === "notify" ? "needs-response" : null;
    }
    case 99: {
      const semi = data.indexOf(";");
      const payload = semi === -1 ? "" : data.slice(semi + 1);
      return payload.length > 0 && payload !== "?" ? "needs-response" : null;
    }
    default:
      return null;
  }
}

export const BURST_MIN_BYTES = 256;

export const BURST_WINDOW_MS = 2000;

export const BURST_IDLE_MS = 1500;

export interface BurstState {
  bytesInWindow: number;
  windowStartMs: number | null;
  lastChunkMs: number | null;
}

export const INITIAL_BURST_STATE: BurstState = {
  bytesInWindow: 0,
  windowStartMs: null,
  lastChunkMs: null,
};

export interface BurstTransition {
  state: BurstState;
  fire: boolean;
}

export function nextBurstState(
  state: BurstState,
  input: { bytes: number; nowMs: number },
): BurstTransition {
  const { bytes, nowMs } = input;

  if (bytes > 0) {
    const windowStillOpen =
      state.windowStartMs !== null &&
      nowMs - state.windowStartMs < BURST_WINDOW_MS;
    return {
      state: {
        bytesInWindow: windowStillOpen ? state.bytesInWindow + bytes : bytes,
        windowStartMs: windowStillOpen ? state.windowStartMs : nowMs,
        lastChunkMs: nowMs,
      },
      fire: false,
    };
  }

  if (state.lastChunkMs === null) {
    return { state, fire: false };
  }
  if (nowMs - state.lastChunkMs < BURST_IDLE_MS) {
    return { state, fire: false };
  }
  return {
    state: INITIAL_BURST_STATE,
    fire: state.bytesInWindow >= BURST_MIN_BYTES,
  };
}

export const PROMPT_TAIL_LINES = 8;

export const PROMPT_SCAN_MS = 300;

const FOOTER_LINES = 3;

const POINTER_OPTION = /^[❯>›▶▸»➜→]\s*\d{1,2}[.)]\s+\S/;
const PLAIN_OPTION = /^\d{1,2}[.)]\s+\S/;
const POINTER_BEFORE_DIGIT = /^[❯>›▶▸»➜→]\s*(?=\d)/;

const QUESTION =
  /^(?:do you want to|would you like to|do you trust|allow (?:this |the )?(?:command|tool|edit|change|request))\b.{0,200}\?$/i;

const SELECTION_FOOTER =
  /\besc(?:ape)?\s+to\s+(?:cancel|go\s+back)\b|\benter\s+to\s+(?:select|confirm|submit|choose)\b|(?:↑\s*\/?\s*↓|↓\s*\/?\s*↑)\s+to\s+(?:navigate|select|move|choose)\b|\bpress\s+enter\s+to\s+(?:confirm|continue|select|submit)\b/i;

const LINE_END_PROMPTS: readonly RegExp[] = [
  /[[(]\s*(?:y(?:es)?|n(?:o)?)\s*\/\s*(?:y(?:es)?|n(?:o)?)(?:\s*\/\s*\[fingerprint\])?\s*[\])]\s*[?:]?$/i,
  /\bpass(?:word|phrase)\b[^:]{0,80}:$/i,
  /\bpress\s+(?:enter|return|any\s+key)\b.{0,40}$/i,
  /\b(?:continue|proceed)\s*\?\s*(?:[[(][^\])]{0,12}[\])])?\s*:?$/i,
  /\bare you sure\b[^?]{0,80}\?\s*(?:[[(][^\])]{0,12}[\])])?\s*:?$/i,
];

const FRAME_CHAR = /[\s─-╿|]/;

function stripFrame(line: string): string {
  let start = 0;
  let end = line.length;
  while (start < end && FRAME_CHAR.test(line.charAt(start))) start++;
  while (end > start && FRAME_CHAR.test(line.charAt(end - 1))) end--;
  return line.slice(start, end);
}

function normalizeForSignature(line: string): string {
  return line.replace(POINTER_BEFORE_DIGIT, "").replace(/\s+/g, " ");
}

function promptTail(lines: readonly string[]): string[] {
  const tail: string[] = [];
  for (const raw of lines) {
    const line = stripFrame(raw);
    if (line !== "") tail.push(line);
  }
  if (tail.length > PROMPT_TAIL_LINES) {
    tail.splice(0, tail.length - PROMPT_TAIL_LINES);
  }
  return tail;
}

interface OptionScan {
  pointers: number;
  plain: number;
  question: number;
  optionsAfterQuestion: number;
}

function scanOptions(tail: readonly string[]): OptionScan {
  const scan: OptionScan = { pointers: 0, plain: 0, question: -1, optionsAfterQuestion: 0 };
  for (let i = 0; i < tail.length; i++) {
    const line = tail[i] ?? "";
    if (POINTER_OPTION.test(line)) {
      scan.pointers++;
      if (scan.question >= 0) scan.optionsAfterQuestion++;
    } else if (PLAIN_OPTION.test(line)) {
      scan.plain++;
      if (scan.question >= 0) scan.optionsAfterQuestion++;
    } else if (QUESTION.test(line)) {
      scan.question = i;
      scan.optionsAfterQuestion = 0;
    }
  }
  return scan;
}

function isDialogScreen(tail: readonly string[], scan: OptionScan): boolean {
  if (scan.pointers === 1 && scan.plain >= 1) return true;
  if (tail.slice(-FOOTER_LINES).some((line) => SELECTION_FOOTER.test(line))) return true;
  if (scan.question === tail.length - 1) return true;
  return scan.question >= 0 && scan.optionsAfterQuestion >= 2;
}

function inputPromptSignature(lines: readonly string[]): string | null {
  const tail = promptTail(lines);
  const last = tail[tail.length - 1];
  if (last === undefined) return null;

  if (isDialogScreen(tail, scanOptions(tail))) {
    return `dialog:${tail.map(normalizeForSignature).join("\n")}`;
  }

  if (LINE_END_PROMPTS.some((re) => re.test(last))) {
    return `line:${normalizeForSignature(last)}`;
  }
  return null;
}

const PROMPT_LINE_MAX = 120;

export function promptLineOf(lines: readonly string[]): string {
  const tail: string[] = [];
  for (const raw of lines) {
    const line = stripFrame(raw);
    if (line !== "") tail.push(line);
  }
  if (tail.length > PROMPT_TAIL_LINES) {
    tail.splice(0, tail.length - PROMPT_TAIL_LINES);
  }
  let pick = tail[tail.length - 1] ?? "";
  for (let i = tail.length - 1; i >= 0; i--) {
    const line = tail[i] ?? "";
    if (QUESTION.test(line)) {
      pick = line;
      break;
    }
  }
  return pick.length > PROMPT_LINE_MAX ? `${pick.slice(0, PROMPT_LINE_MAX - 1)}…` : pick;
}

export function detectInputPrompt(lines: readonly string[]): boolean {
  return inputPromptSignature(lines) !== null;
}

export interface PromptState {
  readonly pending: boolean;
  readonly signature: string | null;
}

export const INITIAL_PROMPT_STATE: PromptState = {
  pending: false,
  signature: null,
};

export type PromptInput =
  | { readonly kind: "scan"; readonly lines: readonly string[] }
  | { readonly kind: "key" };

export function nextPromptState(
  state: PromptState,
  input: PromptInput,
): PromptState {
  if (input.kind === "key") {
    return state.pending ? { pending: false, signature: state.signature } : state;
  }
  const signature = inputPromptSignature(input.lines);
  if (signature === null) {
    return state.signature === null ? state : INITIAL_PROMPT_STATE;
  }
  if (signature === state.signature) return state;
  return { pending: true, signature };
}

const NON_ANSWER_KEYS: ReadonlySet<string> = new Set([
  "Shift",
  "Control",
  "Alt",
  "AltGraph",
  "Meta",
  "OS",
  "Super",
  "Hyper",
  "Fn",
  "FnLock",
  "CapsLock",
  "NumLock",
  "ScrollLock",
  "Symbol",
  "SymbolLock",
]);

export function isAnswerKey(event: Pick<KeyboardEvent, "key">): boolean {
  return !NON_ANSWER_KEYS.has(event.key);
}

export interface PromptScreenBuffer {
  readonly baseY: number;
  getLine(
    y: number,
  ): { translateToString(trimRight?: boolean): string } | undefined;
}

export function readPromptTailLines(
  buffer: PromptScreenBuffer,
  rows: number,
): string[] {
  const out: string[] = [];
  for (
    let y = buffer.baseY + rows - 1;
    y >= buffer.baseY && out.length < PROMPT_TAIL_LINES;
    y--
  ) {
    const text = buffer.getLine(y)?.translateToString(true) ?? "";
    if (text.trim() !== "") out.push(text);
  }
  return out.reverse();
}
