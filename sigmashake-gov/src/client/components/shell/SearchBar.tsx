export const OPEN_PALETTE_EVENT = "sigmashake:open-palette";

export function openPalette(
	target: Pick<EventTarget, "dispatchEvent"> = window,
): void {
	target.dispatchEvent(
		new CustomEvent(OPEN_PALETTE_EVENT, { detail: { query: "" } }),
	);
}

export function shortcutLabel(platform: string | undefined): string {
	return platform !== undefined && /mac|iphone|ipad/i.test(platform)
		? "⌘K"
		: "Ctrl K";
}

export function SearchBar() {
	const platform =
		typeof navigator !== "undefined" ? navigator.platform : undefined;
	return (
		<button
			type="button"
			className="ss-searchbar-box"
			aria-label="Search pages, actions, rules, open command palette"
			aria-keyshortcuts="Meta+K Control+K"
			title="Search pages, actions, and rules (Command/Ctrl+K)"
			onClick={() => openPalette()}
		>
			<svg
				className="ss-icon"
				viewBox="0 0 24 24"
				aria-hidden="true"
				width="16"
				height="16"
			>
				<circle cx="11" cy="11" r="7" />
				<line x1="16.5" y1="16.5" x2="21" y2="21" />
			</svg>
			<span className="ss-searchbar-text">Search pages, actions, rules</span>
			<kbd className="ss-kbd">{shortcutLabel(platform)}</kbd>
		</button>
	);
}
