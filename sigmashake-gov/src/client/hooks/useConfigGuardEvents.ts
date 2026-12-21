import { CONFIG_GUARD_WIRING } from "./useGuard";
import { createGuardEventsHook, type GuardFeedItem } from "./useGuardEvents";

export type ConfigGuardFeedItem = GuardFeedItem;

export const useConfigGuardEvents = createGuardEventsHook(CONFIG_GUARD_WIRING);
