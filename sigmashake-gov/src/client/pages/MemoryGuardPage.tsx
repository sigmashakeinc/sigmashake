import {
	useMemoryGuard,
	useMemoryGuardHealth,
	useMemoryGuardMode,
	useMemoryGuardPolicy,
	useMemoryGuardToggle,
} from "../hooks/useMemoryGuard";
import { useMemoryGuardEvents } from "../hooks/useMemoryGuardEvents";
import { GuardPage, type GuardPageConfig } from "./GuardPage";

const MEMORY_GUARD_PAGE: GuardPageConfig = {
	id: "memory",
	title: "Memory Guard",
	overline: "MEMORY GUARD",
	heading: "Your AI-agent memory integrity",
	description:
		"Memory Guard runs automatically — it baselines and versions the files your AI " +
		"agents treat as durable memory and read on every session: Claude Code's " +
		"CLAUDE.md and its ~/.claude memory store (MEMORY.md + topic files), and Codex's " +
		"AGENTS.md / instructions.md. Every change is captured to a local, private " +
		"version history so you can see what changed, roll back to any version, or accept " +
		"a change as the new baseline. It's tamper-evident — poisoned memory (an injected " +
		"instruction, a smuggled directive) shows up here and is reversible.",
	itemNoun: "memory file",
	emptyRoster:
		"No memory files are being watched yet. CLAUDE.md, the ~/.claude memory store, " +
		"and AGENTS.md appear here once the Go daemon baselines them.",
	footer:
		"Memory Guard is a userspace, tamper-evident integrity watcher for your agent " +
		"memory files. Their contents (which may hold personal notes) are versioned in a " +
		"local, no-remote git repository, never uploaded or logged. It complements, and " +
		"is not a replacement for, endpoint security (EDR), and runs as your own user " +
		"with no kernel driver.",
	feedEmpty:
		"No memory-integrity events yet. Changes to a watched memory file appear here in real time.",
	groupByHarness: true,
	useHealth: useMemoryGuardHealth,
	useController: useMemoryGuard,
	useToggle: useMemoryGuardToggle,
	useMode: useMemoryGuardMode,
	useEvents: useMemoryGuardEvents,
	usePolicy: useMemoryGuardPolicy,
};

export function MemoryGuardPage() {
	return <GuardPage config={MEMORY_GUARD_PAGE} />;
}
