import { useEffect, useRef } from "react";
import { sanitize } from "./untrusted-text";
import { Button } from "../ui/button";
import { TagPill } from "../ui/tag-pill";

export interface DestructiveConfirmProps {
	why: readonly string[];
	disabled: boolean;
	onConfirm(): void;
	onCancel(): void;
}

export function DestructiveConfirm({ why, disabled, onConfirm, onCancel }: DestructiveConfirmProps) {
	const cancel = useRef<HTMLButtonElement | null>(null);
	useEffect(() => cancel.current?.focus(), []);
	return (
		<div
			role="group"
			aria-label="Confirm destructive install"
			className="ri-destructive-confirm"
			onKeyDown={(event) => {
				if (event.key === "Escape") {
					event.stopPropagation();
					onCancel();
				}
			}}
		>
			<TagPill label="Destructive" tone="danger" />
			<ul className="ri-destructive-why">
				{why.map((sentence, i) => (
					<li key={`${i}-${sentence}`}>{sanitize(sentence)}</li>
				))}
			</ul>
			<div className="flex flex-wrap gap-2">
				<Button ref={cancel} type="button" variant="outline" size="sm" onClick={onCancel}>
					Cancel
				</Button>
				<Button type="button" variant="primary" size="sm" disabled={disabled} onClick={onConfirm}>
					Install this destructive rule
				</Button>
			</div>
		</div>
	);
}
