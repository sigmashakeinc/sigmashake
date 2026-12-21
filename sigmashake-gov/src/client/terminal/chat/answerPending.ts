import type { ChatPending } from "./chatApi";

export type AnswerOutcome = "sent" | "stale" | "failed";

const READ_FAILED: unique symbol = Symbol("read-failed");

async function readSafely(
  readPending: () => Promise<ChatPending | undefined>,
): Promise<ChatPending | undefined | typeof READ_FAILED> {
  try {
    return await readPending();
  } catch {
    return READ_FAILED;
  }
}

function trySend(sendKeys: (keys: string) => boolean, digit: string): boolean {
  try {
    return sendKeys(digit);
  } catch {
    return false;
  }
}

function stillOffers(pending: ChatPending | undefined, pendingId: string, digit: string): boolean {
  if (pending === undefined || pending.id !== pendingId) return false;
  return pending.options.some((option) => option.digit === digit);
}

const OPTION_DIGIT = /^[0-9]$/;

export async function answerPending(args: {
  pendingId: string;
  digit: string;
  readPending: () => Promise<ChatPending | undefined>;
  sendKeys: (keys: string) => boolean;
}): Promise<AnswerOutcome> {
  if (!OPTION_DIGIT.test(args.digit)) return "stale";
  const current = await readSafely(args.readPending);
  if (current === READ_FAILED) return "failed";
  if (!stillOffers(current, args.pendingId, args.digit)) return "stale";
  return trySend(args.sendKeys, args.digit) ? "sent" : "failed";
}
