import type * as React from "react";
import { cn } from "../../lib/utils";

export interface EmptyStateProps
	extends Omit<React.HTMLAttributes<HTMLDivElement>, "title"> {
	title: React.ReactNode;
	description?: React.ReactNode;
	icon?: React.ReactNode;
	action?: React.ReactNode;
}

export function EmptyState({
	title,
	description,
	icon,
	action,
	className,
	...props
}: EmptyStateProps) {
	return (
		<div
			className={cn(
				"flex flex-col items-center justify-center gap-2 px-4 py-12 text-center",
				"rounded-[var(--ss-radius-sm)] border border-dashed border-[var(--ds-border-subtle)]",
				className,
			)}
			{...props}
		>
			{icon ? (
				<div aria-hidden="true" className="text-[var(--ds-text-muted)]">
					{icon}
				</div>
			) : null}
			<p className="m-0 text-lg font-semibold text-[var(--ds-text-primary)]">
				{title}
			</p>
			{description ? (
				<p className="m-0 max-w-[40ch] text-sm text-[var(--ds-text-secondary)]">
					{description}
				</p>
			) : null}
			{action ? <div className="mt-2">{action}</div> : null}
		</div>
	);
}
