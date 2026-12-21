import { useState, type CSSProperties } from "react";
import { extractLoopbackUrls } from "./chatMedia";
import { ImageLightbox } from "./ImageLightbox";

export type OpenPreview = ((url: string) => void) | undefined;

const BUTTON_RESET: CSSProperties = {
  display: "block",
  maxWidth: "100%",
  padding: 0,
  margin: 0,
  background: "none",
  border: "none",
  cursor: "zoom-in",
};
const LOOPBACK_ROW: CSSProperties = { display: "flex", alignItems: "center", flexWrap: "wrap", gap: 8 };
const LOOPBACK_TEXT: CSSProperties = { color: "var(--ds-text-muted)", fontSize: 12, fontFamily: "var(--ss-font-code)" };

export function ZoomableImage({ src, alt, imgStyle }: { src: string; alt: string; imgStyle: CSSProperties }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" aria-label={`Open ${alt} in a dialog`} onClick={() => setOpen(true)} style={BUTTON_RESET}>
        <img src={src} alt={alt} style={imgStyle} />
      </button>
      {open ? <ImageLightbox src={src} alt={alt} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

function LoopbackRow({ url, onOpen }: { url: string; onOpen: (url: string) => void }) {
  return (
    <div style={LOOPBACK_ROW}>
      <span style={LOOPBACK_TEXT}>{url}</span>
      <button
        type="button"
        className="ss-btn ss-btn--sm ss-btn--secondary"
        data-testid="chat-open-browser"
        onClick={() => onOpen(url)}
      >
        Open in Browser view
      </button>
    </div>
  );
}

export function LoopbackRows({ text, onOpenPreview }: { text: string; onOpenPreview: OpenPreview }) {
  if (onOpenPreview === undefined) return null;
  return (
    <>
      {extractLoopbackUrls(text).map((url) => (
        <LoopbackRow key={url} url={url} onOpen={onOpenPreview} />
      ))}
    </>
  );
}
