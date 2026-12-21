import { type Dispatch, type RefObject, type SetStateAction, useCallback, useEffect, useRef, useState } from "react";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { MAILBOX_POLL_MS, type MailboxError } from "./mailbox";
import { MailboxProblem, newPollGate, pollTick, stopPoll } from "./MonoTabs";
import {
	ageText,
	confirmText,
	decideEvidence,
	decideNotice,
	type EvidenceDecision,
	type EvidenceEntry,
	type EvidenceList,
	fetchPendingEvidence,
	pruneSelection,
	shortHash,
	toggleAll,
	toggleSelected,
} from "./parity";

type Loaded =
	| { kind: "loading" }
	| { kind: "ok"; list: EvidenceList; now: number }
	| { kind: "error"; error: MailboxError };

export function EvidenceView({
	entries,
	now,
	os,
	pending,
	pendingCap,
	truncated,
	selected,
	confirming,
	busy,
	notice,
	noticeIsError,
	onToggle,
	onToggleAll,
	onAsk,
	onConfirm,
	onKeep,
	onRefresh,
}: {
	entries: readonly EvidenceEntry[];
	now: number;
	os: string;
	pending: number;
	pendingCap: number;
	truncated: boolean;
	selected: ReadonlySet<string>;
	confirming: EvidenceDecision | null;
	busy: boolean;
	notice: string;
	noticeIsError: boolean;
	onToggle: (id: string) => void;
	onToggleAll: () => void;
	onAsk: (decision: EvidenceDecision) => void;
	onConfirm: () => void;
	onKeep: () => void;
	onRefresh: () => void;
}) {
	const off = useRoleDisabled("config_admin", busy);
	const count = selected.size;
	const chosen = entries.filter((entry) => selected.has(entry.id));
	const everyone = entries.length > 0 && count === entries.length;
	const selectAll = useRef<HTMLInputElement>(null);
	useEffect(() => {
		if (selectAll.current) selectAll.current.indeterminate = count > 0 && !everyone;
	}, [count, everyone]);
	const noneSelected = count === 0;
	return (
		<section className="flex flex-col gap-2" aria-labelledby="parity-evidence-title">
			<div className="flex items-center justify-between gap-2">
				<h2 id="parity-evidence-title" className="text-sm font-semibold">
					Pending evidence
				</h2>
				<button type="button" className="ss-btn ss-btn--sm" disabled={busy} onClick={onRefresh}>
					Refresh
				</button>
			</div>
			<p className="mono-help">
				Agents send evidence for parity rows that have no automatic check (<code>ssg attest evidence</code>). An entry
				changes no parity cell until you approve it. Approved entries write cells for {os === "" ? "this OS" : os} only.
			</p>
			<p className="mono-help" role="status" aria-live="polite">
				{pending} pending{pendingCap > 0 ? ` of ${pendingCap} at most` : ""}.
				{truncated ? ` Showing the newest ${entries.length}.` : ""}
			</p>
			<NoticeLine notice={notice} isError={noticeIsError} />
			{entries.length === 0 ? (
				<p className="ss-box p-3 text-xs">No pending evidence.</p>
			) : (
				<EvidenceTable
					entries={entries}
					now={now}
					selected={selected}
					busy={busy}
					everyone={everyone}
					selectAll={selectAll}
					onToggle={onToggle}
					onToggleAll={onToggleAll}
				/>
			)}
			{confirming === null ? (
				<DecideBar off={off || noneSelected} count={count} onAsk={onAsk} />
			) : (
				<ConfirmBar
					confirming={confirming}
					chosen={chosen}
					off={off || noneSelected}
					busy={busy}
					count={count}
					onConfirm={onConfirm}
					onKeep={onKeep}
				/>
			)}
		</section>
	);
}

function NoticeLine({ notice, isError }: { notice: string; isError: boolean }) {
	if (notice === "") return null;
	return (
		<p role={isError ? "alert" : "status"} className={isError ? "mono-error" : "mono-help"}>
			{notice}
		</p>
	);
}

const HEAD_COLUMNS = ["Row", "OS", "Command", "rc", "Log hash", "Sha", "Age"];

function EvidenceRow({
	entry,
	now,
	checked,
	busy,
	onToggle,
}: {
	entry: EvidenceEntry;
	now: number;
	checked: boolean;
	busy: boolean;
	onToggle: (id: string) => void;
}) {
	return (
		<tr>
			<td className="p-2">
				<input
					type="checkbox"
					aria-label={`Select ${entry.featureId} on ${entry.os}`}
					checked={checked}
					disabled={busy}
					onChange={() => onToggle(entry.id)}
				/>
			</td>
			<td className="p-2">{entry.featureId}</td>
			<td className="p-2">{entry.os}</td>
			<td className="p-2">
				<code className="break-all" title={entry.command}>
					{entry.command}
				</code>
				{entry.note !== "" && <div className="mono-help">{`Note: ${entry.note}`}</div>}
			</td>
			<td className="p-2">{entry.rc}</td>
			<td className="p-2">
				<code title={entry.logSha256}>{shortHash(entry.logSha256)}</code>
			</td>
			<td className="p-2">
				<code title={entry.gitSha}>{shortHash(entry.gitSha, 10)}</code>
			</td>
			<td className="p-2">{ageText(entry.submittedAt, now)}</td>
		</tr>
	);
}

function EvidenceTable({
	entries,
	now,
	selected,
	busy,
	everyone,
	selectAll,
	onToggle,
	onToggleAll,
}: {
	entries: readonly EvidenceEntry[];
	now: number;
	selected: ReadonlySet<string>;
	busy: boolean;
	everyone: boolean;
	selectAll: RefObject<HTMLInputElement | null>;
	onToggle: (id: string) => void;
	onToggleAll: () => void;
}) {
	return (
		<div className="ss-box mono-scroll-x">
			<table className="w-full text-left text-xs">
				<caption className="sr-only">Pending evidence from agents</caption>
				<thead>
					<tr>
						<th scope="col" className="p-2">
							<input
								ref={selectAll}
								type="checkbox"
								aria-label="Select all pending entries"
								checked={everyone}
								disabled={busy}
								onChange={onToggleAll}
							/>
						</th>
						{HEAD_COLUMNS.map((name) => (
							<th key={name} scope="col" className="p-2">
								{name}
							</th>
						))}
					</tr>
				</thead>
				<tbody>
					{entries.map((entry) => (
						<EvidenceRow
							key={entry.id}
							entry={entry}
							now={now}
							checked={selected.has(entry.id)}
							busy={busy}
							onToggle={onToggle}
						/>
					))}
				</tbody>
			</table>
		</div>
	);
}

function DecideBar({
	off,
	count,
	onAsk,
}: {
	off: boolean;
	count: number;
	onAsk: (decision: EvidenceDecision) => void;
}) {
	return (
		<div className="flex flex-wrap items-center gap-2" role="group" aria-label="Decide on the selected entries">
			<button
				type="button"
				className="ss-btn ss-btn--accent ss-btn--sm"
				disabled={off}
				title={roleLimit("config_admin")}
				onClick={() => onAsk("approve")}
			>
				{`Approve selected (${count})`}
			</button>
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				disabled={off}
				title={roleLimit("config_admin")}
				onClick={() => onAsk("reject")}
			>
				{`Reject selected (${count})`}
			</button>
		</div>
	);
}

function ConfirmBar({
	confirming,
	chosen,
	off,
	busy,
	count,
	onConfirm,
	onKeep,
}: {
	confirming: EvidenceDecision;
	chosen: readonly EvidenceEntry[];
	off: boolean;
	busy: boolean;
	count: number;
	onConfirm: () => void;
	onKeep: () => void;
}) {
	return (
		<div className="ss-box flex flex-col gap-2 p-3" role="group" aria-label={`Confirm ${confirming}`}>
			<p className="text-xs">{confirmText(confirming, chosen)}</p>
			<div className="flex gap-2">
				<button
					type="button"
					className="ss-btn ss-btn--accent ss-btn--sm"
					disabled={off}
					title={roleLimit("config_admin")}
					onClick={onConfirm}
				>
					{confirming === "approve" ? `Yes, approve ${count}` : `Yes, reject ${count}`}
				</button>
				<button type="button" className="ss-btn ss-btn--sm" disabled={busy} onClick={onKeep} autoFocus>
					Keep them pending
				</button>
			</div>
		</div>
	);
}

function useEvidencePoll(
	tick: number,
	setState: Dispatch<SetStateAction<Loaded>>,
	setSelected: Dispatch<SetStateAction<ReadonlySet<string>>>,
) {
	useEffect(() => {
		const gate = newPollGate();
		const run = async (fetchImpl: typeof fetch, live: () => boolean) => {
			const result = await fetchPendingEvidence(fetchImpl);
			if (!live()) return;
			if (!result.ok) {
				setState({ kind: "error", error: result.error });
				return;
			}
			setState({ kind: "ok", list: result.data, now: Date.now() });
			setSelected((prev) => pruneSelection(prev, result.data.entries));
		};
		const poll = () => pollTick(gate, run);
		poll();
		const timer = setInterval(poll, MAILBOX_POLL_MS);
		const onVisible = () => {
			if (document.visibilityState !== "hidden") poll();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			clearInterval(timer);
			document.removeEventListener("visibilitychange", onVisible);
			stopPoll(gate);
		};
	}, [tick, setState, setSelected]);
}

function applyDecision(
	result: Awaited<ReturnType<typeof decideEvidence>>,
	setNotice: (text: string) => void,
	setNoticeIsError: (isError: boolean) => void,
	setSelected: (selected: ReadonlySet<string>) => void,
) {
	if (!result.ok) {
		setNotice(result.error.message);
		setNoticeIsError(true);
		return;
	}
	setNotice(decideNotice(result.data));
	setNoticeIsError(false);
	setSelected(new Set());
}

export function ParityPanel() {
	const [state, setState] = useState<Loaded>({ kind: "loading" });
	const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
	const [confirming, setConfirming] = useState<EvidenceDecision | null>(null);
	const [busy, setBusy] = useState(false);
	const [notice, setNotice] = useState("");
	const [noticeIsError, setNoticeIsError] = useState(false);
	const [tick, setTick] = useState(0);
	const reload = useCallback(() => setTick((n) => n + 1), []);

	useEvidencePoll(tick, setState, setSelected);

	useEffect(() => {
		if (selected.size === 0) setConfirming(null);
	}, [selected]);

	const onConfirm = useCallback(async () => {
		if (confirming === null || busy) return;
		const ids = [...selected];
		const decision = confirming;
		setBusy(true);
		setConfirming(null);
		const result = await decideEvidence(ids, decision);
		setBusy(false);
		applyDecision(result, setNotice, setNoticeIsError, setSelected);
		reload();
	}, [confirming, busy, selected, reload]);

	if (state.kind === "loading") return <p className="mono-help">Loading the pending evidence…</p>;
	if (state.kind === "error") return <MailboxProblem error={state.error} onRetry={reload} />;
	const { list, now } = state;
	return (
		<EvidenceView
			entries={list.entries}
			now={now}
			os={list.os}
			pending={list.pending}
			pendingCap={list.pendingCap}
			truncated={list.truncated}
			selected={selected}
			confirming={confirming}
			busy={busy}
			notice={notice}
			noticeIsError={noticeIsError}
			onToggle={(id) => setSelected((prev) => toggleSelected(prev, id))}
			onToggleAll={() => setSelected((prev) => toggleAll(prev, list.entries))}
			onAsk={(decision) => {
				setNotice("");
				setConfirming(decision);
			}}
			onConfirm={() => void onConfirm()}
			onKeep={() => setConfirming(null)}
			onRefresh={reload}
		/>
	);
}
