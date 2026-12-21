import { useEffect, useRef } from "react";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { type LegPlan, legLabel } from "./legs";

export function LaunchConfirm({
	plan,
	onConfirm,
	onCancel,
}: {
	plan: LegPlan;
	onConfirm: () => void;
	onCancel: () => void;
}) {
	const ref = useRef<HTMLDivElement>(null);
	const locked = useRoleDisabled("exec", false);
	useEffect(() => {
		ref.current?.focus();
	}, []);
	const hosts = new Set(plan.legs.map((leg) => leg.target.key)).size;
	return (
		<div
			ref={ref}
			role="alertdialog"
			aria-labelledby="mono-confirm-title"
			aria-describedby="mono-confirm-desc"
			tabIndex={-1}
			className="ss-modal mono-dialog"
			onKeyDown={(event) => {
				if (event.key === "Escape") {
					event.stopPropagation();
					onCancel();
				}
			}}
		>
			<div className="ss-modal-header">
				<h4 id="mono-confirm-title">
					Confirm launch on {hosts} host{hosts === 1 ? "" : "s"}
				</h4>
			</div>
			<div className="ss-modal-body">
				<p id="mono-confirm-desc" className="mono-note">
					This starts {plan.legs.length} governed session{plan.legs.length === 1 ? "" : "s"}, one
					after the other. Each host applies its own rules.
				</p>
				<ul className="flex flex-col gap-1 text-xs">
					{plan.legs.map((leg) => (
						<li key={leg.id}>
							<span>{legLabel(leg)}</span> <span className="ss-pill">{leg.target.osLabel}</span>{" "}
							{leg.kind === "command" ? <code>{leg.command}</code> : <span className="mono-help">claude</span>}
							{leg.refusal !== undefined && <span className="mono-help"> - refused: {leg.refusal}.</span>}
						</li>
					))}
				</ul>
			</div>
			<div className="ss-modal-footer">
				<button type="button" className="ss-btn" onClick={onCancel}>
					Cancel
				</button>
				<button
					type="button"
					className="ss-btn ss-btn--accent"
					disabled={locked}
					title={roleLimit("exec")}
					onClick={onConfirm}
				>
					Confirm launch
				</button>
			</div>
		</div>
	);
}
