import {
	type Dispatch,
	type SetStateAction,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import type {
	AgentTogglesCatalog,
	AgentTogglesResponse,
	McpServerToggle,
	ResolvedAgentToggles,
	SaveTogglesResult,
} from "../data/agentMeta";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";
import { useCan } from "../lib/whoami";

export type ToggleScope = "global" | "project";

const REQUEST_TIMEOUT_MS = 10_000;

function formatFetchError(e: unknown): string {
	if (
		e instanceof DOMException &&
		(e.name === "TimeoutError" || e.name === "AbortError")
	) {
		return "Request timed out";
	}
	return e instanceof Error ? e.message : String(e);
}

export interface UseAgentToggles {
	catalog: AgentTogglesCatalog | null;
	loading: boolean;
	fetchError: string | null;
	scope: ToggleScope;
	setScope: (s: ToggleScope) => void;
	hooks: Record<string, boolean>;
	mcp: Record<string, McpServerToggle>;
	setHook: (hookId: string, enabled: boolean) => void;
	setMcpEnabled: (serverId: string, enabled: boolean) => void;
	setMcpToolGroups: (serverId: string, groups: string[]) => void;
	hasChanges: boolean;
	saving: boolean;
	locked: boolean;
	saveError: string | null;
	refetch: () => void;
	save: () => Promise<void>;
	saveAndInstall: (
		projectDir: string,
		onInstalled?: (ok: boolean) => void,
	) => Promise<void>;
}

function deepEqHooks(
	a: Record<string, boolean>,
	b: Record<string, boolean>,
): boolean {
	const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
	for (const k of keys) {
		if (a[k] !== b[k]) return false;
	}
	return true;
}

function deepEqMcp(
	a: Record<string, McpServerToggle>,
	b: Record<string, McpServerToggle>,
): boolean {
	const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
	for (const k of keys) {
		const av = a[k];
		const bv = b[k];
		if (!av || !bv) return false;
		if (av.enabled !== bv.enabled) return false;
		if (
			av.toolGroups.length !== bv.toolGroups.length ||
			av.toolGroups.some((g, i) => g !== bv.toolGroups[i])
		)
			return false;
	}
	return true;
}

function errorMessage(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function cloneMcp(
	mcp: Record<string, McpServerToggle>,
): Record<string, McpServerToggle> {
	return Object.fromEntries(
		Object.entries(mcp).map(([k, v]) => [
			k,
			{ ...v, toolGroups: [...v.toolGroups] },
		]),
	);
}

async function postJson<T>(url: string, body: unknown): Promise<T> {
	const res = await fetch(url, {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify(body),
	});
	return readJsonAny<T>(res);
}

function postToggles(
	agentId: string,
	scope: ToggleScope,
	projectDir: string,
	hooks: Record<string, boolean>,
	mcp: Record<string, McpServerToggle>,
): Promise<SaveTogglesResult> {
	return postJson<SaveTogglesResult>("/api/json/adapters/toggles", {
		agent: agentId,
		scope,
		projectDir,
		changes: { hooks, mcp },
	});
}

interface SaveInstallDeps {
	agentId: string;
	scope: ToggleScope;
	hooks: Record<string, boolean>;
	mcp: Record<string, McpServerToggle>;
	setSaveError: (message: string | null) => void;
	setBaseline: (resolved: ResolvedAgentToggles) => void;
}

async function persistAndInstall(
	deps: SaveInstallDeps,
	installDir: string,
	onInstalled?: (ok: boolean) => void,
): Promise<void> {
	const { agentId, scope, hooks, mcp } = deps;
	const saveData = await postToggles(agentId, scope, installDir, hooks, mcp);
	if (!saveData.ok) {
		deps.setSaveError(saveData.error ?? "Save failed");
		onInstalled?.(false);
		return;
	}
	deps.setBaseline(saveData.resolved ?? { hooks, mcp });

	const installData = await postJson<{ ok: boolean; error?: string }>(
		"/api/json/adapters/install",
		{ adapter: agentId, projectDir: installDir },
	);
	if (!installData.ok) {
		deps.setSaveError(installData.error ?? "Install failed");
		onInstalled?.(false);
	} else {
		onInstalled?.(true);
	}
}

interface TogglesFetchOpts {
	agentId: string;
	projectDir: string;
	scope: ToggleScope;
	isReset: boolean;
	onData: (data: AgentTogglesResponse) => void;
	onError: (message: string) => void;
	onReset: () => void;
}

function scheduleTogglesFetch(opts: TogglesFetchOpts): () => void {
	const { agentId, projectDir, scope, isReset } = opts;
	let cancelled = false;
	let activeController: AbortController | null = null;
	let activeTimeoutCancel: (() => void) | null = null;

	const doFetch = () => {
		if (isReset) opts.onReset();
		const controller = new AbortController();
		activeController = controller;
		const cancelTimeout = after(REQUEST_TIMEOUT_MS, () => controller.abort());
		activeTimeoutCancel = cancelTimeout;
		const params = new URLSearchParams({ agent: agentId, projectDir, scope });
		void fetch(`/api/json/adapters/toggles?${params.toString()}`, {
			signal: controller.signal,
		})
			.then(async (r) => {
				if (!r.ok) throw new Error(`HTTP ${r.status}`);
				return r.json() as Promise<AgentTogglesResponse>;
			})
			.then((data) => {
				if (!cancelled) opts.onData(data);
			})
			.catch((e: unknown) => {
				if (!cancelled) opts.onError(formatFetchError(e));
			})
			.finally(() => {
				cancelTimeout();
			});
	};

	const delay = isReset ? 0 : 250;
	const cancelTimer = after(delay, doFetch);
	return () => {
		cancelled = true;
		cancelTimer();
		if (activeTimeoutCancel !== null) activeTimeoutCancel();
		activeController?.abort();
	};
}

interface TogglesSetters {
	setCatalog: Dispatch<SetStateAction<AgentTogglesCatalog | null>>;
	setBaseline: Dispatch<SetStateAction<ResolvedAgentToggles | null>>;
	setHooks: Dispatch<SetStateAction<Record<string, boolean>>>;
	setMcp: Dispatch<SetStateAction<Record<string, McpServerToggle>>>;
	setFetchError: Dispatch<SetStateAction<string | null>>;
	setLoading: Dispatch<SetStateAction<boolean>>;
}

function togglesFetchHandlers(
	agentId: string,
	isReset: boolean,
	set: TogglesSetters,
): Pick<TogglesFetchOpts, "onReset" | "onData" | "onError"> {
	return {
		onReset: () => {
			set.setLoading(true);
			set.setFetchError(null);
		},
		onData: (data) => {
			set.setCatalog(data.catalog);
			const resolved = data.resolved[agentId] ?? { hooks: {}, mcp: {} };
			set.setBaseline(resolved);
			if (isReset) {
				set.setHooks({ ...resolved.hooks });
				set.setMcp(cloneMcp(resolved.mcp));
			}
			set.setFetchError(null);
			set.setLoading(false);
		},
		onError: (message) => {
			set.setFetchError(message);
			set.setLoading(false);
		},
	};
}

export function useAgentToggles(
	agentId: string,
	projectDir: string,
): UseAgentToggles {
	const [catalog, setCatalog] = useState<AgentTogglesCatalog | null>(null);
	const [baseline, setBaseline] = useState<ResolvedAgentToggles | null>(null);
	const [loading, setLoading] = useState(true);
	const [fetchError, setFetchError] = useState<string | null>(null);

	const [scope, setScope] = useState<ToggleScope>("project");
	const [hooks, setHooks] = useState<Record<string, boolean>>({});
	const [mcp, setMcp] = useState<Record<string, McpServerToggle>>({});
	const [saving, setSaving] = useState(false);
	const locked = !useCan("config_admin");
	const [saveError, setSaveError] = useState<string | null>(null);
	const [refetchCounter, setRefetchCounter] = useState(0);

	const prevResetKeyRef = useRef<string | null>(null);

	useEffect(() => {
		const resetKey = `${agentId}:${scope}:${refetchCounter}`;
		const isReset = prevResetKeyRef.current !== resetKey;
		prevResetKeyRef.current = resetKey;

		return scheduleTogglesFetch({
			agentId,
			projectDir,
			scope,
			isReset,
			...togglesFetchHandlers(agentId, isReset, {
				setCatalog,
				setBaseline,
				setHooks,
				setMcp,
				setFetchError,
				setLoading,
			}),
		});
	}, [agentId, projectDir, scope, refetchCounter]);

	const refetch = useCallback(() => setRefetchCounter((c) => c + 1), []);

	const setHook = useCallback((hookId: string, enabled: boolean) => {
		setHooks((prev) => ({ ...prev, [hookId]: enabled }));
	}, []);

	const setMcpEnabled = useCallback((serverId: string, enabled: boolean) => {
		setMcp((prev) => ({
			...prev,
			[serverId]: {
				...(prev[serverId] ?? { enabled: true, toolGroups: ["core"] }),
				enabled,
			},
		}));
	}, []);

	const setMcpToolGroups = useCallback((serverId: string, groups: string[]) => {
		setMcp((prev) => ({
			...prev,
			[serverId]: {
				...(prev[serverId] ?? { enabled: true, toolGroups: ["core"] }),
				toolGroups: groups,
			},
		}));
	}, []);

	const hasChanges =
		baseline !== null &&
		(!deepEqHooks(hooks, baseline.hooks) || !deepEqMcp(mcp, baseline.mcp));

	const save = useCallback(async () => {
		setSaving(true);
		setSaveError(null);
		try {
			const data = await postToggles(agentId, scope, projectDir, hooks, mcp);
			if (!data.ok) {
				setSaveError(data.error ?? "Save failed");
			} else {
				const resolved = data.resolved ?? { hooks, mcp };
				setBaseline(resolved);
				setHooks({ ...resolved.hooks });
				setMcp(cloneMcp(resolved.mcp));
			}
		} catch (e) {
			setSaveError(errorMessage(e));
		} finally {
			setSaving(false);
		}
	}, [agentId, scope, projectDir, hooks, mcp]);

	const saveAndInstall = useCallback(
		async (installDir: string, onInstalled?: (ok: boolean) => void) => {
			setSaving(true);
			setSaveError(null);
			try {
				await persistAndInstall(
					{ agentId, scope, hooks, mcp, setSaveError, setBaseline },
					installDir,
					onInstalled,
				);
			} catch (e) {
				setSaveError(errorMessage(e));
				onInstalled?.(false);
			} finally {
				setSaving(false);
			}
		},
		[agentId, scope, hooks, mcp],
	);

	return {
		catalog,
		loading,
		fetchError,
		scope,
		setScope,
		hooks,
		mcp,
		setHook,
		setMcpEnabled,
		setMcpToolGroups,
		hasChanges,
		saving,
		locked,
		saveError,
		refetch,
		save,
		saveAndInstall,
	};
}
