import {
	CONFIG_GUARD_WIRING,
	createGuardController,
	createGuardHealthHook,
	createGuardModeController,
	createGuardPolicyHook,
	createGuardToggle,
	type GlobOverride,
	type GuardDiffResult,
	type GuardFile,
	type GuardGitCommit,
	type GuardHealth,
	type GuardHealthEmbed,
	type GuardHistoryResult,
	type GuardMode,
	type GuardPolicyController,
	type GuardStatus,
	type GuardVersion,
	type HealthResponse,
	type IntegrityEvent,
	type Policy,
	type PolicyLevel,
	notifyGuardChanged,
} from "./useGuard";

export type ConfigGuardStatus = GuardStatus;
export type ConfigGuardMode = GuardMode;
export type ConfigGuardHealth = GuardHealth;
export type ConfigGuardHealthEmbed = GuardHealthEmbed;
export type ConfigGuardFile = GuardFile;
export type ConfigGuardVersion = GuardVersion;
export type ConfigGuardGitCommit = GuardGitCommit;
export type ConfigGuardHistoryResult = GuardHistoryResult;
export type ConfigGuardDiffResult = GuardDiffResult;
export type ConfigIntegrityEvent = IntegrityEvent;
export type { GlobOverride, GuardPolicyController, HealthResponse, Policy, PolicyLevel };

export interface ConfigGuardFilesResult {
	enabled: boolean;
	count: number;
	files: ConfigGuardFile[];
}

export function notifyConfigGuardChanged(): void {
	notifyGuardChanged(CONFIG_GUARD_WIRING);
}

export const useConfigGuardHealth = createGuardHealthHook(CONFIG_GUARD_WIRING);
export const useConfigGuard = createGuardController(CONFIG_GUARD_WIRING);
export const useConfigGuardToggle = createGuardToggle(CONFIG_GUARD_WIRING);
export const useConfigGuardMode = createGuardModeController(CONFIG_GUARD_WIRING);
export const useConfigGuardPolicy = createGuardPolicyHook(CONFIG_GUARD_WIRING);
