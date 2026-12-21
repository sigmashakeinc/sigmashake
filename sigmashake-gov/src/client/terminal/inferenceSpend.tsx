import type { InferenceSpend, InferenceSpendStatus } from "./useInference";

const MICROS_PER_DOLLAR = 1_000_000;
const MICROS_PER_CENT = 10_000;
const MAX_BUDGET_DOLLARS = 1_000_000;
export const BUDGET_ERROR =
	"Enter a budget in dollars from 0 to 1000000. Use 0 or leave it blank for no budget.";
export const SPEND_LABEL =
	"Org spend this month (Anthropic Admin API, UTC month, may lag ~5 min)";
const SPEND_STATUS_TEXT: Record<
	Exclude<InferenceSpendStatus, "ok">,
	string
> = {
	no_admin_key: "Add an Admin API key to see spend",
	unauthorized: "The Admin API key was rejected. Check it and save it again.",
	unavailable: "Admin API is not available for individual accounts",
	error: "Spend could not be fetched",
};

export function formatMicros(micros: number): string {
	const cents = Math.round(micros / MICROS_PER_CENT);
	return `$${Math.floor(cents / 100)}.${pad2(cents % 100)}`;
}

export function budgetMicrosFor(text: string): number | null {
	const trimmed = text.trim();
	if (trimmed === "") return 0;
	const dollars = Number(trimmed);
	if (!Number.isFinite(dollars) || dollars < 0 || dollars > MAX_BUDGET_DOLLARS)
		return null;
	const micros = Math.round(dollars * MICROS_PER_DOLLAR);
	if (dollars > 0 && micros === 0) return null;
	return micros;
}

export function budgetInputFor(micros: number): string {
	return micros > 0 ? (micros / MICROS_PER_DOLLAR).toFixed(2) : "";
}

function pad2(n: number): string {
	return String(n).padStart(2, "0");
}

export function formatLimitTime(at: number, now: Date = new Date()): string {
	const d = new Date(at);
	const time = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
	const sameDay =
		d.getFullYear() === now.getFullYear() &&
		d.getMonth() === now.getMonth() &&
		d.getDate() === now.getDate();
	if (sameDay) return time;
	return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${time}`;
}

function staleTime(fetchedAt: string): string {
	const at = Date.parse(fetchedAt);
	return Number.isNaN(at) ? "unknown time" : formatLimitTime(at);
}

function spendStatusText(spend: InferenceSpend): string | null {
	if (spend.status === "ok") return null;
	const base = SPEND_STATUS_TEXT[spend.status];
	if (spend.status === "error" && spend.error !== "")
		return `${base}: ${spend.error}`;
	return base;
}

export function SpendRow({
	spend,
	budgetMicros,
}: {
	spend: InferenceSpend;
	budgetMicros: number;
}) {
	const known = spend.status === "ok" || spend.stale;
	const statusText = spendStatusText(spend);
	const pct =
		budgetMicros > 0
			? Math.round((spend.monthSpendMicros / budgetMicros) * 100)
			: 0;
	return (
		<>
			<p className="term-set-hint">
				{known
					? `${SPEND_LABEL}: ${formatMicros(spend.monthSpendMicros)}`
					: `${SPEND_LABEL}: unknown`}
			</p>
			{statusText !== null && <p className="term-set-hint">{statusText}</p>}
			{spend.stale && (
				<p className="term-set-hint">
					Spend is from an earlier fetch, last updated{" "}
					{staleTime(spend.fetchedAt)}.
				</p>
			)}
			{known && budgetMicros > 0 && (
				<>
					<p className="term-set-hint">
						{`${formatMicros(spend.monthSpendMicros)} of ${formatMicros(budgetMicros)} used (${pct}%)`}
					</p>
					<div
						aria-hidden="true"
						style={{
							width: "100%",
							height: "0.5rem",
							border: "1px solid currentColor",
						}}
					>
						<div
							style={{
								width: `${Math.min(pct, 100)}%`,
								height: "100%",
								background: "currentColor",
							}}
						/>
					</div>
				</>
			)}
		</>
	);
}

