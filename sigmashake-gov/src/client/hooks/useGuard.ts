import { useCallback, useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { useFetch } from "./useFetch";

export type GuardStatus =
	| "protected"
	| "attention"
	| "stale"
	| "tamper"
	| "disabled";

export type GuardMode = "detect" | "prevent";

export interface GuardHealth {
	enabled: boolean;
	protectedFileCount: number;
	lastScanAt: number;
	status: GuardStatus;
	driftOpenCount: number;
	driftCriticalOpen: number;
	driftLast24h: number;
	lastEventAt: number;
}

export interface GuardHealthEmbed {
	protectionEnabled: boolean;
	protectedFileCount: number;
	lastScanAt: number;
	status: GuardStatus;
	driftOpenCount: number;
	driftCriticalOpen?: number;
	lastEventAt: number;
	threatsDetected: { open: number; critical?: number; last24h: number };
	supported?: boolean;
}

export interface HealthResponse {
	ok?: boolean;
	healthy?: boolean;
	version?: string;
	configGuard?: GuardHealthEmbed;
	memoryGuard?: GuardHealthEmbed;
	updateAvailable?: boolean;
	latestVersion?: string;
	startedAt?: number;
	storeManaged?: boolean;
}

export interface GuardFile {
	path: string;
	harness: string;
	kind: string;
	state: "baselined" | "absent" | "drift";
	severity?: "warning" | "critical";
	driftKind?: "modified" | "created" | "deleted" | "permission";
	lastCheckAt: number;
	size: number;
	baselineHash: string;
	currentHash: string;
	lastModified: number;
	versionCount: number;
	tamperCount: number;
}

export interface GuardFilesResult {
	enabled: boolean;
	count: number;
	files: GuardFile[];
}

export interface GuardVersion {
	hash: string;
	shortHash: string;
	at: number;
	kind: string;
	severity?: string;
	size: number;
	isBaseline: boolean;
	isCurrent: boolean;
	canRestore: boolean;
	gitCommit?: string;
	gitShortCommit?: string;
	gitSubject?: string;
	gitAt?: number;
}

export interface GuardGitCommit {
	commit: string;
	shortCommit: string;
	at: number;
	subject: string;
}

export interface GuardHistoryResult {
	path: string;
	harness: string;
	kind: string;
	baselineState: string;
	currentState: string;
	count: number;
	versions: GuardVersion[];
	gitTracked: boolean;
	gitCommits: GuardGitCommit[];
}

export interface GuardDiffResult {
	path: string;
	from: string;
	to: string;
	diff: string;
	gitAvailable: boolean;
	empty?: boolean;
	error?: string;
}

export interface IntegrityEvent {
	path: string;
	harness?: string;
	kind?: string;
	driftKind?: string;
	severity?: string;
	oldHash?: string;
	newHash?: string;
	action?: string;
	quarantinePath?: string;
	at: number;
	autoAdvance?: boolean;
}

export type PolicyLevel = "strict" | "normal" | "relaxed" | "ignore";

export interface GlobOverride {
	glob: string;
	level: PolicyLevel;
}

export interface Policy {
	domainDefault: PolicyLevel;
	kindOverrides?: Record<string, PolicyLevel>;
	globOverrides?: GlobOverride[];
	ignoreGlobs?: string[];
	retentionDays?: number;
	debounceMS?: number;
	sessionWindowMS?: number;
}

export interface PolicyResponse {
	policy: Policy;
	isDefault: boolean;
}

export interface PolicySaveResponse {
	ok: boolean;
	policy: Policy;
	health?: GuardHealth;
}

export interface GuardPolicyController {
	policy: Policy | null;
	isDefault: boolean;
	loading: boolean;
	saving: boolean;
	saved: boolean;
	error: string | null;
	savePolicy: (p: Policy) => Promise<boolean>;
	refetch: () => void;
}

const KNOWN_LEVELS: PolicyLevel[] = ["strict", "normal", "relaxed", "ignore"];

function isValidLevel(v: unknown): v is PolicyLevel {
	return KNOWN_LEVELS.includes(v as PolicyLevel);
}

function validatePolicy(p: Policy): string | null {
	if (!isValidLevel(p.domainDefault)) {
		return `Invalid domain default level: "${String(p.domainDefault)}". Must be one of: strict, normal, relaxed, ignore.`;
	}
	if (p.kindOverrides) {
		for (const [k, lvl] of Object.entries(p.kindOverrides)) {
			if (!isValidLevel(lvl)) {
				return `Invalid level "${String(lvl)}" for kind "${k}".`;
			}
		}
	}
	for (const o of p.globOverrides ?? []) {
		if (!o.glob.trim()) return "A glob override has an empty glob pattern.";
		if (!isValidLevel(o.level)) {
			return `Invalid level "${String(o.level)}" for glob "${o.glob}".`;
		}
	}
	return null;
}

function useGuardChangedRefetch(w: GuardWiring, refetch: () => void): void {
	useEffect(() => {
		const onChange = () => refetch();
		window.addEventListener(w.changedEvent, onChange);
		return () => window.removeEventListener(w.changedEvent, onChange);
	}, [refetch]);
}

async function submitPolicy(w: GuardWiring, p: Policy): Promise<string | null> {
	const res = await fetch(`${w.basePath}/policy`, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			"X-SSG-Human-Confirm": "1",
			...csrfHeaders(),
		},
		body: JSON.stringify({ policy: p }),
	});
	if (res.ok) return null;
	const body = (await res.json().catch(() => ({}))) as {
		error?: string;
	};
	return body.error ?? `HTTP ${res.status}`;
}

interface PolicySaveSetters {
	setSaving: (saving: boolean) => void;
	setSaved: (saved: boolean) => void;
	setSaveError: (error: string | null) => void;
	refetch: () => void;
}

async function runSavePolicy(
	w: GuardWiring,
	p: Policy,
	ui: PolicySaveSetters,
): Promise<boolean> {
	const validationErr = validatePolicy(p);
	if (validationErr) {
		ui.setSaveError(validationErr);
		return false;
	}
	ui.setSaving(true);
	ui.setSaveError(null);
	try {
		const failure = await submitPolicy(w, p);
		if (failure !== null) {
			ui.setSaveError(failure);
			return false;
		}
		ui.setSaved(true);
		after(3000, () => ui.setSaved(false));
		notifyGuardChanged(w);
		ui.refetch();
		return true;
	} catch (err) {
		ui.setSaveError(err instanceof Error ? err.message : String(err));
		return false;
	} finally {
		ui.setSaving(false);
	}
}

export function createGuardPolicyHook(
	w: GuardWiring,
): () => GuardPolicyController {
	return function useGuardPolicy(): GuardPolicyController {
		const { data, loading, error, refetch } = useFetch<PolicyResponse>(
			`${w.basePath}/policy`,
		);
		const [saving, setSaving] = useState(false);
		const [saved, setSaved] = useState(false);
		const [saveError, setSaveError] = useState<string | null>(null);

		useGuardChangedRefetch(w, refetch);

		const savePolicy = useCallback(
			(p: Policy): Promise<boolean> =>
				runSavePolicy(w, p, { setSaving, setSaved, setSaveError, refetch }),
			[refetch],
		);

		return {
			policy: data?.policy ?? null,
			isDefault: data?.isDefault ?? true,
			loading,
			saving,
			saved,
			error: saveError ?? error,
			savePolicy,
			refetch,
		};
	};
}

export interface GuardWiring {
	id: string;
	basePath: string;
	healthField: "configGuard" | "memoryGuard";
	sseEvent: string;
	changedEvent: string;
}

export const CONFIG_GUARD_WIRING: GuardWiring = {
	id: "config",
	basePath: "/api/config-guard",
	healthField: "configGuard",
	sseEvent: "config-integrity",
	changedEvent: "ssg:config-guard-changed",
};

export const MEMORY_GUARD_WIRING: GuardWiring = {
	id: "memory",
	basePath: "/api/memory-guard",
	healthField: "memoryGuard",
	sseEvent: "memory-integrity",
	changedEvent: "ssg:memory-guard-changed",
};

export function notifyGuardChanged(w: GuardWiring): void {
	window.dispatchEvent(new Event(w.changedEvent));
}

export interface GuardHealthSnapshot {
	loading: boolean;
	present: boolean;
	supported: boolean;
	enabled: boolean;
	status: GuardStatus;
	protectedFileCount: number;
	lastScanAt: number;
	driftOpenCount: number;
	driftCriticalOpen: number;
	driftLast24h: number;
	lastEventAt: number;
	refetch: () => void;
}

function guardHeadline(
	g: GuardHealthEmbed | undefined,
): Pick<GuardHealthSnapshot, "present" | "supported" | "enabled" | "status"> {
	return {
		present: g != null,
		supported: g != null && g.supported !== false,
		enabled: g?.protectionEnabled ?? false,
		status: g?.status ?? "disabled",
	};
}

function guardFileCounts(
	g: GuardHealthEmbed | undefined,
): Pick<
	GuardHealthSnapshot,
	"protectedFileCount" | "lastScanAt" | "driftOpenCount" | "lastEventAt"
> {
	return {
		protectedFileCount: g?.protectedFileCount ?? 0,
		lastScanAt: g?.lastScanAt ?? 0,
		driftOpenCount: g?.driftOpenCount ?? 0,
		lastEventAt: g?.lastEventAt ?? 0,
	};
}

function guardThreatCounts(
	g: GuardHealthEmbed | undefined,
): Pick<GuardHealthSnapshot, "driftCriticalOpen" | "driftLast24h"> {
	return {
		driftCriticalOpen: g?.driftCriticalOpen ?? g?.threatsDetected?.critical ?? 0,
		driftLast24h: g?.threatsDetected?.last24h ?? 0,
	};
}

export function createGuardHealthHook(
	w: GuardWiring,
): (pollMs?: number) => GuardHealthSnapshot {
	return function useGuardHealth(pollMs = 30_000): GuardHealthSnapshot {
		const { data, loading, refetch } = useFetch<HealthResponse>("/api/health");

		useGuardChangedRefetch(w, refetch);

		useEffect(() => {
			if (pollMs <= 0) return;
			const id = setInterval(() => refetch(), pollMs);
			return () => clearInterval(id);
		}, [pollMs, refetch]);

		const g = data?.[w.healthField];

		return {
			loading,
			...guardHeadline(g),
			...guardFileCounts(g),
			...guardThreatCounts(g),
			refetch,
		};
	};
}

export interface GuardController {
	files: GuardFile[];
	enabled: boolean;
	count: number;
	loading: boolean;
	error: string | null;
	busyPath: string | null;
	scanning: boolean;
	scanNow: () => Promise<boolean>;
	restore: (filePath: string, hash?: string) => Promise<boolean>;
	accept: (filePath: string) => Promise<boolean>;
	quarantine: (filePath: string) => Promise<boolean>;
	fetchHistory: (filePath: string) => Promise<GuardHistoryResult | null>;
	diff: (
		filePath: string,
		from?: string,
		to?: string,
	) => Promise<GuardDiffResult | null>;
	refetch: () => void;
}

async function postGuard(path: string, body?: unknown): Promise<boolean> {
	try {
		const res = await fetch(path, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				...csrfHeaders(),
			},
			body: JSON.stringify(body ?? {}),
		});
		return res.ok;
	} catch {
		return false;
	}
}

async function runPathAction(
	w: GuardWiring,
	setBusyPath: (path: string | null) => void,
	filePath: string,
	endpoint: string,
	body: unknown,
): Promise<boolean> {
	setBusyPath(filePath);
	try {
		const ok = await postGuard(`${w.basePath}/${endpoint}`, body);
		notifyGuardChanged(w);
		return ok;
	} finally {
		setBusyPath(null);
	}
}

async function runScan(
	w: GuardWiring,
	setScanning: (scanning: boolean) => void,
): Promise<boolean> {
	setScanning(true);
	try {
		const ok = await postGuard(`${w.basePath}/scan`);
		notifyGuardChanged(w);
		return ok;
	} finally {
		setScanning(false);
	}
}

async function fetchGuardHistory(
	w: GuardWiring,
	filePath: string,
): Promise<GuardHistoryResult | null> {
	try {
		const res = await fetch(
			`${w.basePath}/history?path=${encodeURIComponent(filePath)}`,
			{ headers: { Accept: "application/json", ...csrfHeaders() } },
		);
		if (!res.ok) return null;
		return (await res.json()) as GuardHistoryResult;
	} catch {
		return null;
	}
}

async function fetchGuardDiff(
	w: GuardWiring,
	filePath: string,
	from?: string,
	to?: string,
): Promise<GuardDiffResult | null> {
	try {
		const qs = new URLSearchParams({ path: filePath });
		if (from) qs.set("from", from);
		if (to) qs.set("to", to);
		const res = await fetch(`${w.basePath}/diff?${qs.toString()}`, {
			headers: { Accept: "application/json", ...csrfHeaders() },
		});
		const body = (await res.json()) as GuardDiffResult;
		return body;
	} catch {
		return null;
	}
}

export function createGuardController(w: GuardWiring): () => GuardController {
	return function useGuard(): GuardController {
		const { data, loading, error, refetch } = useFetch<GuardFilesResult>(
			`${w.basePath}/files`,
		);
		const [busyPath, setBusyPath] = useState<string | null>(null);
		const [scanning, setScanning] = useState(false);

		useGuardChangedRefetch(w, refetch);

		const scanNow = useCallback(() => runScan(w, setScanning), []);

		const restore = useCallback(
			(filePath: string, hash?: string): Promise<boolean> =>
				runPathAction(w, setBusyPath, filePath, "restore", {
					path: filePath,
					...(hash ? { hash } : {}),
				}),
			[],
		);

		const accept = useCallback(
			(filePath: string): Promise<boolean> =>
				runPathAction(w, setBusyPath, filePath, "accept", { path: filePath }),
			[],
		);

		const fetchHistory = useCallback(
			(filePath: string) => fetchGuardHistory(w, filePath),
			[],
		);

		const diff = useCallback(
			(filePath: string, from?: string, to?: string) =>
				fetchGuardDiff(w, filePath, from, to),
			[],
		);

		const quarantine = useCallback(
			(filePath: string): Promise<boolean> =>
				runPathAction(w, setBusyPath, filePath, "quarantine", {
					path: filePath,
					restore: true,
				}),
			[],
		);

		return {
			files: data?.files ?? [],
			enabled: data?.enabled ?? false,
			count: data?.count ?? 0,
			loading,
			error,
			busyPath,
			scanning,
			scanNow,
			restore,
			accept,
			quarantine,
			fetchHistory,
			diff,
			refetch,
		};
	};
}

export interface GuardToggle {
	enabled: boolean;
	supported: boolean;
	loaded: boolean;
	toggling: boolean;
	error: string | null;
	setEnabled: (on: boolean) => Promise<boolean>;
	refetch: () => void;
}

export interface GuardPostResult {
	ok: boolean;
	error: string | null;
}

async function guardFailureText(res: Response): Promise<string> {
	try {
		const body: unknown = await res.json();
		if (typeof body === "object" && body !== null) {
			const message = (body as Record<string, unknown>)["error"];
			if (typeof message === "string" && message.length > 0) return message;
		}
	} catch {
	}
	return `Request failed (HTTP ${res.status})`;
}

export async function postGuardEnabled(
	w: GuardWiring,
	on: boolean,
	fetchImpl: typeof fetch = fetch,
): Promise<GuardPostResult> {
	try {
		const res = await fetchImpl(`${w.basePath}/enabled`, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json",
				"X-SSG-Human-Confirm": "1",
				...csrfHeaders(),
			},
			body: JSON.stringify({ enabled: on }),
		});
		return res.ok ? { ok: true, error: null } : { ok: false, error: await guardFailureText(res) };
	} catch (e) {
		return { ok: false, error: e instanceof Error ? e.message : String(e) };
	} finally {
		notifyGuardChanged(w);
	}
}

export function createGuardToggle(w: GuardWiring): () => GuardToggle {
	return function useGuardToggle(): GuardToggle {
		const { data, refetch } = useFetch<{ enabled: boolean; supported?: boolean }>(
			`${w.basePath}/enabled`,
		);
		const [toggling, setToggling] = useState(false);
		const [error, setError] = useState<string | null>(null);

		useGuardChangedRefetch(w, refetch);

		const setEnabled = useCallback(async (on: boolean): Promise<boolean> => {
			setToggling(true);
			setError(null);
			const out = await postGuardEnabled(w, on);
			setError(out.error);
			setToggling(false);
			return out.ok;
		}, []);

		return {
			enabled: data?.enabled ?? false,
			supported: data?.supported !== false,
			loaded: data !== null,
			toggling,
			error,
			setEnabled,
			refetch,
		};
	};
}

export interface GuardModeController {
	mode: GuardMode;
	loading: boolean;
	busy: boolean;
	setMode: (mode: GuardMode) => Promise<boolean>;
	refetch: () => void;
}

export function createGuardModeController(
	w: GuardWiring,
): () => GuardModeController {
	return function useGuardMode(): GuardModeController {
		const { data, loading, refetch } = useFetch<{ mode?: GuardMode }>(
			`${w.basePath}/mode`,
		);
		const [busy, setBusy] = useState(false);

		useGuardChangedRefetch(w, refetch);

		const setMode = useCallback(
			async (mode: GuardMode): Promise<boolean> => {
				setBusy(true);
				try {
					const res = await fetch(`${w.basePath}/mode`, {
						method: "POST",
						headers: {
							"Content-Type": "application/json",
							Accept: "application/json",
							...csrfHeaders(),
						},
						body: JSON.stringify({ mode }),
					});
					refetch();
					return res.ok;
				} catch {
					return false;
				} finally {
					setBusy(false);
				}
			},
			[refetch],
		);

		return {
			mode: data?.mode === "prevent" ? "prevent" : "detect",
			loading,
			busy,
			setMode,
			refetch,
		};
	};
}
