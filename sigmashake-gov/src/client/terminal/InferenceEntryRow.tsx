import { useState } from "react";
import { credentialRefusalReason } from "./credentialRefusal";
import {
	AnthropicFields,
	labelError,
	type PatchFn,
	VertexFields,
} from "./InferenceEntryFields";
import { formatLimitTime } from "./inferenceSpend";
import { vertexTestSummary } from "./InferenceVertexBlock";
import { ErrorText, Hint, SwitchRow } from "./settings/SettingsControls";
import {
	type CredentialTestResult,
	type InferenceCredential,
	testCredential,
} from "./useInference";

const UNSUPPORTED_AUTH_TEXT =
	"Google API keys are not supported for Vertex in SS Terminal. Change the sign-in to gcloud login or a key file, or delete this credential.";
const LEGACY_SHARED_TEXT =
	"Off for Claude: other agents can still use this key until you switch it on or delete it.";
const ANTHROPIC_OK_TEXT = "Key accepted. Credit is not checked.";

export interface RowActions {
	patch: PatchFn;
	remove: (id: string) => Promise<boolean>;
	reorder: (ids: ReadonlyArray<string>) => Promise<boolean>;
	reset: (id: string) => Promise<boolean>;
}

export function billsLine(c: InferenceCredential): string {
	if (c.kind === "vertex")
		return `Bills: Google Cloud project ${c.vertexProjectId}, region ${c.vertexRegion}, used only by Gemini panes`;
	const owner = c.adminKeySet ? "Admin key" : "API key";
	return `Bills: Anthropic organization of this ${owner}, key ending ****${c.apiKeyLast4}`;
}

export function healthText(c: InferenceCredential): string {
	const h = c.health;
	if (h.state === "ok") return "Ready";
	if (h.state === "disabled") return "Disabled";
	if (h.state === "not_ready") {
		if (c.kind === "anthropic") return "Not ready: add an API key";
		return c.vertexProjectId === ""
			? "Not ready: set a Google Cloud project id"
			: "Not ready: add the service-account key file path";
	}
	const reason = credentialRefusalReason(h.kind);
	const why = reason === null ? "Refused" : `Refused: ${reason}`;
	const at = Date.parse(h.until);
	const when = Number.isNaN(at) ? "later" : formatLimitTime(at);
	return `${why}. Not used until ${when}.`;
}

export function testSummary(
	kind: InferenceCredential["kind"],
	result: CredentialTestResult,
): string {
	if (kind === "anthropic" && result.ok)
		return result.message === "" ? ANTHROPIC_OK_TEXT : result.message;
	return vertexTestSummary(result);
}

function NameEditor({
	c,
	saving,
	patch,
}: {
	c: InferenceCredential;
	saving: boolean;
	patch: PatchFn;
}) {
	const [draft, setDraft] = useState(c.label);
	const [error, setError] = useState<string | null>(null);
	const onSave = () => {
		if (saving) return;
		const problem = labelError(draft);
		setError(problem);
		if (problem === null) void patch(c.id, { label: draft.trim() });
	};
	return (
		<div>
			<label className="ss-label">
				Name{" "}
				<input
					type="text"
					className="ss-input"
					autoComplete="off"
					spellCheck={false}
					aria-label={`Name of ${c.label}`}
					aria-invalid={error !== null}
					value={draft}
					onChange={(e) => setDraft(e.target.value)}
				/>
			</label>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving || draft.trim() === c.label}
				onClick={onSave}
			>
				Save name
			</button>
			{error !== null && <ErrorText>{error}</ErrorText>}
		</div>
	);
}

function TestBlock({ c, disabled }: { c: InferenceCredential; disabled: boolean }) {
	const [result, setResult] = useState<CredentialTestResult | null>(null);
	const [running, setRunning] = useState(false);
	const onTest = () => {
		if (running) return;
		setRunning(true);
		setResult(null);
		void testCredential(c.id).then((next) => {
			setResult(next);
			setRunning(false);
		});
	};
	return (
		<>
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={disabled || running}
				onClick={onTest}
			>
				{running ? "Testing…" : "Test"}
			</button>
			<div role="status" aria-live="polite" data-testid="credential-test-result">
				{result !== null &&
					(result.ok ? (
						<p className="term-set-hint">{testSummary(c.kind, result)}</p>
					) : (
						<ErrorText>{testSummary(c.kind, result)}</ErrorText>
					))}
			</div>
		</>
	);
}

function DeleteControl({
	c,
	saving,
	remove,
}: {
	c: InferenceCredential;
	saving: boolean;
	remove: RowActions["remove"];
}) {
	const [confirming, setConfirming] = useState(false);
	if (!confirming) {
		return (
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={() => setConfirming(true)}
			>
				Delete
			</button>
		);
	}
	return (
		<span role="group" aria-label={`Confirm deleting ${c.label}`}>
			<span>{`Delete ${c.label}?`}</span>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={saving}
				onClick={() => {
					setConfirming(false);
					void remove(c.id);
				}}
			>
				Confirm delete
			</button>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				onClick={() => setConfirming(false)}
			>
				Cancel
			</button>
		</span>
	);
}

function MoveButtons({
	c,
	index,
	all,
	saving,
	reorder,
}: {
	c: InferenceCredential;
	index: number;
	all: ReadonlyArray<InferenceCredential>;
	saving: boolean;
	reorder: RowActions["reorder"];
}) {
	const move = (delta: number) => {
		if (saving) return;
		const ids = all.map((x) => x.id);
		const at = index + delta;
		const other = ids[at];
		const mine = ids[index];
		if (other === undefined || mine === undefined) return;
		ids[at] = mine;
		ids[index] = other;
		void reorder(ids);
	};
	return (
		<>
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				aria-label={`Move ${c.label} up`}
				disabled={saving || index === 0}
				onClick={() => move(-1)}
			>
				Up
			</button>{" "}
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				aria-label={`Move ${c.label} down`}
				disabled={saving || index === all.length - 1}
				onClick={() => move(1)}
			>
				Down
			</button>
		</>
	);
}

function labelsOf(
	c: InferenceCredential,
	all: ReadonlyArray<InferenceCredential>,
): string[] {
	return c.sharesSpendWith
		.map((id) => all.find((x) => x.id === id)?.label)
		.filter((label): label is string => label !== undefined);
}

export function InferenceEntryRow({
	c,
	index,
	all,
	saving,
	actions,
}: {
	c: InferenceCredential;
	index: number;
	all: ReadonlyArray<InferenceCredential>;
	saving: boolean;
	actions: RowActions;
}) {
	return (
		<li
			className="term-set-block"
			data-credential-id={c.id}
			data-kind={c.kind}
			data-testid="credential-row"
		>
			<p className="ss-label">
				{c.kind === "vertex" ? "Vertex (Gemini)" : "Anthropic"} · {`Priority ${index + 1}`}
			</p>
			<NameEditor c={c} saving={saving} patch={actions.patch} />
			<SwitchRow
				checked={c.enabled}
				disabled={saving || (c.unsupportedAuth && !c.enabled)}
				onChange={(next) => {
					if (!saving) void actions.patch(c.id, { enabled: next });
				}}
			>
				Use this credential
			</SwitchRow>
			<MoveButtons
				c={c}
				index={index}
				all={all}
				saving={saving}
				reorder={actions.reorder}
			/>{" "}
			<DeleteControl c={c} saving={saving} remove={actions.remove} />{" "}
			{!c.unsupportedAuth && <TestBlock c={c} disabled={saving} />}
			<p className="term-set-hint" data-testid="credential-bills">
				{billsLine(c)}
			</p>
			<p className="term-set-hint" data-testid="credential-health">
				{healthText(c)}
				{c.health.state === "cooling" && (
					<>
						{" "}
						<button
							type="button"
							className="ss-btn ss-btn--sm"
							disabled={saving}
							onClick={() => void actions.reset(c.id)}
						>
							Try again now
						</button>
					</>
				)}
			</p>
			{c.unsupportedAuth && <Hint>{UNSUPPORTED_AUTH_TEXT}</Hint>}
			{c.legacyShared && <Hint>{LEGACY_SHARED_TEXT}</Hint>}
			{c.kind === "anthropic" ? (
				<AnthropicFields
					c={c}
					others={labelsOf(c, all)}
					saving={saving}
					patch={actions.patch}
				/>
			) : (
				<VertexFields c={c} saving={saving} patch={actions.patch} />
			)}
		</li>
	);
}
