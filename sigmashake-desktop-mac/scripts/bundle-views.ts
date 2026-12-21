#!/usr/bin/env bun

import { mkdir } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { writeViewCss } from "../../shared/desktop-views/scripts/build-view-css";
import { desktopViewAlias, FRAMEWORK_SHIM } from "./lib/view-alias";
import { findInlineCode, injectCspMeta } from "./lib/view-csp";
import { viewDefines } from "./lib/view-defines";

const SCRIPT_DIR = dirname(new URL(import.meta.url).pathname);
const DESKTOP_MAC = resolve(SCRIPT_DIR, "..");
const MONO = resolve(DESKTOP_MAC, "..");
const VIEWS_SRC = join(MONO, "shared", "desktop-views");
const VIEWS_OUT = join(DESKTOP_MAC, "Resources", "views");

const ENTRYPOINTS: Array<{ view: string; entry: string }> = [
	{ view: "setup", entry: join(VIEWS_SRC, "setup", "index.ts") },
	{ view: "wizard", entry: join(VIEWS_SRC, "wizard", "index.ts") },
];

async function bundleView(view: string, entry: string): Promise<void> {
	const outdir = join(VIEWS_OUT, view);
	await mkdir(outdir, { recursive: true });

	const result = await Bun.build({
		entrypoints: [entry],
		outdir,
		target: "browser",
		format: "esm",
		minify: false,
		naming: "index.[ext]",
		plugins: [desktopViewAlias],
		define: viewDefines(process.env),
	});

	if (!result.success) {
		for (const log of result.logs) console.error(log);
		throw new Error(`Bun.build failed for view "${view}"`);
	}

	const srcDir = join(VIEWS_SRC, view);
	const html = await Bun.file(join(srcDir, "index.html")).text();
	const inline = findInlineCode(html);
	if (inline !== null) {
		throw new Error(
			`view "${view}" has inline code that the CSP blocks: ${inline.trim()}`,
		);
	}
	await Bun.write(join(outdir, "index.html"), injectCspMeta(html));
	writeViewCss(view, join(outdir, "index.css"));

	console.log(
		`bundled ${view} → ${join(outdir, "index.js")} (+ index.html, index.css)`,
	);
}

async function main(): Promise<void> {
	if (!(await Bun.file(FRAMEWORK_SHIM).exists())) {
		throw new Error(`generated desktopview module missing: ${FRAMEWORK_SHIM}`);
	}
	await mkdir(VIEWS_OUT, { recursive: true });
	for (const { view, entry } of ENTRYPOINTS) {
		await bundleView(view, entry);
	}
	console.log("views bundled into Resources/views/");
}

main().catch((e) => {
	console.error(e);
	process.exit(1);
});
