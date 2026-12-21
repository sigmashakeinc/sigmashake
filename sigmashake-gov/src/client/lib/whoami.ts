import { useSyncExternalStore } from "react";
import { routeClassOf } from "./role-routes";

export type RouteClass =
	| "public"
	| "read"
	| "audit_read"
	| "approve"
	| "rules_write"
	| "config_admin"
	| "exec"
	| "operator_admin"
	| "internal";

export interface WhoamiState {
	role: string;
	classes: readonly string[] | null;
	loaded: boolean;
}

export type RoleGate = "pending" | "failed" | "denied" | "allowed";

export interface RoleDenied {
	role: string;
	required: string;
}

export const ROLE_TOAST_MS = 6_000;

function makeStore<T>(initial: T) {
	let value = initial;
	const listeners = new Set<() => void>();
	return {
		get: (): T => value,
		set(next: T): void {
			value = next;
			for (const listener of [...listeners]) listener();
		},
		subscribe(listener: () => void): () => void {
			listeners.add(listener);
			return () => {
				listeners.delete(listener);
			};
		},
	};
}

const UNKNOWN: WhoamiState = { role: "owner", classes: null, loaded: false };
const whoamiStore = makeStore<WhoamiState>(UNKNOWN);
const deniedStore = makeStore<RoleDenied | null>(null);

export function gateIn(state: WhoamiState, cls: RouteClass): RoleGate {
	if (state.classes === null) return state.loaded ? "failed" : "pending";
	return state.classes.includes(cls) ? "allowed" : "denied";
}

export function canUseIn(state: WhoamiState, cls: RouteClass): boolean {
	return gateIn(state, cls) === "allowed";
}

export function useWhoami(): WhoamiState {
	return useSyncExternalStore(whoamiStore.subscribe, whoamiStore.get, whoamiStore.get);
}

export function useWhoamiPending(): boolean {
	return !useWhoami().loaded;
}

export function useWhoamiFailed(): boolean {
	const { loaded, classes } = useWhoami();
	return loaded && classes === null;
}

export function useRoleGate(cls: RouteClass): RoleGate {
	return gateIn(useWhoami(), cls);
}

export function useCan(cls: RouteClass): boolean {
	return useRoleGate(cls) === "allowed";
}

export function useRoleDisabled(cls: RouteClass, busy: boolean): boolean {
	const allowed = useCan(cls);
	return busy || !allowed;
}

export function roleLimitText(role: string, cls: RouteClass): string {
	return `Your role (${role}) cannot do this. It needs ${cls}.`;
}

function gateText(state: WhoamiState, cls: RouteClass): string {
	const gate = gateIn(state, cls);
	if (gate === "pending") return `Checking your role. This control needs ${cls}.`;
	if (gate === "failed") return `Could not read your role. This control needs ${cls}.`;
	return roleLimitText(state.role, cls);
}

export function roleLimit(cls: RouteClass, normal?: string): string | undefined {
	const state = whoamiStore.get();
	return canUseIn(state, cls) ? normal : gateText(state, cls);
}

export function roleDeniedText(denied: RoleDenied): string {
	return `Your role (${denied.role}) cannot do this. It needs ${denied.required}.`;
}

export const WHOAMI_TIMEOUT_MS = 10_000;

function markLoaded(): void {
	const state = whoamiStore.get();
	if (!state.loaded) whoamiStore.set({ ...state, loaded: true });
}

function pluginTokenHeaders(): Record<string, string> {
	const token = typeof window === "undefined" ? "" : window.__TERMINAL_TOKEN__;
	return typeof token === "string" && token !== "" ? { "X-SigmaShake-Token": token } : {};
}

export async function loadWhoami(fetchFn: typeof fetch = fetch): Promise<void> {
	try {
		const res = await fetchFn("/api/json/whoami", {
			credentials: "same-origin",
			headers: { Accept: "application/json", ...pluginTokenHeaders() },
			signal: AbortSignal.timeout(WHOAMI_TIMEOUT_MS),
		});
		if (!res.ok) return;
		const body = (await res.json()) as {
			role?: unknown;
			classes?: unknown;
		} | null;
		if (typeof body?.role !== "string" || !Array.isArray(body.classes)) return;
		const classes = body.classes.filter((c): c is string => typeof c === "string");
		whoamiStore.set({ role: body.role, classes, loaded: true });
	} catch {
	} finally {
		markLoaded();
	}
}

export async function retryWhoami(fetchFn: typeof fetch = fetch): Promise<void> {
	whoamiStore.set(UNKNOWN);
	await loadWhoami(fetchFn);
}

export function useRoleDenied(): RoleDenied | null {
	return useSyncExternalStore(deniedStore.subscribe, deniedStore.get, deniedStore.get);
}

export function clearRoleDenied(): void {
	deniedStore.set(null);
}

async function noteRoleDenied(res: Response): Promise<void> {
	try {
		const body = (await res.clone().json()) as {
			error?: unknown;
			role?: unknown;
			required?: unknown;
		} | null;
		if (body?.error !== "role_denied") return;
		deniedStore.set({
			role: typeof body.role === "string" ? body.role : "unknown",
			required: typeof body.required === "string" ? body.required : "a higher role",
		});
	} catch {
	}
}

function localPath(input: RequestInfo | URL): string | null {
	const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
	const origin = globalThis.location?.origin;
	const path = origin && raw.startsWith(origin) ? raw.slice(origin.length) : raw;
	if (!path.startsWith("/") || path.startsWith("//")) return null;
	return path.split(/[?#]/)[0] ?? null;
}

function callMethod(input: RequestInfo | URL, init?: RequestInit): string {
	if (init?.method) return init.method;
	return typeof input === "object" && "method" in input ? input.method : "GET";
}

export const BACKGROUND_HEADER = "x-ssg-background";

function isBackground(init?: RequestInit): boolean {
	if (!init?.headers) return false;
	return new Headers(init.headers).has(BACKGROUND_HEADER);
}

function withoutBackground(init: RequestInit): RequestInit {
	const headers = new Headers(init.headers);
	headers.delete(BACKGROUND_HEADER);
	return { ...init, headers };
}

function refuseDenied(input: RequestInfo | URL, init?: RequestInit): Response | null {
	const path = localPath(input);
	const cls = path === null ? null : routeClassOf(callMethod(input, init), path);
	const state = whoamiStore.get();
	if (cls === null || gateIn(state, cls) !== "denied") return null;
	if (!isBackground(init)) deniedStore.set({ role: state.role, required: cls });
	return new Response(JSON.stringify({ error: "role_denied", role: state.role, required: cls }), {
		status: 403,
		headers: { "Content-Type": "application/json" },
	});
}

export interface CallGateOptions {
	background?: boolean;
}

export class RoleGateError extends Error {
	constructor(message: string) {
		super(message);
		this.name = "RoleGateError";
	}
}

export function callRefusal(method: string, path: string, opts: CallGateOptions = {}): string | null {
	const cls = routeClassOf(method, path.split(/[?#]/)[0] ?? path);
	if (cls === null) return null;
	const state = whoamiStore.get();
	const gate = gateIn(state, cls);
	if (gate === "allowed") return null;
	if (gate === "denied" && opts.background !== true) deniedStore.set({ role: state.role, required: cls });
	return gateText(state, cls);
}

export function assertCallAllowed(method: string, path: string, opts: CallGateOptions = {}): void {
	const reason = callRefusal(method, path, opts);
	if (reason !== null) throw new RoleGateError(reason);
}

export function useCallDisabled(method: string, path: string, busy: boolean): boolean {
	const state = useWhoami();
	const cls = routeClassOf(method, path.split(/[?#]/)[0] ?? path);
	return busy || (cls !== null && gateIn(state, cls) !== "allowed");
}

export function callLimit(method: string, path: string, normal?: string): string | undefined {
	const cls = routeClassOf(method, path.split(/[?#]/)[0] ?? path);
	return cls === null ? normal : roleLimit(cls, normal);
}

const ROLE_WATCH = Symbol.for("sigmashake.roleDeniedWatch");

type WatchedFetch = typeof fetch & { [ROLE_WATCH]?: true };

export function watchRoleDenied(base: typeof fetch): typeof fetch {
	if ((base as WatchedFetch)[ROLE_WATCH]) return base;
	const watched = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const refused = refuseDenied(input, init);
		if (refused) return refused;
		const background = isBackground(init);
		const res = await base(input, background && init ? withoutBackground(init) : init);
		if (res.status === 403 && !background) void noteRoleDenied(res);
		return res;
	}) as WatchedFetch;
	watched[ROLE_WATCH] = true;
	return watched;
}

export function resetWhoamiForTest(): void {
	whoamiStore.set(UNKNOWN);
	deniedStore.set(null);
}
