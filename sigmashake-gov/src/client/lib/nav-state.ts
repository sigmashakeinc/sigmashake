import type { WizardState } from "../hooks/useWizardState";
import { wizardGateRequired } from "../hooks/useWizardState";

export type WizardSetupGateDecision = "unavailable" | "active" | "clear";

export function resolveWizardSetupGate(
	wizardLoading: boolean,
	wizardError: string | null,
	wizardStateData: WizardState | null,
	wizardDone: boolean,
): WizardSetupGateDecision {
	if (wizardDone || wizardLoading) return "clear";
	if (wizardError !== null || wizardStateData === null) return "unavailable";
	return wizardGateRequired(wizardStateData) ? "active" : "clear";
}

export function shouldReapplyTermsGate(
	wizardState: WizardState | null,
	wizardLoading: boolean,
	previousGateActive: boolean,
): boolean {
	if (wizardLoading) {
		return previousGateActive;
	}
	if (wizardState === null) {
		return false;
	}
	return wizardGateRequired(wizardState);
}

export function resolveDashboardPathname(
	pathname: string,
	wizardGateActive: boolean,
): string {
	if (
		(pathname === "/wizard" || pathname.startsWith("/wizard/")) &&
		!wizardGateActive
	)
		return "/";
	if (pathname === "/insights") return "/";
	return pathname;
}

export function resolveHostBasePathname(
  hostBase: string | null,
  pathname: string,
): string {
  if (hostBase === null || !hostBase.startsWith("/")) return pathname;
  if (hostBase === "/") return pathname;
  return pathname === hostBase ? "/" : pathname;
}

export function isGraphEmbedRequest(pathname: string, search: string): boolean {
  if (pathname !== "/graph") return false;
  try {
    return new URLSearchParams(search).get("embed") === "1";
  } catch {
    return false;
  }
}

export function isGraphEmbedFrameAllRequest(
  pathname: string,
  search: string,
): boolean {
  if (!isGraphEmbedRequest(pathname, search)) return false;
  try {
    return new URLSearchParams(search).get("frame") === "all";
  } catch {
    return false;
  }
}

let _storage: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null = null;

function getStorage(): Pick<
	Storage,
	"getItem" | "setItem" | "removeItem"
> | null {
	if (_storage !== null) return _storage;
	try {
		return typeof sessionStorage !== "undefined" ? sessionStorage : null;
	} catch {
		return null;
	}
}

export function __setDraftStorageForTest(
	store: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null,
): void {
	_storage = store;
}

const DRAFT_PREFIX = "ssg:draft";

export function draftKey(route: string, formId: string): string {
	const normalized =
		route === "/" ? "/" : route.replace(/\/+$/, "").toLowerCase();
	return `${DRAFT_PREFIX}:${normalized}:${formId}`;
}

export function saveDraft(key: string, data: Record<string, unknown>): void {
	const store = getStorage();
	if (!store) return;
	try {
		store.setItem(key, JSON.stringify(data));
	} catch {
	}
}

export function loadDraft(key: string): Record<string, unknown> | null {
	const store = getStorage();
	if (!store) return null;
	try {
		const raw = store.getItem(key);
		if (raw === null) return null;
		const parsed: unknown = JSON.parse(raw);
		if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed))
			return null;
		return parsed as Record<string, unknown>;
	} catch {
		return null;
	}
}

export function clearDraft(key: string): void {
	const store = getStorage();
	if (!store) return;
	try {
		store.removeItem(key);
	} catch {
	}
}

function isScalarOrNull(value: unknown): boolean {
	return (
		value === null ||
		typeof value === "string" ||
		typeof value === "number" ||
		typeof value === "boolean"
	);
}

function canReplaceDefault(draftVal: unknown, defaultVal: unknown): boolean {
	if (isScalarOrNull(draftVal)) return true;
	if (
		typeof draftVal === "object" &&
		!Array.isArray(draftVal) &&
		typeof defaultVal === "object"
	) {
		return true;
	}
	return Array.isArray(draftVal) && Array.isArray(defaultVal);
}

export function mergeDraft<T extends Record<string, unknown>>(
	defaults: T,
	draft: Record<string, unknown> | null | undefined,
): T {
	if (!draft) return defaults;
	const result: Record<string, unknown> = { ...defaults };
	for (const key of Object.keys(defaults)) {
		if (!(key in draft)) continue;
		const draftVal = draft[key];
		if (canReplaceDefault(draftVal, defaults[key])) result[key] = draftVal;
	}
	return result as T;
}
