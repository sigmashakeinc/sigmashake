import { csrfHeaders } from "./csrf";
import {
	type RedactOutcome,
	readRedactOutcome,
	readSnapshot,
	type SecretsSnapshot,
} from "./secrets-model";
import { callRefusal } from "./whoami";

export const REPORT_PATH = "/api/scan/report";
export const RUN_PATH = "/api/scan/run";
export const REDACT_PATH = "/api/scan/redact";

export type SecretsFailure =
	| { kind: "refused"; code: string; message: string }
	| { kind: "error"; message: string };

export type SecretsResult<T> =
	| { ok: true; value: T }
	| { ok: false; failure: SecretsFailure };

type FetchFn = typeof fetch;

const CODE_TEXT: Readonly<Record<string, string>> = {
	human_required:
		"Only a person at the dashboard can remove secrets. An agent or the command line cannot use this button.",
	scan_running: "A scan or a redact is running now. Try again when it ends.",
	no_report: "There is no scan result yet. Run a scan first.",
	confirm_required: "Confirm the action to continue.",
	role_denied: "Your role cannot do this.",
};

function codeOf(body: unknown): string {
	if (typeof body !== "object" || body === null) return "";
	const code =
		(body as Record<string, unknown>)["code"] ??
		(body as Record<string, unknown>)["error"];
	return typeof code === "string" ? code : "";
}

export function failureOf(status: number, body: unknown): SecretsFailure {
	const code = codeOf(body);
	const text = CODE_TEXT[code];
	if (text !== undefined) return { kind: "refused", code, message: text };
	return { kind: "error", message: `The request failed (HTTP ${status}).` };
}

async function readBody(res: Response): Promise<unknown> {
	try {
		return JSON.parse(await res.text()) as unknown;
	} catch {
		return null;
	}
}

const NETWORK_FAILURE: SecretsFailure = {
	kind: "error",
	message: "The daemon did not answer. Check that ssg is running.",
};

export async function loadSecretsReport(
	signal?: AbortSignal,
	fetchFn: FetchFn = fetch,
): Promise<SecretsResult<SecretsSnapshot>> {
	let res: Response;
	try {
		res = await fetchFn(REPORT_PATH, signal ? { signal } : undefined);
	} catch (e) {
		if (signal?.aborted) throw e;
		return { ok: false, failure: NETWORK_FAILURE };
	}
	const body = await readBody(res);
	if (!res.ok) return { ok: false, failure: failureOf(res.status, body) };
	const snapshot = readSnapshot(body);
	if (snapshot === null) {
		return {
			ok: false,
			failure: {
				kind: "error",
				message: "The daemon sent an answer that this page cannot read.",
			},
		};
	}
	return { ok: true, value: snapshot };
}

async function post(
	path: string,
	payload: unknown,
	fetchFn: FetchFn,
): Promise<SecretsResult<unknown>> {
	const reason = callRefusal("POST", path);
	if (reason !== null)
		return {
			ok: false,
			failure: { kind: "refused", code: "role_denied", message: reason },
		};
	let res: Response;
	try {
		res = await fetchFn(path, {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify(payload),
		});
	} catch {
		return { ok: false, failure: NETWORK_FAILURE };
	}
	const body = await readBody(res);
	if (!res.ok) return { ok: false, failure: failureOf(res.status, body) };
	return { ok: true, value: body };
}

export async function startScan(
	fetchFn: FetchFn = fetch,
): Promise<SecretsResult<true>> {
	const r = await post(RUN_PATH, {}, fetchFn);
	return r.ok ? { ok: true, value: true } : r;
}

export async function redactSecrets(
	dryRun: boolean,
	fetchFn: FetchFn = fetch,
): Promise<SecretsResult<RedactOutcome>> {
	const r = await post(
		REDACT_PATH,
		dryRun ? { confirm: true, dryRun: true } : { confirm: true },
		fetchFn,
	);
	if (!r.ok) return r;
	const outcome = readRedactOutcome(r.value);
	if (outcome === null) {
		return {
			ok: false,
			failure: {
				kind: "error",
				message: "The daemon sent an answer that this page cannot read.",
			},
		};
	}
	return { ok: true, value: { ...outcome, dryRun } };
}
