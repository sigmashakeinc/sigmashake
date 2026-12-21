export type RevertAllowState = "idle" | "saving" | "reverted" | "error";

export function canRevertAllow<
	T extends {
		decision: string;
		rule_id: string | null;
		source_file: string | null;
	},
>(row: T): row is T & { rule_id: string; source_file: string } {
	return (
		row.decision === "allow" &&
		Boolean(row.rule_id) &&
		Boolean(row.source_file)
	);
}

export function nextRevertAllowState(
	from: RevertAllowState,
	ok: boolean,
): RevertAllowState {
	if (!ok) return "error";
	return from === "reverted" ? "idle" : "reverted";
}

export async function runRevertToggle(
	from: RevertAllowState,
	postToggle: () => Promise<boolean>,
	onSaving: () => void,
): Promise<RevertAllowState> {
	onSaving();
	try {
		const ok = await postToggle();
		return nextRevertAllowState(from, ok);
	} catch {
		return "error";
	}
}
