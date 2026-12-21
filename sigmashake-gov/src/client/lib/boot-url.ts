const SECRET_PARAMS: readonly string[] = ["token", "code"];

export const REAUTH_STAMP_KEY = "ssg:reauth-at";

export const REAUTH_MIN_GAP_MS = 30_000;

function metaPath(): string | null {
	if (
		typeof document === "undefined" ||
		typeof document.querySelector !== "function"
	)
		return null;
	const content =
		document.querySelector<HTMLMetaElement>('meta[name="ssg-path"]')?.content ??
		"";
	if (
		!content.startsWith("/") ||
		content.startsWith("//") ||
		content.startsWith("/\\")
	)
		return null;
	return content;
}

export function cleanBootUrl(): void {
	if (typeof location === "undefined" || typeof history === "undefined") return;
	try {
		const shown = location.pathname + location.search + location.hash;
		const target = new URL(metaPath() ?? shown, location.origin);
		for (const name of SECRET_PARAMS) target.searchParams.delete(name);
		const next = target.pathname + target.search + target.hash;
		if (next !== shown) history.replaceState(history.state, "", next);
	} catch {
	}
}

function inputUrl(input: RequestInfo | URL): string {
	if (typeof input === "string") return input;
	if (typeof URL !== "undefined" && input instanceof URL) return input.href;
	return (input as Request).url ?? "";
}

export function reauthOn401(
	input: RequestInfo | URL,
	now: number = Date.now(),
): boolean {
	if (typeof location === "undefined" || typeof sessionStorage === "undefined")
		return false;
	try {
		const where = location.pathname;
		if (where.startsWith("/plugins/") || where.startsWith("/session/"))
			return false;
		const target = new URL(inputUrl(input), location.href);
		if (
			target.origin !== location.origin ||
			!target.pathname.startsWith("/api/")
		)
			return false;
		const last = Number(sessionStorage.getItem(REAUTH_STAMP_KEY) ?? "0");
		if (Number.isFinite(last) && last > 0 && now - last < REAUTH_MIN_GAP_MS)
			return false;
		sessionStorage.setItem(REAUTH_STAMP_KEY, String(now));
		location.assign(
			"/session/reauth?next=" +
				encodeURIComponent(where + location.search + location.hash),
		);
		return true;
	} catch {
		return false;
	}
}
