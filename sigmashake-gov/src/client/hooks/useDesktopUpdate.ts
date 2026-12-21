import { useEffect, useSyncExternalStore } from "react";
import {
	type DesktopUpdateReadyState,
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSubscribe,
} from "./sseStore";

export function useDesktopUpdate(): DesktopUpdateReadyState | null {
	const snapshot = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);
	useEffect(() => sseStoreRegister(["desktop-update-ready"]), []);
	return snapshot.desktopUpdate;
}
