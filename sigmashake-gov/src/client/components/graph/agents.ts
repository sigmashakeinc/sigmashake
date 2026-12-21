import type { EvalBurst } from "../../core/eval-burst";

export interface AgentRow {
	client: string;
	agent_id: string;
	count: number;
	newest_ts_ms: number;
}

export function agentRoster(bursts: readonly EvalBurst[]): AgentRow[] {
	const agents = new Map<string, AgentRow>();
	for (const b of bursts) {
		const agentKey = `${b.client}:${b.agent_id ?? "solo"}`;
		const prev = agents.get(agentKey);
		if (prev) {
			prev.count += 1;
			if (b.ts_ms > prev.newest_ts_ms) prev.newest_ts_ms = b.ts_ms;
		} else {
			agents.set(agentKey, {
				client: b.client,
				agent_id: b.agent_id ?? "solo",
				count: 1,
				newest_ts_ms: b.ts_ms,
			});
		}
	}
	return Array.from(agents.values()).sort((a, b) => {
		if (b.newest_ts_ms !== a.newest_ts_ms)
			return b.newest_ts_ms - a.newest_ts_ms;
		return b.count - a.count;
	});
}
