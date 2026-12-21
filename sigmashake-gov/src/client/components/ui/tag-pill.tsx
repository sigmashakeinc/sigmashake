import * as React from "react";
import { cn } from "../../lib/utils";
import { badgeClass } from "./badge";

export type TagPillTone = "neutral" | "info" | "success" | "warning" | "danger";

const TONE_VARIANT = {
	neutral: "gray",
	info: "info",
	success: "success",
	warning: "warning",
	danger: "error",
} as const;

export interface TagPillProps {
	label: string;
	tone?: TagPillTone;
	icon?: React.ReactNode;
	title?: string;
	className?: string;
}

export function TagPill({
	label,
	tone = "neutral",
	icon,
	title,
	className,
}: TagPillProps) {
	return (
		<span
			data-tone={tone}
			title={title}
			className={cn(
				badgeClass({ variant: TONE_VARIANT[tone] }),
				"h-auto min-h-6 max-w-full gap-1 py-0.5 font-medium",
				className,
			)}
		>
			{icon ? <span aria-hidden="true">{icon}</span> : null}
			{label}
		</span>
	);
}

export interface TagPillListProps {
	label: string;
	children: React.ReactNode;
}

export function TagPillList({ label, children }: TagPillListProps) {
	return (
		<ul
			role="list"
			aria-label={label}
			className="m-0 flex list-none flex-wrap gap-2 p-0"
		>
			{React.Children.toArray(children).map((child, i) => (
				<li key={i} className="max-w-full">
					{child}
				</li>
			))}
		</ul>
	);
}
