import {loadPrefs, putPrefs} from "./prefsClient";

export const SSG_EVAL_TERMINAL_PREF_KEY = "ssg_eval_terminal";

export const DEFAULT_SSG_EVAL_TERMINAL = false;

function coerceEnabled(value: unknown): boolean | null {
  if (value === true || value === 1 || value === "on" || value === "true") {
    return true;
  }
  if (value === false || value === 0 || value === "off" || value === "false") {
    return false;
  }
  return null;
}

export function resolveSsgEvalTerminal(
  doc: {prefs: Record<string, unknown>} | null | undefined,
): boolean {
  if (!doc) return DEFAULT_SSG_EVAL_TERMINAL;
  const coerced = coerceEnabled(doc.prefs[SSG_EVAL_TERMINAL_PREF_KEY]);
  return coerced ?? DEFAULT_SSG_EVAL_TERMINAL;
}

export async function loadSsgEvalTerminal(): Promise<boolean> {
  return resolveSsgEvalTerminal(await loadPrefs());
}

export async function setSsgEvalTerminal(on: boolean): Promise<boolean> {
  const doc = await putPrefs({[SSG_EVAL_TERMINAL_PREF_KEY]: on});
  return doc !== null;
}
