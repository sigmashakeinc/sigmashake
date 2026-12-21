export function resolveCssColor(value: string, fallback: string): string {
	const match = /^var\((--[\w-]+)\)$/.exec(value.trim());
	if (!match) return value;
	if (typeof document === "undefined" || !document.documentElement) {
		return fallback;
	}
	if (typeof getComputedStyle !== "function") return fallback;
	try {
		const resolved = getComputedStyle(document.documentElement)
			.getPropertyValue(match[1]!)
			.trim();
		return resolved || fallback;
	} catch {
		return fallback;
	}
}
