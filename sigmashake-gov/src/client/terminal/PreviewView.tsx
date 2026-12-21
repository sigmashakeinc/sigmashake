import { useContext, useState, type ReactElement, type ReactNode } from "react";
import { HELD_NOTE, PreviewPane } from "./PreviewPane";
import { PreviewHostContext } from "./previewHost";
import { previewForKey, restartFailureText, restartPreview, usePreviews, type ProjectPreview } from "./usePreviews";

export interface PreviewViewProps {
  projectDir: string | undefined;
  dashboardOrigin: string;
  active: boolean;
  onOpenLog: (sessionId: string) => void;
}

const ROOT_STYLE = {
  display: "flex",
  flexDirection: "column",
  flex: 1,
  minHeight: 0,
  width: "100%",
  background: "var(--color-surface-0)",
  color: "var(--ds-text-primary)",
} as const;

const NOTE_STYLE = { display: "flex", gap: 8, alignItems: "center", padding: "10px 12px" } as const;

const NO_REASON = "no live or dev script";

function Note({ text, children }: { text: string; children?: ReactNode }): ReactElement {
  return (
    <div className="term-preview-view" style={ROOT_STYLE}>
      <div role="status" style={NOTE_STYLE}>
        <span>{text}</span>
        {children}
      </div>
    </div>
  );
}

function LogButton({ preview, onOpenLog }: { preview: ProjectPreview; onOpenLog: (id: string) => void }): ReactElement {
  const sessionId = preview.sessionId;
  return (
    <button
      type="button"
      className="ss-btn"
      disabled={sessionId === null}
      onClick={() => {
        if (sessionId !== null) onOpenLog(sessionId);
      }}
    >
      Open log
    </button>
  );
}

function RunningFrame({ url, dashboardOrigin, held }: { url: string; dashboardOrigin: string; held: boolean }): ReactElement {
  const [shown, setShown] = useState(url);
  return (
    <div className="term-preview-view" style={ROOT_STYLE}>
      <PreviewPane url={shown} dashboardOrigin={dashboardOrigin} focused={false} onUrlChange={setShown} held={held} />
    </div>
  );
}

function exitedText(preview: ProjectPreview): string {
  const code = preview.exitCode === null ? "" : ` with exit code ${preview.exitCode}`;
  return `The ${preview.project} preview stopped${code}.`;
}

function ExitedNote({ preview, onOpenLog, onRestart, error }: {
  preview: ProjectPreview;
  onOpenLog: (id: string) => void;
  onRestart: () => void;
  error: string | null;
}): ReactElement {
  return (
    <Note text={exitedText(preview)}>
      <LogButton preview={preview} onOpenLog={onOpenLog} />
      <button type="button" className="ss-btn" onClick={onRestart}>
        Restart
      </button>
      {error === null ? null : <span role="alert">{error}</span>}
    </Note>
  );
}

function PreviewBody({ preview, held, dashboardOrigin, onOpenLog, onRestart, error }: {
  preview: ProjectPreview;
  held: boolean;
  dashboardOrigin: string;
  onOpenLog: (id: string) => void;
  onRestart: () => void;
  error: string | null;
}): ReactElement {
  if (preview.state === "none") return <Note text={preview.reason ?? NO_REASON} />;
  if (preview.state === "exited") {
    return <ExitedNote preview={preview} onOpenLog={onOpenLog} onRestart={onRestart} error={error} />;
  }
  if (preview.state === "running" && preview.url !== null) {
    return <RunningFrame key={preview.url} url={preview.url} dashboardOrigin={dashboardOrigin} held={held} />;
  }
  if (held) return <Note text={HELD_NOTE} />;
  return (
    <Note text={`Starting ${preview.project} preview...`}>
      <LogButton preview={preview} onOpenLog={onOpenLog} />
    </Note>
  );
}

export function PreviewView({ projectDir, dashboardOrigin, active, onOpenLog }: PreviewViewProps): ReactElement {
  const { previews, held, failed, refresh } = usePreviews(active && projectDir !== undefined);
  const [restartError, setRestartError] = useState<{ runId: string; text: string } | null>(null);
  if (projectDir === undefined) return <Note text="This session is not in a project that has a live preview." />;
  if (previews === null) return <Note text={failed ? "The preview list is not available." : "Loading preview..."} />;
  const preview = previewForKey(previews, projectDir);
  if (preview === null) return <Note text="No preview for this project yet." />;
  const runId = `${preview.key}\u001f${preview.sessionId ?? ""}`;
  const onRestart = (): void => {
    setRestartError(null);
    void restartPreview(preview.key).then((result) => {
      if (!result.ok) setRestartError({ runId, text: restartFailureText(result.status) });
      refresh();
    });
  };
  const error = restartError !== null && restartError.runId === runId ? restartError.text : null;
  return (
    <PreviewBody
      preview={preview}
      held={held}
      dashboardOrigin={dashboardOrigin}
      onOpenLog={onOpenLog}
      onRestart={onRestart}
      error={error}
    />
  );
}

export function PaneSessionPreview({ sessionId, active }: { sessionId: string; active: boolean }): ReactElement {
  const host = useContext(PreviewHostContext);
  return (
    <PreviewView
      projectDir={host.projectDirOf(sessionId)}
      dashboardOrigin={window.location.origin}
      active={active}
      onOpenLog={host.openLog}
    />
  );
}
