import { sanitize } from "./untrusted-text";

export interface ReadFields {
	read: boolean;
	readAt: string;
	createdAt: string;
	author: string;
}

const AUTHOR_MAX = 80;
const STAMP_MAX = 64;

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function stampOf(value: unknown): string {
	if (typeof value === "string") return value.slice(0, STAMP_MAX);
	if (typeof value === "number" && Number.isFinite(value) && value > 0) return new Date(value).toISOString();
	return "";
}

function authorOf(value: unknown): string {
	return typeof value === "string" ? sanitize(value.slice(0, AUTHOR_MAX)) : "";
}

export function parseReadFields(value: Record<string, unknown>): ReadFields {
	return {
		read: value["read"] === true,
		readAt: typeof value["readAt"] === "string" ? value["readAt"].slice(0, STAMP_MAX) : "",
		createdAt: stampOf(value["createdAt"]),
		author: authorOf(value["author"]),
	};
}

export function parseUnreadCount(body: unknown): number | null {
	if (!isRecord(body)) return null;
	const unread = body["unread"];
	return typeof unread === "number" && Number.isSafeInteger(unread) && unread >= 0 ? unread : null;
}

export function readSignature(fields: ReadFields): string {
	return [fields.read, fields.readAt, fields.createdAt, fields.author].join("\u0005");
}
