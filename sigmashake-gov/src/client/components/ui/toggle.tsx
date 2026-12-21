import { cn } from "../../lib/utils";

interface ToggleProps {
	checked: boolean;
	onChange: (next: boolean) => void;
	disabled?: boolean;
	size?: "sm" | "md";
	tone?: "brand" | "danger";
	label?: string;
	title?: string | undefined;
	id?: string;
	ariaDescribedBy?: string | undefined;
}

function defaultToggleTitle(label: string | undefined, checked: boolean): string {
	if (label) return `${label} — ${checked ? "on" : "off"}`;
	return checked ? "On" : "Off";
}

function trackClassName(small: boolean, danger: boolean): string {
	return cn(
		"group relative inline-flex shrink-0 items-center rounded-full border p-[2px] cursor-pointer",
		"border-[var(--ds-border-strong)] bg-[var(--ds-bg-subtle)]",
		"transition-colors duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
		"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
		"disabled:cursor-not-allowed disabled:border-[var(--ds-border-subtle)] disabled:bg-[var(--ds-bg-surface)]",
		"disabled:aria-checked:border-[var(--ds-border-subtle)] disabled:aria-checked:bg-[var(--ds-bg-subtle)]",
		small ? "h-4 w-7" : "h-5 w-9",
		danger
			? "aria-checked:border-[var(--ds-color-danger)] aria-checked:bg-[var(--ds-color-danger)]"
			: "aria-checked:border-[var(--ds-toggle-on)] aria-checked:bg-[var(--ds-toggle-on)]",
	);
}

function thumbClassName(small: boolean, danger: boolean): string {
	return cn(
		"pointer-events-none block rounded-full bg-[var(--ds-text-secondary)]",
		"transition-transform duration-[var(--ds-duration-fast)] ease-[var(--ds-ease-standard)]",
		"motion-reduce:transition-none",
		"group-disabled:bg-[var(--ds-text-muted)] group-disabled:group-aria-checked:bg-[var(--ds-text-muted)]",
		small ? "size-2.5 group-aria-checked:translate-x-3" : "size-3.5 group-aria-checked:translate-x-4",
		danger
			? "group-aria-checked:bg-[var(--ds-button-danger-fg)]"
			: "group-aria-checked:bg-[var(--ds-toggle-on-thumb)]",
	);
}

export function Toggle({
	checked,
	onChange,
	disabled,
	size = "md",
	tone = "brand",
	label,
	title,
	id,
	ariaDescribedBy,
}: ToggleProps) {
	const small = size === "sm";
	const danger = tone === "danger";
	return (
		<button
			type="button"
			id={id}
			role="switch"
			aria-checked={checked}
			aria-label={label}
			aria-describedby={ariaDescribedBy}
			title={title ?? defaultToggleTitle(label, checked)}
			disabled={disabled}
			onClick={() => onChange(!checked)}
			className={trackClassName(small, danger)}
		>
			<span aria-hidden="true" className={thumbClassName(small, danger)} />
		</button>
	);
}
