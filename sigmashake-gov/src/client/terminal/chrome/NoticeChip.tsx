import type { CSSProperties } from "react";

export type NoticeTone = "error" | "info";

const ERROR_BORDER = "color-mix(in oklab, var(--color-error) 35%, transparent)";

const chipStyle: CSSProperties = {
  position: "absolute",
  bottom: 0,
  left: 8,
  zIndex: 30,
  padding: "4px 10px",
  display: "flex",
  alignItems: "center",
  gap: 10,
  fontSize: 11,
  fontFamily: "var(--ss-font-code)",
  maxWidth: "min(560px, 90vw)",
  pointerEvents: "none",
  userSelect: "none",
};

const textStyle: CSSProperties = {
  flex: 1,
  minWidth: 0,
  whiteSpace: "nowrap",
  overflow: "hidden",
  textOverflow: "ellipsis",
};

const dismissStyle: CSSProperties = {
  background: "none",
  border: "none",
  cursor: "pointer",
  color: "var(--color-fg-3)",
  fontSize: 14,
  padding: "0 2px",
  lineHeight: 1,
  flexShrink: 0,
  pointerEvents: "auto",
};

function Glyph({ tone }: { tone: NoticeTone }) {
  const style: CSSProperties =
    tone === "error"
      ? {
          color: "var(--ds-text-primary)",
          textDecoration: "underline",
          textDecorationColor: "var(--color-error)",
          textDecorationThickness: "2px",
          textUnderlineOffset: "2px",
          flexShrink: 0,
        }
      : { color: "var(--ds-text-primary)", flexShrink: 0 };
  return (
    <span aria-hidden="true" style={style}>
      {tone === "error" ? "!" : "i"}
    </span>
  );
}

export function NoticeChip({
  notice,
  onDismiss,
  tone = "error",
}: {
  notice: string;
  onDismiss: () => void;
  tone?: NoticeTone;
}) {
  return (
    <div
      className="ghostmux-popup"
      data-notice-tone={tone}
      style={tone === "error" ? { ...chipStyle, borderColor: ERROR_BORDER } : chipStyle}
    >
      <Glyph tone={tone} />
      <span style={textStyle} title={notice}>
        {notice}
      </span>
      <button onClick={onDismiss} style={dismissStyle} aria-label="Dismiss" title="Dismiss">
        x
      </button>
    </div>
  );
}

export interface NoticeSlotProps {
  text: string | null;
  tone: NoticeTone;
  count: number;
  onDismiss: () => void;
}

export function NoticeSlot({ text, tone, count, onDismiss }: NoticeSlotProps) {
  return text === null ? null : <NoticeChip key={count} notice={text} tone={tone} onDismiss={onDismiss} />;
}
