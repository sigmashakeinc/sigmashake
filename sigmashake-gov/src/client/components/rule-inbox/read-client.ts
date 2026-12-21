import { csrfHeaders } from "../../lib/csrf";
import { callRefusal } from "../../lib/whoami";
import { parseUnreadCount } from "./read-model";

const INBOX = "/api/rules/inbox";

export interface ReadReply {
	ok: boolean;
	unread: number | null;
}

const FAILED: ReadReply = { ok: false, unread: null };

export function readUrl(id: string, read: boolean): string {
	return `${INBOX}/${encodeURIComponent(id)}/${read ? "read" : "unread"}`;
}

export const BATCH_READ_URL = `${INBOX}/batch/read`;

async function post(url: string, payload: unknown): Promise<ReadReply> {
	if (callRefusal("POST", url, { background: true }) !== null) return FAILED;
	try {
		const res = await fetch(url, {
			method: "POST",
			headers: { Accept: "application/json", "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify(payload),
		});
		if (!res.ok) return FAILED;
		const body: unknown = await res.json().catch(() => null);
		return { ok: true, unread: parseUnreadCount(body) };
	} catch {
		return FAILED;
	}
}

export function setRead(id: string, read: boolean): Promise<ReadReply> {
	return post(readUrl(id, read), {});
}

export function setAllRead(ids: readonly string[]): Promise<ReadReply> {
	return post(BATCH_READ_URL, { ids });
}
