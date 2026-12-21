export interface TerminalInput {
  trySendInput(data: string): boolean;
}

export async function submitChatText(
  getTerminal: () => TerminalInput | null | undefined,
  text: string,
  submitDelayMs: number,
  wait: (ms: number) => Promise<void>,
): Promise<boolean> {
  if (getTerminal()?.trySendInput(text) !== true) return false;
  await wait(submitDelayMs);
  return getTerminal()?.trySendInput("\r") === true;
}
