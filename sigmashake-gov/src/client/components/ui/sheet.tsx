import { useEffect, useRef } from "react";
import { cn } from "../../lib/utils";
import { IconButton } from "./button";

interface SheetProps {
	open: boolean;
	onClose: () => void;
	title?: string;
	subtitle?: string;
	children: React.ReactNode;
	footer?: React.ReactNode;
	size?: "sm" | "md" | "lg";
}

const SIZE_CLASS = {
	sm: "max-w-[420px]",
	md: "max-w-[560px]",
	lg: "max-w-[720px]",
} as const;

function getFocusable(container: HTMLElement): HTMLElement[] {
	return Array.from(
		container.querySelectorAll<HTMLElement>(
			'a[href],button:not([disabled]),input:not([disabled]),' +
				"textarea:not([disabled]),select:not([disabled])," +
				'[tabindex]:not([tabindex="-1"])',
		),
	);
}

function trapTab(e: KeyboardEvent, el: HTMLElement): void {
	const focusable = getFocusable(el);
	if (focusable.length === 0) {
		e.preventDefault();
		return;
	}
	const first = focusable[0]!;
	const last = focusable[focusable.length - 1]!;
	const active = document.activeElement;
	const edge = e.shiftKey ? first : last;
	if (active !== edge && active !== el) return;
	e.preventDefault();
	(e.shiftKey ? last : first).focus();
}

function useSheetModal(
	open: boolean,
	sheetRef: React.RefObject<HTMLDivElement | null>,
	onCloseRef: React.MutableRefObject<() => void>,
) {
	const lastFocusRef = useRef<HTMLElement | null>(null);

	useEffect(() => {
		if (!open) return;
		lastFocusRef.current = document.activeElement as HTMLElement | null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";

		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") {
				e.preventDefault();
				onCloseRef.current();
				return;
			}
			const el = sheetRef.current;
			if (e.key === "Tab" && el) trapTab(e, el);
		};
		document.addEventListener("keydown", onKey);

		sheetRef.current?.focus();

		return () => {
			document.removeEventListener("keydown", onKey);
			document.body.style.overflow = prevOverflow;
			lastFocusRef.current?.focus?.();
		};
		// biome-ignore lint/correctness/useExhaustiveDependencies: onClose accessed via ref to avoid focus-stealing re-runs
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [open]);
}

export function Sheet({
	open,
	onClose,
	title,
	subtitle,
	children,
	footer,
	size = "md",
}: SheetProps) {
	const sheetRef = useRef<HTMLDivElement | null>(null);
	const onCloseRef = useRef(onClose);
	onCloseRef.current = onClose;

	useSheetModal(open, sheetRef, onCloseRef);

	if (!open) return null;

	return (
		<div
			className="fixed inset-0 z-[400] flex items-end justify-center bg-[var(--ss-bg-backdrop)] animate-[ss-sheet-backdrop-in_var(--ds-duration-base)_var(--ds-ease-out)_both] motion-reduce:animate-none min-[760px]:items-center"
			onClick={(e) => {
				if (e.target === e.currentTarget) onClose();
			}}
			role="presentation"
		>
			<div
				ref={sheetRef}
				className={cn(
					"relative flex w-full flex-col outline-none",
					"max-h-[min(82vh,740px)] bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)]",
					"border border-b-0 border-[var(--ds-border-strong)] rounded-t-[var(--ss-radius-md)]",
					"shadow-[var(--ds-shadow-high)] animate-[ss-sheet-up_var(--ds-duration-slow)_var(--ds-ease-out)_both] motion-reduce:animate-none",
					"min-[760px]:mx-6 min-[760px]:border-b min-[760px]:rounded-[var(--ss-radius-md)]",
					SIZE_CLASS[size],
				)}
				role="dialog"
				aria-modal="true"
				aria-label={title ?? "Detail"}
				tabIndex={-1}
			>
				<button
					className="absolute left-1/2 top-2 h-1 w-9 -translate-x-1/2 cursor-pointer rounded-full border-0 bg-[var(--ds-border-strong)] p-0 opacity-60 hover:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)] min-[760px]:hidden"
					onClick={onClose}
					aria-label="Close"
					title="Close"
					type="button"
				/>
				<div className="flex items-start justify-between gap-3 border-b border-[var(--ds-border-subtle)] px-4 pb-3 pt-5">
					<div className="min-w-0 flex-1">
						{title && (
							<h2 className="m-0 text-lg font-semibold leading-tight text-[var(--ds-text-primary)]">
								{title}
							</h2>
						)}
						{subtitle && (
							<p className="m-0 mt-1 text-sm text-[var(--ds-text-secondary)]">
								{subtitle}
							</p>
						)}
					</div>
					<IconButton
						size="sm"
						variant="secondary"
						onClick={onClose}
						aria-label="Close"
						title="Close"
					>
						<svg
							viewBox="0 0 24 24"
							width="14"
							height="14"
							fill="none"
							stroke="currentColor"
							strokeWidth="2"
							strokeLinecap="round"
							strokeLinejoin="round"
							aria-hidden="true"
						>
							<line x1="6" y1="6" x2="18" y2="18" />
							<line x1="18" y1="6" x2="6" y2="18" />
						</svg>
					</IconButton>
				</div>
				<div className="min-h-0 flex-1 overflow-y-auto px-4 pb-1 pt-4">
					{children}
				</div>
				{footer && (
					<div className="flex flex-col gap-2 border-t border-[var(--ds-border-subtle)] px-4 pb-4 pt-3 min-[520px]:flex-row min-[520px]:justify-end">
						{footer}
					</div>
				)}
			</div>
		</div>
	);
}
