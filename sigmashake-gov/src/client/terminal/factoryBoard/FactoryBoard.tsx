import {
  type CSSProperties,
  type ReactElement,
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {type BoardLayout, type BoardRow, RATIO_MAX, RATIO_MIN} from "./boardModel";
import {createDividerController, type DividerController, sharedLayoutStore} from "./boardLayout";
import {FactoryBoardPanel, RATIO_VAR, ratioStyle} from "./FactoryBoardView";
import {useNarrowViewport} from "../useNarrowViewport";

export {
  DEFAULT_TITLE,
  FactoryBoardHeader,
  FactoryBoardPanel,
  FactoryBoardTable,
  RATIO_VAR,
  ratioStyle,
  useBoardData,
} from "./FactoryBoardView";
export type {FactoryBoardHeaderProps, FactoryBoardPanelProps, FactoryBoardTableProps} from "./FactoryBoardView";

export interface BoardDividerProps {
  readonly layout: BoardLayout;
  readonly controller: DividerController;
  readonly dividerRef: RefObject<HTMLDivElement | null>;
  readonly bodyId: string;
}

export function BoardDivider({layout, controller, dividerRef, bodyId}: BoardDividerProps): ReactElement {
  const percent = Math.round(layout.ratio * 100);
  return (
    <div
      ref={dividerRef}
      className="fb-divider"
      role="separator"
      aria-orientation="horizontal"
      aria-label="Resize factory board"
      aria-valuenow={percent}
      aria-valuemin={Math.round(RATIO_MIN * 100)}
      aria-valuemax={Math.round(RATIO_MAX * 100)}
      aria-valuetext={layout.collapsed ? "collapsed" : `${percent}%`}
      {...(layout.collapsed ? {} : {"aria-controls": bodyId})}
      tabIndex={0}
      onPointerDown={controller.onPointerDown}
      onPointerMove={controller.onPointerMove}
      onPointerUp={controller.onPointerUp}
      onPointerCancel={controller.onPointerCancel}
      onDoubleClick={controller.toggle}
      onKeyDown={controller.onKeyDown}
    />
  );
}

export interface FactoryBoardSplitProps {
  readonly windowId: string;
  readonly active: boolean;
  readonly sessionRows: readonly BoardRow[];
  readonly children: ReactNode;
}

export function FactoryBoardSplit({windowId, active, sessionRows, children}: FactoryBoardSplitProps): ReactElement {
  const store = sharedLayoutStore();
  const layout = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  const narrow = useNarrowViewport();
  useEffect(() => {
    if (narrow) return;
    void store.hydrate();
  }, [store, narrow]);
  const splitRef = useRef<HTMLDivElement | null>(null);
  const dividerRef = useRef<HTMLDivElement | null>(null);
  const latest = useRef(layout);
  latest.current = layout;
  const [controller] = useState<DividerController>(() => {
    const show = (ratio: number): void => {
      splitRef.current?.style.setProperty(RATIO_VAR, String(ratio));
      dividerRef.current?.setAttribute("aria-valuenow", String(Math.round(ratio * 100)));
    };
    return createDividerController({
      getLayout: () => latest.current,
      getSplitBox: () => splitRef.current?.getBoundingClientRect() ?? null,
      preview: show,
      restore: () => show(latest.current.ratio),
      commit: (patch) => store.commit(patch),
      requestFrame: (callback) => requestAnimationFrame(callback),
      cancelFrame: (handle) => cancelAnimationFrame(handle),
    });
  });
  const toggle = useCallback(() => controller.toggle(), [controller]);
  const bodyId = `fb-body-${windowId}`;
  const style: CSSProperties = {...ratioStyle(layout.ratio)};
  return (
    <div ref={splitRef} className="fb-split" data-collapsed={layout.collapsed ? "true" : undefined} style={style}>
      <div className="fb-slot">
        {active && !narrow ? (
          <FactoryBoardPanel sessionRows={sessionRows} collapsed={layout.collapsed} bodyId={bodyId} onToggleCollapse={toggle} />
        ) : null}
      </div>
      {narrow ? null : <BoardDivider layout={layout} controller={controller} dividerRef={dividerRef} bodyId={bodyId} />}
      <div className="fb-panes">{children}</div>
    </div>
  );
}
