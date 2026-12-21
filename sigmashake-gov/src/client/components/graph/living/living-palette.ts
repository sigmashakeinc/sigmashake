import { DECISION_COLORS } from "../types";

export const LIVING_PALETTE_STORAGE_KEY = "ssg:ui:living-palette:v1";
export const LIVING_HUE_CYCLE_STORAGE_KEY = "ssg:ui:living-hue-cycle:v1";
export const LIVING_ATTRACT_STORAGE_KEY = "ssg:ui:living-attract:v1";

export const LIVING_PALETTE_IDS = [
	"theme",
	"aurora",
	"ice",
	"synthwave",
	"forest",
	"mono",
] as const;

export type LivingPaletteId = (typeof LIVING_PALETTE_IDS)[number];

export const DEFAULT_LIVING_PALETTE: LivingPaletteId = "theme";

export function parseLivingPalette(raw: unknown): LivingPaletteId {
	return typeof raw === "string" &&
		(LIVING_PALETTE_IDS as readonly string[]).includes(raw)
		? (raw as LivingPaletteId)
		: DEFAULT_LIVING_PALETTE;
}

export function parseStoredFlag(raw: unknown, fallback: boolean): boolean {
	if (raw === "1") return true;
	if (raw === "0") return false;
	return fallback;
}

function readRaw(key: string): string | null {
	if (typeof localStorage === "undefined") return null;
	try {
		return localStorage.getItem(key);
	} catch {
		return null;
	}
}

function writeRaw(key: string, value: string): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(key, value);
	} catch {
	}
}

export function readStoredLivingPalette(): LivingPaletteId {
	return parseLivingPalette(readRaw(LIVING_PALETTE_STORAGE_KEY));
}
export function writeStoredLivingPalette(id: LivingPaletteId): void {
	writeRaw(LIVING_PALETTE_STORAGE_KEY, id);
}
export function readStoredHueCycle(): boolean {
	return parseStoredFlag(readRaw(LIVING_HUE_CYCLE_STORAGE_KEY), false);
}
export function writeStoredHueCycle(on: boolean): void {
	writeRaw(LIVING_HUE_CYCLE_STORAGE_KEY, on ? "1" : "0");
}
export function readStoredAttract(fallback = false): boolean {
	return parseStoredFlag(readRaw(LIVING_ATTRACT_STORAGE_KEY), fallback);
}
export function writeStoredAttract(on: boolean): void {
	writeRaw(LIVING_ATTRACT_STORAGE_KEY, on ? "1" : "0");
}

export interface PaletteTone {
	readonly sat: number;
	readonly lightLo: number;
	readonly lightHi: number;
	readonly pattern: readonly number[];
}

export interface LivingPalettePreset {
	readonly id: LivingPaletteId;
	readonly label: string;
	readonly hueBase: number;
	readonly hueSpan: number;
	readonly sat: number;
	readonly lightLo: number;
	readonly lightHi: number;
	readonly pattern: readonly number[];
	readonly light: PaletteTone;
}

export const LIVING_PALETTE_PRESETS: Readonly<
	Record<LivingPaletteId, LivingPalettePreset>
> = Object.freeze({
	theme: {
		id: "theme",
		label: "theme",
		hueBase: 150,
		hueSpan: 60,
		sat: 87,
		lightLo: 38,
		lightHi: 70,
		light: { sat: 57, lightLo: 20, lightHi: 40, pattern: [0, 1, 0.5] },
		pattern: [0, 1],
	},
	aurora: {
		id: "aurora",
		label: "aurora",
		hueBase: 140,
		hueSpan: 120,
		sat: 84,
		lightLo: 40,
		lightHi: 74,
		light: { sat: 48, lightLo: 20, lightHi: 42, pattern: [0, 1] },
		pattern: [0, 1, 0.5],
	},
	ice: {
		id: "ice",
		label: "ice",
		hueBase: 185,
		hueSpan: 80,
		sat: 84,
		lightLo: 58,
		lightHi: 90,
		light: { sat: 48, lightLo: 20, lightHi: 52, pattern: [0, 1, 0.5] },
		pattern: [0, 1, 0.5],
	},
	synthwave: {
		id: "synthwave",
		label: "synthwave",
		hueBase: 265,
		hueSpan: 74,
		sat: 88,
		lightLo: 60,
		lightHi: 88,
		light: { sat: 100, lightLo: 32, lightHi: 54, pattern: [0, 1] },
		pattern: [0, 1, 0.33, 0.67],
	},
	forest: {
		id: "forest",
		label: "forest",
		hueBase: 78,
		hueSpan: 115,
		sat: 60,
		lightLo: 34,
		lightHi: 80,
		light: { sat: 60, lightLo: 22, lightHi: 38, pattern: [0, 1, 0.5] },
		pattern: [0, 1, 0.5],
	},
	mono: {
		id: "mono",
		label: "mono",
		hueBase: 0,
		hueSpan: 0,
		sat: 0,
		lightLo: 46,
		lightHi: 90,
		light: { sat: 0, lightLo: 20, lightHi: 54, pattern: [] },
		pattern: [],
	},
});

export const PROTECTED_HUES: readonly number[] = Object.freeze([4, 38]);

export function isProtectedHue(hue: number): boolean {
	return PROTECTED_HUES.includes(hue);
}

export function normHue(h: number): number {
	if (!Number.isFinite(h)) return 0;
	return ((h % 360) + 360) % 360;
}

export function hslString(h: number, s: number, l: number): string {
	return `hsl(${Math.round(normHue(h))}, ${Math.round(s)}%, ${Math.round(l)}%)`;
}

export type Rgb = readonly [number, number, number];

export const LIGHT_SURFACES: readonly Rgb[] = Object.freeze([
	[255, 255, 255],
	[247, 247, 247],
]);
export const DARK_SURFACES: readonly Rgb[] = Object.freeze([
	[8, 8, 8],
	[18, 18, 18],
]);

export const GRAPHIC_MIN_RATIO = 3.05;
export const TEXT_MIN_RATIO = 4.55;

export function hslToRgb(h: number, s: number, l: number): Rgb {
	const sat = s / 100;
	const lig = l / 100;
	const hue = normHue(h);
	const a = sat * Math.min(lig, 1 - lig);
	const f = (n: number): number => {
		const k = (n + hue / 30) % 12;
		return (lig - a * Math.max(-1, Math.min(k - 3, Math.min(9 - k, 1)))) * 255;
	};
	return [f(0), f(8), f(4)];
}

function relLuminance([r, g, b]: Rgb): number {
	const lin = (c: number): number => {
		const v = c / 255;
		return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
	};
	return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

export function contrastRatio(a: Rgb, b: Rgb): number {
	const la = relLuminance(a);
	const lb = relLuminance(b);
	return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

export function fitLightness(
	h: number,
	s: number,
	l: number,
	surfaces: readonly Rgb[],
	minRatio: number,
): number {
	const hue = Math.round(normHue(h));
	const sat = Math.round(s);
	let lig = Math.min(100, Math.max(0, Math.round(l)));
	const lightSurface =
		surfaces.reduce((sum, rgb) => sum + relLuminance(rgb), 0) /
			Math.max(1, surfaces.length) >
		0.4;
	const step = lightSurface ? -1 : 1;
	const holds = (): boolean => {
		const c = hslToRgb(hue, sat, lig);
		return surfaces.every((bg) => contrastRatio(c, bg) >= minRatio);
	};
	while (!holds() && lig + step >= 0 && lig + step <= 100) lig += step;
	return lig;
}

export interface PaletteSpec {
	readonly id: LivingPaletteId;
	readonly hueOffset: number;
	readonly light?: boolean;
	readonly surfaces?: readonly Rgb[];
}

export function surfacesOf(spec: PaletteSpec): readonly Rgb[] {
	return spec.surfaces ?? (spec.light === true ? LIGHT_SURFACES : DARK_SURFACES);
}

export function parseSurfaces(...roles: readonly string[]): readonly Rgb[] | undefined {
	if (roles.length === 0) return undefined;
	const out: Rgb[] = [];
	for (const role of roles) {
		const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(role.trim());
		if (!m) return undefined;
		out.push([parseInt(m[1]!, 16), parseInt(m[2]!, 16), parseInt(m[3]!, 16)]);
	}
	return Object.freeze(out);
}

export function toneOf(spec: PaletteSpec): PaletteTone {
	const preset = LIVING_PALETTE_PRESETS[spec.id];
	return spec.light === true ? preset.light : preset;
}

export const THEME_SPEC: PaletteSpec = Object.freeze({
	id: "theme",
	hueOffset: 0,
});

export function isIdentitySpec(spec: PaletteSpec): boolean {
	return spec.id === "theme" && spec.hueOffset === 0;
}

export function remapGlowHue(
	spec: PaletteSpec,
	hue: number,
	protect: boolean = true,
): number {
	if (protect && isProtectedHue(hue)) return hue;
	if (spec.id === "theme") {
		return spec.hueOffset === 0 ? hue : normHue(hue + spec.hueOffset);
	}
	const preset = LIVING_PALETTE_PRESETS[spec.id];
	if (preset.sat === 0) return hue;
	return normHue(
		preset.hueBase + (normHue(hue) / 360) * preset.hueSpan + spec.hueOffset,
	);
}

export function glowSatFor(spec: PaletteSpec): number {
	if (spec.id === "theme") return 95;
	const sat = LIVING_PALETTE_PRESETS[spec.id].sat;
	return sat === 0 ? 0 : Math.min(95, sat + 18);
}

export const GLOBE_HUE_SLOTS = 6;

export function fnv1a(text: string): number {
	let h = 0x811c9dc5;
	for (let i = 0; i < text.length; i++) {
		h ^= text.charCodeAt(i);
		h = Math.imul(h, 0x01000193) >>> 0;
	}
	return h >>> 0;
}

export function globeSlotFor(key: string): number {
	return fnv1a(key) % GLOBE_HUE_SLOTS;
}

function slotFrac(slot: number, slots: number): number {
	return slots > 1 ? Math.min(1, Math.max(0, slot / (slots - 1))) : 0;
}

export function slotColor(
	spec: PaletteSpec,
	slot: number,
	slots: number,
): string {
	const preset = LIVING_PALETTE_PRESETS[spec.id];
	const tone = toneOf(spec);
	const f = slotFrac(slot, slots);
	const q =
		tone.pattern.length > 0
			? (tone.pattern[slot % tone.pattern.length] ?? f)
			: f;
	const hue = preset.hueBase + f * preset.hueSpan + spec.hueOffset;
	const lig = tone.lightLo + q * (tone.lightHi - tone.lightLo);
	return hslString(
		hue,
		tone.sat,
		fitLightness(hue, tone.sat, lig, surfacesOf(spec), GRAPHIC_MIN_RATIO),
	);
}

export function globeColors(spec: PaletteSpec): string[] {
	const out: string[] = [];
	for (let i = 0; i < GLOBE_HUE_SLOTS; i++) {
		out.push(slotColor(spec, i, GLOBE_HUE_SLOTS));
	}
	return out;
}

export interface PaletteLayerBase {
	readonly accent: string;
	readonly line: string;
	readonly ok: string;
	readonly classColors: readonly string[];
	readonly fg?: string;
}

export interface PaletteLayer {
	accent: string;
	accentText: string;
	line: string;
	allow: string;
	classColors: string[];
	tailColors: string[];
	globeColors: string[];
	glowSat: number;
}

const THEME_ROTATE_HUES: ReadonlyArray<number | null> = Object.freeze([
	null,
	199,
	217,
	null,
	177,
	283,
	199,
]);

export function buildPaletteLayer(
	spec: PaletteSpec,
	base: PaletteLayerBase,
	tailHues: readonly number[],
): PaletteLayer {
	const tail = buildTailColors(spec, tailHues);
	const globes = globeColors(spec);
	if (spec.id === "theme") return buildThemeLayer(spec, base, tail, globes);
	return buildPresetLayer(spec, base, tail, globes);
}

function buildTailColors(spec: PaletteSpec, tailHues: readonly number[]): string[] {
	const tail: string[] = [];
	for (let i = 0; i < tailHues.length; i++) {
		const h = tailHues[i] ?? 0;
		const prot = isProtectedHue(h);
		const presetSat = LIVING_PALETTE_PRESETS[spec.id].sat;
		const sat =
			prot || spec.id === "theme"
				? 90
				: presetSat === 0
					? 0
					: Math.min(95, presetSat + 12);
		tail.push(`hsl(${Math.round(remapGlowHue(spec, h))}, ${sat}%, 68%)`);
	}
	return tail;
}

function buildThemeLayer(
	spec: PaletteSpec,
	base: PaletteLayerBase,
	tail: string[],
	globes: string[],
): PaletteLayer {
	const classColors: string[] = [];
	for (let i = 0; i < 7; i++) {
		const rot = THEME_ROTATE_HUES[i] ?? null;
		const keep = base.classColors[i] ?? base.accent;
		classColors.push(
			spec.hueOffset === 0 || rot === null
				? keep
				: hslString(
						rot + spec.hueOffset,
						70,
						fitLightness(
							rot + spec.hueOffset,
							70,
							58,
							surfacesOf(spec),
							GRAPHIC_MIN_RATIO,
						),
					),
		);
	}
	return {
		accent: base.accent,
		accentText:
			spec.light === true && base.fg !== undefined ? base.fg : base.accent,
		line: base.line,
		allow: base.ok,
		classColors,
		tailColors: tail,
		globeColors: globes,
		glowSat: 95,
	};
}

function buildPresetLayer(
	spec: PaletteSpec,
	base: PaletteLayerBase,
	tail: string[],
	globes: string[],
): PaletteLayer {
	const classColors: string[] = [];
	const preset = LIVING_PALETTE_PRESETS[spec.id];
	for (let i = 0; i < 7; i++) {
		classColors.push(
			i === 3
				? (base.classColors[3] ?? base.line)
				: slotColor(spec, i, 7),
		);
	}
	const tone = toneOf(spec);
	const surfaces = surfacesOf(spec);
	const light = spec.light === true;
	const mid = preset.hueBase + preset.hueSpan / 2 + spec.hueOffset;
	const fit = (h: number, s: number, l: number, ratio: number): string =>
		hslString(h, s, fitLightness(h, s, l, surfaces, ratio));
	const accentSat = tone.sat === 0 ? 0 : Math.min(100, tone.sat + 8);
	const allowHue = preset.hueBase + preset.hueSpan * 0.3 + spec.hueOffset;
	const accent =
		tone.sat === 0
			? fit(0, 0, 92, TEXT_MIN_RATIO)
			: fit(mid, accentSat, 64, TEXT_MIN_RATIO);
	const allow =
		tone.sat === 0
			? fit(0, 0, 86, GRAPHIC_MIN_RATIO)
			: fit(allowHue, accentSat, 62, GRAPHIC_MIN_RATIO);
	return {
		accent,
		accentText: accent,
		line: fit(
			mid,
			Math.min(40, tone.sat * 0.5),
			light ? 40 : 48,
			GRAPHIC_MIN_RATIO,
		),
		allow,
		classColors,
		tailColors: tail,
		globeColors: globes,
		glowSat: glowSatFor(spec),
	};
}

export function buildVerdictColors(
	spec: PaletteSpec,
	layer: PaletteLayer,
	live?: Partial<Record<keyof typeof DECISION_COLORS, string>>,
): Readonly<Record<keyof typeof DECISION_COLORS, string>> {
	const base =
		live === undefined ? DECISION_COLORS : { ...DECISION_COLORS, ...live };
	if (spec.id === "theme") return base;
	return Object.freeze({
		...base,
		allow: layer.allow,
		log: layer.classColors[1] ?? base.log,
	});
}

export const HUE_CYCLE_PERIOD_MS = 360_000;
export const HUE_CYCLE_STEP_DEG = 6;

export function cycleOffsetDeg(
	elapsedMs: number,
	periodMs: number = HUE_CYCLE_PERIOD_MS,
	stepDeg: number = HUE_CYCLE_STEP_DEG,
): number {
	if (!Number.isFinite(elapsedMs) || elapsedMs <= 0) return 0;
	const period = Math.max(1, periodMs);
	const step = Math.max(1, stepDeg);
	const deg = (elapsedMs / period) * 360;
	return (Math.floor(deg / step) * step) % 360;
}
