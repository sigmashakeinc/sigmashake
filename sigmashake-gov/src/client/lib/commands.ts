import {applyAndStoreTheme, currentThemeId, nextThemeId} from "../hooks/useTheme";
import {csrfToken} from "./csrf";
import {isUgcGatedWebview} from "./mas";
import {pluginHrefToAppHref} from "./nav-sections";
import {reloadPlugins} from "./plugins";
import {assertCallAllowed} from "./whoami";

export function navigate(target: string): void {
	const path = pluginHrefToAppHref(target);
	if (
		path.startsWith("/plugins/") ||
		path === "/workspace" ||
		path.startsWith("/workspace/")
	) {
		window.location.assign(path);
		return;
	}
	history.pushState(null, "", path);
	window.dispatchEvent(new PopStateEvent("popstate"));
}

export interface PaletteItem {
	id: string;
	label: string;
	hint: string;
	group: string;
	keywords?: string;
	run: () => void;
}

export const UGC_HIDDEN_PALETTE_IDS: ReadonlySet<string> = new Set([
	"nav:/hub",
	"nav:/hub/connect",
	"nav:/hub/publish",
	"nav:/publish-plugin",
	"act:hub:open",
]);

export function visiblePaletteItems<T extends {id: string}>(
	items: readonly T[],
): T[] {
	if (!isUgcGatedWebview()) return [...items];
	return items.filter((it) => !UGC_HIDDEN_PALETTE_IDS.has(it.id));
}

export const NAV_ITEMS: PaletteItem[] = [
	{
		id: "nav:/",
		label: "Insights",
		hint: "/",
		group: "Pages",
		keywords: "dashboard overview start counters activity telemetry insights",
		run: () => navigate("/"),
	},
	{
		id: "nav:/terminal",
		label: "Terminal",
		hint: "/terminal",
		group: "Pages",
		keywords: "terminal shell pty console tty command line",
		run: () => navigate("/terminal"),
	},
	{
		id: "nav:/mono",
		label: "Mono (concept)",
		hint: "/mono",
		group: "Pages",
		keywords: "mono monorepo goal chat route projects sessions canvas concept",
		run: () => navigate("/mono"),
	},
	{
		id: "nav:/approvals",
		label: "Approvals",
		hint: "/approvals",
		group: "Pages",
		keywords: "pending approve deny gate",
		run: () => navigate("/approvals"),
	},
	{
		id: "nav:/rules",
		label: "Rules",
		hint: "/rules",
		group: "Pages",
		keywords: "guardrails policy dsl",
		run: () => navigate("/rules"),
	},
	{
		id: "nav:/hub",
		label: "Hub",
		hint: "/hub",
		group: "Pages",
		keywords: "rulesets marketplace community",
		run: () => navigate("/hub"),
	},
	{
		id: "nav:/firewall",
		label: "Firewall",
		hint: "/firewall",
		group: "Pages",
		keywords: "ufw nftables netsh pf network egress ports rules deny allow",
		run: () => navigate("/firewall"),
	},
	{
		id: "nav:/sandbox",
		label: "Sandbox",
		hint: "/sandbox",
		group: "Pages",
		keywords: "cursor networkpolicy egress posture adapters",
		run: () => navigate("/sandbox"),
	},
	{
		id: "nav:/audit",
		label: "Audit log",
		hint: "/audit",
		group: "Pages",
		keywords: "history activity log evals",
		run: () => navigate("/audit"),
	},
	{
		id: "nav:/agents",
		label: "Agents",
		hint: "/agents",
		group: "Pages",
		keywords: "adapters clients claude cursor",
		run: () => navigate("/agents"),
	},
	{
		id: "nav:/graph",
		label: "Graph",
		hint: "/graph",
		group: "Pages",
		keywords: "sessions timeline chart",
		run: () => navigate("/graph"),
	},
	{
		id: "nav:/sessions",
		label: "Sessions",
		hint: "/sessions",
		group: "Pages",
		keywords: "history transcripts",
		run: () => navigate("/sessions"),
	},
	{
		id: "nav:/observability",
		label: "Observability",
		hint: "/observability",
		group: "Pages",
		keywords: "metrics latency telemetry",
		run: () => navigate("/observability"),
	},
	{
		id: "nav:/monitor",
		label: "Monitor",
		hint: "/monitor",
		group: "Pages",
		keywords: "live tail watch",
		run: () => navigate("/monitor"),
	},
	{
		id: "nav:/notifications",
		label: "Notifications",
		hint: "/notifications",
		group: "Pages",
		keywords: "alerts inbox",
		run: () => navigate("/notifications"),
	},
	{
		id: "nav:/plugins",
		label: "Plugins",
		hint: "/plugins",
		group: "Pages",
		keywords: "extensions marketplace",
		run: () => navigate("/plugins"),
	},
	{
		id: "nav:/setup",
		label: "Setup",
		hint: "/setup",
		group: "Pages",
		keywords: "wizard onboarding install",
		run: () => navigate("/setup"),
	},
	{
		id: "nav:/profile",
		label: "Profile",
		hint: "/profile",
		group: "Pages",
		keywords: "settings account",
		run: () => navigate("/profile"),
	},
	{
		id: "nav:/debug",
		label: "Debug",
		hint: "/debug",
		group: "Pages",
		keywords: "inspector internals",
		run: () => navigate("/debug"),
	},
	{
		id: "nav:/support",
		label: "Support",
		hint: "/support",
		group: "Pages",
		keywords: "help ticket feedback",
		run: () => navigate("/support"),
	},
	{
		id: "nav:/config-guard",
		label: "Config Guard",
		hint: "/config-guard",
		group: "Pages",
		keywords: "config guard settings tamper protect configuration",
		run: () => navigate("/config-guard"),
	},
	{
		id: "nav:/memory-guard",
		label: "Memory Guard",
		hint: "/memory-guard",
		group: "Pages",
		keywords: "memory guard claude md poisoning protect",
		run: () => navigate("/memory-guard"),
	},
	{
		id: "nav:/spending-limits",
		label: "Spending Limits",
		hint: "/spending-limits",
		group: "Pages",
		keywords: "spending limits budget cost cap money quota",
		run: () => navigate("/spending-limits"),
	},
	{
		id: "nav:/guardrails",
		label: "Guardrails",
		hint: "/guardrails",
		group: "Pages",
		keywords: "guardrails protections posture presets",
		run: () => navigate("/guardrails"),
	},
	{
		id: "nav:/checklist",
		label: "Checklist",
		hint: "/checklist",
		group: "Pages",
		keywords: "checklist onboarding tasks steps todo",
		run: () => navigate("/checklist"),
	},
	{
		id: "nav:/try",
		label: "Sandbox",
		hint: "/try",
		group: "Pages",
		keywords: "try sandbox playground simulator dry run test",
		run: () => navigate("/try"),
	},
	{
		id: "nav:/backup",
		label: "Backup",
		hint: "/backup",
		group: "Pages",
		keywords: "backup export import restore snapshot bundle",
		run: () => navigate("/backup"),
	},
	{
		id: "nav:/persistence",
		label: "Persistence",
		hint: "/persistence",
		group: "Pages",
		keywords: "persistence autostart startup daemon launch boot",
		run: () => navigate("/persistence"),
	},
	{
		id: "nav:/publish-plugin",
		label: "Publish Plugin",
		hint: "/publish-plugin",
		group: "Pages",
		keywords: "publish plugin author release develop",
		run: () => navigate("/publish-plugin"),
	},
	{
		id: "nav:/hub/connect",
		label: "Connect Hub Account",
		hint: "/hub/connect",
		group: "Pages",
		keywords: "hub connect github login account link",
		run: () => navigate("/hub/connect"),
	},
	{
		id: "nav:/hub/publish",
		label: "Publish to Hub",
		hint: "/hub/publish",
		group: "Pages",
		keywords: "hub publish ruleset share release",
		run: () => navigate("/hub/publish"),
	},
];

export async function apiPost(path: string, body?: unknown): Promise<void> {
	assertCallAllowed("POST", path);
	const tok = csrfToken();
	const headers: Record<string, string> = {
		"Content-Type": "application/json",
		"X-SSG-Human-Confirm": "1",
	};
	if (tok) headers["X-SigmaShake-Token"] = tok;
	await fetch(path, {
		method: "POST",
		headers,
		body: body ? JSON.stringify(body) : null,
		credentials: "same-origin",
	}).catch(() => {});
}

function runPost(path: string, body?: unknown): void {
	apiPost(path, body).catch(() => {});
}

export const ACTION_ITEMS: PaletteItem[] = [
	{
		id: "act:mode:ask",
		label: "Set mode → Ask",
		hint: "every tool call prompts",
		group: "Actions",
		keywords: "mode ask gate prompt",
		run: () => runPost("/api/json/mode", { mode: "ask" }),
	},
	{
		id: "act:mode:allow",
		label: "Set mode → Allow",
		hint: "auto-allow everything",
		group: "Actions",
		keywords: "mode allow auto bypass",
		run: () => runPost("/api/json/mode", { mode: "allow" }),
	},
	{
		id: "act:mode:deny",
		label: "Set mode → Deny",
		hint: "block everything (panic)",
		group: "Actions",
		keywords: "mode deny panic block",
		run: () => runPost("/api/json/mode", { mode: "deny" }),
	},
	{
		id: "act:rules:sync",
		label: "Sync rule files → DB",
		hint: "POST /api/rules/sync-to-db",
		group: "Actions",
		keywords: "rules sync drift",
		run: () => runPost("/api/rules/sync-to-db"),
	},
	{
		id: "act:rules:reload",
		label: "Force-reload rules from disk",
		hint: "POST /api/rules/force-reload",
		group: "Actions",
		keywords: "reload refresh rules",
		run: () => runPost("/api/rules/force-reload"),
	},
	{
		id: "act:plugins:reload",
		label: "Reload plugin registry",
		hint: "POST /api/json/plugins/reload",
		group: "Actions",
		keywords: "plugins reload",
		run: () => reloadPlugins(),
	},
	{
		id: "act:hard-reload",
		label: "Hard reload dashboard",
		hint: "window.location.reload()",
		group: "Actions",
		keywords: "refresh reload cache bust",
		run: () => window.location.reload(),
	},
	{
		id: "act:theme:toggle",
		label: "Toggle theme (next preset)",
		hint: "html[data-theme]",
		group: "Actions",
		keywords: "theme dark light mode",
		run: () => {
			applyAndStoreTheme(nextThemeId(currentThemeId()));
		},
	},
	{
		id: "act:copy-url",
		label: "Copy current page URL",
		hint: "clipboard",
		group: "Actions",
		keywords: "copy url link share",
		run: () => {
			navigator.clipboard?.writeText(location.href).catch(() => {});
		},
	},
	{
		id: "act:docs:open",
		label: "Open SigmaShake docs",
		hint: "docs.sigmashake.com",
		group: "External",
		keywords: "docs help reference",
		run: () => window.open("https://docs.sigmashake.com", "_blank"),
	},
	{
		id: "act:hub:open",
		label: "Open SigmaShake source",
		hint: "github.com/sigmashakeinc/sigmashake",
		group: "External",
		keywords: "hub rulesets browse source github repository",
		run: () => window.open("https://github.com/sigmashakeinc/sigmashake", "_blank"),
	},
];

export function score(query: string, hay: string): number {
	if (!query) return 0;
	const q = query.toLowerCase();
	const h = hay.toLowerCase();
	const direct = h.indexOf(q);
	if (direct === 0) return 1000;
	if (direct > 0) return 600 - direct;
	let qi = 0;
	let last = -1;
	let gaps = 0;
	for (let i = 0; i < h.length && qi < q.length; i++) {
		if (h[i] === q[qi]) {
			if (last >= 0) gaps += i - last - 1;
			last = i;
			qi++;
		}
	}
	if (qi < q.length) return -1;
	return 200 - gaps;
}

export function rankItem(query: string, it: PaletteItem): number {
	if (!query) return 1;
	const a = score(query, it.label);
	const b = score(query, it.hint);
	const c = it.keywords ? score(query, it.keywords) : -1;
	const m = Math.max(a, b, c);
	return m;
}
