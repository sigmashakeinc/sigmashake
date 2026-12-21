import { hydrateMux, type PaneTree } from "./paneTree";
import type { SocketStatus } from "./useTerminalSocket";

export function shouldShowPaneSkeleton(status: SocketStatus, replayed: boolean): boolean {
  return !replayed && (status === "connecting" || status === "reconnecting");
}

export function skeletonTreeOf(rawLayout: unknown): PaneTree | null {
  try {
    const state = hydrateMux(rawLayout, new Set());
    if (!state) return null;
    const win = state.windows.find((w) => w.id === state.activeWindowId) ?? state.windows[0];
    return win ? win.root : null;
  } catch {
    return null;
  }
}

export function PaneReattachBar() {
  return (
    <div
      className="term-reattach-bar"
      role="progressbar"
      aria-label="Reconnecting"
      data-testid="term-reattach-bar"
    />
  );
}

export function PaneSkeleton() {
  return (
    <div className="term-skel" data-testid="term-pane-skeleton">
      <span className="sr-only">Loading terminal</span>
      <div className="term-skel__body shimmer" aria-hidden="true" />
    </div>
  );
}

function SkeletonTree({ tree }: { tree: PaneTree }) {
  if (tree.type === "leaf") {
    return <div className="term-skel__leaf shimmer" />;
  }
  const first = Math.round(tree.ratio * 1000) / 10;
  return (
    <div className="term-skel__split" data-dir={tree.direction}>
      <div className="term-skel__cell" style={{ flex: `${first} 1 0` }}>
        <SkeletonTree tree={tree.first} />
      </div>
      <div className="term-skel__cell" style={{ flex: `${100 - first} 1 0` }}>
        <SkeletonTree tree={tree.second} />
      </div>
    </div>
  );
}

export function LayoutSkeleton({ tree }: { tree: PaneTree | null }) {
  return (
    <div className="term-skel term-skel--page" role="status" data-testid="term-layout-skeleton">
      <span className="sr-only">Loading terminal</span>
      <div className="term-skel__layout" aria-hidden="true">
        {tree ? <SkeletonTree tree={tree} /> : <div className="term-skel__leaf shimmer" />}
      </div>
    </div>
  );
}
