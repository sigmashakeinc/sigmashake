const ICON_SIZE = 16;

export function InfoIcon() {
	return (
		<svg
			viewBox="0 0 24 24"
			width={ICON_SIZE}
			height={ICON_SIZE}
			fill="none"
			stroke="currentColor"
			strokeWidth={1.5}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
			className="shrink-0"
		>
			<circle cx="12" cy="12" r="9" />
			<path d="M12 11v5" />
			<path d="M12 8h.01" />
		</svg>
	);
}

export function TerminalIcon() {
	return (
		<svg
			viewBox="0 0 24 24"
			width={ICON_SIZE}
			height={ICON_SIZE}
			fill="none"
			stroke="currentColor"
			strokeWidth={1.5}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
			className="shrink-0"
		>
			<path d="M5 8l4 4-4 4" />
			<path d="M12 17h7" />
		</svg>
	);
}
