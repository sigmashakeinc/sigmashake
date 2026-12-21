import "./factoryBoardView.css";
import {
  type ReactElement,
  memo,
  useState,
  useSyncExternalStore,
} from "react";
import {
  type BoardRow,
  type BoardSnapshot,
  COLUMNS,
  EMPTY_CELL,
  GROUP_LABEL,
  NO_SORT,
  type SortKey,
  type SortState,
  TONE_GLYPH,
  type ViewGroup,
  ageText,
  applyView,
  ariaSortOf,
  buildGroups,
  nextSort,
  progressPercent,
  progressText,
  rowCountText,
  sameRows,
} from "./boardModel";
import {type BoardStore, sharedBoardStore} from "./boardStore";
import {RunStepper} from "./RunStepper";

export const RATIO_VAR = "--fb-ratio";

export function ratioStyle(ratio: number): Record<string, string> {
  return {[RATIO_VAR]: String(ratio)};
}

export const DEFAULT_TITLE = "Factory board";

const SORT_ARROW: Readonly<Record<"ascending" | "descending" | "none", string>> = {
  ascending: " ▲",
  descending: " ▼",
  none: "",
};

export interface FactoryBoardTableProps {
  readonly groups: readonly ViewGroup[];
  readonly sort: SortState;
  readonly nowMs: number;
  readonly bodyId: string;
  readonly onSort: (key: SortKey) => void;
}

export function FactoryBoardTable({groups, sort, nowMs, bodyId, onSort}: FactoryBoardTableProps): ReactElement {
  return (
    <div id={bodyId} className="fb-scroll" role="region" aria-label="Factory board rows" tabIndex={0}>
      <table className="fb-table">
        <thead>
          <tr>
            {COLUMNS.map((column) => {
              const state = ariaSortOf(sort, column.key);
              return (
                <th key={column.key} scope="col" aria-sort={state}>
                  <button type="button" className="fb-sort" onClick={() => onSort(column.key)}>
                    {column.label}
                    <span aria-hidden="true">{SORT_ARROW[state]}</span>
                  </button>
                </th>
              );
            })}
          </tr>
        </thead>
        {groups.map((group) => (
          <tbody key={group.id} className="fb-group" data-group={group.id}>
            <tr className="fb-group-row">
              <th scope="rowgroup" colSpan={COLUMNS.length}>
                <span className="fb-group-name">{group.label}</span>
                <span className="fb-group-count">{rowCountText(group)}</span>
                <span className="fb-group-tones">
                  {group.counts.red} red {"·"} {group.counts.amber} amber {"·"} {group.counts.green} green
                </span>
              </th>
            </tr>
            {group.rows.map((row) => (
              <BoardRowView key={row.id} row={row} nowMs={nowMs} />
            ))}
          </tbody>
        ))}
      </table>
    </div>
  );
}

function BoardRowView({row, nowMs}: {row: BoardRow; nowMs: number}): ReactElement {
  return (
    <tr className="fb-row" data-tone={row.tone}>
      <td className="fb-component">
        {row.href === undefined ? (
          row.component
        ) : (
          <a
            className="fb-link"
            href={row.href}
            target="_blank"
            rel="noopener noreferrer"
            title="Open in SS Terminal"
            aria-label={`Open ${row.component} in SS Terminal`}
          >
            {row.component}
          </a>
        )}
      </td>
      <td className="fb-groupcell">{row.groupText}</td>
      <td className="fb-state" data-tone={row.tone}>
        <span className="fb-glyph" aria-hidden="true">
          {TONE_GLYPH[row.tone]}
        </span>{" "}
        <span className="fb-state-label">{row.state}</span>
      </td>
      <td className="fb-progress">
        {row.run === undefined ? (
          <>
            {row.progress === null ? null : (
              <span className="fb-bar" aria-hidden="true">
                <span style={{width: `${progressPercent(row.progress)}%`}} />
              </span>
            )}
            <span className="fb-progress-text">{progressText(row.progress)}</span>
          </>
        ) : (
          <RunStepper run={row.run} />
        )}
      </td>
      <td className="fb-detail" title={row.detail}>
        {row.detail === "" ? EMPTY_CELL : row.detail}
      </td>
      <td className="fb-updated">{ageText(row.updatedAt, nowMs)}</td>
    </tr>
  );
}

export interface FactoryBoardHeaderProps {
  readonly collapsed: boolean;
  readonly redOnly: boolean;
  readonly summary: string;
  readonly bodyId: string;
  readonly onToggleRed: () => void;
  readonly onToggleCollapse?: () => void;
  readonly title?: string;
}

export function FactoryBoardHeader(props: FactoryBoardHeaderProps): ReactElement {
  const {collapsed, redOnly, summary, bodyId, onToggleRed, onToggleCollapse, title = DEFAULT_TITLE} = props;
  return (
    <div className="fb-header">
      <span className="fb-title">{title}</span>
      <span className="fb-summary">{summary}</span>
      <button type="button" className="fb-filter" aria-pressed={redOnly} onClick={onToggleRed}>
        Red only
      </button>
      {onToggleCollapse === undefined ? null : (
        <button
          type="button"
          className="fb-collapse"
          aria-expanded={!collapsed}
          {...(collapsed ? {} : {"aria-controls": bodyId})}
          aria-label={collapsed ? "Expand factory board" : "Collapse factory board"}
          onClick={onToggleCollapse}
        >
          <span aria-hidden="true">{collapsed ? "▾" : "▴"}</span>
        </button>
      )}
    </div>
  );
}

export function useBoardData(store: BoardStore = sharedBoardStore()): BoardSnapshot {
  return useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
}

export interface FactoryBoardPanelProps {
  readonly sessionRows: readonly BoardRow[];
  readonly collapsed: boolean;
  readonly bodyId: string;
  readonly onToggleCollapse?: () => void;
  readonly store?: BoardStore;
  readonly sessionsLabel?: string;
  readonly title?: string;
}

function PanelInner({
  sessionRows,
  collapsed,
  bodyId,
  onToggleCollapse,
  store,
  sessionsLabel = GROUP_LABEL.window,
  title = DEFAULT_TITLE,
}: FactoryBoardPanelProps): ReactElement {
  const snapshot = useBoardData(store);
  const [sort, setSort] = useState<SortState>(NO_SORT);
  const [redOnly, setRedOnly] = useState(false);
  const nowMs = Date.now();
  const groups = buildGroups(sessionRows, snapshot, sessionsLabel, nowMs);
  const view = applyView(groups, sort, redOnly);
  const red = view.reduce((sum, group) => sum + group.counts.red, 0);
  const total = view.reduce((sum, group) => sum + group.total, 0);
  return (
    <section className="fb-board" aria-label="Factory board">
      <FactoryBoardHeader
        collapsed={collapsed}
        redOnly={redOnly}
        summary={`${total} rows · ${red} red`}
        bodyId={bodyId}
        onToggleRed={() => setRedOnly((value) => !value)}
        title={title}
        {...(onToggleCollapse === undefined ? {} : {onToggleCollapse})}
      />
      {collapsed ? null : (
        <FactoryBoardTable
          groups={view}
          sort={sort}
          nowMs={nowMs}
          bodyId={bodyId}
          onSort={(key) => setSort((current) => nextSort(current, key))}
        />
      )}
    </section>
  );
}

export const FactoryBoardPanel = memo(
  PanelInner,
  (a, b) =>
    a.collapsed === b.collapsed &&
    a.bodyId === b.bodyId &&
    a.onToggleCollapse === b.onToggleCollapse &&
    a.store === b.store &&
    a.sessionsLabel === b.sessionsLabel &&
    a.title === b.title &&
    sameRows(a.sessionRows, b.sessionRows),
);
