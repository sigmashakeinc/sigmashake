import {
	isBundleChangePending,
	isTerminalIslandMounted,
} from "../hooks/useDaemonRestartReload";
import { hardReload } from "./hard-reload";

export const CHUNK_RELOAD_KEY = "ssg-chunk-reload-at";
export const RELOAD_WINDOW_MS = 10_000;

export class StaleBundleError extends Error {
	override readonly cause: unknown;
	constructor(cause: unknown) {
		super("A new version is ready. Reload when convenient.");
		this.name = "StaleBundleError";
		this.cause = cause;
	}
}

export interface LoadChunkDeps {
	storage?: Pick<Storage, "getItem" | "setItem"> | null;
	now?: () => number;
	reload?: () => Promise<void>;
	terminalMounted?: () => boolean;
	bundleChanged?: () => boolean;
}

function defaultStorage(): LoadChunkDeps["storage"] {
	try {
		return typeof sessionStorage === "undefined" ? null : sessionStorage;
	} catch {
		return null;
	}
}

function lastReloadAt(storage: LoadChunkDeps["storage"]): number {
	try {
		return Number(storage?.getItem(CHUNK_RELOAD_KEY) ?? 0);
	} catch {
		return 0;
	}
}

function stampReload(
	storage: Pick<Storage, "setItem">,
	now: number,
): boolean {
	try {
		storage.setItem(CHUNK_RELOAD_KEY, String(now));
		return true;
	} catch {
		return false;
	}
}

function takeReloadSlot(deps: LoadChunkDeps): boolean {
	const storage = deps.storage === undefined ? defaultStorage() : deps.storage;
	const now = (deps.now ?? Date.now)();
	const last = lastReloadAt(storage);
	if (!storage || now - last < RELOAD_WINDOW_MS) return false;
	return stampReload(storage, now);
}

function parkedTerminalError(error: unknown, deps: LoadChunkDeps): unknown {
	return (deps.bundleChanged ?? isBundleChangePending)()
		? new StaleBundleError(error)
		: error;
}

export async function loadChunk<M>(
	load: () => Promise<M>,
	deps: LoadChunkDeps = {},
): Promise<M> {
	try {
		return await load();
	} catch (error) {
		if ((deps.terminalMounted ?? isTerminalIslandMounted)()) {
			throw parkedTerminalError(error, deps);
		}
		if (!takeReloadSlot(deps)) throw error;
		await (deps.reload ?? hardReload)();
		return new Promise<M>(() => {});
	}
}
