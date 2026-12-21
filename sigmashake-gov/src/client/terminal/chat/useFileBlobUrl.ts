import { useCallback, useEffect, useState } from "react";
import { fetchChatFile } from "./chatApi";

export type FileBlobState =
  | { phase: "idle" }
  | { phase: "loading" }
  | { phase: "ready"; url: string }
  | { phase: "error"; status: number | null };

export interface FileBlobHandle {
  state: FileBlobState;
  retry: () => void;
}

const IDLE: FileBlobState = { phase: "idle" };
const LOADING: FileBlobState = { phase: "loading" };
const OCTET_STREAM = "application/octet-stream";

function retype(blob: Blob, download: boolean): Blob {
  return download ? new Blob([blob], { type: OCTET_STREAM }) : blob;
}

function loadBlob(
  sessionId: string,
  path: string,
  download: boolean,
  setState: (state: FileBlobState) => void,
): () => void {
  let stopped = false;
  let objectUrl: string | null = null;
  const ctrl = new AbortController();
  setState(LOADING);
  void fetchChatFile(sessionId, path, ctrl.signal).then((res) => {
    if (stopped) return;
    if (res.kind !== "success") {
      setState({ phase: "error", status: res.status });
      return;
    }
    objectUrl = URL.createObjectURL(retype(res.blob, download));
    setState({ phase: "ready", url: objectUrl });
  });
  return () => {
    stopped = true;
    ctrl.abort();
    if (objectUrl !== null) URL.revokeObjectURL(objectUrl);
  };
}

export function useFileBlobUrl(
  sessionId: string,
  path: string,
  enabled: boolean,
  download = false,
): FileBlobHandle {
  const [state, setState] = useState<FileBlobState>(IDLE);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled) {
      setState(IDLE);
      return;
    }
    return loadBlob(sessionId, path, download, setState);
  }, [sessionId, path, enabled, download, attempt]);
  const retry = useCallback(() => setAttempt((n) => n + 1), []);
  return { state, retry };
}
