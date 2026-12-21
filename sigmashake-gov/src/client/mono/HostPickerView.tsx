import {
	allowedScopes,
	type HostOption,
	type HostPickerModel,
	type HostScope,
	LOCAL_KEY,
	type PickerSelection,
	probeAge,
} from "./hostPicker";

const SCOPE_LABEL: Record<HostScope, string> = {
	local: "This host",
	selected: "Selected hosts",
	all: "All hosts",
};

const SCOPES: readonly HostScope[] = ["local", "selected", "all"];

export interface HostPickerProps {
	model: HostPickerModel | null;
	selection: PickerSelection;
	includedKeys: ReadonlySet<string>;
	showRoots: boolean;
	remoteRoots: Readonly<Record<string, string>>;
	loading: boolean;
	now: number;
	onScope: (scope: HostScope) => void;
	onToggle: (key: string) => void;
	onRoot: (key: string, root: string) => void;
	onRefresh: () => void;
}

export function peerStatusText(peer: HostOption, now: number): string {
	return peer.online
		? `online, ${peer.latencyMs} ms, probed ${probeAge(peer.probedAt, now)}`
		: `offline, probed ${probeAge(peer.probedAt, now)}: ${peer.error}`;
}

function PeerRow({
	peer,
	selection,
	included,
	showRoots,
	root,
	now,
	onToggle,
	onRoot,
}: {
	peer: HostOption;
	selection: PickerSelection;
	included: boolean;
	showRoots: boolean;
	root: string;
	now: number;
	onToggle: (key: string) => void;
	onRoot: (key: string, root: string) => void;
}) {
	const statusId = `mono-host-${peer.key}-status`;
	return (
		<li className="flex flex-col gap-1">
			<div className="flex flex-wrap items-center gap-2">
				{selection.scope === "selected" ? (
					<label className="flex items-center gap-2">
						<input
							type="checkbox"
							checked={selection.selected.includes(peer.key)}
							disabled={!peer.selectable}
							aria-describedby={statusId}
							onChange={() => onToggle(peer.key)}
						/>
						<span>{peer.key}</span>
					</label>
				) : (
					<span>{peer.key}</span>
				)}
				<span className="ss-pill">{peer.osLabel}</span>
				<span id={statusId} className={peer.online ? "mono-help" : "mono-error"}>
					{peerStatusText(peer, now)}
				</span>
			</div>
			{peer.warning !== "" && <p className="mono-help">{peer.warning}</p>}
			{showRoots && included && (
				<label className="flex flex-col gap-1">
					<span className="mono-help">
						Project root on {peer.key} (absolute path, optional).{" "}
						{peer.repoRoot === ""
							? "The host did not report a repo root, so a project agent needs this root."
							: `The host reports ${peer.repoRoot}. A root that you type here takes its place.`}
					</span>
					<input
						type="text"
						className="ss-input"
						value={root}
						placeholder={peer.platform === "windows" ? "C:\\work\\monorepo" : "/home/you/monorepo"}
						onChange={(event) => onRoot(peer.key, event.target.value)}
					/>
				</label>
			)}
		</li>
	);
}

function ScopeControls({
	selection,
	allowed,
	loading,
	onScope,
	onRefresh,
}: {
	selection: PickerSelection;
	allowed: readonly HostScope[];
	loading: boolean;
	onScope: (scope: HostScope) => void;
	onRefresh: () => void;
}) {
	return (
		<div className="flex flex-wrap items-center gap-3" role="radiogroup" aria-label="Host scope">
			{SCOPES.map((scope) => (
				<label key={scope} className="flex items-center gap-1">
					<input
						type="radio"
						name="mono-host-scope"
						value={scope}
						checked={selection.scope === scope}
						disabled={!allowed.includes(scope)}
						onChange={() => onScope(scope)}
					/>
					<span>{SCOPE_LABEL[scope]}</span>
				</label>
			))}
			<button type="button" className="ss-btn ss-btn--sm" disabled={loading} onClick={onRefresh}>
				{loading ? "Checking hosts…" : "Refresh hosts"}
			</button>
		</div>
	);
}

function HostNotices({ model }: { model: HostPickerModel | null }) {
	return (
		<>
			{model === null && <p className="mono-help">Loading hosts…</p>}
			{model !== null && !model.meshReachable && (
				<p role="alert" className="mono-error">
					Mesh unreachable, so only this host is available: {model.meshError}
				</p>
			)}
			{model !== null && model.meshReachable && model.peers.length === 0 && (
				<p className="mono-help">The mesh answered and lists no other host.</p>
			)}
			{model !== null && model.truncated && (
				<p className="mono-help">The host list is cut. Only the first hosts show.</p>
			)}
		</>
	);
}

function HostList({
	model,
	selection,
	includedKeys,
	showRoots,
	remoteRoots,
	now,
	onToggle,
	onRoot,
}: {
	model: HostPickerModel;
	selection: PickerSelection;
	includedKeys: ReadonlySet<string>;
	showRoots: boolean;
	remoteRoots: Readonly<Record<string, string>>;
	now: number;
	onToggle: (key: string) => void;
	onRoot: (key: string, root: string) => void;
}) {
	return (
		<ul className="flex flex-col gap-2" aria-label="Hosts">
			{selection.scope === "selected" && (
				<li>
					<label className="flex items-center gap-2">
						<input
							type="checkbox"
							checked={selection.selected.includes(LOCAL_KEY)}
							onChange={() => onToggle(LOCAL_KEY)}
						/>
						<span>{model.localName}</span>
						<span className="ss-pill">{model.localOsLabel}</span>
						<span className="mono-help">this host</span>
					</label>
				</li>
			)}
			{model.peers.map((peer) => (
				<PeerRow
					key={peer.key}
					peer={peer}
					selection={selection}
					included={includedKeys.has(peer.key)}
					showRoots={showRoots}
					root={remoteRoots[peer.key] ?? ""}
					now={now}
					onToggle={onToggle}
					onRoot={onRoot}
				/>
			))}
		</ul>
	);
}

export function HostPicker(props: HostPickerProps) {
	const { model, selection, includedKeys, showRoots, remoteRoots, loading, now } = props;
	const allowed = model === null ? ["local" as const] : allowedScopes(model);
	const offline = model?.peers.filter((peer) => !peer.selectable) ?? [];
	return (
		<fieldset className="ss-box flex flex-col gap-2 p-2" aria-label="Target hosts">
			<legend className="px-1 text-xs">Target hosts</legend>
			<ScopeControls
				selection={selection}
				allowed={allowed}
				loading={loading}
				onScope={props.onScope}
				onRefresh={props.onRefresh}
			/>
			<HostNotices model={model} />
			{model !== null && selection.scope !== "local" && (
				<HostList
					model={model}
					selection={selection}
					includedKeys={includedKeys}
					showRoots={showRoots}
					remoteRoots={remoteRoots}
					now={now}
					onToggle={props.onToggle}
					onRoot={props.onRoot}
				/>
			)}
			{selection.scope === "all" && offline.length > 0 && (
				<p role="status" className="mono-error">
					Not included, because they are offline: {offline.map((peer) => peer.key).join(", ")}.
				</p>
			)}
		</fieldset>
	);
}
