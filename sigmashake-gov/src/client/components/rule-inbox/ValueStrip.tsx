import { useEffect, useRef } from "react";
import { useSseEvents } from "../../hooks/useSseEvents";
import { Button } from "../ui/button";
import { countPillText } from "../ui/count-pill";
import { type InboxValue, VALUE_EVENT } from "./auto-client";
import { after } from "../../lib/timers";

export const NO_DATA = "no data";
export const VALUE_ERROR_TEXT = "Could not load the counts.";
export const VALUE_DEBOUNCE_MS = 1000;

export interface ValueStripProps {
	value: InboxValue | null;
	onRefresh?(): void;
	debounceMs?: number;
	failed?: boolean;
	onRetry?(): void;
}

interface Cell {
	key: string;
	label: string;
	count: number | null;
}

interface CellSpec {
	key: string;
	label: string;
	pick(value: InboxValue): number | null | undefined;
}

const CELL_SPECS: readonly CellSpec[] = [
	{ key: "h24-blocked", label: "Blocked in the last 24 hours", pick: (v) => v.h24.blocked },
	{ key: "h24-asked", label: "Asked in the last 24 hours", pick: (v) => v.h24.asked },
	{ key: "d7-blocked", label: "Blocked in the last 7 days", pick: (v) => v.d7.blocked },
	{ key: "d7-asked", label: "Asked in the last 7 days", pick: (v) => v.d7.asked },
	{ key: "auto-installed-7d", label: "Installed automatically in the last 7 days", pick: (v) => v.autoInstalled7d },
	{ key: "awaiting-review", label: "Awaiting review", pick: (v) => v.awaitingReview },
];

export function valueCells(value: InboxValue | null): Cell[] {
	return CELL_SPECS.map((spec) => ({
		key: spec.key,
		label: spec.label,
		count: value ? (spec.pick(value) ?? null) : null,
	}));
}

function numberText(count: number | null): string {
	return count === null ? NO_DATA : countPillText(count);
}

export function ValueStrip({ value, onRefresh, debounceMs = VALUE_DEBOUNCE_MS, failed = false, onRetry }: ValueStripProps) {
	const tick = useSseEvents([VALUE_EVENT])[VALUE_EVENT] ?? 0;
	const seen = useRef(tick);
	const refreshRef = useRef(onRefresh);
	refreshRef.current = onRefresh;
	const timer = useRef<(() => void) | null>(null);
	useEffect(() => {
		if (tick === seen.current) return;
		seen.current = tick;
		if (timer.current !== null) return;
		timer.current = after(debounceMs, () => {
			timer.current = null;
			refreshRef.current?.();
		});
	}, [tick, debounceMs]);
	useEffect(
		() => () => {
			if (timer.current !== null) timer.current();
			timer.current = null;
		},
		[],
	);

	return (
		<section aria-label="Rule inbox values" className="flex flex-col gap-2 rounded-[var(--ss-radius-xl)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)] p-3">
			<dl className="m-0 grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-6">
				{valueCells(value).map((cell) => (
					<div key={cell.key} data-metric={cell.key} className="flex min-w-0 flex-col gap-1 p-2">
						<dt className="m-0 break-words text-sm text-[var(--ds-text-secondary)]">{cell.label}</dt>
						<dd data-value={cell.key} className="m-0 text-lg font-medium text-[var(--ds-text-primary)]">
							{numberText(cell.count)}
						</dd>
					</div>
				))}
			</dl>
			{failed && (
				<p data-value-error className="m-0 flex flex-wrap items-center gap-2 text-sm text-[var(--ds-text-secondary)]">
					{VALUE_ERROR_TEXT}
					<Button type="button" variant="outline" size="sm" onClick={onRetry}>
						Retry
					</Button>
				</p>
			)}
		</section>
	);
}
