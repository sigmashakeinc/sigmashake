export interface SsgPluginNavEntry {
	pluginId: string;
	label: string;
	path: string;
	section: string;
	order: number;
}

export interface SsgPluginsSnapshot {
	plugins: Array<{ id: string; name: string; version: string }>;
	nav: SsgPluginNavEntry[];
}

export type SsgPluginsManifestAction =
	| "install"
	| "update"
	| "enable"
	| "disable"
	| "uninstall"
	| "reload"
	| "voice"
	| "grant"
	| "revoke";

declare global {
	interface Window {
		__SSG_PLUGINS__?: SsgPluginsSnapshot;
	}
	interface WindowEventMap {
		"ssg:plugins-manifest-changed": CustomEvent<{
			action: SsgPluginsManifestAction;
			pluginId?: string;
		}>;
	}
}

export {};
