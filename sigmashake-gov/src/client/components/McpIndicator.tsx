import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { StatusPill } from "./ui/badge";

interface McpStatusData {
	status: "active" | "configured" | "inactive";
	recentCount: number;
	totalCount: number;
}

export function McpIndicator({
	gapMs = SLOW_REFETCH_GAP_MS,
}: {
	gapMs?: number;
}) {
	const liveTick = useLiveRefetch(
		["activity-updated"],
		MIN_DEBOUNCE_MS,
		gapMs,
	);
	const { data } = useFetch<McpStatusData>("/api/json/mcp-status", [
		liveTick,
	]);

	const pill = pillOf(data);
	if (pill === null) return null;
	return (
		<StatusPill tone={pill.tone} title={pill.title}>
			{pill.label}
		</StatusPill>
	);
}

interface Pill {
	tone: "info" | "idle";
	title: string;
	label: string;
}

function pillOf(data: McpStatusData | null): Pill | null {
	if (data?.status === "active") {
		return {
			tone: "info",
			label: "MCP active",
			title: `MCP server: ${data.recentCount ?? 0} evals in last 5 min`,
		};
	}
	if (data?.status !== "configured") return null;
	return {
		tone: "idle",
		label: "MCP idle",
		title: `MCP server: ${data.totalCount ?? 0} total evals`,
	};
}
