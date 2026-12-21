export interface OssNotice {
  id: string;
  text: string;
  url: string;
}

export const OSS_NOTICE_STORAGE_KEY = "ssg:oss-notice:dismissed-ids";

export const BUILT_IN_NOTICE: OssNotice = {
  id: "oss-2026-12",
  text: "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake",
  url: "https://github.com/sigmashakeinc/sigmashake",
};

export interface NoticeStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null;
}

export function parseNotice(body: unknown): OssNotice | null {
  if (!isRecord(body)) return null;
  const raw = body["notice"];
  if (!isRecord(raw)) return null;
  const id = raw["id"];
  const text = raw["text"];
  if (typeof id !== "string" || id.trim() === "") return null;
  if (typeof text !== "string" || text.trim() === "") return null;
  const url = raw["url"];
  return {
    id,
    text,
    url: typeof url === "string" && url.startsWith("https://") ? url : "",
  };
}

export function pickNotice(body: unknown): OssNotice {
  return parseNotice(body) ?? BUILT_IN_NOTICE;
}

export function dismissedIds(storage: NoticeStorage | null): string[] {
  if (storage === null) return [];
  try {
    const parsed: unknown = JSON.parse(
      storage.getItem(OSS_NOTICE_STORAGE_KEY) ?? "[]",
    );
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((v): v is string => typeof v === "string");
  } catch {
    return [];
  }
}

export function isNoticeDismissed(
  notice: OssNotice,
  storage: NoticeStorage | null,
): boolean {
  return dismissedIds(storage).includes(notice.id);
}

export function dismissNotice(
  notice: OssNotice,
  storage: NoticeStorage | null,
): void {
  if (storage === null) return;
  const ids = dismissedIds(storage);
  if (ids.includes(notice.id)) return;
  try {
    storage.setItem(OSS_NOTICE_STORAGE_KEY, JSON.stringify([...ids, notice.id]));
  } catch {
    return;
  }
}

export function browserStorage(): NoticeStorage | null {
  try {
    return typeof window === "undefined" ? null : (window.localStorage ?? null);
  } catch {
    return null;
  }
}
