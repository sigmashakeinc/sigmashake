import React from "react";
import ReactDOM from "react-dom/client";
import { App, chunkForPath } from "./App";
import { applyStoredDensity } from "./hooks/useDensity";
import { applyStoredTheme } from "./hooks/useTheme";
import { cleanBootUrl } from "./lib/boot-url";
import { installHomeKick } from "./lib/home-kick";
import { initHostBridge } from "./lib/hostBridge";
import { installLiveSlowAttribute } from "./lib/liveThrottle";
import { isUgcGatedWebview } from "./lib/mas";
import { startStreamStatePoll } from "./lib/streamStatePoll";
import { watchEngineMarker } from "./terminal/desktopHost";
import { MAS_HIDDEN_NAV_PATHS, PRO_NAV_SECTIONS } from "./lib/nav-sections";
import { orderChunkLoaders, startIdlePrefetch } from "./lib/route-prefetch";
import { watchAuthLoss } from "./lib/session-data";
import { loadWhoami, watchRoleDenied } from "./lib/whoami";
import "@ssdesign/console-shell.css";
import "./index.css";
import "./lib/liveThrottle.css";

cleanBootUrl();

applyStoredTheme();
applyStoredDensity();

const hostReady = initHostBridge();

installLiveSlowAttribute();

globalThis.fetch = watchAuthLoss(watchRoleDenied(globalThis.fetch));
void loadWhoami();

startStreamStatePoll();

const root = document.getElementById("app-root");
if (!root) throw new Error("Missing #app-root");
void hostReady.then(startApp);

function startApp(): void {
	watchEngineMarker();
	ReactDOM.createRoot(root as HTMLElement).render(
		<React.StrictMode>
			<App />
		</React.StrictMode>,
	);
	startBackgroundLoads();
}

function startBackgroundLoads(): void {
	const hidden = isUgcGatedWebview() ? MAS_HIDDEN_NAV_PATHS : new Set<string>();
	if (new URLSearchParams(window.location.search).get("embed") !== "1") {
		installHomeKick();
		startIdlePrefetch(
			orderChunkLoaders(
				PRO_NAV_SECTIONS.flatMap((section) => section.items)
					.map((item) => item.path)
					.filter((path) => !hidden.has(path)),
				chunkForPath,
			),
		);
	}
}
