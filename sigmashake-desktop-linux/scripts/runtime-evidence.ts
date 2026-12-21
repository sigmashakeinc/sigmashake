#!/usr/bin/env bun
import { createHash } from "node:crypto";
import {
	chmodSync,
	copyFileSync,
	existsSync,
	mkdirSync,
	mkdtempSync,
	readdirSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { homedir, tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export type Status = "pass" | "partial" | "fail";

export interface Verdict {
	status: Status;
	evidence: string;
	blocker: string;
}

export interface Sentinel {
	featureId: string;
	os: "linux";
	level: "running-app";
	status: Status;
	evidence: string;
	checkedAt: number;
	appVersion: string;
	exeSha256: string;
	pid: number | null;
	blocker: string;
}

export const FEATURE_TOAST = "native-toast-notification";
export const FEATURE_ASK = "pending-ask-attention-notify";
export const FEATURE_POSITION = "multi-monitor-position";
export const FEATURE_CLICK = "click-notification-focuses-window";
export const FEATURE_TASKBAR = "taskbar-dock-presence";

export const FOCUS_LOG_MARKER = "window focus: raise sequence ran";
export const FORWARD_ERROR_TEXT = "cannot raise the running instance";

export const APP_NAME = "SigmaShake";
export const WINDOW_NAME = "SigmaShake Desktop";
export const SAVED_FRAME = { x: 333, y: 222, width: 720, height: 560 };

const POSITION_FIND_MS = 15_000;
const POSITION_TIMEOUT_S = 25;
const ATTENTION_TIMEOUT_S = 60;
const CLICK_TIMEOUT_S = 70;
const CLICK_FIND_MS = 15_000;
const SELFCHECK_WAIT = "20s";
const POLL_CYCLES = 2;
const ACTION_DELAY_MS = 1500;

const here = dirname(fileURLToPath(import.meta.url));
const pkgRoot = join(here, "..");
const SELF = fileURLToPath(import.meta.url);
const STUB_SSG = join(here, "stub-ssg.sh");
const MOCK_SERVER = join(here, "mock-notification-server.py");

export interface NotifyCall {
	appName: string;
	summary: string;
}

export function parseDbusMonitorCalls(text: string): NotifyCall[] {
	const lines = text.split("\n");
	const calls: NotifyCall[] = [];
	for (let i = 0; i < lines.length; i++) {
		if (!isNotifyCallHead(lines[i])) continue;
		const top = collectTopArgs(lines, i + 1);
		const app = /^string "(.*)"$/.exec(top[0] ?? "");
		const summary = /^string "(.*)"$/.exec(top[3] ?? "");
		if (app && summary) calls.push({ appName: app[1], summary: summary[1] });
	}
	return calls;
}

function isNotifyCallHead(head: string): boolean {
	return (
		/^method call\b/.test(head) &&
		/\binterface=org\.freedesktop\.Notifications\b/.test(head) &&
		/\bmember=Notify\b/.test(head)
	);
}

function collectTopArgs(lines: string[], from: number): string[] {
	const top: string[] = [];
	for (let j = from; j < lines.length; j++) {
		const l = lines[j];
		if (l.length > 0 && !l.startsWith(" ")) break;
		const m = /^ {3}(\S.*)$/.exec(l);
		if (m) top.push(m[1]);
	}
	return top;
}

export interface NotifyMatch {
	appName: string;
	summary: string;
	count: number;
}

export function parseDbusMonitorNotify(
	text: string,
	appName: string = APP_NAME,
): NotifyMatch | null {
	const hits = parseDbusMonitorCalls(text).filter((c) => c.appName === appName);
	if (hits.length === 0) return null;
	return { appName, summary: hits[0].summary, count: hits.length };
}

export interface MockNotify {
	id: number;
	appName: string;
	summary: string;
}

export interface MockLog {
	notifies: MockNotify[];
	actions: number[];
}

export function parseMockLog(text: string): MockLog {
	const out: MockLog = { notifies: [], actions: [] };
	for (const line of text.split("\n")) {
		const r = parseJsonObjectLine(line);
		if (r === null || typeof r.id !== "number") continue;
		if (r.event === "notify") {
			out.notifies.push({
				id: r.id,
				appName: strOr(r.app_name, ""),
				summary: strOr(r.summary, ""),
			});
		} else if (r.event === "action_invoked") {
			out.actions.push(r.id);
		}
	}
	return out;
}

function parseJsonObjectLine(line: string): Record<string, unknown> | null {
	if (!line.trim().startsWith("{")) return null;
	let v: unknown;
	try {
		v = JSON.parse(line);
	} catch {
		return null;
	}
	if (typeof v !== "object" || v === null) return null;
	return v as Record<string, unknown>;
}

function strOr(v: unknown, fallback: string): string {
	return typeof v === "string" ? v : fallback;
}

export interface SelfCheck {
	notified: boolean;
	transport: string;
	dbusId: number;
	activated: boolean;
	appName: string;
	pollCycles: number | null;
}

export function parseSelfCheckOutput(stdout: string): SelfCheck | null {
	const lines = stdout.split("\n").map((l) => l.trim());
	for (let i = lines.length - 1; i >= 0; i--) {
		const r = parseJsonObjectLine(lines[i]);
		if (r === null || typeof r.notified !== "boolean") continue;
		return {
			notified: r.notified,
			transport: strOr(r.transport, ""),
			dbusId: typeof r.dbusId === "number" ? r.dbusId : 0,
			activated: r.activated === true,
			appName: strOr(r.appName, ""),
			pollCycles: typeof r.pollCycles === "number" ? r.pollCycles : null,
		};
	}
	return null;
}

export interface XWindow {
	id: string;
	name: string;
	width: number;
	height: number;
	relX: number;
	relY: number;
	absX: number;
	absY: number;
	depth: number;
}

function xNum(s: string): number {
	return Number(s.replace(/^\+/, ""));
}

export function parseXwininfoTree(
	text: string,
	name: string = WINDOW_NAME,
): XWindow | null {
	const re =
		/^(\s*)(0x[0-9a-fA-F]+)\s+"(.*)":\s+\(.*?\)\s+(\d+)x(\d+)([+-]-?\d+)([+-]-?\d+)\s+([+-]-?\d+)([+-]-?\d+)\s*$/;
	let best: XWindow | null = null;
	for (const line of text.split("\n")) {
		const m = re.exec(line);
		if (!m || m[3] !== name) continue;
		const w: XWindow = {
			id: m[2],
			name: m[3],
			width: Number(m[4]),
			height: Number(m[5]),
			relX: xNum(m[6]),
			relY: xNum(m[7]),
			absX: xNum(m[8]),
			absY: xNum(m[9]),
			depth: m[1].length,
		};
		if (best === null || w.depth < best.depth) best = w;
	}
	return best;
}

export interface SentinelInput {
	featureId: string;
	status: Status;
	evidence: string;
	blocker?: string;
	exeSha256: string;
	appVersion: string;
	pid: number | null;
	now?: number;
}

function assertSentinelTrustable(i: SentinelInput, blocker: string): void {
	if (!/^[0-9a-f]{64}$/.test(i.exeSha256)) {
		throw new Error("exeSha256 must be 64 lower-case hex characters");
	}
	if (!i.featureId) throw new Error("featureId is empty");
	if (
		(i.status === "pass" || i.status === "fail") &&
		i.evidence.trim() === ""
	) {
		throw new Error(`status ${i.status} needs evidence`);
	}
	if (i.status === "partial" && blocker === "") {
		throw new Error("status partial needs a blocker");
	}
	if (i.status === "pass" && blocker !== "") {
		throw new Error("status pass cannot have a blocker");
	}
}

export function buildSentinel(i: SentinelInput): Sentinel {
	const blocker = (i.blocker ?? "").trim();
	assertSentinelTrustable(i, blocker);
	return {
		featureId: i.featureId,
		os: "linux",
		level: "running-app",
		status: i.status,
		evidence: i.evidence,
		checkedAt: i.now ?? Date.now(),
		appVersion: i.appVersion,
		exeSha256: i.exeSha256,
		pid: i.pid,
		blocker,
	};
}

export function installCandidates(home: string, monoPkgRoot: string): string[] {
	return [
		join(home, ".local", "share", "SigmaShakeDesktop", "SigmaShakeDesktop"),
		"/opt/SigmaShakeDesktop/SigmaShakeDesktop",
		join(monoPkgRoot, "build", "bin", "SigmaShakeDesktop"),
	];
}

export function findInstalledExe(
	candidates: string[],
	exists: (p: string) => boolean,
): string | null {
	for (const c of candidates) if (exists(c)) return c;
	return null;
}

export function primaryRootFromGitFile(text: string | null): string | null {
	if (text === null) return null;
	const m = /^gitdir:\s*(.+?)\s*$/m.exec(text);
	if (!m) return null;
	const idx = m[1].lastIndexOf("/.git/worktrees/");
	return idx > 0 ? m[1].slice(0, idx) : null;
}

export function buildBinWarning(
	exe: string,
	primaryRoot: string | null,
	monoPkgRoot: string,
): string | null {
	const dir = dirname(resolve(exe));
	if (!dir.endsWith("/build/bin")) return null;
	const expected = primaryRoot
		? join(primaryRoot, "sigmashake-desktop-linux", "build", "bin")
		: join(resolve(monoPkgRoot), "build", "bin");
	if (dir === resolve(expected)) return null;
	return (
		`WARNING: the exe ${exe} is in a build/bin directory that is not the primary checkout's (${expected}). ` +
		"The ssg probe hashes the exe under the primary checkout, so it may ignore these sentinels."
	);
}

export function publishDestination(
	home: string,
	sigmashakeHome: string | undefined,
): { dest: string; warning: string | null } {
	const probeDir = join(home, ".sigmashake", "desktop-runtime-evidence");
	const dest = join(
		sigmashakeHome ?? join(home, ".sigmashake"),
		"desktop-runtime-evidence",
	);
	if (resolve(dest) === resolve(probeDir)) return { dest, warning: null };
	return {
		dest,
		warning:
			`WARNING: SIGMASHAKE_HOME puts the sentinels in ${dest}. ` +
			`The ssg probe reads only ${probeDir}, so it will not read these files.`,
	};
}

export interface PublishCheck {
	matchesInstalled: boolean;
	publishAllowed: boolean;
	warning: string | null;
}

export function checkPublish(
	publish: boolean,
	exe: string,
	installed: string | null,
): PublishCheck {
	const same = installed !== null && resolve(exe) === resolve(installed);
	if (same)
		return { matchesInstalled: true, publishAllowed: true, warning: null };
	const where =
		installed === null
			? "no installed exe was found"
			: `the installed exe is ${installed}`;
	const warning =
		`WARNING: --exe ${exe} is not the installed exe (${where}). ` +
		"The ssg probe hashes the installed exe, so it would ignore these sentinels." +
		(publish ? " --publish is refused." : "");
	return { matchesInstalled: false, publishAllowed: false, warning };
}

export interface AttentionFacts {
	selfcheck: SelfCheck | null;
	monitor: NotifyMatch | null;
	mock: MockLog;
	actionSent: boolean;
}

export function evaluateAttention(f: AttentionFacts): {
	toast: Verdict;
	ask: Verdict;
} {
	const sigmaNotifies = f.mock.notifies.filter((n) => n.appName === APP_NAME);
	return {
		toast: evaluateToast(f, sigmaNotifies),
		ask: evaluateAsk(f, sigmaNotifies.length),
	};
}

const NO_SELFCHECK_JSON =
	"the self-check printed no JSON line (the exe may not support --attention-selfcheck)";

function selfcheckToastProblem(sc: SelfCheck | null): string | null {
	if (sc === null) return NO_SELFCHECK_JSON;
	if (!sc.notified || sc.transport !== "dbus") {
		return `the self-check JSON says notified:${sc.notified}, transport:${sc.transport || "none"}`;
	}
	return null;
}

const ACTIVATED_MISSING =
	"the mock sent ActionInvoked(id, 'default') but the self-check did not report activated:true";

function toastMissingReasons(
	f: AttentionFacts,
	sigmaNotifies: MockNotify[],
	firstSummary: string,
): string[] {
	const missing: string[] = [];
	const scProblem = selfcheckToastProblem(f.selfcheck);
	if (scProblem !== null) missing.push(scProblem);
	if (f.monitor === null) {
		missing.push(`dbus-monitor saw no Notify call with app_name ${APP_NAME}`);
	}
	if (sigmaNotifies.length === 0) {
		missing.push(
			`the mock notification server recorded no Notify call with app_name ${APP_NAME}`,
		);
	}
	if (
		f.monitor !== null &&
		sigmaNotifies.length > 0 &&
		!firstSummary.startsWith(f.monitor.summary)
	) {
		missing.push(
			`dbus-monitor summary "${f.monitor.summary}" differs from the mock summary "${firstSummary}"`,
		);
	}
	return missing;
}

function evaluateToast(
	f: AttentionFacts,
	sigmaNotifies: MockNotify[],
): Verdict {
	const sc = f.selfcheck;
	const firstSummary = sigmaNotifies[0]?.summary ?? "";
	const toastMissing = toastMissingReasons(f, sigmaNotifies, firstSummary);
	if (toastMissing.length === 0 && sc !== null) {
		return {
			status: "pass",
			evidence:
				`On a private D-Bus session bus, dbus-monitor and the mock org.freedesktop.Notifications server both saw ` +
				`a Notify call with app_name "${APP_NAME}" and summary "${firstSummary}". ` +
				`The self-check JSON says notified:true, transport:dbus, dbusId:${sc.dbusId}. ` +
				"The mock stands in for the notification daemon, so no banner was drawn on a screen.",
			blocker: "",
		};
	}
	return {
		status: "partial",
		evidence: `Observed: self-check ${sc === null ? "none" : JSON.stringify(sc)}; mock Notify count ${sigmaNotifies.length}.`,
		blocker: toastMissing.join("; "),
	};
}

function askMissingReasons(f: AttentionFacts, notifyCount: number): string[] {
	const sc = f.selfcheck;
	const missing: string[] = [];
	if (sc === null) missing.push("the self-check printed no JSON line");
	if (notifyCount === 0)
		missing.push("the fake daemon row produced no Notify call");
	if (sc !== null && (sc.pollCycles ?? 0) < 2) {
		missing.push(
			"the self-check JSON does not report pollCycles >= 2, so a second poll cycle for the same id was not observed " +
				"(dedup is not proven)",
		);
	}
	if (!f.actionSent)
		missing.push("no Notify call was seen, so ActionInvoked could not be sent");
	if (f.actionSent && sc !== null && !sc.activated)
		missing.push(ACTIVATED_MISSING);
	return missing;
}

function evaluateAsk(f: AttentionFacts, notifyCount: number): Verdict {
	const sc = f.selfcheck;
	const observed =
		`Observed: mock Notify count ${notifyCount}` +
		`, poll cycles ${sc?.pollCycles ?? "not reported"}` +
		`, ActionInvoked sent ${f.actionSent}` +
		`, self-check activated ${sc?.activated ?? "unknown"}.`;
	if (notifyCount > 1) {
		return {
			status: "fail",
			evidence:
				`The fake daemon row (pending:1, one /api/json/pending row) produced ${notifyCount} Notify calls. ` +
				"The poller must notify one time for one approval id. " +
				observed,
			blocker: "the poller notified the same approval id more than one time",
		};
	}
	const askMissing = askMissingReasons(f, notifyCount);
	if (askMissing.length > 0)
		return {
			status: "partial",
			evidence: observed,
			blocker: askMissing.join("; "),
		};
	return {
		status: "pass",
		evidence:
			"The fake daemon row (pending:1, one /api/json/pending row) produced exactly one Notify call. " +
			`A second poll cycle for the same id produced none (dedup, ${sc?.pollCycles} poll cycles). ` +
			"The mock ActionInvoked(id, 'default') made the self-check report activated:true. " +
			"The pulsing tray icon is covered by the internal/tray flash tests and was not observed visually.",
		blocker: "",
	};
}

export function evaluatePosition(
	window: XWindow | null,
	appExit: string | null,
): Verdict {
	const saved = `${SAVED_FRAME.x},${SAVED_FRAME.y} ${SAVED_FRAME.width}x${SAVED_FRAME.height}`;
	if (window === null) {
		return {
			status: "partial",
			evidence: `Saved frame ${saved}. No window named "${WINDOW_NAME}" was found.`,
			blocker: appExit
				? `the app ended before a window named "${WINDOW_NAME}" appeared (${appExit})`
				: `no window named "${WINDOW_NAME}" appeared under Xvfb within ${POSITION_FIND_MS / 1000} s`,
		};
	}
	const actual = `${window.absX},${window.absY} ${window.width}x${window.height}`;
	if (window.absX === SAVED_FRAME.x && window.absY === SAVED_FRAME.y) {
		return {
			status: "pass",
			evidence:
				`X11 backend verified (Xvfb, GDK_BACKEND=x11, no window manager, so the corner is exact): ` +
				`saved frame ${saved}; the window "${WINDOW_NAME}" opened at ${actual} (absolute upper-left corner). ` +
				"Native Wayland cannot place windows: the shell skips position restore there and keeps size. " +
				"This result proves the X11 path only. Acceptance of it for a Wayland host is an orchestrator decision.",
			blocker: "",
		};
	}
	return {
		status: "fail",
		evidence: `Saved frame ${saved}; actual frame ${actual} (window ${window.id}). The restored position differs from the saved position.`,
		blocker: "the window did not open at the saved position",
	};
}

export interface XProps {
	wmClass: string[];
	netWmState: string[];
}

export function parseXprop(text: string): XProps | null {
	if (text.trim() === "" || /^xprop: error/m.test(text)) return null;
	const cls = /^WM_CLASS\(STRING\)\s*=\s*(.*)$/m.exec(text);
	const wmClass = cls
		? [...cls[1].matchAll(/"([^"]*)"/g)].map((m) => m[1])
		: [];
	const st = /^_NET_WM_STATE\(ATOM\)\s*=\s*(.*)$/m.exec(text);
	const netWmState = st
		? st[1]
				.split(",")
				.map((a) => a.trim())
				.filter((a) => a !== "")
		: [];
	return { wmClass, netWmState };
}

export interface XWindowInfo {
	mapState: string;
	rootId: string | null;
	parentId: string | null;
}

export function xwininfoIdCmd(id: string): string[] {
	return ["xwininfo", "-id", id, "-stats", "-tree"];
}

export function parseXwininfoId(text: string): XWindowInfo | null {
	const ms = /Map State:\s*(\S+)/.exec(text);
	if (!ms) return null;
	const root = /Root window id:\s*(0x[0-9a-fA-F]+)/.exec(text);
	const parent = /Parent window id:\s*(0x[0-9a-fA-F]+)/.exec(text);
	return {
		mapState: ms[1],
		rootId: root ? root[1].toLowerCase() : null,
		parentId: parent ? parent[1].toLowerCase() : null,
	};
}

export interface TaskbarFacts {
	window: XWindow | null;
	appExit: string | null;
	xprop: string | null;
	info: string | null;
	missingTools: string[];
}

const SKIP_TASKBAR = "_NET_WM_STATE_SKIP_TASKBAR";

export function evaluateTaskbar(f: TaskbarFacts): Verdict {
	if (f.window === null) {
		return {
			status: "partial",
			evidence: `No X11 window named "${WINDOW_NAME}" was found, so no window property was read.`,
			blocker: f.appExit
				? `the app ended before a window named "${WINDOW_NAME}" appeared (${f.appExit})`
				: `no window named "${WINDOW_NAME}" appeared under Xvfb within ${POSITION_FIND_MS / 1000} s`,
		};
	}
	const w = f.window;
	if (f.missingTools.length > 0) {
		return {
			status: "partial",
			evidence: `The window ${w.id} "${WINDOW_NAME}" was found. Its properties were not read.`,
			blocker: `missing tool: ${f.missingTools.join(", ")}`,
		};
	}
	const props = f.xprop === null ? null : parseXprop(f.xprop);
	const info = f.info === null ? null : parseXwininfoId(f.info);
	if (props === null || info === null) {
		return {
			status: "partial",
			evidence: `The window ${w.id} "${WINDOW_NAME}" was found. xprop or xwininfo gave no usable text for it.`,
			blocker: `the X11 properties of window ${w.id} could not be read (${props === null ? "xprop" : "xwininfo"} gave no usable text)`,
		};
	}
	return judgeTaskbarHints(w, props, info);
}

function judgeTaskbarHints(
	w: XWindow,
	props: XProps,
	info: XWindowInfo,
): Verdict {
	const seen = `Window ${w.id} "${WINDOW_NAME}": Map State ${info.mapState}, WM_CLASS [${props.wmClass.join(", ")}], _NET_WM_STATE [${props.netWmState.join(", ")}], parent ${info.parentId ?? "unknown"}, root ${info.rootId ?? "unknown"}.`;
	if (props.netWmState.includes(SKIP_TASKBAR)) {
		return {
			status: "fail",
			evidence: `${seen} The window asks the taskbar to skip it.`,
			blocker: `the window has ${SKIP_TASKBAR}`,
		};
	}
	if (props.wmClass.length === 0) {
		return {
			status: "fail",
			evidence: `${seen} The window has no WM_CLASS, so a taskbar cannot group it or find its icon.`,
			blocker: "the window has no WM_CLASS",
		};
	}
	if (info.mapState !== "IsViewable") {
		return {
			status: "partial",
			evidence: seen,
			blocker: `the window is not mapped (Map State ${info.mapState})`,
		};
	}
	if (
		info.parentId === null ||
		info.rootId === null ||
		info.parentId !== info.rootId
	) {
		return {
			status: "partial",
			evidence: seen,
			blocker:
				"the window is not seen as a top-level window (its parent is not the root window)",
		};
	}
	return {
		status: "pass",
		evidence:
			`${seen} The window is mapped, is a top-level window (its parent is the root window), has a WM_CLASS, ` +
			`and has no ${SKIP_TASKBAR}. These are the hints that a taskbar or dock reads. ` +
			"No window manager runs under Xvfb, so no taskbar entry was drawn or observed.",
		blocker: "",
	};
}

export function countFocusMarkers(logText: string): number {
	return logText.split("\n").filter((l) => l.includes(FOCUS_LOG_MARKER)).length;
}

export interface ClickFacts {
	selfcheck: SelfCheck | null;
	actionSent: boolean;
	selfStderr: string;
	runningWindow: boolean;
	runningAlive: boolean;
	markersBefore: number;
	markersAfter: number;
}

function clickChainMissing(f: ClickFacts): string[] {
	const sc = f.selfcheck;
	const chain: string[] = [];
	const scProblem = selfcheckToastProblem(sc);
	if (scProblem !== null) chain.push(scProblem);
	if (!f.actionSent)
		chain.push("no Notify call was seen, so ActionInvoked could not be sent");
	if (sc !== null && f.actionSent && sc.activated !== true)
		chain.push(ACTIVATED_MISSING);
	return chain;
}

function clickTargetMissing(f: ClickFacts, forwardFailed: boolean): string[] {
	const target: string[] = [];
	if (!f.runningWindow)
		target.push(
			`the running instance had no window named "${WINDOW_NAME}", so there was no window to focus`,
		);
	if (!f.runningAlive)
		target.push("the running instance was not alive after the click");
	if (forwardFailed)
		target.push(
			"the self-check could not forward the click to the running instance",
		);
	return target;
}

export function evaluateClick(f: ClickFacts): Verdict {
	const sc = f.selfcheck;
	const forwardFailed = f.selfStderr.includes(FORWARD_ERROR_TEXT);
	const markerSeen = f.markersAfter > f.markersBefore;
	const observed =
		`Observed: self-check ${sc === null ? "none" : JSON.stringify(sc)}; ActionInvoked sent ${f.actionSent}` +
		`; running instance window ${f.runningWindow}, alive after the click ${f.runningAlive}` +
		`; forward error ${forwardFailed}; focus markers in the app log ${f.markersBefore} before, ${f.markersAfter} after.`;

	const missing = [
		...clickChainMissing(f),
		...clickTargetMissing(f, forwardFailed),
	];
	if (missing.length === 0 && markerSeen) {
		return {
			status: "pass",
			evidence:
				"The self-check showed the toast on a private D-Bus session bus. The mock sent ActionInvoked(id, 'default') and the self-check JSON says activated:true. " +
				"The self-check forwarded the click to the running instance, which has a window, and the running instance wrote the focus marker to its log " +
				`(${f.markersBefore} before, ${f.markersAfter} after), so its real window-focus callback was reached. ` +
				"No window manager runs under Xvfb, so a raised window was not observed.",
			blocker: "",
		};
	}
	if (missing.length === 0) {
		return {
			status: "partial",
			evidence:
				`${observed} The click reached the activation hook of the self-check (activated:true) and the forward to the running instance gave no error. ` +
				"This proves the callback chain up to the focus request only.",
			blocker:
				"a raised window was not observed, and the running instance wrote no focus marker to its log, so it is not shown that its window-focus callback ran",
		};
	}
	return { status: "partial", evidence: observed, blocker: missing.join("; ") };
}

function sha256File(path: string): string {
	return createHash("sha256").update(readFileSync(path)).digest("hex");
}

function packageVersion(): string {
	const v = JSON.parse(readFileSync(join(pkgRoot, "package.json"), "utf8")) as {
		version?: unknown;
	};
	return typeof v.version === "string" ? v.version : "unknown";
}

function childEnv(
	work: string,
	extra: Record<string, string>,
): Record<string, string> {
	const home = join(work, "home");
	const run = join(work, "run");
	mkdirSync(join(home, ".sigmashake"), { recursive: true });
	mkdirSync(run, { recursive: true, mode: 0o700 });
	mkdirSync(join(work, "tmp"), { recursive: true });
	return {
		PATH: process.env.PATH ?? "/usr/bin:/bin",
		LC_ALL: "C",
		HOME: home,
		XDG_CONFIG_HOME: join(home, ".config"),
		XDG_DATA_HOME: join(home, ".local", "share"),
		XDG_CACHE_HOME: join(home, ".cache"),
		XDG_RUNTIME_DIR: run,
		TMPDIR: join(work, "tmp"),
		SIGMASHAKE_HOME: join(home, ".sigmashake"),
		SIGMASHAKE_TEST_DIR: work,
		SSG_BIN: STUB_SSG,
		GDK_BACKEND: "x11",
		NO_AT_BRIDGE: "1",
		LIBGL_ALWAYS_SOFTWARE: "1",
		WEBKIT_DISABLE_COMPOSITING_MODE: "1",
		WEBKIT_DISABLE_DMABUF_RENDERER: "1",
		WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS: "1",
		...extra,
	};
}

async function readFirstLine(
	stream: ReadableStream<Uint8Array>,
	ms: number,
): Promise<string | null> {
	const reader = stream.getReader();
	const dec = new TextDecoder();
	let buf = "";
	const deadline = Date.now() + ms;
	try {
		while (Date.now() < deadline) {
			const left = deadline - Date.now();
			const r = await Promise.race([
				reader.read(),
				Bun.sleep(left).then(() => null),
			]);
			if (r === null || r.done) return null;
			buf += dec.decode(r.value);
			const nl = buf.indexOf("\n");
			if (nl >= 0) return buf.slice(0, nl);
		}
		return null;
	} finally {
		try {
			reader.releaseLock();
		} catch {}
	}
}

interface Bus {
	address: string;
	stop: () => Promise<void>;
}

async function startBus(
	work: string,
	env: Record<string, string>,
): Promise<Bus> {
	const conf = join(work, "bus.conf");
	writeFileSync(
		conf,
		`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"\n` +
			` "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">\n` +
			`<busconfig><type>session</type><listen>unix:tmpdir=${work}</listen><auth>EXTERNAL</auth>\n` +
			`<policy context="default"><allow send_destination="*" eavesdrop="true"/>` +
			`<allow eavesdrop="true"/><allow own="*"/></policy></busconfig>\n`,
	);
	const p = Bun.spawn(
		[
			"dbus-daemon",
			`--config-file=${conf}`,
			"--nofork",
			"--nopidfile",
			"--print-address=1",
		],
		{ env, stdout: "pipe", stderr: "ignore" },
	);
	const line = await readFirstLine(p.stdout, 10_000);
	if (line === null || line.trim() === "") {
		p.kill();
		throw new Error("dbus-daemon printed no address");
	}
	return {
		address: line.trim(),
		stop: async () => {
			p.kill();
			await p.exited;
		},
	};
}

function head(path: string, n: number): string {
	try {
		return readFileSync(path, "utf8").slice(0, n).replace(/\s+/g, " ").trim();
	} catch {
		return "";
	}
}

function tail(path: string, n = 600): string {
	try {
		const t = readFileSync(path, "utf8");
		return t.length > n ? t.slice(-n) : t;
	} catch {
		return "";
	}
}

function readIf(path: string): string {
	try {
		return readFileSync(path, "utf8");
	} catch {
		return "";
	}
}

async function pumpAction(
	done: { exited: boolean },
	mockLog: string,
	control: string,
): Promise<boolean> {
	let sent = false;
	let firstNotifyAt = 0;
	const deadline = Date.now() + 35_000;
	while (!done.exited && Date.now() < deadline) {
		await Bun.sleep(100);
		const log = parseMockLog(readIf(mockLog));
		const first = log.notifies.find((n) => n.appName === APP_NAME);
		if (first && firstNotifyAt === 0) firstNotifyAt = Date.now();
		if (first && !sent && Date.now() - firstNotifyAt >= ACTION_DELAY_MS) {
			writeFileSync(control, String(log.notifies[log.notifies.length - 1].id));
			sent = true;
		}
	}
	return sent;
}

interface AttentionRaw {
	selfStdout: string;
	selfStderrTail: string;
	exitCode: number | null;
	pid: number | null;
	monitorText: string;
	mockText: string;
	actionSent: boolean;
}

async function innerAttention(
	exe: string,
	work: string,
	resultPath: string,
): Promise<void> {
	const base = childEnv(work, {});
	const bus = await startBus(work, base);
	const env = { ...base, DBUS_SESSION_BUS_ADDRESS: bus.address };
	const mockLog = join(work, "mock.jsonl");
	const control = join(work, "mock.control");
	const monFile = join(work, "monitor.txt");
	const selfOut = join(work, "selfcheck.out");
	const selfErr = join(work, "selfcheck.err");
	const raw: AttentionRaw = {
		selfStdout: "",
		selfStderrTail: "",
		exitCode: null,
		pid: null,
		monitorText: "",
		mockText: "",
		actionSent: false,
	};
	const mock = Bun.spawn(
		["python3", "-I", MOCK_SERVER, "--log", mockLog, "--control", control],
		{
			env,
			stdout: "pipe",
			stderr: "inherit",
		},
	);
	let monitor: ReturnType<typeof Bun.spawn> | null = null;
	try {
		const ready = await readFirstLine(mock.stdout, 10_000);
		if (ready?.trim() !== "ready")
			throw new Error("the mock notification server did not start");

		monitor = Bun.spawn(
			[
				"dbus-monitor",
				"--address",
				bus.address,
				"type='method_call',interface='org.freedesktop.Notifications',member='Notify'",
			],
			{ env, stdout: Bun.file(monFile), stderr: "ignore" },
		);
		for (let i = 0; i < 30 && readIf(monFile) === ""; i++) await Bun.sleep(100);

		const app = Bun.spawn(
			[
				exe,
				"--attention-selfcheck",
				"--wait-activation",
				SELFCHECK_WAIT,
				"--poll-cycles",
				String(POLL_CYCLES),
			],
			{ env, stdout: Bun.file(selfOut), stderr: Bun.file(selfErr) },
		);
		raw.pid = app.pid;
		const done = { exited: false };
		void app.exited.then(() => {
			done.exited = true;
		});
		raw.actionSent = await pumpAction(done, mockLog, control);
		if (!done.exited) {
			app.kill(15);
			await Promise.race([app.exited, Bun.sleep(3000)]);
			app.kill(9);
		}
		raw.exitCode = await app.exited;
		await Bun.sleep(300);
	} finally {
		if (monitor) {
			monitor.kill();
			await monitor.exited;
		}
		mock.kill();
		await mock.exited;
		await bus.stop();
		raw.selfStdout = readIf(selfOut);
		raw.selfStderrTail = tail(selfErr);
		raw.monitorText = readIf(monFile);
		raw.mockText = readIf(mockLog);
		writeFileSync(resultPath, JSON.stringify(raw));
	}
}

interface PositionRaw {
	window: XWindow | null;
	appExit: string | null;
	pid: number | null;
	logTail: string;
	xprop: string | null;
	xinfo: string | null;
}

function readXProps(
	id: string,
	env: Record<string, string>,
): { xprop: string | null; xinfo: string | null } {
	const run = (cmd: string[]): string | null => {
		try {
			const r = Bun.spawnSync(cmd, { env, stdout: "pipe", stderr: "ignore" });
			return r.exitCode === 0 ? r.stdout.toString() : null;
		} catch {
			return null;
		}
	};
	return { xprop: run(["xprop", "-id", id]), xinfo: run(xwininfoIdCmd(id)) };
}

async function collectPosition(
	raw: PositionRaw,
	env: Record<string, string>,
	appErr: string,
	state: { exitCode: number | null },
): Promise<void> {
	await pollPositionWindow(raw, env, state);
	if (raw.window === null && state.exitCode !== null) {
		raw.appExit = `exit code ${state.exitCode}; stderr start: ${head(appErr, 300)}`;
	}
	if (raw.window !== null && state.exitCode === null) {
		const p = readXProps(raw.window.id, env);
		raw.xprop = p.xprop;
		raw.xinfo = p.xinfo;
	}
}

async function pollPositionWindow(
	raw: PositionRaw,
	env: Record<string, string>,
	state: { exitCode: number | null },
): Promise<void> {
	const deadline = Date.now() + POSITION_FIND_MS;
	while (Date.now() < deadline) {
		await Bun.sleep(250);
		const w = findWindow(env);
		if (w) raw.window = w;
		if (w && w.absX === SAVED_FRAME.x && w.absY === SAVED_FRAME.y) break;
		if (state.exitCode !== null && !w) break;
	}
}

async function innerPosition(
	exe: string,
	work: string,
	resultPath: string,
): Promise<void> {
	const display = process.env.DISPLAY ?? "";
	const base = childEnv(work, {
		DISPLAY: display,
		XAUTHORITY: process.env.XAUTHORITY ?? "",
	});
	const bus = await startBus(work, base);
	const env = { ...base, DBUS_SESSION_BUS_ADDRESS: bus.address };
	const appOut = join(work, "app.out");
	const appErr = join(work, "app.err");
	const raw: PositionRaw = {
		window: null,
		appExit: null,
		pid: null,
		logTail: "",
		xprop: null,
		xinfo: null,
	};
	const app = Bun.spawn([exe], {
		env,
		stdout: Bun.file(appOut),
		stderr: Bun.file(appErr),
	});
	raw.pid = app.pid;
	const state: { exitCode: number | null } = { exitCode: null };
	void app.exited.then((c) => {
		state.exitCode = c;
	});
	try {
		await collectPosition(raw, env, appErr, state);
	} finally {
		app.kill(15);
		await Promise.race([app.exited, Bun.sleep(3000)]);
		app.kill(9);
		await bus.stop();
		raw.logTail = tail(appErr, 400);
		writeFileSync(resultPath, JSON.stringify(raw));
	}
}

interface ClickRaw {
	selfStdout: string;
	selfStderr: string;
	actionSent: boolean;
	pid: number | null;
	runningWindow: boolean;
	runningAlive: boolean;
	appExit: string | null;
	markersBefore: number;
	markersAfter: number;
}

function readAppLogs(sigmashakeHome: string): string {
	try {
		return readdirSync(sigmashakeHome)
			.filter((n) => /^desktop\..*\.log$/.test(n))
			.sort()
			.map((n) => readIf(join(sigmashakeHome, n)))
			.join("");
	} catch {
		return "";
	}
}

function findWindow(env: Record<string, string>): XWindow | null {
	const r = Bun.spawnSync(["xwininfo", "-root", "-tree"], {
		env,
		stdout: "pipe",
		stderr: "ignore",
	});
	return parseXwininfoTree(r.stdout.toString());
}

interface ClickRun {
	exe: string;
	env: Record<string, string>;
	raw: ClickRaw;
	sigHome: string;
	selfOut: string;
	selfErr: string;
	mockLog: string;
	control: string;
	appState: { exitCode: number | null };
}

async function clickViaSelfcheck(c: ClickRun): Promise<void> {
	const { exe, env, raw, sigHome } = c;
	raw.markersBefore = countFocusMarkers(readAppLogs(sigHome));
	const sc = Bun.spawn(
		[
			exe,
			"--attention-selfcheck",
			"--wait-activation",
			SELFCHECK_WAIT,
			"--poll-cycles",
			"1",
			"--focus-running",
		],
		{ env, stdout: Bun.file(c.selfOut), stderr: Bun.file(c.selfErr) },
	);
	const done = { exited: false };
	void sc.exited.then(() => {
		done.exited = true;
	});
	raw.actionSent = await pumpAction(done, c.mockLog, c.control);
	if (!done.exited) {
		sc.kill(15);
		await Promise.race([sc.exited, Bun.sleep(3000)]);
		sc.kill(9);
	}
	await sc.exited;
	await Bun.sleep(1000);
	raw.markersAfter = countFocusMarkers(readAppLogs(sigHome));
	raw.runningAlive = c.appState.exitCode === null;
	raw.runningWindow = findWindow(env) !== null;
}

async function waitForRunningInstance(
	env: Record<string, string>,
	focusSocket: string,
	appState: { exitCode: number | null },
): Promise<void> {
	const findDeadline = Date.now() + CLICK_FIND_MS;
	while (Date.now() < findDeadline && appState.exitCode === null) {
		await Bun.sleep(250);
		if (findWindow(env) !== null && existsSync(focusSocket)) break;
	}
}

async function innerClick(
	exe: string,
	work: string,
	resultPath: string,
): Promise<void> {
	const base = childEnv(work, {
		DISPLAY: process.env.DISPLAY ?? "",
		XAUTHORITY: process.env.XAUTHORITY ?? "",
	});
	const bus = await startBus(work, base);
	const env = { ...base, DBUS_SESSION_BUS_ADDRESS: bus.address };
	const sigHome = base.SIGMASHAKE_HOME;
	const focusSocket = join(sigHome, "desktop.sock");
	const mockLog = join(work, "mock.jsonl");
	const control = join(work, "mock.control");
	const appOut = join(work, "app.out");
	const appErr = join(work, "app.err");
	const selfOut = join(work, "selfcheck.out");
	const selfErr = join(work, "selfcheck.err");
	const raw: ClickRaw = {
		selfStdout: "",
		selfStderr: "",
		actionSent: false,
		pid: null,
		runningWindow: false,
		runningAlive: false,
		appExit: null,
		markersBefore: 0,
		markersAfter: 0,
	};
	const mock = Bun.spawn(
		["python3", "-I", MOCK_SERVER, "--log", mockLog, "--control", control],
		{
			env,
			stdout: "pipe",
			stderr: "inherit",
		},
	);
	const app = Bun.spawn([exe], {
		env,
		stdout: Bun.file(appOut),
		stderr: Bun.file(appErr),
	});
	raw.pid = app.pid;
	const appState: { exitCode: number | null } = { exitCode: null };
	void app.exited.then((c) => {
		appState.exitCode = c;
	});
	try {
		const ready = await readFirstLine(mock.stdout, 10_000);
		if (ready?.trim() !== "ready")
			throw new Error("the mock notification server did not start");

		await waitForRunningInstance(env, focusSocket, appState);
		raw.runningWindow = findWindow(env) !== null;
		if (appState.exitCode !== null) {
			raw.appExit = `exit code ${appState.exitCode}; stderr start: ${head(appErr, 300)}`;
		}
		if (
			!raw.runningWindow ||
			!existsSync(focusSocket) ||
			appState.exitCode !== null
		)
			return;

		await clickViaSelfcheck({
			exe,
			env,
			raw,
			sigHome,
			selfOut,
			selfErr,
			mockLog,
			control,
			appState,
		});
	} finally {
		app.kill(15);
		await Promise.race([app.exited, Bun.sleep(3000)]);
		app.kill(9);
		mock.kill();
		await mock.exited;
		await bus.stop();
		raw.selfStdout = readIf(selfOut);
		raw.selfStderr = tail(selfErr, 2000);
		writeFileSync(resultPath, JSON.stringify(raw));
	}
}

const NS_ARGS = [
	"unshare",
	"--user",
	"--map-root-user",
	"--net",
	"--pid",
	"--fork",
	"--mount-proc",
	"--kill-child",
];

function nsAvailable(): boolean {
	const r = Bun.spawnSync([...NS_ARGS, "true"], {
		stdout: "ignore",
		stderr: "ignore",
	});
	return r.exitCode === 0;
}

function runInNamespace(inner: string[], seconds: number): number {
	const r = Bun.spawnSync(
		[
			"timeout",
			"--signal=TERM",
			String(seconds),
			...NS_ARGS,
			"sh",
			"-c",
			'trap "exit 143" TERM INT; ip link set lo up || exit 1; "$@" & wait $!; exit $?',
			"sh",
			...inner,
		],
		{
			stdout: "inherit",
			stderr: "inherit",
			env: {
				PATH: process.env.PATH ?? "/usr/bin:/bin",
				HOME: process.env.HOME ?? homedir(),
			},
		},
	);
	return r.exitCode ?? -1;
}

function missingTools(names: string[]): string[] {
	return names.filter((n) => Bun.which(n) === null);
}

interface Args {
	mode: "attention" | "position" | "click" | "all";
	exe: string | null;
	out: string | null;
	publish: boolean;
	keep: boolean;
}

function applyFlag(a: Args, argv: string[], i: number): number {
	const t = argv[i];
	if (t === "--publish") {
		a.publish = true;
		return i;
	}
	if (t === "--keep") {
		a.keep = true;
		return i;
	}
	if (t !== "--exe" && t !== "--out") throw new Error(`unknown argument ${t}`);
	const v = argv[i + 1];
	if (!v) throw new Error(`${t} needs a value`);
	if (t === "--exe") a.exe = v;
	else a.out = v;
	return i + 1;
}

export function parseArgs(argv: string[]): Args {
	const mode = argv[0];
	if (
		mode !== "attention" &&
		mode !== "position" &&
		mode !== "click" &&
		mode !== "all"
	) {
		throw new Error(
			"usage: runtime-evidence.ts <attention|position|click|all> [--exe <path>] [--out <dir>] [--publish] [--keep]",
		);
	}
	const a: Args = { mode, exe: null, out: null, publish: false, keep: false };
	for (let i = 1; i < argv.length; i++) i = applyFlag(a, argv, i);
	return a;
}

function blocked(blocker: string): Verdict {
	return { status: "partial", evidence: "The check did not run.", blocker };
}

function readResult<T>(path: string): T | null {
	try {
		return JSON.parse(readFileSync(path, "utf8")) as T;
	} catch {
		return null;
	}
}

function runAttention(
	exe: string,
	scratch: string,
): { toast: Verdict; ask: Verdict; pid: number | null } {
	const work = join(scratch, "attention");
	mkdirSync(work, { recursive: true });
	const result = join(work, "result.json");
	const missing = missingTools([
		"dbus-daemon",
		"dbus-monitor",
		"python3",
		"timeout",
		"unshare",
		"ip",
	]);
	if (missing.length > 0) {
		const v = blocked(`missing tool: ${missing.join(", ")}`);
		return { toast: v, ask: v, pid: null };
	}
	const code = runInNamespace(
		[process.execPath, SELF, "__inner", "attention", exe, work, result],
		ATTENTION_TIMEOUT_S,
	);
	const raw = readResult<AttentionRaw>(result);
	if (raw === null) {
		const v = blocked(
			`the attention run wrote no result (exit ${code}; the time limit is ${ATTENTION_TIMEOUT_S} s)`,
		);
		return { toast: v, ask: v, pid: null };
	}
	const facts: AttentionFacts = {
		selfcheck: parseSelfCheckOutput(raw.selfStdout),
		monitor: parseDbusMonitorNotify(raw.monitorText, APP_NAME),
		mock: parseMockLog(raw.mockText),
		actionSent: raw.actionSent,
	};
	const out = evaluateAttention(facts);
	if (facts.selfcheck === null && raw.selfStderrTail.trim() !== "") {
		out.toast.blocker += `; exe stderr tail: ${raw.selfStderrTail.trim().slice(-300)}`;
		out.ask.blocker += `; exe stderr tail: ${raw.selfStderrTail.trim().slice(-300)}`;
	}
	return { ...out, pid: raw.pid };
}

function stageExeCopy(exe: string, exeSha: string, work: string): string {
	const install = join(work, "install");
	mkdirSync(join(install, "binaries"), { recursive: true });
	const copy = join(install, "SigmaShakeDesktop");
	copyFileSync(exe, copy);
	chmodSync(copy, 0o755);
	if (sha256File(copy) !== exeSha)
		throw new Error("the scratch copy of the exe has a different SHA-256");
	copyFileSync(STUB_SSG, join(install, "binaries", "ssg"));
	chmodSync(join(install, "binaries", "ssg"), 0o755);
	return copy;
}

function runPosition(
	exe: string,
	exeSha: string,
	scratch: string,
): { verdict: Verdict; taskbar: Verdict; pid: number | null } {
	const work = join(scratch, "position");
	mkdirSync(work, { recursive: true });
	const missing = missingTools([
		"xvfb-run",
		"xwininfo",
		"dbus-daemon",
		"timeout",
		"unshare",
		"ip",
	]);
	if (missing.length > 0) {
		const v = blocked(`missing tool: ${missing.join(", ")}`);
		return { verdict: v, taskbar: v, pid: null };
	}
	const copy = stageExeCopy(exe, exeSha, work);

	childEnv(work, {});
	writeFileSync(
		join(work, "home", ".sigmashake", "desktop-window-state.json"),
		JSON.stringify({ version: 1, windows: { dashboard: SAVED_FRAME } }),
	);

	const result = join(work, "result.json");
	const code = runInNamespaceX([
		process.execPath,
		SELF,
		"__inner",
		"position",
		copy,
		work,
		result,
	]);
	const raw = readResult<PositionRaw>(result);
	if (raw === null) {
		const v = blocked(
			`the position run wrote no result (exit ${code}; the time limit is ${POSITION_TIMEOUT_S} s)`,
		);
		return { verdict: v, taskbar: v, pid: null };
	}
	const taskbar = evaluateTaskbar({
		window: raw.window,
		appExit: raw.appExit,
		xprop: raw.xprop ?? null,
		info: raw.xinfo ?? null,
		missingTools: missingTools(["xprop"]),
	});
	return {
		verdict: evaluatePosition(raw.window, raw.appExit),
		taskbar,
		pid: raw.pid,
	};
}

function runClick(
	exe: string,
	exeSha: string,
	scratch: string,
): { verdict: Verdict; pid: number | null } {
	const work = join(scratch, "click");
	mkdirSync(work, { recursive: true });
	const missing = missingTools([
		"xvfb-run",
		"xwininfo",
		"dbus-daemon",
		"python3",
		"timeout",
		"unshare",
		"ip",
	]);
	if (missing.length > 0)
		return {
			verdict: blocked(`missing tool: ${missing.join(", ")}`),
			pid: null,
		};
	const copy = stageExeCopy(exe, exeSha, work);
	const result = join(work, "result.json");
	const code = runInNamespace(
		[
			"xvfb-run",
			"-a",
			"-s",
			"-screen 0 1280x800x24",
			process.execPath,
			SELF,
			"__inner",
			"click",
			copy,
			work,
			result,
		],
		CLICK_TIMEOUT_S,
	);
	const raw = readResult<ClickRaw>(result);
	if (raw === null) {
		return {
			verdict: blocked(
				`the click run wrote no result (exit ${code}; the time limit is ${CLICK_TIMEOUT_S} s)`,
			),
			pid: null,
		};
	}
	const verdict = evaluateClick({
		selfcheck: parseSelfCheckOutput(raw.selfStdout),
		actionSent: raw.actionSent,
		selfStderr: raw.selfStderr,
		runningWindow: raw.runningWindow,
		runningAlive: raw.runningAlive,
		markersBefore: raw.markersBefore,
		markersAfter: raw.markersAfter,
	});
	if (raw.appExit)
		verdict.blocker += `${verdict.blocker ? "; " : ""}the running instance ended (${raw.appExit})`;
	return { verdict, pid: raw.pid };
}

function runInNamespaceX(inner: string[]): number {
	return runInNamespace(
		["xvfb-run", "-a", "-s", "-screen 0 1280x800x24", ...inner],
		POSITION_TIMEOUT_S,
	);
}

function warnPrimaryBuildBin(exe: string): void {
	let gitFile: string | null = null;
	try {
		gitFile = readFileSync(join(pkgRoot, "..", ".git"), "utf8");
	} catch {
		gitFile = null;
	}
	const primary =
		process.env.SSG_MONOREPO_ROOT || primaryRootFromGitFile(gitFile);
	const bw = buildBinWarning(exe, primary, pkgRoot);
	if (bw) console.error(bw);
}

interface RunPlan {
	attention: boolean;
	position: boolean;
	click: boolean;
}

const NS_UNAVAILABLE =
	"a private user, network, PID and mount namespace (unshare) is not available; the run is refused so that a stray Desktop cannot reach the live ssg serve on ports 5599-5603";

function collectSentinels(
	plan: RunPlan,
	exe: string,
	exeSha: string,
	scratch: string,
	add: (featureId: string, v: Verdict, pid: number | null) => void,
): void {
	if (!nsAvailable()) {
		const v = blocked(NS_UNAVAILABLE);
		if (plan.attention) {
			add(FEATURE_TOAST, v, null);
			add(FEATURE_ASK, v, null);
		}
		if (plan.position) {
			add(FEATURE_POSITION, v, null);
			add(FEATURE_TASKBAR, v, null);
		}
		if (plan.click) add(FEATURE_CLICK, v, null);
		return;
	}
	if (plan.attention) {
		const r = runAttention(exe, scratch);
		add(FEATURE_TOAST, r.toast, r.pid);
		add(FEATURE_ASK, r.ask, r.pid);
	}
	if (plan.position) {
		const r = runPosition(exe, exeSha, scratch);
		add(FEATURE_POSITION, r.verdict, r.pid);
		add(FEATURE_TASKBAR, r.taskbar, r.pid);
	}
	if (plan.click) {
		const r = runClick(exe, exeSha, scratch);
		add(FEATURE_CLICK, r.verdict, r.pid);
	}
}

function publishSentinels(
	home: string,
	out: string,
	sentinels: Sentinel[],
): void {
	const { dest, warning: destWarning } = publishDestination(
		home,
		process.env.SIGMASHAKE_HOME,
	);
	if (destWarning) console.error(destWarning);
	mkdirSync(dest, { recursive: true });
	for (const s of sentinels) {
		const target = join(dest, `${s.featureId}.json`);
		copyFileSync(join(out, `${s.featureId}.json`), target);
		chmodSync(target, 0o600);
	}
	console.log(`published ${sentinels.length} sentinel(s) to ${dest}`);
}

function refusePublish(
	args: Args,
	exe: string,
	installed: string | null,
): number | null {
	const pc = checkPublish(args.publish, exe, installed);
	if (pc.warning) console.error(pc.warning);
	if (args.publish && !pc.publishAllowed) return 2;
	if (args.publish) warnPrimaryBuildBin(exe);
	return null;
}

function planFor(mode: Args["mode"]): RunPlan {
	return {
		attention: mode === "attention" || mode === "all",
		position: mode === "position" || mode === "all",
		click: mode === "click" || mode === "all",
	};
}

function writeSentinels(out: string, sentinels: Sentinel[]): void {
	for (const s of sentinels) {
		writeFileSync(
			join(out, `${s.featureId}.json`),
			JSON.stringify(s, null, 2) + "\n",
		);
		console.log(
			`${s.featureId}: ${s.status}${s.blocker ? ` (${s.blocker})` : ""}`,
		);
	}
	console.log(`sentinels written to ${out}`);
}

function selectExe(args: Args, installed: string | null): string | null {
	const exe = args.exe ? resolve(args.exe) : installed;
	if (exe === null || !existsSync(exe)) {
		console.error(
			`no exe to run (${exe ?? "no installed Desktop found"}). Install the build, or pass --exe.`,
		);
		return null;
	}
	return exe;
}

function main(): number {
	let args: Args;
	try {
		args = parseArgs(process.argv.slice(2));
	} catch (e) {
		console.error((e as Error).message);
		return 2;
	}
	const home = process.env.HOME ?? homedir();
	const installed = findInstalledExe(
		installCandidates(home, pkgRoot),
		existsSync,
	);
	const exe = selectExe(args, installed);
	if (exe === null) return 2;
	const refused = refusePublish(args, exe, installed);
	if (refused !== null) return refused;

	const exeSha = sha256File(exe);
	const version = packageVersion();
	const out = args.out
		? resolve(args.out)
		: mkdtempSync(join(tmpdir(), "ssg-rtev-out-"));
	mkdirSync(out, { recursive: true });
	const scratch = mkdtempSync(join(tmpdir(), "ssg-rtev-"));

	const sentinels: Sentinel[] = [];
	const add = (featureId: string, v: Verdict, pid: number | null) =>
		sentinels.push(
			buildSentinel({
				featureId,
				status: v.status,
				evidence: v.evidence,
				blocker: v.blocker,
				exeSha256: exeSha,
				appVersion: version,
				pid,
			}),
		);
	try {
		collectSentinels(planFor(args.mode), exe, exeSha, scratch, add);
	} finally {
		if (!args.keep) rmSync(scratch, { recursive: true, force: true });
		else console.error(`scratch kept: ${scratch}`);
	}

	writeSentinels(out, sentinels);
	if (args.publish) publishSentinels(home, out, sentinels);
	return sentinels.some((s) => s.status === "fail") ? 1 : 0;
}

if (import.meta.main) {
	const argv = process.argv.slice(2);
	if (argv[0] === "__inner") {
		const [, kind, exe, work, result] = argv;
		const run =
			kind === "attention"
				? innerAttention
				: kind === "click"
					? innerClick
					: innerPosition;
		run(exe, work, result).then(
			() => process.exit(0),
			(e: unknown) => {
				console.error(`inner run failed: ${(e as Error).message}`);
				process.exit(1);
			},
		);
	} else {
		process.exit(main());
	}
}
