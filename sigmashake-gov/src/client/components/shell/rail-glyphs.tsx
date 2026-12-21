const PATHS: Readonly<Record<string, string>> = {
	home: "M3 11l9-8 9 8M5 10v10h14V10M10 20v-6h4v6",
	terminal: "M4 5h16v14H4zM8 10l3 2-3 2M13 15h4",
	rules: "M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6zM9 12l2 2 4-4",
	activity: "M3 12h4l3-8 4 16 3-8h4",
	tools: "M4 7h10M18 7h2M4 17h2M10 17h10M14 5v4M8 15v4",
	settings:
		"M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M5.6 18.4l2.1-2.1M16.3 7.7l2.1-2.1",
	plugins: "M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5",
};

export function RailGlyph({ glyph }: { glyph: string }) {
	return (
		<svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
			<path d={PATHS[glyph] ?? PATHS.plugins} />
		</svg>
	);
}

export const RAIL_GLYPH_KEYS: readonly string[] = Object.keys(PATHS);
