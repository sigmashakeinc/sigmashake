import { isRedTone } from "../../lib/red-tone";

export type DecisionId =
	| "allow"
	| "block"
	| "ask"
	| "force"
	| "log"
	| "shadow";

export type MetricTone =
	| "neutral"
	| "green"
	| "red"
	| "amber"
	| "blue"
	| "purple"
	| "gray";

export const DECISION_COLOR: Record<DecisionId, string> = {
	allow: "var(--ds-decision-allow)",
	block: "var(--ds-decision-block)",
	ask: "var(--ds-decision-ask)",
	force: "var(--ds-decision-force)",
	log: "var(--ds-decision-log)",
	shadow: "var(--ds-decision-shadow)",
};

export const DECISION_TONE_CLASS: Record<DecisionId, string> = {
	allow: "[--tone:var(--ds-decision-allow)]",
	block: "[--tone:var(--ds-decision-block)]",
	ask: "[--tone:var(--ds-decision-ask)]",
	force: "[--tone:var(--ds-decision-force)]",
	log: "[--tone:var(--ds-decision-log)]",
	shadow: "[--tone:var(--ds-decision-shadow)]",
};

export const DECISION_TEXT_CLASS: Record<DecisionId, string> = {
	allow: "text-[var(--ds-decision-allow)]",
	block: "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2",
	ask: "text-[var(--ds-decision-ask)]",
	force: "text-[var(--ds-decision-force)]",
	log: "text-[var(--ds-decision-log)]",
	shadow: "text-[var(--ds-decision-shadow)]",
};

export const DECISION_BORDER_L_CLASS: Record<DecisionId, string> = {
	allow: "border-l-[var(--ds-decision-allow)]",
	block: "border-l-[var(--ds-decision-block)]",
	ask: "border-l-[var(--ds-decision-ask)]",
	force: "border-l-[var(--ds-decision-force)]",
	log: "border-l-[var(--ds-decision-log)]",
	shadow: "border-l-[var(--ds-decision-shadow)]",
};

export const TONE_DECISION: Record<
	Exclude<MetricTone, "neutral" | "gray">,
	DecisionId
> = {
	green: "allow",
	red: "block",
	amber: "ask",
	blue: "force",
	purple: "log",
};

export const TONE_TEXT_CLASS: Record<MetricTone, string> = {
	neutral: "text-[var(--ds-text-primary)]",
	green: DECISION_TEXT_CLASS.allow,
	red: DECISION_TEXT_CLASS.block,
	amber: DECISION_TEXT_CLASS.ask,
	blue: DECISION_TEXT_CLASS.force,
	purple: DECISION_TEXT_CLASS.log,
	gray: "text-[var(--ds-text-muted)]",
};

export const TONE_FILL_CLASS: Record<MetricTone, string> = {
	neutral: "bg-[var(--ds-color-primary)]",
	green: "bg-[var(--ds-decision-allow)]",
	red: "bg-[var(--ds-decision-block)]",
	amber: "bg-[var(--ds-decision-ask)]",
	blue: "bg-[var(--ds-decision-force)]",
	purple: "bg-[var(--ds-decision-log)]",
	gray: "bg-[var(--ds-border-strong)]",
};

export const TONE_COLOR: Record<MetricTone, string> = {
	neutral: "var(--ds-text-primary)",
	green: DECISION_COLOR.allow,
	red: DECISION_COLOR.block,
	amber: DECISION_COLOR.ask,
	blue: DECISION_COLOR.force,
	purple: DECISION_COLOR.log,
	gray: "var(--ds-text-muted)",
};

export { isRedTone };

export const TEXT_INK = "var(--ds-text-primary)";

export function toneTextStyle(color: string): {
	color: string;
	textDecoration?: string;
	textDecorationColor?: string;
	textDecorationThickness?: string;
	textUnderlineOffset?: string;
} {
	if (!isRedTone(color)) return { color };
	return {
		color: TEXT_INK,
		textDecoration: "underline",
		textDecorationColor: color,
		textDecorationThickness: "0.125rem",
		textUnderlineOffset: "0.125rem",
	};
}

export function dataToneTextStyle(color: string): ReturnType<typeof toneTextStyle> {
	const style = toneTextStyle(color);
	if (style.color === TEXT_INK) return style;
	return { ...style, color: ["color-mix(in srgb, ", color, " 40%, ", TEXT_INK, ")"].join("") };
}
