import { Fragment, useEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";
import { after } from "../../lib/timers";
import { BackgroundLayer } from "../BackgroundLayer";
import type { TerminalBackground } from "../background";
import { PaneControls } from "../PaneControls";
import { demoBackground } from "./demoBackground";
import { DemoXterm, type DemoXtermHandle } from "./DemoXterm";
import {
  SCREENPLAY,
  advanceCursor,
  boundedStepText,
  currentStep,
  paneIdsForLayout,
  resetCursor,
  stepDelayMs,
  type DemoCallout,
  type DemoLayoutId,
  type DemoPaneId,
} from "./screenplay";

const HIDDEN_POLL_MS = 250;

function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(false);

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return;
    }
    const mql = window.matchMedia("(prefers-reduced-motion: reduce)");
    setReduced(mql.matches);

    const onChange = () => setReduced(mql.matches);
    if (typeof mql.addEventListener === "function") {
      mql.addEventListener("change", onChange);
      return () => mql.removeEventListener("change", onChange);
    }
    mql.addListener(onChange);
    return () => mql.removeListener(onChange);
  }, []);

  return reduced;
}

const STATIC_FRAME_TEXT = SCREENPLAY.filter(
  (s) => s.pane === "main" && s.text !== "" && !s.callout,
)
  .slice(0, 4)
  .map((s) => s.text)
  .join("");

const paneFillStyle: CSSProperties = {
  position: "relative",
  width: "100%",
  height: "100%",
  overflow: "hidden",
};

const noop = () => {};

function DemoPaneSlot({
  paneRef,
}: {
  paneRef: (handle: DemoXtermHandle | null) => void;
}) {
  const [hovered, setHovered] = useState(false);
  return (
    <div
      className="ghostmux-pane-host"
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
    >
      <PaneControls
        zoomed={false}
        revealed={hovered}
        attentionReason="none"
        onSplitRight={noop}
        onSplitDown={noop}
        onZoom={noop}
        onRefresh={noop}
        onClose={noop}
        governed={true}
        onToggleGoverned={noop}
      />
      <DemoXterm ref={paneRef} className="ghostmux-pane" />
    </div>
  );
}

const verticalGutter: CSSProperties = { width: 4, flexShrink: 0 };
const horizontalGutter: CSSProperties = { height: 4, flexShrink: 0 };

function DemoPaneLayout({
  layout,
  registerPaneRef,
}: {
  layout: DemoLayoutId;
  registerPaneRef: (id: DemoPaneId) => (handle: DemoXtermHandle | null) => void;
}) {
  const visible = paneIdsForLayout(layout);
  const showRight = visible.includes("right-top");
  const showRightBottom = visible.includes("right-bottom");

  return (
    <div style={{ display: "flex", width: "100%", height: "100%" }}>
      <div style={{ ...paneFillStyle, flex: 1 }}>
        <DemoPaneSlot paneRef={registerPaneRef("main")} />
      </div>
      {showRight && (
        <>
          <div className="ghostmux-pane-split" style={verticalGutter} />
          <div style={{ display: "flex", flexDirection: "column", flex: 1, minWidth: 0 }}>
            <div style={{ ...paneFillStyle, flex: 1 }}>
              <DemoPaneSlot paneRef={registerPaneRef("right-top")} />
            </div>
            {showRightBottom && (
              <>
                <div className="ghostmux-pane-split" style={horizontalGutter} />
                <div style={{ ...paneFillStyle, flex: 1 }}>
                  <DemoPaneSlot paneRef={registerPaneRef("right-bottom")} />
                </div>
              </>
            )}
          </div>
        </>
      )}
    </div>
  );
}

function CalloutOverlay({ callout }: { callout: DemoCallout | null }) {
  if (!callout) return null;
  const chips = callout.text.split(" then ");
  return (
    <div className="ghostmux-keycast" aria-hidden="true">
      {chips.map((chipText, i) => (
        <Fragment key={i}>
          {i > 0 && <span className="ghostmux-keycast__sep" aria-hidden="true"> </span>}
          <span className="ghostmux-keycast__chip">{chipText}</span>
        </Fragment>
      ))}
    </div>
  );
}

type PaneRefs = { current: Partial<Record<DemoPaneId, DemoXtermHandle | null>> };

function applyScreenplayStep(
  paneRefs: PaneRefs,
  cursor: ReturnType<typeof resetCursor>,
  setLayout: (layout: DemoLayoutId) => void,
  setCallout: (callout: DemoCallout | null) => void,
): void {
  const step = currentStep(SCREENPLAY, cursor);
  if (!step) return;
  for (const id of step.resetPanes ?? []) {
    paneRefs.current[id]?.reset();
  }
  if (step.layout) setLayout(step.layout);
  setCallout(step.callout ?? null);
  const text = boundedStepText(step.text);
  if (text) {
    paneRefs.current[step.pane]?.write(text);
  }
}

function startScreenplay(
  paneRefs: PaneRefs,
  setLayout: (layout: DemoLayoutId) => void,
  setCallout: (callout: DemoCallout | null) => void,
): () => void {
  let cancelled = false;
  let cancelTimer: (() => void) | null = null;
  let cursor = resetCursor();

  function tick(): void {
    if (cancelled) return;
    if (document.hidden) {
      cancelTimer = after(HIDDEN_POLL_MS, tick);
      return;
    }
    applyScreenplayStep(paneRefs, cursor, setLayout, setCallout);
    const delay = stepDelayMs(currentStep(SCREENPLAY, cursor));
    cancelTimer = after(delay, () => {
      cursor = advanceCursor(SCREENPLAY, cursor);
      tick();
    });
  }

  tick();

  return () => {
    cancelled = true;
    if (cancelTimer !== null) cancelTimer();
  };
}

export function TerminalDemo() {
  const reducedMotion = usePrefersReducedMotion();
  const [layout, setLayout] = useState<DemoLayoutId>("single");
  const [callout, setCallout] = useState<DemoCallout | null>(null);

  const paneRefs = useRef<Partial<Record<DemoPaneId, DemoXtermHandle | null>>>({});
  const registerPaneRef = (id: DemoPaneId) => (handle: DemoXtermHandle | null) => {
    paneRefs.current[id] = handle;
  };

  useEffect(() => {
    if (!reducedMotion) return;
    setLayout("single");
    setCallout(null);
    paneRefs.current.main?.write(STATIC_FRAME_TEXT);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reducedMotion]);

  useEffect(() => {
    if (reducedMotion) return;
    return startScreenplay(paneRefs, setLayout, setCallout);
  }, [reducedMotion]);

  const effectiveLayout: DemoLayoutId = reducedMotion ? "single" : layout;
  const background: TerminalBackground = demoBackground(reducedMotion);

  return (
    <div
      role="img"
      aria-label="Live demo of the SigmaShake governed terminal: real pane splits, an AI coding agent launch, and a dangerous command blocked by a live governance rule."
      style={{ position: "relative", width: "100%", height: "100%", overflow: "hidden" }}
    >
      <div
        className="ghostmux-pane-area"
        aria-hidden="true"
        style={{ position: "absolute", inset: 0, overflow: "hidden" }}
      >
        <BackgroundLayer background={background} />
        <DemoPaneLayout layout={effectiveLayout} registerPaneRef={registerPaneRef} />
        {!reducedMotion && <CalloutOverlay callout={callout} />}
      </div>
    </div>
  );
}

TerminalDemo.displayName = "TerminalDemo";
