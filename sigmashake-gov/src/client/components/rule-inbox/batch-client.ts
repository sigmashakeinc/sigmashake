import { csrfHeaders } from "../../lib/csrf";
import { callRefusal } from "../../lib/whoami";
import { type BatchReply, parseBatchReply } from "./triage-model";

export interface BatchCall {
	status: number;
	body: unknown;
	reply: BatchReply | null;
}

export async function callBatch(url: string, payload: unknown): Promise<BatchCall | null> {
	const refusal = callRefusal("POST", url);
	if (refusal !== null) return { status: 403, body: { error: refusal }, reply: null };
	let res: Response;
	try {
		res = await fetch(url, {
			method: "POST",
			headers: { Accept: "application/json", "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify(payload),
		});
	} catch {
		return null;
	}
	const body: unknown = await res.json().catch(() => null);
	return { status: res.status, body, reply: parseBatchReply(body) };
}
