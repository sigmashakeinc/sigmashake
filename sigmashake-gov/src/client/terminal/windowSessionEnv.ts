import { browserStorage } from "./chrome/sessionSidebarModel";

const WINDOW_ENV_FIELD_LIST = [
	{ key: "BUILD_GATE_TEST_SLOTS", label: "Test gate slots", min: 1, max: 16, start: 10 },
	{
		key: "CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS",
		label: "Workflow max concurrent agents",
		min: 1,
		max: 16,
		start: 8,
	},
	{ key: "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", label: "Subagent spawn depth", min: 1, max: 8, start: 2 },
] as const;

export type WindowEnvKey = (typeof WINDOW_ENV_FIELD_LIST)[number]["key"];

export interface WindowEnvField {
	readonly key: WindowEnvKey;
	readonly label: string;
	readonly min: number;
	readonly max: number;
	readonly start: number;
}

export const WINDOW_ENV_FIELDS: readonly WindowEnvField[] = WINDOW_ENV_FIELD_LIST;

export type WindowSessionEnv = Partial<Record<WindowEnvKey, number>>;

export type WindowEnvDraft = Readonly<Record<WindowEnvKey, string>>;

export type WindowEnvParse =
	| { ok: true; env: WindowSessionEnv }
	| { ok: false; errors: Partial<Record<WindowEnvKey, string>> };

export interface WindowEnvStore {
	getItem(key: string): string | null;
	setItem(key: string, value: string): void;
	removeItem(key: string): void;
}

export interface WindowLineage {
	sourceId: string | undefined;
	newId: string;
}

export const WINDOW_ENV_STORAGE_PREFIX = "ssg.terminal.windowEnv.";

export const NEW_SESSION_ENV_STORAGE_KEY = "ssg.terminal.newSessionEnv";

function browserStore(): WindowEnvStore | null {
	return browserStorage();
}

function storageKey(windowId: string): string {
	return WINDOW_ENV_STORAGE_PREFIX + windowId;
}

function parseWindowEnvField(
	field: WindowEnvField,
	raw: string,
): { value?: number; error?: string } {
	const text = raw.trim();
	if (text === "") return {};
	const error = `Enter a whole number from ${field.min} to ${field.max}.`;
	if (!/^\d+$/.test(text)) return { error };
	const value = Number(text);
	if (!Number.isSafeInteger(value) || value < field.min || value > field.max) return { error };
	return { value };
}

export function parseWindowEnvDraft(draft: WindowEnvDraft): WindowEnvParse {
	const env: WindowSessionEnv = {};
	const errors: Partial<Record<WindowEnvKey, string>> = {};
	for (const field of WINDOW_ENV_FIELDS) {
		const result = parseWindowEnvField(field, draft[field.key]);
		if (result.error !== undefined) errors[field.key] = result.error;
		else if (result.value !== undefined) env[field.key] = result.value;
	}
	return Object.keys(errors).length === 0 ? { ok: true, env } : { ok: false, errors };
}

export function draftFromWindowEnv(env: WindowSessionEnv): WindowEnvDraft {
	const entries = WINDOW_ENV_FIELDS.map((field) => {
		const value = env[field.key];
		return [field.key, value === undefined ? "" : String(value)] as const;
	});
	return Object.fromEntries(entries) as WindowEnvDraft;
}

function clampEnvValue(field: WindowEnvField, value: number): number {
	return Math.min(field.max, Math.max(field.min, value));
}

export function stepWindowEnvValue(
	field: WindowEnvField,
	current: number | undefined,
	direction: 1 | -1,
): number | undefined {
	if (current === undefined) return direction === 1 ? clampEnvValue(field, field.start) : undefined;
	return clampEnvValue(field, current + direction);
}

export function canStepWindowEnv(
	field: WindowEnvField,
	current: number | undefined,
	direction: 1 | -1,
): boolean {
	return stepWindowEnvValue(field, current, direction) !== current;
}

export function withWindowEnvValue(
	env: WindowSessionEnv,
	key: WindowEnvKey,
	value: number | undefined,
): WindowSessionEnv {
	const next: WindowSessionEnv = { ...env };
	if (value === undefined) delete next[key];
	else next[key] = value;
	return next;
}

function sanitizeWindowSessionEnv(value: unknown): WindowSessionEnv {
	const out: WindowSessionEnv = {};
	if (typeof value !== "object" || value === null || Array.isArray(value)) return out;
	const record = value as Record<string, unknown>;
	for (const field of WINDOW_ENV_FIELDS) {
		const stored = record[field.key];
		if (
			typeof stored === "number" &&
			Number.isSafeInteger(stored) &&
			stored >= field.min &&
			stored <= field.max
		) {
			out[field.key] = stored;
		}
	}
	return out;
}

function readEnvRecord(key: string, store: WindowEnvStore | null): WindowSessionEnv {
	if (store === null) return {};
	let raw: string | null;
	try {
		raw = store.getItem(key);
	} catch {
		return {};
	}
	if (raw === null) return {};
	let parsed: unknown;
	try {
		parsed = JSON.parse(raw);
	} catch {
		return {};
	}
	return sanitizeWindowSessionEnv(parsed);
}

function writeEnvRecord(key: string, env: WindowSessionEnv, store: WindowEnvStore | null): void {
	if (store === null) return;
	try {
		if (Object.keys(env).length === 0) store.removeItem(key);
		else store.setItem(key, JSON.stringify(env));
	} catch {
		return;
	}
}

export function loadWindowSessionEnv(
	windowId: string,
	store: WindowEnvStore | null = browserStore(),
): WindowSessionEnv {
	return readEnvRecord(storageKey(windowId), store);
}

export function saveWindowSessionEnv(
	windowId: string,
	env: WindowSessionEnv,
	store: WindowEnvStore | null = browserStore(),
): void {
	writeEnvRecord(storageKey(windowId), env, store);
}

export function loadNewSessionDefaults(
	store: WindowEnvStore | null = browserStore(),
): WindowSessionEnv {
	return readEnvRecord(NEW_SESSION_ENV_STORAGE_KEY, store);
}

export function saveNewSessionDefaults(
	env: WindowSessionEnv,
	store: WindowEnvStore | null = browserStore(),
): void {
	writeEnvRecord(NEW_SESSION_ENV_STORAGE_KEY, env, store);
}

export function resolveWindowEnv(
	override: WindowSessionEnv | undefined,
	windowEnv: WindowSessionEnv | undefined,
	defaults: WindowSessionEnv | undefined,
): WindowSessionEnv {
	const out: WindowSessionEnv = {};
	for (const field of WINDOW_ENV_FIELDS) {
		const value = override?.[field.key] ?? windowEnv?.[field.key] ?? defaults?.[field.key];
		if (value !== undefined) out[field.key] = value;
	}
	return out;
}

export function mergeCreateEnv(
	existingEnv: Readonly<Record<string, string>> | undefined,
	windowEnv: WindowSessionEnv | undefined,
): Record<string, string> | undefined {
	const out: Record<string, string> = {};
	for (const field of WINDOW_ENV_FIELDS) {
		const value = windowEnv?.[field.key];
		if (value !== undefined) out[field.key] = String(value);
	}
	if (existingEnv !== undefined) Object.assign(out, existingEnv);
	return Object.keys(out).length > 0 ? out : undefined;
}

export function resolveCreateEnv(input: {
	existingEnv?: Readonly<Record<string, string>>;
	override?: WindowSessionEnv;
	windowEnv?: WindowSessionEnv;
	defaults?: WindowSessionEnv;
}): Record<string, string> | undefined {
	const resolved = resolveWindowEnv(input.override, input.windowEnv, input.defaults);
	return mergeCreateEnv(input.existingEnv, resolved);
}

export function createEnvForWindow(
	windowId: string | undefined,
	existingEnv?: Readonly<Record<string, string>>,
	store?: WindowEnvStore | null,
): Record<string, string> | undefined {
	const windowEnv = windowId === undefined ? undefined : loadWindowSessionEnv(windowId, store);
	return resolveCreateEnv({
		existingEnv,
		windowEnv,
		defaults: loadNewSessionDefaults(store),
	});
}

export function inheritWindowSessionEnv(
	fromWindowId: string | undefined,
	toWindowId: string,
	store: WindowEnvStore | null = browserStore(),
): void {
	if (fromWindowId === undefined) return;
	saveWindowSessionEnv(toWindowId, loadWindowSessionEnv(fromWindowId, store), store);
}

export function adoptWindowLineage(
	lineage: WindowLineage | undefined,
	store: WindowEnvStore | null = browserStore(),
): string | undefined {
	if (lineage === undefined) return undefined;
	inheritWindowSessionEnv(lineage.sourceId, lineage.newId, store);
	return lineage.newId;
}

export function forgetWindowSessionEnv(
	windowId: string,
	store: WindowEnvStore | null = browserStore(),
): void {
	saveWindowSessionEnv(windowId, {}, store);
}
