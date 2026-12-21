import type * as React from "react";
import { cn } from "../../lib/utils";
import { Badge } from "./badge";
import { Card, CardContent, CardHeader } from "./card";
import { Eyebrow } from "./section-header";
import { DECISION_TEXT_CLASS } from "./tone";

type HealthStatus = "ok" | "warn" | "error" | "unknown";

const STATUS_VARIANT: Record<HealthStatus, "green" | "amber" | "red" | "gray"> =
	{
		ok: "green",
		warn: "amber",
		error: "red",
		unknown: "gray",
	};

const STATUS_LABEL: Record<HealthStatus, string> = {
	ok: "OK",
	warn: "Warn",
	error: "Error",
	unknown: "Idle",
};

interface HealthPanelProps {
	title: string;
	status?: HealthStatus;
	statusLabel?: string;
	className?: string;
	children: React.ReactNode;
}

export function HealthPanel({
	title,
	status = "unknown",
	statusLabel,
	className,
	children,
}: HealthPanelProps) {
	return (
		<Card className={cn("flex flex-col", className)}>
			<CardHeader>
				<Eyebrow as="span">{title}</Eyebrow>
				<Badge variant={STATUS_VARIANT[status]}>
					{statusLabel ?? STATUS_LABEL[status]}
				</Badge>
			</CardHeader>
			<CardContent className="flex flex-col gap-2 text-[12px]">
				{children}
			</CardContent>
		</Card>
	);
}

export function HealthRow({
	label,
	value,
	mono = false,
	tone,
}: {
	label: string;
	value: React.ReactNode;
	mono?: boolean;
	tone?: "neutral" | "good" | "warn" | "bad";
}) {
	const toneClass =
		tone === "good"
			? DECISION_TEXT_CLASS.allow
			: tone === "warn"
				? DECISION_TEXT_CLASS.ask
				: tone === "bad"
					? DECISION_TEXT_CLASS.block
					: "text-[var(--ds-text-primary)]";
	return (
		<div className="flex items-baseline justify-between gap-3 border-b border-[var(--ds-border-subtle)] last:border-b-0 py-1">
			<span className="text-[var(--ds-text-secondary)] uppercase tracking-wider text-[10px] font-mono">
				{label}
			</span>
			<span
				className={cn(
					mono ? "font-mono" : "font-sans",
					"tabular-nums text-right truncate",
					toneClass,
				)}
			>
				{value}
			</span>
		</div>
	);
}
