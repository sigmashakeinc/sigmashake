import { parseThread, type ThreadReply } from "./thread-model";
import { after } from "../../lib/timers";

const INBOX_URL = "/api/rules/inbox";

export const THREAD_FETCH_TIMEOUT_MS = 15_000;

export const THREAD_CACHE_MAX = 64;

const cache = new Map<string, ThreadReply>();

export function threadKeyOf(id: string, sha: string, count: number): string {
	return `${id}:${sha}:${count}`;
}

export function threadCacheGet(key: string): ThreadReply | undefined {
	const hit = cache.get(key);
	if (hit === undefined) return undefined;
	cache.delete(key);
	cache.set(key, hit);
	return hit;
}

export function threadCacheSet(key: string, reply: ThreadReply): void {
	cache.delete(key);
	cache.set(key, reply);
	while (cache.size > THREAD_CACHE_MAX) {
		const oldest = cache.keys().next();
		if (oldest.done === true) break;
		cache.delete(oldest.value);
	}
}

export function clearThreadCache(): void {
	cache.clear();
}

export type ThreadFetchResult = { ok: true; reply: ThreadReply } | { ok: false; message: string };

function failureText(status: number): string {
	if (status === 404) return "This thread is not available. The rule may have left the inbox.";
	if (status === 401 || status === 403) return "You cannot read this thread. Check your sign-in and your role.";
	return `The thread did not load (HTTP ${status}).`;
}

export async function fetchThread(id: string, signal: AbortSignal): Promise<ThreadFetchResult> {
	const timer = new AbortController();
	const stop = (): void => timer.abort();
	signal.addEventListener("abort", stop, { once: true });
	const cancelTimeout = after(THREAD_FETCH_TIMEOUT_MS, stop);
	try {
		const res = await fetch(`${INBOX_URL}/${encodeURIComponent(id)}/thread`, {
			headers: { Accept: "application/json" },
			signal: timer.signal,
		});
		if (!res.ok) return { ok: false, message: failureText(res.status) };
		const reply = parseThread(await res.json().catch(() => null));
		if (reply === null) return { ok: false, message: "The thread answer was not readable." };
		return { ok: true, reply };
	} catch {
		return { ok: false, message: "The thread did not load. Check the connection and try again." };
	} finally {
		cancelTimeout();
		signal.removeEventListener("abort", stop);
	}
}
