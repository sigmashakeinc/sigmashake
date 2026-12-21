import { cva, type VariantProps } from "../../lib/cva";
import type * as React from "react";
import { cn } from "../../lib/utils";
import {
	DECISION_TONE_CLASS,
	type DecisionId,
} from "./tone";

const DOT =
	"before:content-[''] before:size-2 before:shrink-0 before:rounded-full before:bg-[var(--tone)]";
const TONE_BORDER = "border-[color-mix(in_srgb,var(--tone)_40%,transparent)]";
const TONE_FILL = "bg-[color-mix(in_srgb,var(--tone)_12%,var(--ds-bg-surface))]";
const PILL_INK = "text-[var(--ds-text-primary)]";
const TONED = [DOT, TONE_BORDER, TONE_FILL, PILL_INK];

const badgeVariants = cva(
	[
		"inline-flex items-center gap-1.5 rounded-full border",
		"text-xs font-medium leading-4.5 whitespace-nowrap",
	],
	{
		variants: {
			size: {
				md: "h-5 px-2",
				lg: "h-6 px-2.5",
			},
			variant: {
				gray: "bg-[var(--ds-bg-subtle)] text-[var(--ds-text-secondary)] border-[var(--ds-border-subtle)]",
				outline:
					"bg-transparent text-[var(--ds-text-secondary)] border-[var(--ds-border-subtle)]",
				green: [DECISION_TONE_CLASS.allow, ...TONED],
				red: [DECISION_TONE_CLASS.block, ...TONED],
				amber: [DECISION_TONE_CLASS.ask, ...TONED],
				blue: [DECISION_TONE_CLASS.force, ...TONED],
				purple: [DECISION_TONE_CLASS.log, ...TONED],
				success: [DECISION_TONE_CLASS.allow, ...TONED],
				error: [DECISION_TONE_CLASS.block, ...TONED],
				warning: [DECISION_TONE_CLASS.ask, ...TONED],
				info: [DECISION_TONE_CLASS.force, ...TONED],
			},
		},
		defaultVariants: { variant: "outline", size: "md" },
	},
);

export interface BadgeProps
	extends React.HTMLAttributes<HTMLSpanElement>,
		VariantProps<typeof badgeVariants> {}

export function badgeClass(
	options: VariantProps<typeof badgeVariants> & { className?: string } = {},
): string {
	return cn(badgeVariants(options));
}

export function Badge({ className, variant, size, ...props }: BadgeProps) {
	return (
		<span className={cn(badgeVariants({ variant, size, className }))} {...props} />
	);
}

export interface DecisionTagProps
	extends React.HTMLAttributes<HTMLSpanElement> {
	decision: DecisionId;
}

export function DecisionTag({
	decision,
	className,
	children,
	...props
}: DecisionTagProps) {
	return (
		<span
			data-decision={decision}
			className={cn(
				"inline-flex h-5 items-center gap-1.5 rounded-[var(--ss-radius-xs)] border px-2",
				"font-mono text-xs font-medium uppercase leading-4.5 tracking-[0.08em] whitespace-nowrap",
				TONE_BORDER,
				TONE_FILL,
				PILL_INK,
				DOT,
				DECISION_TONE_CLASS[decision],
				className,
			)}
			{...props}
		>
			{children ?? decision}
		</span>
	);
}

type PillTone = "ok" | "warn" | "bad" | "info" | "idle";

const PILL_STATE: Record<PillTone, string> = {
	ok: "success",
	warn: "attention",
	bad: "danger",
	info: "info",
	idle: "neutral",
};

const PILL_TONE_CLASS: Record<PillTone, string> = {
	ok: DECISION_TONE_CLASS.allow,
	warn: DECISION_TONE_CLASS.ask,
	bad: DECISION_TONE_CLASS.block,
	info: DECISION_TONE_CLASS.force,
	idle: DECISION_TONE_CLASS.shadow,
};

export interface StatusPillProps extends React.HTMLAttributes<HTMLSpanElement> {
	tone?: PillTone;
	pulse?: boolean;
	size?: "md" | "lg";
}

export function StatusPill({
	tone = "idle",
	pulse = false,
	size = "md",
	className,
	...props
}: StatusPillProps) {
	return (
		<span
			data-tone={PILL_STATE[tone]}
			className={cn(
				"inline-flex items-center gap-1.5 rounded-full border",
				size === "lg" ? "h-6 px-2.5" : "h-5 px-2",
				TONE_BORDER,
				TONE_FILL,
				"text-xs font-medium leading-4.5 whitespace-nowrap",
				PILL_INK,
				DOT,
				PILL_TONE_CLASS[tone],
				pulse && "before:animate-pulse motion-reduce:before:animate-none",
				className,
			)}
			{...props}
		/>
	);
}
