import { useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { TagPill } from "../ui/tag-pill";
import {
	AutoText,
	BlockDiff,
	BlockedNote,
	CardActions,
	ERROR_CLASS,
	EvidenceNote,
	HoldButton,
	InstallConfirm,
	InstalledNotes,
	OlderNote,
	type RefSetter,
	RevertRow,
	RowPills,
	useInstallConfirm,
} from "./card-parts";
import { labelOf, viewOf } from "./card-view";
import { isUnread, senderOf, statusPillOf, subjectOf } from "./conversation-model";
import { InboxAvatar } from "./InboxAvatar";
import type { CardState, InboxProposal, InstallOpts, Row } from "./inbox-types";
import { ThreadConversation } from "./RuleThread";
import { absoluteTime, relativeTime } from "./thread-model";
import { sanitize } from "./untrusted-text";

export interface ReadingPaneProps {
	row: Row;
	proposal: InboxProposal | null;
	settled: boolean;
	narrow: boolean;
	nowMs: number;
	bindNode(key: string, part: string): RefSetter;
	onBack(): void;
	onInstall(key: string): void;
	onInstallClosed(key: string): void;
	onInstallNext(key: string): void;
	onInstallWith(key: string, opts: InstallOpts): void;
	onIgnore(key: string): void;
	onRestore(key: string): void;
	onUndo(key: string): void;
	onClose(key: string): void;
	onHold(key: string, hold: boolean): void;
	onToggleRead(key: string): void;
}

function changeKindOf(proposal: InboxProposal): string {
	const kinds = new Set(proposal.blocks.map((b) => b.change));
	return [...kinds].join(", ") || "none";
}

function PaneHead({ props, label }: { props: ReadingPaneProps; label: string }) {
	const { row, proposal, narrow, nowMs } = props;
	const sender = senderOf(proposal);
	const status = statusPillOf(proposal, row.state);
	const created = proposal === null ? "" : proposal.createdAt;
	return (
		<header className="ri-dm-pane-head">
			{narrow && (
				<Button type="button" variant="outline" size="sm" className="ri-dm-back" aria-label="Back to the list" onClick={props.onBack}>
					Back
				</Button>
			)}
			<h2 className="ri-dm-pane-subject" title={label}>
				{subjectOf(proposal, row.ruleIds)}
			</h2>
			<div className="ri-dm-pane-meta">
				<span className="ri-dm-pane-who">
					<InboxAvatar sender={sender} size="lg" />
					<span className="ri-dm-pane-sender">{sender}</span>
				</span>
				{proposal !== null && proposal.targetRel !== "" && (
					<span className="ri-dm-pane-target" title="Target rules file">
						{sanitize(proposal.targetRel)}
					</span>
				)}
				{created !== "" && (
					<time className="ri-dm-pane-time" title={absoluteTime(created)}>
						{relativeTime(created, nowMs)}
					</time>
				)}
				<TagPill label={status.label} tone={status.tone} />
				{proposal !== null && proposal.risk.destructive && <TagPill label="Destructive" tone="danger" />}
			</div>
		</header>
	);
}

function SummaryMessage({ proposal }: { proposal: InboxProposal }) {
	if (proposal.thread !== null || proposal.summary === "") return null;
	const sender = senderOf(proposal);
	return (
		<div className="ss-msg ri-dm-bubble" data-role="agent">
			<InboxAvatar sender={sender} />
			<div className="ss-msg-body">
				<div className="ss-msg-meta">
					<span className="ss-msg-author">{sender}</span>
				</div>
				<p className="ss-msg-text ri-msg-text">{sanitize(proposal.summary)}</p>
				<p className="ss-msg-time">Summary from agent (unverified)</p>
			</div>
		</div>
	);
}

function RuleChange({ proposal }: { proposal: InboxProposal }) {
	if (proposal.blocks.length === 0) return null;
	return (
		<section className="ri-dm-change" aria-label="Rule change">
			<h3 className="ri-dm-section-title">{`Rule change · ${changeKindOf(proposal)}`}</h3>
			{proposal.status === "needs-target" && <p className="ri-dm-note">Choose the file that the rule installs into.</p>}
			{proposal.blocks.map((block, index) => (
				<BlockDiff key={`${block.ruleId}-${index}`} block={block} />
			))}
		</section>
	);
}

function RiskNotes({ proposal }: { proposal: InboxProposal }) {
	if (!proposal.risk.destructive || proposal.risk.why.length === 0) return null;
	return (
		<section className="ri-dm-change" aria-label="Risk notes">
			<h3 className="ri-dm-section-title">Risk notes</h3>
			<ul className="ri-dm-note">
				{proposal.risk.why.map((sentence, index) => (
					<li key={`${index}-${sentence}`}>{sanitize(sentence)}</li>
				))}
			</ul>
		</section>
	);
}

function Conversation({ proposal, installed }: { proposal: InboxProposal; installed: boolean }) {
	return (
		<>
			<div className="ri-dm-thread">
				{proposal.thread !== null && !installed && <ThreadConversation id={proposal.id} sha={proposal.sha} thread={proposal.thread} />}
				<SummaryMessage proposal={proposal} />
			</div>
			{!installed && <RowPills proposal={proposal} />}
			{!installed && <EvidenceNote evidence={proposal.evidence} />}
			{!installed && proposal.status === "pending" && <AutoText proposal={proposal} />}
			<RuleChange proposal={proposal} />
			{!installed && <RiskNotes proposal={proposal} />}
		</>
	);
}

function ReadToggle({ rowKey, label, unread, onToggleRead }: { rowKey: string; label: string; unread: boolean; onToggleRead(key: string): void }) {
	return (
		<Button type="button" variant="outline" size="sm" aria-label={`Mark ${label} ${unread ? "read" : "unread"}`} onClick={() => onToggleRead(rowKey)}>
			{unread ? "Mark read" : "Mark unread"}
		</Button>
	);
}

function ActionBar({ props, label, confirm }: { props: ReadingPaneProps; label: string; confirm: ReturnType<typeof useInstallConfirm> }) {
	const { row, proposal, settled, bindNode } = props;
	const view = viewOf(proposal, row.state, true);
	const off = useRoleDisabled("config_admin", view.busy);
	return (
		<div className="ri-dm-actions" role="group" aria-label="Actions">
			<CardActions
				rowKey={row.key}
				label={label}
				state={row.state}
				view={view}
				settled={settled}
				bindNode={bindNode}
				onInstall={confirm.actions.onInstall}
				onInstallClosed={confirm.actions.onInstallClosed}
				onInstallNext={confirm.actions.onInstallNext}
				onInstallWith={confirm.actions.onInstallWith}
				onIgnore={props.onIgnore}
				onRestore={props.onRestore}
				onUndo={props.onUndo}
				onClose={props.onClose}
			/>
			{proposal !== null && view.reviewable && (
				<HoldButton rowKey={row.key} label={label} proposal={proposal} busy={view.busy || off} bindNode={bindNode} onHold={props.onHold} />
			)}
			{proposal !== null && proposal.status === "pending" && (
				<ReadToggle rowKey={row.key} label={label} unread={isUnread(proposal)} onToggleRead={props.onToggleRead} />
			)}
		</div>
	);
}

function stateNotes(state: CardState) {
	return state.kind === "error" ? (
		<p role="alert" className={ERROR_CLASS}>
			{state.message}
		</p>
	) : null;
}

export function ReadingPane(props: ReadingPaneProps) {
	const { row, proposal, bindNode } = props;
	const label = labelOf(proposal, row.ruleIds);
	const view = viewOf(proposal, row.state, true);
	const confirm = useInstallConfirm({ ...props, rowKey: row.key, proposal });
	return (
		<article className="ri-dm-pane" aria-label={`Conversation: ${label}`} data-ri-pane={row.key}>
			<PaneHead props={props} label={label} />
			<div ref={bindNode(row.key, "body")} className="ri-dm-pane-body">
				{proposal !== null && <Conversation proposal={proposal} installed={view.installed} />}
				<BlockedNote proposal={proposal} installed={view.installed} />
				<OlderNote proposal={proposal} />
				{stateNotes(row.state)}
				<RevertRow rowKey={row.key} state={row.state} props={{ ...props, rowKey: row.key, proposal }} />
				<InstalledNotes state={row.state} />
			</div>
			<footer className="ri-dm-pane-foot">
				<InstallConfirm kind={confirm.kind} why={proposal?.risk.why} disabled={view.busy} onConfirm={confirm.run} onCancel={confirm.cancel} />
				<ActionBar props={props} label={label} confirm={confirm} />
			</footer>
		</article>
	);
}
