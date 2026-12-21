const CLIPBOARD_WRITE_PLUGIN_IDS: ReadonlySet<string> = new Set(["workspace"]);

export function pluginFrameAllow(pluginId: string): string | undefined {
	return CLIPBOARD_WRITE_PLUGIN_IDS.has(pluginId) ? "clipboard-write *" : undefined;
}
