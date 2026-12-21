export type TutorialPlacement =
	| "top"
	| "bottom"
	| "left"
	| "right"
	| "auto"
	| "center";

export interface TutorialStep {
	target?: string;
	title: string;
	body: string;
	placement?: TutorialPlacement;
}

export interface Tutorial {
	id: string;
	title: string;
	steps: TutorialStep[];
}

function replayStep(): TutorialStep {
	return {
		target: '[data-tutorial="app-tutorial-btn"]',
		title: "Replay anytime",
		body: "That's the tour. Reopen this walkthrough whenever you need it from the Tutorial button — every page has its own.",
		placement: "bottom",
	};
}

function navStep(): TutorialStep {
	return {
		target: '[data-tutorial="app-sidebar"]',
		title: "Move around",
		body: "The rail on the far left has one icon for each area — Overview, Rules, Activity and Tools. The sidebar next to it lists the pages of the current area, and your current page stays highlighted. Tip: press ⌘K (Ctrl+K) to jump to any page instantly.",
		placement: "right",
	};
}

const TUTORIALS = {
	"home-pro": {
		id: "home-pro",
		title: "Dashboard",
		steps: [
			{
				title: "Welcome to SigmaShake",
				body: "SigmaShake governs what your AI coding agents are allowed to do. Anything waiting on your decision surfaces at the top of this Dashboard — review those first; the live panels below show the full picture.",
			},
			{
				target: '[data-tutorial="cb-grid"]',
				title: "Live panels",
				body: "These panels stream straight from the governance engine: eval counters, the allow/block/ask/force/log/shadow decision mix, a telemetry feed and system vitals. They refresh on their own — no reload needed.",
			},
			{
				target: '[data-tutorial="cb-layout"]',
				title: "Make it yours",
				body: "Use the layout controls to enter edit mode, then drag and resize panels or swap layout presets. SigmaShake remembers the arrangement on this device.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="app-mode"]',
				title: "Enforcement mode",
				body: "This pill controls how hard SigmaShake enforces. Cycle On → Soft → Audit → Off when you need to temporarily loosen the guardrails.",
				placement: "bottom",
			},
			navStep(),
			replayStep(),
		],
	},
	graph: {
		id: "graph",
		title: "Graph",
		steps: [
			{
				title: "The live Graph",
				body: "Watch tool calls flow through the governance engine in real time. Each node is a decision; the graph redraws as your agent works.",
			},
			{
				target: '[data-tutorial="graph-panels"]',
				title: "Session panels",
				body: "Every active agent session gets its own panel. The busiest session takes the larger hero slot up top.",
			},
			{
				target: '[data-tutorial="graph-views"]',
				title: "View modes",
				body: "Switch between full, feed, stream and broadcast layouts depending on whether you're inspecting, demoing or streaming.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="graph-timeline"]',
				title: "Scrub time",
				body: "The timeline lets you rewind and replay what happened — pause the live feed and drag to any moment.",
				placement: "top",
			},
			{
				target: '[data-tutorial="graph-inspector"]',
				title: "Inspect a node",
				body: "Click any node and its details — tool, rule, latency, decision — appear in this side panel.",
				placement: "left",
			},
			{
				target: '[data-tutorial="graph-clear"]',
				title: "Clear the canvas",
				body: "Reset the view when it gets crowded. This only clears the display — your audit log keeps everything.",
				placement: "bottom",
			},
			replayStep(),
		],
	},
	sessions: {
		id: "sessions",
		title: "Sessions",
		steps: [
			{
				title: "Agent sessions",
				body: "Every run of an AI agent is grouped into a session. This page lists them all with per-session counts and outcomes.",
			},
			{
				target: '[data-tutorial="sessions-table"]',
				title: "The session list",
				body: "Each row is one session — client, action counts and decision mix. Click a row to open its full inspector.",
			},
			{
				target: '[data-tutorial="sessions-filter"]',
				title: "Find a session",
				body: "Filter by client, agent id or session key when the list gets long.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="sessions-refresh"]',
				title: "Refresh",
				body: "Sessions update as agents run — tap refresh to pull the very latest.",
				placement: "bottom",
			},
			replayStep(),
		],
	},
	"session-detail": {
		id: "session-detail",
		title: "Session Inspector",
		steps: [
			{
				title: "Session inspector",
				body: "A deep dive into one agent session — its decision breakdown, busiest tools and rules, latency profile and full audit trail.",
			},
			{
				target: '[data-tutorial="sd-back"]',
				title: "Back to the list",
				body: "This breadcrumb returns you to every session. Each row over there links to its own inspector.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="sd-audit"]',
				title: "Every action",
				body: "The audit panel lists each tool call in this session in order, with the rule that decided it and why.",
				placement: "top",
			},
			replayStep(),
		],
	},
	debug: {
		id: "debug",
		title: "Debug",
		steps: [
			{
				title: "AI-native debugger",
				body: "When a rule misfires, start here. The debugger surfaces root-cause analysis, eval timelines and live daemon state.",
			},
			{
				target: '[data-tutorial="debug-tabs"]',
				title: "Pick a lens",
				body: "Each tab is a different debugging view — RCA pack, eval flame chart, ssg:// watch, raw state and metrics.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="debug-pane"]',
				title: "The active view",
				body: "The selected lens renders here. The RCA pack is the fastest way to understand a misbehaving evaluation.",
				placement: "top",
			},
			replayStep(),
		],
	},
	rules: {
		id: "rules",
		title: "Rules",
		steps: [
			{
				title: "Your rules",
				body: "Rules are the policy SigmaShake enforces. This page is where you see, tune and monitor every one of them.",
			},
			{
				target: '[data-tutorial="rules-firewall"]',
				title: "Firewall controls",
				body: "The firewall card is the master switch — see how many rules are active and toggle enforcement in bulk.",
			},
			{
				target: '[data-tutorial="rules-stats"]',
				title: "Performance at a glance",
				body: "This bar shows how often rules fired and how fast the engine ran over your chosen time window.",
			},
			{
				target: '[data-tutorial="rules-top"]',
				title: "Busiest rules",
				body: "The chart ranks rules by how often they triggered. Click a bar to jump straight to that rule.",
			},
			{
				target: '[data-tutorial="rules-activity"]',
				title: "Blocks & holds",
				body: "See which rules are actually stopping or pausing your agent — the ones doing the real work.",
			},
			{
				target: '[data-tutorial="rules-recent"]',
				title: "Latest decisions",
				body: "A live strip of the most recent rule hits, so you can spot a noisy or misfiring rule fast.",
			},
			replayStep(),
		],
	},
	audit: {
		id: "audit",
		title: "Audit",
		steps: [
			{
				title: "The audit log",
				body: "Every action your AI agent attempted — and exactly what SigmaShake decided — is recorded here, in full.",
			},
			{
				target: '[data-tutorial="audit-filters"]',
				title: "Narrow it down",
				body: "Filter by decision, AI agent or tool to focus on just the activity you care about.",
				placement: "bottom",
			},
			{
				target: "#audit-search",
				title: "Search this page",
				body: "Full-text search across the current page of results — tool names, rule ids, commands and file paths.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="audit-config"]',
				title: "Storage budget",
				body: "Tune how many rows the audit log keeps before it rotates — right where you read the data.",
			},
			{
				target: '[data-tutorial="audit-sinks"]',
				title: "Forward your logs",
				body: "Stream audit events to a central logging destination for long-term retention or SIEM analysis.",
			},
			replayStep(),
		],
	},
	approvals: {
		id: "approvals",
		title: "Approvals",
		steps: [
			{
				title: "Approvals",
				body: "When a rule decides ASK, the action pauses here for your call. This page is your review queue.",
			},
			{
				target: '[data-tutorial="appr-stats"]',
				title: "Queue health",
				body: "A quick read on how many actions are waiting and how you've been responding to them.",
				placement: "bottom",
			},
			{
				target: ".ss-noisy-card",
				title: "Tame noisy rules",
				body: "If a rule asks too often, silence it from here instead of letting it interrupt every run.",
			},
			{
				target: '[data-tutorial="appr-pending"]',
				title: "Decide",
				body: "Each pending card shows the tool call and the rule that held it. Approve to let it through, deny to block it.",
			},
			{
				target: '[data-tutorial="appr-history"]',
				title: "Past decisions",
				body: "Everything you've already approved or denied, searchable, so you can revisit any call.",
			},
			replayStep(),
		],
	},
	profile: {
		id: "profile",
		title: "Profile",
		steps: [
			{
				title: "Performance profile",
				body: "Two tools in one: an eval profiler that finds governance bottlenecks, and a runtime inspector for the dashboard process itself.",
			},
			{
				target: '[data-tutorial="profile-tabs"]',
				title: "Switch tools",
				body: "Toggle between the eval profile and the runtime inspector here.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="profile-metrics"]',
				title: "The numbers",
				body: "Headline latency and throughput metrics for rule evaluation — your baseline for spotting regressions.",
			},
			replayStep(),
		],
	},
	agents: {
		id: "agents",
		title: "Agents",
		steps: [
			{
				title: "AI agents",
				body: "SigmaShake works with many AI coding tools. This page connects them and shows which are wired up.",
			},
			{
				target: '[data-tutorial="agents-active"]',
				title: "Connected agent",
				body: "The agent SigmaShake currently detects sits up top, with its live connection status.",
			},
			{
				target: '[data-tutorial="agents-filter"]',
				title: "Browse adapters",
				body: "Filter the list to see every supported agent, just the detected ones, or what's available to add.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="agents-list"]',
				title: "Wire one up",
				body: "Pick an agent to install the SigmaShake hook into it. Each row opens its setup details.",
			},
			{
				target: '[data-tutorial="agents-connections"]',
				title: "Where it's installed",
				body: "An overview of which projects each agent is governing.",
			},
			replayStep(),
		],
	},
	notifications: {
		id: "notifications",
		title: "Notifications",
		steps: [
			{
				title: "Notifications",
				body: "One place to answer \"is anything wrong?\" — rule drift, audit capacity, daemon health and noisy rules.",
			},
			{
				target: '[data-tutorial="notif-list"]',
				title: "What needs attention",
				body: "Each item is something SigmaShake noticed. An empty list means everything is healthy.",
			},
			navStep(),
			replayStep(),
		],
	},
	setup: {
		id: "setup",
		title: "Setup Status",
		steps: [
			{
				title: "Setup status",
				body: "A full health check of your SigmaShake install — daemon, native engine, rules directories and per-agent wiring.",
			},
			{
				target: '[data-tutorial="setup-protection"]',
				title: "Protection status",
				body: "The top card is the verdict. Green means you're protected; it always spells out the next action to take.",
			},
			{
				target: '[data-tutorial="setup-summary"]',
				title: "Overall roll-up",
				body: "The overall status, plus how many checks passed, need attention, or failed. Expand the details below to see and fix each one.",
			},
			replayStep(),
		],
	},
	simulator: {
		id: "simulator",
		title: "Try It",
		steps: [
			{
				title: "Try it",
				body: "A safe sandbox: run realistic scenarios past your rules and see what SigmaShake would allow, block, ask or log — nothing actually executes.",
			},
			{
				target: '[data-tutorial="try-scenarios"]',
				title: "Pick a scenario",
				body: "Scenarios are grouped by category. Choose one to load a realistic command.",
			},
			{
				target: '[data-tutorial="try-detail"]',
				title: "Review & run",
				body: "The selected scenario shows the exact command. Hit Run simulation to get a verdict.",
			},
			{
				target: "#tryit-result",
				title: "The verdict",
				body: "SigmaShake explains its decision here — what it decided, why, and what would have happened.",
				placement: "top",
			},
			{
				target: '[data-tutorial="try-advanced"]',
				title: "Custom input",
				body: "Drop in your own tool call to test an edge case the preset scenarios don't cover.",
			},
			replayStep(),
		],
	},
	hub: {
		id: "hub",
		title: "Hub",
		steps: [
			{
				title: "Rules hub",
				body: "A marketplace of community governance rulesets. Find one that fits, install it, and it joins your rules.",
			},
			{
				target: '[data-tutorial="hub-search"]',
				title: "Search",
				body: "Search rulesets by name or keyword.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="hub-filters"]',
				title: "Filter & sort",
				body: "Narrow by decision type or severity, and sort to surface the most relevant or popular packs.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="hub-grid"]',
				title: "Browse rulesets",
				body: "Each card is an installable ruleset. Open one to read its rules before committing.",
			},
			{
				target: '[data-tutorial="hub-tabs"]',
				title: "All vs installed",
				body: "Flip between the whole catalog and just what you've already installed.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="hub-connect"]',
				title: "Publish your own",
				body: "Connect a GitHub account to publish your own rulesets back to the hub.",
				placement: "bottom",
			},
			replayStep(),
		],
	},
	"hub-connect": {
		id: "hub-connect",
		title: "Connect Hub",
		steps: [
			{
				title: "Connect GitHub",
				body: "The hosted SigmaShake Hub is discontinued. This page works only with a hub server that you run and set in SSG_HUB_API_URL.",
			},
			{
				title: "The device-code flow",
				body: "Start the flow, then enter the short code shown on this page at GitHub's verification page. The dashboard polls until you approve it — no password ever touches SigmaShake.",
			},
			replayStep(),
		],
	},
	"hub-publish": {
		id: "hub-publish",
		title: "Publish to Hub",
		steps: [
			{
				title: "Publish a ruleset",
				body: "Share a governance ruleset you keep in a GitHub repo with the whole SigmaShake community.",
			},
			{
				target: '[data-tutorial="hubpub-input"]',
				title: "Point at your repo",
				body: "Paste the GitHub URL of the repo holding your .rules files.",
			},
			{
				title: "Submit for review",
				body: "Publish sends the ruleset to the hub. Once accepted it appears in the marketplace for everyone to install.",
			},
			replayStep(),
		],
	},
	"hub-detail": {
		id: "hub-detail",
		title: "Hub Ruleset",
		steps: [
			{
				title: "Ruleset details",
				body: "Everything about one hub ruleset — what it does, which technologies it covers, and every rule inside.",
			},
			{
				title: "Install it",
				body: "The install button adds this ruleset to your local rules. You can disable individual rules afterwards on the Rules page.",
			},
			{
				title: "Read before you install",
				body: "Scroll the rule list to see the actual policy — each rule's decision and trigger — so there are no surprises.",
			},
			replayStep(),
		],
	},
	monitor: {
		id: "monitor",
		title: "Monitor",
		steps: [
			{
				title: "Daemon monitor",
				body: "Live vitals for the evaluation daemon — the background process that judges every tool call.",
			},
			{
				target: '[data-tutorial="monitor-counters"]',
				title: "Eval counters",
				body: "Running totals of evaluations by outcome, straight from the daemon.",
			},
			{
				target: '[data-tutorial="monitor-resources"]',
				title: "Resource limits",
				body: "Watch CPU and memory, and set the limits that keep the daemon from running away.",
			},
			{
				target: '[data-tutorial="monitor-tail"]',
				title: "Live event tail",
				body: "The most recent daemon events scroll here — the fastest way to confirm it's healthy.",
				placement: "top",
			},
			replayStep(),
		],
	},
	observability: {
		id: "observability",
		title: "Observability",
		steps: [
			{
				title: "Observability",
				body: "Deep system health — database integrity, rule drift, the flight recorder and the daemon log, all in one place.",
			},
			{
				target: '[data-tutorial="observ-drift"]',
				title: "Rule drift",
				body: "The most important card: it flags when a rule in the database has diverged from its .rules file source. Sync it back from here.",
			},
			{
				target: '[data-tutorial="observ-capacity"]',
				title: "Audit capacity",
				body: "Track how full the audit log is and when it will next rotate.",
			},
			{
				title: "Dig deeper",
				body: "Further down: SQLite health, the flight recorder, the runtime profiler and a live daemon log tail — scroll for the full picture.",
			},
			replayStep(),
		],
	},
	plugins: {
		id: "plugins",
		title: "Plugins",
		steps: [
			{
				title: "Plugin marketplace",
				body: "Plugins extend the dashboard with new pages and features. Browse, install and manage them here.",
			},
			{
				target: '[data-tutorial="plugins-tabs"]',
				title: "Three views",
				body: "Browse the marketplace, manage what you've Installed, or see the Built-in features that ship with SigmaShake.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="plugins-search"]',
				title: "Find a plugin",
				body: "Search the marketplace by name or keyword.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="plugins-categories"]',
				title: "Filter by category",
				body: "Category chips narrow the marketplace to one kind of plugin.",
				placement: "bottom",
			},
			{
				target: '[data-tutorial="plugins-featured"]',
				title: "Editor's picks",
				body: "Hand-picked plugins worth a look if you're not sure where to start.",
			},
			replayStep(),
		],
	},
	"plugin-publish": {
		id: "plugin-publish",
		title: "Publish a Plugin",
		steps: [
			{
				title: "Publish a plugin",
				body: "Built something useful? This page walks you through building, signing, and sharing it.",
			},
			{
				title: "Three commands",
				body: "It's a CLI flow: ssg plugins init scaffolds the plugin, build bundles and signs it, and publish cuts the release.",
			},
			{
				target: '[data-tutorial="pubplug-submit"]',
				title: "Share your plugin",
				body: "After building, ssg plugins publish prints your release URLs. It opens a submission form only when SSG_HUB_API_URL names a hub server that you run. This link opens a GitHub issue in the SigmaShake repository.",
			},
			replayStep(),
		],
	},
	support: {
		id: "support",
		title: "Support",
		steps: [
			{
				title: "Support & feedback",
				body: "Hit a bug, want a feature, or have a question? Send it straight to the SigmaShake team from here.",
			},
			{
				target: '[data-tutorial="support-subject"]',
				title: "Subject",
				body: "A short summary. Pick the category above first so it routes to the right place.",
			},
			{
				target: '[data-tutorial="support-desc"]',
				title: "Describe it",
				body: "The detail. For bugs, what you did and what you expected helps most — diagnostics are attached automatically.",
			},
			{
				target: '[data-tutorial="support-attach"]',
				title: "Add a screenshot",
				body: "Drag in an image — a screenshot of the problem is worth a thousand words.",
			},
			replayStep(),
		],
	},
} satisfies Record<string, Tutorial>;

const TUTORIAL_BY_PATH: ReadonlyMap<string, Tutorial> = new Map([
	["/graph", TUTORIALS.graph],
	["/sessions", TUTORIALS.sessions],
	["/debug", TUTORIALS.debug],
	["/rules", TUTORIALS.rules],
	["/audit", TUTORIALS.audit],
	["/approvals", TUTORIALS.approvals],
	["/profile", TUTORIALS.profile],
	["/agents", TUTORIALS.agents],
	["/notifications", TUTORIALS.notifications],
	["/setup", TUTORIALS.setup],
	["/try", TUTORIALS.simulator],
	["/hub/connect", TUTORIALS["hub-connect"]],
	["/hub/publish", TUTORIALS["hub-publish"]],
	["/hub", TUTORIALS.hub],
	["/monitor", TUTORIALS.monitor],
	["/observability", TUTORIALS.observability],
	["/plugins", TUTORIALS.plugins],
	["/publish-plugin", TUTORIALS["plugin-publish"]],
	["/support", TUTORIALS.support],
]);

const TUTORIAL_BY_PREFIX: ReadonlyArray<readonly [string, Tutorial]> = [
	["/sessions/", TUTORIALS["session-detail"]],
	["/hub/", TUTORIALS["hub-detail"]],
];

export function getTutorial(pathname: string): Tutorial | null {
	if (pathname === "/") return TUTORIALS["home-pro"];
	const exact = TUTORIAL_BY_PATH.get(pathname);
	if (exact) return exact;
	for (const [prefix, tutorial] of TUTORIAL_BY_PREFIX) {
		if (pathname.startsWith(prefix)) return tutorial;
	}
	return null;
}
