#!/usr/bin/env node
"use strict";

const { spawnSync } = require("node:child_process");
const path = require("node:path");
const fs = require("node:fs");

const ext = process.platform === "win32" ? ".exe" : "";
const platformPkg = `@sigmashake/ssg-${process.platform}-${process.arch}`;
let binaryPath;

let evalServerBinPath;
{
	const readVersion = (pkgJsonPath) => {
		try {
			return JSON.parse(fs.readFileSync(pkgJsonPath, "utf8")).version;
		} catch {
			return undefined;
		}
	};
	const coordVersion = readVersion(
		path.resolve(__dirname, "..", "package.json"),
	);

	const globalRoot = path.resolve(__dirname, "..", "..", "..");
	const seen = new Set();
	const candidates = [];
	for (const opts of [{ paths: [globalRoot] }, undefined]) {
		try {
			const root = path.dirname(
				require.resolve(`${platformPkg}/package.json`, opts),
			);
			if (seen.has(root)) continue;
			seen.add(root);
			candidates.push({
				root,
				version: readVersion(path.join(root, "package.json")),
			});
		} catch {}
	}

	const chosen =
		(coordVersion &&
			candidates.find((c) => c.version === coordVersion)) ||
		candidates[0];
	const pkgRoot = chosen && chosen.root;

	if (pkgRoot) {
		const candidate = path.join(pkgRoot, "bin", `ssg${ext}`);
		if (fs.existsSync(candidate)) binaryPath = candidate;
		const sidecarCandidate = path.join(pkgRoot, "bin", `ssg-eval-server${ext}`);
		if (fs.existsSync(sidecarCandidate)) evalServerBinPath = sidecarCandidate;
	}
}

if (!binaryPath) {
	const rootBin = path.resolve(__dirname, "..", `ssg${ext}`);
	if (fs.existsSync(rootBin)) {
		binaryPath = rootBin;
	}
}

if (!binaryPath) {
	const devBin = path.resolve(
		__dirname,
		"..",
		"dist",
		`ssg-${process.platform}-${process.arch}${ext}`,
	);
	if (fs.existsSync(devBin)) binaryPath = devBin;
}

if (binaryPath) {
	const env = {
		...process.env,
		SSG_PUBLIC_DIR: path.resolve(__dirname, "..", "public"),
	};
	if (evalServerBinPath) env.SSG_EVAL_SERVER_BIN = evalServerBinPath;
	const result = spawnSync(binaryPath, process.argv.slice(2), {
		stdio: "inherit",
		env,
		windowsHide: true,
	});
	process.exit(result.status ?? 1);
}

process.stderr.write(
	`ssg: No ssg binary for ${process.platform}-${process.arch}. ` +
		"Run `bun run ssg:rebuild` (Go) " +
		`or install \`${platformPkg}\`.\n`,
);
process.exit(1);
