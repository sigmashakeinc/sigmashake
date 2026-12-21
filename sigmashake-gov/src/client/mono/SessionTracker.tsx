import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { fetchClaudeAccounts } from "../terminal/claudeAccountsClient";
import { fetchHosts, platformLabel } from "../terminal/hosts";
import {
	buildTracker,
	EMPTY_TRACKER_DATA,
	fetchLocalSessions,
	pollTracker,
	rowAge,
	TRACKER_POLL_MS,
	type TrackerData,
	type TrackerHostGroup,
	type TrackerModel,
	type TrackerRow,
	type TrackerSources,
} from "./tracker";
import { after } from "../lib/timers";
import { pillTone } from "./RemoteWindowNode";

export interface TrackerViewProps {
	model: TrackerModel;
	showDormant: boolean;
	collapsed: ReadonlySet<string>;
	now: number;
	hostsError: string;
	loading: boolean;
	onToggleDormant: () => void;
	onToggleHost: (key: string) => void;
	onOpen: (row: TrackerRow) => void;
	onRefresh: () => void;
}

export function rowLabel(row: TrackerRow): string {
	return `Open ${row.title} on ${row.hostLabel}, ${row.accountLabel}, ${row.badge}${row.governed ? "" : ", not governed"}`;
}

const TrackerRowView = memo(function TrackerRowView({
	row,
	now,
	onOpen,
}: {
	row: TrackerRow;
	now: number;
	onOpen: (row: TrackerRow) => void;
}) {
	return (
		<li>
			<button
				type="button"
				className="mono-tracker-row"
				aria-label={rowLabel(row)}
				onClick={() => onOpen(row)}
			>
				<span className="mono-tracker-title" title={row.cwd === "" ? row.title : row.cwd}>
					{row.title}
				</span>
				<span className="ss-pill">{row.accountLabel}</span>
				{row.agent !== "" && <span className="ss-pill">{row.agent}</span>}
				<span className="ss-pill" data-tone={pillTone(row.badge)} data-state={row.badge}>
					{row.badge}
				</span>
				{!row.governed && (
					<span className="ss-pill" data-tone="danger" data-state="ungoverned">
						not governed
					</span>
				)}
				<span className="mono-help">{rowAge(row.updatedMs, now)}</span>
			</button>
		</li>
	);
});

function HostSection({
	host,
	open,
	now,
	onToggle,
	onOpen,
}: {
	host: TrackerHostGroup;
	open: boolean;
	now: number;
	onToggle: (key: string) => void;
	onOpen: (row: TrackerRow) => void;
}) {
	const headId = `mono-tracker-host-${host.key}`;
	return (
		<section aria-labelledby={headId} className="mono-tracker-host">
			<h4 id={headId} className="mono-tracker-host-h">
				<button
					type="button"
					className="ss-btn ss-btn--sm"
					aria-expanded={open}
					aria-controls={`${headId}-body`}
					onClick={() => onToggle(host.key)}
				>
					{open ? "Collapse" : "Expand"} {host.label}
				</button>
				<span className="ss-pill">{host.osLabel}</span>
				<span className="mono-help">
					{host.shown} session{host.shown === 1 ? "" : "s"}
					{host.hiddenDormant > 0 ? `, ${host.hiddenDormant} dormant hidden` : ""}
				</span>
				{host.ungoverned > 0 && (
					<span className="ss-pill" data-tone="danger" data-state="ungoverned">
						{host.ungoverned} not governed
					</span>
				)}
				{!host.fresh && (
					<span className="ss-pill" data-tone="danger" data-state="stale">
						stale
					</span>
				)}
			</h4>
			{!host.fresh && (
				<p role="alert" className="mono-error">
					{host.label}: {host.error}
					{host.shown + host.hiddenDormant > 0 ? " The list below is the last one that this page read." : ""}
				</p>
			)}
			<div id={`${headId}-body`} hidden={!open}>
				{open &&
					(host.accounts.length === 0 ? (
						<p className="mono-help">No sessions to show.</p>
					) : (
						host.accounts.map((account) => (
							<div key={account.id} role="group" aria-label={`${host.label}, ${account.label}`}>
								<h5 className="mono-tracker-account">
									{account.label} <span className="mono-help">({account.rows.length})</span>
								</h5>
								<ul className="mono-tracker-list">
									{account.rows.map((row) => (
										<TrackerRowView key={row.key} row={row} now={now} onOpen={onOpen} />
									))}
								</ul>
							</div>
						))
					))}
			</div>
		</section>
	);
}

export function TrackerView(props: TrackerViewProps) {
	const { model, showDormant, collapsed, now, hostsError, loading } = props;
	return (
		<section className="ss-box mono-tracker flex flex-col gap-2 p-3" aria-label="Session tracker">
			<div className="flex flex-wrap items-center gap-2">
				<h3 className="text-sm font-semibold">Sessions on all hosts</h3>
				<span className="mono-help" role="status">
					{model.shown} shown
					{model.ungoverned > 0 ? `, ${model.ungoverned} not governed` : ""}
				</span>
				<label className="ml-auto flex items-center gap-1 text-xs">
					<input type="checkbox" checked={showDormant} onChange={props.onToggleDormant} />
					<span>
						Show dormant{model.hiddenDormant > 0 ? ` (${model.hiddenDormant} hidden)` : ""}
					</span>
				</label>
				<button type="button" className="ss-btn ss-btn--sm" disabled={loading} onClick={props.onRefresh}>
					{loading ? "Refreshing…" : "Refresh"}
				</button>
			</div>
			{hostsError !== "" && (
				<p role="alert" className="mono-error">
					Peer sessions are stale: {hostsError}
				</p>
			)}
			{model.hosts.map((host) => (
				<HostSection
					key={host.key}
					host={host}
					open={!collapsed.has(host.key)}
					now={now}
					onToggle={props.onToggleHost}
					onOpen={props.onOpen}
				/>
			))}
		</section>
	);
}

export function useTrackerPoll(sources?: TrackerSources): {
	data: TrackerData;
	loading: boolean;
	refresh: () => void;
} {
	const [data, setData] = useState<TrackerData>(EMPTY_TRACKER_DATA);
	const [loading, setLoading] = useState(true);
	const [kick, setKick] = useState(0);
	const dataRef = useRef<TrackerData>(EMPTY_TRACKER_DATA);
	useEffect(() => {
		let active = true;
		let cancelTimer: (() => void) | null = null;
		const controller = new AbortController();
		const reads: TrackerSources = sources ?? {
			sessions: () => fetchLocalSessions(fetch, controller.signal),
			hosts: () => fetchHosts(controller.signal),
			accounts: () => fetchClaudeAccounts(controller.signal),
		};
		const tick = async () => {
			const next = await pollTracker(dataRef.current, reads, Date.now());
			if (!active) return;
			dataRef.current = next;
			setData(next);
			setLoading(false);
			cancelTimer = after(TRACKER_POLL_MS, () => void tick());
		};
		setLoading(true);
		void tick();
		return () => {
			active = false;
			controller.abort();
			if (cancelTimer !== null) cancelTimer();
		};
	}, [kick, sources]);
	return { data, loading, refresh: () => setKick((n) => n + 1) };
}

export function SessionTracker({
	localLabel,
	localOs,
	onOpen,
}: {
	localLabel: string;
	localOs: string;
	onOpen: (row: TrackerRow) => void;
}) {
	const { data, loading, refresh } = useTrackerPoll();
	const [showDormant, setShowDormant] = useState(false);
	const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());

	const model = useMemo(
		() =>
			buildTracker({
				local: {
					label: localLabel,
					osLabel: platformLabel(localOs),
					sessions: data.local.sessions,
					error: data.local.error,
				},
				peers: data.peers,
				accountLabels: data.labels,
				showDormant,
			}),
		[localLabel, localOs, data, showDormant],
	);

	const toggleHost = useCallback((key: string) => {
		setCollapsed((prev) => {
			const next = new Set(prev);
			if (next.has(key)) next.delete(key);
			else next.add(key);
			return next;
		});
	}, []);

	return (
		<TrackerView
			model={model}
			showDormant={showDormant}
			collapsed={collapsed}
			now={data.at === 0 ? Date.now() : data.at}
			hostsError={data.hostsError}
			loading={loading}
			onToggleDormant={() => setShowDormant((v) => !v)}
			onToggleHost={toggleHost}
			onOpen={onOpen}
			onRefresh={refresh}
		/>
	);
}
