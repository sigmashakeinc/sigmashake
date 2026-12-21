import { MEMORY_GUARD_WIRING } from "./useGuard";
import { createGuardEventsHook, type GuardFeedItem } from "./useGuardEvents";

export type MemoryGuardFeedItem = GuardFeedItem;

export const useMemoryGuardEvents = createGuardEventsHook(MEMORY_GUARD_WIRING);
