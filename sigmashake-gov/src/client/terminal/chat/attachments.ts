import { isAttachablePath, MSG_BAD_SAVED_PATH, uploadDrop, type UploadResult } from "../terminalDrop";

export const ATTACH_MAX_FILES = 8;

const MSG_TOO_MANY = `You can attach only ${ATTACH_MAX_FILES} files at one time.`;
const MSG_UPLOAD_THROWN = "upload failed";

export interface AttachOutcome {
  inserted: string;
  errors: string[];
}

type Uploader = (sessionId: string, file: File) => Promise<UploadResult>;

type OneOutcome = { ok: true; text: string } | { ok: false; message: string };

export function filesFromDataTransfer(dt: DataTransfer | null | undefined): File[] {
  if (!dt) return [];
  return Array.from(dt.files);
}

async function attachOne(sessionId: string, file: File, upload: Uploader): Promise<OneOutcome> {
  let result: UploadResult;
  try {
    result = await upload(sessionId, file);
  } catch {
    return { ok: false, message: MSG_UPLOAD_THROWN };
  }
  if (!result.ok) return { ok: false, message: result.message };
  const text = result.paste ?? result.path;
  if (!isAttachablePath(text)) return { ok: false, message: MSG_BAD_SAVED_PATH };
  return { ok: true, text };
}

export async function attachFiles(
  sessionId: string,
  files: readonly File[],
  upload: Uploader = uploadDrop,
): Promise<AttachOutcome> {
  const texts: string[] = [];
  const errors: string[] = [];
  for (const file of files.slice(0, ATTACH_MAX_FILES)) {
    const outcome = await attachOne(sessionId, file, upload);
    if (outcome.ok) texts.push(outcome.text);
    else errors.push(`${file.name}: ${outcome.message}`);
  }
  if (files.length > ATTACH_MAX_FILES) errors.push(MSG_TOO_MANY);
  return { inserted: texts.join(" "), errors };
}

export function appendToDraft(draft: string, inserted: string): string {
  if (inserted === "") return draft;
  const sep = draft !== "" && !/\s$/.test(draft) ? " " : "";
  return `${draft}${sep}${inserted} `;
}
