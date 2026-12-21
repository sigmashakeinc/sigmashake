import { useCallback, useEffect, useRef, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";
import { claudeErrorMessage } from "./claudeAccountsClient";

const INFERENCE_URL = "/api/terminal/inference";

export const INFERENCE_CHANGED_EVENT = "ssg:inference-changed";

function inferenceEventTarget(): Window | null {
	return typeof window === "undefined" ? null : window;
}

export function refreshInference(): void {
	inferenceEventTarget()?.dispatchEvent(new Event(INFERENCE_CHANGED_EVENT));
}

export type InferenceProvider =
	| "subscription"
	| "api_key"
	| "hosted"
	| "hybrid";

export type ApiBackend = "anthropic";

export type VertexRegion = "global" | "us" | "eu";

export type VertexAuth = "adc" | "service_account" | "api_key";

export type VertexModel =
	| "gemini-4-neon"
	| "gemini-4-argon"
	| "gemini-4-hydrogen"
	| "gemini-4-carbon";

export const VERTEX_MODELS: ReadonlyArray<{ id: VertexModel; label: string }> = [
	{ id: "gemini-4-neon", label: "Gemini 4 Neon" },
	{ id: "gemini-4-argon", label: "Gemini 4 Argon" },
	{ id: "gemini-4-hydrogen", label: "Gemini 4 Hydrogen" },
	{ id: "gemini-4-carbon", label: "Gemini 4 Carbon" },
];

export const VERTEX_REGIONS: ReadonlyArray<{ id: VertexRegion; label: string }> = [
	{ id: "global", label: "Global" },
	{ id: "us", label: "US multi-region" },
	{ id: "eu", label: "EU multi-region" },
];

export const VERTEX_AUTHS: ReadonlyArray<{ id: VertexAuth; label: string }> = [
	{ id: "adc", label: "gcloud login (Application Default Credentials)" },
	{ id: "service_account", label: "Service-account key file" },
	{ id: "api_key", label: "Google API key (not supported for Claude)" },
];

export const VERTEX_NEW_AUTHS: ReadonlyArray<{ id: VertexAuth; label: string }> =
	VERTEX_AUTHS.filter((a) => a.id !== "api_key");

export type ApiLimitKind = "credit_low" | "spend_limit";

export interface ApiLimitEvent {
	at: number;
	kind: ApiLimitKind;
}

export type InferenceSpendStatus =
	| "ok"
	| "no_admin_key"
	| "unauthorized"
	| "unavailable"
	| "error";

export interface InferenceSpend {
	monthSpendMicros: number;
	monthStart: string;
	fetchedAt: string;
	status: InferenceSpendStatus;
	error: string;
	stale: boolean;
}

export type CredentialKind = "anthropic" | "vertex";

export type CredentialHealthState = "ok" | "cooling" | "disabled" | "not_ready";

export interface CredentialHealth {
	state: CredentialHealthState;
	kind: string;
	until: string;
	lastRefusalAt: string;
}

export interface InferenceCredential {
	id: string;
	kind: CredentialKind;
	label: string;
	enabled: boolean;
	order: number;
	legacyShared: boolean;
	unsupportedAuth: boolean;
	health: CredentialHealth;
	apiKeySet: boolean;
	apiKeyLast4: string;
	adminKeySet: boolean;
	adminKeyLast4: string;
	budgetMonthlyMicros: number;
	spend: InferenceSpend | null;
	overBudget: boolean;
	budgetBlocks: boolean;
	sharesSpendWith: string[];
	vertexProjectId: string;
	vertexRegion: VertexRegion;
	vertexAuth: VertexAuth;
	vertexCredentialsPath: string;
	vertexModel: VertexModel;
}

export interface CredentialCreate {
	kind: CredentialKind;
	label: string;
	enabled?: boolean;
	api_key?: string;
	admin_key?: string;
	budget_monthly_micros?: number;
	vertex_project_id?: string;
	vertex_region?: VertexRegion;
	vertex_auth?: VertexAuth;
	vertex_credentials_path?: string;
	vertex_model?: VertexModel;
}

export interface CredentialPatch {
	label?: string;
	enabled?: boolean;
	api_key?: string;
	admin_key?: string;
	budget_monthly_micros?: number;
	vertex_project_id?: string;
	vertex_region?: VertexRegion;
	vertex_auth?: VertexAuth;
	vertex_credentials_path?: string;
	vertex_model?: VertexModel;
}

export interface InferenceState {
	provider: InferenceProvider;
	apiBackend: ApiBackend;
	vertexProjectId: string;
	vertexRegion: VertexRegion;
	vertexAuth: VertexAuth;
	vertexCredentialsPath: string;
	vertexApiKeySet: boolean;
	vertexApiKeyLast4: string;
	vertexModel: VertexModel;
	apiKeySet: boolean;
	apiKeyLast4: string;
	apiUsageEnabled: boolean;
	apiFallbackOnLimits?: boolean | undefined;
	apiLimit: ApiLimitEvent | null;
	hosted: {
		enabled: boolean;
		balanceMicros: number;
		monthSpendMicros: number;
		monthlyCapMicros: number;
		error: string;
	};
	adminKeySet: boolean;
	adminKeyLast4: string;
	budgetMonthlyMicros: number;
	spend: InferenceSpend | null;
	overBudget: boolean;
	budgetBlocks: boolean;
	credentials?: InferenceCredential[] | undefined;
}

export interface InferenceUpdate {
	provider?: InferenceProvider;
	api_backend?: ApiBackend;
	vertex_project_id?: string;
	vertex_region?: VertexRegion;
	vertex_auth?: VertexAuth;
	vertex_credentials_path?: string;
	vertex_api_key?: string;
	vertex_model?: VertexModel;
	api_key?: string;
	api_usage_enabled?: boolean;
	api_fallback_on_limits?: boolean;
	admin_key?: string;
	budget_monthly_micros?: number;
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null;
}

function num(value: unknown): number {
	return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function str(value: unknown): string {
	return typeof value === "string" ? value : "";
}

function parseApiLimit(value: unknown): ApiLimitEvent | null {
	if (!isRecord(value)) return null;
	const at = value["at"];
	const kind = value["kind"];
	if (typeof at !== "number" || !Number.isFinite(at)) return null;
	if (kind !== "credit_low" && kind !== "spend_limit") return null;
	return { at, kind };
}

function isProvider(value: unknown): value is InferenceProvider {
	return (
		value === "subscription" ||
		value === "api_key" ||
		value === "hosted" ||
		value === "hybrid"
	);
}

function oneOf<T extends string>(
	value: unknown,
	allowed: ReadonlyArray<{ id: T }>,
	fallback: T,
): T {
	const hit = allowed.find((item) => item.id === value);
	return hit === undefined ? fallback : hit.id;
}

const SPEND_STATUSES: ReadonlyArray<string> = [
	"ok",
	"no_admin_key",
	"unauthorized",
	"unavailable",
	"error",
];

function isSpendStatus(value: unknown): value is InferenceSpendStatus {
	return typeof value === "string" && SPEND_STATUSES.includes(value);
}

function parseSpend(value: unknown): InferenceSpend | null {
	if (!isRecord(value)) return null;
	const rawStatus = value["status"];
	const status: InferenceSpendStatus = isSpendStatus(rawStatus)
		? rawStatus
		: "error";
	return {
		monthSpendMicros: num(value["month_spend_micros"]),
		monthStart: str(value["month_start"]),
		fetchedAt: str(value["fetched_at"]),
		status,
		error: str(value["error"]),
		stale: value["stale"] === true,
	};
}

const HEALTH_STATES: ReadonlyArray<string> = [
	"ok",
	"cooling",
	"disabled",
	"not_ready",
];

function parseHealth(value: unknown): CredentialHealth {
	const raw = isRecord(value) ? value : {};
	const state = raw["state"];
	return {
		state:
			typeof state === "string" && HEALTH_STATES.includes(state)
				? (state as CredentialHealthState)
				: "not_ready",
		kind: str(raw["kind"]),
		until: str(raw["until"]),
		lastRefusalAt: str(raw["last_refusal_at"]),
	};
}

function strings(value: unknown): string[] {
	return Array.isArray(value)
		? value.filter((v): v is string => typeof v === "string")
		: [];
}

function parseCredential(value: unknown): InferenceCredential | null {
	if (!isRecord(value)) return null;
	const id = value["id"];
	const kind = value["kind"];
	if (typeof id !== "string" || id === "") return null;
	if (kind !== "anthropic" && kind !== "vertex") return null;
	return {
		id,
		kind,
		label: str(value["label"]),
		enabled: value["enabled"] === true,
		order: num(value["order"]),
		legacyShared: value["legacy_shared"] === true,
		unsupportedAuth: value["unsupported_auth"] === true,
		health: parseHealth(value["health"]),
		apiKeySet: value["api_key_set"] === true,
		apiKeyLast4: str(value["api_key_last4"]),
		adminKeySet: value["admin_key_set"] === true,
		adminKeyLast4: str(value["admin_key_last4"]),
		budgetMonthlyMicros: num(value["budget_monthly_micros"]),
		spend: parseSpend(value["spend"]),
		overBudget: value["over_budget"] === true,
		budgetBlocks: value["budget_blocks"] === true,
		sharesSpendWith: strings(value["shares_spend_with"]),
		vertexProjectId: str(value["vertex_project_id"]),
		vertexRegion: oneOf(value["vertex_region"], VERTEX_REGIONS, "global"),
		vertexAuth: oneOf(value["vertex_auth"], VERTEX_AUTHS, "adc"),
		vertexCredentialsPath: str(value["vertex_credentials_path"]),
		vertexModel: oneOf(
			value["vertex_model"],
			VERTEX_MODELS,
			"gemini-4-neon",
		),
	};
}

function parseCredentials(value: unknown): InferenceCredential[] | undefined {
	if (!Array.isArray(value)) return undefined;
	return value
		.map(parseCredential)
		.filter((c): c is InferenceCredential => c !== null);
}

export function parseInference(value: unknown): InferenceState | null {
	if (!isRecord(value) || !isProvider(value["provider"])) return null;
	const hosted = value["hosted"];
	if (!isRecord(hosted) || typeof hosted["enabled"] !== "boolean") return null;
	const credentials = parseCredentials(value["credentials"]);
	return {
		...(credentials === undefined ? {} : { credentials }),
		provider: value["provider"],
		apiBackend: "anthropic",
		vertexProjectId: str(value["vertex_project_id"]),
		vertexRegion: oneOf(value["vertex_region"], VERTEX_REGIONS, "global"),
		vertexAuth: oneOf(value["vertex_auth"], VERTEX_AUTHS, "adc"),
		vertexCredentialsPath: str(value["vertex_credentials_path"]),
		vertexApiKeySet: value["vertex_api_key_set"] === true,
		vertexApiKeyLast4: str(value["vertex_api_key_last4"]),
		vertexModel: oneOf(
			value["vertex_model"],
			VERTEX_MODELS,
			"gemini-4-neon",
		),
		apiKeySet: value["api_key_set"] === true,
		apiKeyLast4: str(value["api_key_last4"]),
		apiUsageEnabled: value["api_usage_enabled"] !== false,
		apiFallbackOnLimits: value["api_fallback_on_limits"] !== false,
		apiLimit: parseApiLimit(value["api_limit"]),
		hosted: {
			enabled: hosted["enabled"],
			balanceMicros: num(hosted["balance_micros"]),
			monthSpendMicros: num(hosted["month_spend_micros"]),
			monthlyCapMicros: num(hosted["monthly_cap_micros"]),
			error: str(hosted["error"]),
		},
		adminKeySet: value["admin_key_set"] === true,
		adminKeyLast4: str(value["admin_key_last4"]),
		budgetMonthlyMicros: num(value["budget_monthly_micros"]),
		spend: parseSpend(value["spend"]),
		overBudget: value["over_budget"] === true,
		budgetBlocks: value["budget_blocks"] === true,
	};
}

function isDefined(v: unknown): v is unknown {
	return v !== undefined;
}

function asState(result: ApiResult<unknown>): ApiResult<InferenceState> {
	if (result.kind !== "success") return result;
	const parsed = parseInference(result.data);
	if (parsed === null)
		return { kind: "protocol", data: null, status: result.status };
	return { kind: "success", data: parsed, status: result.status };
}

async function request(init: RequestInit): Promise<ApiResult<InferenceState>> {
	const result = await fetchApiResult<unknown>(
		INFERENCE_URL,
		{ ...init, headers: { ...csrfHeaders(), ...(init.headers ?? {}) } },
		isDefined,
	);
	return asState(result);
}

const JSON_HEADERS = { "content-type": "application/json" };

export function fetchInference(
	signal?: AbortSignal,
): Promise<ApiResult<InferenceState>> {
	return request(signal === undefined ? {} : { signal });
}

export function saveInference(
	update: InferenceUpdate,
): Promise<ApiResult<InferenceState>> {
	return request({
		method: "PUT",
		headers: { "content-type": "application/json" },
		body: JSON.stringify(update),
	});
}

export function requestCreateCredential(
	body: CredentialCreate,
): Promise<ApiResult<InferenceState>> {
	const init: RequestInit = {
		method: "POST",
		headers: { ...csrfHeaders(), ...JSON_HEADERS },
		body: JSON.stringify(body),
	};
	return fetchApiResult<unknown>(
		"/api/terminal/inference/credentials",
		init,
		isDefined,
	).then(asState);
}

export function requestPatchCredential(
	id: string,
	body: CredentialPatch,
): Promise<ApiResult<InferenceState>> {
	const url = `/api/terminal/inference/credentials/${encodeURIComponent(id)}`;
	const init: RequestInit = {
		method: "PATCH",
		headers: { ...csrfHeaders(), ...JSON_HEADERS },
		body: JSON.stringify(body),
	};
	return fetchApiResult<unknown>(url, init, isDefined).then(asState);
}

export function requestDeleteCredential(
	id: string,
): Promise<ApiResult<InferenceState>> {
	const url = `/api/terminal/inference/credentials/${encodeURIComponent(id)}`;
	const init: RequestInit = {
		method: "DELETE",
		headers: { ...csrfHeaders() },
	};
	return fetchApiResult<unknown>(url, init, isDefined).then(asState);
}

export function requestReorderCredentials(
	ids: ReadonlyArray<string>,
): Promise<ApiResult<InferenceState>> {
	const init: RequestInit = {
		method: "PUT",
		headers: { ...csrfHeaders(), ...JSON_HEADERS },
		body: JSON.stringify({ ids }),
	};
	return fetchApiResult<unknown>(
		"/api/terminal/inference/credentials/order",
		init,
		isDefined,
	).then(asState);
}

export function requestResetCredentialHealth(
	id: string,
): Promise<ApiResult<InferenceState>> {
	const url = `/api/terminal/inference/credentials/${encodeURIComponent(id)}/reset-health`;
	const init: RequestInit = {
		method: "POST",
		headers: { ...csrfHeaders() },
	};
	return fetchApiResult<unknown>(url, init, isDefined).then(asState);
}

export interface VertexTestResult {
	ok: boolean;
	status: number;
	model: string;
	region: string;
	auth: string;
	errorCode: string;
	message: string;
	inputTokens: number | null;
	outputTokens: number | null;
}

const VERTEX_TEST_URL = "/api/terminal/inference/vertex-test";
const VERTEX_TEST_TIMEOUT_MS = 30_000;

function tokenCount(usage: unknown, key: string): number | null {
	if (!isRecord(usage)) return null;
	const v = usage[key];
	return typeof v === "number" && Number.isFinite(v) ? v : null;
}

function failedVertexTest(message: string, status = 0): VertexTestResult {
	return {
		ok: false,
		status,
		model: "",
		region: "",
		auth: "",
		errorCode: "",
		message,
		inputTokens: null,
		outputTokens: null,
	};
}

export function parseVertexTest(value: unknown): VertexTestResult | null {
	if (!isRecord(value) || typeof value["ok"] !== "boolean") return null;
	const usage = value["usage"];
	return {
		ok: value["ok"],
		status: num(value["status"]),
		model: str(value["model"]),
		region: str(value["region"]),
		auth: str(value["auth"]),
		errorCode: str(value["error_code"]),
		message: str(value["message"]),
		inputTokens: tokenCount(usage, "input_tokens"),
		outputTokens: tokenCount(usage, "output_tokens"),
	};
}

const UNREACHABLE_TEST_MESSAGE =
	"Could not reach the daemon. Check your connection and try again.";

export async function testVertexConnection(): Promise<VertexTestResult> {
	let resp: Response;
	try {
		resp = await fetch(VERTEX_TEST_URL, {
			method: "POST",
			headers: { ...csrfHeaders() },
			signal: AbortSignal.timeout(VERTEX_TEST_TIMEOUT_MS),
		});
	} catch {
		return failedVertexTest(UNREACHABLE_TEST_MESSAGE);
	}
	return readTestResponse(resp);
}

export type CredentialTestResult = VertexTestResult;

export async function testCredential(
	id: string,
): Promise<CredentialTestResult> {
	const url = `/api/terminal/inference/credentials/${encodeURIComponent(id)}/test`;
	let resp: Response;
	try {
		resp = await fetch(url, {
			method: "POST",
			headers: { ...csrfHeaders() },
			signal: AbortSignal.timeout(VERTEX_TEST_TIMEOUT_MS),
		});
	} catch {
		return failedVertexTest(UNREACHABLE_TEST_MESSAGE);
	}
	return readTestResponse(resp);
}

async function readTestResponse(resp: Response): Promise<VertexTestResult> {
	let body: unknown = null;
	try {
		body = await resp.json();
	} catch {
		body = null;
	}
	const parsed = parseVertexTest(body);
	if (parsed !== null) {
		if (parsed.ok || !isRecord(body)) return parsed;
		return {
			...parsed,
			status: parsed.status === 0 ? resp.status : parsed.status,
			errorCode: parsed.errorCode !== "" ? parsed.errorCode : str(body["code"]),
			message: parsed.message !== "" ? parsed.message : str(body["error"]),
		};
	}
	const message = isRecord(body) ? str(body["error"]) : "";
	return failedVertexTest(
		message !== ""
			? message
			: `The daemon rejected the test (HTTP ${resp.status}).`,
		resp.status,
	);
}

const VERTEX_CODE_MESSAGES: Record<string, string> = {
	bad_api_backend:
		"Claude uses the Anthropic API or your Claude plan. Vertex AI serves only Gemini panes.",
	bad_vertex_project:
		"The Google Cloud project id is not valid: use 6 to 30 lowercase letters, digits or hyphens, starting with a letter.",
	bad_vertex_region: "The Vertex region must be global, us or eu.",
	bad_vertex_auth: "Pick gcloud login, a service-account key file or an API key as the Vertex sign-in.",
	bad_vertex_credentials_path:
		"The service-account key file path must be an absolute path on this machine.",
	bad_vertex_model: "Pick one of the listed Gemini models for Vertex AI.",
	google_quota:
		"Google has no quota for this Gemini model in this project. Try another Gemini model.",
	no_vertex_credential: "Add a Vertex AI (Gemini) entry and turn it on first.",
	bad_vertex_api_key: "The Vertex API key is not valid: it must be one token with no spaces.",
	bad_label:
		"Give the credential a name of 1 to 40 characters with no control characters.",
	bad_credential_kind:
		"Pick Anthropic API key or Vertex AI (Gemini) as the credential type.",
	credential_not_found:
		"That credential no longer exists. Reload the settings and try again.",
	credential_limit:
		"You can store at most 16 paid credentials. Delete one first.",
	duplicate_key: "Another credential already uses that API key.",
	vertex_api_key_unsupported:
		"Google API keys are not supported for Vertex in SS Terminal. Use gcloud sign-in (ADC) or a service-account key file.",
	bad_credential_order:
		"The new order must list every credential exactly once. Reload the settings and try again.",
	credential_write_failed:
		"The daemon could not save the credentials. Check the disk and try again.",
};

export function inferenceSaveErrorMessage(
	result: Exclude<ApiResult<InferenceState>, { kind: "success" }>,
): string {
	if (result.kind === "http") {
		const known =
			result.code === undefined ? undefined : VERTEX_CODE_MESSAGES[result.code];
		if (known !== undefined) return known;
		if (result.message !== undefined && result.message !== "") {
			return result.message;
		}
	}
	return claudeErrorMessage(result);
}

export interface InferenceHook {
	data: InferenceState | null;
	loading: boolean;
	saving: boolean;
	error: string | null;
	save: (update: InferenceUpdate) => Promise<boolean>;
	createCredential: (body: CredentialCreate) => Promise<boolean>;
	patchCredential: (id: string, body: CredentialPatch) => Promise<boolean>;
	deleteCredential: (id: string) => Promise<boolean>;
	reorderCredentials: (ids: ReadonlyArray<string>) => Promise<boolean>;
	resetCredentialHealth: (id: string) => Promise<boolean>;
}

export function useInference(): InferenceHook {
	const [data, setData] = useState<InferenceState | null>(null);
	const [loading, setLoading] = useState(true);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const busy = useRef(false);

	useEffect(() => {
		const controller = new AbortController();
		const apply = (result: ApiResult<InferenceState>): void => {
			if (controller.signal.aborted) return;
			if (result.kind === "success") setData(result.data);
			else setError(claudeErrorMessage(result));
			setLoading(false);
		};
		void fetchInference(controller.signal).then(apply);
		const refetch = (): void => {
			void fetchInference().then(apply);
		};
		const target = inferenceEventTarget();
		target?.addEventListener(INFERENCE_CHANGED_EVENT, refetch);
		return () => {
			controller.abort();
			target?.removeEventListener(INFERENCE_CHANGED_EVENT, refetch);
		};
	}, []);

	const run = useCallback(
		async (op: () => Promise<ApiResult<InferenceState>>): Promise<boolean> => {
			if (busy.current) return false;
			busy.current = true;
			setSaving(true);
			setError(null);
			const result = await op();
			if (result.kind === "success") {
				setData(result.data);
				inferenceEventTarget()?.dispatchEvent(new Event(INFERENCE_CHANGED_EVENT));
			} else setError(inferenceSaveErrorMessage(result));
			busy.current = false;
			setSaving(false);
			return result.kind === "success";
		},
		[],
	);

	const save = useCallback(
		(update: InferenceUpdate) => run(() => saveInference(update)),
		[run],
	);
	const createCredential = useCallback(
		(body: CredentialCreate) => run(() => requestCreateCredential(body)),
		[run],
	);
	const patchCredential = useCallback(
		(id: string, body: CredentialPatch) =>
			run(() => requestPatchCredential(id, body)),
		[run],
	);
	const deleteCredential = useCallback(
		(id: string) => run(() => requestDeleteCredential(id)),
		[run],
	);
	const reorderCredentials = useCallback(
		(ids: ReadonlyArray<string>) => run(() => requestReorderCredentials(ids)),
		[run],
	);
	const resetCredentialHealth = useCallback(
		(id: string) => run(() => requestResetCredentialHealth(id)),
		[run],
	);

	return {
		data,
		loading,
		saving,
		error,
		save,
		createCredential,
		patchCredential,
		deleteCredential,
		reorderCredentials,
		resetCredentialHealth,
	};
}
