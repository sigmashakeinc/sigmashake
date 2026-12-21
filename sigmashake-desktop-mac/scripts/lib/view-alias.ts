import { join, resolve } from "node:path";

const MONO = resolve(import.meta.dir, "..", "..", "..");

export const FRAMEWORK_SHIM = join(
	MONO,
	"sigmashake-framework",
	"generated",
	"ts",
	"desktopview.generated.ts",
);

export const desktopViewAlias: import("bun").BunPlugin = {
	name: "desktop-view-alias",
	setup(build) {
		build.onResolve({ filter: /^desktopview$/ }, () => ({
			path: FRAMEWORK_SHIM,
		}));
	},
};
