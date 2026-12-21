import type * as React from "react";

function RenderValue({ val }: { val: unknown }): React.ReactElement {
	if (val === null || val === undefined) {
		return (
			<span className="text-[var(--ds-text-muted)] italic font-mono text-xs">
				null
			</span>
		);
	}
	if (typeof val === "boolean") {
		return (
			<span
				className={`inline-block font-mono text-[10px] font-medium uppercase tracking-wider px-1.5 py-0.5 rounded-sm border ${
					val
						? "[--tone:var(--ds-decision-allow)] border-[var(--tone)] bg-[color-mix(in_srgb,var(--tone)_12%,var(--ds-bg-surface))] text-[var(--ds-text-primary)]"
						: "[--tone:var(--ds-decision-block)] border-[var(--tone)] bg-[color-mix(in_srgb,var(--tone)_12%,var(--ds-bg-surface))] text-[var(--ds-text-primary)]"
				}`}
			>
				{val.toString()}
			</span>
		);
	}
	if (typeof val === "number") {
		return (
			<span className="font-mono tabular-nums text-[var(--ds-text-secondary)] text-xs">
				{val}
			</span>
		);
	}
	if (typeof val === "string") {
		if (val.length === 0) {
			return (
				<span className="text-[var(--ds-text-muted)] italic text-xs font-mono">
					empty string
				</span>
			);
		}
		if (val.length > 200) {
			return (
				<pre className="text-[11px] font-mono text-[var(--color-fg-1)] whitespace-pre-wrap break-all bg-[var(--ds-bg-subtle)] rounded-[var(--ss-radius-md)] p-2 max-h-40 overflow-y-auto">
					{val}
				</pre>
			);
		}
		return (
			<span className="font-mono text-xs text-[var(--color-fg-1)] break-all">
				{val}
			</span>
		);
	}
	const json = JSON.stringify(val, null, 2);
	return (
		<pre className="text-[11px] font-mono text-[var(--color-fg-1)] whitespace-pre-wrap break-all bg-[var(--ds-bg-subtle)] rounded-[var(--ss-radius-md)] p-2 max-h-40 overflow-y-auto">
			{json}
		</pre>
	);
}

export function FieldTable({ inputJson }: { inputJson: string }) {
	let entries: Array<[string, unknown]> = [];
	try {
		const parsed = JSON.parse(inputJson) as unknown;
		if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
			entries = Object.entries(parsed as Record<string, unknown>);
		} else {
			return <RenderValue val={parsed} />;
		}
	} catch {
		return (
			<pre className="text-[11px] font-mono text-[var(--color-fg-1)] whitespace-pre-wrap break-all bg-[var(--ds-bg-subtle)] rounded-[var(--ss-radius-md)] p-2">
				{inputJson}
			</pre>
		);
	}

	if (entries.length === 0) {
		return (
			<span className="text-[var(--ds-text-muted)] text-xs italic font-mono">
				no input fields
			</span>
		);
	}

	return (
		<div className="@container rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] overflow-hidden text-xs">
			{entries.map(([key, val], i) => (
				<div
					key={key}
					className={`flex flex-col gap-0 @sm:flex-row ${
						i > 0 ? "border-t border-[var(--ds-border-subtle)]" : ""
					}`}
				>
					<div className="@sm:w-40 @sm:shrink-0 px-3 py-2 bg-[var(--ds-bg-subtle)] text-[var(--ds-text-secondary)] font-mono text-[11px] break-all @sm:border-r border-[var(--ds-border-subtle)] select-none">
						{key}
					</div>
					<div className="min-w-0 px-3 py-2 leading-relaxed @sm:flex-1">
						<RenderValue val={val} />
					</div>
				</div>
			))}
		</div>
	);
}

export function FormattedInput({ inputJson }: { inputJson: string }) {
	try {
		const parsed = JSON.parse(inputJson);
		if (!parsed || typeof parsed !== "object") {
			return (
				<span className="text-xs font-mono text-[var(--color-fg-1)]">
					{inputJson}
				</span>
			);
		}
		return (
			<div className="flex flex-col gap-0.5">
				{Object.entries(parsed as Record<string, unknown>).map(([key, val]) => (
					<div key={key} className="text-xs leading-tight">
						<span className="font-mono text-[var(--color-fg-3)]">{key}: </span>
						<span className="text-[var(--color-fg-1)] font-mono">
							{typeof val === "string" ? val : JSON.stringify(val)}
						</span>
					</div>
				))}
			</div>
		);
	} catch {
		return (
			<span className="text-xs font-mono text-[var(--color-fg-1)]">
				{inputJson}
			</span>
		);
	}
}
