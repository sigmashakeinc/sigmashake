import { cn } from "../../lib/utils";

export function countPillText(count: number): string {
	if (!Number.isFinite(count) || count < 0) return "0";
	return String(Math.floor(count));
}

export interface CountPillProps {
	count: number;
	label: string;
	className?: string;
}

export function CountPill({ count, label, className }: CountPillProps) {
	return (
		<span role="img" aria-label={label} className={cn("count-pill", className)}>
			{countPillText(count)}
		</span>
	);
}
