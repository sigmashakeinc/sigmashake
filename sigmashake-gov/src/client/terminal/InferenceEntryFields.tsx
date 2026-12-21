import { type ReactNode, useId, useState } from "react";
import {
	BUDGET_ERROR,
	budgetInputFor,
	budgetMicrosFor,
	SpendRow,
} from "./inferenceSpend";
import {
	Field,
	type VertexDraft,
	vertexDraftError,
} from "./InferenceVertexBlock";
import { ErrorText, Hint } from "./settings/SettingsControls";
import {
	type CredentialPatch,
	type InferenceCredential,
	VERTEX_AUTHS,
	VERTEX_MODELS,
	VERTEX_REGIONS,
	type VertexAuth,
	type VertexModel,
	type VertexRegion,
} from "./useInference";

export const KEY_PREFIX = "sk-ant-";
export const KEY_PREFIX_ERROR = "The key must start with sk-ant-.";
export const ADMIN_KEY_PREFIX = "sk-ant-admin";
export const ADMIN_KEY_PREFIX_ERROR =
	"The Admin key must start with sk-ant-admin.";
export const ADMIN_IN_KEY_ERROR =
	"That looks like an Admin key. Put it in the Admin key field.";
export const LABEL_ERROR = "Give the credential a name of 1 to 40 characters.";
const LABEL_MAX = 40;
const SHARED_ADMIN_HINT =
	"Spend counts the whole organization of this Admin key. Keys with the same Admin key see the same spend.";
const OVER_BUDGET_TEXT = "Budget reached: this credential is skipped.";
const SPEND_UNKNOWN_TEXT =
	"Spend unknown: the budget cannot be checked, so this credential is skipped.";

export type PatchFn = (id: string, body: CredentialPatch) => Promise<boolean>;

export function labelError(label: string): string | null {
	const text = label.trim();
	if (text === "" || [...text].length > LABEL_MAX) return LABEL_ERROR;
	const control = [...text].some((ch) => {
		const code = ch.charCodeAt(0);
		return code < 32 || code === 127;
	});
	return control ? LABEL_ERROR : null;
}

export function apiKeyError(value: string): string | null {
	if (value.startsWith(ADMIN_KEY_PREFIX)) return ADMIN_IN_KEY_ERROR;
	if (!value.startsWith(KEY_PREFIX)) return KEY_PREFIX_ERROR;
	return null;
}

export function adminKeyError(value: string): string | null {
	return value.startsWith(ADMIN_KEY_PREFIX) ? null : ADMIN_KEY_PREFIX_ERROR;
}

export function vertexBody(draft: VertexDraft): CredentialPatch {
	const body: CredentialPatch = {
		vertex_project_id: draft.project.trim(),
		vertex_region: draft.region,
		vertex_auth: draft.auth,
		vertex_model: draft.model,
	};
	if (draft.auth === "service_account")
		body.vertex_credentials_path = draft.path.trim();
	return body;
}

function Labeled({
	label,
	children,
}: {
	label: string;
	children: ReactNode;
}) {
	return (
		<div>
			<label className="ss-label">
				{label} {children}
			</label>
		</div>
	);
}

function KeyEditor({
	c,
	saving,
	patch,
}: {
	c: InferenceCredential;
	saving: boolean;
	patch: PatchFn;
}) {
	const [value, setValue] = useState("");
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (value === "" || saving) return;
		const problem = apiKeyError(value);
		setError(problem);
		if (problem !== null) return;
		setValue("");
		void patch(c.id, { api_key: value });
	};
	return (
		<div>
			<p className="term-set-hint">
				{c.apiKeySet ? `API key ending ${c.apiKeyLast4}` : "No API key stored."}
			</p>
			<Labeled label="Replace API key">
				<input
					type="password"
					className="ss-input"
					autoComplete="off"
					spellCheck={false}
					placeholder="sk-ant-…"
					aria-label={`Replace API key of ${c.label}`}
					aria-invalid={error !== null}
					value={value}
					onChange={(e) => setValue(e.target.value)}
				/>
			</Labeled>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving || value === ""}
				onClick={onSave}
			>
				Save key
			</button>
			{error !== null && <ErrorText>{error}</ErrorText>}
		</div>
	);
}

function AdminEditor({
	c,
	others,
	saving,
	patch,
}: {
	c: InferenceCredential;
	others: ReadonlyArray<string>;
	saving: boolean;
	patch: PatchFn;
}) {
	const [value, setValue] = useState("");
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (value === "" || saving) return;
		const problem = adminKeyError(value);
		setError(problem);
		if (problem !== null) return;
		setValue("");
		void patch(c.id, { admin_key: value });
	};
	return (
		<div>
			<Labeled label="Admin key">
				<input
					type="password"
					className="ss-input"
					autoComplete="off"
					spellCheck={false}
					placeholder="sk-ant-admin…"
					aria-label={`Admin key of ${c.label}`}
					aria-invalid={error !== null}
					value={value}
					onChange={(e) => setValue(e.target.value)}
				/>
			</Labeled>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving || value === ""}
				onClick={onSave}
			>
				Save admin key
			</button>
			{c.adminKeySet && (
				<p className="term-set-hint">
					Admin key set …{c.adminKeyLast4}{" "}
					<button
						type="button"
						className="ss-btn ss-btn--sm"
						disabled={saving}
						onClick={() => void patch(c.id, { admin_key: "" })}
					>
						Clear admin key
					</button>
				</p>
			)}
			{error !== null && <ErrorText>{error}</ErrorText>}
			<Hint>{SHARED_ADMIN_HINT}</Hint>
			{others.length > 0 && (
				<Hint>{`Shares its spend number with: ${others.join(", ")}.`}</Hint>
			)}
		</div>
	);
}

function BudgetEditor({
	c,
	saving,
	patch,
}: {
	c: InferenceCredential;
	saving: boolean;
	patch: PatchFn;
}) {
	const [text, setText] = useState(() => budgetInputFor(c.budgetMonthlyMicros));
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (saving) return;
		const micros = budgetMicrosFor(text);
		if (micros === null) {
			setError(BUDGET_ERROR);
			return;
		}
		setError(null);
		void patch(c.id, { budget_monthly_micros: micros }).then((ok) => {
			if (ok) setText(budgetInputFor(micros));
		});
	};
	return (
		<div>
			<Labeled label="Monthly budget (USD)">
				<input
					type="number"
					className="ss-input"
					min={0}
					step="0.01"
					inputMode="decimal"
					placeholder="none"
					aria-label={`Monthly budget (USD) of ${c.label}`}
					aria-invalid={error !== null}
					value={text}
					onChange={(e) => setText(e.target.value)}
				/>
			</Labeled>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={onSave}
			>
				Save budget
			</button>
			{error !== null && <ErrorText>{error}</ErrorText>}
			<Hint>0 or blank means no budget. The budget counts org spend for this UTC month.</Hint>
		</div>
	);
}

export function AnthropicFields({
	c,
	others,
	saving,
	patch,
}: {
	c: InferenceCredential;
	others: ReadonlyArray<string>;
	saving: boolean;
	patch: PatchFn;
}) {
	return (
		<div data-testid="credential-anthropic">
			<KeyEditor c={c} saving={saving} patch={patch} />
			<AdminEditor c={c} others={others} saving={saving} patch={patch} />
			<BudgetEditor c={c} saving={saving} patch={patch} />
			{c.spend !== null && (
				<SpendRow spend={c.spend} budgetMicros={c.budgetMonthlyMicros} />
			)}
			{c.overBudget && <ErrorText>{OVER_BUDGET_TEXT}</ErrorText>}
			{!c.overBudget && c.budgetBlocks && (
				<ErrorText>{SPEND_UNKNOWN_TEXT}</ErrorText>
			)}
		</div>
	);
}

export function vertexDraftOf(c: InferenceCredential): VertexDraft {
	return {
		project: c.vertexProjectId,
		region: c.vertexRegion,
		auth: c.vertexAuth,
		path: c.vertexCredentialsPath,
		model: c.vertexModel,
	};
}

export function VertexDraftFields({
	draft,
	setDraft,
	owner,
	authChoices,
}: {
	draft: VertexDraft;
	setDraft: (next: VertexDraft) => void;
	owner: string;
	authChoices: ReadonlyArray<{ id: VertexAuth; label: string }>;
}) {
	const ids = {
		project: useId(),
		region: useId(),
		model: useId(),
		auth: useId(),
		path: useId(),
	};
	return (
		<>
			<Field id={ids.project} label="Project id">
				<input
					id={ids.project}
					type="text"
					className="ss-input"
					autoComplete="off"
					spellCheck={false}
					placeholder="my-gcp-project"
					aria-label={`Project id of ${owner}`}
					value={draft.project}
					onChange={(e) => setDraft({ ...draft, project: e.target.value })}
				/>
			</Field>
			<Field id={ids.region} label="Region">
				<select
					id={ids.region}
					className="ss-select"
					aria-label={`Region of ${owner}`}
					value={draft.region}
					onChange={(e) =>
						setDraft({ ...draft, region: e.target.value as VertexRegion })
					}
				>
					{VERTEX_REGIONS.map((r) => (
						<option key={r.id} value={r.id}>
							{r.label}
						</option>
					))}
				</select>
				<Hint>Gemini 4 models answer on the global location.</Hint>
			</Field>
			<Field id={ids.model} label="Model">
				<select
					id={ids.model}
					className="ss-select"
					aria-label={`Model of ${owner}`}
					value={draft.model}
					onChange={(e) =>
						setDraft({ ...draft, model: e.target.value as VertexModel })
					}
				>
					{VERTEX_MODELS.map((m) => (
						<option key={m.id} value={m.id}>
							{m.label}
						</option>
					))}
				</select>
			</Field>
			<Field id={ids.auth} label="Sign-in">
				<select
					id={ids.auth}
					className="ss-select"
					aria-label={`Sign-in of ${owner}`}
					value={draft.auth}
					onChange={(e) =>
						setDraft({ ...draft, auth: e.target.value as VertexAuth })
					}
				>
					{authChoices.map((a) => (
						<option key={a.id} value={a.id}>
							{a.label}
						</option>
					))}
				</select>
			</Field>
			{draft.auth === "service_account" && (
				<Field id={ids.path} label="Key file path">
					<input
						id={ids.path}
						type="text"
						className="ss-input"
						autoComplete="off"
						spellCheck={false}
						placeholder="/home/me/key.json"
						aria-label={`Key file path of ${owner}`}
						value={draft.path}
						onChange={(e) => setDraft({ ...draft, path: e.target.value })}
					/>
				</Field>
			)}
		</>
	);
}

export function vertexAuthChoices(
	current: VertexAuth,
): ReadonlyArray<{ id: VertexAuth; label: string }> {
	return VERTEX_AUTHS.filter((a) => a.id !== "api_key" || current === "api_key");
}

export function VertexFields({
	c,
	saving,
	patch,
}: {
	c: InferenceCredential;
	saving: boolean;
	patch: PatchFn;
}) {
	const [draft, setDraft] = useState<VertexDraft>(() => vertexDraftOf(c));
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (saving) return;
		const problem = vertexDraftError(draft);
		setError(problem);
		if (problem === null) void patch(c.id, vertexBody(draft));
	};
	return (
		<div data-testid="credential-vertex">
			<VertexDraftFields
				draft={draft}
				setDraft={setDraft}
				owner={c.label}
				authChoices={vertexAuthChoices(c.vertexAuth)}
			/>
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={onSave}
			>
				Save Vertex settings
			</button>
			{error !== null && <ErrorText>{error}</ErrorText>}
			<Hint>
				Vertex bills your Google Cloud project. Only Gemini panes use this
				entry; Claude panes never use Vertex.
			</Hint>
		</div>
	);
}
