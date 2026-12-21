import { type ChangeEvent, type KeyboardEvent as ReactKeyboardEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/check";
import { CountPill } from "../ui/count-pill";
import { ConversationRow } from "./ConversationRow";
import type { RefSetter } from "./card-parts";
import type { AutoRowUndo } from "./auto-reason";
import { INBOX_TABS, type InboxTab, readOverlay, tabScrollTarget } from "./conversation-model";
import type { Row } from "./inbox-types";
import { LowEvidenceGroup } from "./LowEvidenceGroup";

export interface TabControl {
	selectable: number;
	allSelected: boolean;
	ignoreLabel: string | null;
	onSelectAll(): void;
	onIgnoreAll(): void;
}

export interface PartialNote {
	text: string;
	onUndo(): void;
}

export interface LowGroup {
	rows: readonly Row[];
	open: boolean;
	onToggle(): void;
}

export interface Showing {
	total: number;
	mounted: number;
	truncated: boolean;
}

export interface ConversationListProps {
	rows: readonly Row[];
	showing: Showing;
	low: LowGroup;
	tab: InboxTab;
	counts: Readonly<Record<InboxTab, number>>;
	query: string;
	unread: number;
	overlay: ReadonlyMap<string, boolean>;
	openKey: string | null;
	isChecked(row: Row): boolean;
	nowMs: number;
	tabControl: TabControl | null;
	note: PartialNote | null;
	bulk: ReactNode;
	settings: ReactNode;
	autoControl: ReactNode;
	autoUndo: Readonly<Record<string, AutoRowUndo>>;
	onUndoAuto(key: string): void;
	settledOf(key: string): boolean;
	bindNode(key: string, part: string): RefSetter;
	onTab(tab: InboxTab): void;
	onQuery(query: string): void;
	onClosePanel(): void;
	onMarkAllRead(): void;
	onOpen(key: string): void;
	onSelect(key: string, range: boolean): void;
	onInstallClosed(key: string): void;
	onIgnore(key: string): void;
	onToggleRead(key: string): void;
}



function countLabel(count: number): string {
	return `${count} ${count === 1 ? "proposal" : "proposals"}`;
}

function ListTabs({ tab, counts, onTab }: Pick<ConversationListProps, "tab" | "counts" | "onTab">) {
	const listRef = useRef<HTMLDivElement>(null);
	useEffect(() => {
		const list = listRef.current;
		const selected = list?.querySelector<HTMLElement>('[aria-selected="true"]') ?? null;
		if (list === null || selected === null) return;
		const next = tabScrollTarget(list.scrollLeft, list.clientWidth, selected.offsetLeft, selected.offsetWidth);
		if (next !== null) list.scrollLeft = next;
	}, [tab]);
	return (
		<div ref={listRef} role="tablist" aria-label="Filter rule proposals" className="ri-dm-tabs">
			{INBOX_TABS.map((spec) => (
				<button
					key={spec.id}
					type="button"
					role="tab"
					aria-selected={tab === spec.id}
					className="ri-dm-tab"
					onClick={() => onTab(spec.id)}
				>
					<span className="ri-dm-tab-label">{spec.short}</span> <CountPill count={counts[spec.id]} label={countLabel(counts[spec.id])} />
				</button>
			))}
		</div>
	);
}

function SearchBox({ query, onQuery }: Pick<ConversationListProps, "query" | "onQuery">) {
	return (
		<input
			type="search"
			className="ri-dm-search"
			aria-label="Search rule proposals"
			placeholder="Search by rule, summary or agent"
			value={query}
			onChange={(event: ChangeEvent<HTMLInputElement>) => onQuery(event.target.value)}
			onKeyDown={(event: ReactKeyboardEvent<HTMLInputElement>) => {
				if (event.key !== "Escape" || query === "") return;
				event.stopPropagation();
				onQuery("");
			}}
		/>
	);
}

function ListToolbar(p: ConversationListProps) {
	const ignoreOff = useRoleDisabled("config_admin", false);
	const control = p.tabControl;
	return (
		<div className="ri-dm-toolbar">
			{control !== null && control.selectable > 0 && (
				<Checkbox
					label="Select all"
					aria-label={`Select all in ${INBOX_TABS.find((t) => t.id === p.tab)?.label ?? "list"}`}
					checked={control.allSelected}
					readOnly
					onClick={control.onSelectAll}
				/>
			)}
			{control !== null && control.ignoreLabel !== null && (
				<Button type="button" variant="outline" size="sm" className="ri-dm-ignoreall" disabled={ignoreOff} title={roleLimit("config_admin")} onClick={control.onIgnoreAll}>
					{control.ignoreLabel}
				</Button>
			)}
			<Button type="button" variant="outline" size="sm" className="ri-dm-markall" disabled={p.unread === 0} onClick={p.onMarkAllRead}>
				Mark all read
			</Button>
		</div>
	);
}

function PartialBanner({ note }: { note: PartialNote | null }) {
	const off = useRoleDisabled("config_admin", false);
	if (note === null) return null;
	return (
		<div className="ri-dm-note-row" data-ri-partial="">
			<p className="ri-dm-note">{note.text}</p>
			<Button type="button" variant="secondary" size="sm" disabled={off} title={roleLimit("config_admin")} onClick={note.onUndo}>
				Undo
			</Button>
		</div>
	);
}

function ListHeader(p: ConversationListProps) {
	const [settingsOpen, setSettingsOpen] = useState(false);
	return (
		<div className="ri-dm-list-head">
			<div className="ri-dm-title-row">
				<h2 className="ri-dm-title">Rule inbox</h2>
				{p.unread > 0 && <CountPill count={p.unread} label={`${p.unread} unread`} />}
				<span className="ri-dm-spacer" />
				<Button
					type="button"
					variant="ghost"
					size="sm"
					aria-expanded={settingsOpen}
					aria-controls="ssg-rule-inbox-settings"
					aria-label="Inbox settings"
					title="Inbox settings"
					onClick={() => setSettingsOpen((v) => !v)}
				>
					Settings
				</Button>
				<Button type="button" variant="ghost" size="sm" className="ri-dm-close" aria-label="Close the rule inbox" onClick={p.onClosePanel}>
					Close
				</Button>
			</div>
			{settingsOpen && (
				<div id="ssg-rule-inbox-settings" className="ri-dm-settings">
					{p.settings}
				</div>
			)}
			<SearchBox query={p.query} onQuery={p.onQuery} />
			<ListTabs tab={p.tab} counts={p.counts} onTab={p.onTab} />
			<ListToolbar {...p} />
			{p.autoControl}
			{p.bulk}
			<PartialBanner note={p.note} />
		</div>
	);
}

function emptyText(p: ConversationListProps, shown: number): string | null {
	if (shown > 0) return null;
	if (p.query.trim() !== "") return "No rule proposal matches your search.";
	return p.tab === "ready" || p.tab === "all" ? "You're all caught up" : "Nothing here.";
}

function ShowingNote({ showing }: { showing: Showing }) {
	if (showing.total <= showing.mounted) return null;
	const hidden = showing.truncated ? ` ${showing.total - showing.mounted} not shown.` : "";
	return <p className="ri-dm-note ri-dm-showing">{`Showing ${showing.mounted} of ${showing.total}.${hidden} Open the Rules page to see all.`}</p>;
}

function renderRow(p: ConversationListProps, row: Row, firstKey: string | undefined): ReactNode {
	const proposal = row.proposal === null ? null : readOverlay(row.proposal, p.overlay);
	const selected = row.key === p.openKey;
	return (
		<ConversationRow
			key={row.key}
			row={row}
			proposal={proposal}
			open={selected}
			tabbable={p.openKey === null ? row.key === firstKey : selected}
			checked={p.isChecked(row)}
			settled={p.settledOf(row.key)}
			nowMs={p.nowMs}
			bindNode={p.bindNode}
			onOpen={p.onOpen}
			onSelect={p.onSelect}
			onInstallClosed={p.onInstallClosed}
			onIgnore={p.onIgnore}
			onToggleRead={p.onToggleRead}
			undo={p.autoUndo[row.key]}
			onUndoAuto={p.onUndoAuto}
		/>
	);
}

export function ConversationList(p: ConversationListProps) {
	const empty = emptyText(p, p.rows.length + p.low.rows.length);
	const firstKey = p.rows[0]?.key ?? p.low.rows[0]?.key;
	return (
		<div className="ri-dm-list">
			<ListHeader {...p} />
			<div className="ri-dm-scroll">
				{empty !== null && (
					<p className="ri-dm-empty" role="status">
						{empty}
					</p>
				)}
				<div role="list" aria-label="Rule proposals" className="ri-dm-rows">
					{p.rows.map((row) => renderRow(p, row, firstKey))}
				</div>
				<LowEvidenceGroup count={p.low.rows.length} open={p.low.open} onToggle={p.low.onToggle}>
					<div role="list" aria-label="Low evidence rule proposals" className="ri-dm-rows">
						{p.low.rows.map((row) => renderRow(p, row, firstKey))}
					</div>
				</LowEvidenceGroup>
				<ShowingNote showing={p.showing} />
			</div>
		</div>
	);
}
