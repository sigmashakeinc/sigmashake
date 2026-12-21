import {
	useConfigGuard,
	useConfigGuardHealth,
	useConfigGuardMode,
	useConfigGuardPolicy,
	useConfigGuardToggle,
} from "../hooks/useConfigGuard";
import { useConfigGuardEvents } from "../hooks/useConfigGuardEvents";
import { GuardPage, type GuardPageConfig } from "./GuardPage";

const CONFIG_GUARD_PAGE: GuardPageConfig = {
	id: "config",
	title: "Config Guard",
	overline: "CONFIG GUARD",
	heading: "Your AI-agent config integrity",
	description:
		"Config Guard runs automatically — it baselines your agent config files " +
		"(Claude Code, Codex, Cursor, VS Code) at startup and watches them for " +
		"tampering with no scan to turn on: an injected auto-run hook, a swapped MCP " +
		"server, a permission-allow-all edit. It's tamper-evident — every change is " +
		"visible here and reversible from the known-good baseline.",
	itemNoun: "config file",
	emptyRoster:
		"No protected config files are being watched. They appear here once the Go " +
		"daemon baselines your agent config.",
	footer:
		"Config Guard is a userspace, tamper-evident integrity watcher — it detects and " +
		"lets you reverse changes to your agent config. It complements, and is not a " +
		"replacement for, endpoint security (EDR). It runs as your own user with no " +
		"kernel driver.",
	feedEmpty:
		"No config-integrity events yet. Changes to a protected file appear here in real time.",
	useHealth: useConfigGuardHealth,
	useController: useConfigGuard,
	useToggle: useConfigGuardToggle,
	useMode: useConfigGuardMode,
	useEvents: useConfigGuardEvents,
	usePolicy: useConfigGuardPolicy,
};

export function ConfigGuardPage() {
	return <GuardPage config={CONFIG_GUARD_PAGE} />;
}
