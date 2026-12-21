import { useMemo, useState } from "react";
import { type CoverageReport, getCategoryMeta } from "../core/categories";
import {
	type RecommendationResult,
	type RulePack,
	recommendRulePacks,
} from "../core/rule-recommendations";
import { ClickSpark, CountUp } from "./bits";
import { useFetch } from "../hooks/useFetch";
import { csrfHeaders } from "../lib/csrf";
import { roleLimit, useCan } from "../lib/whoami";
import { Alert } from "./ui/alert";
import { Button } from "./ui/button";
import { Card, CardContent } from "./ui/card";

interface InstalledResponse {
	installed?: string[];
}

const KIND_BADGE: Record<RulePack["kind"], { label: string; cls: string }> = {
	block: {
		label: "blocks",
		cls: "text-[var(--ds-text-primary)] border-[var(--ds-decision-block)] bg-[color-mix(in_srgb,var(--ds-decision-block)_8%,transparent)]",
	},
	ask: {
		label: "asks first",
		cls: "text-[var(--ds-decision-ask)] border-[color-mix(in_srgb,var(--ds-decision-ask)_30%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-ask)_8%,transparent)]",
	},
	lockdown: {
		label: "lockdown",
		cls: "text-[var(--ds-decision-log)] border-[color-mix(in_srgb,var(--ds-decision-log)_30%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-log)_8%,transparent)]",
	},
};

async function installPack(id: string): Promise<boolean> {
	try {
		const res = await fetch("/api/hub/install", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				...csrfHeaders(),
			},
			body: JSON.stringify({ id }),
		});
		const ct = res.headers.get("Content-Type") ?? "";
		if (ct.includes("application/json")) {
			try {
				const data = (await res.json()) as { ok?: boolean };
				return !!data.ok;
			} catch {
			}
		}
		return res.ok;
	} catch {
		return false;
	}
}

function CategoryChip({
	category,
	onPick,
}: {
	category: string;
	onPick?: ((id: string) => void) | undefined;
}) {
	const m = getCategoryMeta(category);
	const inner = (
		<>
			<span aria-hidden>{m.icon}</span>
			<span>{m.title}</span>
		</>
	);
	const cls =
		"text-[9px] font-mono uppercase tracking-wider px-1 py-px rounded-sm border border-[var(--ds-border-subtle)] text-[var(--ds-text-secondary)] inline-flex items-center gap-0.5 shrink-0";
	if (!onPick) {
		return <span className={cls}>{inner}</span>;
	}
	return (
		<button
			type="button"
			onClick={() => onPick(category)}
			title={`Filter the rules below to ${m.title} — ${m.description}`}
			className={`${cls} cursor-pointer hover:border-[var(--ds-border-strong)]`}
		>
			{inner}
		</button>
	);
}

function PackRow({
	pack,
	busy,
	onInstall,
	onPickCategory,
}: {
	pack: RulePack;
	busy: boolean;
	onInstall: (id: string) => void;
	onPickCategory?: ((id: string) => void) | undefined;
}) {
	const badge = KIND_BADGE[pack.kind];
	return (
		<div className="flex items-start gap-3 py-2 border-t border-[var(--ds-line-faint)] first:border-t-0">
			<span aria-hidden className="text-base leading-5 shrink-0 mt-0.5">
				{pack.emoji}
			</span>
			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 flex-wrap">
					<span className="text-[12px] text-[var(--ds-text-primary)] font-medium">
						{pack.title}
					</span>
					<span
						className={`text-[9px] font-mono uppercase tracking-wider px-1 py-px rounded-sm border ${badge.cls}`}
					>
						{badge.label}
					</span>
				</div>
				<p className="text-[11px] text-[var(--ds-text-muted)] mt-0.5 leading-snug">
					{pack.blurb}
				</p>
				<div className="flex items-center gap-1 flex-wrap mt-1">
					<span className="text-[9px] font-mono uppercase tracking-wider text-[var(--ds-text-muted)]">
						fills
					</span>
					{pack.fillsCategories.map((c) => (
						<CategoryChip key={c} category={c} onPick={onPickCategory} />
					))}
				</div>
			</div>
			<span className="inline-block shrink-0 mt-0.5">
				<ClickSpark sparkColor="var(--ss-brand)">
					<Button
						type="button"
						variant="secondary"
						size="sm"
						onClick={() => onInstall(pack.id)}
						disabled={busy}
						title={roleLimit("config_admin", `Install "${pack.title}" — writes an enforced .rules pack and starts governing immediately`)}
						className="font-mono uppercase tracking-wider"
					>
						{busy ? "installing…" : "install"}
					</Button>
				</ClickSpark>
			</span>
		</div>
	);
}

type ViewVariant = "panel" | "empty";

function FullyCoveredCard({
	coveredCount,
	totalSecurityCount,
}: {
	coveredCount: number;
	totalSecurityCount: number;
}) {
	return (
		<Card className="border-[color-mix(in_srgb,var(--ds-decision-allow)_30%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-allow)_6%,transparent)]">
			<CardContent className="px-3 py-2.5">
				<div className="flex items-center gap-2 flex-wrap">
					<span className="text-[12px] text-[var(--ds-decision-allow)] font-medium">
						✓ Every security category is governed
					</span>
					<span className="text-[11px] font-mono text-[var(--ds-text-muted)]">
						{coveredCount}/{totalSecurityCount} covered — you're well
						protected.
					</span>
					<a
						href="/checklist"
						className="ml-auto text-[11px] font-mono uppercase tracking-wider text-[var(--color-brand-text)] hover:underline"
					>
						review guardrails →
					</a>
				</div>
			</CardContent>
		</Card>
	);
}

function coverageColor(pct: number): string {
	if (pct >= 80) return "var(--ds-decision-allow)";
	if (pct >= 50) return "var(--ds-decision-ask)";
	return "var(--ds-decision-block)";
}

function CoverageBar({ pct }: { pct: number }) {
	return (
		<div className="h-1.5 rounded-full bg-[var(--ds-bg-subtle)] overflow-hidden">
			<div
				className="h-full rounded-full transition-all"
				style={{ width: `${pct}%`, background: coverageColor(pct) }}
			/>
		</div>
	);
}

function QuickStartBanner({
	count,
	anyBusy,
	onInstall,
}: {
	count: number;
	anyBusy: boolean;
	onInstall: () => void;
}) {
	return (
		<div className="flex items-center gap-3 flex-wrap rounded-sm border border-[var(--ss-brand)]/30 bg-[var(--ss-brand)]/8 px-3 py-2">
			<span className="text-base" aria-hidden>
				✨
			</span>
			<div className="flex-1 min-w-0">
				<div className="text-[12px] text-[var(--ds-text-primary)] font-medium">
					Install the recommended starter set
				</div>
				<div className="text-[11px] text-[var(--ds-text-muted)] leading-snug">
					{count} guardrails that fit any project and
					almost never get in the way — the safe default for vibecoders.
				</div>
			</div>
			<span className="inline-block shrink-0">
				<ClickSpark sparkColor="var(--ss-brand)">
					<Button
						type="button"
						variant="primary"
						size="sm"
						onClick={onInstall}
						disabled={anyBusy}
						title={roleLimit("config_admin", `Install all ${count} recommended guardrails`)}
						className="font-mono uppercase tracking-wider"
					>
						{anyBusy ? "installing…" : `install all ${count}`}
					</Button>
				</ClickSpark>
			</span>
		</div>
	);
}

function HubGapRow({
	categories,
	onPickCategory,
}: {
	categories: RecommendationResult["categoriesNeedingHub"];
	onPickCategory?: ((id: string) => void) | undefined;
}) {
	return (
		<div className="flex items-center gap-2 flex-wrap text-[11px] pt-1 border-t border-[var(--ds-line-faint)]">
			<span className="font-mono uppercase tracking-wider text-[10px] text-[var(--ds-text-muted)]">
				no one-click pack yet
			</span>
			{categories.map((c) => (
				<CategoryChip key={c} category={c} onPick={onPickCategory} />
			))}
			<a
				href="/hub"
				title="Browse the hub for a ruleset covering these categories"
				className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-brand-text)] hover:underline"
			>
				browse hub →
			</a>
		</div>
	);
}

function FooterLinks({
	blanketPack,
	busyIds,
	locked,
	onInstall,
}: {
	blanketPack: RecommendationResult["blanketPack"];
	busyIds: ReadonlySet<string>;
	locked: boolean;
	onInstall: (id: string) => void;
}) {
	return (
		<div className="flex items-center gap-3 flex-wrap pt-1 border-t border-[var(--ds-line-faint)] text-[11px] font-mono uppercase tracking-wider">
			<a
				href="/checklist"
				className="text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)]"
				title="Open the full two-sided AI Agent Checklist for fine-grained control"
			>
				full checklist →
			</a>
			<a
				href="/hub"
				className="text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)]"
				title="Browse every published ruleset on the hub"
			>
				browse hub →
			</a>
			{blanketPack && (
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={() => onInstall(blanketPack.id)}
					disabled={busyIds.has(blanketPack.id) || locked}
					title={roleLimit("config_admin", "Lock everything down — install Read-only mode (blocks all writes & state changes)")}
					className="ml-auto font-mono uppercase tracking-wider"
				>
					{busyIds.has(blanketPack.id) ? "installing…" : "🔒 lock it all down"}
				</Button>
			)}
		</div>
	);
}

function ViewHeader({
	variant,
	coveredCount,
	totalSecurityCount,
}: {
	variant: ViewVariant;
	coveredCount: number;
	totalSecurityCount: number;
}) {
	const heading =
		variant === "empty"
			? "Get started — install your first guardrails"
			: "Recommended rules — fill your coverage gaps";
	const subhead =
		variant === "empty"
			? "You have no rules yet. Pick the guardrails you want, or install the recommended starter set in one click — each is a real, enforced .rules pack."
			: "One click installs a curated, enforced rule pack for an aspect of tool use you're not yet governing.";
	return (
		<div className="flex items-baseline justify-between gap-3 flex-wrap">
			<div className="min-w-0">
				<h2 className="text-[13px] text-[var(--ds-text-primary)] font-medium">
					{heading}
				</h2>
				<p className="text-[11px] text-[var(--ds-text-muted)] mt-0.5 leading-snug">
					{subhead}
				</p>
			</div>
			<div className="flex items-baseline gap-2 shrink-0">
				<span className="font-mono text-sm text-[var(--ds-text-primary)] tabular-nums">
					<CountUp to={coveredCount} duration={0.6} />
					<span className="text-[var(--ds-text-muted)]">
						/<CountUp to={totalSecurityCount} duration={0.6} />
					</span>
				</span>
				<span className="text-[10px] uppercase tracking-wider text-[var(--ds-text-muted)]">
					governed
				</span>
			</div>
		</div>
	);
}

interface ViewProps {
	result: RecommendationResult;
	busyIds: ReadonlySet<string>;
	error?: string | null;
	onInstall: (id: string) => void;
	onInstallMany: (ids: string[]) => void;
	onPickCategory?: ((id: string) => void) | undefined;
	variant: ViewVariant;
	locked?: boolean;
}

type ViewPlan = "covered" | "hidden" | "quick-start" | "plain";

function wantsQuickStart(result: RecommendationResult, variant: ViewVariant): boolean {
	return (
		result.quickStartPacks.length >= 2 &&
		(variant === "empty" || result.suggestedPacks.length > 0)
	);
}

function hasActionableItems(
	result: RecommendationResult,
	showQuickStart: boolean,
): boolean {
	return (
		result.suggestedPacks.length > 0 ||
		result.categoriesNeedingHub.length > 0 ||
		showQuickStart
	);
}

function planView(result: RecommendationResult, variant: ViewVariant): ViewPlan {
	const { suggestedPacks, fullyCovered } = result;
	if (fullyCovered && suggestedPacks.length === 0 && variant === "panel") {
		return "covered";
	}

	const showQuickStart = wantsQuickStart(result, variant);

	if (
		variant === "panel" &&
		!fullyCovered &&
		!hasActionableItems(result, showQuickStart)
	) {
		return "hidden";
	}
	return showQuickStart ? "quick-start" : "plain";
}

function ViewCard({
	plan,
	props,
}: {
	plan: ViewPlan;
	props: ViewProps;
}) {
	const { result, busyIds, error, onInstall, onInstallMany, onPickCategory, variant } =
		props;
	const locked = props.locked === true;
	const {
		suggestedPacks,
		quickStartPacks,
		categoriesNeedingHub,
		blanketPack,
		coveredCount,
		totalSecurityCount,
	} = result;
	const pct =
		totalSecurityCount > 0
			? Math.round((coveredCount / totalSecurityCount) * 100)
			: 0;

	return (
		<Card
			className={`border-[var(--ss-brand)]/30 ${variant === "empty" ? "relative overflow-hidden" : ""}`}
		>
			<CardContent className="relative z-10 px-3 py-3 space-y-3">
				<ViewHeader
					variant={variant}
					coveredCount={coveredCount}
					totalSecurityCount={totalSecurityCount}
				/>

				<CoverageBar pct={pct} />

				{plan === "quick-start" && (
					<QuickStartBanner
						count={quickStartPacks.length}
						anyBusy={busyIds.size > 0 || locked}
						onInstall={() => onInstallMany(quickStartPacks.map((p) => p.id))}
					/>
				)}

				{suggestedPacks.length > 0 && (
					<div>
						{suggestedPacks.map((p) => (
							<PackRow
								key={p.id}
								pack={p}
								busy={busyIds.has(p.id) || locked}
								onInstall={onInstall}
								onPickCategory={onPickCategory}
							/>
						))}
					</div>
				)}

				{categoriesNeedingHub.length > 0 && (
					<HubGapRow
						categories={categoriesNeedingHub}
						onPickCategory={onPickCategory}
					/>
				)}

				{error && <Alert tone="critical">{error}</Alert>}

				<FooterLinks
					blanketPack={blanketPack}
					busyIds={busyIds}
					locked={locked}
					onInstall={onInstall}
				/>
			</CardContent>
		</Card>
	);
}

export function RecommendedRulesView({
	variant = "panel",
	...rest
}: Omit<ViewProps, "variant"> & { variant?: ViewVariant }) {
	const props: ViewProps = { ...rest, variant };
	const plan = planView(props.result, variant);
	if (plan === "covered") {
		return (
			<FullyCoveredCard
				coveredCount={props.result.coveredCount}
				totalSecurityCount={props.result.totalSecurityCount}
			/>
		);
	}
	if (plan === "hidden") return null;
	return <ViewCard plan={plan} props={props} />;
}

function withIds(prev: Set<string>, ids: string[], add: boolean): Set<string> {
	const next = new Set(prev);
	for (const id of ids) {
		if (add) next.add(id);
		else next.delete(id);
	}
	return next;
}

async function installAll(ids: string[]): Promise<number> {
	let failed = 0;
	for (const id of ids) {
		const success = await installPack(id);
		if (!success) failed++;
	}
	return failed;
}

function installFailureMessage(total: number, failed: number): string {
	if (total === 1) {
		return "Couldn't install that pack — is the SSG daemon running? Try again.";
	}
	const installed = total - failed;
	return `Installed ${installed} of ${total} — ${failed} couldn't be installed. Is the SSG daemon running? Try the rest again.`;
}

export function RecommendedRules({
	coverage,
	onChanged,
	onPickCategory,
	variant = "panel",
	refreshTick = 0,
}: {
	coverage: CoverageReport;
	onChanged: () => void;
	onPickCategory?: ((id: string) => void) | undefined;
	variant?: "panel" | "empty";
	refreshTick?: number;
}) {
	const { data: installedData, refetch: refetchInstalled } =
		useFetch<InstalledResponse>("/api/json/hub/installed", [refreshTick]);
	const [busyIds, setBusyIds] = useState<Set<string>>(new Set());
	const [error, setError] = useState<string | null>(null);
	const locked = !useCan("config_admin");

	const installedIds = useMemo(
		() => new Set(installedData?.installed ?? []),
		[installedData],
	);

	const result = useMemo(
		() => recommendRulePacks(coverage, installedIds),
		[coverage, installedIds],
	);

	async function runInstall(ids: string[]) {
		const todo = ids.filter((id) => !installedIds.has(id));
		if (todo.length === 0) return;
		setError(null);
		setBusyIds((prev) => withIds(prev, todo, true));
		const failed = await installAll(todo);
		setBusyIds((prev) => withIds(prev, todo, false));
		refetchInstalled();
		onChanged();
		if (failed > 0) setError(installFailureMessage(todo.length, failed));
	}

	return (
		<RecommendedRulesView
			result={result}
			busyIds={busyIds}
			error={error}
			onInstall={(id) => void runInstall([id])}
			onInstallMany={(ids) => void runInstall(ids)}
			onPickCategory={onPickCategory}
			variant={variant}
			locked={locked}
		/>
	);
}
