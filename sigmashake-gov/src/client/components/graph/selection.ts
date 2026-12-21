import type { EvalBurst } from "../../core/eval-burst";
import { sessionKeyOf } from "./types";

export function burstSelectionId(b: EvalBurst): string {
	return b.audit_id ?? `${b.ts_ms}:${b.tool}`;
}

export function resolveSelectedBurst(
	selectedId: string | null,
	...burstLists: readonly (readonly EvalBurst[])[]
): EvalBurst | null {
	if (!selectedId) return null;
	for (const list of burstLists) {
		for (const b of list) {
			const id = burstSelectionId(b);
			if (id === selectedId || selectedId.startsWith(`${b.ts_ms}:${b.tool}`)) {
				return b;
			}
		}
	}
	return null;
}

export function selectedSessionKey(burst: EvalBurst | null): string | null {
	return burst ? sessionKeyOf(burst) : null;
}

export function isSelectionAuditFresh(
	auditLogSessionKey: string | null | undefined,
	currentSelectedSessionKey: string | null,
): boolean {
	return (
		currentSelectedSessionKey != null &&
		auditLogSessionKey === currentSelectedSessionKey
	);
}
