export function viewDefines(
	env: Record<string, string | undefined>,
): Record<string, string> {
	return env.MAS_BUILD === "1" ? { __SSG_MAS_BUNDLE__: "true" } : {};
}
