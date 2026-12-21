import {
	createGuardController,
	createGuardHealthHook,
	createGuardModeController,
	createGuardPolicyHook,
	createGuardToggle,
	MEMORY_GUARD_WIRING,
	notifyGuardChanged,
} from "./useGuard";

export function notifyMemoryGuardChanged(): void {
	notifyGuardChanged(MEMORY_GUARD_WIRING);
}

export const useMemoryGuardHealth = createGuardHealthHook(MEMORY_GUARD_WIRING);
export const useMemoryGuard = createGuardController(MEMORY_GUARD_WIRING);
export const useMemoryGuardToggle = createGuardToggle(MEMORY_GUARD_WIRING);
export const useMemoryGuardMode = createGuardModeController(MEMORY_GUARD_WIRING);
export const useMemoryGuardPolicy = createGuardPolicyHook(MEMORY_GUARD_WIRING);
