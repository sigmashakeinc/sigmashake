import { useId } from "react";
import { cn } from "../../lib/utils";

export const AUTO_LABEL = "Auto-install safe suggestions";
export const AUTO_HELP = "Safe suggestions install after 10 minutes. You can undo each one.";

export function stoppedText(code: string): string {
	switch (code) {
		case "attempt-limit":
			return "Automatic install stopped: too many automatic attempts are on record. Install the remaining suggestions by hand.";
		case "state-unreadable":
			return "Automatic install stopped: the saved state cannot be read. It starts again when the state file in the rules inbox folder can be read.";
		default:
			return "Automatic install stopped.";
	}
}

export interface AutoInstallToggleProps {
	enabled: boolean;
	stopped?: string | null | undefined;
	paused: boolean;
	loading: boolean;
	error: string | null;
	disabled: boolean;
	disabledReason?: string | undefined;
	heldCount?: number | undefined;
	onChange(next: boolean): void;
}

function stateTextOf(enabled: boolean, paused: boolean): string {
	if (paused) return "Paused";
	return enabled ? "On" : "Off";
}

function trackTone(enabled: boolean): string {
	return enabled
		? "bg-[var(--ds-toggle-on)] ring-[color:var(--ds-toggle-on)] enabled:hover:ring-[color:var(--ds-text-primary)]"
		: "bg-[var(--ds-bg-subtle)] ring-[color:var(--ds-border-strong)] enabled:hover:ring-[color:var(--ds-text-secondary)]";
}

function thumbTone(enabled: boolean): string {
	return enabled ? "translate-x-6 bg-[var(--ds-toggle-on-thumb)]" : "bg-[var(--ds-text-secondary)]";
}

function isStopped(stopped: string | null | undefined): stopped is string {
	return stopped !== undefined && stopped !== null && stopped !== "";
}

function shownHeld(heldCount: number | undefined, enabled: boolean, paused: boolean): number | undefined {
	return enabled && !paused ? heldCount : undefined;
}

function HeldCount({ heldCount }: { heldCount: number | undefined }) {
	if (heldCount === undefined) return null;
	return (
		<span data-held-count={heldCount} className="text-sm text-[var(--ds-text-secondary)]">{`${heldCount} held`}</span>
	);
}

type AutoNotesProps = Pick<AutoInstallToggleProps, "stopped" | "paused" | "loading" | "error" | "disabled" | "disabledReason">;

function AutoNotes({ paused, stopped, loading, error, disabled, disabledReason }: AutoNotesProps) {
	return (
		<>
			{paused && (
				<p className="m-0 text-sm text-[var(--ds-text-primary)]">Paused. No safe suggestion installs until the pause is cleared.</p>
			)}
			{isStopped(stopped) && (
				<p data-auto-stopped={stopped} className="m-0 text-sm text-[var(--ds-text-primary)]">
					{stoppedText(stopped)}
				</p>
			)}
			{loading && (
				<p role="status" className="m-0 text-sm text-[var(--ds-text-secondary)]">
					Save in progress.
				</p>
			)}
			{error !== null && (
				<p role="alert" className="m-0 text-sm text-[var(--ds-text-primary)]">
					{error}
				</p>
			)}
			{disabled && disabledReason !== undefined && <p className="m-0 text-sm text-[var(--ds-text-secondary)]">{disabledReason}</p>}
		</>
	);
}

export function AutoInstallToggle({ enabled, stopped, paused, loading, error, disabled, disabledReason, heldCount, onChange }: AutoInstallToggleProps) {
	const base = useId();
	const labelId = `${base}-label`;
	const helpId = `${base}-help`;
	const off = disabled || loading;
	const stateText = stateTextOf(enabled, paused);
	return (
		<div className="flex flex-col gap-2">
			<div className="flex flex-wrap items-center gap-3">
				<button
					type="button"
					role="switch"
					aria-checked={enabled}
					aria-labelledby={labelId}
					aria-describedby={helpId}
					aria-busy={loading}
					disabled={off}
					onClick={() => onChange(!enabled)}
					className={cn(
						"relative inline-flex h-6 w-12 shrink-0 cursor-pointer items-center rounded-[var(--ss-radius-md)] ring-1 ring-inset",
						"transition-colors duration-[var(--ds-duration-fast)] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none",
						"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]",
						"disabled:cursor-not-allowed disabled:opacity-45",
						trackTone(enabled),
					)}
				>
					<span
						aria-hidden="true"
						className={cn(
							"absolute left-1 top-1 block size-4 rounded-[var(--ss-radius-xs)] transition-transform duration-[var(--ds-duration-fast)] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none",
							thumbTone(enabled),
						)}
					/>
				</button>
				<span id={labelId} className="text-sm font-medium text-[var(--ds-text-primary)]">
					{AUTO_LABEL}
				</span>
				<span className="text-sm text-[var(--ds-text-secondary)]">{stateText}</span>
				<HeldCount heldCount={shownHeld(heldCount, enabled, paused)} />
			</div>
			<p id={helpId} className="m-0 text-sm text-[var(--ds-text-secondary)]">
				{AUTO_HELP}
			</p>
			<AutoNotes {...{ paused, stopped, loading, error, disabled, disabledReason }} />
		</div>
	);
}
