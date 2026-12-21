export type DaemonHealthState =
	| "loading"
	| "up"
	| "unreachable"
	| "metrics-unavailable";

export function deriveDaemonState(
	metrics: unknown,
	loading: boolean,
	error: string | null,
): DaemonHealthState {
	if (metrics !== null && metrics !== undefined) return "up";
	if (loading) return "loading";
	if (error) return "unreachable";
	return "metrics-unavailable";
}
