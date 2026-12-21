import { cva, type VariantProps } from "../../lib/cva";
import * as React from "react";
import { cn } from "../../lib/utils";

const cardVariants = cva(
	[
		"flex flex-col min-h-0 overflow-hidden",
		"bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)]",
		"border border-[var(--ds-border-subtle)] rounded-[var(--ss-radius-md)]",
	],
	{
		variants: {
			headed: {
				yes: "bg-[var(--ds-bg-canvas)]",
				no: "",
			},
			variant: {
				default: "",
				interactive: [
					"cursor-pointer transition-[border-color]",
					"duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
					"hover:border-[var(--ds-border-strong)]",
					"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
				],
				flush: "bg-transparent border-[var(--ds-line-faint)] shadow-none",
			},
			size: {
				default: "",
				lg: "rounded-[var(--ss-radius-xl)]",
			},
		},
		defaultVariants: { variant: "default", size: "default" },
	},
);

export interface CardProps
	extends React.HTMLAttributes<HTMLElement>,
		Omit<VariantProps<typeof cardVariants>, "headed"> {
	as?: "div" | "aside" | "article" | "section";
}

export function Card({
	as: Tag = "div",
	className,
	variant,
	size,
	children,
	...props
}: CardProps) {
	const headed = React.Children.toArray(children).some(
		(child) => React.isValidElement(child) && child.type === CardHeader,
	);
	const variantProps = {
		headed: headed ? ("yes" as const) : ("no" as const),
		...(variant === undefined ? {} : { variant }),
		...(size === undefined ? {} : { size }),
		className,
	};
	return (
		<Tag className={cn(cardVariants(variantProps))} {...props}>
			{children}
		</Tag>
	);
}

export function CardHeader({
	className,
	...props
}: React.HTMLAttributes<HTMLDivElement>) {
	return (
		<div
			data-card-header=""
			className={cn(
				"flex items-center justify-between gap-2 shrink-0",
				"min-h-[var(--ss-list-row-h)] px-[var(--ss-cell-pad-x)] py-0",
				"bg-[var(--ds-bg-surface)] border-b border-[var(--ds-border-subtle)]",
				className,
			)}
			{...props}
		/>
	);
}

const OVERFLOW_VISIBLE = /(?:^|\s)overflow-visible(?:\s|$)/;

export function CardContent({
	className,
	tabIndex,
	...props
}: React.HTMLAttributes<HTMLDivElement>) {
	const ref = React.useRef<HTMLDivElement>(null);
	const [overflows, setOverflows] = React.useState(false);
	const clips = !OVERFLOW_VISIBLE.test(className ?? "");
	React.useEffect(() => {
		const el = ref.current;
		if (el === null || !clips) return;
		const measure = () => setOverflows(el.scrollHeight > el.clientHeight);
		measure();
		const resize =
			typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
		const mutate =
			typeof MutationObserver === "undefined" ? null : new MutationObserver(measure);
		resize?.observe(el);
		mutate?.observe(el, { childList: true, subtree: true, characterData: true });
		return () => {
			resize?.disconnect();
			mutate?.disconnect();
		};
	}, [clips]);
	return (
		<div
			ref={ref}
			className={cn("px-4 py-3 flex-1 min-h-0 overflow-auto", className)}
			tabIndex={tabIndex ?? (clips && overflows ? 0 : undefined)}
			{...props}
		/>
	);
}

export function CardFooter({
	className,
	...props
}: React.HTMLAttributes<HTMLDivElement>) {
	return (
		<div
			className={cn(
				"px-4 py-3 shrink-0 border-t border-[var(--ds-border-subtle)]",
				className,
			)}
			{...props}
		/>
	);
}

const listRowVariants = cva(
	[
		"flex w-full items-center gap-3 text-left font-[var(--font-sans)]",
		"text-[var(--ds-text-primary)]",
	],
	{
		variants: {
			variant: {
				row: [
					"px-3.5 py-3 bg-transparent",
					"border-0 border-b border-solid border-[var(--ds-line-faint)] last:border-b-0",
				],
				card: [
					"flex-col items-stretch gap-0 px-4 py-3.5",
					"rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)]",
					"bg-[var(--ds-bg-surface)] [&+&]:mt-2",
				],
				item: [
					"gap-2 px-2.5 py-1.5 text-xs",
					"rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)]",
					"bg-[var(--ds-bg-surface)]",
				],
				bare: "gap-2 px-2.5 py-1.5 border-0 bg-transparent",
			},
		},
		defaultVariants: { variant: "row" },
	},
);

const LIST_ROW_INTERACTIVE = [
	"cursor-pointer transition-colors",
	"duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
	"hover:bg-[var(--ds-bg-subtle)]",
	"focus-visible:outline-2 focus-visible:-outline-offset-2",
	"focus-visible:outline-[var(--ds-focus-ring)]",
];

const LIST_ROW_SELECTED =
	"bg-[var(--ds-bg-subtle)] border-[var(--ds-border-strong)]";

export interface ListGroupProps extends React.HTMLAttributes<HTMLElement> {
	as?: "div" | "ul";
}

export function ListGroup({
	as: Tag = "div",
	className,
	...props
}: ListGroupProps) {
	return (
		<Tag
			className={cn(
				"overflow-hidden rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)]",
				className,
			)}
			{...props}
		/>
	);
}

export interface ListRowProps
	extends React.HTMLAttributes<HTMLDivElement>,
		VariantProps<typeof listRowVariants> {
	interactive?: boolean;
	selected?: boolean;
}

export function ListRow({
	className,
	variant,
	interactive = false,
	selected = false,
	...props
}: ListRowProps) {
	return (
		<div
			className={cn(
				listRowVariants(variant === undefined ? {} : { variant }),
				interactive && LIST_ROW_INTERACTIVE,
				selected && LIST_ROW_SELECTED,
				className,
			)}
			{...props}
		/>
	);
}

export interface ListRowButtonProps
	extends React.ButtonHTMLAttributes<HTMLButtonElement>,
		Pick<VariantProps<typeof listRowVariants>, "variant"> {
	selected?: boolean;
}

export const ListRowButton = React.forwardRef<
	HTMLButtonElement,
	ListRowButtonProps
>(({ className, variant, selected = false, type = "button", ...props }, ref) => (
	<button
		ref={ref}
		type={type}
		className={cn(
			listRowVariants(variant === undefined ? {} : { variant }),
			LIST_ROW_INTERACTIVE,
			"disabled:cursor-not-allowed disabled:text-[var(--ds-text-muted)]",
			selected && LIST_ROW_SELECTED,
			className,
		)}
		{...props}
	/>
));
ListRowButton.displayName = "ListRowButton";
