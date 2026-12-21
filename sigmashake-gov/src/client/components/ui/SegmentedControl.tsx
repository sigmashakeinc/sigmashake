import type * as React from "react";
import { cn } from "../../lib/utils";

export interface SegmentedItem<T extends string = string> {
	value: T;
	label: React.ReactNode;
	disabled?: boolean;
	title?: string;
}

export interface SegmentedControlProps<T extends string = string> {
	items: ReadonlyArray<SegmentedItem<T>>;
	value: T;
	onChange: (next: T) => void;
	"aria-label": string;
	className?: string;
}

export function SegmentedControl<T extends string = string>({
	items,
	value,
	onChange,
	className,
	"aria-label": ariaLabel,
}: SegmentedControlProps<T>) {
	return (
		<div
			role="group"
			aria-label={ariaLabel}
			className={cn("ss-segmented", className)}
		>
			{items.map((item) => (
				<button
					key={item.value}
					type="button"
					className="ss-segmented-item"
					aria-pressed={item.value === value}
					disabled={item.disabled}
					title={item.title}
					onClick={() => onChange(item.value)}
				>
					{item.label}
				</button>
			))}
		</div>
	);
}
