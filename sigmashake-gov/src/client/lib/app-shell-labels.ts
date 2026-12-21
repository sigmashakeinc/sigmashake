import type { StatusPillProps } from "../components/ui/badge";
import { DECISION_COLOR } from "../components/ui/tone";
import type { SsgMode } from "../hooks/useSsgMode";

export type PillTone = NonNullable<StatusPillProps["tone"]>;

export function lookup<T>(
	table: Readonly<Record<string, T>>,
	key: string,
	fallback: T,
): T {
	if (!Object.hasOwn(table, key)) return fallback;
	return table[key] as T;
}

export interface DaemonView {
	tone: PillTone;
	pulse: boolean;
	short: string;
	full: string;
}

const DAEMON_STOPPED_VIEW: DaemonView = {
	tone: "bad",
	pulse: false,
	short: "Offline",
	full: "Daemon stopped",
};

export function daemonView(
	status: string,
	countdown: string | null,
): DaemonView {
	const wait = countdown ?? "…";
	const views: Record<string, DaemonView> = {
		running: {
			tone: "ok",
			pulse: false,
			short: "Daemon",
			full: "Daemon running",
		},
		starting: {
			tone: "warn",
			pulse: true,
			short: "Booting",
			full: "Daemon starting…",
		},
		degraded: {
			tone: "warn",
			pulse: true,
			short: `Retry ${wait}`,
			full: `Daemon hibernating — retry in ${wait}`,
		},
		error: {
			tone: "bad",
			pulse: false,
			short: "Error",
			full: "Daemon error",
		},
	};
	return lookup(views, status, DAEMON_STOPPED_VIEW);
}

export interface GuardWords {
	name: string;
	tamperSubject: string;
	changedSubject: string;
}

export const CONFIG_GUARD_WORDS: GuardWords = {
	name: "Config Guard",
	tamperSubject: "a protected file",
	changedSubject: "a protected config file",
};

export const MEMORY_GUARD_WORDS: GuardWords = {
	name: "Memory Guard",
	tamperSubject: "a protected memory file",
	changedSubject: "a protected memory file",
};

export interface GuardChipInput {
	status: string;
	enabled: boolean;
	protectedFileCount: number;
	driftOpenCount: number;
}

export interface GuardChipView {
	tone: PillTone;
	label: string;
	title: string;
}

export function guardChipView(
	words: GuardWords,
	guard: GuardChipInput,
): GuardChipView {
	const { status, enabled, protectedFileCount, driftOpenCount } = guard;
	if (status === "disabled" || !enabled) {
		return {
			tone: "idle",
			label: "Off",
			title: `${words.name}: protection is off. Click to open.`,
		};
	}
	if (status === "tamper") {
		return {
			tone: "bad",
			label: "Tamper",
			title: `${words.name}: tamper detected on ${words.tamperSubject}. Click to review.`,
		};
	}
	if (status === "attention" || status === "stale") {
		return {
			tone: "warn",
			label:
				status === "attention"
					? `${driftOpenCount || ""} review`.trim()
					: "Checking",
			title: `${words.name}: ${words.changedSubject} changed — click to review.`,
		};
	}
	const plural = protectedFileCount === 1 ? "" : "s";
	return {
		tone: "ok",
		label: "Protected",
		title: `${words.name}: protected — ${protectedFileCount} file${plural} watched. Click to open.`,
	};
}

export function guardRailTone(enabled: boolean, status: string): string {
	if (!enabled) return "var(--ds-text-muted)";
	if (status === "tamper") return DECISION_COLOR.block;
	if (status === "attention") return DECISION_COLOR.ask;
	return DECISION_COLOR.allow;
}

export function guardRailState(
	toggling: boolean,
	enabled: boolean,
	status: string,
	watching: string,
): string {
	if (toggling) return "Working…";
	if (!enabled) return "Off · not watching";
	if (status === "tamper") return "On · tamper detected";
	if (status === "attention") return "On · changes to review";
	return `On · watching ${watching}`;
}

export function fmtRearmShort(ms: number): string {
	const d = new Date(ms);
	const hh = d.getHours().toString().padStart(2, "0");
	const mm = d.getMinutes().toString().padStart(2, "0");
	return `${hh}:${mm}`;
}

export const MODE_CYCLE: Record<SsgMode, SsgMode> = {
	on: "soft",
	soft: "audit",
	audit: "off",
	off: "on",
};

export function nextModeFor(mode: SsgMode, shift: boolean): SsgMode {
	if (!shift) return MODE_CYCLE[mode];
	return mode === "off" ? "audit" : "on";
}

const MODE_PILL_TONE: Record<string, PillTone> = {
	on: "ok",
	off: "bad",
};

export function modePillTone(mode: string): PillTone {
	return lookup<PillTone>(MODE_PILL_TONE, mode, "warn");
}

const MODE_OFF_TITLE =
	"SSG OFF — kill switch engaged, evaluator returns allow. Click to resume On; Shift+Click for Audit.";

const MODE_PILL_TITLE: Record<string, string> = {
	on: "SSG ON — rules enforce normally. Click to cycle: On → Soft → Audit → Off.",
	soft: "SSG SOFT — blocks downgraded to prompts, prompts downgraded to logs. Click for Audit; Shift+Click to resume On.",
	audit:
		"SSG AUDIT — rules log only, nothing blocked or prompted. Click for Off; Shift+Click to resume On.",
};

export function modePillTitle(mode: string): string {
	return lookup<string>(MODE_PILL_TITLE, mode, MODE_OFF_TITLE);
}

export function modePillLabel(
	mode: string,
	rearmAt: number | undefined,
): string {
	const tail =
		rearmAt !== undefined && mode !== "on"
			? ` · until ${fmtRearmShort(rearmAt)}`
			: "";
	return `SSG · ${mode.toUpperCase()}${tail}`;
}

export interface ModeBannerText {
	heading: string;
	detail: string;
}

export function modeBannerText(
	mode: string,
	rearmAt: number | undefined,
): ModeBannerText {
	const tail =
		rearmAt !== undefined ? ` Auto-restores at ${fmtRearmShort(rearmAt)}.` : "";
	if (mode === "off") {
		return {
			heading: "SSG is OFF — kill switch engaged.",
			detail: `Every tool call is being allowed without evaluation.${tail}`,
		};
	}
	if (mode === "soft") {
		return {
			heading: "SSG is in SOFT mode — non-blocking enforcement.",
			detail: `Block decisions are being downgraded to prompts and prompts to logs. Workflow keeps moving; signal still surfaces in the audit log.${tail}`,
		};
	}
	return {
		heading: "SSG is in AUDIT mode — log-only.",
		detail: `Rules still match for the audit log, but nothing is being blocked or prompted.${tail}`,
	};
}

export function modeRequestBody(
	next: SsgMode,
	forMs?: number,
): Record<string, unknown> {
	const body: Record<string, unknown> = { mode: next };
	if (typeof forMs === "number" && forMs > 0) body.forMs = forMs;
	return body;
}

export function uninstallStateText(
	done: boolean,
	busy: boolean,
	armed: boolean,
): string {
	if (done) return "Removed from detected clients";
	if (busy) return "Removing…";
	if (armed) return "Click again to confirm";
	return "Remove from all AI clients";
}

export interface PersistenceView {
	tone: string;
	stateText: string;
	title: string;
}

export function persistenceView(on: boolean, degraded: boolean): PersistenceView {
	if (!on) {
		return {
			tone: "var(--ds-text-muted)",
			stateText: "Off · manual start",
			title:
				"SigmaShake persistence is OFF — the daemon does not auto-start. Click to launch on startup and always run.",
		};
	}
	return {
		tone: degraded ? DECISION_COLOR.ask : DECISION_COLOR.allow,
		stateText: degraded ? "On · needs attention" : "On · launches at login",
		title:
			"SigmaShake persistence is ON — the governance daemon launches at login and stays running. Click to turn off.",
	};
}

export function accountSecondaryText(busy: boolean): string {
	return busy ? "Signing out…" : "Click to sign out";
}

export function accountTitleText(primary: string): string {
	return `Signed in as ${primary}. Click to sign out of this dashboard session.`;
}
