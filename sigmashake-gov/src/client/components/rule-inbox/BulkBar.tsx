import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { skipReasonLines, skippedNote } from "./triage-model";

export interface BulkBarProps {
	count: number;
	installable: number;
	busy: boolean;
	destructive?: number;
	bulkWhy?: string;
	skipWhys?: readonly string[];
	guardNote?: string;
	summaryLines?: readonly string[];
	onIgnore(): void;
	onInstall(): void;
	onClear(): void;
}

export const DESTRUCTIVE_BULK_REASON = "Destructive rules never install in bulk. Install each one from its own row.";

export const NO_BULK_REASON = "No selected rule can install in bulk. Review each one on its own row.";

function skipsOf(count: number, installable: number, destructive: number): { destructive: number; review: number } {
	return { destructive, review: Math.max(0, count - installable - destructive) };
}

export function installBlockReason(count: number, installable: number, destructive = 0, bulkWhy?: string): string | undefined {
	if (installable === 0) {
		if (destructive > 0 && destructive >= count) return bulkWhy ?? DESTRUCTIVE_BULK_REASON;
		return bulkWhy === undefined ? NO_BULK_REASON : `${NO_BULK_REASON} ${bulkWhy}`;
	}
	return undefined;
}

export function installSkipNote(count: number, installable: number, destructive = 0): string {
	if (installable === 0 || installable >= count) return "";
	return `Install skips ${skippedNote(skipsOf(count, installable, destructive))}`;
}

interface NoteAreaProps {
	guard?: string;
	summary?: readonly string[];
	note: string;
	whys: readonly string[];
	open: boolean;
}

function NoteArea({ guard = "", summary = [], note, whys, open }: NoteAreaProps) {
	const lines = skipReasonLines(whys);
	if (guard === "" && summary.length === 0 && note === "" && lines.length === 0) return null;
	return (
		<div className="ri-notes">
			{summary.map((line) => (
				<p key={line} className="ri-guardnote">
					{line}
				</p>
			))}
			{guard !== "" && (
				<p role="status" className="ri-guardnote">
					{guard}
				</p>
			)}
			{note !== "" && <p className="ri-guardnote">{note}</p>}
			{lines.length > 0 && (
				<details className="ri-why" open={open}>
					<summary>Why?</summary>
					{lines.map((line) => (
						<p key={line} className="ri-guardnote">
							{line}
						</p>
					))}
				</details>
			)}
		</div>
	);
}

function skipTitleOf(note: string, bulkWhy: string | undefined): string | undefined {
	if (note === "") return undefined;
	return bulkWhy === undefined ? note : `${note} ${bulkWhy}`;
}

export function BulkBar({ count, installable, busy, destructive = 0, bulkWhy, skipWhys = [], guardNote, summaryLines, onIgnore, onInstall, onClear }: BulkBarProps) {
	const ignoreOff = useRoleDisabled("config_admin", busy);
	const reason = installBlockReason(count, installable, destructive, bulkWhy);
	const installOff = useRoleDisabled("config_admin", busy || reason !== undefined);
	if (count === 0) return <NoteArea guard={guardNote} summary={summaryLines} note="" whys={[]} open={false} />;
	const [countLine, ...detailLines] = summaryLines ?? [];
	const note = installSkipNote(count, installable, destructive);
	const label = installable === count ? `Install ${count}` : `Install ${installable} of ${count}`;
	const skipTitle = skipTitleOf(note, bulkWhy);
	return (
		<>
			<div role="toolbar" aria-label="Selected rules" className="ri-bulkbar">
				<span className="ri-bulkbar-count">{countLine ?? `${count} selected`}</span>
				<Button
						type="button"
						variant="outline"
						size="sm"
						className="border-[var(--ds-border-strong)] text-[var(--ds-text-primary)]"
						disabled={ignoreOff}
						title={roleLimit("config_admin")}
						onClick={onIgnore}
					>
					{`Ignore ${count}`}
				</Button>
				<Button
					type="button"
					variant="primary"
					size="sm"
					disabled={installOff}
					title={roleLimit("config_admin", reason ?? skipTitle)}
					onClick={onInstall}
				>
					{label}
				</Button>
				<Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onClear}>
					Clear
				</Button>
			</div>
			<NoteArea guard={guardNote} summary={detailLines} note={note} whys={skipWhys} open={installable === 0} />
		</>
	);
}
