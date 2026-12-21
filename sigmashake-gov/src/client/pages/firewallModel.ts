import { sseStoreCounterSlice } from "../hooks/sseStore";

export type FirewallStatus =
	| "ready"
	| "needs-privilege"
	| "no-backend"
	| "unsupported-os"
	| "error";

export type FirewallBackend = "ufw" | "nft" | "pf+socketfilterfw" | "netsh" | "";

export type FirewallOS = "linux" | "darwin" | "windows";

export interface FirewallDetected {
	name: string;
	path: string;
	role: "primary" | "available";
}

export interface FirewallPrivilege {
	required: "root" | "administrator" | "none";
	have: boolean;
	how: string[];
}

export interface FirewallPrerequisite {
	id: string;
	label: string;
	ok: boolean;
	detail: string;
	fix: string;
}

export interface FirewallManagedRule {
	decision: "allow" | "deny";
	proto: "tcp" | "udp";
	port: number;
	from: string;
	comment: string;
	source: "ssg-ledger" | "live";
	applied_at: string;
}

export type ManagedRulesState = "listed" | "needs-privilege" | "unavailable";

export interface FirewallProbe {
	os: FirewallOS | "";
	detected: FirewallDetected[];
	privilege: FirewallPrivilege;
	prerequisites: FirewallPrerequisite[];
	managed_rules: FirewallManagedRule[];
	managed_rules_state: ManagedRulesState;
}

export interface FirewallCommandCard {
	id: string;
	title: string;
	command: string;
	description: string;
}

export interface FirewallStatusPayload {
	ok: boolean;
	status: FirewallStatus;
	backend: FirewallBackend;
	enabled: boolean | null;
	summary: string;
	probe: FirewallProbe;
	commands: FirewallCommandCard[];
	note: string;
}

const STATUSES: readonly FirewallStatus[] = [
	"ready",
	"needs-privilege",
	"no-backend",
	"unsupported-os",
	"error",
];

const BACKENDS: readonly FirewallBackend[] = ["ufw", "nft", "pf+socketfilterfw", "netsh", ""];

const ROLES: readonly FirewallDetected["role"][] = ["primary", "available"];
const PRIV_REQUIRED: readonly FirewallPrivilege["required"][] = [
	"root",
	"administrator",
	"none",
];
const MANAGED_STATES: readonly ManagedRulesState[] = [
	"listed",
	"needs-privilege",
	"unavailable",
];
const DECISIONS: readonly FirewallManagedRule["decision"][] = ["allow", "deny"];
const PROTOS: readonly FirewallManagedRule["proto"][] = ["tcp", "udp"];

function str(v: unknown, fallback = ""): string {
	return typeof v === "string" ? v : fallback;
}

function num(v: unknown, fallback = 0): number {
	return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function bool(v: unknown, fallback = false): boolean {
	return typeof v === "boolean" ? v : fallback;
}

function strArray(v: unknown): string[] {
	return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}

function parseDetected(v: unknown): FirewallDetected | null {
	if (v === null || typeof v !== "object") return null;
	const o = v as Record<string, unknown>;
	const name = str(o.name);
	if (!name) return null;
	return {
		name,
		path: str(o.path),
		role: ROLES.includes(o.role as FirewallDetected["role"])
			? (o.role as FirewallDetected["role"])
			: "available",
	};
}

function parsePrivilege(v: unknown): FirewallPrivilege {
	const o = v !== null && typeof v === "object" ? (v as Record<string, unknown>) : {};
	return {
		required: PRIV_REQUIRED.includes(o.required as FirewallPrivilege["required"])
			? (o.required as FirewallPrivilege["required"])
			: "none",
		have: bool(o.have),
		how: strArray(o.how),
	};
}

function parsePrereq(v: unknown): FirewallPrerequisite | null {
	if (v === null || typeof v !== "object") return null;
	const o = v as Record<string, unknown>;
	const id = str(o.id);
	if (!id) return null;
	return {
		id,
		label: str(o.label, id),
		ok: bool(o.ok),
		detail: str(o.detail),
		fix: str(o.fix),
	};
}

function parseManagedRule(v: unknown): FirewallManagedRule | null {
	if (v === null || typeof v !== "object") return null;
	const o = v as Record<string, unknown>;
	const port = num(o.port, -1);
	if (port < 0) return null;
	return {
		decision: DECISIONS.includes(o.decision as FirewallManagedRule["decision"])
			? (o.decision as FirewallManagedRule["decision"])
			: "allow",
		proto: PROTOS.includes(o.proto as FirewallManagedRule["proto"])
			? (o.proto as FirewallManagedRule["proto"])
			: "tcp",
		port,
		from: str(o.from),
		comment: str(o.comment),
		source: o.source === "live" ? "live" : "ssg-ledger",
		applied_at: str(o.applied_at),
	};
}

function parseProbe(v: unknown): FirewallProbe {
	const o = v !== null && typeof v === "object" ? (v as Record<string, unknown>) : {};
	const os = o.os === "linux" || o.os === "darwin" || o.os === "windows" ? o.os : "";
	return {
		os,
		detected: Array.isArray(o.detected)
			? o.detected.map(parseDetected).filter((d): d is FirewallDetected => d !== null)
			: [],
		privilege: parsePrivilege(o.privilege),
		prerequisites: Array.isArray(o.prerequisites)
			? o.prerequisites
					.map(parsePrereq)
					.filter((p): p is FirewallPrerequisite => p !== null)
			: [],
		managed_rules: Array.isArray(o.managed_rules)
			? o.managed_rules
					.map(parseManagedRule)
					.filter((r): r is FirewallManagedRule => r !== null)
			: [],
		managed_rules_state: MANAGED_STATES.includes(o.managed_rules_state as ManagedRulesState)
			? (o.managed_rules_state as ManagedRulesState)
			: "unavailable",
	};
}

export function parseFirewallStatusPayload(body: unknown): FirewallStatusPayload | null {
	if (body === null || typeof body !== "object") return null;
	const o = body as Record<string, unknown>;
	return {
		ok: bool(o.ok),
		status: STATUSES.includes(o.status as FirewallStatus)
			? (o.status as FirewallStatus)
			: "error",
		backend: BACKENDS.includes(o.backend as FirewallBackend)
			? (o.backend as FirewallBackend)
			: "",
		enabled: typeof o.enabled === "boolean" ? o.enabled : null,
		summary: str(o.summary),
		probe: parseProbe(o.probe),
		commands: parseCommandCards(o.commands),
		note: str(o.note),
	};
}

function parseCommandCards(v: unknown): FirewallCommandCard[] {
	if (!Array.isArray(v)) return [];
	const out: FirewallCommandCard[] = [];
	for (const item of v) {
		if (item === null || typeof item !== "object") continue;
		const o = item as Record<string, unknown>;
		const command = str(o.command);
		const id = str(o.id);
		if (!command || !id) continue;
		out.push({
			id,
			title: str(o.title, id),
			command,
			description: str(o.description),
		});
	}
	return out;
}

export function fallbackCommandCards(os: FirewallOS | ""): FirewallCommandCard[] {
	const linux: FirewallCommandCard[] = [
		{ id: "status", title: "Show firewall status", command: "sudo ufw status verbose", description: "Honest read of this host's firewall posture. SSG does not change anything." },
		{ id: "enable", title: "Enable firewall", command: "sudo ufw enable", description: "Suggested enable command for this OS. Review it, then run it yourself." },
		{ id: "allow-https", title: "Allow HTTPS (example)", command: "sudo ufw allow 443/tcp", description: "Example allow rule for TCP/443. Edit the port before running if you need a different one." },
		{ id: "deny-ssh", title: "Deny SSH (example)", command: "sudo ufw deny 22/tcp", description: "Example deny rule for TCP/22. Review before running — this can lock you out of remote SSH." },
	];
	const darwin: FirewallCommandCard[] = [
		{ id: "status", title: "Show firewall status", command: "/usr/libexec/ApplicationFirewall/socketfilterfw --getglobalstate", description: "Honest read of this host's firewall posture. SSG does not change anything." },
		{ id: "enable", title: "Enable firewall", command: "sudo /usr/libexec/ApplicationFirewall/socketfilterfw --setglobalstate on", description: "Suggested enable command for this OS. Review it, then run it yourself." },
		{ id: "allow-https", title: "Allow HTTPS (example)", command: "echo \"pass in quick proto tcp from any to any port 443\" | sudo pfctl -a com.sigmashake.ssg -f -", description: "Example allow rule for TCP/443. Edit the port before running if you need a different one." },
		{ id: "deny-ssh", title: "Deny SSH (example)", command: "echo \"block in quick proto tcp from any to any port 22\" | sudo pfctl -a com.sigmashake.ssg -f -", description: "Example deny rule for TCP/22. Review before running — this can lock you out of remote SSH." },
	];
	const windows: FirewallCommandCard[] = [
		{ id: "status", title: "Show firewall status", command: "netsh advfirewall show allprofiles state", description: "Honest read of this host's firewall posture. SSG does not change anything." },
		{ id: "enable", title: "Enable firewall", command: "netsh advfirewall set allprofiles state on", description: "Suggested enable command for this OS. Review it, then run it yourself." },
		{ id: "allow-https", title: "Allow HTTPS (example)", command: "netsh advfirewall firewall add rule name=ssg-fw-443-tcp dir=in action=allow protocol=TCP localport=443 profile=any", description: "Example allow rule for TCP/443. Edit the port before running if you need a different one." },
		{ id: "deny-ssh", title: "Deny SSH (example)", command: "netsh advfirewall firewall add rule name=ssg-fw-22-tcp dir=in action=block protocol=TCP localport=22 profile=any", description: "Example deny rule for TCP/22. Review before running — this can lock you out of remote SSH." },
	];
	if (os === "darwin") return darwin;
	if (os === "windows") return windows;
	return linux;
}

export function commandCardsForPayload(data: FirewallStatusPayload | null): FirewallCommandCard[] {
	if (data && data.commands.length > 0) return data.commands;
	return fallbackCommandCards(data?.probe.os ?? "");
}

export interface Badge {
	label: string;
	colorVar: string;
}

const STATUS_BADGE: Record<FirewallStatus, Badge> = {
	ready: { label: "Ready", colorVar: "var(--color-decision-allow)" },
	"needs-privilege": {
		label: "Needs privilege",
		colorVar: "var(--color-decision-ask)",
	},
	"no-backend": { label: "No backend found", colorVar: "var(--color-decision-block)" },
	"unsupported-os": { label: "Unsupported OS", colorVar: "var(--color-fg-4)" },
	error: { label: "Error", colorVar: "var(--color-decision-block)" },
};

export function statusBadge(status: FirewallStatus): Badge {
	return STATUS_BADGE[status];
}

export function enabledBadge(enabled: boolean | null): Badge {
	if (enabled === null) return { label: "Unknown", colorVar: "var(--color-fg-4)" };
	return enabled
		? { label: "Enabled", colorVar: "var(--color-decision-allow)" }
		: { label: "Disabled", colorVar: "var(--color-fg-4)" };
}

export function controlsDisabled(status: FirewallStatus): boolean {
	return status !== "ready";
}

export function enableDisableControlsDisabled(status: FirewallStatus): boolean {
	return status === "no-backend" || status === "unsupported-os" || status === "error";
}

export function controlsDisabledReason(status: FirewallStatus): string {
	switch (status) {
		case "ready":
			return "";
		case "needs-privilege":
			return "SSG needs elevated privilege to manage firewall rules — see \"What SSG needs to manage rules\" below.";
		case "no-backend":
			return "No supported firewall backend was found on this host.";
		case "unsupported-os":
			return "Firewall management isn't supported on this operating system.";
		case "error":
			return "Firewall status could not be determined.";
	}
}

export function backendDisplay(backend: FirewallBackend): string {
	return backend || "Not detected";
}

export function firewallCommand(
	probe: Pick<FirewallProbe, "privilege">,
	verb: "enable" | "disable",
): string {
	const needsSudo = probe.privilege.required !== "none" && !probe.privilege.have;
	const cmd = `ssg firewall ${verb} --yes`;
	return needsSudo ? `sudo ${cmd}` : cmd;
}

export function managedRulesEmptyMessage(
	state: ManagedRulesState,
	ruleCount: number,
): string | null {
	if (ruleCount > 0) return null;
	switch (state) {
		case "listed":
			return "No SSG-managed rules yet.";
		case "needs-privilege":
			return "Needs privilege to list live rules — ledger shown.";
		case "unavailable":
			return "Managed rules are unavailable right now.";
	}
}

export const STATUS_KEEP_MS = 5 * 60 * 1000;

const AUTH_EVENT = "auth-changed";
const authCounter = (): string => sseStoreCounterSlice([AUTH_EVENT]);

let authEpoch = 0;
let kept: { data: FirewallStatusPayload; at: number; auth: string } | null = null;
let listeningOn: unknown = null;

function onAuthChanged(): void {
	authEpoch += 1;
	kept = null;
}

function watchWindow(): void {
	if (typeof window === "undefined" || listeningOn === window) return;
	listeningOn = window;
	window.addEventListener(AUTH_EVENT, onAuthChanged);
}

export function firewallAuthStamp(): string {
	watchWindow();
	return `${authCounter()}/${authEpoch}`;
}

export function keepFirewallStatus(
	data: FirewallStatusPayload,
	now: number = Date.now(),
	stamp?: string,
): boolean {
	const auth = firewallAuthStamp();
	if (stamp !== undefined && stamp !== auth) return false;
	kept = { data, at: now, auth };
	return true;
}

export function forgetFirewallStatus(): void {
	kept = null;
}

export function keptFirewallStatus(
	now: number = Date.now(),
): FirewallStatusPayload | null {
	if (kept === null) return null;
	if (now - kept.at > STATUS_KEEP_MS || now < kept.at || kept.auth !== firewallAuthStamp()) {
		kept = null;
		return null;
	}
	return kept.data;
}
