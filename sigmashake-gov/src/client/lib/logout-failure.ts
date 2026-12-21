export const LOGOUT_UNREACHABLE =
	"Sign out failed. The daemon did not answer. Credentials were not cleared.";

export async function logoutFailureText(res: Response): Promise<string> {
	const body = (await res.json().catch(() => null)) as {
		error?: unknown;
	} | null;
	const detail = typeof body?.error === "string" ? body.error.trim() : "";
	if (detail !== "") return `Sign out failed. ${detail}`;
	return `Sign out failed (HTTP ${res.status}). Credentials were not cleared.`;
}
