import { useEffect, useRef, useState } from "react";
import type { NoticeTone } from "./NoticeChip";

export interface NoticeSource {
  text: string | null;
  tone: NoticeTone;
  count?: number;
}

export interface Announcement {
  text: string;
  tone: NoticeTone;
  key: number;
  owner: number;
}

const NO_ANNOUNCEMENT: Announcement = { text: "", tone: "info", key: 0, owner: -1 };

function signature(source: NoticeSource): string {
  return source.text === null ? "" : `${source.count ?? 0}\u0001${source.tone}\u0001${source.text}`;
}

export function nextAnnouncement(
  previous: readonly string[],
  sources: readonly NoticeSource[],
  current: Announcement,
): Announcement {
  let next = current;
  sources.forEach((source, index) => {
    if (signature(source) === (previous[index] ?? "")) return;
    if (source.text !== null) next = { text: source.text, tone: source.tone, owner: index, key: next.key + 1 };
    else if (next.owner === index) next = { ...next, text: "", owner: -1 };
  });
  return next;
}

export function useNoticeAnnouncement(sources: readonly NoticeSource[]): Announcement {
  const [announcement, setAnnouncement] = useState<Announcement>(NO_ANNOUNCEMENT);
  const seen = useRef<readonly string[]>([]);
  const shown = useRef<Announcement>(NO_ANNOUNCEMENT);
  const latest = useRef(sources);
  latest.current = sources;
  const joined = sources.map(signature).join("\u0000");
  useEffect(() => {
    const next = nextAnnouncement(seen.current, latest.current, shown.current);
    seen.current = latest.current.map(signature);
    shown.current = next;
    setAnnouncement(next);
  }, [joined]);
  return announcement;
}

export function NoticeLiveRegions({ announcement }: { announcement: Announcement }) {
  const isError = announcement.tone === "error";
  return (
    <>
      <div role="status" aria-live="polite" className="sr-only" data-testid="notice-live-region">
        <span key={announcement.key}>{isError ? "" : announcement.text}</span>
      </div>
      <div role="alert" aria-live="assertive" className="sr-only" data-testid="notice-alert-region">
        <span key={announcement.key}>{isError ? announcement.text : ""}</span>
      </div>
    </>
  );
}
