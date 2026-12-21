import { useMemo, useState } from "react";
import { type RouteClass, roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { TagPill, TagPillList } from "../ui/tag-pill";
import { clockText } from "./auto-client";
import type { CardView } from "./card-view";
import { DestructiveConfirm } from "./DestructiveConfirm";
import type { CardState, InboxBlock, InboxProposal, InstallOpts } from "./inbox-types";
import { evidenceText, pillsOf } from "./labels";
import { RevertConfirm } from "./RevertConfirm";
import { UNCATEGORIZED, categoryTitle } from "./triage-model";
import { ruleText, sanitize } from "./untrusted-text";

export type RefSetter = (el: HTMLElement | null) => void;

const PRE_CLASS = "ri-pre ri-dm-code";
export const ERROR_CLASS =
	"break-words text-xs font-mono text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2";
export function BlockedNote({ proposal, installed }: { proposal: InboxProposal | null; installed: boolean }) {
	if (proposal === null || proposal.status === "pending" || proposal.olderKind !== null || installed) return null;
	return (
		<p className={ERROR_CLASS}>
			{proposal.error !== undefined
				? sanitize(proposal.error)
				: proposal.status === "needs-target"
					? "This proposal needs a target file."
					: "This proposal cannot be installed."}
		</p>
	);
}

function olderNoteOf(proposal: InboxProposal): string {
	const by = proposal.supersededBy === null ? null : sanitize(proposal.supersededBy);
	if (proposal.olderKind === "installed") {
		return by === null ? "Installed." : `Installed. A newer installed proposal ${by} replaced it.`;
	}
	return `Replaced by newer proposal ${by ?? "unknown"}.`;
}

export function OlderNote({ proposal }: { proposal: InboxProposal | null }) {
	if (proposal === null || proposal.olderKind === null) return null;
	return <p className="ri-older-note break-all text-xs text-[var(--ds-text-secondary)]">{olderNoteOf(proposal)}</p>;
}

export function BlockDiff({ block }: { block: InboxBlock }) {
	return (
		<div className="space-y-1">
			<p className="break-words font-mono text-xs text-[var(--ds-text-muted)]">
				{sanitize(block.ruleId)} · {block.change}
			</p>
			{block.oldText !== undefined && (
				<>
					<p className="text-sm text-[var(--ds-text-muted)]">Current</p>
					<pre tabIndex={0} role="group" aria-label={`Current rule ${sanitize(block.ruleId)}`} className={PRE_CLASS}>
						{ruleText(block.oldText)}
					</pre>
				</>
			)}
			<p className="text-sm text-[var(--ds-text-muted)]">Proposed</p>
			<pre tabIndex={0} role="group" aria-label={`Proposed rule ${sanitize(block.ruleId)}`} className={PRE_CLASS}>
				{ruleText(block.newText)}
			</pre>
		</div>
	);
}
export function InstalledNotes({ state }: { state: CardState }) {
	if (state.kind !== "installed") return null;
	return (
		<>
			<p className="break-words text-xs font-mono text-[var(--ds-text-secondary)]">
				{`Installed ${sanitize(state.ruleIds.join(", "))} into ${sanitize(state.target)}. Rules synced.`}
			</p>
			{state.undoError !== null && (
				<p role="alert" className={ERROR_CLASS}>
					{state.undoError}
				</p>
			)}
		</>
	);
}

interface InstallButtonProps {
	rowKey: string;
	busy: boolean;
	settled: boolean;
	cls: RouteClass;
	part: string;
	label: string;
	bindNode(key: string, part: string): RefSetter;
	onInstall(key: string): void;
}

function InstallButton({ rowKey, busy, settled, cls, part, label, bindNode, onInstall }: InstallButtonProps) {
	const off = useRoleDisabled(cls, busy || !settled);
	return (
		<Button
			ref={bindNode(rowKey, part)}
			type="button"
			variant="primary"
			size="sm"
			onClick={() => onInstall(rowKey)}
			disabled={off}
			title={roleLimit(cls, settled ? undefined : "Wait a moment. Read the rule before you install.")}
		>
			{label}
		</Button>
	);
}

export interface CardActionsProps {
	rowKey: string;
	label: string;
	state: CardState;
	view: CardView;
	settled: boolean;
	bindNode(key: string, part: string): RefSetter;
	onInstall(key: string): void;
	onInstallClosed(key: string): void;
	onInstallNext(key: string): void;
	onInstallWith(key: string, opts: InstallOpts): void;
	onIgnore(key: string): void;
	onRestore(key: string): void;
	onUndo(key: string): void;
	onClose(key: string): void;
}

function InstallActions(props: CardActionsProps) {
	const { rowKey, state, view, settled, bindNode } = props;
	const base = { rowKey, busy: view.busy, settled, bindNode };
	if (state.kind === "revert") return null;
	if (view.showBody && view.candidates.length > 0) {
		return (
			<>
				{view.candidates.map((file, index) => (
					<InstallButton
						key={file}
						{...base}
						cls="rules_write"
						part={index === 0 ? "install" : `install-${index}`}
						label={`Use ${sanitize(file)}`}
						onInstall={(key) => props.onInstallWith(key, { target: file })}
					/>
				))}
			</>
		);
	}
	if (view.showBody) {
		return (
			<>
				<InstallButton {...base} cls="rules_write" part="install" label="Install & sync" onInstall={props.onInstall} />
				<InstallButton {...base} cls="rules_write" part="next" label="Install & next" onInstall={props.onInstallNext} />
			</>
		);
	}
	if (!view.showClosedInstall) return null;
	return <InstallButton {...base} cls="config_admin" part="install" label="Install" onInstall={props.onInstallClosed} />;
}

function EndActions({ rowKey, label, state, view, bindNode, onUndo, onClose, onIgnore, onRestore }: CardActionsProps) {
	const undoOff = useRoleDisabled("rules_write", state.kind === "installed" && state.undoing);
	const ignoreOff = useRoleDisabled("config_admin", view.busy);
	return (
		<>
			{view.showRestore && (
				<Button
					ref={bindNode(rowKey, "restore")}
					type="button"
					variant="outline"
					size="sm"
					aria-label={`Restore ${label}`}
					onClick={() => onRestore(rowKey)}
					disabled={ignoreOff}
					title={roleLimit("config_admin")}
				>
					Restore
				</Button>
			)}
			{state.kind === "installed" && (
				<Button
					ref={bindNode(rowKey, "undo")}
					type="button"
					variant="secondary"
					size="sm"
					onClick={() => onUndo(rowKey)}
					disabled={undoOff}
					title={roleLimit("rules_write")}
				>
					Undo
				</Button>
			)}
			{view.resultOnly && (
				<Button type="button" variant="outline" size="sm" onClick={() => onClose(rowKey)}>
					Close
				</Button>
			)}
			{view.showIgnore && (
				<Button
					ref={bindNode(rowKey, "dismiss")}
					type="button"
					variant="outline"
					size="sm"
					onClick={() => onIgnore(rowKey)}
					disabled={ignoreOff}
					title={roleLimit("config_admin")}
				>
					Ignore
				</Button>
			)}
		</>
	);
}

function hasActions(view: CardView): boolean {
	return view.showBody || view.showClosedInstall || view.installed || view.resultOnly || view.showIgnore || view.showRestore;
}

export function CardActions(props: CardActionsProps) {
	if (!hasActions(props.view)) return null;
	return (
		<div className="flex flex-wrap gap-2">
			<InstallActions {...props} />
			<EndActions {...props} />
		</div>
	);
}
type ConfirmKind = "install" | "closed" | "next" | "with";

export interface ConfirmProps {
	rowKey: string;
	proposal: InboxProposal | null;
	onInstall(key: string): void;
	onInstallClosed(key: string): void;
	onInstallNext(key: string): void;
	onInstallWith(key: string, opts: InstallOpts): void;
	onClose(key: string): void;
}

interface InstallActions {
	onInstall(key: string): void;
	onInstallClosed(key: string): void;
	onInstallNext(key: string): void;
	onInstallWith(key: string, opts: InstallOpts): void;
}

interface AskedInstall {
	kind: ConfirmKind;
	opts: InstallOpts;
}

const NO_OPTS: InstallOpts = {};

export function useInstallConfirm(props: ConfirmProps) {
	const [asked, setAsked] = useState<AskedInstall | null>(null);
	const destructive = props.proposal?.risk.destructive === true;
	const actions: InstallActions = destructive
		? {
				onInstall: () => setAsked({ kind: "install", opts: NO_OPTS }),
				onInstallClosed: () => setAsked({ kind: "closed", opts: NO_OPTS }),
				onInstallNext: () => setAsked({ kind: "next", opts: NO_OPTS }),
				onInstallWith: (_key, opts) => setAsked({ kind: "with", opts }),
			}
		: props;
	const run = (): void => {
		setAsked(null);
		if (asked?.kind === "install") props.onInstall(props.rowKey);
		else if (asked?.kind === "closed") props.onInstallClosed(props.rowKey);
		else if (asked?.kind === "next") props.onInstallNext(props.rowKey);
		else if (asked?.kind === "with") props.onInstallWith(props.rowKey, asked.opts);
	};
	return { kind: asked?.kind ?? null, actions, run, cancel: (): void => setAsked(null) };
}

export function RevertRow({ rowKey, state, props }: { rowKey: string; state: CardState; props: ConfirmProps }) {
	if (state.kind !== "revert") return null;
	const { target } = state;
	return (
		<RevertConfirm
			ruleIds={state.ruleIds}
			newerId={state.newerId}
			disabled={false}
			onConfirm={() => props.onInstallWith(rowKey, target === null ? { confirmRevert: true } : { confirmRevert: true, target })}
			onCancel={() => props.onClose(rowKey)}
		/>
	);
}

export function InstallConfirm(p: {
	kind: ConfirmKind | null;
	why: readonly string[] | undefined;
	disabled: boolean;
	onConfirm(): void;
	onCancel(): void;
}) {
	if (p.kind === null || p.why === undefined) return null;
	return <DestructiveConfirm why={p.why} disabled={p.disabled} onConfirm={p.onConfirm} onCancel={p.onCancel} />;
}

const EMPTY_PILLS: ReadonlySet<string> = new Set([categoryTitle(UNCATEGORIZED), "Stats unavailable"]);

export function RowPills({ proposal }: { proposal: InboxProposal }) {
	const pills = useMemo(() => pillsOf(proposal).filter((pill) => !EMPTY_PILLS.has(pill.label)), [proposal]);
	if (pills.length === 0) return null;
	return (
		<TagPillList label="Rule tags">
			{pills.map((pill) => (
				<TagPill key={pill.label} label={pill.label} tone={pill.tone} title={pill.title} />
			))}
		</TagPillList>
	);
}

export function EvidenceNote({ evidence }: { evidence: InboxProposal["evidence"] }) {
	const text = evidenceText(evidence);
	if (text === null) return null;
	return (
		<p className="m-0 text-sm text-[var(--ds-text-secondary)]" data-ri-evidence="">
			{text}
		</p>
	);
}

export function autoLineOf(proposal: InboxProposal): AutoLine | null {
	const auto = proposal.auto;
	if (auto === null || proposal.status !== "pending") return null;
	if (auto.hold) return { text: "On hold. It will not install automatically.", hold: true, holdable: true };
	const at = clockText(auto.installAt);
	if ((auto.eligible || auto.reason === "in-grace") && at !== null) {
		return { text: `Installs automatically at ${at}`, hold: false, holdable: true };
	}
	const refused = AUTO_REFUSED_LINES.get(auto.reason);
	return refused === undefined ? null : { ...refused, hold: false };
}

export interface AutoLine {
	text: string;
	hold: boolean;
	holdable: boolean;
}

const AUTO_REFUSED_LINES = new Map<string, Omit<AutoLine, "hold">>([
	["knowledge-only", { text: "Knowledge note: a person installs it.", holdable: false }],
	["loosens-guard", { text: "Needs a person: it changes an installed rule.", holdable: false }],
	["attempt-limit", { text: "Automatic install stopped: too many automatic attempts are on record.", holdable: false }],
]);

interface AutoNoteProps {
	rowKey: string;
	label: string;
	proposal: InboxProposal;
	busy: boolean;
	bindNode(key: string, part: string): RefSetter;
	onHold(key: string, hold: boolean): void;
}

export function AutoText({ proposal }: { proposal: InboxProposal }) {
	const line = autoLineOf(proposal);
	if (line === null) return null;
	return (
		<p className="m-0 text-sm text-[var(--ds-text-secondary)]" data-ri-auto="">
			{line.text}
		</p>
	);
}

export function HoldButton({ rowKey, label, proposal, busy, bindNode, onHold }: AutoNoteProps) {
	const off = useRoleDisabled("rules_write", busy);
	const line = autoLineOf(proposal);
	if (line === null || !line.holdable) return null;
	return (
		<Button
			ref={bindNode(rowKey, "hold")}
			type="button"
			variant="outline"
			size="sm"
			aria-label={`${line.hold ? "Release hold on" : "Hold"} ${label}`}
			disabled={off}
			title={roleLimit("rules_write")}
			onClick={() => onHold(rowKey, !line.hold)}
		>
			{line.hold ? "Release hold" : "Hold"}
		</Button>
	);
}

