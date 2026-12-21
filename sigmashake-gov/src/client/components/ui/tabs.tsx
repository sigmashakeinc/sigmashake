import * as React from "react";
import { cn } from "../../lib/utils";

export interface TabItem<T extends string = string> {
	value: T;
	label: React.ReactNode;
	disabled?: boolean;
	controls?: string;
	title?: string;
	onClose?: () => void;
	closeLabel?: string;
}

export interface TabsProps<T extends string = string> {
	items: ReadonlyArray<TabItem<T>>;
	value: T;
	onChange: (next: T) => void;
	variant?: "segmented" | "underline";
	"aria-label": string;
	className?: string;
	activation?: "auto" | "manual";
}

type Step = 1 | -1 | "first" | "last";

const KEY_STEPS = new Map<string, Step>([
	["ArrowRight", 1],
	["ArrowLeft", -1],
	["Home", "first"],
	["End", "last"],
]);

function pickTarget<T extends string>(
	items: ReadonlyArray<TabItem<T>>,
	from: number,
	step: Step,
): { item: TabItem<T>; i: number } | undefined {
	const enabled = items
		.map((item, i) => ({ item, i }))
		.filter((entry) => !entry.item.disabled);
	if (enabled.length === 0) return undefined;
	if (step === "first") return enabled[0];
	if (step === "last") return enabled[enabled.length - 1];
	const pos = enabled.findIndex((entry) => entry.i === from);
	return enabled[(pos + step + enabled.length) % enabled.length];
}

const TAB_BASE = [
	"inline-flex cursor-pointer items-center justify-center whitespace-nowrap",
	"transition-colors duration-[var(--ds-duration-fast)]",
	"focus-visible:outline-2 focus-visible:outline-[var(--ds-focus-ring)]",
	"disabled:pointer-events-none disabled:text-[var(--ds-text-muted)]",
];

const SEGMENTED_DIVIDER = "border-l border-[var(--ds-border-subtle)] first:border-l-0";

function tabClassName(segmented: boolean, selected: boolean, closable: boolean): string {
	return cn(
		TAB_BASE,
		segmented
			? [
					"h-6.5 gap-1.5 px-2.5 text-xs focus-visible:-outline-offset-2",
					!closable && SEGMENTED_DIVIDER,
					selected
						? "bg-[var(--ds-surface-raised)] font-semibold text-[var(--ds-text-primary)]"
						: "bg-transparent font-medium text-[var(--ds-text-muted)] hover:bg-[var(--ds-bg-subtle)] hover:text-[var(--ds-text-secondary)]",
				]
			: [
					"-mb-px gap-1.5 border-b-2 bg-transparent px-0 py-2 text-sm font-semibold focus-visible:outline-offset-2",
					selected
						? "border-[var(--ds-accent-mark)] text-[var(--ds-text-primary)]"
						: "border-transparent text-[var(--ds-text-muted)] hover:text-[var(--ds-text-secondary)]",
				],
		closable && "pr-7",
	);
}

function TabCloseButton({ item }: { item: TabItem<string> }) {
	return (
		<button
			type="button"
			onClick={item.onClose}
			title={item.closeLabel ?? "Close tab"}
			aria-label={item.closeLabel ?? "Close tab"}
			className={cn(
				"absolute right-1 top-1/2 flex size-4 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full text-xs leading-none",
				"text-[var(--ds-text-muted)] opacity-0 transition-colors hover:bg-[var(--ds-bg-subtle)] hover:shadow-[inset_0_-2px_0_var(--ds-color-danger)]",
				"focus-visible:opacity-100 group-hover/tab:opacity-100 group-focus-within/tab:opacity-100",
				"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
			)}
		>
			<span aria-hidden="true">×</span>
		</button>
	);
}

export function Tabs<T extends string = string>({
	items,
	value,
	onChange,
	variant = "segmented",
	className,
	activation = "auto",
	"aria-label": ariaLabel,
}: TabsProps<T>) {
	const refs = React.useRef<Array<HTMLButtonElement | null>>([]);
	const segmented = variant === "segmented";

	const move = (from: number, step: Step) => {
		const target = pickTarget(items, from, step);
		if (!target) return;
		if (activation === "auto") onChange(target.item.value);
		refs.current[target.i]?.focus();
	};

	const onKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, i: number) => {
		const step = KEY_STEPS.get(e.key);
		if (step !== undefined) move(i, step);
		else if (e.key === "Delete" && items[i]?.onClose) items[i]?.onClose?.();
		else return;
		e.preventDefault();
	};

	return (
		<div
			role="tablist"
			aria-label={ariaLabel}
			className={cn(
				segmented
					? "inline-flex overflow-hidden rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)]"
					: "flex gap-4 border-b border-[var(--ds-border-subtle)]",
				className,
			)}
		>
			{items.map((item, i) => {
				const selected = item.value === value;
				const tab = (
					<button
						key={item.value}
						ref={(el) => {
							refs.current[i] = el;
						}}
						type="button"
						role="tab"
						aria-selected={selected}
						aria-controls={item.controls}
						title={item.title}
						tabIndex={selected || activation === "manual" ? 0 : -1}
						disabled={item.disabled}
						onClick={() => onChange(item.value)}
						onKeyDown={(e) => onKeyDown(e, i)}
						className={tabClassName(segmented, selected, !!item.onClose)}
					>
						{item.label}
					</button>
				);
				if (!item.onClose) return tab;
				return (
					<span
						key={item.value}
						role="presentation"
						className={cn(
							"group/tab relative inline-flex",
							segmented && SEGMENTED_DIVIDER,
						)}
					>
						{tab}
						<TabCloseButton item={item} />
					</span>
				);
			})}
		</div>
	);
}
