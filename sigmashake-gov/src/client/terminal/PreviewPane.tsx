import {
  useEffect,
  useId,
  useRef,
  useState,
  type ChangeEvent,
  type IframeHTMLAttributes,
  type KeyboardEvent,
  type ReactElement,
} from "react";
import { checkPreviewUrl, type PreviewUrlCheck, type PreviewUrlRefusal } from "./previewUrl";

export interface PreviewPaneProps {
  url: string;
  dashboardOrigin: string;
  focused: boolean;
  onUrlChange: (url: string) => void;
  held?: boolean;
}

export const HELD_NOTE = "Loopback preview is not available in store builds.";

const EXAMPLE_URL = "http://127.0.0.1:8080/preview.html";

const REFUSAL_TEXT: Record<PreviewUrlRefusal, string> = {
  empty: "Enter a loopback address.",
  syntax: "The address is not a valid URL.",
  scheme: "Only http:// addresses are allowed.",
  host: "Only 127.0.0.1 and localhost are allowed.",
  port: "The address needs a port from 1 to 65535.",
  credentials: "The address must not hold a user name or password.",
  self: "This address is the dashboard itself. Use another port.",
};

type CredentiallessFrameProps = IframeHTMLAttributes<HTMLIFrameElement> & { credentialless?: string };

const ROOT_STYLE = {
  display: "flex",
  flexDirection: "column",
  width: "100%",
  height: "100%",
  minHeight: 0,
  background: "var(--color-surface-0)",
  color: "var(--ds-text-primary)",
} as const;

const BAR_STYLE = { display: "flex", gap: 6, padding: 6, alignItems: "center" } as const;
const INPUT_STYLE = { flex: 1, minWidth: 0, fontFamily: "var(--font-mono)" } as const;
const NOTE_STYLE = { padding: "6px 10px", color: "var(--ds-text-muted)" } as const;
const ERROR_STYLE = { padding: "6px 10px", color: "var(--ds-text-primary)", borderLeft: "3px solid var(--color-error)" } as const;
const CREDENTIALLESS: CredentiallessFrameProps = { credentialless: "" };
const FRAME_STYLE = { flex: 1, minHeight: 0, width: "100%", border: 0, background: "#fff" } as const;

function visibleRefusal(draftRefusal: PreviewUrlRefusal | null, check: PreviewUrlCheck): PreviewUrlRefusal | null {
  if (draftRefusal !== null) return draftRefusal;
  return check.ok || check.reason === "empty" ? null : check.reason;
}

function usePreviewDraft(url: string, dashboardOrigin: string, onUrlChange: (url: string) => void) {
  const [draft, setDraft] = useState(url);
  const [draftRefusal, setDraftRefusal] = useState<PreviewUrlRefusal | null>(null);

  useEffect(() => {
    setDraft(url);
    setDraftRefusal(null);
  }, [url]);

  const commit = (): void => {
    const next = checkPreviewUrl(draft, dashboardOrigin);
    setDraftRefusal(next.ok ? null : next.reason);
    if (next.ok) onUrlChange(next.url);
  };

  const revert = (): void => {
    setDraft(url);
    setDraftRefusal(null);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (event.key !== "Enter" && event.key !== "Escape") return;
    event.preventDefault();
    if (event.key === "Enter") commit();
    else revert();
  };

  const onChange = (event: ChangeEvent<HTMLInputElement>): void => {
    setDraft(event.target.value);
    setDraftRefusal(null);
  };

  return { draft, draftRefusal, onKeyDown, onChange };
}

export function PreviewPane({ held, ...rest }: PreviewPaneProps): ReactElement {
  if (held === true) {
    return (
      <div className="term-preview-pane" style={ROOT_STYLE}>
        <div role="status" style={NOTE_STYLE}>
          {HELD_NOTE}
        </div>
      </div>
    );
  }
  return <PreviewPaneBody {...rest} />;
}

function PreviewPaneBody({ url, dashboardOrigin, focused, onUrlChange }: Omit<PreviewPaneProps, "held">): ReactElement {
  const [reloads, setReloads] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const statusId = useId();
  const { draft, draftRefusal, onKeyDown, onChange } = usePreviewDraft(url, dashboardOrigin, onUrlChange);
  const check = checkPreviewUrl(url, dashboardOrigin);
  const empty = !check.ok && check.reason === "empty";
  const refusal = visibleRefusal(draftRefusal, check);

  useEffect(() => {
    if (focused && empty) inputRef.current?.focus();
  }, [focused, empty]);

  return (
    <div className="term-preview-pane" style={ROOT_STYLE}>
      <div style={BAR_STYLE}>
        <input
          ref={inputRef}
          className="ss-input"
          style={INPUT_STYLE}
          type="text"
          spellCheck={false}
          autoComplete="off"
          aria-label="Preview address"
          aria-invalid={refusal === null ? undefined : true}
          aria-describedby={refusal === null ? undefined : statusId}
          placeholder={EXAMPLE_URL}
          value={draft}
          onChange={onChange}
          onKeyDown={onKeyDown}
        />
        <button
          type="button"
          className="ss-iconbtn term-pane-btn"
          aria-label="Reload preview"
          title="Reload preview"
          disabled={!check.ok}
          onClick={() => setReloads((count) => count + 1)}
        >
          {"↻"}
        </button>
      </div>
      <div id={statusId} role="status" style={refusal === null ? undefined : ERROR_STYLE}>
        {refusal === null ? "" : REFUSAL_TEXT[refusal]}
      </div>
      {empty && refusal === null ? (
        <div style={NOTE_STYLE}>Type a loopback address and press Enter, for example {EXAMPLE_URL}</div>
      ) : null}
      {check.ok ? (
        <iframe
          key={reloads}
          {...CREDENTIALLESS}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          allow=""
          title={"Loopback preview: " + check.url}
          src={check.url}
          style={FRAME_STYLE}
        />
      ) : null}
    </div>
  );
}
