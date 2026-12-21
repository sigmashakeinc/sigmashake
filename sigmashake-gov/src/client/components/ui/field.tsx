import * as React from "react";
import { cva, type VariantProps } from "../../lib/cva";
import { cn } from "../../lib/utils";

const controlVariants = cva(
	[
		"w-full rounded-[var(--ss-radius-sm)] border font-[var(--font-sans)]",
		"border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)]",
		"placeholder:text-[var(--ds-text-muted)]",
		"transition-colors duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
		"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
		"aria-[invalid=true]:border-[var(--ds-color-danger)]",
		"disabled:pointer-events-none disabled:cursor-not-allowed",
		"disabled:border-[var(--ds-border-subtle)] disabled:bg-[var(--ds-bg-surface)]",
		"disabled:text-[var(--ds-text-muted)]",
	],
	{
		variants: {
			controlSize: {
				sm: "min-h-[calc(var(--ss-row-h)_-_var(--space-1))] px-2 text-xs",
				md: "min-h-[var(--ss-row-h)] px-3 text-sm",
				lg: "min-h-[calc(var(--ss-row-h)_+_var(--space-2))] px-4 text-base",
			},
		},
		defaultVariants: { controlSize: "md" },
	},
);

type ControlSize = NonNullable<
	VariantProps<typeof controlVariants>["controlSize"]
>;

function controlClass(controlSize: ControlSize | undefined, className?: string) {
	return cn(
		controlVariants(
			controlSize === undefined ? { className } : { controlSize, className },
		),
	);
}

export interface InputProps
	extends Omit<React.InputHTMLAttributes<HTMLInputElement>, "size"> {
	controlSize?: ControlSize;
}

export const Input = React.forwardRef<HTMLInputElement, InputProps>(
	({ className, controlSize, ...props }, ref) => (
		<input ref={ref} className={controlClass(controlSize, className)} {...props} />
	),
);
Input.displayName = "Input";

export interface RangeProps
	extends Omit<React.InputHTMLAttributes<HTMLInputElement>, "size" | "type"> {
	valueText?: string;
}

export const Range = React.forwardRef<HTMLInputElement, RangeProps>(
	({ className, valueText, ...props }, ref) => (
		<input
			ref={ref}
			type="range"
			aria-valuetext={valueText}
			className={cn(
				"h-6 w-full cursor-pointer accent-[var(--ds-color-primary)]",
				"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
				"disabled:pointer-events-none disabled:cursor-not-allowed disabled:accent-[var(--ds-text-muted)]",
				className,
			)}
			{...props}
		/>
	),
);
Range.displayName = "Range";

export interface TextareaProps
	extends React.TextareaHTMLAttributes<HTMLTextAreaElement> {
	controlSize?: ControlSize;
}

export const Textarea = React.forwardRef<HTMLTextAreaElement, TextareaProps>(
	({ className, controlSize, ...props }, ref) => (
		<textarea
			ref={ref}
			className={controlClass(controlSize, cn("py-2 leading-5", className))}
			{...props}
		/>
	),
);
Textarea.displayName = "Textarea";

export interface SelectProps
	extends Omit<React.SelectHTMLAttributes<HTMLSelectElement>, "size"> {
	controlSize?: ControlSize;
}

export const Select = React.forwardRef<HTMLSelectElement, SelectProps>(
	({ className, controlSize, ...props }, ref) => (
		<select
			ref={ref}
			className={controlClass(controlSize, cn("cursor-pointer pr-8", className))}
			{...props}
		/>
	),
);
Select.displayName = "Select";

export function Label({
	className,
	...props
}: React.LabelHTMLAttributes<HTMLLabelElement>) {
	return (
		<label
			className={cn(
				"mb-1 block text-sm font-semibold text-[var(--ds-text-primary)]",
				className,
			)}
			{...props}
		/>
	);
}

export function FieldHelp({
	className,
	...props
}: React.HTMLAttributes<HTMLParagraphElement>) {
	return (
		<p
			className={cn("mt-1 text-sm text-[var(--ds-text-muted)]", className)}
			{...props}
		/>
	);
}

export function FieldError({
	className,
	...props
}: React.HTMLAttributes<HTMLParagraphElement>) {
	return (
		<p
			role="alert"
			className={cn("mt-1 text-sm text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-color-danger)] pl-2", className)}
			{...props}
		/>
	);
}
