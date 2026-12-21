import { type KeyboardEvent as ReactKeyboardEvent, memo } from "react";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/check";
import { TagPill } from "../ui/tag-pill";
import { type AutoRowUndo, autoReasonChipOf, isAutoInstalledProposal } from "./auto-reason";
import { type CardView, labelOf, viewOf } from "./card-view";
import type { RefSetter } from "./card-parts";
import { isUnread, listTime, senderOf, snippetOf, statusPillOf, subjectOf } from "./conversation-model";
import { InboxAvatar } from "./InboxAvatar";
import type { InboxProposal, Row } from "./inbox-types";

export interface ConversationRowProps {
	row: Row;
	proposal: InboxProposal | null;
	open: boolean;
	tabbable: boolean;
	checked: boolean;
	settled: boolean;
	nowMs: number;
	bindNode(key: string, part: string): RefSetter;
	onOpen(key: string): void;
	onSelect(key: string, range: boolean): void;
	onInstallClosed(key: string): void;
	onIgnore(key: string): void;
	onToggleRead(key: string): void;
	undo: AutoRowUndo | undefined;
	onUndoAuto(key: string): void;
}

function QuickIcon({ d }: { d: string }) {
	return (
		<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
			<path d={d} />
		</svg>
	);
}

const ICON_INSTALL = "M8 2.5v8m0 0L4.75 7.25M8 10.5l3.25-3.25M3 13h10";
const ICON_IGNORE = "M4 4l8 8M12 4l-8 8";
const ICON_UNREAD = "M2 4.5h12v7H2zM2.5 5l5.5 4 5.5-4";

interface QuickProps {
	rowKey: string;
	label: string;
	proposal: InboxProposal | null;
	view: CardView;
	unread: boolean;
	settled: boolean;
	onOpen(key: string): void;
	onInstallClosed(key: string): void;
	onIgnore(key: string): void;
	onToggleRead(key: string): void;
}

function directInstall(proposal: InboxProposal | null): boolean {
	return proposal !== null && proposal.bulkSafe && !proposal.risk.destructive;
}

function QuickInstall({ rowKey, label, proposal, view, settled, onOpen, onInstallClosed }: QuickProps) {
	const direct = directInstall(proposal);
	const waiting = direct && !settled;
	const off = useRoleDisabled("config_admin", view.busy || waiting);
	if (!view.reviewable || view.candidates.length > 0) return null;
	const hint = waiting ? "Wait a moment. Read the rule before you install." : "Install";
	const onClick = direct ? onInstallClosed : onOpen;
	return (
		<button type="button" className="ri-dm-quickbtn" aria-label={`Install ${label}`} title={roleLimit("config_admin", hint)} disabled={off} onClick={() => onClick(rowKey)}>
			<QuickIcon d={ICON_INSTALL} />
		</button>
	);
}

function QuickIgnore({ rowKey, label, view, onIgnore }: QuickProps) {
	const off = useRoleDisabled("config_admin", view.busy);
	if (!view.showIgnore) return null;
	return (
		<button type="button" className="ri-dm-quickbtn" aria-label={`Ignore ${label}`} title={roleLimit("config_admin", "Ignore")} disabled={off} onClick={() => onIgnore(rowKey)}>
			<QuickIcon d={ICON_IGNORE} />
		</button>
	);
}

function QuickRead({ rowKey, label, proposal, unread, onToggleRead }: QuickProps) {
	if (proposal === null || proposal.status !== "pending") return null;
	const word = unread ? "read" : "unread";
	return (
		<button type="button" className="ri-dm-quickbtn" aria-label={`Mark ${label} ${word}`} title={`Mark ${word}`} onClick={() => onToggleRead(rowKey)}>
			<QuickIcon d={ICON_UNREAD} />
		</button>
	);
}

function QuickActions(props: QuickProps) {
	return (
		<span className="ri-dm-quick" role="group" aria-label={`Quick actions for ${props.label}`}>
			<QuickInstall {...props} />
			<QuickIgnore {...props} />
			<QuickRead {...props} />
		</span>
	);
}

interface PickProps {
	rowKey: string;
	label: string;
	show: boolean;
	checked: boolean;
	busy: boolean;
	onSelect(key: string, range: boolean): void;
}

function RowPick({ rowKey, label, show, checked, busy, onSelect }: PickProps) {
	if (!show) return <span className="ri-dm-pick" aria-hidden="true" />;
	return (
		<label className="ri-rowselect-cell ri-dm-pick">
			<Checkbox
				aria-label={`Select ${label}`}
				className="ri-rowselect"
				checked={checked}
				readOnly
				disabled={busy}
				onClick={(event) => onSelect(rowKey, event.shiftKey)}
			/>
		</label>
	);
}

function RiskMark({ proposal }: { proposal: InboxProposal | null }) {
	if (proposal === null || !proposal.risk.destructive) return null;
	return <TagPill label="Destructive" tone="danger" title="This rule can remove or loosen an installed protection" />;
}

function ariaLabelOf(sender: string, subject: string, unread: boolean, status: string): string {
	return `${unread ? "Unread. " : ""}${sender}: ${subject}. ${status}`;
}

function onOptionKey(event: ReactKeyboardEvent<HTMLElement>, key: string, onOpen: (key: string) => void): void {
	if (event.key !== " " || event.target !== event.currentTarget) return;
	event.preventDefault();
	onOpen(key);
}

function rowClassOf(open: boolean, unread: boolean): string {
	return ["ri-dm-row", open ? "ri-dm-row-selected" : "", unread ? "ri-dm-row-unread" : ""].filter((c) => c !== "").join(" ");
}

function listTimeOf(proposal: InboxProposal | null, nowMs: number): string {
	return proposal === null ? "" : listTime(proposal.createdAt, nowMs);
}

function snippetTextOf(row: Row, proposal: InboxProposal | null): string {
	return row.state.kind === "error" ? row.state.message : snippetOf(proposal);
}

interface AutoUndoProps {
	rowKey: string;
	label: string;
	proposal: InboxProposal | null;
	undo: AutoRowUndo | undefined;
	onUndoAuto(key: string): void;
}

function AutoUndo({ rowKey, label, proposal, undo, onUndoAuto }: AutoUndoProps) {
	const undoing = undo?.undoing === true;
	const off = useRoleDisabled("rules_write", undoing);
	if (!isAutoInstalledProposal(proposal)) return null;
	return (
		<span className="ri-dm-auto-undo">
			<Button type="button" variant="secondary" size="sm" aria-label={`Undo ${label}`} disabled={off} title={roleLimit("rules_write")} onClick={() => onUndoAuto(rowKey)}>
				Undo
			</Button>
			{typeof undo?.error === "string" && (
				<p role="alert" className="m-0 break-words text-sm text-[var(--ds-text-primary)]">
					{undo.error}
				</p>
			)}
		</span>
	);
}

function RowErrorAlert({ row, open }: { row: Row; open: boolean }) {
	if (row.state.kind !== "error" || open) return null;
	return (
		<span role="alert" className="sr-only">
			{row.state.message}
		</span>
	);
}

export const ConversationRow = memo(function ConversationRow(props: ConversationRowProps) {
	const { row, proposal, open, tabbable, checked, settled, nowMs, bindNode, onOpen, onSelect } = props;
	const view = viewOf(proposal, row.state, open);
	const label = labelOf(proposal, row.ruleIds);
	const sender = senderOf(proposal);
	const subject = subjectOf(proposal, row.ruleIds);
	const unread = isUnread(proposal);
	const status = statusPillOf(proposal, row.state);
	const reason = autoReasonChipOf(proposal, nowMs);
	const time = listTimeOf(proposal, nowMs);
	return (
		<div role="listitem" className={rowClassOf(open, unread)} data-ri-key={row.key} data-unread={unread ? "true" : "false"}>
			<span className="ri-dm-dot" aria-hidden="true" />
			<RowPick rowKey={row.key} label={label} show={view.showIgnore} checked={checked} busy={view.busy} onSelect={onSelect} />
			<div
				ref={bindNode(row.key, "head")}
				role="button"
				aria-current={open ? "true" : undefined}
				aria-label={ariaLabelOf(sender, subject, unread, status.label)}
				tabIndex={tabbable ? 0 : -1}
				className="ri-dm-option"
				onClick={() => onOpen(row.key)}
				onKeyDown={(event) => onOptionKey(event, row.key, onOpen)}
			>
				<InboxAvatar sender={sender} />
				<span className="ri-dm-main">
					<span className="ri-dm-line">
						<span className="ri-dm-sender">{sender}</span>
						{time !== "" && <time className="ri-dm-time">{time}</time>}
					</span>
					<span className="ri-dm-subject">{subject}</span>
					<span className="ri-dm-snippet">{snippetTextOf(row, proposal)}</span>
					<span className="ri-dm-meta">
						<TagPill label={status.label} tone={status.tone} />
						<RiskMark proposal={proposal} />
						{reason !== null && <TagPill label={reason} tone="neutral" />}
					</span>
				</span>
			</div>
			<AutoUndo rowKey={row.key} label={label} proposal={proposal} undo={props.undo} onUndoAuto={props.onUndoAuto} />
			<RowErrorAlert row={row} open={open} />
			<QuickActions
				rowKey={row.key}
				label={label}
				proposal={proposal}
				view={view}
				unread={unread}
				settled={settled}
				onOpen={onOpen}
				onInstallClosed={props.onInstallClosed}
				onIgnore={props.onIgnore}
				onToggleRead={props.onToggleRead}
			/>
		</div>
	);
});
