import { useEffect, useMemo, useState } from "react";
import {
	AVERTED_HARM_CATEGORY_META,
	type AvertedHarmCategory,
	AVERTED_HARM_BY_RULE,
} from "../../data/avertedHarm";
import { CountUp, ElectricBorder, SpotlightCard } from "../bits";
import { DECISION_COLOR, toneTextStyle } from "../ui/tone";
import { Eyebrow } from "../ui/section-header";

interface AuditRow {
	tool: string;
	decision: string;
	rule_id: string | null;
	timestamp: number;
}

interface AuditEnvelope {
	rows: AuditRow[];
	total: number;
}

interface Bucket {
	category: AvertedHarmCategory | "other";
	label: string;
	count: number;
	color: string;
}

const REFRESH_MS = 20_000;
const FETCH_LIMIT = 500;

function categoryForRow(row: AuditRow): AvertedHarmCategory | "other" {
	const hit = row.rule_id ? AVERTED_HARM_BY_RULE[row.rule_id] : undefined;
	return hit ? hit.category : "other";
}

function bucketLabel(cat: AvertedHarmCategory | "other"): string {
	if (cat === "other") return "Other blocks";
	return AVERTED_HARM_CATEGORY_META[cat]?.label ?? cat;
}

function loadActivity(
	endpoint: string,
	isCancelled: () => boolean,
	setRows: (rows: AuditRow[]) => void,
	setError: (message: string | null) => void,
): void {
	const params = new URLSearchParams();
	params.set("limit", String(FETCH_LIMIT));
	params.set("offset", "0");
	params.set("envelope", "1");
	fetch(`${endpoint}?${params.toString()}`)
		.then((r) => {
			if (!r.ok) throw new Error(`HTTP ${r.status}`);
			return r.json() as Promise<AuditEnvelope>;
		})
		.then((j) => {
			if (isCancelled()) return;
			setRows(Array.isArray(j.rows) ? j.rows : []);
			setError(null);
		})
		.catch((e) => {
			if (isCancelled()) return;
			setError(e instanceof Error ? e.message : String(e));
		});
}

function tallyBuckets(rows: readonly AuditRow[] | null): {
	buckets: Bucket[];
	total: number;
} {
	const counts = new Map<AvertedHarmCategory | "other", number>();
	let stopped = 0;
	for (const r of rows ?? []) {
		if (r.decision !== "block" && r.decision !== "ask") continue;
		stopped += 1;
		const cat = categoryForRow(r);
		counts.set(cat, (counts.get(cat) ?? 0) + 1);
	}
	const list: Bucket[] = Array.from(counts.entries())
		.map(([category, count]) => ({
			category,
			count,
			label: bucketLabel(category),
			color: category === "other" ? "var(--ds-decision-shadow)" : DECISION_COLOR.block,
		}))
		.sort((a, b) => b.count - a.count);
	return { buckets: list, total: stopped };
}

export function AvertedHarmTally(props: {
	endpoint?: string;
	once?: boolean;
}): React.ReactElement {
	const endpoint = props.endpoint ?? "/api/state/activity";
	const [rows, setRows] = useState<AuditRow[] | null>(null);
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		let cancelled = false;
		let timer: ReturnType<typeof setInterval> | null = null;

		const load = (): void =>
			loadActivity(endpoint, () => cancelled, setRows, setError);

		load();
		if (!props.once) {
			timer = setInterval(load, REFRESH_MS);
		}
		return (): void => {
			cancelled = true;
			if (timer) clearInterval(timer);
		};
	}, [endpoint, props.once]);

	const { buckets, total } = useMemo(() => tallyBuckets(rows), [rows]);

	const maxCount = buckets.reduce((m, b) => Math.max(m, b.count), 0) || 1;

	return (
		<SpotlightCard
			bare
			className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-4 space-y-3"
		>
			<div className="flex items-baseline justify-between gap-3">
				<Eyebrow>
					Harm averted
				</Eyebrow>
				<p className="text-[10.5px] text-[var(--color-fg-4)]">
					blocked &amp; held actions, recent window
				</p>
			</div>

			<ElectricBorderWhenAverted active={total > 0}>
				<div className="flex items-end gap-2">
					<span
						className="text-[34px] font-bold leading-none tracking-tight tabular-nums"
						style={toneTextStyle(DECISION_COLOR.block)}
					>
						<CountUp to={total} duration={0.8} />
					</span>
					<span className="text-[12.5px] text-[var(--color-fg-3)] pb-1">
						{total === 1 ? "action stopped" : "actions stopped"}
					</span>
				</div>
			</ElectricBorderWhenAverted>

			{error && rows === null && (
				<p className="text-[11px] text-[var(--color-fg-4)] italic">
					Activity feed unavailable.
				</p>
			)}

			{rows !== null && total === 0 && (
				<p className="text-[11.5px] text-[var(--color-fg-3)] leading-relaxed">
					Nothing to avert yet — no action has hit a block or a confirmation in
					this window. As your AI works, anything SSG stops shows up here.
				</p>
			)}

			{buckets.length > 0 && (
				<div className="space-y-1.5 pt-1">
					{buckets.map((b) => (
						<div key={b.category} className="space-y-0.5">
							<div className="flex items-baseline justify-between gap-2 text-[11px]">
								<span className="text-[var(--color-fg-2)] truncate">
									{b.label}
								</span>
								<span className="font-mono text-[var(--color-fg-3)] shrink-0">
									{b.count}
								</span>
							</div>
							<div className="h-1.5 rounded-full bg-[var(--color-surface-0)] overflow-hidden">
								<div
									className="h-full rounded-full transition-[width] duration-500"
									style={{
										width: `${Math.max(6, (b.count / maxCount) * 100)}%`,
										background: b.color,
										opacity: b.category === "other" ? 0.6 : 0.85,
									}}
									aria-hidden
								/>
							</div>
						</div>
					))}
				</div>
			)}

			<p className="text-[10px] text-[var(--color-fg-4)] pt-1 border-t border-[var(--color-line-0)]/60">
				Counts real decisions from your Activity log — no synthetic numbers.
			</p>
		</SpotlightCard>
	);
}

function ElectricBorderWhenAverted({
	active,
	children,
}: {
	active: boolean;
	children: React.ReactNode;
}): React.ReactElement {
	if (!active) return <>{children}</>;
	return (
		<ElectricBorder color={DECISION_COLOR.block} borderRadius={8}>
			{children}
		</ElectricBorder>
	);
}
