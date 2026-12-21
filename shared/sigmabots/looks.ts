// Leaf LOOKS + SVG markup — no world/tick/OBS boot. Safe for gov living-graph import.
// The overlay no longer uses this module. sigmashake-gov living-graph
// (living-sigmabots.ts) imports it. Keep its exports stable.

export const EYE_REST_X = 12;
export const EYE_REST_Y = -3;
export const EYE_REST_Z = 40;
const EYE_RX = 10.5;
const EYE_RY = 15.5;

/** Distinct 3D-inspired blob silhouettes (Avatar Lab primitive family, original SVG). */
export const BODY_KINDS = [
  "sphere",
  "sphere-wide",
  "sphere-tall",
  "cube",
  "cube-soft",
  "cube-wide",
  "cube-tall",
  "cone",
  "cone-wide",
  "cone-stout",
  "cone-tall",
  "capsule",
  "capsule-wide",
  "capsule-stout",
  "cylinder",
  "cylinder-wide",
  "cylinder-tall",
  "diamond",
  "diamond-soft",
  "diamond-tall",
  "egg",
  "egg-wide",
  "teardrop",
  "teardrop-fat",
  "blob-peanut",
  "blob-kidney",
  "oval-wide",
  "oval-tall",
  "gumdrop",
  "gumdrop-wide",
  "pebble",
  "pebble-flat",
  "barrel",
  "barrel-stout",
  "lemon",
  "lemon-tall",
  "almond",
  "pillow",
  "pillow-wide",
  "bean",
  "droplet",
  "squircle",
  "stadium",
  "stadium-wide",
  "lozenge",
  "lozenge-tall",
  "gem",
  "arch",
  "shield",
] as const;

export type BodyKind = (typeof BODY_KINDS)[number];
export type Kind = BodyKind;

export type Extra = {
  kind: "sphere";
  x: number;
  y: number;
  rx: number;
  ry: number;
};

export type Look = {
  id: string;
  label: string;
  kind: Kind;
  body: string;
  eyes: string;
  extras: Extra[];
};

export type BotAppearance = {
  kind?: Kind;
  body?: string;
  eyes?: string;
  /** Overlay default true; living-graph nodes already have labels. */
  nametag?: boolean;
};

/** Flock roster: original 3D-inspired blobs + two oval eyes. */
export const LOOKS: Look[] = [
  { id: "grok", label: "Grok", kind: "sphere", body: "#111111", eyes: "#ffffff", extras: [] },
  { id: "strobi", label: "Strobi", kind: "sphere", body: "#5b7fe5", eyes: "#111316", extras: [] },
  { id: "freddy", label: "Freddy", kind: "cube", body: "#e6855c", eyes: "#ffffff", extras: [] },
  { id: "citrus", label: "Citrus", kind: "cone", body: "#ffcf24", eyes: "#111316", extras: [] },
  { id: "nova", label: "Nova", kind: "capsule", body: "#55b6c3", eyes: "#111316", extras: [] },
  { id: "puff", label: "Puff", kind: "blob-peanut", body: "#ffc2e9", eyes: "#3e4e65", extras: [] },
  { id: "cloud", label: "Cloud", kind: "pillow", body: "#c9cbcf", eyes: "#111316", extras: [] },
  { id: "cubee", label: "Cubee", kind: "cube", body: "#e65c5c", eyes: "#111316", extras: [] },
];

export function lookFor(index: number): Look {
  return LOOKS[index % LOOKS.length] ?? LOOKS[0]!;
}

export function escapeXml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&apos;");
}

// biome-ignore format: compact switch; the expanded form drops this function below the maintainability-index floor
function bodyPath(kind: Kind, fill: string): string {
  const ell = (rx: number, ry: number, cy = 0): string =>
    `<ellipse class="body" cx="0" cy="${cy}" rx="${rx}" ry="${ry}" fill="${fill}"/>`;
  const box = (x: number, y: number, w: number, h: number, rx: number): string =>
    `<rect class="body" x="${x}" y="${y}" width="${w}" height="${h}" rx="${rx}" fill="${fill}"/>`;
  const d = (path: string): string => `<path class="body" d="${path}" fill="${fill}"/>`;
  switch (kind) {
    case "sphere":
      return ell(48, 48);
    case "sphere-wide":
      return ell(58, 40);
    case "sphere-tall":
      return ell(36, 56);
    case "cube":
      return box(-38, -38, 76, 76, 16);
    case "cube-soft":
      return box(-40, -40, 80, 80, 26);
    case "cube-wide":
      return box(-48, -30, 96, 60, 18);
    case "cube-tall":
      return box(-30, -48, 60, 96, 18);
    case "cone":
      return d("M0 -52 C14 -52 30 -16 36 26 C36 42 20 50 0 50 C-20 50 -36 42 -36 26 C-30 -16 -14 -52 0 -52 Z");
    case "cone-wide":
      return d("M0 -46 C18 -46 42 -8 50 28 C50 42 28 50 0 50 C-28 50 -50 42 -50 28 C-42 -8 -18 -46 0 -46 Z");
    case "cone-stout":
      return d("M0 -36 C20 -36 40 4 46 28 C46 42 26 48 0 48 C-26 48 -46 42 -46 28 C-40 4 -20 -36 0 -36 Z");
    case "cone-tall":
      return d("M0 -56 C10 -56 22 -18 28 30 C28 44 16 52 0 52 C-16 52 -28 44 -28 30 C-22 -18 -10 -56 0 -56 Z");
    case "capsule":
      return box(-28, -52, 56, 104, 28);
    case "capsule-wide":
      return box(-38, -46, 76, 92, 38);
    case "capsule-stout":
      return box(-34, -40, 68, 80, 34);
    case "cylinder":
      return box(-30, -48, 60, 96, 12);
    case "cylinder-wide":
      return box(-42, -38, 84, 76, 14);
    case "cylinder-tall":
      return box(-24, -54, 48, 108, 10);
    case "diamond":
      return d("M0 -50 C12 -50 44 -12 44 0 C44 12 12 50 0 50 C-12 50 -44 12 -44 0 C-44 -12 -12 -50 0 -50 Z");
    case "diamond-soft":
      return d("M0 -46 C18 -46 42 -16 42 0 C42 16 18 46 0 46 C-18 46 -42 16 -42 0 C-42 -16 -18 -46 0 -46 Z");
    case "diamond-tall":
      return d("M0 -56 C10 -56 36 -14 36 0 C36 14 10 56 0 56 C-10 56 -36 14 -36 0 C-36 -14 -10 -56 0 -56 Z");
    case "egg":
      return ell(34, 50, 4);
    case "egg-wide":
      return ell(42, 48, 3);
    case "teardrop":
      return d("M0 -52 C18 -52 40 -12 40 12 C40 36 22 50 0 50 C-22 50 -40 36 -40 12 C-40 -12 -18 -52 0 -52 Z");
    case "teardrop-fat":
      return d("M0 -48 C24 -48 48 -8 48 14 C48 38 26 50 0 50 C-26 50 -48 38 -48 14 C-48 -8 -24 -48 0 -48 Z");
    case "blob-peanut":
      return d("M-30 -6 C-48 -28 -20 -52 4 -40 C24 -52 52 -22 38 4 C54 26 22 52 -2 40 C-24 54 -52 22 -30 -6 Z");
    case "blob-kidney":
      return d("M-8 -38 C-42 -44 -56 0 -34 26 C-14 50 22 42 30 16 C44 -10 26 -18 6 -6 C-8 4 8 -34 -8 -38 Z");
    case "oval-wide":
      return ell(56, 34);
    case "oval-tall":
      return ell(32, 54);
    case "gumdrop":
      return d("M-32 46 C-38 18 -36 -16 -18 -38 C-6 -50 6 -50 18 -38 C36 -16 38 18 32 46 C16 54 -16 54 -32 46 Z");
    case "gumdrop-wide":
      return d("M-42 44 C-50 16 -44 -12 -22 -34 C-8 -46 8 -46 22 -34 C44 -12 50 16 42 44 C22 52 -22 52 -42 44 Z");
    case "pebble":
      return d("M-18 -36 C-44 -26 -52 6 -32 30 C-14 50 24 46 38 22 C52 0 40 -30 14 -40 C-2 -46 -6 -40 -18 -36 Z");
    case "pebble-flat":
      return d("M-28 -24 C-52 -14 -54 10 -30 26 C-8 42 28 40 44 18 C56 -2 40 -28 10 -32 C-8 -34 -14 -28 -28 -24 Z");
    case "barrel":
      return d("M-26 -44 C-42 -28 -46 -8 -46 0 C-46 8 -42 28 -26 44 C-8 52 8 52 26 44 C42 28 46 8 46 0 C46 -8 42 -28 26 -44 C8 -52 -8 -52 -26 -44 Z");
    case "barrel-stout":
      return d("M-32 -34 C-48 -20 -52 -6 -52 0 C-52 6 -48 20 -32 34 C-12 44 12 44 32 34 C48 20 52 6 52 0 C52 -6 48 -20 32 -34 C12 -44 -12 -44 -32 -34 Z");
    case "lemon":
      return d("M0 -48 C16 -48 42 -20 42 0 C42 20 16 48 0 48 C-16 48 -42 20 -42 0 C-42 -20 -16 -48 0 -48 Z");
    case "lemon-tall":
      return d("M0 -54 C12 -54 34 -22 34 0 C34 22 12 54 0 54 C-12 54 -34 22 -34 0 C-34 -22 -12 -54 0 -54 Z");
    case "almond":
      return d("M0 -50 C10 -50 30 -18 30 0 C30 18 10 50 0 50 C-10 50 -30 18 -30 0 C-30 -18 -10 -50 0 -50 Z");
    case "pillow":
      return box(-50, -30, 100, 60, 26);
    case "pillow-wide":
      return box(-56, -26, 112, 52, 24);
    case "bean":
      return d("M-16 -38 C-48 -32 -52 6 -26 22 C-6 36 12 14 10 0 C8 -12 24 -2 38 14 C54 34 58 4 38 -22 C16 -50 -2 -44 -16 -38 Z");
    case "droplet":
      return d("M0 -50 C14 -36 38 -8 38 12 C38 36 20 50 0 50 C-20 50 -38 36 -38 12 C-38 -8 -14 -36 0 -50 Z");
    case "squircle":
      return box(-42, -42, 84, 84, 32);
    case "stadium":
      return box(-52, -28, 104, 56, 28);
    case "stadium-wide":
      return box(-58, -24, 116, 48, 24);
    case "lozenge":
      return d("M0 -30 C22 -30 56 -8 56 0 C56 8 22 30 0 30 C-22 30 -56 8 -56 0 C-56 -8 -22 -30 0 -30 Z");
    case "lozenge-tall":
      return d("M0 -52 C14 -52 32 -16 32 0 C32 16 14 52 0 52 C-14 52 -32 16 -32 0 C-32 -16 -14 -52 0 -52 Z");
    case "gem":
      return d("M-18 -44 C0 -52 18 -44 34 -22 C46 -6 46 14 34 32 C18 48 0 52 -18 44 C-34 32 -46 14 -46 -6 C-46 -22 -34 -44 -18 -44 Z");
    case "arch":
      return d("M-46 26 C-46 -18 -26 -50 0 -50 C26 -50 46 -18 46 26 C46 42 26 50 0 50 C-26 50 -46 42 -46 26 Z");
    case "shield":
      return d("M0 -50 C20 -48 42 -20 40 8 C36 32 16 48 0 54 C-16 48 -36 32 -40 8 C-42 -20 -20 -48 0 -50 Z");
    default:
      return `<ellipse class="body" cx="0" cy="0" rx="48" ry="48" fill="${fill}"/>`;
  }
}

export function botMarkup(
  name: string,
  lookIndex: number,
  label: string,
  appearance?: BotAppearance,
): string {
  const look = lookFor(lookIndex);
  const kind = appearance?.kind ?? look.kind;
  const body = appearance?.body ?? look.body;
  const eyes = appearance?.eyes ?? look.eyes;
  const showNametag = appearance?.nametag !== false;
  const safeName = name.replace(/[^A-Za-z0-9_-]/g, "-");
  // Appearance color/kind overrides skip roster extras (same as pre-leaf overlay).
  const hasOverride =
    appearance?.kind != null || appearance?.body != null || appearance?.eyes != null;
  const extras = hasOverride
    ? ""
    : look.extras
        .map(
          (e, i) =>
            `<ellipse class="extra extra-${i}" cx="${e.x}" cy="${e.y}" rx="${e.rx}" ry="${e.ry}" fill="${body}"/>`,
        )
        .join("");
  const nametag = showNametag
    ? [
        `<g class="nametag">`,
        `<rect class="name-bg" x="-36" y="-11" width="72" height="22" rx="11" fill="rgba(0,0,0,0.62)"/>`,
        `<rect class="name-stripe" x="-36" y="-11" width="72" height="3" rx="1.5" fill="${body}" opacity="0.85"/>`,
        `<text class="name-text" text-anchor="middle" dominant-baseline="middle" y="2" fill="#ffffff" font-size="13" font-family="ui-rounded, Trebuchet MS, Segoe UI, sans-serif" font-weight="700">${escapeXml(label)}</text>`,
        `</g>`,
      ].join("")
    : "";
  return [
    `<g class="lab-avatar" data-name="${safeName}" data-look="${look.id}" data-kind="${kind}" data-body="${body}">`,
    nametag,
    `<g class="lean">`,
    `<g class="squash">`,
    `<g class="tilt">`,
    extras,
    bodyPath(kind, body),
    `<g class="eyes">`,
    `<g class="eye-l" transform="translate(${-EYE_REST_X} ${EYE_REST_Y})">`,
    `<ellipse cx="0" cy="0" rx="${EYE_RX}" ry="${EYE_RY}" fill="${eyes}"/>`,
    `</g>`,
    `<g class="eye-r" transform="translate(${EYE_REST_X} ${EYE_REST_Y})">`,
    `<ellipse cx="0" cy="0" rx="${EYE_RX}" ry="${EYE_RY}" fill="${eyes}"/>`,
    `</g>`,
    `</g>`,
    `<g class="prop"></g>`,
    `</g>`,
    `</g>`,
    `</g>`,
    `</g>`,
  ].join("");
}

/** Same body+eyes drawing as botMarkup, without nametag (living-graph labels nodes). */
export function avatarMarkup(
  lookIndex: number,
  appearance?: Omit<BotAppearance, "nametag">,
): string {
  const look = lookFor(lookIndex);
  return botMarkup(look.id, lookIndex, look.label, { ...appearance, nametag: false });
}
