const DASHBOARD_RE = /^http:\/\/127\.0\.0\.1:\d{1,5}(?:[/?#]|$)/;

export function isHostTarget(url: unknown): url is string {
	if (typeof url !== "string" || url === "") return false;
	if (url.startsWith("/")) {
		return !url.startsWith("//") && !url.includes("\\");
	}
	return DASHBOARD_RE.test(url);
}

export function isCurrentPage(url: string, current: string): boolean {
	try {
		return new URL(url, current).href === current;
	} catch {
		return false;
	}
}

export type NavigationApplier = (url: unknown) => void;

export function navigationApplier(
	assign: (url: string) => void,
	href: () => string,
): NavigationApplier {
	let last = "";
	return (url) => {
		if (!isHostTarget(url) || url === last || isCurrentPage(url, href())) {
			return;
		}
		last = url;
		assign(url);
	};
}

export interface BootNavigation {
	attach: (apply: NavigationApplier) => void;
	pull: (() => Promise<{ url: string }>) | null;
	assign: (url: string) => void;
	href: () => string;
}

export function bootNavigation(o: BootNavigation): void {
	const apply = navigationApplier(o.assign, o.href);
	let pushed = false;
	o.attach((url) => {
		if (isHostTarget(url)) pushed = true;
		apply(url);
	});
	o.pull?.()
		.then((r) => {
			if (!pushed) apply(r.url);
		})
		.catch(() => {});
}
