import { useEffect, useRef, type CSSProperties, type MouseEvent } from "react";

export function ImageLightbox({ src, alt, onClose }: { src: string; alt: string; onClose: () => void }) {
  const closeRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    closeRef.current?.focus();
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

  const stop = (e: MouseEvent<HTMLImageElement>) => {
    e.stopPropagation();
  };

  const closeFromButton = (e: MouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    onClose();
  };

  return (
    <div role="dialog" aria-modal="true" aria-label={alt} style={BACKDROP} onClick={onClose}>
      <button ref={closeRef} type="button" aria-label="Close image" style={CLOSE} onClick={closeFromButton}>
        ×
      </button>
      <img src={src} alt={alt} style={IMAGE} onClick={stop} />
    </div>
  );
}

const BACKDROP: CSSProperties = {
  position: "fixed",
  inset: 0,
  zIndex: 1000,
  display: "flex",
  alignItems: "center",
  justifyContent: "center",
  background: "rgba(0, 0, 0, 0.85)",
};
const IMAGE: CSSProperties = { maxWidth: "95%", maxHeight: "95%", objectFit: "contain" };
const CLOSE: CSSProperties = {
  position: "absolute",
  top: 12,
  right: 12,
  font: "inherit",
  fontSize: 24,
  lineHeight: 1,
  color: "#fff",
  background: "transparent",
  border: "none",
  cursor: "pointer",
};
