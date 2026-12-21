import { cva, type VariantProps } from "../../lib/cva";
import * as React from "react";
import { cn } from "../../lib/utils";

const SIZE_SM = "min-h-[calc(var(--ss-row-h)_-_var(--space-1))] px-2 text-xs";
const SIZE_MD = "min-h-[var(--ss-row-h)] px-3 text-sm";
const SIZE_LG = "min-h-[calc(var(--ss-row-h)_+_var(--space-2))] px-4 text-base";

const buttonVariants = cva(
	[
		"relative inline-flex items-center justify-center gap-2 overflow-hidden",
		"rounded-[var(--ss-radius-sm)] border font-medium whitespace-nowrap select-none",
		"font-[var(--font-sans)] leading-5 cursor-pointer",
		"transition-[background-color,border-color,color]",
		"duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
		"focus-visible:outline-2 focus-visible:outline-offset-2",
		"focus-visible:outline-[var(--ds-focus-ring)]",
		"disabled:pointer-events-none disabled:cursor-not-allowed",
		"disabled:bg-[var(--ds-bg-surface)] disabled:border-[var(--ds-border-subtle)]",
		"disabled:text-[var(--ds-text-muted)] disabled:[--spin:var(--ds-text-muted)]",
		"aria-busy:text-transparent aria-busy:pointer-events-none disabled:aria-busy:text-transparent",
		"aria-busy:after:content-[''] aria-busy:after:absolute aria-busy:after:size-[0.9rem]",
		"aria-busy:after:rounded-full aria-busy:after:border-2",
		"aria-busy:after:border-[color-mix(in_srgb,var(--spin)_30%,transparent)]",
		"aria-busy:after:border-t-[var(--spin)] aria-busy:after:animate-spin",
		"motion-reduce:aria-busy:after:animate-none",
	],
	{
		variants: {
			variant: {
				primary: [
					"[--spin:var(--ds-button-primary-fg)]",
					"bg-[var(--ds-color-primary)] border-[var(--ds-color-primary)]",
					"text-[var(--ds-button-primary-fg)]",
					"hover:bg-[var(--ds-color-primary-hover)] hover:border-[var(--ds-color-primary-hover)]",
				],
				secondary: [
					"[--spin:var(--ds-text-primary)]",
					"bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)]",
					"text-[var(--ds-text-primary)] hover:bg-[var(--ds-bg-subtle)]",
				],
				outline: [
					"[--spin:var(--ds-text-primary)]",
					"bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)]",
					"text-[var(--ds-text-primary)] hover:bg-[var(--ds-bg-subtle)]",
				],
				ghost: [
					"[--spin:var(--ds-text-primary)]",
					"bg-transparent border-transparent",
					"text-[var(--ds-text-primary)] hover:bg-[var(--ds-bg-subtle)]",
				],
				danger: [
					"[--spin:var(--ds-text-primary)]",
					"bg-transparent border-[var(--ss-danger-border)]",
					"text-[var(--ds-text-primary)]",
					"hover:bg-[var(--ds-color-danger)] hover:border-[var(--ds-color-danger)]",
					"hover:text-[var(--ds-button-danger-fg)]",
				],
				"danger-solid": [
					"[--spin:var(--ds-button-danger-fg)]",
					"bg-[var(--ds-color-danger)] border-[var(--ds-color-danger)]",
					"text-[var(--ds-button-danger-fg)]",
					"hover:bg-[var(--ds-color-danger-hover)] hover:border-[var(--ds-color-danger-hover)]",
				],
			},
			size: {
				sm: SIZE_SM,
				md: SIZE_MD,
				lg: SIZE_LG,
				icon: "size-[var(--ss-row-h)] min-w-0 p-0 text-sm",
				"32": SIZE_SM,
				"40": SIZE_MD,
				"48": SIZE_LG,
			},
		},
		defaultVariants: { variant: "primary", size: "md" },
	},
);

export interface ButtonProps
	extends React.ButtonHTMLAttributes<HTMLButtonElement>,
		VariantProps<typeof buttonVariants> {}

export function buttonClass(
	options: VariantProps<typeof buttonVariants> & { className?: string } = {},
): string {
	const { variant, size, className } = options;
	return cn(
		buttonVariants({
			...(variant === undefined ? {} : { variant }),
			...(size === undefined ? {} : { size }),
			className,
		}),
		"no-underline hover:no-underline",
	);
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
	({ className, variant, size, ...props }, ref) => {
		const variantProps = {
			...(variant === undefined ? {} : { variant }),
			...(size === undefined ? {} : { size }),
			className,
		};
		return (
			<button
				ref={ref}
				className={cn(buttonVariants(variantProps))}
				{...props}
			/>
		);
	},
);
Button.displayName = "Button";

const iconButtonVariants = cva(
	[
		"inline-flex shrink-0 items-center justify-center p-0 cursor-pointer",
		"rounded-[var(--ss-radius-sm)] border border-transparent bg-transparent",
		"text-[var(--ds-text-secondary)] hover:bg-[var(--ds-bg-subtle)]",
		"transition-[background-color,color] duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
		"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
		"disabled:pointer-events-none disabled:cursor-not-allowed disabled:text-[var(--ds-text-muted)]",
		"[&_svg]:size-4 [&_svg]:shrink-0",
	],
	{
		variants: {
			variant: {
				ghost: "hover:text-[var(--ds-text-primary)]",
				secondary: [
					"border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)]",
					"hover:text-[var(--ds-text-primary)]",
				],
				outline: [
					"border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)]",
					"hover:text-[var(--ds-text-primary)]",
				],
				danger:
					"hover:text-[var(--ds-text-primary)] hover:shadow-[inset_0_-2px_0_var(--ds-color-danger)] focus-visible:text-[var(--ds-text-primary)] focus-visible:shadow-[inset_0_-2px_0_var(--ds-color-danger)]",
			},
			size: {
					sm: "size-[calc(var(--ss-row-h)_-_var(--space-1))]",
					md: "size-[var(--ss-row-h)]",
					lg: "size-[calc(var(--ss-row-h)_+_var(--space-2))] [&_svg]:size-5",
				},
		},
		defaultVariants: { variant: "ghost", size: "md" },
	},
);

export interface IconButtonProps
	extends Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, "aria-label">,
		VariantProps<typeof iconButtonVariants> {
	"aria-label": string;
}

export const IconButton = React.forwardRef<HTMLButtonElement, IconButtonProps>(
	({ className, variant, size, type = "button", ...props }, ref) => (
		<button
			ref={ref}
			type={type}
			className={cn(
				iconButtonVariants({
					...(variant === undefined ? {} : { variant }),
					...(size === undefined ? {} : { size }),
					className,
				}),
			)}
			{...props}
		/>
	),
);
IconButton.displayName = "IconButton";
