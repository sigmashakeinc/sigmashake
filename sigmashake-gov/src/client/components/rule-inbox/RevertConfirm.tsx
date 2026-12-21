import { useEffect, useRef } from "react";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { sanitize } from "./untrusted-text";

export interface RevertConfirmProps {
	ruleIds: readonly string[];
	newerId: string;
	disabled: boolean;
	onConfirm(): void;
	onCancel(): void;
}

export function revertText(ruleIds: readonly string[]): string {
	return `This replaces rule ${sanitize(ruleIds.join(", "))} that a newer proposal installed. Install anyway?`;
}

export function RevertConfirm({ ruleIds, newerId, disabled, onConfirm, onCancel }: RevertConfirmProps) {
	const cancel = useRef<HTMLButtonElement | null>(null);
	useEffect(() => cancel.current?.focus(), []);
	const off = useRoleDisabled("rules_write", disabled);
	return (
		<div
			role="group"
			aria-label="Confirm install over a newer rule"
			title={newerId === "" ? undefined : `Newer proposal ${sanitize(newerId)}`}
			className="ri-destructive-confirm"
			onKeyDown={(event) => {
				if (event.key === "Escape") {
					event.stopPropagation();
					onCancel();
				}
			}}
		>
			<p role="alert" className="break-words text-sm text-[var(--ds-text-primary)]">
				{revertText(ruleIds)}
			</p>
			<div className="flex flex-wrap gap-2">
				<Button ref={cancel} type="button" variant="outline" size="sm" onClick={onCancel}>
					Cancel
				</Button>
				<Button type="button" variant="primary" size="sm" disabled={off} title={roleLimit("rules_write")} onClick={onConfirm}>
					Install anyway
				</Button>
			</div>
		</div>
	);
}
