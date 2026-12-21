import { useCallback, useEffect, useRef, useState } from "react";
import { after } from "../lib/timers";
import { useFetch } from "./useFetch";

export interface InspectorStatus {
	active: boolean;
	port: number;
	version: { Browser: string; "Bun-Version": string } | null;
	target: { id: string; wsUrl: string } | null;
}

interface CdpResponse {
	id?: number;
	method?: string;
	params?: unknown;
	result?: unknown;
	error?: { code: number; message: string };
}

type EventCallback = (params: unknown) => void;

export interface InspectorHandle {
	active: boolean;
	bunVersion: string | null;
	preconfiguredTarget: { id: string; wsUrl: string } | null;
	connected: boolean;
	connecting: boolean;
	error: string | null;
	connect: (targetId: string) => void;
	disconnect: () => void;
	sendCommand: <T>(method: string, params?: unknown) => Promise<T>;
	onEvent: (method: string, cb: EventCallback) => () => void;
	refetch: () => void;
}

type PendingMap = Map<number, (result: unknown) => void>;
type ListenerMap = Map<string, Set<EventCallback>>;

function dispatchCdpMessage(
	raw: string,
	pending: PendingMap,
	listeners: ListenerMap,
): void {
	try {
		const msg = JSON.parse(raw) as CdpResponse;
		if (msg.id != null) {
			const resolve = pending.get(msg.id);
			if (resolve) {
				pending.delete(msg.id);
				resolve(msg.result);
			}
		} else if (msg.method) {
			const set = listeners.get(msg.method);
			if (set) {
				for (const cb of set) cb(msg.params);
			}
		}
	} catch {
	}
}

interface InspectorSocketCtx {
	wsRef: { current: WebSocket | null };
	pending: PendingMap;
	listeners: ListenerMap;
	setConnected: (connected: boolean) => void;
	setConnecting: (connecting: boolean) => void;
	setError: (error: string | null) => void;
}

function bindInspectorSocket(ws: WebSocket, ctx: InspectorSocketCtx): void {
	ws.onopen = () => {
		ctx.setConnected(true);
		ctx.setConnecting(false);
		ctx.setError(null);
	};

	ws.onclose = () => {
		ctx.wsRef.current = null;
		ctx.setConnected(false);
		ctx.setConnecting(false);
	};

	ws.onerror = () => {
		ctx.setConnecting(false);
		ctx.setError(
			"Connection failed — is the inspector running with the correct target ID?",
		);
	};

	ws.onmessage = (e: MessageEvent) => {
		dispatchCdpMessage(e.data as string, ctx.pending, ctx.listeners);
	};
}

function sendCdpCommand<T>(
	ws: WebSocket | null,
	nextId: () => number,
	pending: PendingMap,
	method: string,
	params?: unknown,
): Promise<T> {
	return new Promise((resolve, reject) => {
		if (!ws || ws.readyState !== WebSocket.OPEN) {
			reject(new Error("Not connected"));
			return;
		}
		const id = nextId();
		pending.set(id, (result) => resolve(result as T));
		ws.send(JSON.stringify({ id, method, params }));
		after(10_000, () => {
			if (pending.has(id)) {
				pending.delete(id);
				reject(new Error("Command timed out"));
			}
		});
	});
}

function shouldAutoConnect(
	status: InspectorStatus | null | undefined,
	connected: boolean,
	connecting: boolean,
	alreadyAuto: boolean,
): boolean {
	return Boolean(
		status?.active &&
			status?.target &&
			!connected &&
			!connecting &&
			!alreadyAuto,
	);
}

function inspectorStatusView(
	status: InspectorStatus | null | undefined,
): Pick<InspectorHandle, "active" | "bunVersion" | "preconfiguredTarget"> {
	return {
		active: status?.active ?? false,
		bunVersion: status?.version?.["Bun-Version"] ?? null,
		preconfiguredTarget: status?.target ?? null,
	};
}

export function useInspector(): InspectorHandle {
	const { data: status, refetch } = useFetch<InspectorStatus>(
		"/api/json/inspector-targets",
	);

	const [connected, setConnected] = useState(false);
	const [connecting, setConnecting] = useState(false);
	const [error, setError] = useState<string | null>(null);

	const wsRef = useRef<WebSocket | null>(null);
	const msgIdRef = useRef(1);
	const pendingRef = useRef<Map<number, (result: unknown) => void>>(new Map());
	const eventListenersRef = useRef<Map<string, Set<EventCallback>>>(new Map());

	const disconnect = useCallback(() => {
		const ws = wsRef.current;
		wsRef.current = null;
		if (ws) {
			try {
				ws.close();
			} catch {
			}
		}
		setConnected(false);
		setConnecting(false);
		setError(null);
	}, []);

	const connect = useCallback(
		(targetId: string) => {
			if (wsRef.current) disconnect();
			setConnecting(true);
			setError(null);

			const ws = new WebSocket(
				`/ws/inspector?target=${encodeURIComponent(targetId)}`,
			);
			wsRef.current = ws;
			bindInspectorSocket(ws, {
				wsRef,
				pending: pendingRef.current,
				listeners: eventListenersRef.current,
				setConnected,
				setConnecting,
				setError,
			});
		},
		[disconnect],
	);

	const sendCommand = useCallback(
		<T>(method: string, params?: unknown): Promise<T> =>
			sendCdpCommand<T>(
				wsRef.current,
				() => msgIdRef.current++,
				pendingRef.current,
				method,
				params,
			),
		[],
	);

	const onEvent = useCallback(
		(method: string, cb: EventCallback): (() => void) => {
			let set = eventListenersRef.current.get(method);
			if (!set) {
				set = new Set();
				eventListenersRef.current.set(method, set);
			}
			set.add(cb);
			return () => {
				eventListenersRef.current.get(method)?.delete(cb);
			};
		},
		[],
	);

	const autoConnectedRef = useRef(false);
	useEffect(() => {
		if (
			status?.target &&
			shouldAutoConnect(status, connected, connecting, autoConnectedRef.current)
		) {
			autoConnectedRef.current = true;
			connect(status.target.id);
		}
	}, [
		status?.active,
		status?.target?.id,
		connected,
		connecting,
		connect,
		status?.target,
	]);

	useEffect(() => {
		return () => {
			disconnect();
		};
	}, [disconnect]);

	return {
		...inspectorStatusView(status),
		connected,
		connecting,
		error,
		connect,
		disconnect,
		sendCommand,
		onEvent,
		refetch,
	};
}
