declare global {
	interface Window {
		__TERMINAL_TOKEN__?: string;
	}
}

export function csrfToken(): string {
	if (typeof document === "undefined") return "";
	const meta =
		typeof document.querySelector === "function"
			? document.querySelector<HTMLMetaElement>('meta[name="ssg-csrf"]')
			: null;
	const metaToken = meta?.content ?? "";
	const windowToken =
		typeof window !== "undefined" && typeof window.__TERMINAL_TOKEN__ === "string"
			? window.__TERMINAL_TOKEN__
			: "";
	return metaToken || windowToken;
}

export const PRESENCE_HEADER = "X-SSG-Visible";

export const PRESENCE_WINDOW_MS = 60_000;

const INPUT_EVENTS = ["pointerdown", "keydown", "wheel", "touchstart"] as const;

let clock: () => number = Date.now;
let lastInputAt: number | null = null;
let trackedDocument: Document | null = null;

export function setPresenceClock(next: (() => number) | null): void {
	clock = next ?? Date.now;
	lastInputAt = null;
	trackedDocument = null;
}

function noteInput(): void {
	lastInputAt = clock();
}

function trackInput(): void {
	if (typeof document === "undefined") return;
	if (typeof document.addEventListener !== "function") return;
	if (trackedDocument === document) return;
	trackedDocument = document;
	for (const type of INPUT_EVENTS) {
		document.addEventListener(type, noteInput, { capture: true, passive: true });
	}
}

trackInput();

function userIsPresent(): boolean {
	trackInput();
	if (typeof document === "undefined" || document.visibilityState !== "visible") {
		return false;
	}
	return lastInputAt !== null && clock() - lastInputAt <= PRESENCE_WINDOW_MS;
}

export function csrfHeaders(): Record<string, string> {
	const token = csrfToken();
	if (!token) return {};
	return userIsPresent()
		? { "X-SigmaShake-Token": token, [PRESENCE_HEADER]: "1" }
		: { "X-SigmaShake-Token": token };
}
