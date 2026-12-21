export const CONDITIONAL_CACHE_MAX = 128;

interface Kept {
	etag: string;
	body: unknown;
}

const kept = new Map<string, Kept>();

export interface ConditionalAnswer {
	status: number;
	ok: boolean;
	body: unknown;
}

export function resetConditionalCache(): void {
	kept.clear();
}

function keep(url: string, entry: Kept): void {
	kept.delete(url);
	kept.set(url, entry);
	if (kept.size > CONDITIONAL_CACHE_MAX) {
		const oldest = kept.keys().next().value;
		if (oldest !== undefined) kept.delete(oldest);
	}
}

export async function getJsonConditional(
	fetchImpl: typeof fetch,
	url: string,
	init: RequestInit & { headers: Record<string, string> },
): Promise<ConditionalAnswer> {
	const before = kept.get(url);
	const headers = before ? { ...init.headers, "If-None-Match": before.etag } : init.headers;
	const res = await fetchImpl(url, { ...init, headers });
	if (res.status === 304) {
		return before
			? { status: 200, ok: true, body: before.body }
			: { status: 304, ok: false, body: null };
	}
	if (!res.ok) {
		kept.delete(url);
		return { status: res.status, ok: false, body: null };
	}
	const body: unknown = await res.json().catch(() => null);
	const etag = res.headers?.get("ETag") ?? "";
	if (etag !== "" && body !== null) keep(url, { etag, body });
	else kept.delete(url);
	return { status: res.status, ok: true, body };
}
