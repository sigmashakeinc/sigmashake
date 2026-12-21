/**
 * @sigmashake/design-tokens — typed single source of truth.
 *
 * WHY THIS EXISTS
 * ---------------
 * The brand is the sigma mark: field #000000, mark #FF0000, edge #FFFFFF.
 * Source drawing: sigmashake-design/brand/sigma-mark.svg.
 * `tokens.css` mirrors these as CSS custom properties.
 *
 * DELIBERATELY NOT UNIFIED
 * ------------------------
 * Display/body typography stays per-surface on purpose: the marketing site has a
 * branded voice (Bricolage Grotesque / Inter Tight) while the native desktop app
 * + dashboard lead with the system font (SF Pro / -apple-system) so they feel
 * native. Only the *mono* stack and the *scale* are shared. See FONT below.
 */

/**
 * Sigma mark. The only brand colors.
 * field is the black ground, mark is the red badge, edge is the white stroke.
 */
export const SIGMA = {
  field: '#000000',
  mark: '#FF0000',
  edge: '#FFFFFF',
} as const;

/** Brand accent — the sigma mark. One set of colors across every surface. */
export const BRAND = {
  light: {
    /** Accent fills. The mark, #FF0000. */
    base: SIGMA.mark,
    /** The fill stays the mark. Hover chrome is the white edge, not a second red. */
    hover: SIGMA.mark,
    /** Text on the mark. #000000 on #FF0000 is 5.25:1. White on the mark is the stroke, not body text. */
    on: SIGMA.field,
    /** Subtle tinted background (selected rows, chips). */
    tint: 'rgba(255, 0, 0, 0.14)',
    field: SIGMA.field,
    edge: SIGMA.edge,
  },
  dark: {
    base: SIGMA.mark,
    hover: SIGMA.mark,
    on: SIGMA.field,
    tint: 'rgba(255, 0, 0, 0.18)',
    field: SIGMA.field,
    edge: SIGMA.edge,
  },
} as const;

/**
 * Decision palette — the functional "traffic light" for governance outcomes.
 * Apple system colors; intentionally distinct from BRAND so the brand accent is
 * never confused with the `ask` state.
 */
export const DECISION = {
  light: {
    allow: '#34C759',
    block: '#FF3B30',
    ask: '#FF9500',
    force: '#5AC8FA',
    log: '#AF52DE',
    shadow: '#8E8E93',
  },
  dark: {
    allow: '#30d158',
    block: '#ff453a',
    ask: '#ff9f0a',
    force: '#64d2ff',
    log: '#bf5af2',
    shadow: '#98989d',
  },
} as const;

/** Canonical radius scale (target — surfaces are migrating their bespoke scales onto this). */
export const RADIUS = {
  xs: '4px',
  sm: '6px',
  md: '8px',
  lg: '10px',
  xl: '12px',
  '2xl': '16px',
  pill: '999px',
} as const;

/** Canonical space scale. For padding, margin, and gap. Same names as `--ss-space-*`. */
export const SPACE = {
  '2xs': '2px',
  xs: '4px',
  sm: '8px',
  md: '12px',
  lg: '16px',
  xl: '24px',
  '2xl': '40px',
} as const;

/** Type stacks. `mono` is shared everywhere; display/body are per-surface (see header). */
export const FONT = {
  /** Native app + dashboard. */
  systemSans:
    "-apple-system, BlinkMacSystemFont, 'SF Pro Text', 'SF Pro Display', 'Segoe UI Variable Text', 'Segoe UI', 'Inter Tight', system-ui, sans-serif",
  /** Marketing display voice. */
  marketingDisplay:
    "'Bricolage Grotesque', -apple-system, 'SF Pro Display', system-ui, sans-serif",
  /** Marketing body voice. */
  marketingBody:
    "'Inter Tight', system-ui, -apple-system, sans-serif",
  /** Shared monospace — code, IDs, terminals. */
  mono:
    "ui-monospace, 'SF Mono', 'JetBrains Mono', 'Cascadia Mono', Menlo, Consolas, monospace",
} as const;

export type Theme = 'light' | 'dark';

/** The themes of the app shell. `contrast` is the high-contrast theme. */
export type ShellTheme = Theme | 'contrast';

/*
 * APP SHELL
 * ---------
 * These exports mirror the app-shell block in tokens.css. Each key is the CSS
 * name without `--ss-`, in camelCase: `bgRail` is `--ss-bg-rail`.
 * Dark is the default theme. Colors are the sigma mark plus pure grays.
 * Red is for fills, badges, unread and selected marks, and the focus ring.
 * Red is never body text. Text on the mark is #000000.
 * The light rail and sidebar stay on the black field.
 * The contrast theme has black surfaces and white borders and text.
 */

/** Surface and border roles, per theme. */
export const SURFACE = {
  dark: {
    bgRail: '#000000',
    bgSidebar: '#0a0a0a',
    bgMain: '#121212',
    bgHeader: '#121212',
    bgDetail: '#0a0a0a',
    bgFloating: '#1a1a1a',
    bgInput: '#0a0a0a',
    bgHover: '#1a1a1a',
    bgSelected: '#262626',
    bgActive: '#303030',
    bgBackdrop: 'rgba(0, 0, 0, 0.72)',
    bgSidebarHover: '#1a1a1a',
    bgSidebarSelected: '#262626',
    bgSidebarActive: '#303030',
    borderSubtle: '#262626',
    borderStrong: '#757575',
    borderSidebar: '#262626',
  },
  light: {
    bgRail: '#000000',
    bgSidebar: '#0a0a0a',
    bgMain: '#ffffff',
    bgHeader: '#ffffff',
    bgDetail: '#f5f5f5',
    bgFloating: '#ffffff',
    bgInput: '#f5f5f5',
    bgHover: '#f0f0f0',
    bgSelected: '#e8e8e8',
    bgActive: '#e0e0e0',
    bgBackdrop: 'rgba(0, 0, 0, 0.6)',
    bgSidebarHover: '#1a1a1a',
    bgSidebarSelected: '#262626',
    bgSidebarActive: '#303030',
    borderSubtle: '#e0e0e0',
    borderStrong: '#767676',
    borderSidebar: '#262626',
  },
  contrast: {
    bgRail: '#000000',
    bgSidebar: '#000000',
    bgMain: '#000000',
    bgHeader: '#000000',
    bgDetail: '#000000',
    bgFloating: '#000000',
    bgInput: '#000000',
    bgHover: '#242424',
    bgSelected: '#333333',
    bgActive: '#404040',
    bgBackdrop: 'rgba(0, 0, 0, 0.85)',
    bgSidebarHover: '#242424',
    bgSidebarSelected: '#333333',
    bgSidebarActive: '#404040',
    borderSubtle: '#ffffff',
    borderStrong: '#ffffff',
    borderSidebar: '#ffffff',
  },
} as const;

/** Text roles, per theme. The sidebar roles stay light in both themes. */
export const TEXT_ROLE = {
  dark: {
    textNormal: '#d9d9d9',
    textMuted: '#9e9e9e',
    textHeader: '#ffffff',
    textLink: '#ffffff',
    textOnAccent: '#000000',
    textSidebar: '#d9d9d9',
    textSidebarMuted: '#9e9e9e',
    textSidebarHeader: '#ffffff',
  },
  light: {
    textNormal: '#262626',
    textMuted: '#595959',
    textHeader: '#000000',
    textLink: '#000000',
    textOnAccent: '#000000',
    textSidebar: '#d9d9d9',
    textSidebarMuted: '#9e9e9e',
    textSidebarHeader: '#ffffff',
  },
  contrast: {
    textNormal: '#ffffff',
    textMuted: '#ffffff',
    textHeader: '#ffffff',
    textLink: '#ffffff',
    textOnAccent: '#000000',
    textSidebar: '#ffffff',
    textSidebarMuted: '#ffffff',
    textSidebarHeader: '#ffffff',
  },
} as const;

/** Interactive roles, the accent, and the focus ring, per theme. */
export const INTERACTIVE_ROLE = {
  dark: {
    interactiveNormal: '#a3a3a3',
    interactiveHover: '#d9d9d9',
    interactiveActive: '#ffffff',
    interactiveMuted: '#757575',
    accent: SIGMA.mark,
    focusRing: SIGMA.mark,
  },
  light: {
    interactiveNormal: '#595959',
    interactiveHover: '#262626',
    interactiveActive: '#000000',
    interactiveMuted: '#767676',
    accent: SIGMA.mark,
    focusRing: SIGMA.mark,
  },
  contrast: {
    interactiveNormal: '#ffffff',
    interactiveHover: '#ffffff',
    interactiveActive: '#ffffff',
    interactiveMuted: '#ffffff',
    accent: '#ffffff',
    focusRing: '#ffffff',
  },
} as const;

/**
 * Presence roles, per theme. A status also has a shape in shell.css, so the color is not the only cue.
 * Each is 3:1 or more on the rail, sidebar, and pane surfaces. The light values are darker.
 */
export const PRESENCE_ROLE = {
  dark: {
    presenceOnline: '#30d158',
    presenceIdle: '#ff9f0a',
    presenceDnd: '#ff453a',
    presenceOffline: '#98989d',
  },
  light: {
    presenceOnline: '#1e8a3c',
    presenceIdle: '#b35f00',
    presenceDnd: '#d70015',
    presenceOffline: '#767676',
  },
  contrast: {
    presenceOnline: '#30d158',
    presenceIdle: '#ff9f0a',
    presenceDnd: '#ff453a',
    presenceOffline: '#ffffff',
  },
} as const;

/**
 * Shell dimensions. They do not change with the theme.
 * UNVERIFIED: recalled measurements of two chat apps.
 */
export const SHELL = {
  shellRailW: '72px',
  shellRailIcon: '48px',
  shellSidebarW: '240px',
  shellHeaderH: '48px',
  shellSearchH: '36px',
  shellUserpanelH: '52px',
  shellDetailW: '340px',
  rowH: '32px',
  rowRadius: '6px',
  msgAvatar: '40px',
  msgGutter: '72px',
  msgGap: '16px',
  msgPad: '2px',
} as const;

/** Compact density. `[data-density="compact"]` sets these over SHELL. */
export const SHELL_COMPACT = {
  rowH: '28px',
  msgGap: '8px',
  msgPad: '0px',
} as const;

/** Shell type. Open fonts only. No font file ships. */
export const SHELL_TYPE = {
  fontUi:
    '"Noto Sans", "Lato", -apple-system, BlinkMacSystemFont, "SF Pro Text", "SF Pro Display", "Segoe UI Variable Text", "Segoe UI", "Inter Tight", system-ui, sans-serif',
  fsXs: '12px',
  fsSm: '14px',
  fsMd: '16px',
  fsLg: '20px',
  fsXl: '24px',
  lhMsg: '1.375',
  sectionFs: '12px',
  sectionFw: '700',
  sectionLs: '0.02em',
} as const;

/** Motion. shell.css removes the transitions for prefers-reduced-motion. */
export const MOTION = {
  durFast: '100ms',
  dur: '150ms',
  durSlow: '250ms',
  ease: 'cubic-bezier(0.2, 0, 0, 1)',
} as const;

/** Shadows. Black in both themes. */
export const SHADOW = {
  shadowLow: '0 1px 0 rgba(0, 0, 0, 0.24), 0 2px 4px rgba(0, 0, 0, 0.16)',
  shadowHigh: '0 8px 24px rgba(0, 0, 0, 0.48)',
} as const;
