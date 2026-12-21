import { useEffect, useId, useRef, useState } from "react";
import { Button } from "../../ui/button";
import { ListRowButton } from "../../ui/card";
import {
	CHART_META,
	CHART_TYPES,
	type ChartType,
} from "./chart-types";

export interface ChartTypeMenuProps {
	value: ChartType;
	onChange(next: ChartType): void;
	large?: boolean;
	prefix?: string;
	className?: string;
}

function useMenuDismiss(
	open: boolean,
	rootRef: React.RefObject<HTMLDivElement | null>,
	setOpen: (next: boolean) => void,
): void {
	useEffect(() => {
		if (!open) return undefined;
		const onDown = (e: MouseEvent): void => {
			if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
		};
		const onKey = (e: KeyboardEvent): void => {
			if (e.key === "Escape") setOpen(false);
		};
		document.addEventListener("mousedown", onDown);
		document.addEventListener("keydown", onKey);
		return () => {
			document.removeEventListener("mousedown", onDown);
			document.removeEventListener("keydown", onKey);
		};
	}, [open, rootRef, setOpen]);
}

function ChartTypeOption({
	type,
	active,
	onPick,
}: {
	type: ChartType;
	active: boolean;
	onPick(t: ChartType): void;
}): React.ReactElement {
	const m = CHART_META[type];
	return (
		<ListRowButton
			variant="bare"
			selected={active}
			role="menuitemradio"
			aria-checked={active}
			onClick={() => onPick(type)}
			title={`Switch to ${m.label} chart — ${m.hint}`}
			className={`items-start rounded-none ${active ? "text-[var(--ds-text-primary)]" : "text-[var(--ds-text-secondary)]"}`}
		>
			<span aria-hidden="true" className="mt-0.5 shrink-0 text-sm">
				{m.glyph}
			</span>
			<span className="min-w-0">
				<span className="block font-mono text-[12px]">
					{m.label}
					{active && (
						<span className="ml-1 text-[var(--ds-text-primary)]" aria-hidden="true">
							●
						</span>
					)}
				</span>
				<span className="block text-[10px] leading-tight text-[var(--color-fg-4)]">
					{m.hint}
				</span>
			</span>
		</ListRowButton>
	);
}

export function ChartTypeMenu({
	value,
	onChange,
	large = false,
	prefix,
	className,
}: ChartTypeMenuProps): React.ReactElement {
	const [open, setOpen] = useState(false);
	const rootRef = useRef<HTMLDivElement>(null);
	const menuId = useId();
	const meta = CHART_META[value];

	useMenuDismiss(open, rootRef, setOpen);

	const pick = (t: ChartType): void => {
		onChange(t);
		setOpen(false);
	};

	return (
		<div ref={rootRef} className={`relative ${className ?? ""}`}>
				<Button
					type="button"
					variant="outline"
					size="sm"
					aria-haspopup="menu"
					aria-label={`Chart type: ${meta.label}`}
					aria-expanded={open}
					aria-controls={open ? menuId : undefined}
					onClick={() => setOpen((o) => !o)}
					title={`Chart type — ${meta.label}: ${meta.hint}`}
					className={`gap-1 min-w-8 font-mono uppercase tracking-wider ${large ? "text-[11px]" : "text-[10px]"}`}
				>
				{prefix && (
					<span className="text-[var(--color-fg-4)]">{prefix}</span>
				)}
				<span aria-hidden="true">{meta.glyph}</span>
				<span>{meta.short}</span>
				<span aria-hidden="true" className="text-[var(--color-fg-4)]">
					▾
				</span>
			</Button>
			{open && (
				<div
					id={menuId}
					role="menu"
					className="absolute right-0 z-50 mt-1 w-60 overflow-hidden rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] shadow-[var(--ds-shadow-mid)]"
				>
					{CHART_TYPES.map((t) => (
						<ChartTypeOption
							key={t}
							type={t}
							active={t === value}
							onPick={pick}
						/>
					))}
				</div>
			)}
		</div>
	);
}
