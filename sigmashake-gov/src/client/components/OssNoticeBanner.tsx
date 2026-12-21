import { useState } from "react";

import { useFetch } from "../hooks/useFetch";
import {
  browserStorage,
  dismissNotice,
  isNoticeDismissed,
  pickNotice,
} from "../lib/oss-notice";
import { Alert } from "./ui/alert";
import { IconButton } from "./ui/button";

export function OssNoticeBanner() {
  const { data } = useFetch<unknown>("/api/update/status");
  const notice = pickNotice(data);
  const [dismissedNow, setDismissedNow] = useState<string[]>([]);

  if (dismissedNow.includes(notice.id)) return null;
  if (isNoticeDismissed(notice, browserStorage())) return null;

  const dismiss = () => {
    dismissNotice(notice, browserStorage());
    setDismissedNow((prev) => [...prev, notice.id]);
  };

  return (
    <Alert
      role="status"
      aria-live="polite"
      tone="info"
      data-testid="oss-notice-banner"
      action={
        <IconButton
          size="sm"
          aria-label="Dismiss notice"
          title="Dismiss this notice"
          onClick={dismiss}
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <line x1="6" y1="6" x2="18" y2="18" />
            <line x1="18" y1="6" x2="6" y2="18" />
          </svg>
        </IconButton>
      }
    >
      <span>{notice.text}</span>
    </Alert>
  );
}
