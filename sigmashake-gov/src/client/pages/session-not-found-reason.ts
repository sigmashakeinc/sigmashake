export const MALFORMED_SESSION_REASON =
	"This session's data is missing or malformed — it may have been pruned since the link was created.";

export function deriveSessionErrorReason(error: string): string {
	return error.includes("404")
		? "No audit entries found for this session. It may have been pruned, or the URL is malformed."
		: `Failed to load session: ${error}`;
}
