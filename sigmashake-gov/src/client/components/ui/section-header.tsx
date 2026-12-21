import type * as React from "react";
import { cn } from "../../lib/utils";

export interface EyebrowProps extends React.HTMLAttributes<HTMLElement> {
	as?: "p" | "span" | "div" | "h1" | "h2" | "h3";
}

export function Eyebrow({ as: Tag = "p", className, ...props }: EyebrowProps) {
	return (
		<Tag
			className={cn(
				"m-0 text-xs font-semibold uppercase tracking-[0.02em] text-[var(--ds-text-muted)]",
				className,
			)}
			{...props}
		/>
	);
}

export interface SectionHeaderProps
	extends Omit<React.HTMLAttributes<HTMLDivElement>, "title"> {
	title: React.ReactNode;
	eyebrow?: React.ReactNode;
	level?: 1 | 2 | 3 | 4;
	actions?: React.ReactNode;
}

export function SectionHeader({
	title,
	eyebrow,
	level = 2,
	actions,
	className,
	...props
}: SectionHeaderProps) {
	const Heading = `h${level}` as const;
	return (
		<div
			className={cn("flex flex-wrap items-end justify-between gap-2", className)}
			{...props}
		>
			<div className="min-w-0">
				{eyebrow ? <Eyebrow className="mb-1">{eyebrow}</Eyebrow> : null}
				<Heading className="m-0 text-lg font-semibold text-[var(--ds-text-primary)]">
					{title}
				</Heading>
			</div>
			{actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
		</div>
	);
}
