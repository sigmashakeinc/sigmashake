import { useId, useState } from "react";
import { InferenceEntries } from "./InferenceEntries";
import {
	BUDGET_ERROR,
	budgetInputFor,
	budgetMicrosFor,
	formatLimitTime,
	formatMicros,
	SpendRow,
} from "./inferenceSpend";
import { ErrorText, Hint, SwitchRow } from "./settings/SettingsControls";
import {
	type ApiLimitEvent,
	type InferenceHook,
	type InferenceProvider,
	type InferenceState,
	type InferenceUpdate,
	useInference,
} from "./useInference";

export { formatLimitTime, formatMicros };

const ANTHROPIC_BILLING_URL = "https://platform.claude.com/settings/billing";
const KEY_PREFIX = "sk-ant-";
const KEY_PREFIX_ERROR = "The key must start with sk-ant-.";
const ADMIN_KEY_PREFIX = "sk-ant-admin";
const ADMIN_KEY_PREFIX_ERROR = "The Admin key must start with sk-ant-admin.";
const OVER_BUDGET_NOTICE =
	"API budget reached: new windows use the subscription.";
const SPEND_UNKNOWN_NOTICE =
	"Spend unknown: budget cannot be checked, new windows use the subscription";
const HYBRID_EXPLANATION =
	"Claude uses your subscription. Windows with API on use your API key.";

const CHOICES: ReadonlyArray<{ id: InferenceProvider; label: string }> = [
	{
		id: "subscription",
		label: "Your Claude plan (official Claude Code login)",
	},
	{ id: "api_key", label: "Your Anthropic API key" },
	{ id: "hosted", label: "Hosted inference" },
	{
		id: "hybrid",
		label: "Hybrid (subscription + API key per window)",
	},
];

function visibleChoices(data: InferenceState): typeof CHOICES {
	return CHOICES.filter((c) => c.id !== "hosted" || data.hosted.enabled);
}

const LIMIT_KIND_LABEL: Record<ApiLimitEvent["kind"], string> = {
	credit_low: "credit low",
	spend_limit: "spend limit",
};

type SaveFn = InferenceHook["save"];

interface ChoiceIds {
	group: string;
	planHint: string;
	hybridHint: string;
}

function describedByFor(
	id: InferenceProvider,
	ids: ChoiceIds,
): string | undefined {
	if (id === "subscription") return ids.planHint;
	if (id === "hybrid") return ids.hybridHint;
	return undefined;
}

function InferenceEmpty({
	loading,
	error,
}: {
	loading: boolean;
	error: string | null;
}) {
	return (
		<section
			className="term-set-block"
			aria-label="Inference"
			data-setting="inference"
		>
			{loading ? <Hint>Loading inference settings…</Hint> : null}
			<div role="status">
				{error !== null && <ErrorText>{error}</ErrorText>}
			</div>
		</section>
	);
}

function ProviderChoice({
	choice,
	data,
	saving,
	save,
	ids,
}: {
	choice: { id: InferenceProvider; label: string };
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
	ids: ChoiceIds;
}) {
	const inputId = `${ids.group}-${choice.id}`;
	return (
		<div>
			<label htmlFor={inputId}>
				<input
					id={inputId}
					type="radio"
					name={ids.group}
					value={choice.id}
					checked={data.provider === choice.id}
					aria-describedby={describedByFor(choice.id, ids)}
					onChange={() => {
						if (!saving) void save({ provider: choice.id });
					}}
				/>{" "}
				{choice.label}
			</label>
			{choice.id === "subscription" && (
				<p className="term-set-hint" id={ids.planHint}>
					The limits of your own Claude plan still apply.
				</p>
			)}
			{choice.id === "hybrid" && (
				<p className="term-set-hint" id={ids.hybridHint}>
					{HYBRID_EXPLANATION}
				</p>
			)}
		</div>
	);
}

function StoredKeyHint({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	if (!data.apiKeySet) return null;
	return (
		<p className="term-set-hint">
			Key ending in {data.apiKeyLast4}{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={() => void save({ api_key: "" })}
			>
				Remove
			</button>
		</p>
	);
}

function ApiKeyBlock({
	data,
	saving,
	save,
	keyId,
	keyInput,
	setKeyInput,
	onSaveKey,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
	keyId: string;
	keyInput: string;
	setKeyInput: (value: string) => void;
	onSaveKey: () => void;
}) {
	return (
		<div className="term-set-block">
			<label htmlFor={keyId} className="ss-label">
				Anthropic API key
			</label>
			<input
				id={keyId}
				type="password"
				className="ss-input"
				autoComplete="off"
				spellCheck={false}
				placeholder="sk-ant-…"
				value={keyInput}
				onChange={(e) => setKeyInput(e.target.value)}
			/>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving || keyInput === ""}
				onClick={onSaveKey}
			>
				Save key
			</button>
			<StoredKeyHint data={data} saving={saving} save={save} />
			<Hint>The key is write-only. Anthropic rate limits still apply.</Hint>
		</div>
	);
}

function AdminKeyBlock({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	const inputId = useId();
	const errorId = useId();
	const [value, setValue] = useState("");
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (value === "" || saving) return;
		if (!value.startsWith(ADMIN_KEY_PREFIX)) {
			setError(ADMIN_KEY_PREFIX_ERROR);
			return;
		}
		setError(null);
		setValue("");
		void save({ admin_key: value });
	};
	return (
		<div className="term-set-block" data-testid="admin-key">
			<label htmlFor={inputId} className="ss-label">
				Admin API key (org spend)
			</label>
			<input
				id={inputId}
				type="password"
				className="ss-input"
				autoComplete="off"
				spellCheck={false}
				placeholder="sk-ant-admin…"
				value={value}
				aria-invalid={error !== null}
				aria-describedby={error !== null ? errorId : undefined}
				onChange={(e) => setValue(e.target.value)}
			/>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving || value === ""}
				onClick={onSave}
			>
				Save admin key
			</button>
			{data.adminKeySet && (
				<p className="term-set-hint">
					Admin key set …{data.adminKeyLast4}{" "}
					<button
						type="button"
						className="ss-btn ss-btn--sm"
						disabled={saving}
						onClick={() => void save({ admin_key: "" })}
					>
						Clear admin key
					</button>
				</p>
			)}
			{error !== null && (
				<div id={errorId}>
					<ErrorText>{error}</ErrorText>
				</div>
			)}
			<Hint>The Admin key is write-only. It is never sent to a window.</Hint>
		</div>
	);
}

function BudgetBlock({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	const inputId = useId();
	const errorId = useId();
	const [text, setText] = useState(() =>
		budgetInputFor(data.budgetMonthlyMicros),
	);
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (saving) return;
		const micros = budgetMicrosFor(text);
		if (micros === null) {
			setError(BUDGET_ERROR);
			return;
		}
		setError(null);
		void save({ budget_monthly_micros: micros }).then((ok) => {
			if (ok) setText(budgetInputFor(micros));
		});
	};
	return (
		<div className="term-set-block" data-testid="budget">
			<label htmlFor={inputId} className="ss-label">
				Monthly budget (USD)
			</label>
			<input
				id={inputId}
				type="number"
				className="ss-input"
				min={0}
				step="0.01"
				inputMode="decimal"
				placeholder="none"
				value={text}
				aria-invalid={error !== null}
				aria-describedby={error !== null ? errorId : undefined}
				onChange={(e) => setText(e.target.value)}
			/>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={onSave}
			>
				Save budget
			</button>
			{error !== null && (
				<div id={errorId}>
					<ErrorText>{error}</ErrorText>
				</div>
			)}
			<Hint>
				0 or blank means no budget. The budget counts org spend for this UTC
				month.
			</Hint>
		</div>
	);
}

function SpendBlock({ data }: { data: InferenceState }) {
	return (
		<div className="term-set-block" data-testid="budget-spend">
			{data.spend !== null && (
				<SpendRow
					spend={data.spend}
					budgetMicros={data.budgetMonthlyMicros}
				/>
			)}
			{data.overBudget && <ErrorText>{OVER_BUDGET_NOTICE}</ErrorText>}
			{!data.overBudget && data.budgetBlocks && (
				<ErrorText>{SPEND_UNKNOWN_NOTICE}</ErrorText>
			)}
		</div>
	);
}

function HostedBlock({ hosted }: { hosted: InferenceState["hosted"] }) {
	if (!hosted.enabled) return null;
	const capped = hosted.monthlyCapMicros > 0;
	const leftThisMonth = Math.max(
		0,
		hosted.monthlyCapMicros - hosted.monthSpendMicros,
	);
	return (
		<div className="term-set-block" data-testid="hosted-usage">
			<p className="term-set-hint">
				Credit left {formatMicros(hosted.balanceMicros)} · This month{" "}
				{formatMicros(hosted.monthSpendMicros)}
				{capped ? ` of ${formatMicros(hosted.monthlyCapMicros)}` : ""}
				{capped ? ` · Left this month ${formatMicros(leftThisMonth)}` : ""}
			</p>
			<Hint>
				No hourly or weekly caps from SigmaShake. Anthropic rate limits still
				apply. Claude Code runs only on your own Claude plan or API key.
			</Hint>
		</div>
	);
}

function ApiKeyUsageBlock({ apiLimit }: { apiLimit: ApiLimitEvent | null }) {
	return (
		<div className="term-set-block" data-testid="api-key-usage">
			<p className="term-set-hint">
				Anthropic does not report the credit left for an API key.
			</p>
			<a
				href={ANTHROPIC_BILLING_URL}
				target="_blank"
				rel="noopener noreferrer"
			>
				Open Anthropic billing
			</a>
			{apiLimit !== null && (
				<p className="term-set-hint" data-testid="api-limit">
					Last API limit: {LIMIT_KIND_LABEL[apiLimit.kind]},{" "}
					{formatLimitTime(apiLimit.at)}
				</p>
			)}
		</div>
	);
}

function UsageSwitch({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	if (data.provider === "subscription") return null;
	return (
		<div className="term-set-block" data-testid="api-usage-switch">
			<SwitchRow
				checked={data.apiUsageEnabled}
				onChange={(next) => {
					if (!saving) void save({ api_usage_enabled: next });
				}}
			>
				API usage (master switch)
			</SwitchRow>
			<Hint>
				Off makes new panes use your Claude plan. Open panes keep their current
				setting until you restart them.
			</Hint>
		</div>
	);
}

function FallbackSwitch({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	if (data.provider !== "hybrid") return null;
	return (
		<div className="term-set-block" data-testid="api-fallback-switch">
			<SwitchRow
				checked={data.apiFallbackOnLimits !== false}
				onChange={(next) => {
					if (!saving) void save({ api_fallback_on_limits: next });
				}}
			>
				Use API when all accounts are limited
			</SwitchRow>
			<Hint>
				When every Claude account has hit its 5-hour or weekly limit, a window
				uses your API key until an account is available again. It never runs
				when the budget is reached or the spend is unknown.
			</Hint>
		</div>
	);
}

function HybridBlock({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	return (
		<>
			<AdminKeyBlock data={data} saving={saving} save={save} />
			<BudgetBlock data={data} saving={saving} save={save} />
			<SpendBlock data={data} />
		</>
	);
}

function AnthropicBlocks({
	data,
	saving,
	save,
}: {
	data: InferenceState;
	saving: boolean;
	save: SaveFn;
}) {
	const listed = data.credentials !== undefined;
	return (
		<>
			{data.provider === "api_key" && (
				<ApiKeyUsageBlock apiLimit={data.apiLimit} />
			)}
			{!listed && (data.provider === "hybrid" || data.provider === "api_key") && (
				<HybridBlock data={data} saving={saving} save={save} />
			)}
		</>
	);
}

export function InferencePanel() {
	const hook = useInference();
	const { data, loading, saving, error, save } = hook;
	const [keyInput, setKeyInput] = useState("");
	const [keyError, setKeyError] = useState<string | null>(null);
	const groupName = useId();
	const keyId = useId();
	const planHintId = useId();
	const hybridHintId = useId();

	if (data === null) return <InferenceEmpty loading={loading} error={error} />;

	const ids: ChoiceIds = {
		group: groupName,
		planHint: planHintId,
		hybridHint: hybridHintId,
	};
	const onSaveKey = () => {
		const value = keyInput;
		if (value === "" || saving) return;
		if (!value.startsWith(KEY_PREFIX)) {
			setKeyError(KEY_PREFIX_ERROR);
			return;
		}
		setKeyError(null);
		setKeyInput("");
		const update: InferenceUpdate =
			data.provider === "hybrid"
				? { api_key: value }
				: { api_key: value, provider: "api_key" };
		void save(update);
	};
	const shownError = keyError ?? error;
	const listed = data.credentials !== undefined;
	const hadAnthropic = (data.credentials ?? []).some(
		(c) => c.kind === "anthropic",
	);
	const onCreated = (kind: string) => {
		if (kind === "anthropic" && !hadAnthropic && data.provider === "subscription")
			void save({ provider: "api_key" });
	};

	return (
		<section
			className="term-set-block"
			aria-label="Inference"
			data-setting="inference"
			aria-busy={saving}
		>
			<fieldset className="term-set-inference">
				<legend className="ss-label">Inference</legend>
				{visibleChoices(data).map((choice) => (
					<ProviderChoice
						key={choice.id}
						choice={choice}
						data={data}
						saving={saving}
						save={save}
						ids={ids}
					/>
				))}
			</fieldset>

			{listed && (
				<InferenceEntries data={data} hook={hook} onCreated={onCreated} />
			)}
			{!listed && (
				<ApiKeyBlock
					data={data}
					saving={saving}
					save={save}
					keyId={keyId}
					keyInput={keyInput}
					setKeyInput={setKeyInput}
					onSaveKey={onSaveKey}
				/>
			)}

			<UsageSwitch data={data} saving={saving} save={save} />
			<FallbackSwitch data={data} saving={saving} save={save} />

			<AnthropicBlocks data={data} saving={saving} save={save} />

			<HostedBlock hosted={data.hosted} />
			<div role="status" aria-live="polite" data-testid="hosted-error">
				{data.hosted.error !== "" && (
					<p className="term-set-hint">{data.hosted.error}</p>
				)}
			</div>

			<Hint>Changes apply to agents that start after you save.</Hint>
			<div role="status" data-testid="save-error">
				{shownError !== null && <ErrorText>{shownError}</ErrorText>}
			</div>
		</section>
	);
}
