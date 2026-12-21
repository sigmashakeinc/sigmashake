#!/usr/bin/env bun

import { spawnSync } from "node:child_process";
import {
	chmodSync,
	cpSync,
	existsSync,
	mkdirSync,
	readdirSync,
	readFileSync,
	rmSync,
	statSync,
	writeFileSync,
} from "node:fs";
import { join, resolve } from "node:path";
import { stagePluginDaemons } from "./lib/plugin-daemons";

const PROJECT_ROOT = resolve(import.meta.dir, "..");
const MONO_ROOT = resolve(PROJECT_ROOT, "..");
const SHARED_ASSETS = join(MONO_ROOT, "shared", "desktop-assets");
const GOV_ROOT = join(MONO_ROOT, "sigmashake-gov");

const APP_NAME = "SigmaShake Desktop";
const EXEC_NAME = "SigmaShakeDesktop";

function arg(name: string): string | undefined {
	const prefix = `--${name}=`;
	const hit = process.argv.find((a) => a.startsWith(prefix));
	return hit ? hit.slice(prefix.length) : undefined;
}
function flag(name: string): boolean {
	return process.argv.includes(`--${name}`);
}

const isDebug = flag("debug");
const config = isDebug ? "debug" : "release";

function readPackageVersion(): string {
	const pkgPath = join(PROJECT_ROOT, "package.json");
	if (!existsSync(pkgPath)) {
		throw new Error(
			`build-app: package.json not found at ${pkgPath} (needed for the version)`,
		);
	}
	const pkg = JSON.parse(readFileSync(pkgPath, "utf-8")) as {
		version?: string;
	};
	if (!pkg.version || typeof pkg.version !== "string") {
		throw new Error(
			'build-app: sigmashake-desktop-mac/package.json is missing "version"',
		);
	}
	return pkg.version;
}

export function swiftBuildHint(debug: boolean, env = process.env): string {
	const config = debug ? "" : " -c release";
	return env.MAS_BUILD === "1"
		? `MAS_BUILD=1 swift build -j 4${config} -Xswiftc -DMAS_BUILD -Xswiftc -DMAS`
		: `swift build -j 4${config}`;
}

function resolveExecutable(): string {
	const override = arg("swift-exe");
	if (override) {
		if (!existsSync(override)) {
			throw new Error(
				`build-app: --swift-exe path does not exist: ${override}`,
			);
		}
		return override;
	}
	const built = join(PROJECT_ROOT, ".build", config, EXEC_NAME);
	if (!existsSync(built)) {
		throw new Error(
			[
				`build-app: SwiftPM executable not found at:`,
				`  ${built}`,
				``,
				`Build it first (PSU-safe, job-capped):`,
				`  ${swiftBuildHint(isDebug)}`,
				``,
				`(Pass --debug to assemble from the .build/debug binary.)`,
			].join("\n"),
		);
	}
	return built;
}

function resolveSsgBinary(): string {
	const override = arg("ssg");
	if (override) {
		if (!existsSync(override)) {
			throw new Error(`build-app: --ssg path does not exist: ${override}`);
		}
		return override;
	}
	const staged = join(PROJECT_ROOT, "binaries", "ssg");
	if (existsSync(staged)) return staged;
	const arch = process.arch === "x64" ? "x64" : "arm64";
	const distArch = join(GOV_ROOT, "dist", `ssg-darwin-${arch}`);
	if (existsSync(distArch)) return distArch;
	const legacy = join(GOV_ROOT, "dist", `ssg-${arch}`);
	if (existsSync(legacy)) return legacy;
	throw new Error(
		[
			`build-app: no ssg binary found. Looked at:`,
			`  ${staged}`,
			`  ${distArch}`,
			`  ${legacy}`,
			``,
			`Build it first (from sigmashake-gov): bun run build, or pass --ssg=<path>.`,
		].join("\n"),
	);
}

function buildIcns(destIcns: string): void {
	const override = arg("icns");
	if (override) {
		if (!existsSync(override)) {
			throw new Error(`build-app: --icns path does not exist: ${override}`);
		}
		cpSync(override, destIcns);
		console.log(`build-app: copied icon ${override} → ${destIcns}`);
		return;
	}
	const committed = join(PROJECT_ROOT, "Resources", "AppIcon.icns");
	if (existsSync(committed)) {
		cpSync(committed, destIcns);
		console.log(`build-app: copied committed icon ${committed} → ${destIcns}`);
		return;
	}
	const iconset = join(SHARED_ASSETS, "icon.iconset");
	if (existsSync(iconset)) {
		const r = spawnSync(
			"/usr/bin/iconutil",
			["-c", "icns", iconset, "-o", destIcns],
			{
				encoding: "utf-8",
			},
		);
		if (r.status !== 0) {
			throw new Error(
				`build-app: iconutil failed converting ${iconset}\n${r.stderr ?? ""}${r.stdout ?? ""}`,
			);
		}
		console.log(`build-app: iconutil ${iconset} → ${destIcns}`);
		return;
	}
	const msg =
		`build-app: no icon source — neither --icns, the committed ${committed}, ` +
		`nor the shared iconset at ${iconset} was found`;
	if (isDebug) {
		console.warn(`${msg} (debug build — shipping the generic icon)`);
		return;
	}
	throw new Error(`${msg} (release build refuses to ship an icon-less bundle)`);
}

function stripSparkleKeys(xml: string): string {
	const stripped = xml.replace(
		/\n\s*<key>SUFeedURL<\/key>[\s\S]*?<key>SUEnableAutomaticChecks<\/key>\s*<(?:true|false)\/>/,
		"",
	);
	if (stripped === xml) {
		throw new Error(
			"build-app: MAS Info.plist strip matched nothing — the Sparkle SU* block changed shape; update the strip regex in writeInfoPlist",
		);
	}
	if (
		/<key>SU(FeedURL|PublicEDKey|EnableAutomaticChecks)<\/key>/.test(stripped)
	) {
		throw new Error(
			"build-app: MAS Info.plist still carries an SU* key after strip",
		);
	}
	return stripped;
}

function stripMicUsage(xml: string): string {
	const stripped = xml.replace(
		/\n\s*<key>NSMicrophoneUsageDescription<\/key>\s*<string>[^<]*<\/string>/,
		"",
	);
	if (stripped === xml) {
		throw new Error(
			"build-app: MAS Info.plist mic-usage strip matched nothing — the NSMicrophoneUsageDescription block changed shape; update the strip regex in writeInfoPlist",
		);
	}
	if (/<key>NSMicrophoneUsageDescription<\/key>/.test(stripped)) {
		throw new Error(
			"build-app: MAS Info.plist still carries NSMicrophoneUsageDescription after strip",
		);
	}
	return stripped;
}

const TEAM_ID_PATTERN = /^[A-Z0-9]{10}$/;

export function resolveTeamId(
	isMAS: boolean,
	env: NodeJS.ProcessEnv = process.env,
): string | undefined {
	const names = isMAS ? ["MAS_TEAM_ID", "MAC_TEAM_ID"] : ["MAC_TEAM_ID"];
	for (const name of names) {
		const value = env[name]?.trim();
		if (!value) continue;
		if (!TEAM_ID_PATTERN.test(value)) {
			throw new Error(
				`build-app: ${name} must be 10 upper case letters or digits (the Apple Team ID)`,
			);
		}
		return value;
	}
	return undefined;
}

export function assertTeamIdForRelease(
	teamId: string | undefined,
	isMAS: boolean,
	debug: boolean,
): void {
	if (teamId || debug) return;
	throw new Error(
		`build-app: a release build needs the Apple Team ID of the ssg signer. Set ${isMAS ? "MAS_TEAM_ID" : "MAC_TEAM_ID"} and run again. A debug build (--debug) runs without it and accepts any validly signed ssg.`,
	);
}

export function writeInfoPlist(
	destPlist: string,
	version: string,
	isMAS: boolean,
	teamId: string | undefined = resolveTeamId(isMAS),
): void {
	const templatePath = join(PROJECT_ROOT, "Support", "Info.plist");
	if (!existsSync(templatePath)) {
		throw new Error(
			`build-app: Info.plist template not found at ${templatePath}`,
		);
	}
	let xml = readFileSync(templatePath, "utf-8");
	if (
		!xml.includes("__SHORT_VERSION__") ||
		!xml.includes("__BUNDLE_VERSION__")
	) {
		throw new Error(
			"build-app: Info.plist template is missing the __SHORT_VERSION__ / __BUNDLE_VERSION__ placeholders",
		);
	}
	if (!xml.includes("__TEAM_ID__")) {
		throw new Error(
			"build-app: Info.plist template is missing the __TEAM_ID__ placeholder",
		);
	}
	xml = xml
		.replaceAll("__SHORT_VERSION__", version)
		.replaceAll("__BUNDLE_VERSION__", version)
		.replaceAll("__TEAM_ID__", teamId ?? "");
	if (isMAS) xml = stripMicUsage(stripSparkleKeys(xml));
	writeFileSync(destPlist, xml, "utf-8");
	console.log(
		`build-app: wrote Info.plist (version ${version}${isMAS ? ", MAS — Sparkle keys + mic usage string stripped" : ""})`,
	);
}

function listDir(dir: string): string[] {
	try {
		return readdirSync(dir);
	} catch {
		return [];
	}
}

function isDirectoryPath(p: string): boolean {
	try {
		return statSync(p).isDirectory();
	} catch {
		return false;
	}
}

function findSparkleInArtifacts(root: string): string | undefined {
	if (!existsSync(root)) return undefined;
	const stack = [root];
	while (stack.length > 0) {
		const dir = stack.pop() as string;
		for (const name of listDir(dir)) {
			const p = join(dir, name);
			if (!isDirectoryPath(p)) continue;
			if (name === "Sparkle.framework" && /macos/i.test(dir)) return p;
			stack.push(p);
		}
	}
	return undefined;
}

function resolveSparkleFramework(): string {
	const env = arg("sparkle-framework") ?? process.env.SPARKLE_FRAMEWORK;
	if (env) {
		if (!existsSync(env)) {
			throw new Error(
				`build-app: Sparkle.framework override does not exist: ${env}`,
			);
		}
		return env;
	}
	const fromArtifacts = findSparkleInArtifacts(
		join(PROJECT_ROOT, ".build", "artifacts"),
	);
	if (fromArtifacts) return fromArtifacts;
	const vendored = join(
		process.env.HOME ?? "",
		".sigmashake",
		"sparkle",
		"dist-2.9.2",
		"Sparkle.framework",
	);
	if (existsSync(vendored)) return vendored;
	throw new Error(
		[
			"build-app: Sparkle.framework not found — the executable links Sparkle, so",
			"without an embedded framework the bundle would fail to launch.",
			"Looked at: --sparkle-framework / $SPARKLE_FRAMEWORK, .build/artifacts/**, and",
			`  ${vendored}`,
			"",
			"Run `swift build -c release` first (it resolves Sparkle), or set",
			"$SPARKLE_FRAMEWORK to a Sparkle.framework pinned to 2.9.2.",
		].join("\n"),
	);
}

function embedSparkle(contents: string, execDest: string): void {
	const frameworkSrc = resolveSparkleFramework();
	const frameworksDir = join(contents, "Frameworks");
	mkdirSync(frameworksDir, { recursive: true });
	const dest = join(frameworksDir, "Sparkle.framework");
	if (existsSync(dest)) rmSync(dest, { recursive: true, force: true });
	const d = spawnSync("/usr/bin/ditto", [frameworkSrc, dest], {
		encoding: "utf-8",
	});
	if (d.status !== 0) {
		throw new Error(
			`build-app: ditto Sparkle.framework failed\n${d.stderr ?? ""}${d.stdout ?? ""}`,
		);
	}
	console.log(
		`build-app: embedded Sparkle.framework ${frameworkSrc} → ${dest}`,
	);

	const otool = spawnSync("/usr/bin/otool", ["-l", execDest], {
		encoding: "utf-8",
	});
	const hasRpath =
		otool.status === 0 &&
		/path @executable_path\/\.\.\/Frameworks\b/.test(otool.stdout ?? "");
	if (hasRpath) {
		console.log(
			"build-app: rpath @executable_path/../Frameworks already present",
		);
		return;
	}
	const r = spawnSync(
		"/usr/bin/install_name_tool",
		["-add_rpath", "@executable_path/../Frameworks", execDest],
		{ encoding: "utf-8" },
	);
	if (r.status !== 0) {
		throw new Error(
			`build-app: install_name_tool -add_rpath failed\n${r.stderr ?? ""}`,
		);
	}
	console.log(
		"build-app: added rpath @executable_path/../Frameworks to executable",
	);
}

function adHocSign(appDir: string, contents: string): void {
	const frameworksDir = join(contents, "Frameworks");
	if (existsSync(frameworksDir)) {
		for (const name of readdirSync(frameworksDir)) {
			const p = join(frameworksDir, name);
			const s = spawnSync(
				"/usr/bin/codesign",
				["--force", "--deep", "--sign", "-", p],
				{
					encoding: "utf-8",
				},
			);
			if (s.status !== 0) {
				throw new Error(
					`build-app: ad-hoc codesign failed for ${p}\n${s.stderr ?? ""}${s.stdout ?? ""}`,
				);
			}
			console.log(`build-app: ad-hoc signed ${p}`);
		}
	}
	const s = spawnSync("/usr/bin/codesign", ["--force", "--sign", "-", appDir], {
		encoding: "utf-8",
	});
	if (s.status !== 0) {
		throw new Error(
			`build-app: ad-hoc codesign failed for ${appDir}\n${s.stderr ?? ""}${s.stdout ?? ""}`,
		);
	}
	console.log(`build-app: ad-hoc signed ${appDir}`);
}

function stripReleaseBinary(originalExe: string, bundledExe: string): void {
	if (isDebug) {
		console.log("build-app: debug build — symbol strip skipped");
		return;
	}
	if (process.env.SSG_NO_STRIP === "1") {
		console.log("build-app: SSG_NO_STRIP=1 — symbol strip skipped");
		return;
	}
	const dsymDir = join(PROJECT_ROOT, "build", "dSYMs");
	mkdirSync(dsymDir, { recursive: true });
	const dsymOut = join(dsymDir, `${EXEC_NAME}.dSYM`);
	if (existsSync(dsymOut)) rmSync(dsymOut, { recursive: true, force: true });
	const ds = spawnSync("/usr/bin/dsymutil", [originalExe, "-o", dsymOut], {
		encoding: "utf-8",
	});
	if (ds.status !== 0) {
		console.warn(
			`build-app: WARNING dsymutil failed — no dSYM archived, crash reports will not symbolicate\n${ds.stderr ?? ""}`,
		);
	} else {
		console.log(
			`build-app: dSYM archived at ${dsymOut} (archive it; do NOT ship it)`,
		);
	}
	const st = spawnSync("/usr/bin/strip", ["-x", bundledExe], {
		encoding: "utf-8",
	});
	if (st.status !== 0) {
		throw new Error(
			`build-app: strip -x failed for ${bundledExe} (set SSG_NO_STRIP=1 to skip)\n${st.stderr ?? ""}${st.stdout ?? ""}`,
		);
	}
	console.log(
		`build-app: stripped local symbols (strip -x) from ${bundledExe}`,
	);
}

function copyViews(resources: string): void {
	const viewsSrc = join(PROJECT_ROOT, "Resources", "views");
	if (!(existsSync(viewsSrc) && statSync(viewsSrc).isDirectory())) {
		console.warn(
			`build-app: views not found at ${viewsSrc} — run \`bun run scripts/bundle-views.ts\` first (bundle will rely on the dev fallback)`,
		);
		return;
	}
	cpSync(viewsSrc, join(resources, "views"), { recursive: true });
	console.log(
		`build-app: copied views ${viewsSrc} → ${join(resources, "views")}`,
	);
}

function checkStagedSsgVersion(ssgDest: string): void {
	const ssgCheck = spawnSync(ssgDest, ["--version"], { encoding: "utf-8" });
	if (ssgCheck.error) {
		console.warn(
			`build-app: staged ssg did not run on this host (${ssgCheck.error.message}) — ` +
				`skipping the version sanity-check (cross-arch binary?). Verify on the target device.`,
		);
		return;
	}
	if (ssgCheck.status !== 0 || !/\d+\.\d+\.\d+/.test(ssgCheck.stdout ?? "")) {
		throw new Error(
			[
				`build-app: staged ssg failed its version sanity-check.`,
				`  path:   ${ssgDest}`,
				`  status: ${ssgCheck.status}`,
				`  stdout: ${(ssgCheck.stdout ?? "").trim() || "(empty)"}`,
				`  stderr: ${(ssgCheck.stderr ?? "").trim() || "(empty)"}`,
				``,
				`A staged ssg that can run but reports no version is truncated/corrupt;`,
				`shipping it gives every user "Could not locate the ssg binary" on launch.`,
			].join("\n"),
		);
	}
	console.log(
		`build-app: staged ssg version-check OK (${(ssgCheck.stdout ?? "").trim()})`,
	);
}

function stageSsg(resources: string, ssgBinary: string): void {
	const binariesDir = join(resources, "binaries");
	mkdirSync(binariesDir, { recursive: true });
	const ssgDest = join(binariesDir, "ssg");
	cpSync(ssgBinary, ssgDest);
	chmodSync(ssgDest, 0o755);
	console.log(`build-app: copied ssg ${ssgBinary} → ${ssgDest}`);
	checkStagedSsgVersion(ssgDest);
}

function main(): void {
	if (process.platform !== "darwin") {
		throw new Error(
			"build-app: macOS only — the native Swift desktop does not build off darwin",
		);
	}

	const isMAS = process.env.MAS_BUILD === "1";
	const version = readPackageVersion();
	const executable = resolveExecutable();
	const ssgBinary = resolveSsgBinary();

	const buildDir = join(PROJECT_ROOT, "build");
	const appDir = join(buildDir, `${APP_NAME}.app`);
	const contents = join(appDir, "Contents");
	const macOS = join(contents, "MacOS");
	const resources = join(contents, "Resources");

	if (existsSync(appDir)) {
		rmSync(appDir, { recursive: true, force: true });
	}
	mkdirSync(macOS, { recursive: true });
	mkdirSync(resources, { recursive: true });

	const teamId = resolveTeamId(isMAS);
	assertTeamIdForRelease(teamId, isMAS, isDebug);
	writeInfoPlist(join(contents, "Info.plist"), version, isMAS, teamId);

	const execDest = join(macOS, EXEC_NAME);
	cpSync(executable, execDest);
	chmodSync(execDest, 0o755);
	console.log(`build-app: copied executable ${executable} → ${execDest}`);

	stripReleaseBinary(executable, execDest);

	if (isMAS) {
		console.log(
			"build-app: MAS lane — skipping Sparkle.framework embed (no Sparkle symbols in the executable)",
		);
	} else {
		embedSparkle(contents, execDest);
	}

	copyViews(resources);

	stageSsg(resources, ssgBinary);

	stagePluginDaemons(resources, {
		isMAS,
		args: { vitals: arg("vitals"), openrigd: arg("openrigd") },
		require:
			flag("require-plugin-daemons") ||
			process.env.SSG_REQUIRE_PLUGIN_DAEMONS === "1",
	});

	buildIcns(join(resources, "AppIcon.icns"));

	adHocSign(appDir, contents);

	console.log(`\nbuild-app: assembled ${appDir}`);
	console.log(appDir);
}

if (import.meta.main) main();
