import { type RefObject, useEffect, useRef, useState } from "react";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { type BoardNode } from "./board";
import { killRemoteSession } from "./remote";
import {
	createRemotePoller,
	INITIAL_POLL,
	type PollState,
	type RemotePoller,
} from "./remote-poll";

export interface RemoteNodeViewProps {
	node: BoardNode;
	box: { x: number; y: number; w: number; h: number };
	state: PollState;
	stopped: boolean;
	stopError: string | null;
	isMaximized: boolean;
	onMaximize: () => void;
	onRetry: () => void;
	onStop: () => void;
	rootRef?: RefObject<HTMLDivElement | null>;
	logRef?: RefObject<HTMLPreElement | null>;
}

export function remoteBadge(state: PollState, stopped: boolean): string {
	if (stopped || state.phase === "gone") return "exited";
	if (state.phase === "error") return "unreachable";
	return state.phase;
}

const PILL_TONES: Record<string, string> = {
	live: "success",
	working: "success",
	idle: "info",
	starting: "info",
	checking: "info",
	unreachable: "danger",
	error: "danger",
	ungoverned: "danger",
	stale: "danger",
};

export function pillTone(state: string | undefined): string | undefined {
	return state === undefined ? undefined : PILL_TONES[state];
}

function NodeActionButtons({
	name,
	host,
	state,
	stopped,
	onRetry,
	onStop,
}: {
	name: string;
	host: BoardNode["host"];
	state: PollState;
	stopped: boolean;
	onRetry: () => void;
	onStop: () => void;
}) {
	const stopLocked = useRoleDisabled("exec", false);
	return (
		<>
			{state.phase === "error" && !stopped && (
				<button type="button" className="ss-btn ss-btn--sm" aria-label={`Retry ${name}`} onClick={onRetry}>
					Retry
				</button>
			)}
			{host?.mode === "agent" && !stopped && state.phase !== "gone" && (
				<button
					type="button"
					className="ss-btn ss-btn--danger ss-btn--sm"
					aria-label={`Stop ${name}`}
					disabled={stopLocked}
					title={roleLimit("exec")}
					onClick={onStop}
				>
					Stop
				</button>
			)}
		</>
	);
}

function NodeHeader({
	name,
	host,
	badge,
	state,
	stopped,
	isMaximized,
	onRetry,
	onStop,
	onMaximize,
}: {
	name: string;
	host: BoardNode["host"];
	badge: string;
	state: PollState;
	stopped: boolean;
	isMaximized: boolean;
	onRetry: () => void;
	onStop: () => void;
	onMaximize: () => void;
}) {
	return (
		<div className="ss-box-header">
			<span className="flex-1 truncate text-xs font-medium">{name}</span>
			<span className="ss-pill">{host?.osLabel ?? "unknown"}</span>
			<span className="ss-pill" data-tone={pillTone(badge)} data-state={badge}>
				{badge}
			</span>
			<NodeActionButtons name={name} host={host} state={state} stopped={stopped} onRetry={onRetry} onStop={onStop} />
			<button
				type="button"
				className="ss-btn ss-btn--sm"
				aria-pressed={isMaximized}
				aria-label={`${isMaximized ? "Restore" : "Maximize"} ${name}`}
				onClick={onMaximize}
			>
				{isMaximized ? "Restore" : "Maximize"}
			</button>
		</div>
	);
}

function previewText(state: PollState): string {
	if (state.preview !== "") return state.preview;
	return state.phase === "checking" ? "Waiting for the first snapshot…" : "";
}

function NodeNotes({
	host,
	state,
	stopError,
}: {
	host: BoardNode["host"];
	state: PollState;
	stopError: string | null;
}) {
	return (
		<>
			{state.error !== null && (
				<p role="alert" className="mono-error px-2 pb-1">
					{state.error.message}
					{state.stopped ? " The view stopped. Use Retry." : ""}
				</p>
			)}
			{stopError !== null && (
				<p role="alert" className="mono-error px-2 pb-1">
					{stopError}
				</p>
			)}
			<p className="mono-help px-2 pb-1">
				{host?.mode === "command"
					? `Output of the shared desktop-exec session on ${host.label}. Read-only snapshot, every 2 s while visible.`
					: "Read-only snapshot, every 2 s while visible."}
				{state.truncated ? " Older lines are cut." : ""}
				{state.latencyMs === null ? "" : ` Last read ${state.latencyMs} ms.`}
			</p>
		</>
	);
}

export function RemoteNodeView(props: RemoteNodeViewProps) {
	const { node, box, state, stopped, isMaximized } = props;
	const host = node.host;
	const badge = remoteBadge(state, stopped);
	const style = isMaximized
		? { position: "fixed" as const, inset: 16, zIndex: 50 }
		: { position: "absolute" as const, left: box.x, top: box.y, width: box.w, height: box.h };
	const name = `${node.slug} on ${host?.label ?? "host"}`;
	return (
		<div ref={props.rootRef} className="ss-box mono-clip flex flex-col" style={style} data-remote="true">
			<NodeHeader
				name={name}
				host={host}
				badge={badge}
				state={state}
				stopped={stopped}
				isMaximized={isMaximized}
				onRetry={props.onRetry}
				onStop={props.onStop}
				onMaximize={props.onMaximize}
			/>
			<div className="relative flex min-h-0 flex-1 flex-col">
				<pre ref={props.logRef} className="mono-pre" role="log" aria-label={`Output of ${name}`} tabIndex={0}>
					{previewText(state)}
				</pre>
				<NodeNotes host={host} state={state} stopError={props.stopError} />
			</div>
		</div>
	);
}

function watchRemoteNode(
	runner: string,
	sessionId: string,
	target: HTMLElement | null,
	setState: (state: PollState) => void,
	pollerRef: { current: RemotePoller | null },
): () => void {
	const tabVisible = () =>
		typeof document === "undefined" || document.visibilityState !== "hidden";
	const hasObserver = typeof IntersectionObserver !== "undefined";
	const poller = createRemotePoller({
		runner,
		sessionId,
		onState: setState,
		inView: !hasObserver,
		tabVisible: tabVisible(),
	});
	pollerRef.current = poller;
	const onVisibility = () => poller.setTabVisible(tabVisible());
	document.addEventListener("visibilitychange", onVisibility);
	let observer: IntersectionObserver | undefined;
	if (hasObserver && target) {
		observer = new IntersectionObserver((entries) => {
			const last = entries[entries.length - 1];
			if (last) poller.setInView(last.isIntersecting);
		});
		observer.observe(target);
	}
	poller.start();
	return () => {
		document.removeEventListener("visibilitychange", onVisibility);
		observer?.disconnect();
		poller.dispose();
		pollerRef.current = null;
	};
}

export function RemoteWindowNode({
	node,
	box,
	isMaximized,
	onMaximize,
}: {
	node: BoardNode;
	box: { x: number; y: number; w: number; h: number };
	isMaximized: boolean;
	onMaximize: () => void;
}) {
	const runner = node.host?.runner ?? "";
	const sessionId = node.sessionId ?? "";
	const rootRef = useRef<HTMLDivElement>(null);
	const logRef = useRef<HTMLPreElement>(null);
	const pollerRef = useRef<RemotePoller | null>(null);
	const [state, setState] = useState<PollState>(INITIAL_POLL);
	const [stopped, setStopped] = useState(false);
	const [stopError, setStopError] = useState<string | null>(null);

	useEffect(
		() => watchRemoteNode(runner, sessionId, rootRef.current, setState, pollerRef),
		[runner, sessionId],
	);

	useEffect(() => {
		const log = logRef.current;
		if (log) log.scrollTop = log.scrollHeight;
	}, [state.preview]);

	const stop = () => {
		setStopError(null);
		void killRemoteSession(runner, sessionId).then((result) => {
			if (result.ok) {
				pollerRef.current?.dispose();
				setStopped(true);
			} else {
				setStopError(result.error.message);
			}
		});
	};

	return (
		<RemoteNodeView
			node={node}
			box={box}
			state={state}
			stopped={stopped}
			stopError={stopError}
			isMaximized={isMaximized}
			onMaximize={onMaximize}
			onRetry={() => pollerRef.current?.retry()}
			onStop={stop}
			rootRef={rootRef}
			logRef={logRef}
		/>
	);
}
