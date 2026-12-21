import type * as React from "react";
import { cn } from "../../lib/utils";
import { DECISION_TONE_CLASS } from "./tone";

export type ToastTone = "neutral" | "success" | "error";

export type ToastPosition =
	| "bottom-right"
	| "bottom-center"
	| "bottom-left"
	| "top-right"
	| "top-center"
	| "top-left";

const POSITION_CLASS: Record<ToastPosition, string> = {
	"bottom-right": "fixed bottom-4 right-4 z-[700]",
	"bottom-center":
		"fixed bottom-4 left-1/2 right-auto -translate-x-1/2 z-[700]",
	"bottom-left": "fixed bottom-4 left-4 z-[700]",
	"top-right": "fixed top-4 right-4 z-[700]",
	"top-center": "fixed top-4 left-1/2 right-auto -translate-x-1/2 z-[700]",
	"top-left": "fixed top-4 left-4 z-[700]",
};

const TONE_CLASS: Record<ToastTone, string> = {
	neutral: "",
	success: DECISION_TONE_CLASS.allow,
	error: DECISION_TONE_CLASS.block,
};

export interface ToastProps extends React.HTMLAttributes<HTMLDivElement> {
	tone?: ToastTone;
	action?: React.ReactNode;
	floating?: boolean;
	position?: ToastPosition;
}

export function Toast({
	tone = "neutral",
	action,
	floating = true,
	position = "bottom-right",
	className,
	children,
	...props
}: ToastProps) {
	return (
		<div
			role={tone === "error" ? "alert" : "status"}
			data-tone={tone}
			className={cn(
				"flex max-w-[min(360px,calc(100%-32px))] items-center gap-3 p-3 text-sm",
				"rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-strong)]",
				"bg-[var(--ds-bg-surface)] text-[var(--ds-text-primary)] shadow-[var(--ds-shadow-mid)]",
				tone !== "neutral" && "border-l-4 border-l-[var(--tone)]",
				floating && POSITION_CLASS[position],
				TONE_CLASS[tone],
				className,
			)}
			{...props}
		>
			<div className="min-w-0 flex-1">{children}</div>
			{action ? <div className="shrink-0">{action}</div> : null}
		</div>
	);
}
