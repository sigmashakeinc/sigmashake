interface KeyLike {
	key: string;
	altKey: boolean;
	ctrlKey: boolean;
	metaKey: boolean;
	shiftKey: boolean;
}

const ALT_STEPS: ReadonlyMap<string, -1 | 1> = new Map<string, -1 | 1>([
	["ArrowLeft", -1],
	["ArrowRight", 1],
]);
const META_STEPS: ReadonlyMap<string, -1 | 1> = new Map<string, -1 | 1>([
	["[", -1],
	["]", 1],
]);

function lonelyModifier(e: KeyLike): "alt" | "meta" | null {
	if (e.altKey && !e.ctrlKey && !e.metaKey) return "alt";
	if (e.metaKey && !e.altKey && !e.ctrlKey) return "meta";
	return null;
}

export function historyKeyStep(e: KeyLike): -1 | 1 | null {
	if (e.shiftKey) return null;
	const modifier = lonelyModifier(e);
	if (modifier === null) return null;
	const steps = modifier === "alt" ? ALT_STEPS : META_STEPS;
	return steps.get(e.key) ?? null;
}

const BLOCKED_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

export function isHistoryKeyBlocked(el: unknown): boolean {
	if (typeof el !== "object" || el === null) return false;
	const node = el as {
		tagName?: unknown;
		isContentEditable?: unknown;
		closest?: (selector: string) => unknown;
	};
	if (typeof node.tagName !== "string") return false;
	if (BLOCKED_TAGS.has(node.tagName.toUpperCase())) return true;
	if (node.isContentEditable === true) return true;
	return typeof node.closest === "function" && node.closest(".xterm") != null;
}

export function installHistoryKeys(): () => void {
	const onKeyDown = (e: KeyboardEvent) => {
		if (e.defaultPrevented) return;
		const step = historyKeyStep(e);
		if (step === null) return;
		const origin = e.composedPath?.()[0] ?? e.target;
		if (isHistoryKeyBlocked(document.activeElement) || isHistoryKeyBlocked(origin)) {
			return;
		}
		e.preventDefault();
		if (step === -1) history.back();
		else history.forward();
	};
	document.addEventListener("keydown", onKeyDown);
	return () => document.removeEventListener("keydown", onKeyDown);
}
