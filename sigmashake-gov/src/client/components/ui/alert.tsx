import type * as React from "react";
import { cn } from "../../lib/utils";
import { DECISION_TONE_CLASS } from "./tone";
import { IconButton } from "./button";

export type AlertTone = "info" | "warn" | "critical" | "success";

const TONE_CLASS: Record<AlertTone, string> = {
	info: DECISION_TONE_CLASS.force,
	warn: DECISION_TONE_CLASS.ask,
	critical: DECISION_TONE_CLASS.block,
	success: DECISION_TONE_CLASS.allow,
};

const TONE_LABEL: Record<AlertTone, string> = {
	info: "Info",
	warn: "Warning",
	critical: "Error",
	success: "Success",
};

const TONE_ICON: Record<AlertTone, React.ReactNode> = {
	info: (
		<>
			<circle cx="12" cy="12" r="9" />
			<line x1="12" y1="11" x2="12" y2="16" />
			<line x1="12" y1="8" x2="12" y2="8.01" />
		</>
	),
	warn: (
		<>
			<path d="M12 3 2.5 20h19L12 3Z" />
			<line x1="12" y1="10" x2="12" y2="14" />
			<line x1="12" y1="17" x2="12" y2="17.01" />
		</>
	),
	critical: (
		<>
			<circle cx="12" cy="12" r="9" />
			<line x1="9" y1="9" x2="15" y2="15" />
			<line x1="15" y1="9" x2="9" y2="15" />
		</>
	),
	success: (
		<>
			<circle cx="12" cy="12" r="9" />
			<path d="m8 12 3 3 5-6" />
		</>
	),
};

export interface AlertProps
	extends Omit<React.HTMLAttributes<HTMLDivElement>, "title"> {
	tone?: AlertTone;
	title?: React.ReactNode;
	onDismiss?: () => void;
	action?: React.ReactNode;
}

export function Alert({
	tone = "info",
	title,
	onDismiss,
	action,
	className,
	children,
	...props
}: AlertProps) {
	const urgent = tone === "warn" || tone === "critical";
	return (
		<div
			role={urgent ? "alert" : "status"}
			data-tone={tone}
			className={cn(
				"flex items-start gap-3 rounded-[var(--ss-radius-sm)] border border-l-4 px-4 py-3",
				"border-[var(--tone)] bg-[color-mix(in_srgb,var(--tone)_12%,var(--ds-bg-surface))]",
				"text-[var(--ds-text-primary)]",
				TONE_CLASS[tone],
				className,
			)}
			{...props}
		>
			<svg
				viewBox="0 0 24 24"
				width="18"
				height="18"
				fill="none"
				stroke="currentColor"
				strokeWidth="2"
				strokeLinecap="round"
				strokeLinejoin="round"
				aria-hidden="true"
				className="mt-0.5 shrink-0"
			>
				{TONE_ICON[tone]}
			</svg>
			<div className="min-w-0 flex-1 text-sm">
				<span className="sr-only">{TONE_LABEL[tone]}: </span>
				{title ? (
					<p className="m-0 font-semibold text-[var(--ds-text-primary)]">{title}</p>
				) : null}
				{children ? (
					<div className="text-[var(--ds-text-secondary)]">{children}</div>
				) : null}
			</div>
			{action ? <div className="shrink-0">{action}</div> : null}
			{onDismiss ? (
				<IconButton size="sm" aria-label="Dismiss" onClick={onDismiss}>
					<svg
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2"
						strokeLinecap="round"
						aria-hidden="true"
					>
						<line x1="6" y1="6" x2="18" y2="18" />
						<line x1="18" y1="6" x2="6" y2="18" />
					</svg>
				</IconButton>
			) : null}
		</div>
	);
}
