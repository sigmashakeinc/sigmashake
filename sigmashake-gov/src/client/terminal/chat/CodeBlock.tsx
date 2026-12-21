import { useState, type CSSProperties, type JSX } from "react";
import { copyTextViaCopyEvent, hostCopy } from "../autoCopy";

function tryCopyEvent(text: string): boolean {
  try {
    return copyTextViaCopyEvent(text, document);
  } catch {
    return false;
  }
}

function copyText(text: string): Promise<boolean> {
  return tryCopyEvent(text) ? Promise.resolve(true) : hostCopy(text).catch(() => false);
}

export function CodeBlock(props: { text: string; lang?: string }): JSX.Element {
  const [copied, setCopied] = useState(false);
  return (
    <div style={WRAP}>
      <div style={BAR}>
        {props.lang ? <span style={LANG}>{props.lang}</span> : null}
        <button
          type="button"
          aria-label="Copy code"
          style={BUTTON}
          onClick={() => {
            copyText(props.text).then(setCopied);
          }}
          onMouseLeave={() => setCopied(false)}
          onBlur={() => setCopied(false)}
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
      <pre style={PRE}>
        <code>{props.text}</code>
      </pre>
    </div>
  );
}

const WRAP: CSSProperties = { display: "flex", flexDirection: "column", gap: 4, minWidth: 0 };
const BAR: CSSProperties = { display: "flex", alignItems: "center", gap: 8 };
const LANG: CSSProperties = { color: "var(--ds-text-muted)", fontSize: 12 };
const BUTTON: CSSProperties = {
  marginLeft: "auto",
  padding: "2px 8px",
  fontSize: 12,
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-subtle)",
  borderRadius: 4,
  cursor: "pointer",
};
const PRE: CSSProperties = {
  margin: 0,
  padding: 8,
  overflowX: "auto",
  background: "var(--ds-bg-canvas)",
  borderRadius: 6,
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
  whiteSpace: "pre",
};
