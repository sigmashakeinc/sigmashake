export type GlyphName =
  | "plus"
  | "split"
  | "search"
  | "members"
  | "more"
  | "gear"
  | "chevron"
  | "close"
  | "pencil"
  | "book"
  | "menu"
  | "zoom"
  | "shield"
  | "terminal"
  | "chat"
  | "globe"
  | "preview";

const PATHS: Record<GlyphName, string> = {
  plus: "M12 5v14M5 12h14",
  split: "M3 5h18v14H3zM12 5v14",
  search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM21 21l-4.35-4.35",
  members:
    "M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM23 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75",
  more: "M5 12h.01M12 12h.01M19 12h.01",
  gear: "M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z",
  chevron: "M6 9l6 6 6-6",
  close: "M6 6l12 12M18 6L6 18",
  pencil: "M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z",
  book: "M4 19.5A2.5 2.5 0 0 1 6.5 17H20M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z",
  menu: "M4 6h16M4 12h16M4 18h16",
  zoom: "M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7",
  shield: "M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z",
  terminal: "M3 4h18v16H3zM7 9l3 3-3 3M13 15h4",
  chat: "M4 5h16v11H10l-6 4v-4H4z",
  preview: "M3 5h18v14H3zM3 9h18M7 7h.01M7 14l3 3 7-6",
  globe: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c-2.5 2.5-4 5.6-4 9s1.5 6.5 4 9c2.5-2.5 4-5.6 4-9s-1.5-6.5-4-9z",
};

export function Glyph({name, size}: {name: GlyphName; size?: number}) {
  return (
    <svg
      className="ss-icon"
      viewBox="0 0 24 24"
      aria-hidden="true"
      {...(size !== undefined ? {width: size, height: size} : {})}
    >
      <path d={PATHS[name]} />
    </svg>
  );
}
