import { useMemo, useState, type CSSProperties, type ReactElement } from "react";
import { fileName } from "./chatMedia";
import { lineDiff, type DiffLine } from "./lineDiff";

const PREVIEW_ROWS = 40;

const PREFIX: Record<DiffLine["kind"], string> = { same: " ", add: "+", del: "-" };

export function DiffBlock({
  path,
  oldText,
  newText,
  truncated,
}: {
  path: string;
  oldText: string;
  newText: string;
  truncated: boolean;
}): ReactElement {
  const [showAll, setShowAll] = useState(false);
  const rows = useMemo(() => lineDiff(oldText, newText), [oldText, newText]);
  const adds = rows.filter((row) => row.kind === "add").length;
  const dels = rows.filter((row) => row.kind === "del").length;
  const shown = showAll ? rows : rows.slice(0, PREVIEW_ROWS);
  return (
    <div data-testid="chat-diff" style={ROOT}>
      <div style={HEADER}>
        <span title={path}>{fileName(path)}</span>
        <span>{`+${adds} -${dels}`}</span>
      </div>
      <pre style={BODY}>
        {shown.map((row, i) => (
          <span key={i} data-row={row.kind} style={{ ...ROW, background: BG[row.kind] }}>
            {`${PREFIX[row.kind]}${row.text}`}
          </span>
        ))}
      </pre>
      {!showAll && rows.length > PREVIEW_ROWS ? (
        <button type="button" style={BUTTON} onClick={() => setShowAll(true)}>
          {`Show all ${rows.length} lines`}
        </button>
      ) : null}
      {truncated ? <div style={NOTE}>This change is long. The view does not show all of it.</div> : null}
    </div>
  );
}

const BG: Record<DiffLine["kind"], string> = {
  same: "transparent",
  add: "rgba(46,160,67,0.15)",
  del: "rgba(248,81,73,0.15)",
};
const ROOT: CSSProperties = {
  border: "1px solid var(--ds-border-subtle)",
  borderRadius: 6,
  overflow: "hidden",
  fontSize: 12,
};
const HEADER: CSSProperties = {
  display: "flex",
  justifyContent: "space-between",
  gap: 8,
  padding: "4px 8px",
  color: "var(--ds-text-secondary)",
  background: "var(--ds-bg-canvas)",
  borderBottom: "1px solid var(--ds-border-subtle)",
};
const BODY: CSSProperties = {
  margin: 0,
  padding: 8,
  overflowX: "auto",
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
  whiteSpace: "pre",
};
const ROW: CSSProperties = { display: "block" };
const BUTTON: CSSProperties = {
  margin: "4px 8px",
  padding: "2px 8px",
  font: "inherit",
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-strong)",
  borderRadius: 6,
  cursor: "pointer",
};
const NOTE: CSSProperties = { padding: "4px 8px", color: "var(--ds-text-muted)" };
