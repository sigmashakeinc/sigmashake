#!/usr/bin/env node

const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");

const isGlobal =
	process.env.npm_config_global === "true" ||
	__dirname.includes("/lib/node_modules/") ||
	__dirname.includes("\\npm\\node_modules\\") ||
	__dirname.includes("/pnpm/") ||
	__dirname.includes("\\pnpm\\");

if (!isGlobal) {
	process.exit(0);
}

const homedir = os.homedir();
const targets = [
	path.join(homedir, ".local", "bin", "ssg"),
	path.join(homedir, ".local", "bin", "libssg_eval.so"),
	path.join(homedir, ".bun", "bin", "ssg"),
];
if (process.platform === "win32") {
	const localAppData =
		process.env.LOCALAPPDATA || path.join(homedir, "AppData", "Local");
	targets.push(
		path.join(localAppData, "Programs", "ssg", "ssg.exe"),
		path.join(homedir, ".bun", "bin", "ssg.exe"),
	);
}

let cleaned = false;

for (const target of targets) {
	try {
		if (!fs.existsSync(target)) continue;

		const realPath = fs.realpathSync(target);
		if (realPath.includes(__dirname)) {
			continue;
		}

		fs.rmSync(target, { force: true });
		console.log(`[ssg-cleanup] Removed conflicting global binary: ${target}`);
		cleaned = true;
	} catch (e) {
		console.warn(`[ssg-cleanup] Could not remove ${target}: ${e.message}`);
	}
}

if (cleaned) {
	console.log(
		"[ssg-cleanup] Successfully cleaned up old binary conflicts designed for local development.",
	);
}
