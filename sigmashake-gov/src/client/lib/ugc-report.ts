import { csrfHeaders } from "./csrf";
import { assertCallAllowed } from "./whoami";

export type ReportTargetKind = "ruleset" | "plugin";

export interface ReportReason {
	value: string;
	label: string;
}

export const REPORT_REASONS: readonly ReportReason[] = [
	{ value: "malicious_or_unsafe", label: "Malicious or unsafe" },
	{ value: "illegal_or_infringing", label: "Illegal or infringing" },
	{ value: "abusive_or_misleading", label: "Abusive or misleading" },
	{ value: "impersonation", label: "Impersonation" },
	{ value: "other", label: "Other" },
];

export const REPORT_ENDPOINT = "/api/support/feedback";

export const REPORT_SUBJECT_MAX = 200;

export const REPORT_EMAIL_MAX = 254;

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/;

export function isValidReportEmail(s: string): boolean {
	const v = s.trim();
	return v.length <= REPORT_EMAIL_MAX && EMAIL_RE.test(v);
}

export interface ReportArgs {
	kind: ReportTargetKind;
	id: string;
	name: string;
	version?: string | undefined;
	author?: string | undefined;
	reason: string;
	details?: string | undefined;
	contactEmail: string;
	route: string;
}

export interface ReportResult {
	ok: boolean;
	ticket_id?: string;
	error?: string;
}

function reasonLabel(value: string): string {
	return REPORT_REASONS.find((r) => r.value === value)?.label ?? value;
}

function cut(s: string, n: number): string {
	const chars = Array.from(s);
	return chars.length <= n ? s : chars.slice(0, n).join("");
}

export function buildReportForm(args: ReportArgs): FormData {
	const subject = cut(
		`Report Hub ${args.kind}: ${args.name}`.trim(),
		REPORT_SUBJECT_MAX,
	);
	const lines = [
		`Reason: ${reasonLabel(args.reason)}`,
		`Listing kind: ${args.kind}`,
		`Listing id: ${args.id}`,
		`Version: ${args.version?.trim() || "unknown"}`,
		`Author: ${args.author?.trim() || "unknown"}`,
	];
	const details = args.details?.trim();
	if (details) lines.push("", `Details: ${details}`);
	const form = new FormData();
	form.append("category", "issue");
	form.append("severity", "p3");
	form.append("subject", subject);
	form.append("description", lines.join("\n"));
	form.append("contact_email", args.contactEmail.trim());
	form.append("route", args.route);
	return form;
}

interface ReplyBody {
	ok?: boolean;
	ticket_id?: string;
	error?: string;
	message?: string;
}

async function readReplyBody(res: Response): Promise<ReplyBody | null> {
	try {
		return (await res.json()) as ReplyBody;
	} catch {
		return null;
	}
}

function resultFromReply(res: Response, body: ReplyBody | null): ReportResult {
	if (!res.ok || body?.ok === false) {
		return {
			ok: false,
			error: body?.error ?? body?.message ?? `Request failed (${res.status}).`,
		};
	}
	return body?.ticket_id
		? { ok: true, ticket_id: body.ticket_id }
		: { ok: true };
}

export async function submitListingReport(
	args: ReportArgs,
	fetchImpl: typeof fetch = fetch,
): Promise<ReportResult> {
	if (!isValidReportEmail(args.contactEmail)) {
		return { ok: false, error: "Enter a valid contact email." };
	}
	try {
		assertCallAllowed("POST", REPORT_ENDPOINT);
		const res = await fetchImpl(REPORT_ENDPOINT, {
			method: "POST",
			headers: csrfHeaders(),
			body: buildReportForm(args),
		});
		return resultFromReply(res, await readReplyBody(res));
	} catch (err) {
		return {
			ok: false,
			error: err instanceof Error ? err.message : "Network error",
		};
	}
}
