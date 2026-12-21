import type { MuxAction } from "./keymap/types";
import type { WhichKeyItem } from "./whichKey";

export interface WhichKeyPopupProps {
  visible: boolean;
  leaderLabel: string;
  items: WhichKeyItem[];
  filteredItems?: WhichKeyItem[];
  ghostAnchor?: { left: number; top: number } | null;
  pendingChords?: string[];
  searchQuery?: string;
  highlightIndex?: number;
}

type GroupId = "windows" | "panes" | "copy" | "sessions" | "view";

const GROUP_ORDER: GroupId[] = ["windows", "panes", "copy", "sessions", "view"];

const GROUP_TITLE: Record<GroupId, string> = {
  windows: "Windows",
  panes: "Panes",
  copy: "Copy & search",
  sessions: "Sessions & Claude",
  view: "View & terminal",
};

const ACTION_GROUP: Record<MuxAction, GroupId> = {
  "new-window": "windows",
  "close-window": "windows",
  "next-window": "windows",
  "prev-window": "windows",
  "last-window": "windows",
  "rename-window": "windows",
  "select-window": "windows",
  "find-window": "windows",
  "split-h": "panes",
  "split-v": "panes",
  "pane-left": "panes",
  "pane-right": "panes",
  "pane-up": "panes",
  "pane-down": "panes",
  "zoom-pane": "panes",
  "close-pane": "panes",
  "swap-pane": "panes",
  "resize-left": "panes",
  "resize-right": "panes",
  "resize-up": "panes",
  "resize-down": "panes",
  "copy-mode": "copy",
  "copy-selection": "copy",
  "select-all": "copy",
  "cancel": "copy",
  "search": "copy",
  "session-list": "sessions",
  "choose-tree": "sessions",
  "detach": "sessions",
  "grid": "sessions",
  "new-claude": "sessions",
  "next-waiting": "sessions",
  "run-checks": "sessions",
  "command-palette": "sessions",
  "clear": "view",
  "redraw": "view",
  "show-help": "view",
  "cycle-pane-view": "view",
};

function itemsToShow(
  searching: boolean,
  items: WhichKeyItem[],
  filteredItems: WhichKeyItem[] | undefined,
): WhichKeyItem[] {
  if (searching) return filteredItems ?? [];
  return filteredItems && filteredItems.length > 0 ? filteredItems : items;
}

function titleRow(
  leaderLabel: string,
  pendingChords: string[],
  searching: boolean,
  searchQuery: string,
) {
  return (
    <div className="ghostmux-whichkey-title">
      <kbd className="ss-kbd ghostmux-whichkey-leader-kbd">{leaderLabel}</kbd>
      {pendingChords.map((chord, i) => (
        <kbd key={`pending-${i}`} className="ss-kbd ghostmux-whichkey-leader-kbd">
          {chord}
        </kbd>
      ))}
      <span className="ghostmux-whichkey-title-arrow">→</span>
      {searching ? (
        <kbd
          className="ss-kbd ghostmux-whichkey-leader-kbd ghostmux-whichkey-search-kbd"
          aria-label={`Search: ${searchQuery}`}
        >
          /{searchQuery}
        </kbd>
      ) : (
        <span className="ghostmux-whichkey-title-suffix">…</span>
      )}
    </div>
  );
}

function rowNode(item: WhichKeyItem, rowId: string | undefined, active: boolean) {
  return (
    <div
      key={`${item.keys}:${item.label}`}
      id={rowId}
      className={"ghostmux-whichkey-item" + (active ? " ghostmux-whichkey-item--active" : "")}
      role={rowId === undefined ? undefined : "option"}
      aria-selected={rowId === undefined ? undefined : active}
    >
      <kbd className="ss-kbd ghostmux-whichkey-kbd">{item.keys}</kbd>
      <span className="ghostmux-whichkey-item-label">{item.label}</span>
    </div>
  );
}

function groupOf(item: WhichKeyItem): GroupId {
  return item.action === undefined ? "view" : ACTION_GROUP[item.action];
}

function groupedItems(items: WhichKeyItem[]) {
  return GROUP_ORDER.map((id) => ({
    id,
    title: GROUP_TITLE[id],
    rows: items.filter((item) => groupOf(item) === id),
  })).filter((group) => group.rows.length > 0);
}

function groupsNode(items: WhichKeyItem[]) {
  return (
    <div className="ghostmux-whichkey-groups">
      {groupedItems(items).map((group) => (
        <section key={group.id} className="ghostmux-whichkey-group" data-group={group.id} aria-label={group.title}>
          <div className="ghostmux-whichkey-group-title" aria-hidden="true">{group.title}</div>
          {group.rows.map((item) => rowNode(item, undefined, false))}
        </section>
      ))}
    </div>
  );
}

function listNode(displayItems: WhichKeyItem[], highlightIndex: number) {
  return (
    <div className="ghostmux-whichkey-list" role="listbox">
      {displayItems.map((item, i) =>
        rowNode(item, `ghostmux-whichkey-row-${i}`, i === highlightIndex),
      )}
    </div>
  );
}

function itemGrid(
  displayItems: WhichKeyItem[],
  searching: boolean,
  searchQuery: string,
  highlightIndex: number,
) {
  if (displayItems.length === 0) {
    return (
      <div className="ghostmux-whichkey-empty">
        {searching ? `No commands match "${searchQuery}"` : "No bindings defined"}
      </div>
    );
  }
  return searching ? listNode(displayItems, highlightIndex) : groupsNode(displayItems);
}

function ghostHint(ghostAnchor: { left: number; top: number } | null | undefined, ghostText: string) {
  if (!ghostAnchor || ghostText.length === 0) return null;
  return (
    <div
      aria-hidden="true"
      className="ghostmux-whichkey-ghost"
      style={{ left: ghostAnchor.left, top: ghostAnchor.top }}
    >
      {ghostText}
    </div>
  );
}

export function WhichKeyPopup({
  visible,
  leaderLabel,
  items,
  filteredItems,
  ghostAnchor,
  pendingChords = [],
  searchQuery = "",
  highlightIndex = 0,
}: WhichKeyPopupProps) {
  if (!visible) return null;

  const searching = searchQuery.length > 0;
  const displayItems = itemsToShow(searching, items, filteredItems);

  const ghostKeys = displayItems.slice(0, 8).map((i) => i.keys);
  const ghostText = ghostKeys.join(" · ");

  const activeDescendantId =
    searching && displayItems.length > 0 ? `ghostmux-whichkey-row-${highlightIndex}` : undefined;

  return (
    <>
      <div className="ghostmux-whichkey-anchor" aria-hidden="false">
        <div
          className="ghostmux-whichkey-popup"
          role="dialog"
          aria-label={`Keybinding helper: ${leaderLabel}`}
          aria-modal="false"
          aria-activedescendant={activeDescendantId}
          style={{ fontFamily: "var(--ss-font-code)" }}
        >
          {titleRow(leaderLabel, pendingChords, searching, searchQuery)}

          {itemGrid(displayItems, searching, searchQuery, highlightIndex)}
        </div>
      </div>

      {ghostHint(ghostAnchor, ghostText)}
    </>
  );
}
