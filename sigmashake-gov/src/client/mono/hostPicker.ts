import type { ApiResult } from "../terminal/apiResult";
import {
	type HostPlatform,
	type HostsResponse,
	MAX_DISPLAYED_HOSTS,
	platformLabel,
} from "../terminal/hosts";

export const LOCAL_KEY = "@local";

export type HostScope = "local" | "selected" | "all";

export interface HostOption {
	key: string;
	platform: HostPlatform;
	osLabel: string;
	status: string;
	online: boolean;
	selectable: boolean;
	latencyMs: number;
	probedAt: number;
	error: string;
	warning: string;
	repoRoot: string;
}

export interface HostPickerModel {
	localName: string;
	localPlatform: HostPlatform;
	localOsLabel: string;
	peers: HostOption[];
	meshReachable: boolean;
	meshError: string;
	truncated: boolean;
}

export interface PickerSelection {
	scope: HostScope;
	selected: string[];
}

export const DEFAULT_SELECTION: PickerSelection = { scope: "local", selected: [] };

export interface HostTarget {
	key: string;
	runner: string | null;
	label: string;
	platform: HostPlatform;
	osLabel: string;
	online?: boolean;
	repoRoot?: string;
}

export interface ResolvedTargets {
	targets: HostTarget[];
	skipped: HostOption[];
}

function asPlatform(os: string): HostPlatform {
	return os === "linux" || os === "darwin" || os === "windows" ? os : "";
}

export function localOnlyModel(reason: string): HostPickerModel {
	return {
		localName: "This host",
		localPlatform: "",
		localOsLabel: platformLabel(""),
		peers: [],
		meshReachable: false,
		meshError: reason,
		truncated: false,
	};
}

export function describeHostsFailure(result: ApiResult<unknown>): string {
	switch (result.kind) {
		case "success":
			return "";
		case "transport":
			return "The daemon did not answer the host list request.";
		case "http":
			return `The host list failed (HTTP ${result.status}${result.code ? `, ${result.code}` : ""}).`;
		case "protocol":
			return "The host list has an unknown shape.";
	}
}

export function buildPickerModel(response: HostsResponse): HostPickerModel {
	const localPlatform = asPlatform(response.local.os);
	const base = {
		localName: response.local.hostname === "" ? "This host" : response.local.hostname,
		localPlatform,
		localOsLabel: platformLabel(response.local.os),
	};
	if (!response.mesh.reachable) {
		return {
			...base,
			peers: [],
			meshReachable: false,
			meshError: response.mesh.error === "" ? "The mesh planner is not reachable." : response.mesh.error,
			truncated: false,
		};
	}
	const shown = response.hosts.slice(0, MAX_DISPLAYED_HOSTS);
	const peers = shown
		.filter((host) => !host.self)
		.map((host): HostOption => {
			const online = host.probe.ok;
			return {
				key: host.name,
				platform: host.platform,
				osLabel: platformLabel(host.platform),
				status: host.status,
				online,
				selectable: online,
				latencyMs: host.probe.latency_ms,
				probedAt: host.probe.probed_at,
				error: online ? "" : host.probe.error === "" ? "The host did not answer its probe." : host.probe.error,
				warning: host.probe.warning,
				repoRoot: (host.repoRoot ?? "").trim(),
			};
		});
	return {
		...base,
		peers,
		meshReachable: true,
		meshError: "",
		truncated: response.hosts.length > MAX_DISPLAYED_HOSTS,
	};
}

export function localTarget(model: HostPickerModel): HostTarget {
	return {
		key: LOCAL_KEY,
		runner: null,
		label: model.localName,
		platform: model.localPlatform,
		osLabel: model.localOsLabel,
	};
}

function peerTarget(option: HostOption): HostTarget {
	return {
		key: option.key,
		runner: option.key,
		label: option.key,
		platform: option.platform,
		osLabel: option.osLabel,
		online: option.online,
		repoRoot: option.repoRoot,
	};
}

export function allowedScopes(model: HostPickerModel): HostScope[] {
	return model.meshReachable && model.peers.length > 0 ? ["local", "selected", "all"] : ["local"];
}

export function setScope(
	selection: PickerSelection,
	scope: HostScope,
	model: HostPickerModel,
): PickerSelection {
	return { ...selection, scope: allowedScopes(model).includes(scope) ? scope : "local" };
}

export function toggleHost(
	selection: PickerSelection,
	key: string,
	model: HostPickerModel,
): PickerSelection {
	if (selection.selected.includes(key)) {
		return { ...selection, selected: selection.selected.filter((other) => other !== key) };
	}
	const known = key === LOCAL_KEY || model.peers.some((peer) => peer.key === key && peer.selectable);
	return known ? { ...selection, selected: [...selection.selected, key] } : selection;
}

export function reconcileSelection(
	selection: PickerSelection,
	model: HostPickerModel,
): { selection: PickerSelection; dropped: string[] } {
	const keep: string[] = [];
	const dropped: string[] = [];
	for (const key of selection.selected) {
		const ok = key === LOCAL_KEY || model.peers.some((peer) => peer.key === key && peer.selectable);
		(ok ? keep : dropped).push(key);
	}
	const scope = allowedScopes(model).includes(selection.scope) ? selection.scope : "local";
	return { selection: { scope, selected: keep }, dropped };
}

export function resolveTargets(
	model: HostPickerModel,
	selection: PickerSelection,
): ResolvedTargets {
	const local = localTarget(model);
	if (selection.scope === "local") return { targets: [local], skipped: [] };
	if (selection.scope === "all") {
		return {
			targets: [local, ...model.peers.filter((peer) => peer.selectable).map(peerTarget)],
			skipped: model.peers.filter((peer) => !peer.selectable),
		};
	}
	const targets: HostTarget[] = [];
	if (selection.selected.includes(LOCAL_KEY)) targets.push(local);
	for (const peer of model.peers) {
		if (peer.selectable && selection.selected.includes(peer.key)) targets.push(peerTarget(peer));
	}
	return { targets, skipped: [] };
}

export function needsConfirm(scope: HostScope, targets: readonly HostTarget[]): boolean {
	return scope === "all" || targets.length > 1;
}

export function probeAge(probedAt: number, now: number): string {
	if (probedAt <= 0) return "never probed";
	const seconds = Math.max(0, Math.round((now - probedAt) / 1000));
	if (seconds < 90) return `${seconds} s ago`;
	const minutes = Math.round(seconds / 60);
	return minutes < 90 ? `${minutes} min ago` : `${Math.round(minutes / 60)} h ago`;
}

export const REMOTE_ROOTS_KEY = "ssg-mono-remote-roots";

export type RootsStorage = Pick<Storage, "getItem" | "setItem">;

function safeStorage(): RootsStorage | undefined {
	try {
		return typeof localStorage === "undefined" ? undefined : localStorage;
	} catch {
		return undefined;
	}
}

export function loadRemoteRoots(
	storage: RootsStorage | undefined = safeStorage(),
): Record<string, string> {
	try {
		const raw: unknown = JSON.parse(storage?.getItem(REMOTE_ROOTS_KEY) ?? "null");
		if (typeof raw !== "object" || raw === null || Array.isArray(raw)) return {};
		const out: Record<string, string> = {};
		for (const [key, value] of Object.entries(raw)) {
			if (typeof value === "string") out[key] = value;
		}
		return out;
	} catch {
		return {};
	}
}

export function saveRemoteRoots(
	roots: Readonly<Record<string, string>>,
	storage: RootsStorage | undefined = safeStorage(),
): void {
	try {
		storage?.setItem(REMOTE_ROOTS_KEY, JSON.stringify(roots));
	} catch {
	}
}
