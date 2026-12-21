import { type ReactNode, useState } from "react";
import {
	adminKeyError,
	apiKeyError,
	labelError,
	vertexAuthChoices,
	vertexBody,
	VertexDraftFields,
} from "./InferenceEntryFields";
import { InferenceEntryRow, type RowActions } from "./InferenceEntryRow";
import { BUDGET_ERROR, budgetMicrosFor } from "./inferenceSpend";
import { type VertexDraft, vertexDraftError } from "./InferenceVertexBlock";
import { ErrorText, Hint } from "./settings/SettingsControls";
import type {
	CredentialCreate,
	CredentialKind,
	InferenceCredential,
	InferenceHook,
	InferenceState,
} from "./useInference";

const PRIORITY_HINT =
	"The first credential that is switched on, ready, not refused and within budget is used. A window that is already running keeps its credential. New windows start from the top again when a higher credential recovers.";
const PLAINTEXT_HINT =
	"API keys are stored in a file that only your user account can read. They are stored as plain text in that file and are not encrypted.";
const ADD_HINT =
	"A new credential goes to the end of the list. Move it up to use it first.";

export function plaintextKeysAtRest(userAgent: string): boolean {
	return !/Windows/i.test(userAgent);
}

function hostUserAgent(): string {
	return typeof navigator === "undefined" ? "" : navigator.userAgent;
}

const EMPTY_VERTEX: VertexDraft = {
	project: "",
	region: "global",
	auth: "adc",
	path: "",
	model: "gemini-4-neon",
};

interface AddDraft {
	kind: CredentialKind;
	label: string;
	apiKey: string;
	adminKey: string;
	budget: string;
	vertex: VertexDraft;
}

const EMPTY_ADD: AddDraft = {
	kind: "anthropic",
	label: "",
	apiKey: "",
	adminKey: "",
	budget: "",
	vertex: EMPTY_VERTEX,
};

function anthropicBody(d: AddDraft): CredentialCreate | string {
	const keyProblem = apiKeyError(d.apiKey);
	if (keyProblem !== null) return keyProblem;
	if (d.adminKey !== "") {
		const adminProblem = adminKeyError(d.adminKey);
		if (adminProblem !== null) return adminProblem;
	}
	const micros = budgetMicrosFor(d.budget);
	if (micros === null) return BUDGET_ERROR;
	const body: CredentialCreate = {
		kind: "anthropic",
		label: d.label.trim(),
		api_key: d.apiKey,
	};
	if (d.adminKey !== "") body.admin_key = d.adminKey;
	if (micros > 0) body.budget_monthly_micros = micros;
	return body;
}

function createBodyOf(d: AddDraft): CredentialCreate | string {
	const labelProblem = labelError(d.label);
	if (labelProblem !== null) return labelProblem;
	if (d.kind === "anthropic") return anthropicBody(d);
	const vertexProblem = vertexDraftError(d.vertex);
	if (vertexProblem !== null) return vertexProblem;
	return { kind: "vertex", label: d.label.trim(), ...vertexBody(d.vertex) };
}

function AnthropicAddFields({
	draft,
	setDraft,
}: {
	draft: AddDraft;
	setDraft: (next: AddDraft) => void;
}) {
	return (
		<>
			<div>
				<label className="ss-label">
					API key{" "}
					<input
						type="password"
						className="ss-input"
						autoComplete="off"
						spellCheck={false}
						placeholder="sk-ant-…"
						aria-label="New API key"
						value={draft.apiKey}
						onChange={(e) => setDraft({ ...draft, apiKey: e.target.value })}
					/>
				</label>
			</div>
			<div>
				<label className="ss-label">
					Admin key (optional){" "}
					<input
						type="password"
						className="ss-input"
						autoComplete="off"
						spellCheck={false}
						placeholder="sk-ant-admin…"
						aria-label="New Admin key (optional)"
						value={draft.adminKey}
						onChange={(e) => setDraft({ ...draft, adminKey: e.target.value })}
					/>
				</label>
			</div>
			<div>
				<label className="ss-label">
					Monthly budget (USD, optional){" "}
					<input
						type="number"
						className="ss-input"
						min={0}
						step="0.01"
						inputMode="decimal"
						placeholder="none"
						aria-label="New monthly budget (USD, optional)"
						value={draft.budget}
						onChange={(e) => setDraft({ ...draft, budget: e.target.value })}
					/>
				</label>
			</div>
			<Hint>
				You can use the Admin key of another credential: spend counts the whole
				organization of an Admin key, so credentials that share one see the same
				spend.
			</Hint>
		</>
	);
}

function AddForm({
	onCancel,
	onSubmit,
	saving,
}: {
	onCancel: () => void;
	onSubmit: (body: CredentialCreate) => void;
	saving: boolean;
}) {
	const [draft, setDraft] = useState<AddDraft>(EMPTY_ADD);
	const [error, setError] = useState<string | null>(null);
	const submit = () => {
		if (saving) return;
		const body = createBodyOf(draft);
		if (typeof body === "string") {
			setError(body);
			return;
		}
		setError(null);
		onSubmit(body);
	};
	return (
		<div className="term-set-block" data-testid="credential-add">
			<div>
				<label className="ss-label">
					Credential type{" "}
					<select
						className="ss-select"
						aria-label="Credential type"
						value={draft.kind}
						onChange={(e) =>
							setDraft({ ...draft, kind: e.target.value as CredentialKind })
						}
					>
						<option value="anthropic">Anthropic API key</option>
						<option value="vertex">Vertex AI (Gemini)</option>
					</select>
				</label>
			</div>
			<div>
				<label className="ss-label">
					Name{" "}
					<input
						type="text"
						className="ss-input"
						autoComplete="off"
						spellCheck={false}
						placeholder="Work"
						aria-label="New credential name"
						value={draft.label}
						onChange={(e) => setDraft({ ...draft, label: e.target.value })}
					/>
				</label>
			</div>
			{draft.kind === "anthropic" ? (
				<AnthropicAddFields draft={draft} setDraft={setDraft} />
			) : (
				<VertexDraftFields
					draft={draft.vertex}
					setDraft={(vertex) => setDraft({ ...draft, vertex })}
					owner="the new credential"
					authChoices={vertexAuthChoices("adc")}
				/>
			)}
			{error !== null && <ErrorText>{error}</ErrorText>}
			<Hint>{ADD_HINT}</Hint>
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={submit}
			>
				Save credential
			</button>{" "}
			<button type="button" className="ss-btn ss-btn--sm" onClick={onCancel}>
				Cancel add
			</button>
		</div>
	);
}

function ListBody({
	list,
	saving,
	actions,
}: {
	list: ReadonlyArray<InferenceCredential>;
	saving: boolean;
	actions: RowActions;
}): ReactNode {
	if (list.length === 0) return <Hint>No paid credentials yet.</Hint>;
	return (
		<ol
			aria-label="Paid credentials in priority order"
			style={{ listStyle: "none", margin: 0, padding: 0 }}
		>
			{list.map((c, index) => (
				<InferenceEntryRow
					key={c.id}
					c={c}
					index={index}
					all={list}
					saving={saving}
					actions={actions}
				/>
			))}
		</ol>
	);
}

export function InferenceEntries({
	data,
	hook,
	onCreated,
}: {
	data: InferenceState;
	hook: InferenceHook;
	onCreated?: ((kind: CredentialKind) => void) | undefined;
}) {
	const [adding, setAdding] = useState(false);
	const list = data.credentials ?? [];
	const saving = hook.saving;
	const actions: RowActions = {
		patch: hook.patchCredential,
		remove: hook.deleteCredential,
		reorder: hook.reorderCredentials,
		reset: hook.resetCredentialHealth,
	};
	const create = (body: CredentialCreate): void => {
		void hook.createCredential(body).then((ok) => {
			if (!ok) return;
			setAdding(false);
			onCreated?.(body.kind);
		});
	};
	return (
		<div className="term-set-block" data-testid="credentials">
			<p className="ss-label">Paid credentials</p>
			<Hint>{PRIORITY_HINT}</Hint>
			<ListBody list={list} saving={saving} actions={actions} />
			{adding ? (
				<AddForm
					saving={saving}
					onCancel={() => setAdding(false)}
					onSubmit={create}
				/>
			) : (
				<button
					type="button"
					className="ss-btn ss-btn--sm"
					disabled={saving || list.length >= 16}
					onClick={() => setAdding(true)}
				>
					Add credential
				</button>
			)}
			{plaintextKeysAtRest(hostUserAgent()) && <Hint>{PLAINTEXT_HINT}</Hint>}
		</div>
	);
}
