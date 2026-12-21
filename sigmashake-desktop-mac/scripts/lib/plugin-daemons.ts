import { spawnSync } from "node:child_process";
import {
	chmodSync,
	closeSync,
	cpSync,
	existsSync,
	mkdirSync,
	openSync,
	readSync,
} from "node:fs";
import { join, resolve } from "node:path";

const PROJECT_ROOT = resolve(import.meta.dir, "..", "..");
const MONO_ROOT = resolve(PROJECT_ROOT, "..");

export interface PluginDaemonBuild {
	name: string;
	flag: string;
	binaryName: string;
	moduleDir: string;
	pkg: string;
	prebuilt: (arch: GoArch) => string[];
}

export type GoArch = "arm64" | "amd64";

export const PLUGIN_DAEMONS: readonly PluginDaemonBuild[] = [
	{
		name: "vitals",
		flag: "vitals",
		binaryName: "sigmashake-vitals",
		moduleDir: "sigmashake-vitals/go",
		pkg: "./cmd/sigmashake-vitals",
		prebuilt: (arch) => [
			`sigmashake-vitals/go/dist/sigmashake-vitals-darwin-${arch}`,
		],
	},
	{
		name: "openrig",
		flag: "openrigd",
		binaryName: "openrigd",
		moduleDir: "sigmashake-openrig",
		pkg: "./cmd/openrigd",
		prebuilt: (arch) => [`sigmashake-openrig/bin/openrigd-darwin-${arch}`],
	},
];

export function goArch(nodeArch: string = process.arch): GoArch {
	return nodeArch === "x64" ? "amd64" : "arm64";
}

export const BUNDLED_TAG = "ssgbundled";

export function goBuildPlan(
	daemon: PluginDaemonBuild,
	out: string,
	arch: GoArch,
	monoRoot: string = MONO_ROOT,
): { cwd: string; args: string[]; env: Record<string, string> } {
	return {
		cwd: join(monoRoot, daemon.moduleDir),
		args: ["build", "-tags", BUNDLED_TAG, "-o", out, daemon.pkg],
		env: { CGO_ENABLED: "0", GOOS: "darwin", GOARCH: arch },
	};
}

const MACHO_MAGICS = ["cffaedfe", "feedfacf", "cafebabe", "bebafeca"];

export function isMachO(path: string): boolean {
	let fd: number | undefined;
	try {
		fd = openSync(path, "r");
		const head = Buffer.alloc(4);
		if (readSync(fd, head, 0, 4, 0) !== 4) return false;
		return MACHO_MAGICS.includes(head.toString("hex"));
	} catch {
		return false;
	} finally {
		if (fd !== undefined) closeSync(fd);
	}
}

export function hasBundledTag(path: string): boolean {
	const r = spawnSync("go", ["version", "-m", path], { encoding: "utf-8" });
	if (r.error || r.status !== 0) return false;
	return (r.stdout ?? "").split("\n").some((line) => {
		const m = /^\s*build\s+-tags=(\S+)/.exec(line);
		return m?.[1]?.split(",").includes(BUNDLED_TAG) ?? false;
	});
}

export interface ResolveOptions {
	args?: Record<string, string | undefined>;
	arch?: GoArch;
	projectRoot?: string;
	monoRoot?: string;
	buildDir?: string;
	build?: (plan: ReturnType<typeof goBuildPlan>, out: string) => boolean;
	exists?: (path: string) => boolean;
	bundled?: (path: string) => boolean;
}

export type Resolution =
	| { ok: true; path: string; source: string }
	| { ok: false; reason: string; fatal?: boolean };

function runGoBuild(
	plan: ReturnType<typeof goBuildPlan>,
	out: string,
): boolean {
	const r = spawnSync("go", plan.args, {
		cwd: plan.cwd,
		env: { ...process.env, ...plan.env },
		encoding: "utf-8",
	});
	if (r.error || r.status !== 0) {
		console.warn(
			`build-app: go build of ${out} failed: ${r.error?.message ?? (r.stderr ?? "").trim()}`,
		);
		return false;
	}
	return true;
}

interface ResolveContext {
	arch: GoArch;
	projectRoot: string;
	monoRoot: string;
	exists: (path: string) => boolean;
	bundled: (path: string) => boolean;
	refused: string[];
}

function resolveContext(options: ResolveOptions): ResolveContext {
	return {
		arch: options.arch ?? goArch(),
		projectRoot: options.projectRoot ?? PROJECT_ROOT,
		monoRoot: options.monoRoot ?? MONO_ROOT,
		exists: options.exists ?? existsSync,
		bundled: options.bundled ?? hasBundledTag,
		refused: [],
	};
}

function acceptBundled(
	ctx: ResolveContext,
	path: string,
	source: string,
): Resolution | undefined {
	if (ctx.bundled(path)) return { ok: true, path, source };
	ctx.refused.push(path);
	console.warn(
		`build-app: ${path} (${source}) is refused: its build info does not list -tags=${BUNDLED_TAG}. The stage builds a fresh copy with the tag.`,
	);
	return undefined;
}

function firstAccepted(
	ctx: ResolveContext,
	candidates: ReadonlyArray<readonly [path: string, source: string]>,
): Resolution | undefined {
	for (const [path, source] of candidates) {
		if (!ctx.exists(path)) continue;
		const hit = acceptBundled(ctx, path, source);
		if (hit) return hit;
	}
	return undefined;
}

function resolveExplicit(
	daemon: PluginDaemonBuild,
	ctx: ResolveContext,
	explicit: string | undefined,
): Resolution | undefined {
	if (!explicit) return undefined;
	if (!ctx.exists(explicit)) {
		throw new Error(
			`build-app: --${daemon.flag} path does not exist: ${explicit}`,
		);
	}
	return acceptBundled(ctx, explicit, `--${daemon.flag}`);
}

function resolveFreshBuild(
	daemon: PluginDaemonBuild,
	ctx: ResolveContext,
	options: ResolveOptions,
): Resolution {
	const buildDir =
		options.buildDir ?? join(ctx.projectRoot, "build", "plugin-daemons");
	const out = join(buildDir, daemon.binaryName);
	const plan = goBuildPlan(daemon, out, ctx.arch, ctx.monoRoot);
	if (!ctx.exists(plan.cwd)) {
		return { ok: false, reason: `the source folder ${plan.cwd} is missing` };
	}
	mkdirSync(buildDir, { recursive: true });
	const built = (options.build ?? runGoBuild)(plan, out);
	if (built && ctx.exists(out)) {
		return { ok: true, path: out, source: "go build" };
	}
	return {
		ok: false,
		fatal: true,
		reason: `no ${daemon.binaryName} with -tags=${BUNDLED_TAG} (${ctx.refused.length} untagged file(s) refused) and the tagged build failed. Install Go, then build it: GOOS=darwin GOARCH=${ctx.arch} CGO_ENABLED=0 go build -tags ${BUNDLED_TAG} -o <out> ${daemon.pkg} (in ${plan.cwd})`,
	};
}

export function resolvePluginDaemon(
	daemon: PluginDaemonBuild,
	options: ResolveOptions = {},
): Resolution {
	const ctx = resolveContext(options);
	const explicit = resolveExplicit(daemon, ctx, options.args?.[daemon.flag]);
	if (explicit) return explicit;

	const staged = join(ctx.projectRoot, "binaries", daemon.binaryName);
	const prebuilt = daemon
		.prebuilt(ctx.arch)
		.map((rel): readonly [string, string] => [
			join(ctx.monoRoot, rel),
			"pre-built",
		]);
	const hit = firstAccepted(ctx, [[staged, "pre-staged"], ...prebuilt]);
	return hit ?? resolveFreshBuild(daemon, ctx, options);
}

export interface StageOptions extends ResolveOptions {
	isMAS: boolean;
	require?: boolean;
}

export interface StageResult {
	staged: string[];
	skipped: string[];
}

export function stagePluginDaemons(
	resources: string,
	options: StageOptions,
): StageResult {
	const result: StageResult = { staged: [], skipped: [] };
	if (options.isMAS) {
		console.log(
			"build-app: MAS lane — plugin daemons (vitals, openrigd) are not staged (App Sandbox child-process rule)",
		);
		result.skipped.push(...PLUGIN_DAEMONS.map((d) => d.binaryName));
		return result;
	}
	const binariesDir = join(resources, "binaries");
	mkdirSync(binariesDir, { recursive: true });
	for (const daemon of PLUGIN_DAEMONS) {
		const found = resolvePluginDaemon(daemon, options);
		if (!found.ok) {
			if (found.fatal) {
				throw new Error(
					`build-app: ${daemon.binaryName} cannot be staged: ${found.reason}`,
				);
			}
			if (options.require) {
				throw new Error(
					`build-app: ${daemon.binaryName} is required and was not found: ${found.reason}`,
				);
			}
			console.warn(
				`build-app: WARNING ${daemon.binaryName} is not bundled (${found.reason}). The app skips this daemon at run time.`,
			);
			result.skipped.push(daemon.binaryName);
			continue;
		}
		if (!isMachO(found.path)) {
			throw new Error(
				`build-app: ${found.path} is not a macOS binary (wrong magic number). Build it with GOOS=darwin.`,
			);
		}
		const dest = join(binariesDir, daemon.binaryName);
		cpSync(found.path, dest);
		chmodSync(dest, 0o755);
		console.log(
			`build-app: copied ${daemon.binaryName} (${found.source}) ${found.path} → ${dest}`,
		);
		result.staged.push(daemon.binaryName);
	}
	return result;
}
