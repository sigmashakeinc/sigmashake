import {
	hostMode,
	hostSnapshot,
	storeGated,
	storePlatform,
} from "./hostBridge";
import {
	legacyIsFlatpak,
	legacyIsMAS,
	legacyMasPlatform,
} from "./legacyHostCompat";

const hostWindow = (): object | undefined =>
	typeof window === "undefined" ? undefined : (window as object);

export const isMASWebview = (): boolean => {
	const w = hostWindow();
	if (w === undefined) return false;
	switch (hostMode(w)) {
		case "legacy":
			return legacyIsMAS(w);
		case "strict":
			return true;
		case "bridge":
			return storeGated(hostSnapshot(w));
	}
};

export const isFlatpakWebview = (): boolean => {
	const w = hostWindow();
	if (w === undefined) return false;
	switch (hostMode(w)) {
		case "legacy":
			return legacyIsFlatpak(w);
		case "strict":
			return false;
		case "bridge":
			return hostSnapshot(w).lane === "flatpak";
	}
};

export const isUgcGatedWebview = (): boolean => isMASWebview() || isFlatpakWebview();

export const masPlatform = (): "windows" | "mac" | null => {
	const w = hostWindow();
	if (w === undefined) return null;
	switch (hostMode(w)) {
		case "legacy":
			return legacyMasPlatform(w);
		case "strict":
			return null;
		case "bridge":
			return storePlatform(hostSnapshot(w));
	}
};

export const isWindowsStoreWebview = (): boolean => masPlatform() === "windows";

