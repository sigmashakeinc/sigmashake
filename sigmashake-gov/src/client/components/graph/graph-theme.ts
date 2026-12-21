import type { Decision } from "../../core/types";
import { subscribeTheme } from "../../hooks/useTheme";
import { refreshCodeFamily } from "../../lib/canvas-font";
import { resolveCssColor } from "../bits/lib/resolve-color";
import { DECISION_COLORS } from "./types";

export interface GraphTheme {
	readonly surface: string;
	readonly line: string;
	readonly fg: string;
	readonly fgDim: string;
	readonly accent: string;
	readonly decisions: Readonly<Record<Decision, string>>;
}

export const GRAPH_THEME_FALLBACK: GraphTheme = Object.freeze({
	surface: "#0a0a0f",
	line: "#3f3f46",
	fg: "#e0e7ff",
	fgDim: "#94a3b8",
	accent: "#38bdf8",
	decisions: DECISION_COLORS,
});

const HEX6 = /^#[0-9a-f]{6}$/i;

function role(name: string, fallback: string): string {
	const raw = resolveCssColor(`var(${name})`, fallback);
	return HEX6.test(raw) ? raw.toLowerCase() : fallback;
}

function readDecisions(): Readonly<Record<Decision, string>> {
	return Object.freeze({
		allow: role("--color-decision-allow", DECISION_COLORS.allow),
		block: role("--color-decision-block", DECISION_COLORS.block),
		ask: role("--color-decision-ask", DECISION_COLORS.ask),
		log: role("--color-decision-log", DECISION_COLORS.log),
		force: role("--color-decision-force", DECISION_COLORS.force),
		shadow: role("--color-decision-shadow", DECISION_COLORS.shadow),
	});
}

export function readGraphTheme(): GraphTheme {
	return Object.freeze({
		surface: role("--color-surface-0", GRAPH_THEME_FALLBACK.surface),
		line: role("--color-line-1", GRAPH_THEME_FALLBACK.line),
		fg: role("--color-fg-0", GRAPH_THEME_FALLBACK.fg),
		fgDim: role("--color-fg-2", GRAPH_THEME_FALLBACK.fgDim),
		accent: role("--ds-link", GRAPH_THEME_FALLBACK.accent),
		decisions: readDecisions(),
	});
}

export function decisionHue(theme: GraphTheme, decision: string): string {
	return (
		(theme.decisions as Readonly<Record<string, string>>)[decision] ??
		theme.decisions.shadow
	);
}

export function watchGraphTheme(apply: (theme: GraphTheme) => void): () => void {
	const reread = (): void => {
		refreshCodeFamily();
		apply(readGraphTheme());
	};
	reread();
	return subscribeTheme(reread);
}
