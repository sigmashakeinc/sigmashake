import * as React from "react";
import { cn } from "../../lib/utils";

export interface CheckProps
	extends Omit<React.InputHTMLAttributes<HTMLInputElement>, "type"> {
	label?: React.ReactNode;
	labelClassName?: string;
}

function makeCheck(type: "checkbox" | "radio", name: string) {
	const Comp = React.forwardRef<HTMLInputElement, CheckProps>(
		({ label, className, labelClassName, disabled, ...props }, ref) => {
			const input = (
				<input
					ref={ref}
					type={type}
					disabled={disabled}
					className={cn(
						"size-4 shrink-0 cursor-pointer accent-[var(--ds-color-primary)]",
						"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
						"disabled:cursor-not-allowed disabled:accent-[var(--ds-text-muted)]",
						className,
					)}
					{...props}
				/>
			);
			if (label === undefined) return input;
			return (
				<label
					className={cn(
						"inline-flex min-h-[var(--ss-row-h)] items-center gap-2 text-sm text-[var(--ds-text-primary)]",
						disabled ? "cursor-not-allowed text-[var(--ds-text-muted)]" : "cursor-pointer",
						labelClassName,
					)}
				>
					{input}
					<span>{label}</span>
				</label>
			);
		},
	);
	Comp.displayName = name;
	return Comp;
}

export const Checkbox = makeCheck("checkbox", "Checkbox");
export const Radio = makeCheck("radio", "Radio");
