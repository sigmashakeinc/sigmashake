import { createContext, useMemo } from "react";
import { registerPreviewOfSession } from "./previewSessions";

export interface PreviewHost {
  projectDirOf: (sessionId: string) => string | undefined;
  openLog: (sessionId: string) => void;
}

export const NO_PREVIEW_HOST: PreviewHost = {
  projectDirOf: () => undefined,
  openLog: () => undefined,
};

export const PreviewHostContext = createContext<PreviewHost>(NO_PREVIEW_HOST);

export function usePreviewHost(
  sessions: readonly { readonly id: string; readonly projectDir?: string | undefined }[],
  openWindow: (sessionId: string) => void,
): PreviewHost {
  return useMemo(
    () => ({
      projectDirOf: (sessionId: string) => {
        const dir = sessions.find((row) => row.id === sessionId)?.projectDir;
        return typeof dir === "string" && dir !== "" ? dir : undefined;
      },
      openLog: (sessionId: string) => {
        registerPreviewOfSession(sessionId);
        openWindow(sessionId);
      },
    }),
    [sessions, openWindow],
  );
}
