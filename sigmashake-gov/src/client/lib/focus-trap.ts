export const FOCUSABLE_SELECTOR =
	'a[href], button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])';

export function trapTabTarget<T>(
	items: readonly T[],
	active: T | null,
	shiftKey: boolean,
): T | null {
	if (items.length === 0) return null;
	const first = items[0] as T;
	const last = items[items.length - 1] as T;
	const index = active === null ? -1 : items.indexOf(active);
	if (index === -1) return shiftKey ? last : first;
	if (shiftKey && active === first) return last;
	if (!shiftKey && active === last) return first;
	return null;
}

export function isVisibleFocusable(el: HTMLElement): boolean {
	if (el.closest("[inert]")) return false;
	if (el.closest('[aria-hidden="true"]')) return false;
	if ((el as HTMLButtonElement | HTMLInputElement).disabled) return false;
	if (el.tabIndex < 0) return false;
	const computed = window.getComputedStyle(el);
	if (computed.visibility === "hidden" || computed.visibility === "collapse") {
		return false;
	}
	return el.getClientRects().length > 0;
}

export function visibleFocusables(
	containers: ReadonlyArray<Element | null>,
): HTMLElement[] {
	const out: HTMLElement[] = [];
	for (const container of containers) {
		if (container === null) continue;
		for (const el of container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)) {
			if (isVisibleFocusable(el)) out.push(el);
		}
	}
	return out;
}

export function trapTabKey(
	e: KeyboardEvent,
	containers: ReadonlyArray<Element | null>,
): boolean {
	if (e.key !== "Tab" || e.defaultPrevented) return false;
	const items = visibleFocusables(containers);
	const active =
		document.activeElement instanceof HTMLElement ? document.activeElement : null;
	const target = trapTabTarget(items, active, e.shiftKey);
	if (target === null) return false;
	e.preventDefault();
	target.focus();
	return true;
}
