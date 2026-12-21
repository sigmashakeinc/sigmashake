import type * as React from "react";
import { cn } from "../../lib/utils";

export function Table({
	className,
	...props
}: React.HTMLAttributes<HTMLTableElement>) {
	return (
		<div className="w-full overflow-auto rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-canvas)]">
			<table
				className={cn(
					"w-full border-collapse text-sm tabular-nums text-[var(--ds-text-primary)] caption-bottom",
					className,
				)}
				{...props}
			/>
		</div>
	);
}

export function TableHeader({
	className,
	...props
}: React.HTMLAttributes<HTMLTableSectionElement>) {
	return (
		<thead
			className={cn("bg-[var(--ds-bg-surface)] border-b border-[var(--ds-border-subtle)]", className)}
			{...props}
		/>
	);
}

export function TableBody({
	className,
	...props
}: React.HTMLAttributes<HTMLTableSectionElement>) {
	return <tbody className={cn("", className)} {...props} />;
}

export function TableRow({
	className,
	...props
}: React.HTMLAttributes<HTMLTableRowElement>) {
	return (
		<tr
			className={cn(
				"border-t border-[var(--ds-line-faint)] first:border-t-0 transition-colors",
				"duration-[var(--ds-duration-fast)] hover:bg-[var(--ds-bg-subtle)]",
				className,
			)}
			{...props}
		/>
	);
}

export function TableHead({
	className,
	...props
}: React.ThHTMLAttributes<HTMLTableCellElement>) {
	return (
		<th
			className={cn(
				"h-[var(--ss-list-row-h)] px-[var(--ss-cell-pad-x)] text-left align-middle text-xs font-semibold",
				"text-[var(--ds-text-muted)] whitespace-nowrap",
				className,
			)}
			{...props}
		/>
	);
}

export function TableCell({
	className,
	...props
}: React.TdHTMLAttributes<HTMLTableCellElement>) {
	return (
		<td
			className={cn(
				"h-[var(--ss-list-row-h)] px-[var(--ss-cell-pad-x)] align-middle text-sm text-[var(--ds-text-primary)]",
				className,
			)}
			{...props}
		/>
	);
}
