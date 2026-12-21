import type * as React from "react";
import { cn } from "../../lib/utils";
import type { CdpProfile } from "../FlameChart";
import { Card, CardContent, CardHeader } from "./card";
import { Eyebrow } from "./section-header";
import { Sparkline } from "./sparkline";
import {
	type MetricTone,
	TONE_COLOR,
	TONE_FILL_CLASS,
	TONE_TEXT_CLASS,
} from "./tone";

const PROFILER_LEGEND = [
	{
		label: "User code",
		fill: "color-mix(in srgb, var(--ds-decision-ask) 35%, var(--ds-bg-subtle))",
	},
	{
		label: "Runtime (bun:/node:)",
		fill: "color-mix(in srgb, var(--ds-decision-force) 35%, var(--ds-bg-subtle))",
	},
	{
		label: "Native/other",
		fill: "color-mix(in srgb, var(--ds-text-muted) 35%, var(--ds-bg-subtle))",
	},
	{
		label: "GC/idle",
		fill: "color-mix(in srgb, var(--ds-decision-block) 35%, var(--ds-bg-subtle))",
	},
] as const;

export type { MetricTone };

interface MetricValueBlockProps {
	label: React.ReactNode;
	value: React.ReactNode;
	sub?: React.ReactNode | undefined;
	tone?: MetricTone | undefined;
	align?: "left" | "center" | undefined;
	labelPlacement?: "above" | "below" | undefined;
	labelClassName?: string | undefined;
	valueClassName?: string | undefined;
	subClassName?: string | undefined;
	trend?: number[] | undefined;
	trendColor?: string | undefined;
}

function MetricLabel({
	label,
	labelPlacement,
	labelClassName,
}: {
	label: React.ReactNode;
	labelPlacement: "above" | "below";
	labelClassName: string | undefined;
}) {
	if (labelPlacement === "above") {
		return (
			<Eyebrow as="div" className={cn("mb-1.5", labelClassName)}>
				{label}
			</Eyebrow>
		);
	}
	return (
		<div
			className={cn(
				"mt-1 text-[11px] text-[var(--ds-text-secondary)]",
				labelClassName,
			)}
		>
			{label}
		</div>
	);
}

function MetricValue({
	value,
	align,
	tone,
	valueClassName,
}: {
	value: React.ReactNode;
	align: "left" | "center";
	tone: MetricTone;
	valueClassName: string | undefined;
}) {
	return (
		<div
			className={cn(
				"font-mono font-medium tabular-nums",
				align === "center" && "text-center",
				TONE_TEXT_CLASS[tone],
				valueClassName,
			)}
		>
			{value}
		</div>
	);
}

function MetricSub({
	align,
	subClassName,
	children,
}: {
	align: "left" | "center";
	subClassName: string | undefined;
	children: React.ReactNode;
}) {
	return (
		<div
			className={cn(
				"mt-1 text-[10px] font-mono text-[var(--ds-text-secondary)]",
				align === "center" && "text-center",
				subClassName,
			)}
		>
			{children}
		</div>
	);
}

function MetricValueBlock({
	label,
	value,
	sub,
	tone = "neutral",
	align = "left",
	labelPlacement = "above",
	labelClassName,
	valueClassName,
	subClassName,
	trend,
	trendColor,
}: MetricValueBlockProps) {
	const labelNode = (
		<MetricLabel
			label={label}
			labelPlacement={labelPlacement}
			labelClassName={labelClassName}
		/>
	);

	const valueNode = (
		<MetricValue
			value={value}
			align={align}
			tone={tone}
			valueClassName={valueClassName}
		/>
	);

	const showTrend = trend && trend.length > 1;
	const trendStroke = trendColor ?? TONE_COLOR[tone];

	return (
		<>
			{labelPlacement === "above" && labelNode}
			{showTrend ? (
				<div className="flex items-center justify-between gap-2">
					{valueNode}
					<Sparkline data={trend} width={48} height={18} color={trendStroke} />
				</div>
			) : (
				valueNode
			)}
			{labelPlacement === "below" && labelNode}
			{sub && (
				<MetricSub align={align} subClassName={subClassName}>
					{sub}
				</MetricSub>
			)}
		</>
	);
}

export function MetricCard({
	className,
	contentClassName,
	label,
	value,
	sub,
	tone,
	align,
	labelPlacement,
	labelClassName,
	valueClassName,
	subClassName,
	trend,
	trendColor,
	...rest
}: MetricValueBlockProps & {
	className?: string;
	contentClassName?: string;
} & Omit<React.HTMLAttributes<HTMLDivElement>, keyof MetricValueBlockProps>) {
	return (
		<Card className={className} {...rest}>
			<CardContent
				className={cn(
					"py-3",
					align === "center" && "text-center",
					contentClassName,
				)}
			>
				<MetricValueBlock
					label={label}
					value={value}
					sub={sub}
					tone={tone}
					align={align}
					labelPlacement={labelPlacement}
					labelClassName={labelClassName}
					valueClassName={valueClassName}
					subClassName={subClassName}
					trend={trend}
					trendColor={trendColor}
				/>
			</CardContent>
		</Card>
	);
}

export function MetricPanel({
	className,
	...props
}: MetricValueBlockProps & {
	className?: string;
}) {
	return (
		<div
			className={cn(
				"rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)] p-3",
				props.align === "center" && "text-center",
				className,
			)}
		>
			<MetricValueBlock {...props} />
		</div>
	);
}

export function ProgressBar({
	pct,
	tone = "green",
	markerPct,
	className,
	barClassName,
	markerTitle,
}: {
	pct: number;
	tone?: MetricTone;
	markerPct?: number;
	className?: string;
	barClassName?: string;
	markerTitle?: string;
}) {
	const safePct = Math.max(0, Math.min(100, pct));
	const safeMarkerPct =
		markerPct === undefined ? null : Math.max(0, Math.min(100, markerPct));

	return (
		<div
			role="progressbar"
			aria-valuemin={0}
			aria-valuemax={100}
			aria-valuenow={Math.round(safePct)}
			className={cn(
				"relative w-full overflow-hidden rounded-full border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)]",
				className,
			)}
		>
			<div
				className={cn(
					"h-full rounded-full transition-[width] duration-[var(--ds-duration-base)] ease-[var(--ds-ease-standard)] motion-reduce:transition-none",
					TONE_FILL_CLASS[tone],
					barClassName,
				)}
				style={{ width: `${safePct}%` }}
			/>
			{safeMarkerPct !== null && (
				<div
					className="absolute top-0 h-full w-0.5 bg-[var(--ds-text-primary)]"
					style={{ left: `${safeMarkerPct}%` }}
					title={markerTitle}
				/>
			)}
		</div>
	);
}

export function MetricTrendCard({
	label,
	value,
	tone = "neutral",
	breached = false,
	breachLabel = "limit exceeded",
	trendData,
	trendColor,
	threshold,
	maxValue,
	footer,
	className,
	valueClassName,
}: {
	label: string;
	value: React.ReactNode;
	tone?: MetricTone;
	breached?: boolean;
	breachLabel?: string;
	trendData?: number[];
	trendColor?: string;
	threshold?: number;
	maxValue?: number;
	footer?: React.ReactNode;
	className?: string;
	valueClassName?: string;
}) {
	return (
		<Card className={className}>
			<CardHeader className="py-2">
				<Eyebrow as="span">{label}</Eyebrow>
				{breached && (
					<span className="text-[10px] font-mono font-bold uppercase tracking-wider text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2">
						{breachLabel}
					</span>
				)}
			</CardHeader>
			<CardContent>
				<div className="flex items-center justify-between gap-3">
					<div
						className={cn(
							"text-2xl font-mono font-medium tabular-nums",
							TONE_TEXT_CLASS[tone],
							valueClassName,
						)}
					>
						{value}
					</div>
					{(trendData?.length ?? 0) > 1 && trendColor && (
						<Sparkline
							data={trendData ?? []}
							width={80}
							height={28}
							color={trendColor}
							threshold={threshold}
							maxValue={maxValue}
						/>
					)}
				</div>
				{footer}
			</CardContent>
		</Card>
	);
}

export function ProfilerSummary({
	profile,
	children,
}: {
	profile: CdpProfile;
	children?: React.ReactNode;
}) {
	return (
		<div className="space-y-2">
			<div className="flex items-center gap-4 text-[11px] font-mono text-[var(--ds-text-secondary)]">
				<span>
					nodes:{" "}
					<span className="text-[var(--ds-text-primary)]">
						{profile.nodes.length}
					</span>
				</span>
				<span>
					duration:{" "}
					<span className="text-[var(--ds-text-primary)]">
						{((profile.endTime - profile.startTime) / 1000).toFixed(0)}ms
					</span>
				</span>
				<span>
					samples:{" "}
					<span className="text-[var(--ds-text-primary)]">
						{profile.samples?.length ?? 0}
					</span>
				</span>
			</div>
			<div className="flex gap-3 text-[10px] font-mono text-[var(--ds-text-secondary)]">
				{PROFILER_LEGEND.map((item) => (
					<span key={item.label} className="flex items-center">
						<span
							className="mr-1 inline-block h-2.5 w-2.5 rounded-[1px]"
							style={{ background: item.fill }}
						/>
						{item.label}
					</span>
				))}
			</div>
			{children}
		</div>
	);
}

export function InspectorMemoryGrid({
	memory,
	formatValue,
}: {
	memory: {
		rss: number;
		heapTotal: number;
		heapUsed: number;
		external: number;
	};
	formatValue: (value: number) => string;
}) {
	return (
		<div className="grid grid-cols-4 gap-3">
			{[
				{ label: "RSS", value: formatValue(memory.rss) },
				{ label: "Heap Total", value: formatValue(memory.heapTotal) },
				{ label: "Heap Used", value: formatValue(memory.heapUsed) },
				{ label: "External", value: formatValue(memory.external) },
			].map((item) => (
				<MetricPanel
					key={item.label}
					align="center"
					label={item.label}
					value={item.value}
					valueClassName="text-lg font-medium text-[var(--ds-text-primary)]"
				/>
			))}
		</div>
	);
}
