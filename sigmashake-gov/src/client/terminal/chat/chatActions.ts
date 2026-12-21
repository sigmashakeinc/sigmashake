import { useCallback, useEffect, useRef, useState } from "react";
import { answerPending, type AnswerOutcome } from "./answerPending";
import { attachFiles, type AttachOutcome } from "./attachments";
import { fetchChat, type ChatPending } from "./chatApi";

export const NOTICE_STALE = "The question changed. Read it again.";
export const NOTICE_NOT_SENT = "The answer was not sent. Use the Terminal view.";
export const NOTICE_STOP_FAILED = "The Stop command was not sent. Use the Terminal view.";
const MSG_UPLOAD_FAILED = "Upload failed.";
const ESCAPE_KEY = "\x1b";
const NO_ERRORS: string[] = [];

const OUTCOME_NOTICE: Record<AnswerOutcome, string | undefined> = {
  sent: undefined,
  stale: NOTICE_STALE,
  failed: NOTICE_NOT_SENT,
};

export interface AgentActionsArgs {
  sessionId: string;
  active: boolean;
  pending: ChatPending | undefined;
  onSendKeys: ((keys: string) => boolean) | undefined;
  readCursor: () => number;
  refetch: () => void;
}

export interface AgentActions {
  notice: string | undefined;
  onAnswer: (digit: string) => void;
  onInterrupt: () => void;
}

async function readPendingNow(sessionId: string, since: number): Promise<ChatPending | undefined> {
  const res = await fetchChat(sessionId, since);
  if (res.kind !== "success") throw new Error("chat read failed");
  return res.data.pending;
}

function sendEscape(send: ((keys: string) => boolean) | undefined): boolean {
  if (send === undefined) return false;
  try {
    return send(ESCAPE_KEY);
  } catch {
    return false;
  }
}

export function useAgentActions(args: AgentActionsArgs): AgentActions {
  const { sessionId, active, pending, onSendKeys, readCursor, refetch } = args;
  const [notice, setNotice] = useState<string | undefined>(undefined);
  const epoch = useRef(0);
  const inFlight = useRef(false);
  const sentId = useRef<string | undefined>(undefined);
  const pendingId = pending?.id;

  useEffect(() => {
    epoch.current += 1;
    inFlight.current = false;
    sentId.current = undefined;
    setNotice(undefined);
    return () => {
      epoch.current += 1;
    };
  }, [sessionId, active]);

  useEffect(() => {
    if (sentId.current !== undefined && sentId.current !== pendingId) sentId.current = undefined;
  }, [pendingId]);

  const runAnswer = async (id: string, digit: string, send: (keys: string) => boolean): Promise<void> => {
    const mine = epoch.current;
    inFlight.current = true;
    const outcome = await answerPending({
      pendingId: id,
      digit,
      readPending: () => readPendingNow(sessionId, readCursor()),
      sendKeys: (keys) => epoch.current === mine && send(keys),
    });
    if (epoch.current !== mine) return;
    inFlight.current = false;
    if (outcome === "sent") sentId.current = id;
    setNotice(OUTCOME_NOTICE[outcome]);
    refetch();
  };

  const onAnswer = (digit: string): void => {
    if (pending === undefined || inFlight.current || sentId.current === pending.id) return;
    if (onSendKeys === undefined) {
      setNotice(NOTICE_NOT_SENT);
      return;
    }
    void runAnswer(pending.id, digit, onSendKeys);
  };

  const onInterrupt = (): void => {
    if (!sendEscape(onSendKeys)) {
      setNotice(NOTICE_STOP_FAILED);
      return;
    }
    setNotice(undefined);
    refetch();
  };

  return { notice, onAnswer, onInterrupt };
}

export interface Attachments {
  uploading: boolean;
  errors: string[];
  attach: (files: readonly File[]) => void;
}

async function runUpload(sessionId: string, files: readonly File[]): Promise<AttachOutcome> {
  try {
    return await attachFiles(sessionId, files);
  } catch {
    return { inserted: "", errors: [MSG_UPLOAD_FAILED] };
  }
}

function clearErrors(prev: string[]): string[] {
  return prev.length === 0 ? prev : NO_ERRORS;
}

export function takeInputFiles(input: { files?: ArrayLike<File> | null; value: string }): File[] {
  const files = Array.from(input.files ?? []);
  input.value = "";
  return files;
}

export function useAttachments(
  sessionId: string,
  append: (inserted: string) => void,
  sentCount: number,
): Attachments {
  const [running, setRunning] = useState(0);
  const [errors, setErrors] = useState<string[]>(NO_ERRORS);
  const epoch = useRef(0);

  useEffect(() => {
    epoch.current += 1;
    setRunning(0);
    setErrors(clearErrors);
    return () => {
      epoch.current += 1;
    };
  }, [sessionId]);

  useEffect(() => {
    setErrors(clearErrors);
  }, [sentCount]);

  const attach = useCallback(
    (files: readonly File[]): void => {
      if (files.length === 0) return;
      const mine = epoch.current;
      setErrors(clearErrors);
      setRunning((n) => n + 1);
      void runUpload(sessionId, files).then((out) => {
        if (epoch.current !== mine) return;
        setRunning((n) => Math.max(0, n - 1));
        if (out.errors.length > 0) setErrors((prev) => [...prev, ...out.errors]);
        if (out.inserted !== "") append(out.inserted);
      });
    },
    [sessionId, append],
  );

  return { uploading: running > 0, errors, attach };
}
