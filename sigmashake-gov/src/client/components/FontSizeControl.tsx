import { FONT_SCALE_OPTIONS, useFontScale } from "../hooks/useFontScale";
import { cn } from "../lib/utils";

const SEG_WRAP =
	"inline-flex gap-0.5 rounded-[var(--ss-radius-md)] border border-[var(--ds-border-strong)] bg-[var(--ds-bg-subtle)] p-[3px]";
const SEG_ITEM =
	"inline-flex min-h-6 cursor-pointer items-center justify-center rounded-[var(--ss-radius-sm)] border px-2 text-xs font-semibold " +
	"transition-colors duration-[var(--ds-duration-fast)] hover:text-[var(--ds-text-primary)] " +
	"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]";
const SEG_ON =
	"border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)]";
const SEG_OFF = "border-transparent bg-transparent text-[var(--ds-text-secondary)]";

export function FontSizeControl() {
	const { scale, setScale } = useFontScale();
	return (
		<div
			role="radiogroup"
			aria-label="Font size"
			className={SEG_WRAP}
		>
			{FONT_SCALE_OPTIONS.map((opt) => {
				const active = Math.abs(opt.value - scale) < 0.001;
				return (
					<button
						key={opt.label}
						role="radio"
						aria-checked={active}
						aria-selected={active}
						onClick={() => setScale(opt.value)}
						title={`Font size: ${opt.label} (${Math.round(opt.value * 100)}%)`}
						className={cn(SEG_ITEM, active ? SEG_ON : SEG_OFF)}
					>
						{opt.label}
					</button>
				);
			})}
		</div>
	);
}
