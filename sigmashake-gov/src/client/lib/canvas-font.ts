const MONO_STACK = 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace';

const CODE_FONT_ROLE = "--ss-font-code";

let cachedFamily: string | null = null;

function readCodeFamily(): string {
	if (typeof document === "undefined" || !document.documentElement) {
		return MONO_STACK;
	}
	if (typeof getComputedStyle !== "function") return MONO_STACK;
	try {
		const value = getComputedStyle(document.documentElement)
			.getPropertyValue(CODE_FONT_ROLE)
			.trim();
		return value || MONO_STACK;
	} catch {
		return MONO_STACK;
	}
}

export function resolveCodeFamily(): string {
	if (cachedFamily === null) cachedFamily = readCodeFamily();
	return cachedFamily;
}

export function refreshCodeFamily(): boolean {
	const before = cachedFamily;
	cachedFamily = readCodeFamily();
	return before !== cachedFamily;
}

export function monoFont(px: number, weight?: "bold"): string {
	const size = `${px}px ${resolveCodeFamily()}`;
	return weight === undefined ? size : `${weight} ${size}`;
}
